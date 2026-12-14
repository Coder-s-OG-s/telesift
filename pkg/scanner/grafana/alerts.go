package grafana

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/Coder-s-OG-s/telesift/pkg/graph"
)

// alertRulesPath lists Grafana-managed alert rules (Grafana 9.1 and later).
const alertRulesPath = "/api/v1/provisioning/alert-rules"

// alertRule is one rule from the alert rules API.
type alertRule struct {
	UID   string       `json:"uid"`
	Title string       `json:"title"`
	Data  []alertQuery `json:"data"`
}

// alertQuery is one query or server-side expression of a rule.
type alertQuery struct {
	RefID         string          `json:"refId"`
	DatasourceUID string          `json:"datasourceUid"`
	Model         json.RawMessage `json:"model"`
}

// scanAlertRules reads Grafana-managed alert rules. Their queries hit
// Prometheus but live in Grafana, so without this a metric used only by a
// Grafana alert would look unused.
//
// A 404 means this Grafana has no alert rules API (before 9.1); legacy
// dashboard alerts use their panel's queries, which are already read. Any
// other failure, including a token without permission, is an error and
// counts as every metric, because alerts that can't be read might use any
// metric.
func (s *Scanner) scanAlertRules(ctx context.Context, root, token string, seen map[string]int) ([]graph.Consumer, error) {
	body, err := s.get(ctx, root+alertRulesPath, token)
	if err != nil {
		var status *httpStatusError
		denied := false
		if errors.As(err, &status) {
			switch status.code {
			case http.StatusNotFound:
				return nil, nil
			case http.StatusUnauthorized, http.StatusForbidden:
				denied = true
			}
		}
		// Scrub first: the hint is ours and safe, the server's text may not be.
		err = scrub(err, token)
		if denied {
			err = fmt.Errorf("%w (the token needs permission to read alert rules: alert.provisioning:read, or the Admin role)", err)
		}
		return []graph.Consumer{unmatched(root+alertRulesPath, seen)}, &FileError{Path: root + alertRulesPath, Err: err}
	}

	var rules []alertRule
	if err := json.Unmarshal(body, &rules); err != nil {
		return []graph.Consumer{unmatched(root+alertRulesPath, seen)},
			&FileError{Path: root + alertRulesPath, Err: fmt.Errorf("decode grafana alert rules: %w", err)}
	}

	var consumers []graph.Consumer
	for i, rule := range rules {
		refs := alertRefs(rule)
		if len(refs) == 0 {
			continue
		}
		name := rule.UID
		if name == "" {
			name = fmt.Sprintf("rule-%d", i+1)
		}
		consumers = append(consumers, graph.Consumer{
			ID:     uniqueID(seen, "grafana:alert/"+sanitize(name)),
			Kind:   graph.KindAlertRule,
			Source: "grafana",
			Refs:   refs,
		})
	}
	return consumers, nil
}

// alertRefs returns what a rule's queries read. Server-side expressions
// (math, reduce, threshold) read no metrics, and queries to a known
// non-Prometheus datasource read none of Prometheus's. A query that might be
// Prometheus but can't be read counts as every metric.
func alertRefs(rule alertRule) []graph.Ref {
	var refs []graph.Ref
	for _, q := range rule.Data {
		if q.DatasourceUID == "__expr__" || q.DatasourceUID == "-100" {
			continue
		}
		var model struct {
			Expr       string          `json:"expr"`
			Datasource datasourceField `json:"datasource"`
		}
		if err := json.Unmarshal(q.Model, &model); err != nil {
			refs = append(refs, everyMetric())
			continue
		}
		if model.Datasource.set && !isProm(model.Datasource) {
			continue
		}
		if strings.TrimSpace(model.Expr) == "" {
			refs = append(refs, everyMetric())
			continue
		}
		refs = append(refs, targetRefs(model.Expr, "")...)
	}
	return refs
}
