package grafana

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Coder-s-OG-s/telesift/pkg/graph"
)

const (
	// maxRetryWait caps one Retry-After wait so a bad header cannot stall a scan.
	maxRetryWait = 5 * time.Second
	// defaultAPITimeout is used when the caller does not set a timeout or a client.
	defaultAPITimeout  = 30 * time.Second
	defaultConcurrency = 4
	defaultPageLimit   = 1000
	maxSearchPages     = 100
)

// Option configures the Grafana HTTP API.
type Option func(*Scanner)

// WithAPI also reads dashboards from Grafana. rawURL is the server root,
// for example http://grafana:3000. The token is not written into an error.
func (s *Scanner) WithAPI(rawURL string, opts ...Option) *Scanner {
	s.apiURL = rawURL
	for _, opt := range opts {
		if opt != nil {
			opt(s)
		}
	}
	return s
}

// WithBearerToken sets the service account token.
func WithBearerToken(token string) Option {
	return func(s *Scanner) { s.bearer = token }
}

// WithBearerTokenFile reads the service account token from path at scan time.
func WithBearerTokenFile(path string) Option {
	return func(s *Scanner) { s.tokenFile = path }
}

// WithBearerTokenEnv reads the service account token from an environment variable.
func WithBearerTokenEnv(name string) Option {
	return func(s *Scanner) { s.tokenEnv = name }
}

// WithTimeout sets the HTTP client timeout. It is ignored when WithHTTPClient
// supplies the client.
func WithTimeout(d time.Duration) Option {
	return func(s *Scanner) { s.timeout = d }
}

// WithHTTPClient uses client for Grafana requests. Tests use this to point
// at a local server.
func WithHTTPClient(client *http.Client) Option {
	return func(s *Scanner) { s.httpClient = client }
}

// WithConcurrency limits how many dashboard fetches run at once.
// A value below 1 keeps the default of 4.
func WithConcurrency(n int) Option {
	return func(s *Scanner) { s.concurrency = n }
}

type searchHit struct {
	UID  string `json:"uid"`
	Type string `json:"type"`
}

func (s *Scanner) scanAPI(ctx context.Context, seen map[string]int) ([]graph.Consumer, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	root, err := grafanaRoot(s.apiURL)
	if err != nil {
		return []graph.Consumer{unmatched("grafana", seen)}, &FileError{Path: "grafana", Err: err}
	}
	token, err := s.bearerToken()
	if err != nil {
		return []graph.Consumer{unmatched(root, seen)}, &FileError{Path: root, Err: scrub(err, token)}
	}
	uids, err := s.searchDashboards(ctx, root, token)
	if err != nil {
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			return nil, err
		}
		consumers := []graph.Consumer{unmatched(root, seen)}
		found, ferr := s.fetchDashboards(ctx, root, token, uids, seen)
		consumers = append(consumers, found...)
		alerts, aerr := s.scanAlertRules(ctx, root, token, seen)
		consumers = append(consumers, alerts...)
		return consumers, errors.Join(&FileError{Path: root, Err: scrub(err, token)}, ferr, aerr)
	}
	consumers, err := s.fetchDashboards(ctx, root, token, uids, seen)
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return consumers, err
	}
	alerts, aerr := s.scanAlertRules(ctx, root, token, seen)
	return append(consumers, alerts...), errors.Join(err, aerr)
}

func (s *Scanner) searchDashboards(ctx context.Context, root, token string) ([]string, error) {
	limit := s.pageLimit
	if limit <= 0 {
		limit = defaultPageLimit
	}
	var uids []string
	seenUID := map[string]struct{}{}
	for page := 1; page <= maxSearchPages; page++ {
		if err := ctx.Err(); err != nil {
			return uids, err
		}
		endpoint := root + "/api/search?" + url.Values{
			"type":  {"dash-db"},
			"limit": {strconv.Itoa(limit)},
			"page":  {strconv.Itoa(page)},
		}.Encode()
		body, err := s.get(ctx, endpoint, token)
		if err != nil {
			return uids, err
		}
		var hits []searchHit
		if err := json.Unmarshal(body, &hits); err != nil {
			return uids, fmt.Errorf("decode grafana search: %w", err)
		}
		if len(hits) == 0 {
			return uids, nil
		}
		for _, hit := range hits {
			if hit.UID == "" || (hit.Type != "" && hit.Type != "dash-db") {
				continue
			}
			if _, ok := seenUID[hit.UID]; ok {
				continue
			}
			seenUID[hit.UID] = struct{}{}
			uids = append(uids, hit.UID)
		}
		if len(hits) < limit {
			return uids, nil
		}
	}
	return uids, errors.New("grafana search did not finish")
}

func (s *Scanner) fetchDashboards(ctx context.Context, root, token string, uids []string, seen map[string]int) ([]graph.Consumer, error) {
	if len(uids) == 0 {
		return nil, nil
	}
	type result struct {
		uid  string
		dash dashboard
		err  error
	}
	results := make([]result, len(uids))
	conc := s.concurrency
	if conc < 1 {
		conc = defaultConcurrency
	}
	if conc > len(uids) {
		conc = len(uids)
	}
	sem := make(chan struct{}, conc)
	var wg sync.WaitGroup
	for i, uid := range uids {
		if err := ctx.Err(); err != nil {
			results[i] = result{uid: uid, err: err}
			continue
		}
		wg.Add(1)
		sem <- struct{}{}
		go func(i int, uid string) {
			defer wg.Done()
			defer func() { <-sem }()
			dash, err := s.getDashboard(ctx, root, token, uid)
			results[i] = result{uid: uid, dash: dash, err: err}
		}(i, uid)
	}
	wg.Wait()

	var consumers []graph.Consumer
	var failures []error
	canceled := false
	for _, r := range results {
		if r.err == nil && r.uid == "" {
			continue
		}
		if errors.Is(r.err, context.Canceled) || errors.Is(r.err, context.DeadlineExceeded) {
			canceled = true
			continue
		}
		if r.err != nil {
			failures = append(failures, &FileError{Path: r.uid, Err: scrub(r.err, token)})
			consumers = append(consumers, unmatched(r.uid, seen))
			continue
		}
		consumers = append(consumers, dashboardConsumers(r.uid, r.dash, seen)...)
	}
	if canceled {
		return consumers, errors.Join(append(failures, ctx.Err())...)
	}
	return consumers, errors.Join(failures...)
}

func (s *Scanner) getDashboard(ctx context.Context, root, token, uid string) (dashboard, error) {
	endpoint := root + "/api/dashboards/uid/" + url.PathEscape(uid)
	body, err := s.get(ctx, endpoint, token)
	if err != nil {
		return dashboard{}, err
	}
	return parseDashboard(body)
}

func (s *Scanner) bearerToken() (string, error) {
	if s.bearer != "" {
		return s.bearer, nil
	}
	if s.tokenFile != "" {
		b, err := os.ReadFile(s.tokenFile)
		if err != nil {
			return "", err
		}
		token := strings.TrimSpace(string(b))
		if token == "" {
			return "", errors.New("bearer token file is empty")
		}
		return token, nil
	}
	if s.tokenEnv != "" {
		token := strings.TrimSpace(os.Getenv(s.tokenEnv))
		if token == "" {
			return "", fmt.Errorf("bearer token environment variable %s is empty", s.tokenEnv)
		}
		return token, nil
	}
	return "", nil
}

func (s *Scanner) client() *http.Client {
	if s.httpClient != nil {
		return s.httpClient
	}
	timeout := s.timeout
	if timeout <= 0 {
		timeout = defaultAPITimeout
	}
	return &http.Client{Timeout: timeout}
}

func (s *Scanner) get(ctx context.Context, endpoint, token string) ([]byte, error) {
	for attempt := 0; attempt < 2; attempt++ {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
		if err != nil {
			return nil, err
		}
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		resp, err := s.client().Do(req)
		if err != nil {
			return nil, err
		}
		if resp.StatusCode == http.StatusTooManyRequests && attempt == 0 {
			wait := retryAfter(resp.Header.Get("Retry-After"))
			_ = resp.Body.Close()
			timer := time.NewTimer(wait)
			select {
			case <-ctx.Done():
				timer.Stop()
				return nil, ctx.Err()
			case <-timer.C:
			}
			continue
		}
		body, err := io.ReadAll(io.LimitReader(resp.Body, 32<<20))
		_ = resp.Body.Close()
		if err != nil {
			return nil, err
		}
		if resp.StatusCode != http.StatusOK {
			return nil, statusError(resp.StatusCode, resp.Status, body)
		}
		return body, nil
	}
	return nil, errors.New("grafana returned 429")
}

// httpStatusError is a non-200 answer from Grafana. code lets callers tell,
// for example, a missing endpoint from a missing permission.
type httpStatusError struct {
	code int
	msg  string
}

func (e *httpStatusError) Error() string { return e.msg }

func statusError(code int, status string, body []byte) error {
	var parsed struct {
		Message string `json:"message"`
	}
	if json.Unmarshal(body, &parsed) == nil && parsed.Message != "" {
		return &httpStatusError{code: code, msg: fmt.Sprintf("grafana returned %s: %s", status, parsed.Message)}
	}
	return &httpStatusError{code: code, msg: fmt.Sprintf("grafana returned %s", status)}
}

func retryAfter(v string) time.Duration {
	if v == "" {
		return time.Second
	}
	if n, err := strconv.Atoi(strings.TrimSpace(v)); err == nil {
		if n < 0 {
			return 0
		}
		d := time.Duration(n) * time.Second
		if d > maxRetryWait {
			return maxRetryWait
		}
		return d
	}
	when, err := http.ParseTime(v)
	if err != nil {
		return time.Second
	}
	d := time.Until(when)
	if d < 0 {
		return 0
	}
	if d > maxRetryWait {
		return maxRetryWait
	}
	return d
}

func grafanaRoot(raw string) (string, error) {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
		return "", errors.New("not an http or https url")
	}
	if u.User != nil {
		return "", errors.New("credentials belong in a token file or environment variable")
	}
	u.Path = strings.TrimSuffix(u.Path, "/")
	u.Path = strings.TrimSuffix(u.Path, "/api")
	u.RawQuery = ""
	u.Fragment = ""
	return u.String(), nil
}

func scrub(err error, secrets ...string) error {
	if err == nil {
		return nil
	}
	msg := err.Error()
	for _, secret := range secrets {
		if secret != "" && strings.Contains(msg, secret) {
			return errors.New("grafana request failed")
		}
	}
	return err
}
