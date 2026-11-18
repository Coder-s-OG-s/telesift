package graph

import "testing"

func newTestGraph(t *testing.T) *Graph {
	t.Helper()
	g := New()
	g.AddMetric(Metric{Name: "http_requests_total", Series: 100, Labels: map[string]int64{"pod": 50, "code": 5}})
	g.AddMetric(Metric{Name: "go_gc_duration_seconds", Series: 20})
	g.AddMetric(Metric{Name: "unused_metric", Series: 7})

	consumers := []Consumer{
		{ID: "alert/HighErrorRate", Kind: KindAlertRule, Source: "promrules", Refs: []Ref{
			{Signal: SignalMetric, Name: "http_requests_total", Labels: []string{"code"}},
		}},
		{ID: "dash/runtime", Kind: KindDashboard, Source: "grafana", Refs: []Ref{
			{Signal: SignalMetric, NamePattern: "go_.*"},
		}},
	}
	for _, c := range consumers {
		if err := g.AddConsumer(c); err != nil {
			t.Fatal(err)
		}
	}
	return g
}

func TestConsumersOf(t *testing.T) {
	g := newTestGraph(t)

	tests := []struct {
		metric string
		want   int
	}{
		{"http_requests_total", 1},
		{"go_gc_duration_seconds", 1},
		{"unused_metric", 0},
	}
	for _, tt := range tests {
		if got := len(g.ConsumersOf(tt.metric)); got != tt.want {
			t.Errorf("ConsumersOf(%q) = %d consumers, want %d", tt.metric, got, tt.want)
		}
	}
}

func TestLabelsUsed(t *testing.T) {
	g := newTestGraph(t)

	labels, all := g.LabelsUsed("http_requests_total")
	if all {
		t.Fatal("http_requests_total: all = true, want false")
	}
	if !labels["code"] || labels["pod"] {
		t.Errorf("http_requests_total: labels = %v, want only code", labels)
	}

	// A pattern match cannot tell which labels are read, so all labels count.
	if _, all := g.LabelsUsed("go_gc_duration_seconds"); !all {
		t.Error("go_gc_duration_seconds: all = false, want true for a pattern reference")
	}
}

func TestInvalidPatternCountsAsUsed(t *testing.T) {
	g := New()
	g.AddMetric(Metric{Name: "anything"})
	if err := g.AddConsumer(Consumer{ID: "q/1", Kind: KindQuery, Refs: []Ref{
		{Signal: SignalMetric, NamePattern: "(unclosed"},
	}}); err != nil {
		t.Fatal(err)
	}
	if len(g.ConsumersOf("anything")) != 1 {
		t.Error("an invalid pattern must count as a reference to every metric")
	}
}

func TestAddConsumerValidation(t *testing.T) {
	g := New()
	if err := g.AddConsumer(Consumer{}); err == nil {
		t.Error("empty ID: want error")
	}
	if err := g.AddConsumer(Consumer{ID: "a"}); err != nil {
		t.Fatal(err)
	}
	if err := g.AddConsumer(Consumer{ID: "a"}); err == nil {
		t.Error("duplicate ID: want error")
	}
}

func TestConsumerLabelsFor(t *testing.T) {
	c := Consumer{ID: "c", Refs: []Ref{
		{Signal: SignalMetric, Name: "m", Labels: []string{"pod", "code"}},
		{Signal: SignalMetric, Name: "m", Labels: []string{"code", "job"}},
		{Signal: SignalMetric, Name: "other", Labels: []string{"ignored"}},
	}}
	labels, all := c.LabelsFor("m")
	if all {
		t.Fatal("all = true, want false")
	}
	if want := []string{"code", "job", "pod"}; !equalStrings(labels, want) {
		t.Errorf("LabelsFor(m) = %v, want %v", labels, want)
	}
	if !c.References("m") || c.References("missing") {
		t.Error("References gives the wrong answer")
	}

	p := Consumer{ID: "p", Refs: []Ref{{Signal: SignalMetric, NamePattern: "m.*"}}}
	if _, all := p.LabelsFor("m_total"); !all {
		t.Error("a pattern reference must read all labels")
	}
}

func TestGraphMetric(t *testing.T) {
	g := newTestGraph(t)
	if m, ok := g.Metric("unused_metric"); !ok || m.Series != 7 {
		t.Errorf("Metric(unused_metric) = %+v, %v", m, ok)
	}
	if _, ok := g.Metric("missing"); ok {
		t.Error("Metric(missing) found a metric")
	}
}

func equalStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}
