package graph

import (
	"bytes"
	"reflect"
	"strings"
	"testing"
)

func TestJSONRoundTrip(t *testing.T) {
	want := newTestGraph(t)

	var buf bytes.Buffer
	if err := want.WriteJSON(&buf); err != nil {
		t.Fatal(err)
	}

	got, err := ReadJSON(&buf)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got.Metrics(), want.Metrics()) {
		t.Errorf("metrics after round trip:\n got %+v\nwant %+v", got.Metrics(), want.Metrics())
	}
	if !reflect.DeepEqual(got.Consumers(), want.Consumers()) {
		t.Errorf("consumers after round trip:\n got %+v\nwant %+v", got.Consumers(), want.Consumers())
	}
}

func TestWriteJSONIsStable(t *testing.T) {
	g := newTestGraph(t)

	var a, b bytes.Buffer
	if err := g.WriteJSON(&a); err != nil {
		t.Fatal(err)
	}
	if err := g.WriteJSON(&b); err != nil {
		t.Fatal(err)
	}
	if a.String() != b.String() {
		t.Error("two writes of the same graph differ")
	}
}

func TestWriteJSONEmptyGraph(t *testing.T) {
	var buf bytes.Buffer
	if err := New().WriteJSON(&buf); err != nil {
		t.Fatal(err)
	}
	want := "{\n  \"metrics\": [],\n  \"consumers\": []\n}\n"
	if buf.String() != want {
		t.Errorf("empty graph = %q, want %q", buf.String(), want)
	}
}

func TestReadJSONErrors(t *testing.T) {
	tests := map[string]string{
		"invalid JSON":       `{"metrics": [`,
		"unknown field":      `{"metrics": [], "consumers": [], "extra": 1}`,
		"empty metric name":  `{"metrics": [{"name": ""}], "consumers": []}`,
		"duplicate metric":   `{"metrics": [{"name": "a"}, {"name": "a"}], "consumers": []}`,
		"duplicate consumer": `{"metrics": [], "consumers": [{"id": "x"}, {"id": "x"}]}`,
		"empty consumer ID":  `{"metrics": [], "consumers": [{"id": ""}]}`,
	}
	for name, in := range tests {
		t.Run(name, func(t *testing.T) {
			if _, err := ReadJSON(strings.NewReader(in)); err == nil {
				t.Errorf("ReadJSON(%s): want error", in)
			}
		})
	}
}

func TestJSONKeepsMetricType(t *testing.T) {
	g := New()
	g.AddMetric(Metric{Name: "http_requests_total", Type: TypeCounter, Series: 3})
	g.AddMetric(Metric{Name: "untyped", Series: 1})

	var buf bytes.Buffer
	if err := g.WriteJSON(&buf); err != nil {
		t.Fatal(err)
	}
	if strings.Count(buf.String(), `"type"`) != 1 {
		t.Errorf("an unknown type should be omitted:\n%s", buf.String())
	}
	got, err := ReadJSON(&buf)
	if err != nil {
		t.Fatal(err)
	}
	if m, _ := got.Metric("http_requests_total"); m.Type != TypeCounter {
		t.Errorf("type after round trip = %q, want counter", m.Type)
	}
}
