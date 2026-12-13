// Package config loads telesift.yaml and applies command-line overrides.
//
// Secrets are paths or environment variable names. The file must not contain
// the secret itself. An unknown field is an error, so a token pasted inline
// is rejected instead of ignored.
package config

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"regexp"
	"strings"
	"time"

	"sigs.k8s.io/yaml"
)

// DefaultPath is the config file used when --config is omitted and the file
// exists in the working directory.
const DefaultPath = "telesift.yaml"

// Config is one telesift run: where to read telemetry, and which metrics
// the recommender must leave alone.
type Config struct {
	Prometheus Prometheus `json:"prometheus"`
	Rules      Rules      `json:"rules"`
	Grafana    Grafana    `json:"grafana"`
	QueryLog   QueryLog   `json:"queryLog"`
	SLOs       SLOs       `json:"slos"`
	Recommend  Recommend  `json:"recommend"`
}

// Prometheus is the producer inventory.
type Prometheus struct {
	URL             string `json:"url"`
	BearerTokenFile string `json:"bearerTokenFile"`
	BearerTokenEnv  string `json:"bearerTokenEnv"`
}

// Rules lists Prometheus rule files and globs.
type Rules struct {
	Files []string `json:"files"`
	// APIs are extra rulers to read running rules from, such as Thanos
	// Ruler or the Mimir or Cortex ruler. The Prometheus server in
	// prometheus.url is always read; it doesn't need an entry here.
	APIs []RuleAPI `json:"apis"`
}

// RuleAPI is one extra ruler that serves the Prometheus rules API.
type RuleAPI struct {
	// Name prefixes this ruler's consumer IDs. It defaults to the URL's
	// host and must be unique.
	Name string `json:"name"`
	// URL is the root the rules API lives under, for example
	// http://thanos-ruler:10902 or http://mimir:8080/prometheus.
	URL string `json:"url"`
	// Tenant is sent as X-Scope-OrgID, for Mimir and Cortex.
	Tenant          string `json:"tenant"`
	BearerTokenFile string `json:"bearerTokenFile"`
	BearerTokenEnv  string `json:"bearerTokenEnv"`
}

// SourceName is the name used in this ruler's consumer IDs.
func (r RuleAPI) SourceName() string {
	if r.Name != "" {
		return r.Name
	}
	if u, err := url.Parse(r.URL); err == nil && u.Host != "" {
		return u.Host
	}
	return r.URL
}

// Grafana lists dashboard files and, optionally, a Grafana HTTP API.
type Grafana struct {
	URL        string   `json:"url"`
	Dashboards []string `json:"dashboards"`
	TokenFile  string   `json:"tokenFile"`
	TokenEnv   string   `json:"tokenEnv"`
}

// QueryLog is a Prometheus query_log_file.
type QueryLog struct {
	File  string `json:"file"`
	Since string `json:"since"`
	// Window is Since parsed as a Go duration. Zero means the scanner default.
	Window time.Duration `json:"-"`
}

// SLOs lists SLO spec files and globs.
type SLOs struct {
	Sloth   []string `json:"sloth"`
	OpenSLO []string `json:"openslo"`
}

// Recommend holds recommender options from the file.
type Recommend struct {
	// Protect entries are RE2 patterns matched against the whole metric name.
	Protect []string `json:"protect"`
}

// Overrides replaces file values when the command line sets them.
// An empty string or an empty slice leaves the file value in place.
type Overrides struct {
	PrometheusURL     string
	BearerTokenFile   string
	BearerTokenEnv    string
	RuleFiles         []string
	GrafanaURL        string
	GrafanaDashboards []string
	GrafanaTokenFile  string
	GrafanaTokenEnv   string
	QueryLogFile      string
	QueryLogSince     string
	Sloth             []string
	OpenSLO           []string
	Protect           []string
}

// FieldError is one validation or read failure, named by its field path.
type FieldError struct {
	Path string
	Err  error
}

// Error returns the field path and the underlying error.
func (e *FieldError) Error() string {
	if e.Path == "" {
		return e.Err.Error()
	}
	return e.Path + ": " + e.Err.Error()
}

// Unwrap returns the underlying error.
func (e *FieldError) Unwrap() error { return e.Err }

// Load reads path, applies over, and validates the result.
// An empty path uses DefaultPath when that file exists, and an empty config
// when it does not.
func Load(path string, over Overrides) (*Config, error) {
	cfg := &Config{}
	name := path
	optional := false
	if name == "" {
		name = DefaultPath
		optional = true
	}
	data, err := os.ReadFile(name)
	if err != nil {
		if optional && os.IsNotExist(err) {
			apply(cfg, over)
			if err := validate(cfg); err != nil {
				return nil, err
			}
			return cfg, nil
		}
		return nil, &FieldError{Path: name, Err: err}
	}
	if err := decode(data, cfg); err != nil {
		return nil, &FieldError{Path: name, Err: err}
	}
	apply(cfg, over)
	if err := validate(cfg); err != nil {
		return nil, err
	}
	return cfg, nil
}

func decode(data []byte, cfg *Config) error {
	if len(bytes.TrimSpace(data)) == 0 {
		return nil
	}
	raw, err := yaml.YAMLToJSON(data)
	if err != nil {
		return err
	}
	if bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
		return nil
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	return dec.Decode(cfg)
}

func apply(cfg *Config, over Overrides) {
	if over.PrometheusURL != "" {
		cfg.Prometheus.URL = over.PrometheusURL
	}
	if over.BearerTokenFile != "" {
		cfg.Prometheus.BearerTokenFile = over.BearerTokenFile
	}
	if over.BearerTokenEnv != "" {
		cfg.Prometheus.BearerTokenEnv = over.BearerTokenEnv
	}
	if len(over.RuleFiles) > 0 {
		cfg.Rules.Files = append([]string(nil), over.RuleFiles...)
	}
	if over.GrafanaURL != "" {
		cfg.Grafana.URL = over.GrafanaURL
	}
	if len(over.GrafanaDashboards) > 0 {
		cfg.Grafana.Dashboards = append([]string(nil), over.GrafanaDashboards...)
	}
	if over.GrafanaTokenFile != "" {
		cfg.Grafana.TokenFile = over.GrafanaTokenFile
	}
	if over.GrafanaTokenEnv != "" {
		cfg.Grafana.TokenEnv = over.GrafanaTokenEnv
	}
	if over.QueryLogFile != "" {
		cfg.QueryLog.File = over.QueryLogFile
	}
	if over.QueryLogSince != "" {
		cfg.QueryLog.Since = over.QueryLogSince
	}
	if len(over.Sloth) > 0 {
		cfg.SLOs.Sloth = append([]string(nil), over.Sloth...)
	}
	if len(over.OpenSLO) > 0 {
		cfg.SLOs.OpenSLO = append([]string(nil), over.OpenSLO...)
	}
	if len(over.Protect) > 0 {
		cfg.Recommend.Protect = append([]string(nil), over.Protect...)
	}
}

func validate(cfg *Config) error {
	var errs []error
	add := func(path string, err error) {
		if err != nil {
			errs = append(errs, &FieldError{Path: path, Err: err})
		}
	}
	add("prometheus.url", checkURL(cfg.Prometheus.URL))
	add("prometheus.bearerTokenEnv", checkEnv(cfg.Prometheus.BearerTokenEnv))
	add("grafana.url", checkURL(cfg.Grafana.URL))
	add("grafana.tokenEnv", checkEnv(cfg.Grafana.TokenEnv))
	add("queryLog.since", checkSince(cfg))
	addList(&errs, "rules.files", cfg.Rules.Files)
	names := map[string]int{}
	for i, api := range cfg.Rules.APIs {
		path := fmt.Sprintf("rules.apis[%d]", i)
		if api.URL == "" {
			add(path+".url", errors.New("required"))
		} else {
			add(path+".url", checkURL(api.URL))
		}
		add(path+".bearerTokenEnv", checkEnv(api.BearerTokenEnv))
		if strings.ContainsAny(api.Tenant, " \t\r\n") {
			add(path+".tenant", errors.New("must not contain spaces"))
		}
		name := api.SourceName()
		if j, dup := names[name]; dup {
			add(path+".name", fmt.Errorf("%q is already used by rules.apis[%d]; set a unique name", name, j))
		}
		names[name] = i
	}
	addList(&errs, "grafana.dashboards", cfg.Grafana.Dashboards)
	addList(&errs, "slos.sloth", cfg.SLOs.Sloth)
	addList(&errs, "slos.openslo", cfg.SLOs.OpenSLO)
	for i, entry := range cfg.Recommend.Protect {
		path := fmt.Sprintf("recommend.protect[%d]", i)
		if entry == "" {
			add(path, errors.New("empty protect entry"))
			continue
		}
		if _, err := regexp.Compile("^(?:" + entry + ")$"); err != nil {
			add(path, fmt.Errorf("invalid protect pattern: %w", err))
		}
	}
	return errors.Join(errs...)
}

func addList(errs *[]error, path string, values []string) {
	for i, v := range values {
		if strings.TrimSpace(v) == "" {
			*errs = append(*errs, &FieldError{
				Path: fmt.Sprintf("%s[%d]", path, i),
				Err:  errors.New("empty path"),
			})
		}
	}
}

func checkURL(raw string) error {
	if raw == "" {
		return nil
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
		return errors.New("must be an http or https url")
	}
	if u.User != nil {
		return errors.New("credentials belong in a token file or environment variable")
	}
	return nil
}

func checkEnv(name string) error {
	if name == "" {
		return nil
	}
	if !envName.MatchString(name) {
		return errors.New("not a valid environment variable name")
	}
	return nil
}

var envName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

func checkSince(cfg *Config) error {
	if cfg.QueryLog.Since == "" {
		return nil
	}
	d, err := time.ParseDuration(cfg.QueryLog.Since)
	if err != nil || d <= 0 {
		return errors.New("not a valid duration")
	}
	cfg.QueryLog.Window = d
	return nil
}
