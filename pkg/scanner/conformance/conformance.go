// Package conformance checks a scanner against a corpus expected file.
//
// An expected file lists metric names and labels that must be reported.
// Extra metrics and extra labels are fine. A missing name, a missing
// label, or a missing all-labels mark is a failure. A name pattern does
// not stand in for a concrete metric name.
package conformance

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/Coder-s-OG-s/telesift/pkg/graph"
)

// Expected is one metric a scanner must report.
type Expected struct {
	Name      string   `json:"name"`
	Labels    []string `json:"labels"`
	AllLabels bool     `json:"allLabels"`
}

// File is the JSON next to a corpus input.
type File struct {
	Refs []Expected `json:"refs"`
}

// ExpectedSuffix ends the name of the expected file next to a corpus input.
const ExpectedSuffix = ".expected.json"

// Inputs lists the corpus inputs in dir whose extension is one of exts,
// sorted by name. Expected files are skipped. An input with no sibling
// expected file is an error, so a new corpus file can't go unchecked.
func Inputs(dir string, exts ...string) ([]string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	var inputs []string
	var missing []error
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || strings.HasSuffix(name, ExpectedSuffix) || !hasExt(name, exts) {
			continue
		}
		input := filepath.Join(dir, name)
		if _, err := os.Stat(expectedPath(input)); err != nil {
			missing = append(missing, fmt.Errorf("conformance: %s has no %s: %w", input, ExpectedSuffix, err))
			continue
		}
		inputs = append(inputs, input)
	}
	if err := errors.Join(missing...); err != nil {
		return nil, err
	}
	if len(inputs) == 0 {
		return nil, fmt.Errorf("conformance: no inputs in %s", dir)
	}
	sort.Strings(inputs)
	return inputs, nil
}

func hasExt(name string, exts []string) bool {
	ext := filepath.Ext(name)
	for _, want := range exts {
		if strings.EqualFold(ext, want) {
			return true
		}
	}
	return false
}

func expectedPath(inputPath string) string {
	return strings.TrimSuffix(inputPath, filepath.Ext(inputPath)) + ExpectedSuffix
}

// Check reads the sibling `<name>.expected.json` for inputPath and compares
// it to consumers.
func Check(inputPath string, consumers []graph.Consumer) error {
	expected := expectedPath(inputPath)
	data, err := os.ReadFile(expected)
	if err != nil {
		return err
	}
	var want File
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&want); err != nil {
		return fmt.Errorf("conformance: %s: %w", expected, err)
	}
	return CheckRefs(inputPath, consumers, want)
}

// CheckRefs reports every expected ref that no consumer covers.
// The error names file for each miss.
func CheckRefs(file string, consumers []graph.Consumer, want File) error {
	var misses []error
	for _, exp := range want.Refs {
		if !covered(consumers, exp) {
			misses = append(misses, &Miss{File: file, Expected: exp})
		}
	}
	return errors.Join(misses...)
}

// Miss is one expected ref that no consumer reported.
type Miss struct {
	File     string
	Expected Expected
}

// Error names the file, the metric and the labels that were missed.
func (m *Miss) Error() string {
	return fmt.Sprintf("conformance: %s: missing %s labels %v allLabels=%v", m.File, m.Expected.Name, m.Expected.Labels, m.Expected.AllLabels)
}

func covered(consumers []graph.Consumer, want Expected) bool {
	if want.Name == "" {
		return false
	}
	for _, consumer := range consumers {
		for _, ref := range consumer.Refs {
			if ref.Name != want.Name {
				continue
			}
			if want.AllLabels && !ref.AllLabels {
				continue
			}
			if labelsCovered(ref, want.Labels) {
				return true
			}
		}
	}
	return false
}

func labelsCovered(ref graph.Ref, labels []string) bool {
	if ref.AllLabels {
		return true
	}
	have := map[string]struct{}{}
	for _, label := range ref.Labels {
		have[label] = struct{}{}
	}
	for _, label := range labels {
		if _, ok := have[label]; !ok {
			return false
		}
	}
	return true
}
