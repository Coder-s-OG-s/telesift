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
//
// A file that cannot be read or parsed, and a rule whose expression cannot
// be parsed, produces a reference that matches every metric and every label.
// Scan still returns the rules it could read, and the error names each file
// that failed, so one bad file does not hide the rest and is never treated
// as "no rules".
package promrules

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/prometheus/prometheus/model/rulefmt"

	"github.com/Coder-s-OG-s/telesift/pkg/graph"
	"github.com/Coder-s-OG-s/telesift/pkg/promql"
)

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

// Scanner reads Prometheus rule files.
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
func (*Scanner) Name() string { return "promrules" }

// Scan reads every configured file. On a partial failure the returned
// consumers are still usable: parsed rules are exact, and each failed file
// or expression counts as using every metric.
func (s *Scanner) Scan(ctx context.Context) ([]graph.Consumer, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	var consumers []graph.Consumer
	var failures []*FileError
	seen := map[string]int{}

	for _, pattern := range s.paths {
		if err := ctx.Err(); err != nil {
			return consumers, err
		}
		files, err := expand(pattern)
		if err != nil {
			failures = append(failures, &FileError{Path: pattern, Err: err})
			consumers = append(consumers, unmatchedFile(pattern, seen))
			continue
		}
		for _, file := range files {
			if err := ctx.Err(); err != nil {
				return sorted(consumers), err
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
	groups, errs := rulefmt.ParseFile(path)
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

func ruleConsumer(path, group string, index int, rule rulefmt.RuleNode, seen map[string]int) graph.Consumer {
	kind := graph.KindAlertRule
	name := rule.Alert.Value
	if rule.Alert.Value == "" && rule.Record.Value != "" {
		kind = graph.KindRecordingRule
		name = rule.Record.Value
	}
	if name == "" {
		name = fmt.Sprintf("rule-%d", index+1)
	}

	refs, err := promql.Refs(rule.Expr.Value)
	if err != nil {
		refs = []graph.Ref{everyMetric()}
	}
	labels, all := templateLabels(templateTexts(rule)...)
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

func templateTexts(rule rulefmt.RuleNode) []string {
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

func expand(pattern string) ([]string, error) {
	if strings.Contains(pattern, "**") {
		return expandDoubleStar(pattern)
	}
	// Glob and Stat use the OS separator. Callers may pass slash paths.
	pattern = filepath.FromSlash(pattern)
	info, err := os.Stat(pattern)
	if err == nil && info.IsDir() {
		return yamlFiles(pattern)
	}
	if hasMeta(pattern) {
		matches, gerr := filepath.Glob(pattern)
		if gerr != nil {
			return nil, gerr
		}
		if len(matches) == 0 {
			return nil, errors.New("no files matched")
		}
		var files []string
		for _, match := range matches {
			info, serr := os.Stat(match)
			if serr != nil {
				return nil, serr
			}
			if info.IsDir() {
				found, yerr := yamlFiles(match)
				if yerr != nil {
					return nil, yerr
				}
				files = append(files, found...)
				continue
			}
			files = append(files, match)
		}
		sort.Strings(files)
		return files, nil
	}
	if err != nil {
		return nil, err
	}
	return []string{pattern}, nil
}

func yamlFiles(dir string) ([]string, error) {
	var files []string
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		switch strings.ToLower(filepath.Ext(path)) {
		case ".yaml", ".yml":
			files = append(files, path)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	if len(files) == 0 {
		return nil, errors.New("no rule files")
	}
	sort.Strings(files)
	return files, nil
}

func hasMeta(path string) bool {
	return strings.ContainsAny(path, "*?[")
}

func expandDoubleStar(pattern string) ([]string, error) {
	slash := filepath.ToSlash(pattern)
	root := "."
	if i := strings.Index(slash, "**"); i > 0 {
		root = strings.TrimSuffix(slash[:i], "/")
		if root == "" {
			root = "."
		}
	}
	var matches []string
	err := filepath.WalkDir(filepath.FromSlash(root), func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		if matchDoubleStar(slash, filepath.ToSlash(path)) {
			matches = append(matches, path)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	if len(matches) == 0 {
		return nil, errors.New("no files matched")
	}
	sort.Strings(matches)
	return matches, nil
}

func matchDoubleStar(pattern, path string) bool {
	return matchSegments(strings.Split(pattern, "/"), strings.Split(path, "/"))
}

func matchSegments(pattern, path []string) bool {
	for {
		if len(pattern) == 0 {
			return len(path) == 0
		}
		if pattern[0] == "**" {
			pattern = pattern[1:]
			if len(pattern) == 0 {
				return true
			}
			for i := 0; i <= len(path); i++ {
				if matchSegments(pattern, path[i:]) {
					return true
				}
			}
			return false
		}
		if len(path) == 0 {
			return false
		}
		ok, err := filepath.Match(pattern[0], path[0])
		if err != nil || !ok {
			return false
		}
		pattern = pattern[1:]
		path = path[1:]
	}
}
