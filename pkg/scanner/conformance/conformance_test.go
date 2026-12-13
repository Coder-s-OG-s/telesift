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

func TestInputs(t *testing.T) {
	dir := t.TempDir()
	for name, body := range map[string]string{
		"b.yaml":          "",
		"b.expected.json": `{"refs":[]}`,
		"a.yml":           "",
		"a.expected.json": `{"refs":[]}`,
		"notes.txt":       "",
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	got, err := Inputs(dir, ".yaml", ".yml")
	if err != nil {
		t.Fatal(err)
	}
	want := []string{filepath.Join(dir, "a.yml"), filepath.Join(dir, "b.yaml")}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("got %v, want %v", got, want)
	}

	// An expected file is never an input, even when inputs are JSON.
	if err := os.WriteFile(filepath.Join(dir, "c.json"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "c.expected.json"), []byte(`{"refs":[]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	json, err := Inputs(dir, ".json")
	if err != nil || len(json) != 1 || filepath.Base(json[0]) != "c.json" {
		t.Fatalf("json inputs: %v %v", json, err)
	}

	// An input with no expected file fails and is named.
	if err := os.WriteFile(filepath.Join(dir, "new.yaml"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Inputs(dir, ".yaml"); err == nil || !strings.Contains(err.Error(), "new.yaml") {
		t.Fatalf("missing expected file: %v", err)
	}

	// A directory with no inputs fails, so a wrong path can't pass.
	if _, err := Inputs(t.TempDir(), ".yaml"); err == nil {
		t.Fatal("empty directory passed")
	}
}
