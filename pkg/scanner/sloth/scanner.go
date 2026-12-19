// Package sloth scans Sloth SLO specs for the metrics those SLOs use.
//
// It reads prometheus/v1 documents and PrometheusServiceLevel resources.
// Queries come from sli.events.errorQuery, sli.events.totalQuery and
// sli.raw.errorRatioQuery. The {{.window}} placeholder is replaced with 5m
// before pkg/promql parses the query. The duration does not change which
// series the SLO reads.
//
// Each SLO is one slo consumer. A query that cannot be parsed counts as
// every metric, and the queries that did parse are kept. An SLO with no
// query counts as every metric too, so a plugin SLO is not treated as
// unused. A file that cannot be read or parsed counts as every metric, and
// the other files are still returned.
package sloth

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
var specFiles = files.Kind{Exts: []string{".yaml", ".yml"}, Empty: "no sloth specs"}

// windowPattern matches the range placeholder Sloth substitutes when it
// generates recording rules.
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

// Scanner reads Sloth specs.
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
func (*Scanner) Name() string { return "sloth" }

// Scan reads every configured file. On a partial failure the returned
// consumers are still usable: parsed SLOs are exact, and each failed file
// counts as using every metric.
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
		matched, err := files.Expand(pattern, specFiles)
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
	dec := yaml.NewDecoder(bytes.NewReader(data))
	var consumers []graph.Consumer
	sawDoc := false
	sawSloth := false
	for {
		var doc specDoc
		err := dec.Decode(&doc)
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return []graph.Consumer{unmatched(path, seen)}, &FileError{Path: path, Err: err}
		}
		sawDoc = true
		if !doc.isSloth() {
			continue
		}
		sawSloth = true
		consumers = append(consumers, doc.consumers(seen)...)
	}
	if sawDoc && !sawSloth {
		return []graph.Consumer{unmatched(path, seen)}, &FileError{Path: path, Err: errors.New("not a sloth spec")}
	}
	return consumers, nil
}

func unmatched(path string, seen map[string]int) graph.Consumer {
	return graph.Consumer{
		ID:     uniqueID(seen, "sloth:"+displayPath(path)),
		Kind:   graph.KindSLO,
		Source: "sloth",
		Refs:   []graph.Ref{everyMetric()},
	}
}

func everyMetric() graph.Ref {
	return graph.Ref{Signal: graph.SignalMetric, NamePattern: ".+", AllLabels: true}
}

type specDoc struct {
	Version  string    `yaml:"version"`
	Kind     string    `yaml:"kind"`
	Service  string    `yaml:"service"`
	SLOs     []sloSpec `yaml:"slos"`
	Metadata struct {
		Name string `yaml:"name"`
	} `yaml:"metadata"`
	Spec struct {
		Service string    `yaml:"service"`
		SLOs    []sloSpec `yaml:"slos"`
	} `yaml:"spec"`
}

type sloSpec struct {
	Name string `yaml:"name"`
	SLI  struct {
		Events struct {
			ErrorQuery string `yaml:"errorQuery"`
			TotalQuery string `yaml:"totalQuery"`
		} `yaml:"events"`
		Raw struct {
			ErrorRatioQuery string `yaml:"errorRatioQuery"`
		} `yaml:"raw"`
	} `yaml:"sli"`
}

func (d specDoc) isSloth() bool {
	if strings.Contains(strings.ToLower(d.Version), "prometheus/") {
		return true
	}
	if d.Kind == "PrometheusServiceLevel" {
		return true
	}
	return len(d.SLOs) > 0 || len(d.Spec.SLOs) > 0
}

func (d specDoc) consumers(seen map[string]int) []graph.Consumer {
	service := firstNonEmpty(d.Service, d.Spec.Service, d.Metadata.Name, "service")
	slos := d.Spec.SLOs
	if len(slos) == 0 {
		slos = d.SLOs
	}
	out := make([]graph.Consumer, 0, len(slos))
	for i, slo := range slos {
		name := firstNonEmpty(slo.Name, fmt.Sprintf("slo-%d", i+1))
		out = append(out, graph.Consumer{
			ID:     uniqueID(seen, "sloth:"+sanitize(service)+"/"+sanitize(name)),
			Kind:   graph.KindSLO,
			Source: "sloth",
			Refs:   sloRefs(slo),
		})
	}
	return out
}

func sloRefs(slo sloSpec) []graph.Ref {
	queries := nonEmpty(
		slo.SLI.Events.ErrorQuery,
		slo.SLI.Events.TotalQuery,
		slo.SLI.Raw.ErrorRatioQuery,
	)
	if len(queries) == 0 {
		return []graph.Ref{everyMetric()}
	}
	var refs []graph.Ref
	failed := false
	for _, query := range queries {
		more, err := promql.Refs(replaceWindow(query))
		if err != nil {
			failed = true
			continue
		}
		refs = mergeRefs(refs, more...)
	}
	if failed {
		refs = mergeRefs(refs, everyMetric())
	}
	if len(refs) == 0 {
		return []graph.Ref{everyMetric()}
	}
	return refs
}

func replaceWindow(query string) string {
	return windowPattern.ReplaceAllString(query, "5m")
}

func nonEmpty(values ...string) []string {
	var out []string
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			out = append(out, value)
		}
	}
	return out
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return strings.TrimSpace(value)
		}
	}
	return ""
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
