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
	"testing"
	"time"

	"diplo/internal/app"
	"diplo/internal/plugin"
)

func TestLoad(t *testing.T) {
	const (
		goroutines      = 100
		requestInterval = 10 * time.Millisecond
		upstreamsCount  = 3
		testDuration    = 10 * time.Second
	)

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

	makeUpstream := func(state *upstreamState, allowed map[string]struct{}, routeName string, upstreamIndex int) *httptest.Server {
		return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			state.mu.Lock()
			state.count++

			if _, ok := allowed[r.URL.Path]; !ok {
				state.wrong = append(state.wrong, r.URL.Path)
			}

			state.mu.Unlock()

			w.WriteHeader(http.StatusOK)
			fmt.Fprintf(w, "%s-%d\n", routeName, upstreamIndex)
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
		err        error
	}

	results := make([]result, 0, 4096)

	var resultsMu sync.Mutex
	var wg sync.WaitGroup
	start := make(chan struct{})
	var deadline time.Time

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

			for time.Now().Before(deadline) {
				for _, sc := range scenarios {
					if !time.Now().Before(deadline) {
						break
					}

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
	deadline = overallStart.Add(testDuration)
	close(start)
	wg.Wait()
	overallElapsed := time.Since(overallStart)

	totalRequests := len(results)
	durations := make([]time.Duration, 0, totalRequests)
	expectedPerRoute := make([]int, len(groups))
	failed := 0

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
		expectedPerRoute[res.routeIndex]++
	}

	expectedRoundRobinCount := func(total int, upstreamIndex int) int {
		base := total / upstreamsCount
		remainder := total % upstreamsCount

		if upstreamIndex < remainder {
			return base + 1
		}

		return base
	}

	for routeIndex, group := range groups {
		expectedTotal := expectedPerRoute[routeIndex]
		actualTotal := 0

		for upstreamIndex, state := range group.states {
			state.mu.Lock()
			actual := state.count
			wrong := append([]string(nil), state.wrong...)
			state.mu.Unlock()

			actualTotal += actual

			expected := expectedRoundRobinCount(expectedTotal, upstreamIndex)
			if actual != expected {
				t.Errorf(
					"route %s upstream %d: expected %d requests, got %d",
					group.name,
					upstreamIndex+1,
					expected,
					actual,
				)
			}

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

		if actualTotal != expectedTotal {
			t.Errorf(
				"route %s: expected total %d requests, got %d",
				group.name,
				expectedTotal,
				actualTotal,
			)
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
	for _, duration := range durations {
		totalDuration += duration
	}

	success := totalRequests - failed

	t.Logf("goroutines: %d, test duration: %v, total: %d",
		goroutines, testDuration, totalRequests)
	if goroutines > 0 {
		t.Logf("avg requests per goroutine: %d", totalRequests/goroutines)
	}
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

	for routeIndex, group := range groups {
		expectedTotal := expectedPerRoute[routeIndex]

		for upstreamIndex, state := range group.states {
			state.mu.Lock()
			actual := state.count
			state.mu.Unlock()

			expected := expectedRoundRobinCount(expectedTotal, upstreamIndex)

			t.Logf("route %-6s upstream %d: expected %d, received %d",
				group.name,
				upstreamIndex+1,
				expected,
				actual,
			)
		}
	}
}
