// Package promquerylog scans a Prometheus query log for metrics and labels
// that ad-hoc queries use.
//
// Prometheus writes one JSON object per line when global.query_log_file is
// set. The query is params.query. The time is ts, and params.end is used
// when ts is missing. Queries older than the window are dropped. The
// default window is 30 days. A line with no usable time is kept, because
// it may still be inside the window.
//
// The same query text is one consumer, even when it was run more than
// once. Queries telesift itself records while building an inventory carry
// the comment "# telesift:inventory" and are ignored. Rule evaluations
// stay: they are real uses.
//
// A line that is not JSON is counted and skipped. It does not stop the
// scan and it does not hide the queries that did parse. A file that
// cannot be opened counts as every metric, so a missing log is never
// treated as "no queries".
package promquerylog

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/Coder-s-OG-s/telesift/pkg/graph"
	"github.com/Coder-s-OG-s/telesift/pkg/promql"
	"github.com/Coder-s-OG-s/telesift/pkg/scanner/files"
)

// logFiles are the files this scanner reads from a directory.
var logFiles = files.Kind{Exts: []string{".log", ".jsonl"}, Empty: "no query logs"}

const (
	defaultWindow = 30 * 24 * time.Hour
	maxLineSize   = 10 << 20
	// inventoryMarker marks queries telesift ran to build an inventory.
	// Those queries are not someone else's use of the data.
	inventoryMarker = "# telesift:inventory"
)

// FileError is a query log that could not be opened or read.
type FileError struct {
	// Path is the file, directory, or glob that failed.
	Path string
	// Err is the read error.
	Err error
}

// Error returns the path and the underlying error.
func (e *FileError) Error() string {
	return e.Path + ": " + e.Err.Error()
}

// Unwrap returns the underlying error.
func (e *FileError) Unwrap() error { return e.Err }

// MalformedError counts query log lines that were not JSON objects.
// The scan still returns every query it could read.
type MalformedError struct {
	// Path is the file that contained the lines.
	Path string
	// Count is the number of lines that were skipped.
	Count int
}

// Error returns the path and the number of bad lines.
func (e *MalformedError) Error() string {
	return fmt.Sprintf("%s: %d malformed lines", e.Path, e.Count)
}

// Scanner reads Prometheus query logs.
type Scanner struct {
	paths  []string
	now    time.Time
	window time.Duration
}

// New returns a scanner for the given files, directories and globs.
// A directory is walked for .log and .jsonl files. A pattern may contain
// * and **, where ** crosses directories. The window is the last 30 days.
func New(paths ...string) *Scanner {
	return &Scanner{paths: append([]string(nil), paths...)}
}

// WithNow returns a scanner that treats now as the current time.
// The receiver is not modified.
func (s *Scanner) WithNow(now time.Time) *Scanner {
	next := s.clone()
	next.now = now
	return next
}

// WithWindow returns a scanner that keeps queries inside window.
// A window of zero uses the default of 30 days. The receiver is not modified.
func (s *Scanner) WithWindow(window time.Duration) *Scanner {
	next := s.clone()
	next.window = window
	return next
}

func (s *Scanner) clone() *Scanner {
	next := *s
	next.paths = append([]string(nil), s.paths...)
	return &next
}

// Name implements scanner.Scanner.
func (*Scanner) Name() string { return "promquerylog" }

// Scan reads every configured file. Consumers are deduplicated by query
// text. A non-nil error means the scan is incomplete: some lines were
// malformed, or a file could not be read.
func (s *Scanner) Scan(ctx context.Context) ([]graph.Consumer, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	now := s.now
	if now.IsZero() {
		now = time.Now()
	}
	cutoff := now.Add(-s.windowOrDefault())

	var consumers []graph.Consumer
	var failures []error
	seenQuery := map[string]struct{}{}
	seenID := map[string]int{}

	for _, pattern := range s.paths {
		if err := ctx.Err(); err != nil {
			return sorted(consumers), errors.Join(append(failures, err)...)
		}
		matched, err := files.Expand(pattern, logFiles)
		if err != nil {
			failures = append(failures, &FileError{Path: pattern, Err: err})
			consumers = append(consumers, unmatched(pattern, seenID))
			continue
		}
		for _, file := range matched {
			if err := ctx.Err(); err != nil {
				return sorted(consumers), errors.Join(append(failures, err)...)
			}
			found, malformed, ferr := scanFile(ctx, file, cutoff, seenQuery, seenID)
			consumers = append(consumers, found...)
			if malformed > 0 {
				failures = append(failures, &MalformedError{Path: file, Count: malformed})
			}
			if ferr != nil {
				failures = append(failures, ferr)
				if errors.Is(ferr, context.Canceled) || errors.Is(ferr, context.DeadlineExceeded) {
					return sorted(consumers), errors.Join(failures...)
				}
			}
		}
	}

	return sorted(consumers), errors.Join(failures...)
}

func (s *Scanner) windowOrDefault() time.Duration {
	if s.window <= 0 {
		return defaultWindow
	}
	return s.window
}

func sorted(consumers []graph.Consumer) []graph.Consumer {
	sort.Slice(consumers, func(i, j int) bool { return consumers[i].ID < consumers[j].ID })
	return consumers
}

func scanFile(ctx context.Context, path string, cutoff time.Time, seenQuery map[string]struct{}, seenID map[string]int) ([]graph.Consumer, int, error) {
	f, err := os.Open(path)
	if err != nil {
		return []graph.Consumer{unmatched(path, seenID)}, 0, &FileError{Path: path, Err: err}
	}
	defer func() { _ = f.Close() }() // read-only: a close error can't lose data

	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 64*1024), maxLineSize)
	var consumers []graph.Consumer
	malformed := 0
	for sc.Scan() {
		if err := ctx.Err(); err != nil {
			return consumers, malformed, err
		}
		line := bytes.TrimSpace(sc.Bytes())
		if len(line) == 0 {
			continue
		}
		consumer, kind := parseLine(line, cutoff, seenQuery, seenID)
		switch kind {
		case lineBad:
			malformed++
		case lineKeep:
			consumers = append(consumers, consumer)
		}
	}
	if err := sc.Err(); err != nil {
		return append(consumers, unmatched(path, seenID)), malformed, &FileError{Path: path, Err: err}
	}
	return consumers, malformed, nil
}

type lineStatus int

const (
	lineSkip lineStatus = iota
	lineKeep
	lineBad
)

func parseLine(line []byte, cutoff time.Time, seenQuery map[string]struct{}, seenID map[string]int) (graph.Consumer, lineStatus) {
	var row struct {
		TS     string `json:"ts"`
		Params struct {
			Query string `json:"query"`
			End   string `json:"end"`
		} `json:"params"`
	}
	if err := json.Unmarshal(line, &row); err != nil || strings.TrimSpace(row.Params.Query) == "" {
		return graph.Consumer{}, lineBad
	}
	query := row.Params.Query
	if strings.Contains(query, inventoryMarker) {
		return graph.Consumer{}, lineSkip
	}
	if !inWindow(row.TS, row.Params.End, cutoff) {
		return graph.Consumer{}, lineSkip
	}
	if _, ok := seenQuery[query]; ok {
		return graph.Consumer{}, lineSkip
	}
	seenQuery[query] = struct{}{}

	refs, err := promql.Refs(query)
	if err != nil {
		refs = []graph.Ref{everyMetric()}
	}
	return graph.Consumer{
		ID:     uniqueID(seenID, "promquerylog:"+shortHash(query)),
		Kind:   graph.KindQuery,
		Source: "promquerylog",
		Refs:   refs,
	}, lineKeep
}

func inWindow(ts, end string, cutoff time.Time) bool {
	if t, ok := parseTime(ts); ok {
		return !t.Before(cutoff)
	}
	if t, ok := parseTime(end); ok {
		return !t.Before(cutoff)
	}
	return true
}

func parseTime(value string) (time.Time, bool) {
	value = strings.TrimSpace(value)
	if value == "" {
		return time.Time{}, false
	}
	layouts := []string{
		time.RFC3339Nano,
		time.RFC3339,
		"2006-01-02T15:04:05.000Z07:00",
	}
	for _, layout := range layouts {
		if t, err := time.Parse(layout, value); err == nil {
			return t, true
		}
	}
	return time.Time{}, false
}

func shortHash(query string) string {
	sum := sha256.Sum256([]byte(query))
	return hex.EncodeToString(sum[:6])
}

func unmatched(path string, seen map[string]int) graph.Consumer {
	return graph.Consumer{
		ID:     uniqueID(seen, "promquerylog:"+displayPath(path)),
		Kind:   graph.KindQuery,
		Source: "promquerylog",
		Refs:   []graph.Ref{everyMetric()},
	}
}

func everyMetric() graph.Ref {
	return graph.Ref{Signal: graph.SignalMetric, NamePattern: ".+", AllLabels: true}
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
