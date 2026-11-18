// Package cli wires the telesift command-line interface.
package cli

import (
	"errors"
	"fmt"

	"github.com/spf13/cobra"

	"github.com/Coder-s-OG-s/telesift/internal/version"
)

// errNotImplemented is returned by commands that are planned but not built.
var errNotImplemented = errors.New("not implemented yet: see the roadmap in README.md")

// NewRootCommand returns the top-level telesift command.
func NewRootCommand() *cobra.Command {
	root := &cobra.Command{
		Use:   "telesift",
		Short: "Find the telemetry nobody uses and generate policies to stop collecting it",
		Long: `telesift reads what telemetry you produce and what your dashboards, alerts,
rules, SLOs and queries actually use, then recommends safe cuts and writes them
as OpenTelemetry Telemetry Policies for review.

telesift is pre-alpha. Most commands are not implemented yet.`,
		SilenceUsage:  true,
		SilenceErrors: true,
	}

	root.AddCommand(
		newVersionCommand(),
		newScanCommand(),
		newRecommendCommand(),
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

func newScanCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "scan",
		Short: "Build the usage graph and report unused telemetry (planned)",
		Args:  cobra.NoArgs,
		RunE: func(*cobra.Command, []string) error {
			return errNotImplemented
		},
	}
}

func newRecommendCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "recommend",
		Short: "Generate policies for safe cuts (planned)",
		Args:  cobra.NoArgs,
		RunE: func(*cobra.Command, []string) error {
			return errNotImplemented
		},
	}
}
