package otelpolicy

import (
	"bytes"
	"context"
	"encoding/json"
	"testing"

	"github.com/Coder-s-OG-s/telesift/pkg/emit"
	"github.com/Coder-s-OG-s/telesift/pkg/recommend"
)

var _ emit.Emitter = (*Emitter)(nil)

func TestEmit(t *testing.T) {
	recs := []recommend.Recommendation{
		{ID: "drop-metric-unused", Kind: recommend.KindDropMetric, Metric: "unused", Reason: "no consumers"},
		{ID: "drop-label-x-pod", Kind: recommend.KindDropLabel, Metric: "x", Label: "pod"},
	}

	var buf bytes.Buffer
	skipped, err := New().Emit(context.Background(), recs, &buf)
	if err != nil {
		t.Fatal(err)
	}
	if skipped != 1 {
		t.Errorf("skipped = %d, want 1", skipped)
	}

	var got []map[string]any
	if err := json.Unmarshal(buf.Bytes(), &got); err != nil {
		t.Fatalf("output is not valid JSON: %v\n%s", err, buf.String())
	}
	if len(got) != 1 {
		t.Fatalf("got %d policies, want 1", len(got))
	}

	metric, ok := got[0]["metric"].(map[string]any)
	if !ok {
		t.Fatalf("policy has no metric target: %v", got[0])
	}
	if keep, ok := metric["keep"].(bool); !ok || keep {
		t.Errorf("keep = %v, want false", metric["keep"])
	}
	match := metric["match"].([]any)[0].(map[string]any)
	if match["metric_field"] != "name" || match["exact"] != "unused" {
		t.Errorf("match = %v, want metric_field=name exact=unused", match)
	}
}

func TestEmitEmpty(t *testing.T) {
	var buf bytes.Buffer
	if _, err := New().Emit(context.Background(), nil, &buf); err != nil {
		t.Fatal(err)
	}
	if got := bytes.TrimSpace(buf.Bytes()); string(got) != "[]" {
		t.Errorf("empty input = %s, want []", got)
	}
}
