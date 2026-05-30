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
	"sync"
	"testing"
	"time"

	"diplo/internal/app"
	"diplo/internal/plugin"
)

func Test(t *testing.T) {
	const (
		goroutines      = 100
		requestInterval = 10 * time.Millisecond
		upstreamsCount  = 3
	)

	type upstreamState struct {
		mu            sync.Mutex
		routeName     string
		upstreamIndex int
		expectedPaths map[string]struct{}
		receivedCount int
		receivedWrong bool
		wrongExamples []string
	}

	makeUpstream := func(state *upstreamState) *httptest.Server {
		return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			state.mu.Lock()
			state.receivedCount++

			if _, ok := state.expectedPaths[r.URL.Path]; !ok {
				state.receivedWrong = true
				state.wrongExamples = append(state.wrongExamples, r.URL.Path)
			}

			state.mu.Unlock()

			w.WriteHeader(http.StatusOK)
			fmt.Fprintf(w, "%s-%d\n", state.routeName, state.upstreamIndex)
		}))
	}

	type routeGroup struct {
		name      string
		path      string
		states    []*upstreamState
		upstreams []*httptest.Server
	}

	makeRouteGroup := func(name string, path string, expectedPaths map[string]struct{}) *routeGroup {
		group := &routeGroup{
			name:      name,
			path:      path,
			states:    make([]*upstreamState, 0, upstreamsCount),
			upstreams: make([]*httptest.Server, 0, upstreamsCount),
		}

		for i := 0; i < upstreamsCount; i++ {
			state := &upstreamState{
				routeName:     name,
				upstreamIndex: i + 1,
				expectedPaths: expectedPaths,
			}

			srv := makeUpstream(state)

			group.states = append(group.states, state)
			group.upstreams = append(group.upstreams, srv)
		}

		return group
	}

	closeRouteGroup := func(group *routeGroup) {
		for _, srv := range group.upstreams {
			srv.Close()
		}
	}

	userGroup := makeRouteGroup("user", "/api/users", map[string]struct{}{
		"/api/users":            {},
		"/api/users/15":         {},
		"/api/users/15/profile": {},
	})
	defer closeRouteGroup(userGroup)

	ordersGroup := makeRouteGroup("orders", "/api/users/15/orders", map[string]struct{}{
		"/api/users/15/orders":           {},
		"/api/users/15/orders/42":        {},
		"/api/users/15/orders/69":        {},
		"/api/users/15/orders/100/items": {},
	})
	defer closeRouteGroup(ordersGroup)

	itemsGroup := makeRouteGroup("items", "/api/users/15/orders/69/items", map[string]struct{}{
		"/api/users/15/orders/69/items":     {},
		"/api/users/15/orders/69/items/777": {},
	})
	defer closeRouteGroup(itemsGroup)

	configYAML := fmt.Sprintf(`
server:
  address: ":8080"

routes:
  - name: user
    path: /api/users
    match_type: prefix
    balancing:
      strategy: round_robin
    upstreams:
      - url: %s
      - url: %s
      - url: %s

  - name: orders
    path: /api/users/15/orders
    match_type: prefix
    balancing:
      strategy: round_robin
    upstreams:
      - url: %s
      - url: %s
      - url: %s

  - name: items
    path: /api/users/15/orders/69/items
    match_type: prefix
    balancing:
      strategy: round_robin
    upstreams:
      - url: %s
      - url: %s
      - url: %s
`,
		userGroup.upstreams[0].URL,
		userGroup.upstreams[1].URL,
		userGroup.upstreams[2].URL,

		ordersGroup.upstreams[0].URL,
		ordersGroup.upstreams[1].URL,
		ordersGroup.upstreams[2].URL,

		itemsGroup.upstreams[0].URL,
		itemsGroup.upstreams[1].URL,
		itemsGroup.upstreams[2].URL,
	)

	tmpFile, err := os.CreateTemp("", "gateway-config-*.yaml")
	if err != nil {
		t.Fatalf("create temp config: %v", err)
	}
	defer os.Remove(tmpFile.Name())

	if _, err := tmpFile.WriteString(configYAML); err != nil {
		t.Fatalf("write config: %v", err)
	}
	tmpFile.Close()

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
		path      string
		routeName string
	}

	scenarios := []scenario{
		{"/api/users", "user"},
		{"/api/users/15", "user"},
		{"/api/users/15/profile", "user"},

		{"/api/users/15/orders", "orders"},
		{"/api/users/15/orders/42", "orders"},
		{"/api/users/15/orders/69", "orders"},
		{"/api/users/15/orders/100/items", "orders"},

		{"/api/users/15/orders/69/items", "items"},
		{"/api/users/15/orders/69/items/777", "items"},
	}

	start := make(chan struct{})
	var wg sync.WaitGroup

	type result struct {
		path      string
		routeName string
		duration  time.Duration
		status    int
		err       error
	}

	totalRequests := goroutines * len(scenarios)
	results := make([]result, 0, totalRequests)
	var resultsMu sync.Mutex

	client := &http.Client{
		Transport: &http.Transport{
			MaxIdleConns:        200,
			MaxIdleConnsPerHost: 200,
			IdleConnTimeout:     90 * time.Second,
		},
	}

	for g := 0; g < goroutines; g++ {
		wg.Add(1)

		go func() {
			defer wg.Done()

			<-start

			for _, sc := range scenarios {
				began := time.Now()
				resp, err := client.Get(gatewayServer.URL + sc.path)
				elapsed := time.Since(began)

				r := result{
					path:      sc.path,
					routeName: sc.routeName,
					duration:  elapsed,
					err:       err,
				}

				if err == nil {
					r.status = resp.StatusCode
					io.Copy(io.Discard, resp.Body)
					resp.Body.Close()
				}

				resultsMu.Lock()
				results = append(results, r)
				resultsMu.Unlock()

				time.Sleep(requestInterval)
			}
		}()
	}

	overallStart := time.Now()
	close(start)
	wg.Wait()
	overallElapsed := time.Since(overallStart)

	durations := make([]time.Duration, 0, totalRequests)
	failedRequests := 0

	expectedPerRoute := map[string]int{
		"user":   0,
		"orders": 0,
		"items":  0,
	}

	for _, r := range results {
		if r.err != nil {
			t.Errorf("request to %s failed: %v", r.path, r.err)
			failedRequests++
			continue
		}

		if r.status != http.StatusOK {
			t.Errorf("request to %s: expected 200, got %d", r.path, r.status)
			failedRequests++
			continue
		}

		durations = append(durations, r.duration)
		expectedPerRoute[r.routeName]++
	}

	successCount := totalRequests - failedRequests

	groups := []*routeGroup{
		userGroup,
		ordersGroup,
		itemsGroup,
	}

	expectedRoundRobinCount := func(total int, upstreamIndex int) int {
		base := total / upstreamsCount
		remainder := total % upstreamsCount

		if upstreamIndex < remainder {
			return base + 1
		}

		return base
	}

	for _, group := range groups {
		expectedTotal := expectedPerRoute[group.name]
		actualTotal := 0

		for i, state := range group.states {
			state.mu.Lock()
			actual := state.receivedCount
			receivedWrong := state.receivedWrong
			examples := append([]string(nil), state.wrongExamples...)
			state.mu.Unlock()

			actualTotal += actual

			expected := expectedRoundRobinCount(expectedTotal, i)
			if actual != expected {
				t.Errorf(
					"route %s upstream %d: expected %d requests, got %d",
					group.name,
					i+1,
					expected,
					actual,
				)
			}

			if receivedWrong {
				if len(examples) > 5 {
					examples = examples[:5]
				}

				t.Errorf(
					"route %s upstream %d received unexpected paths: %v",
					group.name,
					i+1,
					examples,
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

		idx := int(float64(len(durations)) * p / 100.0)
		if idx >= len(durations) {
			idx = len(durations) - 1
		}

		return durations[idx]
	}

	var totalDuration time.Duration
	for _, d := range durations {
		totalDuration += d
	}

	t.Logf("goroutines: %d, requests per goroutine: %d, total: %d",
		goroutines, len(scenarios), totalRequests)
	t.Logf("succeeded: %d, failed: %d", successCount, failedRequests)
	t.Logf("overall wall-clock time: %v", overallElapsed)

	if successCount > 0 {
		t.Logf("latency: avg=%v, p50=%v, p95=%v, p99=%v, min=%v, max=%v",
			totalDuration/time.Duration(successCount),
			percentile(50),
			percentile(95),
			percentile(99),
			durations[0],
			durations[len(durations)-1],
		)
	}

	for _, group := range groups {
		expectedTotal := expectedPerRoute[group.name]

		for i, state := range group.states {
			state.mu.Lock()
			actual := state.receivedCount
			state.mu.Unlock()

			expected := expectedRoundRobinCount(expectedTotal, i)

			t.Logf("route %-6s upstream %d: expected %d, received %d",
				group.name,
				i+1,
				expected,
				actual,
			)
		}
	}
}
