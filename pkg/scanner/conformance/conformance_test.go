package conformance

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Coder-s-OG-s/telesift/pkg/graph"
)

func TestBrokenScannerFails(t *testing.T) {
	consumers := []graph.Consumer{{
		ID: "broken",
		Refs: []graph.Ref{{
			Signal: graph.SignalMetric,
			Name:   "up",
			Labels: []string{"job"},
		}},
	}}
	want := File{Refs: []Expected{{
		Name:      "node_cpu_seconds_total",
		Labels:    []string{"cpu", "mode"},
		AllLabels: true,
	}}}
	err := CheckRefs("testdata/corpus/promrules/node_exporter.yaml", consumers, want)
	if err == nil {
		t.Fatal("broken scanner passed")
	}
	msg := err.Error()
	if !strings.Contains(msg, "node_exporter.yaml") || !strings.Contains(msg, "node_cpu_seconds_total") || !strings.Contains(msg, "cpu") {
		t.Fatalf("error: %v", err)
	}
}

func TestExtraRefsAreFine(t *testing.T) {
	consumers := []graph.Consumer{{
		Refs: []graph.Ref{
			{Signal: graph.SignalMetric, Name: "node_cpu_seconds_total", Labels: []string{"cpu", "job", "mode"}, AllLabels: true},
			{Signal: graph.SignalMetric, Name: "up", AllLabels: true},
		},
	}}
	want := File{Refs: []Expected{{
		Name:      "node_cpu_seconds_total",
		Labels:    []string{"cpu", "mode"},
		AllLabels: true,
	}}}
	if err := CheckRefs("node_exporter.yaml", consumers, want); err != nil {
		t.Fatal(err)
	}
}

func TestPatternDoesNotCoverAName(t *testing.T) {
	consumers := []graph.Consumer{{
		Refs: []graph.Ref{{
			Signal:      graph.SignalMetric,
			NamePattern: ".+",
			AllLabels:   true,
		}},
	}}
	err := CheckRefs("rules.yaml", consumers, File{Refs: []Expected{{Name: "up"}}})
	if err == nil || !strings.Contains(err.Error(), "rules.yaml") {
		t.Fatalf("err: %v", err)
	}
}

func TestAllLabelsCoversListedLabels(t *testing.T) {
	consumers := []graph.Consumer{{
		Refs: []graph.Ref{{Signal: graph.SignalMetric, Name: "up", AllLabels: true}},
	}}
	want := File{Refs: []Expected{{Name: "up", Labels: []string{"job", "instance"}, AllLabels: true}}}
	if err := CheckRefs("up.yaml", consumers, want); err != nil {
		t.Fatal(err)
	}
}

func TestCheckReadsExpectedFile(t *testing.T) {
	dir := t.TempDir()
	input := filepath.Join(dir, "rules.yaml")
	if err := os.WriteFile(input, []byte("groups: []\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	expected := filepath.Join(dir, "rules.expected.json")
	body := []byte(`{"refs":[{"name":"up","labels":["job"],"allLabels":false}]}`)
	if err := os.WriteFile(expected, body, 0o644); err != nil {
		t.Fatal(err)
	}
	consumers := []graph.Consumer{{
		Refs: []graph.Ref{{Signal: graph.SignalMetric, Name: "up", Labels: []string{"job", "instance"}}},
	}}
	if err := Check(input, consumers); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(expected, []byte(`{"nope":true}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := Check(input, consumers); err == nil || !strings.Contains(err.Error(), "rules.expected.json") {
		t.Fatalf("bad expected file: %v", err)
	}
	if err := Check(filepath.Join(dir, "missing.yaml"), nil); err == nil {
		t.Fatal("missing expected file was accepted")
	}
}

func TestMissingAllLabelsFails(t *testing.T) {
	consumers := []graph.Consumer{{
		Refs: []graph.Ref{{Signal: graph.SignalMetric, Name: "up", Labels: []string{"job"}}},
	}}
	err := CheckRefs("up.yaml", consumers, File{Refs: []Expected{{Name: "up", Labels: []string{"job"}, AllLabels: true}}})
	if err == nil {
		t.Fatal("allLabels was not required")
	}
}
