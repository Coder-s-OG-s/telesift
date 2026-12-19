// Package openslo scans OpenSLO v1 documents for the metrics those SLOs use.
//
// An SLO can define its indicator inline or point at an SLI with
// indicatorRef. Referenced SLIs are resolved across every file in the
// scan. Queries come from ratioMetric good, bad and total, and from
// thresholdMetric. Only Prometheus metric sources are parsed. A source
// with an empty type is parsed too. A known non-Prometheus type is
// skipped. Any other type counts as every metric.
//
// Each SLO is one slo consumer, id openslo:<name>. An SLI that no SLO
// references is a consumer as well, so its metrics are not treated as
// unused. A reference that cannot be resolved counts as every metric.
// A file that cannot be read or parsed counts as every metric, and the
// other files are still returned.
package openslo

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/Coder-s-OG-s/telesift/pkg/graph"
	"github.com/Coder-s-OG-s/telesift/pkg/promql"
	"github.com/Coder-s-OG-s/telesift/pkg/scanner/files"
)

// specFiles are the files this scanner reads from a directory.
var specFiles = files.Kind{Exts: []string{".yaml", ".yml"}, Empty: "no openslo specs"}

// windowPattern matches the range placeholder OpenSLO leaves in queries.
var windowPattern = regexp.MustCompile(`\{\{-?\s*\.window\s*-?\}\}`)

// FileError is a spec file that could not be read or parsed.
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

// Scanner reads OpenSLO documents.
type Scanner struct {
	paths []string
}

// New returns a scanner for the given files, directories and globs.
// A directory is walked for .yaml and .yml files. A pattern may contain
// * and **, where ** crosses directories.
func New(paths ...string) *Scanner {
	return &Scanner{paths: append([]string(nil), paths...)}
}

// Name implements scanner.Scanner.
func (*Scanner) Name() string { return "openslo" }

// Scan reads every configured file. indicatorRef is resolved after all
// files have been read, so an SLI can live in a different file from the
// SLO that uses it.
func (s *Scanner) Scan(ctx context.Context) ([]graph.Consumer, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	var docs []specDoc
	var consumers []graph.Consumer
	var failures []*FileError
	seen := map[string]int{}

	for _, pattern := range s.paths {
		if err := ctx.Err(); err != nil {
			return finish(docs, consumers, seen, failures, err)
		}
		matched, err := files.Expand(pattern, specFiles)
		if err != nil {
			failures = append(failures, &FileError{Path: pattern, Err: err})
			consumers = append(consumers, unmatched(pattern, seen))
			continue
		}
		for _, file := range matched {
			if err := ctx.Err(); err != nil {
				return finish(docs, consumers, seen, failures, err)
			}
			found, ferr := readFile(file)
			if ferr != nil {
				failures = append(failures, ferr)
				consumers = append(consumers, unmatched(file, seen))
				continue
			}
			docs = append(docs, found...)
		}
	}

	return finish(docs, consumers, seen, failures, nil)
}

func finish(docs []specDoc, consumers []graph.Consumer, seen map[string]int, failures []*FileError, err error) ([]graph.Consumer, error) {
	consumers = append(consumers, consumersFrom(docs, seen)...)
	if err != nil {
		return sorted(consumers), errors.Join(joinFailures(failures), err)
	}
	return sorted(consumers), joinFailures(failures)
}

func sorted(consumers []graph.Consumer) []graph.Consumer {
	sort.Slice(consumers, func(i, j int) bool { return consumers[i].ID < consumers[j].ID })
	return consumers
}

func readFile(path string) ([]specDoc, *FileError) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, &FileError{Path: path, Err: err}
	}
	dec := yaml.NewDecoder(bytes.NewReader(data))
	var docs []specDoc
	sawDoc := false
	sawOpenSLO := false
	for {
		var doc specDoc
		err := dec.Decode(&doc)
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, &FileError{Path: path, Err: err}
		}
		sawDoc = true
		if !doc.isOpenSLO() {
			continue
		}
		sawOpenSLO = true
		if doc.isSLO() || doc.isSLI() {
			docs = append(docs, doc)
		}
	}
	if sawDoc && !sawOpenSLO {
		return nil, &FileError{Path: path, Err: errors.New("not an openslo spec")}
	}
	return docs, nil
}

func unmatched(path string, seen map[string]int) graph.Consumer {
	return graph.Consumer{
		ID:     uniqueID(seen, "openslo:"+displayPath(path)),
		Kind:   graph.KindSLO,
		Source: "openslo",
		Refs:   []graph.Ref{everyMetric()},
	}
}

func everyMetric() graph.Ref {
	return graph.Ref{Signal: graph.SignalMetric, NamePattern: ".+", AllLabels: true}
}

type specDoc struct {
	APIVersion string `yaml:"apiVersion"`
	Kind       string `yaml:"kind"`
	Metadata   struct {
		Name string `yaml:"name"`
	} `yaml:"metadata"`
	Spec struct {
		IndicatorRef    string           `yaml:"indicatorRef"`
		Indicator       *indicatorDoc    `yaml:"indicator"`
		RatioMetric     *ratioMetric     `yaml:"ratioMetric"`
		ThresholdMetric *thresholdMetric `yaml:"thresholdMetric"`
	} `yaml:"spec"`
}

type indicatorDoc struct {
	Metadata struct {
		Name string `yaml:"name"`
	} `yaml:"metadata"`
	Spec sliBody `yaml:"spec"`
}

type sliBody struct {
	RatioMetric     *ratioMetric     `yaml:"ratioMetric"`
	ThresholdMetric *thresholdMetric `yaml:"thresholdMetric"`
}

type ratioMetric struct {
	Good  *querySource `yaml:"good"`
	Bad   *querySource `yaml:"bad"`
	Total *querySource `yaml:"total"`
}

type thresholdMetric struct {
	MetricSource metricSource `yaml:"metricSource"`
}

type querySource struct {
	MetricSource metricSource `yaml:"metricSource"`
}

type metricSource struct {
	Type string `yaml:"type"`
	Spec struct {
		Query string `yaml:"query"`
	} `yaml:"spec"`
}

func (d specDoc) isOpenSLO() bool {
	if strings.Contains(strings.ToLower(d.APIVersion), "openslo/") {
		return true
	}
	switch strings.ToLower(d.Kind) {
	case "slo", "sli", "service", "alertpolicy", "alertcondition", "datasource":
		return true
	default:
		return false
	}
}

func (d specDoc) isSLO() bool { return strings.EqualFold(d.Kind, "SLO") }

func (d specDoc) isSLI() bool { return strings.EqualFold(d.Kind, "SLI") }

func (d specDoc) sliBody() sliBody {
	if d.isSLI() {
		return sliBody{RatioMetric: d.Spec.RatioMetric, ThresholdMetric: d.Spec.ThresholdMetric}
	}
	if d.Spec.Indicator != nil {
		return d.Spec.Indicator.Spec
	}
	return sliBody{}
}

func consumersFrom(docs []specDoc, seen map[string]int) []graph.Consumer {
	sliRefs := map[string][]graph.Ref{}
	for _, doc := range docs {
		if !doc.isSLI() {
			continue
		}
		name := strings.TrimSpace(doc.Metadata.Name)
		sliRefs[name] = mergeRefs(sliRefs[name], bodyRefs(doc.sliBody())...)
	}

	referenced := map[string]bool{}
	var consumers []graph.Consumer
	sloIndex := 0
	for _, doc := range docs {
		if !doc.isSLO() {
			continue
		}
		sloIndex++
		name := strings.TrimSpace(doc.Metadata.Name)
		if name == "" && doc.Spec.Indicator != nil {
			name = strings.TrimSpace(doc.Spec.Indicator.Metadata.Name)
		}
		if name == "" {
			name = fmt.Sprintf("slo-%d", sloIndex)
		}
		refs := sloRefs(doc, sliRefs, referenced)
		consumers = append(consumers, graph.Consumer{
			ID:     uniqueID(seen, "openslo:"+sanitize(name)),
			Kind:   graph.KindSLO,
			Source: "openslo",
			Refs:   refs,
		})
	}
	for name, refs := range sliRefs {
		if referenced[name] {
			continue
		}
		label := name
		if strings.TrimSpace(label) == "" {
			label = "sli"
		}
		consumers = append(consumers, graph.Consumer{
			ID:     uniqueID(seen, "openslo:"+sanitize(label)),
			Kind:   graph.KindSLO,
			Source: "openslo",
			Refs:   refs,
		})
	}
	return consumers
}

func sloRefs(doc specDoc, sliRefs map[string][]graph.Ref, referenced map[string]bool) []graph.Ref {
	var refs []graph.Ref
	if doc.Spec.Indicator != nil {
		refs = bodyRefs(doc.sliBody())
	}
	refName := strings.TrimSpace(doc.Spec.IndicatorRef)
	if refName == "" {
		if doc.Spec.Indicator == nil {
			return []graph.Ref{everyMetric()}
		}
		return refs
	}
	referenced[refName] = true
	found, ok := sliRefs[refName]
	if !ok {
		return mergeRefs(refs, everyMetric())
	}
	return mergeRefs(refs, found...)
}

func bodyRefs(body sliBody) []graph.Ref {
	if body.RatioMetric == nil && body.ThresholdMetric == nil {
		return []graph.Ref{everyMetric()}
	}
	var refs []graph.Ref
	unknown := false
	add := func(src metricSource) {
		more, every := sourceRefs(src)
		if every {
			unknown = true
		}
		refs = mergeRefs(refs, more...)
	}
	if body.RatioMetric != nil {
		if body.RatioMetric.Good != nil {
			add(body.RatioMetric.Good.MetricSource)
		}
		if body.RatioMetric.Bad != nil {
			add(body.RatioMetric.Bad.MetricSource)
		}
		if body.RatioMetric.Total != nil {
			add(body.RatioMetric.Total.MetricSource)
		}
	}
	if body.ThresholdMetric != nil {
		add(body.ThresholdMetric.MetricSource)
	}
	if unknown {
		refs = mergeRefs(refs, everyMetric())
	}
	return refs
}

func sourceRefs(src metricSource) ([]graph.Ref, bool) {
	kind := strings.ToLower(strings.TrimSpace(src.Type))
	switch kind {
	case "", "prometheus":
		return exprRefs(src.Spec.Query), false
	default:
		if _, skip := nonProm[kind]; skip {
			return nil, false
		}
		return nil, true
	}
}

func exprRefs(query string) []graph.Ref {
	query = strings.TrimSpace(windowPattern.ReplaceAllString(query, "5m"))
	if query == "" {
		return []graph.Ref{everyMetric()}
	}
	refs, err := promql.Refs(query)
	if err != nil || len(refs) == 0 {
		return []graph.Ref{everyMetric()}
	}
	return refs
}

// nonProm lists metric source types that do not query Prometheus.
// An empty type is still parsed. An unknown type counts as every metric.
var nonProm = map[string]struct{}{
	"datadog":       {},
	"cloudwatch":    {},
	"newrelic":      {},
	"dynatrace":     {},
	"appdynamics":   {},
	"elasticsearch": {},
	"graphite":      {},
	"splunk":        {},
	"lightstep":     {},
	"pingdom":       {},
	"instana":       {},
}

func mergeRefs(base []graph.Ref, more ...graph.Ref) []graph.Ref {
	type key struct {
		name    string
		pattern string
	}
	order := make([]key, 0, len(base)+len(more))
	acc := map[key]graph.Ref{}
	add := func(ref graph.Ref) {
		k := key{ref.Name, ref.NamePattern}
		old, ok := acc[k]
		if !ok {
			order = append(order, k)
			acc[k] = ref
			return
		}
		if ref.AllLabels {
			old.AllLabels = true
		}
		if len(ref.Labels) > 0 {
			old.Labels = union(old.Labels, ref.Labels)
		}
		acc[k] = old
	}
	for _, ref := range base {
		add(ref)
	}
	for _, ref := range more {
		add(ref)
	}
	out := make([]graph.Ref, 0, len(order))
	for _, k := range order {
		out = append(out, acc[k])
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Name != out[j].Name {
			return out[i].Name < out[j].Name
		}
		return out[i].NamePattern < out[j].NamePattern
	})
	return out
}

func union(a, b []string) []string {
	seen := map[string]struct{}{}
	for _, s := range a {
		if s != "" {
			seen[s] = struct{}{}
		}
	}
	for _, s := range b {
		if s != "" {
			seen[s] = struct{}{}
		}
	}
	if len(seen) == 0 {
		return nil
	}
	out := make([]string, 0, len(seen))
	for s := range seen {
		out = append(out, s)
	}
	sort.Strings(out)
	return out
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
