package promrules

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
	"time"

	"github.com/prometheus/prometheus/model/rulefmt"

	"github.com/Coder-s-OG-s/telesift/pkg/graph"
)

// maxRetryWait caps a single Retry-After wait. The rules API is one request
// with no pages, and a bad Retry-After must not stall the scan.
const maxRetryWait = 5 * time.Second

// defaultAPITimeout is the HTTP timeout when the caller does not set one
// and does not pass its own client.
const defaultAPITimeout = 30 * time.Second

// Option configures GET /api/v1/rules.
type Option func(*Scanner)

// WithAPI also reads rules from Prometheus. rawURL is the server root, for
// example http://prometheus:9090, or the full /api/v1/rules URL. A token
// passed through the options is not written into an error.
func (s *Scanner) WithAPI(rawURL string, opts ...Option) *Scanner {
	s.apiURL = rawURL
	for _, opt := range opts {
		if opt != nil {
			opt(s)
		}
	}
	return s
}

// WithBearerToken sets the Authorization bearer token.
func WithBearerToken(token string) Option {
	return func(s *Scanner) { s.bearer = token }
}

// WithBearerTokenFile reads the bearer token from path at scan time.
func WithBearerTokenFile(path string) Option {
	return func(s *Scanner) { s.tokenFile = path }
}

// WithBearerTokenEnv reads the bearer token from an environment variable.
func WithBearerTokenEnv(name string) Option {
	return func(s *Scanner) { s.tokenEnv = name }
}

// WithBasicAuth sets HTTP basic auth. The password is not written into an error.
func WithBasicAuth(user, password string) Option {
	return func(s *Scanner) {
		s.basicUser = user
		s.basicPass = password
	}
}

// WithTimeout sets the HTTP client timeout. It is ignored when WithHTTPClient
// supplies the client.
func WithTimeout(d time.Duration) Option {
	return func(s *Scanner) { s.timeout = d }
}

// WithHeader sends an extra request header, for example X-Scope-OrgID for
// a Mimir or Cortex tenant. Its value is not written into an error.
func WithHeader(name, value string) Option {
	return func(s *Scanner) {
		if s.headers == nil {
			s.headers = map[string]string{}
		}
		s.headers[name] = value
	}
}

// WithSource names this rules API in consumer IDs, as
// promrules:<source>/<file>/<group>/<rule>. Use it when several rulers are
// scanned, so the same rule file loaded by two of them gives two consumers
// rather than a duplicate ID. Without it, IDs match a scan of the files.
func WithSource(name string) Option {
	return func(s *Scanner) { s.source = name }
}

// WithHTTPClient uses client for the rules request. Tests use this to point
// at a local server.
func WithHTTPClient(client *http.Client) Option {
	return func(s *Scanner) { s.httpClient = client }
}

type apiGroup struct {
	Name  string    `json:"name"`
	File  string    `json:"file"`
	Rules []apiRule `json:"rules"`
}

type apiRule struct {
	Name        string            `json:"name"`
	Query       string            `json:"query"`
	Type        string            `json:"type"`
	Labels      map[string]string `json:"labels"`
	Annotations map[string]string `json:"annotations"`
}

type rulesResponse struct {
	Status string `json:"status"`
	Error  string `json:"error"`
	Data   struct {
		Groups []apiGroup `json:"groups"`
	} `json:"data"`
}

func (s *Scanner) scanAPI(ctx context.Context, seen map[string]int) ([]graph.Consumer, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	endpoint, err := rulesEndpoint(s.apiURL)
	if err != nil {
		return []graph.Consumer{unmatchedFile("prometheus", seen)}, &FileError{Path: "prometheus", Err: err}
	}
	token, err := s.bearerToken()
	if err != nil {
		return []graph.Consumer{unmatchedFile(endpoint, seen)}, &FileError{Path: endpoint, Err: scrub(err, token, s.basicPass)}
	}
	body, err := s.fetchRules(ctx, endpoint, token)
	if err != nil {
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			return nil, err
		}
		return []graph.Consumer{unmatchedFile(endpoint, seen)}, &FileError{Path: endpoint, Err: scrub(err, token, s.basicPass)}
	}

	var parsed rulesResponse
	if err := json.Unmarshal(body, &parsed); err != nil {
		return []graph.Consumer{unmatchedFile(endpoint, seen)}, &FileError{Path: endpoint, Err: fmt.Errorf("decode prometheus rules: %w", err)}
	}
	if parsed.Status != "success" {
		msg := parsed.Error
		if msg == "" {
			msg = "prometheus rules status " + parsed.Status
		}
		return []graph.Consumer{unmatchedFile(endpoint, seen)}, &FileError{Path: endpoint, Err: scrub(errors.New(msg), token, s.basicPass)}
	}

	var consumers []graph.Consumer
	for gi, group := range parsed.Data.Groups {
		groupName := group.Name
		if groupName == "" {
			groupName = fmt.Sprintf("group-%d", gi+1)
		}
		file := group.File
		if file == "" {
			file = endpoint
		}
		if s.source != "" {
			file = s.source + "/" + file
		}
		for ri, rule := range group.Rules {
			consumers = append(consumers, ruleConsumer(file, groupName, ri, apiRule2Rule(rule), seen))
		}
	}
	return consumers, nil
}

// apiRule2Rule turns a rule from /api/v1/rules into the same rulefmt.Rule
// a rule file produces, so both paths share ruleConsumer.
func apiRule2Rule(rule apiRule) rulefmt.Rule {
	node := rulefmt.Rule{
		Expr:        rule.Query,
		Labels:      rule.Labels,
		Annotations: rule.Annotations,
	}
	if rule.Type == "recording" {
		node.Record = rule.Name
		return node
	}
	node.Alert = rule.Name
	return node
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

func (s *Scanner) fetchRules(ctx context.Context, endpoint, token string) ([]byte, error) {
	for attempt := 0; attempt < 2; attempt++ {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
		if err != nil {
			return nil, err
		}
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		} else if s.basicUser != "" || s.basicPass != "" {
			req.SetBasicAuth(s.basicUser, s.basicPass)
		}
		for name, value := range s.headers {
			req.Header.Set(name, value)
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
			return nil, statusError(resp.Status, body)
		}
		return body, nil
	}
	return nil, errors.New("prometheus returned 429")
}

func statusError(status string, body []byte) error {
	var parsed struct {
		Error string `json:"error"`
	}
	if json.Unmarshal(body, &parsed) == nil && parsed.Error != "" {
		return fmt.Errorf("prometheus returned %s: %s", status, parsed.Error)
	}
	return fmt.Errorf("prometheus returned %s", status)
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

func rulesEndpoint(raw string) (string, error) {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
		return "", errors.New("not an http or https url")
	}
	if u.User != nil {
		return "", errors.New("credentials belong in a token file or environment variable")
	}
	path := strings.TrimSuffix(u.Path, "/")
	switch {
	case path == "":
		u.Path = "/api/v1/rules"
	case strings.HasSuffix(path, "/api/v1/rules"):
		u.Path = path
	default:
		u.Path = path + "/api/v1/rules"
	}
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
			return errors.New("prometheus rules request failed")
		}
	}
	return err
}
