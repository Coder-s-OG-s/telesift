package grafana

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Coder-s-OG-s/telesift/pkg/graph"
)

func TestAPIMatchesFileScan(t *testing.T) {
	corpus := corpusPath(t)
	corpusBody, err := os.ReadFile(corpus)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	otherPath := filepath.Join(dir, "other.json")
	otherBody := []byte(`{"uid":"other","title":"Other","panels":[{"id":1,"targets":[{"expr":"up"}]}]}`)
	if err := os.WriteFile(otherPath, otherBody, 0o644); err != nil {
		t.Fatal(err)
	}
	bodies := map[string][]byte{"http": corpusBody, "other": otherBody}
	order := []string{"http", "other"}

	var auth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "" {
			auth = r.Header.Get("Authorization")
		}
		switch {
		case r.URL.Path == "/api/search":
			if r.URL.Query().Get("type") != "dash-db" {
				t.Errorf("search type: %s", r.URL.Query().Get("type"))
			}
			page, _ := strconv.Atoi(r.URL.Query().Get("page"))
			limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
			if limit != 1 {
				t.Errorf("limit: %d", limit)
			}
			if page < 1 || page > len(order) {
				_, _ = w.Write([]byte(`[]`))
				return
			}
			hit := []map[string]string{{"uid": order[page-1], "type": "dash-db"}}
			_ = json.NewEncoder(w).Encode(hit)
		case strings.HasPrefix(r.URL.Path, "/api/dashboards/uid/"):
			uid := strings.TrimPrefix(r.URL.Path, "/api/dashboards/uid/")
			wrapped := struct {
				Dashboard json.RawMessage `json:"dashboard"`
				Meta      struct {
					Slug string `json:"slug"`
				} `json:"meta"`
			}{Dashboard: bodies[uid]}
			_ = json.NewEncoder(w).Encode(wrapped)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)

	api := New().WithAPI(srv.URL, WithHTTPClient(srv.Client()))
	api.pageLimit = 1
	got, err := api.Scan(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if auth != "" {
		t.Fatal("request sent credentials when none were configured")
	}
	want, err := New(corpus, otherPath).Scan(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("api consumers differ from the file scan:\n got %v\nwant %v", ids(got), ids(want))
	}
}

func TestAPIRetries429Once(t *testing.T) {
	body, err := os.ReadFile(corpusPath(t))
	if err != nil {
		t.Fatal(err)
	}
	var dashHits int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/search" {
			_, _ = w.Write([]byte(`[{"uid":"http","type":"dash-db"}]`))
			return
		}
		if r.URL.Path == alertRulesPath {
			http.NotFound(w, r) // a Grafana without the alert rules API
			return
		}
		dashHits++
		if dashHits == 1 {
			w.Header().Set("Retry-After", "0")
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]json.RawMessage{"dashboard": body})
	}))
	t.Cleanup(srv.Close)

	got, err := New().WithAPI(srv.URL, WithHTTPClient(srv.Client())).Scan(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if dashHits != 2 {
		t.Fatalf("dashboard requests: %d", dashHits)
	}
	want, err := New(corpusPath(t)).Scan(context.Background())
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
		_, _ = w.Write([]byte(`{"message":"bad token super-secret-token"}`))
	}))
	t.Cleanup(srv.Close)

	consumers, err := New().WithAPI(srv.URL, WithBearerToken(token), WithHTTPClient(srv.Client())).Scan(context.Background())
	if err == nil || strings.Contains(err.Error(), token) {
		t.Fatalf("err: %v", err)
	}
	// Both the dashboards and the alert rules failed, and each counts as
	// every metric.
	if len(consumers) == 0 {
		t.Fatal("no consumers")
	}
	for _, c := range consumers {
		if !reflect.DeepEqual(c.Refs, []graph.Ref{everyMetric()}) {
			t.Fatalf("consumers: %#v", consumers)
		}
	}
}

func TestAPIOneDashboardFails(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/search":
			_, _ = w.Write([]byte(`[{"uid":"ok","type":"dash-db"},{"uid":"missing","type":"dash-db"},{"uid":"","type":"dash-folder"}]`))
		case "/api/dashboards/uid/ok":
			_, _ = w.Write([]byte(`{"dashboard":{"uid":"ok","panels":[{"id":1,"targets":[{"expr":"up"}]}]}}`))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	consumers, err := New().WithAPI(srv.URL, WithHTTPClient(srv.Client())).Scan(context.Background())
	if err == nil {
		t.Fatal("expected an error")
	}
	if !hasID(consumers, "grafana:ok/panel/1") || !hasEveryMetric(mustFind(t, consumers, "grafana:missing").Refs) {
		t.Fatalf("consumers: %v", ids(consumers))
	}
}

func TestAPITokenFile(t *testing.T) {
	dir := t.TempDir()
	tokenPath := filepath.Join(dir, "token")
	if err := os.WriteFile(tokenPath, []byte("file-token\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	var auth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		auth = r.Header.Get("Authorization")
		_, _ = w.Write([]byte(`[]`))
	}))
	t.Cleanup(srv.Close)
	consumers, err := New().WithAPI(srv.URL, WithBearerTokenFile(tokenPath), WithHTTPClient(srv.Client())).Scan(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if consumers != nil {
		t.Fatalf("empty search: %#v", consumers)
	}
	if auth != "Bearer file-token" {
		t.Fatalf("authorization: %q", auth)
	}
}

func TestAPITokenEnv(t *testing.T) {
	t.Setenv("TELESIFT_TEST_GRAFANA_TOKEN", "env-token")
	var auth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		auth = r.Header.Get("Authorization")
		_, _ = w.Write([]byte(`[]`))
	}))
	t.Cleanup(srv.Close)
	if _, err := New().WithAPI(srv.URL, WithBearerTokenEnv("TELESIFT_TEST_GRAFANA_TOKEN"), WithHTTPClient(srv.Client())).Scan(context.Background()); err != nil {
		t.Fatal(err)
	}
	if auth != "Bearer env-token" {
		t.Fatalf("authorization: %q", auth)
	}
	t.Setenv("TELESIFT_TEST_GRAFANA_TOKEN", "")
	_, err := New().WithAPI(srv.URL, WithBearerTokenEnv("TELESIFT_TEST_GRAFANA_TOKEN"), WithHTTPClient(srv.Client())).Scan(context.Background())
	if err == nil || strings.Contains(err.Error(), "env-token") {
		t.Fatalf("empty env: %v", err)
	}
}

func TestAPIRejectsInlineCredentials(t *testing.T) {
	consumers, err := New().WithAPI("http://user:s3cret@grafana:3000").Scan(context.Background())
	if err == nil || strings.Contains(err.Error(), "s3cret") {
		t.Fatalf("err: %v", err)
	}
	if len(consumers) != 1 || consumers[0].Refs[0].NamePattern != ".+" {
		t.Fatalf("consumers: %#v", consumers)
	}
}

func TestAPIConcurrencyLimit(t *testing.T) {
	var mu sync.Mutex
	hits := 0
	first := make(chan struct{})
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/search" {
			_, _ = w.Write([]byte(`[{"uid":"a","type":"dash-db"},{"uid":"b","type":"dash-db"}]`))
			return
		}
		mu.Lock()
		hits++
		n := hits
		mu.Unlock()
		if n == 1 {
			close(first)
			<-release
		}
		_, _ = w.Write([]byte(`{"dashboard":{"uid":"x","panels":[{"id":1,"targets":[{"expr":"up"}]}]}}`))
	}))
	t.Cleanup(srv.Close)

	done := make(chan struct{})
	go func() {
		_, _ = New().WithAPI(srv.URL, WithConcurrency(1), WithHTTPClient(srv.Client())).Scan(context.Background())
		close(done)
	}()
	select {
	case <-first:
	case <-time.After(2 * time.Second):
		t.Fatal("no dashboard request")
	}
	time.Sleep(150 * time.Millisecond)
	mu.Lock()
	got := hits
	mu.Unlock()
	if got != 1 {
		t.Fatalf("in-flight dashboard fetches: %d", got)
	}
	close(release)
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("scan did not finish")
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

func TestRetryAfterAndRoot(t *testing.T) {
	if retryAfter("") != time.Second || retryAfter("100") != maxRetryWait || retryAfter("0") != 0 {
		t.Fatal("retry-after")
	}
	got, err := grafanaRoot("http://grafana:3000/api/")
	if err != nil || got != "http://grafana:3000" {
		t.Fatalf("%s %v", got, err)
	}
	if _, err := grafanaRoot("ftp://grafana"); err == nil {
		t.Fatal("ftp was accepted")
	}
}
