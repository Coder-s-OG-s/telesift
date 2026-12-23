package cli

import (
	"errors"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"text/tabwriter"

	"github.com/spf13/cobra"

	"github.com/Coder-s-OG-s/telesift/pkg/graph"
	"github.com/Coder-s-OG-s/telesift/pkg/recommend"
)

func newExplainCommand() *cobra.Command {
	var from string
	cmd := &cobra.Command{
		Use:   "explain <metric>",
		Short: "Show which consumers use a metric, and why telesift would keep or cut it",
		Long: `explain loads a saved usage graph and shows, for one metric, its series
count, every consumer that references it and which labels each one reads.

If nothing references the metric, it shows the recommendation that would
drop it, or says that the metric is protected.`,
		Example: "  telesift explain http_requests_total --from graph.json",
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if from == "" {
				return errors.New("--from is required: the path of a graph saved by telesift scan")
			}
			g, err := loadGraph(from)
			if err != nil {
				return err
			}
			return explain(cmd.OutOrStdout(), g, args[0])
		},
	}
	cmd.Flags().StringVar(&from, "from", "", "path of a usage graph saved as JSON")
	return cmd
}

func loadGraph(path string) (*graph.Graph, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }() // read-only: a close error can't lose data
	g, err := graph.ReadJSON(f)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return g, nil
}

func explain(w io.Writer, g *graph.Graph, metric string) error {
	m, inInventory := g.Metric(metric)
	consumers := g.ConsumersOf(metric)
	if !inInventory && len(consumers) == 0 {
		return fmt.Errorf("metric %q is not in the graph: no inventory saw it and no consumer references it", metric)
	}

	var b strings.Builder
	fmt.Fprintf(&b, "Metric:    %s\n", metric)
	if inInventory && m.Type != "" {
		fmt.Fprintf(&b, "Type:      %s\n", m.Type)
	}
	if inInventory {
		fmt.Fprintf(&b, "Series:    %d\n", m.Series)
	} else {
		b.WriteString("Series:    unknown (no inventory saw this metric)\n")
	}
	fmt.Fprintf(&b, "Consumers: %d\n", len(consumers))

	if len(consumers) > 0 {
		b.WriteString("\n")
		tw := tabwriter.NewWriter(&b, 0, 0, 2, ' ', 0)
		rows := [][]string{{"CONSUMER", "KIND", "SOURCE", "LABELS READ"}}
		for _, c := range consumers {
			labels, all := c.LabelsFor(metric)
			read := strings.Join(labels, ", ")
			switch {
			case all:
				read = "all"
			case read == "":
				read = "none"
			}
			rows = append(rows, []string{c.ID, string(c.Kind), c.Source, read})
		}
		for _, row := range rows {
			if _, err := io.WriteString(tw, "  "+strings.Join(row, "\t")+"\n"); err != nil {
				return err
			}
		}
		if err := tw.Flush(); err != nil {
			return err
		}
	}

	b.WriteString("\n")
	b.WriteString(verdict(g, metric, consumers))
	b.WriteString("\n")

	_, err := io.WriteString(w, b.String())
	return err
}

// verdict says in one or two sentences what telesift would do with the metric.
func verdict(g *graph.Graph, metric string, consumers []graph.Consumer) string {
	var drops []recommend.Recommendation
	for _, r := range recommend.Recommend(g) {
		if r.Metric == metric {
			drops = append(drops, r)
		}
	}

	if len(consumers) == 0 {
		if len(drops) == 0 {
			return "Nothing references this metric, but it is protected, so telesift will not recommend dropping it."
		}
		return fmt.Sprintf("Nothing references this metric. Recommendation %s would drop it (%s series).",
			drops[0].ID, strconv.FormatInt(drops[0].SeriesSaved, 10))
	}

	if len(drops) == 0 {
		return "This metric is used, and every label it has is read or protected. telesift will keep it as it is."
	}
	ids := make([]string, 0, len(drops))
	for _, r := range drops {
		ids = append(ids, fmt.Sprintf("%s (label %q)", r.ID, r.Label))
	}
	return "This metric is used, so telesift will keep it. Labels no consumer reads could be dropped: " + strings.Join(ids, ", ") + "."
}
