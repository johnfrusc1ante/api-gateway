package test

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"

	"diplo/internal/app"
	"diplo/internal/plugin"
	ratelimitPlugin "diplo/plugins/ratelimiter"
)

func TestRatelimiter(t *testing.T) {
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

	keyPrefix := fmt.Sprintf("gateway:test:ratelimit:%d", time.Now().UnixNano())

	var mu sync.Mutex
	upstreamCalls := 0

	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		upstreamCalls++
		mu.Unlock()

		w.WriteHeader(http.StatusOK)
		fmt.Fprint(w, "upstream response")
	}))
	defer upstream.Close()

	configYAML := fmt.Sprintf(`
server:
  address: ":8080"

plugins:
  ratelimiter:
    redis_addr: "%s"
    redis_db: 0
    key_prefix: "%s"

    requests_per_second: 1
    burst: 2

    identifier: header
    header_name: X-Client-ID
    fail_closed: true
    fail_on_missing_identifier: true
    trust_forwarded_headers: false
    hash_identifier: true

routes:
  - name: limited-route
    path: /api/limited
    match_type: exact
    upstreams:
      - url: %s
    plugins:
      - name: ratelimiter
`, redisAddr, keyPrefix, upstream.URL)

	tmpFile, err := os.CreateTemp("", "gateway-ratelimit-config-*.yaml")
	if err != nil {
		t.Fatalf("create temp config: %v", err)
	}
	defer os.Remove(tmpFile.Name())

	if err := os.WriteFile(tmpFile.Name(), []byte(configYAML), 0644); err != nil {
		t.Fatalf("write config: %v", err)
	}

	registry := plugin.NewRegistry()

	if err := registry.Register(ratelimitPlugin.Name, ratelimitPlugin.New); err != nil {
		t.Fatalf("register ratelimiter plugin: %v", err)
	}

	logger := slog.New(slog.NewTextHandler(io.Discard, nil))

	application, err := app.New(tmpFile.Name(), registry, logger)
	if err != nil {
		t.Fatalf("create app: %v", err)
	}
	defer application.Shutdown(context.Background())

	gateway := httptest.NewServer(application.Handler())
	defer gateway.Close()

	client := &http.Client{}

	status1, body1 := doRateLimitRequest(t, client, gateway.URL+"/api/limited", "client-1")
	status2, body2 := doRateLimitRequest(t, client, gateway.URL+"/api/limited", "client-1")
	status3, body3 := doRateLimitRequest(t, client, gateway.URL+"/api/limited", "client-1")

	if status1 != http.StatusOK {
		t.Fatalf("first request: expected 200, got %d, body=%q", status1, body1)
	}

	if status2 != http.StatusOK {
		t.Fatalf("second request: expected 200, got %d, body=%q", status2, body2)
	}

	if status3 != http.StatusTooManyRequests {
		t.Fatalf("third request: expected 429, got %d, body=%q", status3, body3)
	}

	mu.Lock()
	actualUpstreamCalls := upstreamCalls
	mu.Unlock()

	if actualUpstreamCalls != 2 {
		t.Fatalf("expected upstream to be called twice, got %d", actualUpstreamCalls)
	}

	keys, err := redisClient.Keys(ctx, keyPrefix+":*").Result()
	if err != nil {
		t.Fatalf("read redis keys: %v", err)
	}

	if len(keys) == 0 {
		t.Fatalf("expected ratelimit keys in Redis, got 0")
	}

	t.Logf("first request: status=%d, body=%q", status1, body1)
	t.Logf("second request: status=%d, body=%q", status2, body2)
	t.Logf("third request: status=%d, body=%q", status3, body3)
	t.Logf("upstream calls: expected 2, received %d", actualUpstreamCalls)
	t.Logf("redis keys created: %d", len(keys))

	_ = redisClient.Del(ctx, keys...).Err()
}

func doRateLimitRequest(
	t *testing.T,
	client *http.Client,
	url string,
	clientID string,
) (int, string) {
	t.Helper()

	req, err := http.NewRequest(http.MethodGet, url, nil)
	if err != nil {
		t.Fatalf("create request: %v", err)
	}

	req.Header.Set("X-Client-ID", clientID)

	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("GET %s failed: %v", url, err)
	}
	defer resp.Body.Close()

	bodyBytes, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read response body: %v", err)
	}

	return resp.StatusCode, string(bodyBytes)
}
