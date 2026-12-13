package cli

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

// rulesAPIBody is one alert from the same rule file, as two rulers that
// load the same file would serve it.
const rulesAPIBody = `{"status": "success", "data": {"groups": [{
  "name": "http", "file": "/etc/rules/http.yaml",
  "rules": [{"name": "HighErrorRate", "type": "alerting",
             "query": "sum by (code) (rate(http_requests_total[5m])) > 1"}]
}]}}`

func TestScanReadsExtraRulers(t *testing.T) {
	thanos := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(rulesAPIBody))
	}))
	defer thanos.Close()
	mimir := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Scope-OrgID") != "team-a" {
			http.Error(w, "no org id", http.StatusUnauthorized)
			return
		}
		_, _ = w.Write([]byte(rulesAPIBody))
	}))
	defer mimir.Close()

	dir := t.TempDir()
	t.Chdir(dir)
	cfg := filepath.Join(dir, "telesift.yaml")
	body := "rules:\n  apis:\n" +
		"    - name: thanos\n      url: " + thanos.URL + "\n" +
		"    - name: mimir\n      url: " + mimir.URL + "/prometheus\n      tenant: team-a\n"
	if err := os.WriteFile(cfg, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}

	out, err := run(t, "scan", "--config", cfg, "--format", "json")
	if err != nil {
		t.Fatalf("scan: %v", err)
	}
	var report struct {
		Summary struct {
			Consumers map[string]int `json:"consumers"`
		} `json:"summary"`
	}
	if err := json.Unmarshal([]byte(out), &report); err != nil {
		t.Fatalf("decode report: %v\n%s", err, out)
	}
	// Both rulers serve the same file. Each gives its own consumer instead
	// of a duplicate ID that would stop the scan.
	if got := report.Summary.Consumers["alert_rule"]; got != 2 {
		t.Errorf("alert rules = %d, want 2 (one per ruler): %s", got, out)
	}
}
