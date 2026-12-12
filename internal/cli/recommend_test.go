package cli

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Coder-s-OG-s/telesift/pkg/graph"
)

func runSplit(t *testing.T, args ...string) (stdout, stderr string, err error) {
	t.Helper()
	cmd := NewRootCommand()
	var out, errb bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetErr(&errb)
	cmd.SetArgs(args)
	err = cmd.Execute()
	return out.String(), errb.String(), err
}

// recommendGraph is a graph with one unused metric and one used metric whose
// "pod" label no consumer reads. "up" is present and must stay protected.
func recommendGraph(t *testing.T) string {
	t.Helper()
	g := graph.New()
	g.AddMetric(graph.Metric{Name: "http_requests_total", Series: 100, Labels: map[string]int64{"pod": 50, "code": 5}})
	g.AddMetric(graph.Metric{Name: "unused_metric", Series: 7})
	g.AddMetric(graph.Metric{Name: "up", Series: 3})
	if err := g.AddConsumer(graph.Consumer{
		ID:     "promrules:alerts.yaml/http/HighErrorRate",
		Kind:   graph.KindAlertRule,
		Source: "promrules",
		Refs: []graph.Ref{{
			Signal: graph.SignalMetric,
			Name:   "http_requests_total",
			Labels: []string{"code"},
		}},
	}); err != nil {
		t.Fatal(err)
	}

	path := filepath.Join(t.TempDir(), "graph.json")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := g.WriteJSON(f); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestRecommendRequiresGraph(t *testing.T) {
	_, _, err := runSplit(t, "recommend")
	if err == nil || !strings.Contains(err.Error(), "--from is required") {
		t.Fatalf("err = %v, want --from required", err)
	}
}

func TestRecommendOTelPolicyStdout(t *testing.T) {
	stdout, stderr, err := runSplit(t, "recommend", "--from", recommendGraph(t))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(stdout, `"exact": "unused_metric"`) || !strings.Contains(stdout, `"keep": false`) {
		t.Errorf("stdout is not an OpenTelemetry drop policy:\n%s", stdout)
	}
	if strings.Contains(stdout, "http_requests_total") || strings.Contains(stdout, `"exact": "up"`) {
		t.Errorf("stdout drops a used or protected metric:\n%s", stdout)
	}
	if strings.Contains(stdout, "Wrote") {
		t.Errorf("summary leaked onto stdout:\n%s", stdout)
	}
	if !strings.Contains(stderr, "Wrote 1 recommendation(s), skipped 1") {
		t.Errorf("stderr = %q", stderr)
	}
}

func TestRecommendPromRelabelStdout(t *testing.T) {
	stdout, stderr, err := runSplit(t, "recommend", "--from", recommendGraph(t), "--format", "promrelabel")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(stdout, `regex: "unused_metric"`) || !strings.Contains(stdout, "action: drop") {
		t.Errorf("stdout:\n%s", stdout)
	}
	if strings.Contains(stdout, "http_requests_total") || strings.Contains(stdout, `regex: "up"`) {
		t.Errorf("stdout drops a used or protected metric:\n%s", stdout)
	}
	if !strings.Contains(stdout, "Skipped drop-label-http-requests-total-pod") {
		t.Errorf("skipped label recommendation was not recorded:\n%s", stdout)
	}
	if !strings.Contains(stderr, "Wrote 1 recommendation(s), skipped 1") {
		t.Errorf("stderr = %q", stderr)
	}
}

func TestRecommendWritesDirectory(t *testing.T) {
	from := recommendGraph(t)
	for _, tt := range []struct {
		format string
		file   string
		want   string
	}{
		{"otelpolicy", "drop-metric-unused-metric.json", `"exact": "unused_metric"`},
		{"PromRelabel", "metric_relabel_configs.yaml", `regex: "unused_metric"`},
	} {
		t.Run(tt.format, func(t *testing.T) {
			dir := filepath.Join(t.TempDir(), "out")
			stdout, stderr, err := runSplit(t, "recommend", "--from", from, "--format", tt.format, "--output", dir)
			if err != nil {
				t.Fatal(err)
			}
			if stdout != "" {
				t.Errorf("stdout = %q, want empty", stdout)
			}
			path := filepath.Join(dir, tt.file)
			b, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(string(b), tt.want) {
				t.Errorf("file %s:\n%s", path, b)
			}
			if !strings.Contains(stderr, path) || !strings.Contains(stderr, "Wrote 1 recommendation(s), skipped 1") {
				t.Errorf("stderr = %q", stderr)
			}
		})
	}
}

// --protect replaces the built-in list, the same way it does for scan, so
// "up" has to be listed again to stay protected.
func TestRecommendProtectReplacesDefaults(t *testing.T) {
	stdout, stderr, err := runSplit(t, "recommend", "--from", recommendGraph(t), "--format", "promrelabel", "--protect", "unused_metric", "--protect", "up")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(stdout, "unused_metric") || strings.Contains(stdout, "action: drop") {
		t.Errorf("protected metric was still dropped:\n%s", stdout)
	}
	if !strings.Contains(stderr, "Wrote 0 recommendation(s), skipped 1") {
		t.Errorf("stderr = %q", stderr)
	}

	stdout, _, err = runSplit(t, "recommend", "--from", recommendGraph(t), "--format", "promrelabel", "--protect", "unused_metric")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(stdout, `regex: "up"`) {
		t.Errorf("up is not in this protect list and should be dropped:\n%s", stdout)
	}
}

func TestRecommendProtectFromConfig(t *testing.T) {
	cfg := filepath.Join(t.TempDir(), "telesift.yaml")
	if err := os.WriteFile(cfg, []byte("recommend:\n  protect:\n    - unused_metric\n    - up\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	stdout, _, err := runSplit(t, "recommend", "--config", cfg, "--from", recommendGraph(t), "--format", "promrelabel")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(stdout, "action: drop") {
		t.Errorf("recommend.protect from telesift.yaml was ignored:\n%s", stdout)
	}
}

func TestRecommendRejectsBadInput(t *testing.T) {
	graphPath := recommendGraph(t)
	tests := []struct {
		name string
		args []string
	}{
		{"missing file", []string{"recommend", "--from", filepath.Join(t.TempDir(), "missing.json")}},
		{"bad format", []string{"recommend", "--from", graphPath, "--format", "toml"}},
		{"bad protect", []string{"recommend", "--from", graphPath, "--protect", "("}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			stdout, _, err := runSplit(t, tt.args...)
			if err == nil {
				t.Fatal("want error")
			}
			if stdout != "" {
				t.Errorf("stdout = %q, want empty on failure", stdout)
			}
		})
	}
}
