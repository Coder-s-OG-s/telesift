package cli

import (
	"context"
	"fmt"
	"io"

	"github.com/Coder-s-OG-s/telesift/internal/config"
	"github.com/Coder-s-OG-s/telesift/internal/report"
	"github.com/Coder-s-OG-s/telesift/internal/scan"
	"github.com/Coder-s-OG-s/telesift/pkg/inventory"
	"github.com/Coder-s-OG-s/telesift/pkg/scanner"
)

// sourceBuilders is how this command reaches a concrete inventory or scanner.
// The real builders live in sources.go. A configured source with a nil
// builder is an error, not an empty scan. Tests replace the fields.
var sourceBuilders = struct {
	prometheus func(config.Config) (inventory.Inventory, error)
	rules      func(config.Config) (scanner.Scanner, error)
	grafana    func(config.Config) (scanner.Scanner, error)
	queryLog   func(config.Config) (scanner.Scanner, error)
	sloth      func(config.Config) (scanner.Scanner, error)
	openslo    func(config.Config) (scanner.Scanner, error)
	ruleAPI    func(config.Config, config.RuleAPI) (scanner.Scanner, error)
}{
	prometheus: buildPrometheus,
	rules:      buildRules,
	grafana:    buildGrafana,
	queryLog:   buildQueryLog,
	sloth:      buildSloth,
	openslo:    buildOpenSLO,
	ruleAPI:    buildRuleAPI,
}

func runScan(ctx context.Context, out io.Writer, cfg *config.Config, graphOut, format string) error {
	parsed, err := report.ParseFormat(format)
	if err != nil {
		return err
	}
	inv, scanners, err := sources(cfg)
	if err != nil {
		return err
	}
	return scan.Run(ctx, scan.Input{
		Inventory: inv,
		Scanners:  scanners,
		Protect:   cfg.Recommend.Protect,
		GraphOut:  graphOut,
	}, out, parsed)
}

func sources(cfg *config.Config) (inventory.Inventory, []scanner.Scanner, error) {
	var inv inventory.Inventory
	if cfg.Prometheus.URL != "" {
		if sourceBuilders.prometheus == nil {
			return nil, nil, fmt.Errorf("prometheus: inventory is not linked")
		}
		built, err := sourceBuilders.prometheus(*cfg)
		if err != nil {
			return nil, nil, fmt.Errorf("prometheus: %w", err)
		}
		inv = built
	}

	var scanners []scanner.Scanner
	steps := []struct {
		name       string
		configured bool
		build      func(config.Config) (scanner.Scanner, error)
	}{
		// With a Prometheus URL, the rules it is running are read from its
		// API as well, so alerts that only live on the server still count.
		{"rules", len(cfg.Rules.Files) > 0 || cfg.Prometheus.URL != "", sourceBuilders.rules},
		{"grafana", cfg.Grafana.URL != "" || len(cfg.Grafana.Dashboards) > 0, sourceBuilders.grafana},
		{"query log", cfg.QueryLog.File != "", sourceBuilders.queryLog},
		{"sloth", len(cfg.SLOs.Sloth) > 0, sourceBuilders.sloth},
		{"openslo", len(cfg.SLOs.OpenSLO) > 0, sourceBuilders.openslo},
	}
	for _, step := range steps {
		if !step.configured {
			continue
		}
		if step.build == nil {
			return nil, nil, fmt.Errorf("%s: scanner is not linked", step.name)
		}
		built, err := step.build(*cfg)
		if err != nil {
			return nil, nil, fmt.Errorf("%s: %w", step.name, err)
		}
		if built == nil {
			return nil, nil, fmt.Errorf("%s: scanner is not linked", step.name)
		}
		scanners = append(scanners, built)
	}
	for _, api := range cfg.Rules.APIs {
		name := "rules " + api.SourceName()
		if sourceBuilders.ruleAPI == nil {
			return nil, nil, fmt.Errorf("%s: scanner is not linked", name)
		}
		built, err := sourceBuilders.ruleAPI(*cfg, api)
		if err != nil {
			return nil, nil, fmt.Errorf("%s: %w", name, err)
		}
		scanners = append(scanners, built)
	}
	return inv, scanners, nil
}
