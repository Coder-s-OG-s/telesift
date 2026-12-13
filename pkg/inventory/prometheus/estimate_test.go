package prometheus

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestRemainingSeries(t *testing.T) {
	var got string
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r.URL.Query().Get("query")
		var data queryResultData
		data.Result = append(data.Result, struct {
			Metric map[string]string `json:"metric"`
			Value  [2]any            `json:"value"`
		}{Metric: map[string]string{}, Value: [2]any{0, "40"}})
		_ = json.NewEncoder(w).Encode(apiResponse[queryResultData]{Status: "success", Data: data})
	}))
	defer ts.Close()

	inv, err := New(ts.URL)
	if err != nil {
		t.Fatal(err)
	}
	n, err := inv.RemainingSeries(context.Background(), "http_requests_total", "pod")
	if err != nil {
		t.Fatal(err)
	}
	if n != 40 {
		t.Errorf("remaining = %d, want 40", n)
	}
	want := QueryMarker + `count(count without (pod) ({__name__="http_requests_total"}))`
	if got != want {
		t.Errorf("query = %q, want %q", got, want)
	}
}

func TestRemainingSeriesErrors(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Query().Get("query"), "empty_metric") {
			_ = json.NewEncoder(w).Encode(apiResponse[queryResultData]{Status: "success"})
			return
		}
		http.Error(w, "boom", http.StatusInternalServerError)
	}))
	defer ts.Close()

	inv, err := New(ts.URL)
	if err != nil {
		t.Fatal(err)
	}
	for name, args := range map[string][2]string{
		"server error":   {"http_requests_total", "pod"},
		"empty result":   {"empty_metric", "pod"},
		"bad label name": {"http_requests_total", "pod-name"},
	} {
		if _, err := inv.RemainingSeries(context.Background(), args[0], args[1]); err == nil {
			t.Errorf("%s: want error", name)
		}
	}
}
