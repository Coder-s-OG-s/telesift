// Package promrules scans Prometheus rule files for the metrics and labels
// they use.
//
// Alerting rules and recording rules are the consumers telesift must not
// miss: a missed alert can become a recommendation that silences it.
// Recording-rule inputs count as used even when nothing reads the recorded
// metric yet.
//
// Each rule's expr is turned into refs by pkg/promql. Label names read by
// alert templates, such as {{ $labels.instance }}, are added to those refs.
// PromQL passed to the template functions query, graphLink, and tableLink
// counts as used as well. A call whose argument is not a literal counts as
// every metric.
//
// A file that cannot be read or parsed, and a rule whose expression cannot
// be parsed, produces a reference that matches every metric and every label.
// Scan still returns the rules it could read, and the error names each file
// that failed, so one bad file does not hide the rest and is never treated
// as "no rules".
//
// WithAPI reads the same rules from Prometheus GET /api/v1/rules. A token
// comes from a string, a file, or an environment variable, and it is never
// written into an error. A failed API call counts as every metric, the same
// way an unreadable rule file does.
package promrules

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/prometheus/common/model"
	"github.com/prometheus/prometheus/model/rulefmt"

	"github.com/Coder-s-OG-s/telesift/pkg/graph"
	"github.com/Coder-s-OG-s/telesift/pkg/promql"
	"github.com/Coder-s-OG-s/telesift/pkg/scanner/files"
)

// ruleFiles are the files this scanner reads from a directory.
var ruleFiles = files.Kind{Exts: []string{".yaml", ".yml"}, Empty: "no rule files"}

// FileError is a rule file that could not be read or parsed.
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

// Scanner reads Prometheus rule files and, with WithAPI, GET /api/v1/rules.
type Scanner struct {
	paths []string

	apiURL     string
	bearer     string
	tokenFile  string
	tokenEnv   string
	basicUser  string
	basicPass  string
	timeout    time.Duration
	httpClient *http.Client
	headers    map[string]string
	source     string
}

// New returns a scanner for the given files, directories and globs.
// A directory is walked for .yaml and .yml files. A pattern may contain
// * and **, where ** crosses directories.
func New(paths ...string) *Scanner {
	return &Scanner{paths: append([]string(nil), paths...)}
}

// Name implements scanner.Scanner.
func (*Scanner) Name() string { return "promrules" }

// Scan reads every configured file and, when WithAPI is set, GET /api/v1/rules.
// On a partial failure the returned consumers are still usable: parsed rules
// are exact, and each failed file, expression, or API call counts as using
// every metric.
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
		matched, err := files.Expand(pattern, ruleFiles)
		if err != nil {
			failures = append(failures, &FileError{Path: pattern, Err: err})
			consumers = append(consumers, unmatchedFile(pattern, seen))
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
			var ferr *FileError
			if errors.As(err, &ferr) {
				failures = append(failures, ferr)
			} else {
				failures = append(failures, &FileError{Path: "prometheus", Err: err})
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
	// UTF-8 validation accepts every metric and label name Prometheus 3 can
	// store. Logs from the parser are discarded: errors come back in errs.
	groups, errs := rulefmt.ParseFile(path, false, model.UTF8Validation, promql.NewParser(), slog.New(slog.DiscardHandler))
	if groups == nil {
		err := errors.New("could not parse rule file")
		if len(errs) > 0 {
			err = errors.Join(errs...)
		}
		return []graph.Consumer{unmatchedFile(path, seen)}, &FileError{Path: path, Err: err}
	}

	var consumers []graph.Consumer
	for gi, group := range groups.Groups {
		groupName := group.Name
		if groupName == "" {
			groupName = fmt.Sprintf("group-%d", gi+1)
		}
		for ri, rule := range group.Rules {
			consumers = append(consumers, ruleConsumer(path, groupName, ri, rule, seen))
		}
	}
	if len(errs) == 0 {
		return consumers, nil
	}
	return consumers, &FileError{Path: path, Err: errors.Join(errs...)}
}

func ruleConsumer(path, group string, index int, rule rulefmt.Rule, seen map[string]int) graph.Consumer {
	kind := graph.KindAlertRule
	name := rule.Alert
	if rule.Alert == "" && rule.Record != "" {
		kind = graph.KindRecordingRule
		name = rule.Record
	}
	if name == "" {
		name = fmt.Sprintf("rule-%d", index+1)
	}

	refs, err := promql.Refs(rule.Expr)
	if err != nil {
		refs = []graph.Ref{everyMetric()}
	}
	texts := templateTexts(rule)
	refs = append(refs, templateQueryRefs(texts)...)
	labels, all := templateLabels(texts...)
	refs = applyTemplate(refs, labels, all)

	return graph.Consumer{
		ID:     uniqueID(seen, "promrules:"+displayPath(path)+"/"+sanitize(group)+"/"+sanitize(name)),
		Kind:   kind,
		Source: "promrules",
		Refs:   refs,
	}
}

func unmatchedFile(path string, seen map[string]int) graph.Consumer {
	return graph.Consumer{
		ID:     uniqueID(seen, "promrules:"+displayPath(path)),
		Kind:   graph.KindAlertRule,
		Source: "promrules",
		Refs:   []graph.Ref{everyMetric()},
	}
}

func everyMetric() graph.Ref {
	return graph.Ref{Signal: graph.SignalMetric, NamePattern: ".+", AllLabels: true}
}

// templateQueryRefs reads PromQL embedded in alert templates. A call that
// cannot be read exactly matches every metric.
func templateQueryRefs(texts []string) []graph.Ref {
	exprs, all := templateQueries(texts...)
	var refs []graph.Ref
	for _, expr := range exprs {
		more, err := promql.Refs(expr)
		if err != nil {
			refs = append(refs, everyMetric())
			continue
		}
		for i := range more {
			more[i].AllLabels = true
		}
		refs = append(refs, more...)
	}
	if all {
		refs = append(refs, everyMetric())
	}
	return refs
}

func applyTemplate(refs []graph.Ref, labels []string, all bool) []graph.Ref {
	if len(refs) == 0 || (!all && len(labels) == 0) {
		return refs
	}
	out := make([]graph.Ref, len(refs))
	for i, ref := range refs {
		if all {
			ref.AllLabels = true
		}
		if len(labels) > 0 {
			ref.Labels = union(ref.Labels, labels)
		}
		out[i] = ref
	}
	return out
}

func templateTexts(rule rulefmt.Rule) []string {
	texts := make([]string, 0, len(rule.Labels)+len(rule.Annotations))
	for _, v := range rule.Labels {
		texts = append(texts, v)
	}
	for _, v := range rule.Annotations {
		texts = append(texts, v)
	}
	return texts
}

func union(a, b []string) []string {
	seen := map[string]struct{}{}
	for _, s := range append(append([]string{}, a...), b...) {
		if s != "" {
			seen[s] = struct{}{}
		}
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
