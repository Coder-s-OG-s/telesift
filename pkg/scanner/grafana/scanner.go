// Package grafana scans exported Grafana dashboard JSON for the metrics
// and labels those dashboards use.
//
// Each panel is one dashboard consumer. Panels nested in a collapsed row
// (panels[].panels) are included. A row is only a consumer when it has
// queries of its own. Template variable queries are consumers too.
//
// Prometheus queries are read from targets[].expr. A datasource type that
// is empty or unknown counts as Prometheus. Known non-Prometheus types are
// skipped. A target datasource overrides the panel datasource.
//
// Variables are substituted before pkg/promql parses the expression. A
// variable used where a metric name goes becomes a name pattern. It is
// never stored as a guessed metric. A query that cannot be parsed counts
// as every metric and every label.
//
// A file that cannot be read or parsed counts as every metric, and Scan
// still returns the other files. One bad file is never treated as "no
// dashboards".
//
// WithAPI reads the same dashboards from the Grafana HTTP API. The service
// account token comes from a string, a file, or an environment variable,
// and it is never written into an error. A failed search or a failed
// dashboard fetch counts as every metric.
package grafana

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/Coder-s-OG-s/telesift/pkg/graph"
	"github.com/Coder-s-OG-s/telesift/pkg/scanner/files"
)

// dashboardFiles are the files this scanner reads from a directory.
var dashboardFiles = files.Kind{Exts: []string{".json"}, Empty: "no dashboard files"}

// FileError is a dashboard file that could not be read or parsed.
type FileError struct {
	// Path is the file, directory, or glob that failed.
	Path string
	// Err is the read or parse error.
	Err error
}

// Error returns the path and the underlying error.
func (e *FileError) Error() string {
	return e.Path + ": " + e.Err.Error()
}

// Unwrap returns the underlying error.
func (e *FileError) Unwrap() error { return e.Err }

// Scanner reads Grafana dashboard JSON files and, with WithAPI, the HTTP API.
type Scanner struct {
	paths []string

	apiURL      string
	bearer      string
	tokenFile   string
	tokenEnv    string
	timeout     time.Duration
	httpClient  *http.Client
	concurrency int
	pageLimit   int
}

// New returns a scanner for the given files, directories and globs.
// A directory is walked for .json files. A pattern may contain * and **,
// where ** crosses directories.
func New(paths ...string) *Scanner {
	return &Scanner{paths: append([]string(nil), paths...)}
}

// Name implements scanner.Scanner.
func (*Scanner) Name() string { return "grafana" }

// Scan reads every configured file and, when WithAPI is set, the Grafana
// HTTP API. On a partial failure the returned consumers are still usable:
// parsed panels are exact, and each failed file or dashboard counts as
// using every metric.
func (s *Scanner) Scan(ctx context.Context) ([]graph.Consumer, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	var consumers []graph.Consumer
	var failures []*FileError
	seen := map[string]int{}

	for _, pattern := range s.paths {
		if err := ctx.Err(); err != nil {
			return sorted(consumers), errors.Join(joinFailures(failures), err)
		}
		matched, err := files.Expand(pattern, dashboardFiles)
		if err != nil {
			failures = append(failures, &FileError{Path: pattern, Err: err})
			consumers = append(consumers, unmatched(pattern, seen))
			continue
		}
		for _, file := range matched {
			if err := ctx.Err(); err != nil {
				return sorted(consumers), errors.Join(joinFailures(failures), err)
			}
			found, ferr := scanFile(file, seen)
			consumers = append(consumers, found...)
			if ferr != nil {
				failures = append(failures, ferr)
			}
		}
	}

	if s.apiURL != "" {
		found, err := s.scanAPI(ctx, seen)
		if err != nil && (errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded)) {
			return sorted(append(consumers, found...)), errors.Join(joinFailures(failures), err)
		}
		consumers = append(consumers, found...)
		if err != nil {
			return sorted(consumers), errors.Join(joinFailures(failures), err)
		}
	}

	return sorted(consumers), joinFailures(failures)
}

func sorted(consumers []graph.Consumer) []graph.Consumer {
	sort.Slice(consumers, func(i, j int) bool { return consumers[i].ID < consumers[j].ID })
	return consumers
}

func scanFile(path string, seen map[string]int) ([]graph.Consumer, *FileError) {
	data, err := os.ReadFile(path)
	if err != nil {
		return []graph.Consumer{unmatched(path, seen)}, &FileError{Path: path, Err: err}
	}
	dash, err := parseDashboard(data)
	if err != nil {
		return []graph.Consumer{unmatched(path, seen)}, &FileError{Path: path, Err: err}
	}
	return dashboardConsumers(path, dash, seen), nil
}

func unmatched(path string, seen map[string]int) graph.Consumer {
	return graph.Consumer{
		ID:     uniqueID(seen, "grafana:"+displayPath(path)),
		Kind:   graph.KindDashboard,
		Source: "grafana",
		Refs:   []graph.Ref{everyMetric()},
	}
}

func everyMetric() graph.Ref {
	return graph.Ref{Signal: graph.SignalMetric, NamePattern: ".+", AllLabels: true}
}

func dashboardConsumers(path string, dash dashboard, seen map[string]int) []graph.Consumer {
	uid := dashboardUID(dash, path)
	var consumers []graph.Consumer
	for i, variable := range dash.Templating.List {
		if consumer, ok := variableConsumer(uid, i, variable, seen); ok {
			consumers = append(consumers, consumer)
		}
	}
	var walk func([]panel)
	walk = func(panels []panel) {
		for _, p := range panels {
			if consumer, ok := panelConsumer(uid, p, seen); ok {
				consumers = append(consumers, consumer)
			}
			if len(p.Panels) > 0 {
				walk(p.Panels)
			}
		}
	}
	walk(dash.Panels)
	return consumers
}

func dashboardUID(dash dashboard, path string) string {
	if uid := strings.TrimSpace(dash.UID); uid != "" {
		return sanitize(uid)
	}
	base := strings.TrimSuffix(filepath.Base(path), filepath.Ext(path))
	if base == "" || base == "." {
		base = "dashboard"
	}
	return sanitize(base)
}

func variableConsumer(uid string, index int, v variable, seen map[string]int) (graph.Consumer, bool) {
	if !isQueryVar(v) {
		return graph.Consumer{}, false
	}
	name := strings.TrimSpace(v.Name)
	if name == "" {
		name = fmt.Sprintf("var-%d", index+1)
	}
	var refs []graph.Ref
	if isProm(v.Datasource) {
		if q := strings.TrimSpace(v.Query.text); q != "" {
			refs = variableRefs(q)
		}
	}
	return graph.Consumer{
		ID:     uniqueID(seen, "grafana:"+uid+"/var/"+sanitize(name)),
		Kind:   graph.KindDashboard,
		Source: "grafana",
		Refs:   refs,
	}, true
}

func isQueryVar(v variable) bool {
	switch strings.ToLower(strings.TrimSpace(v.Type)) {
	case "custom", "textbox", "constant", "datasource", "interval", "adhoc", "yesno":
		return false
	default:
		if strings.TrimSpace(v.Query.text) != "" {
			return true
		}
		return strings.EqualFold(strings.TrimSpace(v.Type), "query")
	}
}

func panelConsumer(uid string, p panel, seen map[string]int) (graph.Consumer, bool) {
	refs, promQueries := panelRefs(p)
	if isRow(p) && !promQueries {
		return graph.Consumer{}, false
	}
	return graph.Consumer{
		ID:     uniqueID(seen, fmt.Sprintf("grafana:%s/panel/%d", uid, p.ID)),
		Kind:   graph.KindDashboard,
		Source: "grafana",
		Refs:   refs,
	}, true
}

func isRow(p panel) bool {
	return strings.EqualFold(strings.TrimSpace(p.Type), "row")
}

func panelRefs(p panel) ([]graph.Ref, bool) {
	if p.Library != nil && len(p.Targets) == 0 {
		return []graph.Ref{everyMetric()}, true
	}
	var refs []graph.Ref
	promQueries := false
	for _, target := range p.Targets {
		if !targetIsProm(p.Datasource, target.Datasource) {
			continue
		}
		expr := strings.TrimSpace(target.Expr)
		if expr == "" {
			continue
		}
		promQueries = true
		refs = mergeRefs(refs, targetRefs(expr, target.LegendFormat)...)
	}
	return refs, promQueries
}

func targetIsProm(panelDS, targetDS datasourceField) bool {
	if targetDS.set {
		return isProm(targetDS)
	}
	return isProm(panelDS)
}

func targetRefs(expr, legend string) []graph.Ref {
	return applyLabels(exprRefs(expr), legendLabels(legend))
}

func uniqueID(seen map[string]int, id string) string {
	seen[id]++
	if seen[id] == 1 {
		return id
	}
	return fmt.Sprintf("%s#%d", id, seen[id])
}

func displayPath(p string) string {
	return filepath.ToSlash(filepath.Clean(p))
}

func sanitize(s string) string {
	s = strings.ReplaceAll(s, "/", "_")
	s = strings.ReplaceAll(s, `\`, "_")
	return s
}

func joinFailures(failures []*FileError) error {
	if len(failures) == 0 {
		return nil
	}
	errs := make([]error, len(failures))
	for i, f := range failures {
		errs[i] = f
	}
	return errors.Join(errs...)
}

type dashboard struct {
	UID        string     `json:"uid"`
	Templating templating `json:"templating"`
	Panels     []panel    `json:"panels"`
}

type templating struct {
	List []variable `json:"list"`
}

type variable struct {
	Name       string          `json:"name"`
	Type       string          `json:"type"`
	Query      queryField      `json:"query"`
	Datasource datasourceField `json:"datasource"`
}

type panel struct {
	ID         int             `json:"id"`
	Type       string          `json:"type"`
	Datasource datasourceField `json:"datasource"`
	Targets    []target        `json:"targets"`
	Panels     []panel         `json:"panels"`
	Library    *libraryPanel   `json:"libraryPanel"`
}

type libraryPanel struct {
	UID string `json:"uid"`
}

type target struct {
	Expr         string          `json:"expr"`
	LegendFormat string          `json:"legendFormat"`
	Datasource   datasourceField `json:"datasource"`
}

type queryField struct {
	text string
}

func (q *queryField) UnmarshalJSON(data []byte) error {
	data = bytes.TrimSpace(data)
	if len(data) == 0 || string(data) == "null" {
		return nil
	}
	if data[0] == '"' {
		return json.Unmarshal(data, &q.text)
	}
	if data[0] == '{' {
		var obj struct {
			Query json.RawMessage `json:"query"`
		}
		if err := json.Unmarshal(data, &obj); err != nil {
			q.text = string(data)
			return nil
		}
		inner := bytes.TrimSpace(obj.Query)
		if len(inner) == 0 || string(inner) == "null" {
			return nil
		}
		if inner[0] == '"' {
			if err := json.Unmarshal(inner, &q.text); err != nil {
				q.text = string(inner)
			}
			return nil
		}
		q.text = string(inner)
		return nil
	}
	q.text = string(data)
	return nil
}

type datasourceField struct {
	Type string
	set  bool
}

func (d *datasourceField) UnmarshalJSON(data []byte) error {
	data = bytes.TrimSpace(data)
	if len(data) == 0 || string(data) == "null" {
		return nil
	}
	d.set = true
	if data[0] == '"' {
		return json.Unmarshal(data, &d.Type)
	}
	var obj struct {
		Type string `json:"type"`
	}
	if err := json.Unmarshal(data, &obj); err != nil {
		return nil
	}
	d.Type = obj.Type
	return nil
}

func isProm(d datasourceField) bool {
	if !d.set {
		return true
	}
	_, skip := nonProm[strings.ToLower(strings.TrimSpace(d.Type))]
	return !skip
}

// nonProm lists datasource types that do not query Prometheus. An empty or
// unknown type is Prometheus, because skipping it could hide a real use.
var nonProm = map[string]struct{}{
	"loki":          {},
	"elasticsearch": {},
	"mysql":         {},
	"postgres":      {},
	"postgresql":    {},
	"graphite":      {},
	"tempo":         {},
	"jaeger":        {},
	"zipkin":        {},
	"cloudwatch":    {},
	"stackdriver":   {},
	"mssql":         {},
	"influxdb":      {},
	"opentsdb":      {},
	"alertmanager":  {},
}

func parseDashboard(data []byte) (dashboard, error) {
	data = bytes.TrimSpace(bytes.TrimPrefix(data, []byte("\xef\xbb\xbf")))
	if len(data) == 0 {
		return dashboard{}, errors.New("empty dashboard file")
	}
	var probe struct {
		Panels    json.RawMessage `json:"panels"`
		Dashboard json.RawMessage `json:"dashboard"`
	}
	if err := json.Unmarshal(data, &probe); err != nil {
		return dashboard{}, err
	}
	body := data
	if len(bytes.TrimSpace(probe.Panels)) == 0 && len(bytes.TrimSpace(probe.Dashboard)) > 0 {
		var nested dashboard
		if err := json.Unmarshal(probe.Dashboard, &nested); err != nil {
			return dashboard{}, err
		}
		return nested, nil
	}
	var dash dashboard
	if err := json.Unmarshal(body, &dash); err != nil {
		return dashboard{}, err
	}
	return dash, nil
}
