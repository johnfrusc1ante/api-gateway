package test

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"

	"diplo/internal/app"
	"diplo/internal/plugin"
	cachePlugin "diplo/plugins/cache"
)

func Test2(t *testing.T) {
	const (
		goroutines      = 100
		requestInterval = 10 * time.Millisecond
		upstreamsCount  = 3
		passes          = 3
	)

	rdb := redis.NewClient(&redis.Options{Addr: "127.0.0.1:6379"})
	rdb.FlushDB(context.Background())
	rdb.Close()

	type upstreamState struct {
		mu    sync.Mutex
		count int
		wrong []string
	}

	type routeGroup struct {
		name      string
		path      string
		paths     []string
		states    []*upstreamState
		upstreams []*httptest.Server
	}

	makePathSet := func(paths []string) map[string]struct{} {
		result := make(map[string]struct{}, len(paths))
		for _, path := range paths {
			result[path] = struct{}{}
		}
		return result
	}

	var totalUpstreamCalls int64

	makeUpstream := func(state *upstreamState, allowed map[string]struct{}, routeName string, upstreamIndex int) *httptest.Server {
		return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			atomic.AddInt64(&totalUpstreamCalls, 1)

			state.mu.Lock()
			state.count++
			if _, ok := allowed[r.URL.Path]; !ok {
				state.wrong = append(state.wrong, r.URL.Path)
			}
			state.mu.Unlock()

			// Ответ с Vary чтобы cache знал по каким заголовкам кэшировать.
			w.Header().Set("Vary", "Accept-Language")
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusOK)
			fmt.Fprintf(w, `{"route":"%s","upstream":%d}`, routeName, upstreamIndex)
		}))
	}

	groups := []*routeGroup{
		{
			name: "user",
			path: "/api/users",
			paths: []string{
				"/api/users",
				"/api/users/15",
				"/api/users/15/profile",
			},
		},
		{
			name: "orders",
			path: "/api/users/15/orders",
			paths: []string{
				"/api/users/15/orders",
				"/api/users/15/orders/42",
				"/api/users/15/orders/69",
				"/api/users/15/orders/100/items",
			},
		},
		{
			name: "items",
			path: "/api/users/15/orders/69/items",
			paths: []string{
				"/api/users/15/orders/69/items",
				"/api/users/15/orders/69/items/777",
			},
		},
	}

	for _, group := range groups {
		allowed := makePathSet(group.paths)
		for i := 0; i < upstreamsCount; i++ {
			state := &upstreamState{}
			server := makeUpstream(state, allowed, group.name, i+1)
			group.states = append(group.states, state)
			group.upstreams = append(group.upstreams, server)
			defer server.Close()
		}
	}

	var config strings.Builder
	config.WriteString(`
server:
  address: ":8080"

plugins:
  cache:
    redis_addr: "127.0.0.1:6379"
    ttl_seconds: 60
    methods: [GET]
    enable_singleflight: true
    respect_cache_control: false
    respect_expires: false

routes:
`)

	for _, group := range groups {
		fmt.Fprintf(&config, `
  - name: %s
    path: %s
    match_type: prefix
    balancing:
      strategy: round_robin
    upstreams:
`, group.name, group.path)

		for _, upstream := range group.upstreams {
			fmt.Fprintf(&config, "      - url: %s\n", upstream.URL)
		}

		config.WriteString("    plugins:\n      - name: cache\n")
	}

	tmpFile, err := os.CreateTemp("", "gateway-config-*.yaml")
	if err != nil {
		t.Fatalf("create temp config: %v", err)
	}
	defer os.Remove(tmpFile.Name())

	if err := os.WriteFile(tmpFile.Name(), []byte(config.String()), 0644); err != nil {
		t.Fatalf("write config: %v", err)
	}

	registry := plugin.NewRegistry()
	if err := registry.Register(cachePlugin.Name, cachePlugin.New); err != nil {
		t.Fatalf("register cache: %v", err)
	}

	logger := slog.New(slog.NewTextHandler(io.Discard, nil))

	application, err := app.New(tmpFile.Name(), registry, logger)
	if err != nil {
		t.Fatalf("create app: %v", err)
	}
	defer application.Shutdown(context.Background())

	gatewayServer := httptest.NewServer(application.Handler())
	defer gatewayServer.Close()

	type scenario struct {
		path       string
		routeIndex int
	}

	var scenarios []scenario
	for routeIndex, group := range groups {
		for _, path := range group.paths {
			scenarios = append(scenarios, scenario{
				path:       path,
				routeIndex: routeIndex,
			})
		}
	}

	type result struct {
		path       string
		routeIndex int
		duration   time.Duration
		status     int
		cacheHit   bool
		err        error
	}

	// passes проходов по сценариям вместо одного.
	totalRequests := goroutines * len(scenarios) * passes
	results := make([]result, 0, totalRequests)

	var resultsMu sync.Mutex
	var wg sync.WaitGroup
	start := make(chan struct{})

	client := &http.Client{
		Transport: &http.Transport{
			MaxIdleConns:        200,
			MaxIdleConnsPerHost: 200,
			IdleConnTimeout:     90 * time.Second,
		},
	}

	for i := 0; i < goroutines; i++ {
		wg.Add(1)

		go func() {
			defer wg.Done()
			<-start

			for pass := 0; pass < passes; pass++ {
				for _, sc := range scenarios {
					began := time.Now()
					resp, err := client.Get(gatewayServer.URL + sc.path)

					res := result{
						path:       sc.path,
						routeIndex: sc.routeIndex,
						duration:   time.Since(began),
						err:        err,
					}

					if err == nil {
						res.status = resp.StatusCode
						res.cacheHit = resp.Header.Get("X-Cache") == "HIT"
						io.Copy(io.Discard, resp.Body)
						resp.Body.Close()
					}

					resultsMu.Lock()
					results = append(results, res)
					resultsMu.Unlock()

					time.Sleep(requestInterval)
				}
			}
		}()
	}

	overallStart := time.Now()
	close(start)
	wg.Wait()
	overallElapsed := time.Since(overallStart)

	durations := make([]time.Duration, 0, totalRequests)
	failed := 0
	cacheHits := 0
	cacheMisses := 0

	for _, res := range results {
		if res.err != nil {
			t.Errorf("request to %s failed: %v", res.path, res.err)
			failed++
			continue
		}

		if res.status != http.StatusOK {
			t.Errorf("request to %s: expected 200, got %d", res.path, res.status)
			failed++
			continue
		}

		durations = append(durations, res.duration)

		if res.cacheHit {
			cacheHits++
		} else {
			cacheMisses++
		}
	}

	// Проверка путей на каждом upstream.
	for _, group := range groups {
		for upstreamIndex, state := range group.states {
			state.mu.Lock()
			wrong := append([]string(nil), state.wrong...)
			state.mu.Unlock()

			if len(wrong) > 0 {
				if len(wrong) > 5 {
					wrong = wrong[:5]
				}
				t.Errorf(
					"route %s upstream %d received unexpected paths: %v",
					group.name,
					upstreamIndex+1,
					wrong,
				)
			}
		}
	}

	sort.Slice(durations, func(i, j int) bool {
		return durations[i] < durations[j]
	})

	percentile := func(p float64) time.Duration {
		if len(durations) == 0 {
			return 0
		}
		index := int(float64(len(durations)) * p / 100)
		if index >= len(durations) {
			index = len(durations) - 1
		}
		return durations[index]
	}

	var totalDuration time.Duration
	for _, d := range durations {
		totalDuration += d
	}

	success := totalRequests - failed
	upstreamCalls := atomic.LoadInt64(&totalUpstreamCalls)

	t.Logf("goroutines: %d, passes: %d, requests per goroutine: %d, total: %d",
		goroutines, passes, len(scenarios)*passes, totalRequests)
	t.Logf("succeeded: %d, failed: %d", success, failed)
	t.Logf("overall wall-clock time: %v", overallElapsed)

	if success > 0 {
		t.Logf("latency: avg=%v, p50=%v, p95=%v, p99=%v, min=%v, max=%v",
			totalDuration/time.Duration(success),
			percentile(50),
			percentile(95),
			percentile(99),
			durations[0],
			durations[len(durations)-1],
		)
	}

	t.Logf("cache: hits=%d, misses=%d, hit_rate=%.1f%%",
		cacheHits,
		cacheMisses,
		float64(cacheHits)/float64(success)*100,
	)
	t.Logf("upstream calls: %d (without cache would be %d)",
		upstreamCalls,
		success,
	)
}
