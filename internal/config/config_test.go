package config

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestLoadExampleAndOverrides(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "telesift.yaml")
	body := `
prometheus:
  url: http://prometheus:9090
  bearerTokenFile: /var/run/secrets/token
  bearerTokenEnv: PROM_TOKEN
rules:
  files: ["./rules/**/*.yaml"]
grafana:
  url: https://grafana.example
  dashboards: ["./dashboards/*.json"]
  tokenFile: /var/run/secrets/grafana
  tokenEnv: GRAFANA_TOKEN
queryLog:
  file: /prometheus/query.log
  since: 720h
slos:
  sloth: ["./slos/*.yaml"]
  openslo: ["./openslo/*.yaml"]
recommend:
  protect: ["up", "ALERTS"]
`
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(path, Overrides{
		PrometheusURL: "https://other:9090",
		RuleFiles:     []string{"./more.yaml"},
		Protect:       []string{"up", "job:.*"},
		QueryLogSince: "1h",
	})
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Prometheus.URL != "https://other:9090" || cfg.Prometheus.BearerTokenFile != "/var/run/secrets/token" {
		t.Fatalf("prometheus: %+v", cfg.Prometheus)
	}
	if len(cfg.Rules.Files) != 1 || cfg.Rules.Files[0] != "./more.yaml" {
		t.Fatalf("rules: %#v", cfg.Rules.Files)
	}
	if cfg.QueryLog.Window != time.Hour {
		t.Fatalf("window: %s", cfg.QueryLog.Window)
	}
	if len(cfg.SLOs.Sloth) != 1 || cfg.Recommend.Protect[1] != "job:.*" {
		t.Fatalf("config: %+v", cfg)
	}
	if cfg.Grafana.TokenEnv != "GRAFANA_TOKEN" {
		t.Fatalf("grafana: %+v", cfg.Grafana)
	}
}

func TestLoadOptionalDefault(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	cfg, err := Load("", Overrides{})
	if err != nil || cfg.Prometheus.URL != "" {
		t.Fatalf("missing default: %+v %v", cfg, err)
	}
	if err := os.WriteFile(filepath.Join(dir, DefaultPath), []byte("prometheus:\n  url: http://prom:9090\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg, err = Load("", Overrides{})
	if err != nil || cfg.Prometheus.URL != "http://prom:9090" {
		t.Fatalf("default file: %+v %v", cfg, err)
	}
}

func TestLoadReportsEveryError(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "bad.yaml")
	body := `
prometheus:
  url: http://prometheus:9090
  bearerTokenEnv: "1bad"
grafana:
  url: http://user:pass@grafana
queryLog:
  since: 30d
rules:
  files: [""]
recommend:
  protect: ["", "[unclosed"]
`
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	_, err := Load(path, Overrides{PrometheusURL: "not a url"})
	if err == nil {
		t.Fatal("expected errors")
	}
	msg := err.Error()
	for _, want := range []string{
		"prometheus.url",
		"prometheus.bearerTokenEnv",
		"grafana.url",
		"queryLog.since",
		"rules.files[0]",
		"recommend.protect[0]",
		"recommend.protect[1]",
	} {
		if !strings.Contains(msg, want) {
			t.Errorf("error %q missing %s", msg, want)
		}
	}
	if !strings.Contains(msg, "must be an http or https url") {
		t.Fatalf("override was not validated: %s", msg)
	}
}

func TestLoadRejectsInlineSecret(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "secret.yaml")
	if err := os.WriteFile(path, []byte("prometheus:\n  bearerToken: secret\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	_, err := Load(path, Overrides{})
	if err == nil || !strings.Contains(err.Error(), "bearerToken") {
		t.Fatalf("inline token: %v", err)
	}
}

func TestLoadMissingFile(t *testing.T) {
	_, err := Load(filepath.Join(t.TempDir(), "missing.yaml"), Overrides{})
	if err == nil || !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("missing: %v", err)
	}
	ferr := &FieldError{Path: "prometheus.url", Err: errors.New("must be an http or https url")}
	if !strings.Contains(ferr.Error(), "prometheus.url") || ferr.Unwrap() == nil {
		t.Fatal(ferr)
	}
}

func TestLoadRuleAPIs(t *testing.T) {
	path := filepath.Join(t.TempDir(), "rulers.yaml")
	body := `
rules:
  apis:
    - url: http://thanos-ruler:10902
    - name: mimir-team-a
      url: http://mimir:8080/prometheus
      tenant: team-a
      bearerTokenEnv: MIMIR_TOKEN
`
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(path, Overrides{})
	if err != nil {
		t.Fatal(err)
	}
	if len(cfg.Rules.APIs) != 2 {
		t.Fatalf("rules.apis = %+v", cfg.Rules.APIs)
	}
	if got := cfg.Rules.APIs[0].SourceName(); got != "thanos-ruler:10902" {
		t.Errorf("default name = %q, want the host", got)
	}
	if got := cfg.Rules.APIs[1].SourceName(); got != "mimir-team-a" {
		t.Errorf("explicit name = %q", got)
	}
	if cfg.Rules.APIs[1].Tenant != "team-a" {
		t.Errorf("tenant = %q", cfg.Rules.APIs[1].Tenant)
	}
}

func TestLoadRuleAPIErrors(t *testing.T) {
	path := filepath.Join(t.TempDir(), "bad-rulers.yaml")
	body := `
rules:
  apis:
    - tenant: team-a
    - url: ftp://ruler
    - url: http://ruler:9090
      bearerTokenEnv: "1bad"
      tenant: "team a"
    - url: http://ruler:9090/other
`
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	_, err := Load(path, Overrides{})
	if err == nil {
		t.Fatal("expected errors")
	}
	msg := err.Error()
	for _, want := range []string{
		"rules.apis[0].url: required",
		"rules.apis[1].url",
		"rules.apis[2].bearerTokenEnv",
		"rules.apis[2].tenant",
		"rules.apis[3].name", // same host as rules.apis[2]
	} {
		if !strings.Contains(msg, want) {
			t.Errorf("error %q missing %s", msg, want)
		}
	}
}
