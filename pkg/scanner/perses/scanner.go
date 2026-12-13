// Package perses scans Perses dashboards for the metrics those panels use.
//
// Dashboards are YAML or JSON. A PersesDashboard resource is accepted too.
// Each panel is one dashboard consumer, id perses:<project>/<dashboard>/<panel>.
// The panel key in spec.panels is the panel name. Project comes from
// metadata.project, then spec.project. A PersesDashboard with neither uses
// metadata.namespace, because the operator maps a project to a namespace.
// Otherwise the project is "default".
//
// PromQL is read from PrometheusTimeSeriesQuery spec.query.
// seriesNameFormat {{label}} names are recorded on that query.
// PrometheusLabelValuesVariable and PrometheusLabelNamesVariable contribute
// their matchers. PrometheusPromQLVariable contributes spec.expr.
// Each variable is its own consumer, id perses:<project>/<dashboard>/var/<name>.
// A PrometheusPromQLAnnotation is id perses:<project>/<dashboard>/ann/<name>.
//
// $interval, $__interval, $__interval_ms, $__rate_interval and $__range
// become 5m before pkg/promql.Refs parses the query. Other variables are
// substituted the same way as the Grafana scanner. A query that cannot be
// parsed counts as every metric, and the queries that did parse are kept.
// A query plugin that is not Prometheus counts as every metric. A text
// variable does not. A file that cannot be read or parsed, and a file that
// is not a Perses dashboard, counts as every metric. The other files are
// still returned.
package perses

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/Coder-s-OG-s/telesift/pkg/graph"
	"github.com/Coder-s-OG-s/telesift/pkg/scanner/files"
)

// dashboardFiles are the files this scanner reads from a directory.
var dashboardFiles = files.Kind{Exts: []string{".yaml", ".yml", ".json"}, Empty: "no perses dashboards"}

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

// Scanner reads Perses dashboards.
type Scanner struct {
	paths []string
}

// New returns a scanner for the given files, directories and globs.
// A directory is walked for .yaml, .yml and .json files. A pattern may
// contain * and **, where ** crosses directories.
func New(paths ...string) *Scanner {
	return &Scanner{paths: append([]string(nil), paths...)}
}

// Name implements scanner.Scanner.
func (*Scanner) Name() string { return "perses" }

// Scan reads every configured file.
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
			found, ferr := readFile(file)
			if ferr != nil {
				failures = append(failures, ferr)
				consumers = append(consumers, unmatched(file, seen))
				continue
			}
			consumers = append(consumers, consumersFrom(file, found, seen)...)
		}
	}
	return sorted(consumers), joinFailures(failures)
}

func sorted(consumers []graph.Consumer) []graph.Consumer {
	if len(consumers) == 0 {
		return nil
	}
	sort.Slice(consumers, func(i, j int) bool { return consumers[i].ID < consumers[j].ID })
	return consumers
}

func readFile(path string) ([]dashboardDoc, *FileError) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, &FileError{Path: path, Err: err}
	}
	data = bytes.TrimPrefix(data, []byte{0xEF, 0xBB, 0xBF})
	dec := yaml.NewDecoder(bytes.NewReader(data))
	var docs []dashboardDoc
	saw := false
	for {
		var doc dashboardDoc
		err := dec.Decode(&doc)
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, &FileError{Path: path, Err: err}
		}
		if doc.isBlank() {
			continue
		}
		saw = true
		if !doc.isDashboard() {
			continue
		}
		docs = append(docs, doc)
	}
	if saw && len(docs) == 0 {
		return nil, &FileError{Path: path, Err: errors.New("not a perses dashboard")}
	}
	return docs, nil
}

func unmatched(path string, seen map[string]int) graph.Consumer {
	return graph.Consumer{
		ID:     uniqueID(seen, "perses:"+displayPath(path)),
		Kind:   graph.KindDashboard,
		Source: "perses",
		Refs:   []graph.Ref{everyMetric()},
	}
}

func everyMetric() graph.Ref {
	return graph.Ref{Signal: graph.SignalMetric, NamePattern: ".+", AllLabels: true}
}

func consumersFrom(path string, docs []dashboardDoc, seen map[string]int) []graph.Consumer {
	var consumers []graph.Consumer
	for _, doc := range docs {
		project := doc.project()
		name := doc.name(path)
		base := "perses:" + sanitize(project) + "/" + sanitize(name)
		consumers = append(consumers, panelConsumers(base, doc.panels(), seen)...)
		consumers = append(consumers, variableConsumers(base, doc.variables(), seen)...)
		consumers = append(consumers, annotationConsumers(base, doc.annotations(), seen)...)
	}
	return consumers
}

func panelConsumers(base string, panels map[string]panelDoc, seen map[string]int) []graph.Consumer {
	names := make([]string, 0, len(panels))
	for name := range panels {
		names = append(names, name)
	}
	sort.Strings(names)
	var consumers []graph.Consumer
	for i, name := range names {
		label := strings.TrimSpace(name)
		if label == "" {
			label = fmt.Sprintf("panel-%d", i+1)
		}
		consumers = append(consumers, graph.Consumer{
			ID:     uniqueID(seen, base+"/"+sanitize(label)),
			Kind:   graph.KindDashboard,
			Source: "perses",
			Refs:   panelRefs(panels[name]),
		})
	}
	return consumers
}

func variableConsumers(base string, variables []variableDoc, seen map[string]int) []graph.Consumer {
	var consumers []graph.Consumer
	index := 0
	for _, v := range variables {
		if v.Kind == "TextVariable" {
			continue
		}
		index++
		label := strings.TrimSpace(v.Spec.Name)
		if label == "" {
			label = fmt.Sprintf("var-%d", index)
		}
		consumers = append(consumers, graph.Consumer{
			ID:     uniqueID(seen, base+"/var/"+sanitize(label)),
			Kind:   graph.KindDashboard,
			Source: "perses",
			Refs:   variableRefs(v),
		})
	}
	return consumers
}

func annotationConsumers(base string, annotations []annotationDoc, seen map[string]int) []graph.Consumer {
	var consumers []graph.Consumer
	for i, ann := range annotations {
		label := strings.TrimSpace(ann.Display.Name)
		if label == "" {
			label = fmt.Sprintf("annotation-%d", i+1)
		}
		consumers = append(consumers, graph.Consumer{
			ID:     uniqueID(seen, base+"/ann/"+sanitize(label)),
			Kind:   graph.KindDashboard,
			Source: "perses",
			Refs:   annotationRefs(ann),
		})
	}
	return consumers
}

func panelRefs(p panelDoc) []graph.Ref {
	queries := p.queries()
	if len(queries) == 0 {
		return nil
	}
	var refs []graph.Ref
	every := false
	for _, q := range queries {
		more, unknown := queryRefs(q)
		if unknown {
			every = true
		}
		refs = mergeRefs(refs, more...)
	}
	if every {
		refs = mergeRefs(refs, everyMetric())
	}
	return refs
}

func queryRefs(q queryDoc) ([]graph.Ref, bool) {
	plugin := q.plugin()
	query := strings.TrimSpace(plugin.Spec.Query)
	switch plugin.Kind {
	case "PrometheusTimeSeriesQuery":
		if query == "" {
			return nil, true
		}
		return applyLabels(exprRefs(query), legendLabels(plugin.Spec.SeriesNameFormat)), false
	default:
		if plugin.Kind == "" && query != "" {
			return applyLabels(exprRefs(query), legendLabels(plugin.Spec.SeriesNameFormat)), false
		}
		return nil, true
	}
}

func variableRefs(v variableDoc) []graph.Ref {
	spec := v.Spec.Plugin.Spec
	switch v.Spec.Plugin.Kind {
	case "PrometheusLabelValuesVariable":
		return labelValueRefs(spec.LabelName, spec.Matchers)
	case "PrometheusLabelNamesVariable":
		return labelNameRefs(spec.Matchers)
	case "PrometheusPromQLVariable":
		if strings.TrimSpace(spec.Expr) == "" {
			return []graph.Ref{everyMetric()}
		}
		return applyLabels(exprRefs(spec.Expr), oneLabel(spec.LabelName))
	default:
		return []graph.Ref{everyMetric()}
	}
}

func labelValueRefs(label string, matchers []string) []graph.Ref {
	label = strings.TrimSpace(label)
	var refs []graph.Ref
	found := false
	for _, matcher := range matchers {
		matcher = strings.TrimSpace(matcher)
		if matcher == "" {
			continue
		}
		found = true
		parsed := exprRefs(matcher)
		for i, ref := range parsed {
			if ref.Name != "" && ref.NamePattern == "" {
				ref.AllLabels = false
			}
			if label != "" {
				ref.Labels = union(ref.Labels, []string{label})
			}
			parsed[i] = ref
		}
		refs = mergeRefs(refs, parsed...)
	}
	if !found {
		if label == "" {
			return []graph.Ref{everyMetric()}
		}
		return []graph.Ref{{
			Signal:      graph.SignalMetric,
			NamePattern: ".+",
			Labels:      []string{label},
			AllLabels:   true,
		}}
	}
	if len(refs) == 0 {
		return []graph.Ref{everyMetric()}
	}
	return refs
}

func labelNameRefs(matchers []string) []graph.Ref {
	var refs []graph.Ref
	found := false
	for _, matcher := range matchers {
		matcher = strings.TrimSpace(matcher)
		if matcher == "" {
			continue
		}
		found = true
		parsed := exprRefs(matcher)
		for i := range parsed {
			parsed[i].AllLabels = true
		}
		refs = mergeRefs(refs, parsed...)
	}
	if !found || len(refs) == 0 {
		return []graph.Ref{everyMetric()}
	}
	return refs
}

func annotationRefs(ann annotationDoc) []graph.Ref {
	expr := strings.TrimSpace(ann.Plugin.Spec.Expr)
	if ann.Plugin.Kind == "PrometheusPromQLAnnotation" && expr != "" {
		return exprRefs(expr)
	}
	return []graph.Ref{everyMetric()}
}

func oneLabel(name string) []string {
	name = strings.TrimSpace(name)
	if name == "" || !isLegendName(name) {
		return nil
	}
	return []string{name}
}

type dashboardDoc struct {
	APIVersion string `yaml:"apiVersion"`
	Kind       string `yaml:"kind"`
	Name       string `yaml:"name"`
	Project    string `yaml:"project"`
	Metadata   struct {
		Name      string `yaml:"name"`
		Project   string `yaml:"project"`
		Namespace string `yaml:"namespace"`
	} `yaml:"metadata"`
	Spec        dashSpec            `yaml:"spec"`
	Panels      map[string]panelDoc `yaml:"panels"`
	Variables   []variableDoc       `yaml:"variables"`
	Annotations []annotationDoc     `yaml:"annotations"`
}

type dashSpec struct {
	Project     string              `yaml:"project"`
	Panels      map[string]panelDoc `yaml:"panels"`
	Variables   []variableDoc       `yaml:"variables"`
	Annotations []annotationDoc     `yaml:"annotations"`
}

type panelDoc struct {
	Spec struct {
		Queries []queryDoc `yaml:"queries"`
	} `yaml:"spec"`
	Queries []queryDoc `yaml:"queries"`
}

type queryDoc struct {
	Spec struct {
		Plugin pluginDoc `yaml:"plugin"`
	} `yaml:"spec"`
	Plugin pluginDoc `yaml:"plugin"`
}

type pluginDoc struct {
	Kind string     `yaml:"kind"`
	Spec pluginSpec `yaml:"spec"`
}

type pluginSpec struct {
	Query            string   `yaml:"query"`
	Expr             string   `yaml:"expr"`
	SeriesNameFormat string   `yaml:"seriesNameFormat"`
	LabelName        string   `yaml:"labelName"`
	Matchers         []string `yaml:"matchers"`
}

type variableDoc struct {
	Kind string `yaml:"kind"`
	Spec struct {
		Name   string    `yaml:"name"`
		Plugin pluginDoc `yaml:"plugin"`
	} `yaml:"spec"`
}

type annotationDoc struct {
	Display struct {
		Name string `yaml:"name"`
	} `yaml:"display"`
	Plugin pluginDoc `yaml:"plugin"`
}

func (d dashboardDoc) panels() map[string]panelDoc {
	if len(d.Spec.Panels) > 0 {
		return d.Spec.Panels
	}
	return d.Panels
}

func (d dashboardDoc) variables() []variableDoc {
	if len(d.Spec.Variables) > 0 {
		return d.Spec.Variables
	}
	return d.Variables
}

func (d dashboardDoc) annotations() []annotationDoc {
	if len(d.Spec.Annotations) > 0 {
		return d.Spec.Annotations
	}
	return d.Annotations
}

func (d dashboardDoc) isBlank() bool {
	return d.Kind == "" && d.APIVersion == "" && d.Name == "" && d.Project == "" &&
		d.Metadata.Name == "" && d.Metadata.Project == "" && d.Metadata.Namespace == "" &&
		len(d.panels()) == 0 && len(d.variables()) == 0 && len(d.annotations()) == 0
}

func (d dashboardDoc) isDashboard() bool {
	switch d.Kind {
	case "Dashboard", "PersesDashboard":
		return true
	}
	return len(d.panels()) > 0 || len(d.variables()) > 0 || len(d.annotations()) > 0
}

func (d dashboardDoc) project() string {
	if p := strings.TrimSpace(d.Metadata.Project); p != "" {
		return p
	}
	if p := strings.TrimSpace(d.Spec.Project); p != "" {
		return p
	}
	if p := strings.TrimSpace(d.Project); p != "" {
		return p
	}
	if d.Kind == "PersesDashboard" {
		if p := strings.TrimSpace(d.Metadata.Namespace); p != "" {
			return p
		}
	}
	return "default"
}

func (d dashboardDoc) name(path string) string {
	if n := strings.TrimSpace(d.Metadata.Name); n != "" {
		return n
	}
	if n := strings.TrimSpace(d.Name); n != "" {
		return n
	}
	base := strings.TrimSuffix(filepath.Base(path), filepath.Ext(path))
	if base == "" || base == "." {
		return "dashboard"
	}
	return base
}

func (p panelDoc) queries() []queryDoc {
	if len(p.Spec.Queries) > 0 {
		return p.Spec.Queries
	}
	return p.Queries
}

func (q queryDoc) plugin() pluginDoc {
	if q.Spec.Plugin.Kind != "" || strings.TrimSpace(q.Spec.Plugin.Spec.Query) != "" {
		return q.Spec.Plugin
	}
	return q.Plugin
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
