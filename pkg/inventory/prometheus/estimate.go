package prometheus

import (
	"context"
	"errors"
	"fmt"
	"net/url"

	"github.com/Coder-s-OG-s/telesift/pkg/recommend"
)

// RemainingSeries returns how many series metric would have after label is
// aggregated away: the result of count(count without (label) (metric)).
// recommend.ApplySeriesSaved turns it into the saving for a drop_label
// recommendation. The query carries QueryMarker like every other query.
func (inv *Inventory) RemainingSeries(ctx context.Context, metric, label string) (int64, error) {
	query, err := recommend.DropLabelQuery(metric, label)
	if err != nil {
		return 0, err
	}
	q := url.Values{}
	q.Set("query", query)

	var resp apiResponse[queryResultData]
	if err := inv.get(ctx, "/api/v1/query", q, &resp); err != nil {
		return 0, fmt.Errorf("prometheus: remaining series for %s without %s: %w", metric, label, err)
	}
	if resp.Status != "success" {
		return 0, fmt.Errorf("prometheus: %s: %s", resp.ErrorType, resp.Error)
	}
	if len(resp.Data.Result) == 0 || len(resp.Data.Result[0].Value) < 2 {
		return 0, errors.New("prometheus: remaining series: empty result")
	}
	return parseSampleValue(resp.Data.Result[0].Value[1])
}
