// Package cli wires the telesift command-line interface.
package cli

import (
	"fmt"

	"github.com/spf13/cobra"

	"github.com/Coder-s-OG-s/telesift/internal/config"
	"github.com/Coder-s-OG-s/telesift/internal/version"
)

// NewRootCommand returns the top-level telesift command.
func NewRootCommand() *cobra.Command {
	root := &cobra.Command{
		Use:   "telesift",
		Short: "Find the telemetry nobody uses and generate policies to stop collecting it",
		Long: `telesift reads what telemetry you produce and what your dashboards, alerts,
rules, SLOs and queries actually use, then recommends safe cuts and writes them
as OpenTelemetry Telemetry Policies for review.

telesift is pre-alpha: flags and output formats may still change.`,
		SilenceUsage:  true,
		SilenceErrors: true,
	}

	var path string
	var over config.Overrides
	flags := root.PersistentFlags()
	flags.StringVar(&path, "config", "", "config file (default ./telesift.yaml when it exists)")
	flags.StringVar(&over.PrometheusURL, "prometheus-url", "", "Prometheus base URL (overrides the config file)")
	flags.StringVar(&over.BearerTokenFile, "bearer-token-file", "", "file containing the Prometheus bearer token")
	flags.StringVar(&over.BearerTokenEnv, "bearer-token-env", "", "environment variable holding the Prometheus bearer token")
	flags.StringArrayVar(&over.RuleFiles, "rules", nil, "Prometheus rule file or glob (repeatable, overrides the config file)")
	flags.StringVar(&over.GrafanaURL, "grafana-url", "", "Grafana base URL (overrides the config file)")
	flags.StringArrayVar(&over.GrafanaDashboards, "dashboard", nil, "Grafana dashboard file or glob (repeatable, overrides the config file)")
	flags.StringVar(&over.GrafanaTokenFile, "grafana-token-file", "", "file containing the Grafana service account token")
	flags.StringVar(&over.GrafanaTokenEnv, "grafana-token-env", "", "environment variable holding the Grafana token")
	flags.StringArrayVar(&over.PersesDashboards, "perses", nil, "Perses dashboard file or glob (repeatable, overrides the config file)")
	flags.StringVar(&over.QueryLogFile, "query-log", "", "Prometheus query log file (overrides the config file)")
	flags.StringVar(&over.QueryLogSince, "query-log-since", "", "how far back to read the query log, as a Go duration")
	flags.StringArrayVar(&over.Sloth, "sloth", nil, "Sloth spec file or glob (repeatable, overrides the config file)")
	flags.StringArrayVar(&over.OpenSLO, "openslo", nil, "OpenSLO spec file or glob (repeatable, overrides the config file)")
	flags.StringArrayVar(&over.Protect, "protect", nil, "metric protect pattern (repeatable, overrides the config file)")

	root.AddCommand(
		newVersionCommand(),
		newScanCommand(&path, &over),
		newRecommendCommand(&path, &over),
		newExplainCommand(),
	)
	return root
}

func newVersionCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "version",
		Short: "Print the telesift version",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			_, err := fmt.Fprintln(cmd.OutOrStdout(), version.String())
			return err
		},
	}
}

func newScanCommand(path *string, over *config.Overrides) *cobra.Command {
	var graphOut string
	var format string
	var estimate bool
	cmd := &cobra.Command{
		Use:   "scan",
		Short: "Build the usage graph and report unused telemetry",
		Long: `scan loads the config, runs the configured inventory and consumer sources,
and prints the report. --graph-out writes the usage graph as JSON.

With a Prometheus URL, the rules that server runs are read from its API as
well. If any source fails, the scan stops: it doesn't write a report or a
graph file, because a missing consumer looks the same as an unused metric.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			cfg, err := config.Load(*path, *over)
			if err != nil {
				return err
			}
			return runScan(cmd.Context(), cmd.OutOrStdout(), cfg, graphOut, format, estimate)
		},
	}
	cmd.Flags().StringVar(&graphOut, "graph-out", "", "write the usage graph JSON to this file")
	cmd.Flags().StringVar(&format, "format", "text", "report format: text or json")
	cmd.Flags().BoolVar(&estimate, "estimate-label-savings", true, "ask Prometheus how many series each label cut saves; one query per cut")
	return cmd
}
