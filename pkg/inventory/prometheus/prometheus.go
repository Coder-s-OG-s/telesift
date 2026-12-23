// Package prometheus implements an inventory.Inventory that reads metrics,
// active series counts, and label cardinalities from a Prometheus instance
// via its HTTP API.
//
// Endpoints called:
//  1. GET /api/v1/label/__name__/values: 1 request to discover all metric names.
//  2. GET /api/v1/status/tsdb: 1 request to retrieve top series counts by metric.
//     If this endpoint fails or is disabled/truncated, it falls back to:
//     GET /api/v1/query?query=count by (__name__) ({__name__=~".+"})
//  3. Metric label cardinality:
//     - Small metrics (series <= SeriesThreshold, default 500):
//     GET /api/v1/series?match[]=<metric> (1 request per metric) to inspect all
//     label pairs and compute exact distinct values in memory.
//     - Large metrics (series > SeriesThreshold):
//     GET /api/v1/labels?match[]=<metric> (1 request) to discover label names,
//     followed by GET /api/v1/query?query=count(count by (<label>) (<metric>))
//     for each label.
//
// /api/v1/series and /api/v1/labels are limited to the last hour
// (WithLookback), so Prometheus doesn't read its whole retention and old
// label values don't inflate the counts.
//
// Every PromQL query starts with the comment line QueryMarker. Prometheus
// logs these queries like any other, and the query log scanner skips the
// marker so telesift's own queries don't count as someone using a metric.
//
// Query cost on large servers:
// A server with N metrics makes approximately 1 (metric discovery) + 1 (tsdb/count)
// + N (series/label inspection) HTTP requests. On instances with thousands of
// metrics, requests are bounded by a configurable concurrency worker pool
// (WithConcurrency, default 5) and timeouts to minimize load on the Prometheus server.
package prometheus

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Coder-s-OG-s/telesift/pkg/graph"
	"github.com/Coder-s-OG-s/telesift/pkg/inventory"
)

// Default configuration constants.
const (
	DefaultName            = "prometheus"
	DefaultTimeout         = 30 * time.Second
	DefaultConcurrency     = 5
	DefaultSeriesThreshold = 500
	DefaultLookback        = time.Hour

	// QueryMarker starts every PromQL query this inventory sends. It is a
	// PromQL comment, so Prometheus ignores it, but it shows up in the query
	// log, where the query log scanner uses it to skip these queries.
	QueryMarker = "# telesift:inventory\n"
)

var _ inventory.Inventory = (*Inventory)(nil)

// Option configures an Inventory instance.
type Option func(*Inventory)

// WithName sets the inventory identifier name.
func WithName(name string) Option {
	return func(inv *Inventory) {
		if name != "" {
			inv.name = name
		}
	}
}

// WithBearerToken sets a Bearer token for authentication.
// Tokens are used in HTTP headers and are never logged.
func WithBearerToken(token string) Option {
	return func(inv *Inventory) {
		inv.bearerToken = token
	}
}

// WithBasicAuth sets username and password for basic HTTP authentication.
// Credentials are used in HTTP headers and are never logged.
func WithBasicAuth(user, password string) Option {
	return func(inv *Inventory) {
		inv.basicAuthUser = user
		inv.basicAuthPass = password
	}
}

// WithTimeout sets the HTTP client timeout.
func WithTimeout(timeout time.Duration) Option {
	return func(inv *Inventory) {
		if timeout > 0 {
			inv.timeout = timeout
		}
	}
}

// WithConcurrency limits concurrent HTTP requests made to Prometheus.
func WithConcurrency(concurrency int) Option {
	return func(inv *Inventory) {
		if concurrency > 0 {
			inv.concurrency = concurrency
		}
	}
}

// WithSeriesThreshold sets the maximum series count below which
// /api/v1/series is used to inspect all series in a single request.
func WithSeriesThreshold(threshold int) Option {
	return func(inv *Inventory) {
		if threshold >= 0 {
			inv.seriesThreshold = threshold
		}
	}
}

// WithLookback sets how far back /api/v1/series and /api/v1/labels look
// when collecting labels. The default is one hour.
func WithLookback(d time.Duration) Option {
	return func(inv *Inventory) {
		if d > 0 {
			inv.lookback = d
		}
	}
}

// WithHTTPClient allows passing a custom *http.Client.
func WithHTTPClient(client *http.Client) Option {
	return func(inv *Inventory) {
		if client != nil {
			inv.client = client
		}
	}
}

// WithTLSConfig sets a custom *tls.Config on the HTTP transport.
func WithTLSConfig(tlsConfig *tls.Config) Option {
	return func(inv *Inventory) {
		inv.tlsConfig = tlsConfig
	}
}

// Inventory collects metrics from a Prometheus server.
type Inventory struct {
	name            string
	baseURL         string
	client          *http.Client
	tlsConfig       *tls.Config
	bearerToken     string
	basicAuthUser   string
	basicAuthPass   string
	timeout         time.Duration
	concurrency     int
	seriesThreshold int
	lookback        time.Duration
}

// New creates a new Prometheus inventory client.
func New(baseURL string, opts ...Option) (*Inventory, error) {
	trimmed := strings.TrimRight(baseURL, "/")
	if trimmed == "" {
		return nil, errors.New("prometheus: base URL cannot be empty")
	}
	parsedURL, err := url.Parse(trimmed)
	if err != nil || (parsedURL.Scheme != "http" && parsedURL.Scheme != "https") {
		return nil, fmt.Errorf("prometheus: invalid base URL %q", baseURL)
	}

	inv := &Inventory{
		name:            DefaultName,
		baseURL:         trimmed,
		timeout:         DefaultTimeout,
		concurrency:     DefaultConcurrency,
		seriesThreshold: DefaultSeriesThreshold,
		lookback:        DefaultLookback,
	}

	for _, opt := range opts {
		opt(inv)
	}

	if inv.client == nil {
		transport := http.DefaultTransport.(*http.Transport).Clone()
		if inv.tlsConfig != nil {
			transport.TLSClientConfig = inv.tlsConfig
		}
		inv.client = &http.Client{
			Transport: transport,
			Timeout:   inv.timeout,
		}
	}

	return inv, nil
}

// Name returns the inventory identifier.
func (inv *Inventory) Name() string {
	return inv.name
}

// Collect queries Prometheus and returns all metrics with their series
// and label cardinality counts.
func (inv *Inventory) Collect(ctx context.Context) ([]graph.Metric, error) {
	// 1. Discover all metric names.
	metricNames, err := inv.fetchMetricNames(ctx)
	if err != nil {
		return nil, err
	}
	if len(metricNames) == 0 {
		return []graph.Metric{}, nil
	}

	// 2. Fetch series count per metric.
	seriesCounts, err := inv.fetchSeriesCounts(ctx, metricNames)
	if err != nil {
		return nil, err
	}

	// 3. Collect label cardinality per metric concurrently.
	metrics := make([]graph.Metric, len(metricNames))
	sem := make(chan struct{}, inv.concurrency)
	childCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	var (
		wg       sync.WaitGroup
		firstErr error
		errMu    sync.Mutex
	)

	for i, name := range metricNames {
		// Stop starting work once something failed or ctx ended, but fall
		// through to wg.Wait so no worker outlives Collect.
		if childCtx.Err() != nil {
			break
		}

		errMu.Lock()
		if firstErr != nil {
			errMu.Unlock()
			break
		}
		errMu.Unlock()

		wg.Add(1)
		sem <- struct{}{}

		go func(idx int, metricName string) {
			defer wg.Done()
			defer func() { <-sem }()

			seriesCount := seriesCounts[metricName]
			m, mErr := inv.collectMetricDetails(childCtx, metricName, seriesCount)
			if mErr != nil {
				errMu.Lock()
				if firstErr == nil {
					firstErr = mErr
					cancel() // Cancel remaining in-flight requests early
				}
				errMu.Unlock()
				return
			}

			metrics[idx] = m
		}(i, name)
	}

	wg.Wait()

	if firstErr != nil {
		return nil, firstErr
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	// Types are a nice-to-have: if the metadata API fails, every metric
	// keeps an unknown type and the inventory still succeeds.
	if types, err := inv.fetchMetadata(ctx); err == nil {
		for i := range metrics {
			metrics[i].Type = metricType(metrics[i].Name, types)
		}
	}

	// Sort metrics deterministically by name.
	sort.Slice(metrics, func(i, j int) bool {
		return metrics[i].Name < metrics[j].Name
	})

	return metrics, nil
}

// fetchMetricNames retrieves all metric names from /api/v1/label/__name__/values.
func (inv *Inventory) fetchMetricNames(ctx context.Context) ([]string, error) {
	relURL := "/api/v1/label/__name__/values"
	var resp apiResponse[[]string]
	if err := inv.get(ctx, relURL, nil, &resp); err != nil {
		return nil, fmt.Errorf("prometheus: fetch metric names: %w", err)
	}
	if resp.Status != "success" {
		return nil, fmt.Errorf("prometheus: %s: %s", resp.ErrorType, resp.Error)
	}

	out := make([]string, 0, len(resp.Data))
	for _, name := range resp.Data {
		if strings.TrimSpace(name) != "" {
			out = append(out, name)
		}
	}
	sort.Strings(out)
	return out, nil
}

// fetchSeriesCounts tries /api/v1/status/tsdb first, and falls back to
// count by (__name__) ({__name__=~".+"}) if needed.
func (inv *Inventory) fetchSeriesCounts(ctx context.Context, metricNames []string) (map[string]int64, error) {
	counts := make(map[string]int64, len(metricNames))

	// Attempt /api/v1/status/tsdb
	tsdbCounts, err := inv.fetchTSDBSeriesCounts(ctx)
	if err == nil && len(tsdbCounts) > 0 {
		for k, v := range tsdbCounts {
			counts[k] = v
		}
		// If TSDB status returned counts for all discovered metrics, we are done.
		allFound := true
		for _, name := range metricNames {
			if _, ok := counts[name]; !ok {
				allFound = false
				break
			}
		}
		if allFound {
			return counts, nil
		}
	}

	// Fallback to PromQL query: count by (__name__) ({__name__=~".+"})
	queryCounts, qErr := inv.fetchQuerySeriesCounts(ctx)
	if qErr != nil {
		// If TSDB had partial counts and query failed, return partial rather than failing completely.
		if len(counts) > 0 {
			return counts, nil
		}
		return nil, fmt.Errorf("prometheus: fetch series counts: %w", qErr)
	}

	for k, v := range queryCounts {
		counts[k] = v
	}

	return counts, nil
}

type tsdbStatusData struct {
	SeriesCountByMetricName []struct {
		Name  string `json:"name"`
		Value int64  `json:"value"`
	} `json:"seriesCountByMetricName"`
}

func (inv *Inventory) fetchTSDBSeriesCounts(ctx context.Context) (map[string]int64, error) {
	var resp apiResponse[tsdbStatusData]
	q := url.Values{}
	q.Set("limit", "1000000") // request all available metrics if server supports limit
	if err := inv.get(ctx, "/api/v1/status/tsdb", q, &resp); err != nil {
		return nil, err
	}
	if resp.Status != "success" {
		return nil, fmt.Errorf("prometheus: %s: %s", resp.ErrorType, resp.Error)
	}

	counts := make(map[string]int64, len(resp.Data.SeriesCountByMetricName))
	for _, item := range resp.Data.SeriesCountByMetricName {
		counts[item.Name] = item.Value
	}
	return counts, nil
}

type queryResultData struct {
	ResultType string `json:"resultType"`
	Result     []struct {
		Metric map[string]string `json:"metric"`
		Value  [2]any            `json:"value"`
	} `json:"result"`
}

func (inv *Inventory) fetchQuerySeriesCounts(ctx context.Context) (map[string]int64, error) {
	var resp apiResponse[queryResultData]
	q := url.Values{}
	q.Set("query", `count by (__name__) ({__name__=~".+"})`)
	if err := inv.get(ctx, "/api/v1/query", q, &resp); err != nil {
		return nil, err
	}
	if resp.Status != "success" {
		return nil, fmt.Errorf("prometheus: %s: %s", resp.ErrorType, resp.Error)
	}

	counts := make(map[string]int64, len(resp.Data.Result))
	for _, r := range resp.Data.Result {
		name := r.Metric["__name__"]
		if name == "" {
			continue
		}
		if len(r.Value) >= 2 {
			if parsed, err := parseSampleValue(r.Value[1]); err == nil {
				counts[name] = parsed
			}
		}
	}
	return counts, nil
}

// collectMetricDetails fetches labels and their distinct value counts.
func (inv *Inventory) collectMetricDetails(ctx context.Context, metricName string, seriesCount int64) (graph.Metric, error) {
	// For small metrics (series <= threshold), use /api/v1/series.
	if seriesCount <= int64(inv.seriesThreshold) {
		m, err := inv.collectViaSeriesEndpoint(ctx, metricName, seriesCount)
		if err == nil {
			return m, nil
		}
		// If /api/v1/series fails, fall back to per-label queries.
	}

	return inv.collectViaLabelQueries(ctx, metricName, seriesCount)
}

func (inv *Inventory) collectViaSeriesEndpoint(ctx context.Context, metricName string, knownSeries int64) (graph.Metric, error) {
	var resp apiResponse[[]map[string]string]
	q := url.Values{}
	q.Set("match[]", fmt.Sprintf("{__name__=%q}", metricName))
	q.Set("start", inv.lookbackStart())

	if err := inv.get(ctx, "/api/v1/series", q, &resp); err != nil {
		return graph.Metric{}, err
	}
	if resp.Status != "success" {
		return graph.Metric{}, fmt.Errorf("prometheus: %s: %s", resp.ErrorType, resp.Error)
	}

	distinct := make(map[string]map[string]struct{})
	for _, series := range resp.Data {
		for k, v := range series {
			if k == "__name__" {
				continue
			}
			vals, ok := distinct[k]
			if !ok {
				vals = make(map[string]struct{})
				distinct[k] = vals
			}
			vals[v] = struct{}{}
		}
	}

	labelsMap := make(map[string]int64, len(distinct))
	for k, vals := range distinct {
		labelsMap[k] = int64(len(vals))
	}

	seriesCount := knownSeries
	if seriesCount <= 0 {
		seriesCount = int64(len(resp.Data))
	}

	return graph.Metric{
		Name:   metricName,
		Series: seriesCount,
		Labels: labelsMap,
	}, nil
}

func (inv *Inventory) collectViaLabelQueries(ctx context.Context, metricName string, seriesCount int64) (graph.Metric, error) {
	// 1. Discover all label names for this metric.
	var labelsResp apiResponse[[]string]
	q := url.Values{}
	q.Set("match[]", fmt.Sprintf("{__name__=%q}", metricName))
	q.Set("start", inv.lookbackStart())
	if err := inv.get(ctx, "/api/v1/labels", q, &labelsResp); err != nil {
		return graph.Metric{}, err
	}
	if labelsResp.Status != "success" {
		return graph.Metric{}, fmt.Errorf("prometheus: %s: %s", labelsResp.ErrorType, labelsResp.Error)
	}

	labelsMap := make(map[string]int64, len(labelsResp.Data))
	for _, labelName := range labelsResp.Data {
		if labelName == "__name__" {
			continue
		}
		// Query: count(count by (<label>) ({__name__="<metric>"}))
		queryStr := labelCardinalityQuery(metricName, labelName)
		var queryResp apiResponse[queryResultData]
		qq := url.Values{}
		qq.Set("query", queryStr)
		if err := inv.get(ctx, "/api/v1/query", qq, &queryResp); err != nil {
			return graph.Metric{}, err
		}
		if queryResp.Status != "success" {
			return graph.Metric{}, fmt.Errorf("prometheus: %s: %s", queryResp.ErrorType, queryResp.Error)
		}

		var countVal int64
		if len(queryResp.Data.Result) > 0 && len(queryResp.Data.Result[0].Value) >= 2 {
			if parsed, err := parseSampleValue(queryResp.Data.Result[0].Value[1]); err == nil {
				countVal = parsed
			}
		}
		labelsMap[labelName] = countVal
	}

	return graph.Metric{
		Name:   metricName,
		Series: seriesCount,
		Labels: labelsMap,
	}, nil
}

// labelCardinalityQuery returns count(count by (<label>) ({__name__="<metric>"})).
// A label name that is not a classic identifier, such as the OpenTelemetry
// k8s.pod.name, is quoted with the Prometheus 3 syntax (by ("k8s.pod.name")):
// inserted as-is it would make the query invalid.
func labelCardinalityQuery(metricName, labelName string) string {
	return fmt.Sprintf("count(count by (%s) ({__name__=%q}))", promQLLabelName(labelName), metricName)
}

// promQLLabelName returns labelName as it can be written in a by (...) clause:
// unchanged when it matches [a-zA-Z_][a-zA-Z0-9_]*, quoted otherwise.
func promQLLabelName(labelName string) string {
	if isClassicLabelName(labelName) {
		return labelName
	}
	return strconv.Quote(labelName)
}

func isClassicLabelName(name string) bool {
	if name == "" {
		return false
	}
	for i, c := range name {
		switch {
		case c == '_', c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z':
		case i > 0 && c >= '0' && c <= '9':
		default:
			return false
		}
	}
	return true
}

// parseSampleValue safely parses Prometheus metric sample values which may be
// represented as float strings (e.g. "5.0" or "5") or float numbers in JSON.
func parseSampleValue(val any) (int64, error) {
	switch v := val.(type) {
	case string:
		f, err := strconv.ParseFloat(v, 64)
		if err != nil {
			return 0, err
		}
		return int64(f), nil
	case float64:
		return int64(v), nil
	case json.Number:
		f, err := v.Float64()
		if err != nil {
			return 0, err
		}
		return int64(f), nil
	default:
		return 0, fmt.Errorf("unexpected value type %T", val)
	}
}

type apiResponse[T any] struct {
	Status    string `json:"status"`
	Data      T      `json:"data"`
	ErrorType string `json:"errorType,omitempty"`
	Error     string `json:"error,omitempty"`
}

// lookbackStart is the start parameter for /api/v1/series and /api/v1/labels.
func (inv *Inventory) lookbackStart() string {
	return strconv.FormatInt(time.Now().Add(-inv.lookback).Unix(), 10)
}

func (inv *Inventory) get(ctx context.Context, path string, query url.Values, target any) error {
	fullURL := inv.baseURL + path
	if q := query.Get("query"); q != "" {
		query.Set("query", QueryMarker+q)
	}
	if len(query) > 0 {
		fullURL += "?" + query.Encode()
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, fullURL, nil)
	if err != nil {
		return err
	}

	// Apply authentication without logging credentials.
	if inv.bearerToken != "" {
		req.Header.Set("Authorization", "Bearer "+inv.bearerToken)
	} else if inv.basicAuthUser != "" {
		req.SetBasicAuth(inv.basicAuthUser, inv.basicAuthPass)
	}

	resp, err := inv.client.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 1024))
		return fmt.Errorf("HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}

	return json.NewDecoder(resp.Body).Decode(target)
}
