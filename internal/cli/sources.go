package cli

import (
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/Coder-s-OG-s/telesift/internal/config"
	"github.com/Coder-s-OG-s/telesift/pkg/inventory"
	"github.com/Coder-s-OG-s/telesift/pkg/inventory/prometheus"
	"github.com/Coder-s-OG-s/telesift/pkg/scanner"
	"github.com/Coder-s-OG-s/telesift/pkg/scanner/grafana"
	"github.com/Coder-s-OG-s/telesift/pkg/scanner/openslo"
	"github.com/Coder-s-OG-s/telesift/pkg/scanner/promquerylog"
	"github.com/Coder-s-OG-s/telesift/pkg/scanner/promrules"
	"github.com/Coder-s-OG-s/telesift/pkg/scanner/sloth"
)

func buildPrometheus(cfg config.Config) (inventory.Inventory, error) {
	token, err := readSecret(cfg.Prometheus.BearerTokenFile, cfg.Prometheus.BearerTokenEnv)
	if err != nil {
		return nil, err
	}
	var opts []prometheus.Option
	if token != "" {
		opts = append(opts, prometheus.WithBearerToken(token))
	}
	return prometheus.New(cfg.Prometheus.URL, opts...)
}

// buildRules reads the configured rule files and, when a Prometheus URL is
// set, the rules that server is running.
func buildRules(cfg config.Config) (scanner.Scanner, error) {
	s := promrules.New(cfg.Rules.Files...)
	if cfg.Prometheus.URL != "" {
		var opts []promrules.Option
		if cfg.Prometheus.BearerTokenFile != "" {
			opts = append(opts, promrules.WithBearerTokenFile(cfg.Prometheus.BearerTokenFile))
		}
		if cfg.Prometheus.BearerTokenEnv != "" {
			opts = append(opts, promrules.WithBearerTokenEnv(cfg.Prometheus.BearerTokenEnv))
		}
		s = s.WithAPI(cfg.Prometheus.URL, opts...)
	}
	return s, nil
}

// buildRuleAPI reads the running rules of one extra ruler, such as Thanos
// Ruler or Mimir. Its consumer IDs carry the ruler's name, so rule files
// loaded by several rulers don't clash.
func buildRuleAPI(_ config.Config, api config.RuleAPI) (scanner.Scanner, error) {
	opts := []promrules.Option{promrules.WithSource(api.SourceName())}
	if api.BearerTokenFile != "" {
		opts = append(opts, promrules.WithBearerTokenFile(api.BearerTokenFile))
	}
	if api.BearerTokenEnv != "" {
		opts = append(opts, promrules.WithBearerTokenEnv(api.BearerTokenEnv))
	}
	if api.Tenant != "" {
		opts = append(opts, promrules.WithHeader("X-Scope-OrgID", api.Tenant))
	}
	return promrules.New().WithAPI(api.URL, opts...), nil
}

func buildGrafana(cfg config.Config) (scanner.Scanner, error) {
	s := grafana.New(cfg.Grafana.Dashboards...)
	if cfg.Grafana.URL != "" {
		var opts []grafana.Option
		if cfg.Grafana.TokenFile != "" {
			opts = append(opts, grafana.WithBearerTokenFile(cfg.Grafana.TokenFile))
		}
		if cfg.Grafana.TokenEnv != "" {
			opts = append(opts, grafana.WithBearerTokenEnv(cfg.Grafana.TokenEnv))
		}
		s = s.WithAPI(cfg.Grafana.URL, opts...)
	}
	return s, nil
}

func buildQueryLog(cfg config.Config) (scanner.Scanner, error) {
	s := promquerylog.New(cfg.QueryLog.File)
	if cfg.QueryLog.Window > 0 {
		s = s.WithWindow(cfg.QueryLog.Window)
	}
	return s, nil
}

func buildSloth(cfg config.Config) (scanner.Scanner, error) {
	return sloth.New(cfg.SLOs.Sloth...), nil
}

func buildOpenSLO(cfg config.Config) (scanner.Scanner, error) {
	return openslo.New(cfg.SLOs.OpenSLO...), nil
}

// readSecret returns the secret from file, or else from the environment
// variable env. Both empty means no secret. A named source that is missing
// or empty is an error, so a typo never silently runs unauthenticated.
func readSecret(file, env string) (string, error) {
	if file != "" {
		b, err := os.ReadFile(file)
		if err != nil {
			return "", fmt.Errorf("read token file: %w", err)
		}
		token := strings.TrimSpace(string(b))
		if token == "" {
			return "", fmt.Errorf("token file %s is empty", file)
		}
		return token, nil
	}
	if env != "" {
		token := strings.TrimSpace(os.Getenv(env))
		if token == "" {
			return "", errors.New("environment variable " + env + " is empty or not set")
		}
		return token, nil
	}
	return "", nil
}
