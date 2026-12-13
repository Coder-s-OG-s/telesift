package promrules

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/Coder-s-OG-s/telesift/pkg/graph"
)

func TestAPIMatchesFileScan(t *testing.T) {
	path := corpusPath(t)
	fileConsumers, err := New(path).Scan(context.Background())
	if err != nil {
		t.Fatalf("file scan: %v", err)
	}

	body := rulesBody(t, path)
	var gotAuth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/rules" {
			http.NotFound(w, r)
			return
		}
		gotAuth = r.Header.Get("Authorization")
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(body)
	}))
	t.Cleanup(srv.Close)

	apiConsumers, err := New().WithAPI(srv.URL, WithHTTPClient(srv.Client())).Scan(context.Background())
	if err != nil {
		t.Fatalf("api scan: %v", err)
	}
	if gotAuth != "" {
		t.Fatal("request sent credentials when none were configured")
	}
	if !reflect.DeepEqual(apiConsumers, fileConsumers) {
		t.Fatalf("api consumers differ from the file scan:\n got %#v\nwant %#v", apiConsumers, fileConsumers)
	}
}

func TestAPIRetries429Once(t *testing.T) {
	path := corpusPath(t)
	hits := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
		if hits == 1 {
			w.Header().Set("Retry-After", "0")
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		_, _ = w.Write(rulesBody(t, path))
	}))
	t.Cleanup(srv.Close)

	got, err := New().WithAPI(srv.URL+"/api/v1/rules", WithHTTPClient(srv.Client())).Scan(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if hits != 2 {
		t.Fatalf("requests: %d", hits)
	}
	want, err := New(path).Scan(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatal("consumers after one retry differ from the file scan")
	}
}

func TestAPIFailureCountsAsEveryMetric(t *testing.T) {
	const token = "super-secret-token"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+token {
			http.Error(w, "missing", http.StatusUnauthorized)
			return
		}
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = w.Write([]byte(`{"status":"error","error":"bad token super-secret-token"}`))
	}))
	t.Cleanup(srv.Close)

	consumers, err := New().WithAPI(srv.URL, WithBearerToken(token), WithHTTPClient(srv.Client())).Scan(context.Background())
	if err == nil {
		t.Fatal("expected an error")
	}
	if strings.Contains(err.Error(), token) {
		t.Fatalf("token leaked into the error: %v", err)
	}
	var ferr *FileError
	if !errors.As(err, &ferr) {
		t.Fatalf("error type: %T", err)
	}
	if len(consumers) != 1 || !reflect.DeepEqual(consumers[0].Refs, []graph.Ref{everyMetric()}) {
		t.Fatalf("consumers: %#v", consumers)
	}
}

func TestAPITokenFileAndBasicAuth(t *testing.T) {
	dir := t.TempDir()
	tokenPath := filepath.Join(dir, "token")
	if err := os.WriteFile(tokenPath, []byte("file-token\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	var auth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		auth = r.Header.Get("Authorization")
		_, _ = w.Write([]byte(`{"status":"success","data":{"groups":[]}}`))
	}))
	t.Cleanup(srv.Close)

	consumers, err := New().WithAPI(srv.URL, WithBearerTokenFile(tokenPath), WithHTTPClient(srv.Client())).Scan(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if consumers != nil {
		t.Fatalf("empty groups: %#v", consumers)
	}
	if auth != "Bearer file-token" {
		t.Fatalf("authorization: %q", auth)
	}

	auth = ""
	if _, err := New().WithAPI(srv.URL, WithBasicAuth("alice", "s3cret"), WithHTTPClient(srv.Client())).Scan(context.Background()); err != nil {
		t.Fatal(err)
	}
	user, pass, ok := requestBasic(auth)
	if !ok || user != "alice" || pass != "s3cret" {
		t.Fatalf("basic: %q", auth)
	}

	_, err = New().WithAPI(srv.URL, WithBearerTokenFile(filepath.Join(dir, "missing")), WithHTTPClient(srv.Client())).Scan(context.Background())
	if err == nil || strings.Contains(err.Error(), "file-token") {
		t.Fatalf("missing token file: %v", err)
	}
}

func requestBasic(header string) (string, string, bool) {
	req, err := http.NewRequest(http.MethodGet, "http://example", nil)
	if err != nil {
		return "", "", false
	}
	req.Header.Set("Authorization", header)
	return req.BasicAuth()
}

func TestAPITokenEnv(t *testing.T) {
	t.Setenv("TELESIFT_TEST_PROM_TOKEN", "env-token")
	var auth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		auth = r.Header.Get("Authorization")
		_, _ = w.Write([]byte(`{"status":"success","data":{"groups":[]}}`))
	}))
	t.Cleanup(srv.Close)

	if _, err := New().WithAPI(srv.URL, WithBearerTokenEnv("TELESIFT_TEST_PROM_TOKEN"), WithHTTPClient(srv.Client())).Scan(context.Background()); err != nil {
		t.Fatal(err)
	}
	if auth != "Bearer env-token" {
		t.Fatalf("authorization: %q", auth)
	}

	t.Setenv("TELESIFT_TEST_PROM_TOKEN", "")
	_, err := New().WithAPI(srv.URL, WithBearerTokenEnv("TELESIFT_TEST_PROM_TOKEN"), WithHTTPClient(srv.Client())).Scan(context.Background())
	if err == nil || strings.Contains(err.Error(), "env-token") {
		t.Fatalf("empty env: %v", err)
	}
}

func TestAPIRejectsInlineCredentials(t *testing.T) {
	consumers, err := New().WithAPI("http://user:s3cret@prometheus:9090").Scan(context.Background())
	if err == nil {
		t.Fatal("expected an error")
	}
	if strings.Contains(err.Error(), "s3cret") {
		t.Fatalf("password leaked: %v", err)
	}
	if len(consumers) != 1 || consumers[0].Refs[0].NamePattern != ".+" {
		t.Fatalf("consumers: %#v", consumers)
	}
}

func TestAPISecond429FailsClosed(t *testing.T) {
	hits := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
		w.Header().Set("Retry-After", "0")
		w.WriteHeader(http.StatusTooManyRequests)
	}))
	t.Cleanup(srv.Close)
	consumers, err := New().WithAPI(srv.URL, WithHTTPClient(srv.Client())).Scan(context.Background())
	if err == nil || hits != 2 {
		t.Fatalf("hits %d err %v", hits, err)
	}
	if len(consumers) != 1 || consumers[0].Refs[0].AllLabels != true {
		t.Fatalf("consumers: %#v", consumers)
	}
}

func TestAPICancelDuringRetry(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cancel()
		w.Header().Set("Retry-After", "100")
		w.WriteHeader(http.StatusTooManyRequests)
	}))
	t.Cleanup(srv.Close)
	start := time.Now()
	_, err := New().WithAPI(srv.URL, WithHTTPClient(srv.Client())).Scan(ctx)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err: %v", err)
	}
	if time.Since(start) > 2*time.Second {
		t.Fatal("retry waited on a canceled context")
	}
}

func TestAPIBadStatusAndBody(t *testing.T) {
	bodies := []string{
		`{"status":"error","error":"no rules loaded"}`,
		`not-json`,
	}
	for _, body := range bodies {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte(body))
		}))
		consumers, err := New().WithAPI(srv.URL, WithHTTPClient(srv.Client())).Scan(context.Background())
		srv.Close()
		if err == nil || len(consumers) != 1 || consumers[0].Refs[0].NamePattern != ".+" {
			t.Fatalf("body %q: %v %#v", body, err, consumers)
		}
	}
}

func TestRetryAfter(t *testing.T) {
	if retryAfter("") != time.Second || retryAfter("nope") != time.Second {
		t.Fatal("default wait")
	}
	if retryAfter("0") != 0 || retryAfter("2") != 2*time.Second {
		t.Fatal("seconds")
	}
	if retryAfter("100") != maxRetryWait {
		t.Fatal("cap")
	}
	if retryAfter("Mon, 01 Jan 2000 00:00:00 GMT") != 0 {
		t.Fatal("past date")
	}
}

func TestRulesEndpoint(t *testing.T) {
	got, err := rulesEndpoint("http://prometheus:9090")
	if err != nil || got != "http://prometheus:9090/api/v1/rules" {
		t.Fatalf("%s %v", got, err)
	}
	got, err = rulesEndpoint("https://prometheus:9090/api/v1/rules/")
	if err != nil || got != "https://prometheus:9090/api/v1/rules" {
		t.Fatalf("%s %v", got, err)
	}
	if _, err := rulesEndpoint("ftp://prometheus"); err == nil {
		t.Fatal("ftp was accepted")
	}
}

func rulesBody(t *testing.T, path string) []byte {
	t.Helper()
	payload := map[string]any{
		"status": "success",
		"data": map[string]any{
			"groups": []any{
				map[string]any{
					"name": "http",
					"file": path,
					"rules": []any{
						map[string]any{
							"name": "HighErrorRate", "query": `sum by (code) (rate(http_requests_total{job="api"}[5m])) > 0.05`,
							"type": "alerting", "labels": map[string]string{"severity": "page"},
							"annotations": map[string]string{"summary": "high error rate on {{ $labels.instance }}"},
						},
						map[string]any{
							"name": "RawRequests", "query": `http_requests_total{job="api"}`, "type": "alerting",
							"annotations": map[string]string{"description": `{{ index $labels "foo-bar" }}`},
						},
						map[string]any{
							"name": "NamePattern", "query": `{__name__=~"http_.*"}`, "type": "alerting",
							"annotations": map[string]string{"summary": "{{ $labels }}"},
						},
						map[string]any{
							"name": "WithoutPod", "query": `sum without (pod) (http_requests_total)`, "type": "alerting",
						},
						map[string]any{
							"name": "job:http_requests:rate5m", "query": `sum by (job) (rate(http_requests_total[5m]))`, "type": "recording",
						},
					},
				},
			},
		},
	}
	b, err := json.Marshal(payload)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestAPIHeaderAndSource(t *testing.T) {
	path := corpusPath(t)
	body := rulesBody(t, path)
	var tenant string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		tenant = r.Header.Get("X-Scope-OrgID")
		_, _ = w.Write(body)
	}))
	t.Cleanup(srv.Close)

	consumers, err := New().WithAPI(srv.URL+"/prometheus",
		WithHTTPClient(srv.Client()), WithHeader("X-Scope-OrgID", "team-a"), WithSource("mimir")).Scan(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if tenant != "team-a" {
		t.Errorf("X-Scope-OrgID = %q, want team-a", tenant)
	}
	if len(consumers) == 0 {
		t.Fatal("no consumers")
	}
	for _, c := range consumers {
		if !strings.HasPrefix(c.ID, "promrules:mimir/") {
			t.Errorf("consumer ID %q is not prefixed with the source", c.ID)
		}
	}
}
