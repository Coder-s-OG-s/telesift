package cli

import (
	"errors"
	"fmt"
	"strings"

	"github.com/spf13/cobra"

	"github.com/Coder-s-OG-s/telesift/internal/config"
	"github.com/Coder-s-OG-s/telesift/pkg/emit"
	"github.com/Coder-s-OG-s/telesift/pkg/emit/otelpolicy"
	"github.com/Coder-s-OG-s/telesift/pkg/emit/promrelabel"
	"github.com/Coder-s-OG-s/telesift/pkg/recommend"
)

const (
	formatOTelPolicy  = "otelpolicy"
	formatPromRelabel = "promrelabel"
)

// directoryEmitter is implemented by emitters that can write a directory of
// reviewable files. It is not part of emit.Emitter: stdout stays on Emit.
type directoryEmitter interface {
	WriteDir(dir string, recs []recommend.Recommendation) (paths []string, skipped int, err error)
}

func newRecommendCommand(path *string, over *config.Overrides) *cobra.Command {
	var from, format, output string
	cmd := &cobra.Command{
		Use:   "recommend",
		Short: "Write policy files for the safe cuts in a saved usage graph",
		Long: `recommend reads a usage graph and writes the safe cuts in a format an
enforcer understands. telesift does not apply the files.

The graph comes from --from. Running a scan from this command is still
planned.

Protected metrics work the same way as in scan: recommend.protect in
telesift.yaml, or --protect, replaces the built-in list (up, ALERTS,
ALERTS_FOR_STATE, scrape_.*). List those again to keep them.

--format otelpolicy writes OpenTelemetry Telemetry Policies, one JSON file
per policy when --output is a directory. --format promrelabel writes
Prometheus metric_relabel_configs. Recommendations the format cannot express
safely are skipped and counted.

--output is a directory, or - for stdout. The default is stdout. The count of
written and skipped recommendations is printed to stderr, so stdout stays a
clean policy file.`,
		Example: `  telesift recommend --from graph.json
  telesift recommend --from graph.json --format promrelabel --output ./policies
  telesift recommend --from graph.json --protect up --protect 'job:.*'`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			cfg, err := config.Load(*path, *over)
			if err != nil {
				return err
			}
			return runRecommend(cmd, from, format, output, cfg.Recommend.Protect)
		},
	}
	cmd.Flags().StringVar(&from, "from", "", "path of a usage graph saved as JSON")
	cmd.Flags().StringVar(&format, "format", formatOTelPolicy, "output format: otelpolicy or promrelabel")
	cmd.Flags().StringVarP(&output, "output", "o", "-", "directory to write, or - for stdout")
	return cmd
}

func runRecommend(cmd *cobra.Command, from, format, output string, protect []string) error {
	if from == "" {
		return errors.New("--from is required: the path of a graph saved by telesift scan")
	}
	g, err := loadGraph(from)
	if err != nil {
		return err
	}

	// Same rule as scan: a configured protect list replaces the defaults.
	opts := recommend.DefaultOptions()
	if len(protect) > 0 {
		opts.Protect = append([]string(nil), protect...)
	}
	recs, err := recommend.WithOptions(g, opts)
	if err != nil {
		return err
	}

	emitter, err := newEmitter(format)
	if err != nil {
		return err
	}
	written, skipped, paths, err := writeRecommendations(cmd, emitter, output, recs)
	if err != nil {
		return err
	}

	if _, err := fmt.Fprintf(cmd.ErrOrStderr(), "Wrote %d recommendation(s), skipped %d\n", written, skipped); err != nil {
		return err
	}
	for _, path := range paths {
		if _, err := fmt.Fprintln(cmd.ErrOrStderr(), path); err != nil {
			return err
		}
	}
	return nil
}

func newEmitter(format string) (emit.Emitter, error) {
	switch strings.ToLower(strings.TrimSpace(format)) {
	case formatOTelPolicy:
		return otelpolicy.New(), nil
	case formatPromRelabel:
		return promrelabel.New(), nil
	default:
		return nil, fmt.Errorf("unknown format %q (want %q or %q)", format, formatOTelPolicy, formatPromRelabel)
	}
}

func writeRecommendations(cmd *cobra.Command, emitter emit.Emitter, output string, recs []recommend.Recommendation) (written, skipped int, paths []string, err error) {
	if output == "" || output == "-" {
		skipped, err = emitter.Emit(cmd.Context(), recs, cmd.OutOrStdout())
		if err != nil {
			return 0, skipped, nil, err
		}
		return len(recs) - skipped, skipped, nil, nil
	}

	writer, ok := emitter.(directoryEmitter)
	if !ok {
		return 0, 0, nil, fmt.Errorf("format %q cannot write a directory", emitter.Name())
	}
	paths, skipped, err = writer.WriteDir(output, recs)
	if err != nil {
		return 0, skipped, paths, err
	}
	return len(recs) - skipped, skipped, paths, nil
}
