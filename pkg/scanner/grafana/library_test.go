package grafana

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"

	"github.com/Coder-s-OG-s/telesift/pkg/graph"
)

// libraryDashboard has two panels that use the same library panel and one
// that uses a library panel Grafana doesn't have.
const libraryDashboard = `{"dashboard": {"uid": "lib-dash", "panels": [
  {"id": 1, "type": "timeseries", "libraryPanel": {"uid": "http-rate"}},
  {"id": 2, "type": "timeseries", "libraryPanel": {"uid": "http-rate"}},
  {"id": 3, "type": "timeseries", "libraryPanel": {"uid": "missing"}}
]}}`

const httpRateLibraryPanel = `{"result": {"uid": "http-rate", "model": {
  "type": "timeseries",
  "targets": [{"expr": "sum by (code) (rate(http_requests_total[5m]))"}]
}}}`

// libraryServer is a Grafana with libraryDashboard and the http-rate library
// panel. search lists the dashboard only when withDashboard is true. fetches
// counts library panel requests.
func libraryServer(t *testing.T, withDashboard bool, fetches *atomic.Int32) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/search":
			if withDashboard && r.URL.Query().Get("page") == "1" {
				_, _ = w.Write([]byte(`[{"uid": "lib-dash", "type": "dash-db"}]`))
				return
			}
			_, _ = w.Write([]byte(`[]`))
		case "/api/dashboards/uid/lib-dash":
			_, _ = w.Write([]byte(libraryDashboard))
		case "/api/library-elements/http-rate":
			fetches.Add(1)
			_, _ = w.Write([]byte(httpRateLibraryPanel))
		default:
			http.NotFound(w, r)
		}
	}))
}

func panelByID(t *testing.T, consumers []graph.Consumer, id string) graph.Consumer {
	t.Helper()
	for _, c := range consumers {
		if c.ID == id {
			return c
		}
	}
	t.Fatalf("no consumer %s in %v", id, ids(consumers))
	return graph.Consumer{}
}

func checkResolved(t *testing.T, consumers []graph.Consumer, prefix string) {
	t.Helper()
	for _, id := range []string{prefix + "/panel/1", prefix + "/panel/2"} {
		c := panelByID(t, consumers, id)
		if len(c.Refs) != 1 || c.Refs[0].Name != "http_requests_total" || c.Refs[0].NamePattern != "" {
			t.Errorf("%s: refs = %+v, want the library panel's http_requests_total", id, c.Refs)
		}
	}
	// A library panel Grafana doesn't have keeps the safe fallback.
	missing := panelByID(t, consumers, prefix+"/panel/3")
	if len(missing.Refs) != 1 || missing.Refs[0].NamePattern != ".+" || !missing.Refs[0].AllLabels {
		t.Errorf("unresolved library panel: refs = %+v, want every metric", missing.Refs)
	}
}

func TestAPIResolvesLibraryPanels(t *testing.T) {
	var fetches atomic.Int32
	srv := libraryServer(t, true, &fetches)
	defer srv.Close()

	consumers, err := New().WithAPI(srv.URL).Scan(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	checkResolved(t, consumers, "grafana:lib-dash")
	if n := fetches.Load(); n != 1 {
		t.Errorf("library panel fetched %d times, want once", n)
	}
}

func TestFileDashboardResolvesLibraryPanelsThroughAPI(t *testing.T) {
	var fetches atomic.Int32
	srv := libraryServer(t, false, &fetches)
	defer srv.Close()

	path := filepath.Join(t.TempDir(), "lib.json")
	if err := os.WriteFile(path, []byte(libraryDashboard), 0o644); err != nil {
		t.Fatal(err)
	}
	consumers, err := New(path).WithAPI(srv.URL).Scan(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	checkResolved(t, consumers, "grafana:lib-dash")
}

func TestFileDashboardWithoutAPIKeepsFallback(t *testing.T) {
	path := filepath.Join(t.TempDir(), "lib.json")
	if err := os.WriteFile(path, []byte(libraryDashboard), 0o644); err != nil {
		t.Fatal(err)
	}
	consumers, err := New(path).Scan(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	c := panelByID(t, consumers, "grafana:lib-dash/panel/1")
	if len(c.Refs) != 1 || c.Refs[0].NamePattern != ".+" {
		t.Errorf("without an API a library panel must count as every metric, got %+v", c.Refs)
	}
}
