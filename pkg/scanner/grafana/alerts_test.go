package grafana

import (
	"context"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/Coder-s-OG-s/telesift/pkg/graph"
)

// alertRulesJSON has one rule per case the scanner must handle.
const alertRulesJSON = `[
  {"uid": "high-errors", "title": "High error rate", "data": [
    {"refId": "A", "datasourceUid": "prom", "model": {
      "datasource": {"type": "prometheus", "uid": "prom"},
      "expr": "sum by (code) (rate(http_requests_total{job=\"api\"}[5m]))"}},
    {"refId": "B", "datasourceUid": "__expr__", "model": {"type": "reduce", "expression": "A"}},
    {"refId": "C", "datasourceUid": "__expr__", "model": {"type": "threshold", "expression": "B"}}
  ]},
  {"uid": "loki-errors", "title": "Log errors", "data": [
    {"refId": "A", "datasourceUid": "loki", "model": {
      "datasource": {"type": "loki", "uid": "loki"},
      "expr": "sum(rate({app=\"api\"} |= \"error\" [5m]))"}}
  ]},
  {"uid": "broken", "title": "Broken query", "data": [
    {"refId": "A", "datasourceUid": "prom", "model": {"expr": "sum(rate(http_requests_total[5m]"}}
  ]},
  {"uid": "no-expr", "title": "Unknown query shape", "data": [
    {"refId": "A", "datasourceUid": "other", "model": {"queryText": "SELECT 1"}}
  ]}
]`

// alertServer is a Grafana with no dashboards whose alert rules endpoint
// answers with status and body.
func alertServer(t *testing.T, status int, body string) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/search":
			_, _ = w.Write([]byte(`[]`))
		case alertRulesPath:
			w.WriteHeader(status)
			_, _ = w.Write([]byte(body))
		default:
			http.NotFound(w, r)
		}
	}))
}

func TestAPIReadsGrafanaAlertRules(t *testing.T) {
	srv := alertServer(t, http.StatusOK, alertRulesJSON)
	defer srv.Close()

	consumers, err := New().WithAPI(srv.URL).Scan(context.Background())
	if err != nil {
		t.Fatal(err)
	}

	high := consumerWithID(t, consumers, "grafana:alert/high-errors")
	if high.Kind != graph.KindAlertRule || high.Source != "grafana" {
		t.Errorf("high-errors: kind %q, source %q", high.Kind, high.Source)
	}
	want := []graph.Ref{{Signal: graph.SignalMetric, Name: "http_requests_total", Labels: []string{"code", "job"}}}
	if !reflect.DeepEqual(high.Refs, want) {
		t.Errorf("high-errors refs = %+v, want %+v (expressions B and C read nothing)", high.Refs, want)
	}

	// A Loki-only rule reads no Prometheus metrics, so it is not a consumer.
	for _, c := range consumers {
		if c.ID == "grafana:alert/loki-errors" {
			t.Errorf("a Loki-only rule must not be a Prometheus consumer: %+v", c)
		}
	}

	// A query that doesn't parse, or isn't PromQL-shaped, counts as every metric.
	for _, id := range []string{"grafana:alert/broken", "grafana:alert/no-expr"} {
		c := consumerWithID(t, consumers, id)
		if !reflect.DeepEqual(c.Refs, []graph.Ref{everyMetric()}) {
			t.Errorf("%s refs = %+v, want every metric", id, c.Refs)
		}
	}
}

func TestAPIAlertRulesNotFoundIsNotAnError(t *testing.T) {
	srv := alertServer(t, http.StatusNotFound, `{"message":"Not found"}`)
	defer srv.Close()

	consumers, err := New().WithAPI(srv.URL).Scan(context.Background())
	if err != nil {
		t.Fatalf("a Grafana without the alert rules API must not fail the scan: %v", err)
	}
	if len(consumers) != 0 {
		t.Errorf("consumers = %v, want none", ids(consumers))
	}
}

func TestAPIAlertRulesForbiddenFailsClosed(t *testing.T) {
	const token = "viewer-token-123"
	srv := alertServer(t, http.StatusForbidden, `{"message":"permissions denied for viewer-token-123"}`)
	defer srv.Close()

	consumers, err := New().WithAPI(srv.URL, WithBearerToken(token)).Scan(context.Background())
	if err == nil {
		t.Fatal("unreadable alert rules must be an error")
	}
	if !strings.Contains(err.Error(), "alert.provisioning:read") {
		t.Errorf("error should say which permission is missing: %v", err)
	}
	if strings.Contains(err.Error(), token) {
		t.Errorf("error leaks the token: %v", err)
	}
	if len(consumers) != 1 || !reflect.DeepEqual(consumers[0].Refs, []graph.Ref{everyMetric()}) {
		t.Errorf("consumers = %+v, want one every-metric consumer", consumers)
	}
}

func consumerWithID(t *testing.T, consumers []graph.Consumer, id string) graph.Consumer {
	t.Helper()
	for _, c := range consumers {
		if c.ID == id {
			return c
		}
	}
	t.Fatalf("no consumer %s in %v", id, ids(consumers))
	return graph.Consumer{}
}
