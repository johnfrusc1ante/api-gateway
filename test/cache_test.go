package test

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"

	"diplo/internal/app"
	"diplo/internal/plugin"
	cachePlugin "diplo/plugins/cache"
)

func TestCache(t *testing.T) {
	const redisAddr = "localhost:6379"

	ctx := context.Background()

	redisClient := redis.NewClient(&redis.Options{
		Addr: redisAddr,
		DB:   0,
	})
	defer redisClient.Close()

	if err := redisClient.Ping(ctx).Err(); err != nil {
		t.Fatalf("redis is not available at %s: %v", redisAddr, err)
	}

	keyPrefix := fmt.Sprintf("gateway:test:cache:vary:%d", time.Now().UnixNano())

	var upstreamMu sync.Mutex
	upstreamCalls := 0

	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		upstreamMu.Lock()
		upstreamCalls++
		currentCall := upstreamCalls
		upstreamMu.Unlock()

		lang := r.Header.Get("Accept-Language")
		if lang == "" {
			lang = "none"
		}

		w.Header().Set("Content-Type", "text/plain")
		w.Header().Set("Vary", "Accept-Language")
		w.WriteHeader(http.StatusOK)

		fmt.Fprintf(w, "language=%s, upstream_call=%d", lang, currentCall)
	}))
	defer upstream.Close()

	configYAML := fmt.Sprintf(`
server:
  address: ":8080"

plugins:
  cache:
    redis_addr: "%s"
    redis_db: 0
    ttl_seconds: 60
    key_prefix: "%s"
    methods:
      - GET
    enable_singleflight: true
    respect_cache_control: true
    respect_expires: true
    include_body_in_key: false
    max_body_size_bytes: 1048576

routes:
  - name: cached-route
    path: /api/cached
    match_type: exact
    upstreams:
      - url: %s
    plugins:
      - name: cache
`, redisAddr, keyPrefix, upstream.URL)

	tmpFile, err := os.CreateTemp("", "gateway-cache-vary-config-*.yaml")
	if err != nil {
		t.Fatalf("create temp config: %v", err)
	}
	defer os.Remove(tmpFile.Name())

	if _, err := tmpFile.WriteString(configYAML); err != nil {
		t.Fatalf("write config: %v", err)
	}

	if err := tmpFile.Close(); err != nil {
		t.Fatalf("close config file: %v", err)
	}

	registry := plugin.NewRegistry()

	if err := registry.Register(cachePlugin.Name, cachePlugin.New); err != nil {
		t.Fatalf("register cache plugin: %v", err)
	}

	logger := slog.New(slog.NewTextHandler(io.Discard, nil))

	application, err := app.New(tmpFile.Name(), registry, logger)
	if err != nil {
		t.Fatalf("create app: %v", err)
	}
	defer application.Shutdown(context.Background())

	gateway := httptest.NewServer(application.Handler())
	defer gateway.Close()

	client := &http.Client{
		Transport: &http.Transport{
			MaxIdleConns:        100,
			MaxIdleConnsPerHost: 100,
			IdleConnTimeout:     90 * time.Second,
		},
	}

	ruBody1, ruCache1 := doCacheVaryRequest(t, client, gateway.URL+"/api/cached", "ru")
	enBody1, enCache1 := doCacheVaryRequest(t, client, gateway.URL+"/api/cached", "en")
	ruBody2, ruCache2 := doCacheVaryRequest(t, client, gateway.URL+"/api/cached", "ru")
	enBody2, enCache2 := doCacheVaryRequest(t, client, gateway.URL+"/api/cached", "en")

	if ruCache1 != "MISS" {
		t.Fatalf("first ru request: expected X-Cache MISS, got %q", ruCache1)
	}

	if enCache1 != "MISS" {
		t.Fatalf("first en request: expected X-Cache MISS, got %q", enCache1)
	}

	if ruCache2 != "HIT" {
		t.Fatalf("second ru request: expected X-Cache HIT, got %q", ruCache2)
	}

	if enCache2 != "HIT" {
		t.Fatalf("second en request: expected X-Cache HIT, got %q", enCache2)
	}

	if ruBody1 != ruBody2 {
		t.Fatalf("expected second ru body to equal cached first ru body: first=%q second=%q", ruBody1, ruBody2)
	}

	if enBody1 != enBody2 {
		t.Fatalf("expected second en body to equal cached first en body: first=%q second=%q", enBody1, enBody2)
	}

	if ruBody1 == enBody1 {
		t.Fatalf("expected ru and en cached bodies to be different, got same body: %q", ruBody1)
	}

	upstreamMu.Lock()
	actualUpstreamCalls := upstreamCalls
	upstreamMu.Unlock()

	if actualUpstreamCalls != 2 {
		t.Fatalf("expected upstream to be called twice, got %d", actualUpstreamCalls)
	}

	keys, err := redisClient.Keys(ctx, keyPrefix+":*").Result()
	if err != nil {
		t.Fatalf("read redis keys: %v", err)
	}

	if len(keys) < 3 {
		t.Fatalf("expected at least 3 cache keys in Redis, got %d", len(keys))
	}

	t.Logf("first ru request: X-Cache=%s, body=%q", ruCache1, ruBody1)
	t.Logf("first en request: X-Cache=%s, body=%q", enCache1, enBody1)
	t.Logf("second ru request: X-Cache=%s, body=%q", ruCache2, ruBody2)
	t.Logf("second en request: X-Cache=%s, body=%q", enCache2, enBody2)
	t.Logf("upstream calls: expected 2, received %d", actualUpstreamCalls)
	t.Logf("redis keys created: %d", len(keys))

	_ = redisClient.Del(ctx, keys...).Err()
}

func doCacheVaryRequest(
	t *testing.T,
	client *http.Client,
	url string,
	acceptLanguage string,
) (string, string) {
	t.Helper()

	req, err := http.NewRequest(http.MethodGet, url, nil)
	if err != nil {
		t.Fatalf("create request: %v", err)
	}

	req.Header.Set("Accept-Language", acceptLanguage)

	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("GET %s failed: %v", url, err)
	}
	defer resp.Body.Close()

	bodyBytes, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read response body: %v", err)
	}

	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected status 200, got %d, body=%q", resp.StatusCode, string(bodyBytes))
	}

	return strings.TrimSpace(string(bodyBytes)), resp.Header.Get("X-Cache")
}
