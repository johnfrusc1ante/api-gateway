package test

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"math/rand"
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

	cachePlugin "diplo/plugins/cache"
)

func Test11(t *testing.T) {
	const (
		goroutines          = 100
		testDuration        = 10 * time.Second
		instancesPerService = 3
	)

	const durationSeconds = int(testDuration / time.Second)

	type upstreamState struct {
		mu    sync.Mutex
		count int
		wrong []string
	}

	type routeGroup struct {
		name      string
		path      string // префикс маршрута
		states    []*upstreamState
		upstreams []*httptest.Server
	}

	underPrefix := func(path, prefix string) bool {
		return path == prefix || strings.HasPrefix(path, prefix+"/")
	}

	makeUpstream := func(state *upstreamState, prefix, routeName string, upstreamIndex int, delay time.Duration) *httptest.Server {
		return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			state.mu.Lock()
			state.count++
			if !underPrefix(r.URL.Path, prefix) {
				state.wrong = append(state.wrong, r.URL.Path)
			}
			state.mu.Unlock()

			time.Sleep(delay) // имитация работы бэкенда

			w.WriteHeader(http.StatusOK)
			fmt.Fprintf(w, "%s-%d\n", routeName, upstreamIndex)
		}))
	}

	// 10 сервисов — только имя и префикс.
	services := []struct {
		name string
		path string
	}{
		{"users", "/api/users"},
		{"orders", "/api/orders"},
		{"products", "/api/products"},
		{"payments", "/api/payments"},
		{"inventory", "/api/inventory"},
		{"shipping", "/api/shipping"},
		{"reviews", "/api/reviews"},
		{"auth", "/api/auth"},
		{"search", "/api/search"},
		{"notifications", "/api/notifications"},
	}

	// Каждому апстриму — фиксированная случайная задержка 10..20 мс
	// (имитация медленного бэкенда; значения раздаёт детерминированный rng).
	delayRng := rand.New(rand.NewSource(1))

	groups := make([]*routeGroup, 0, len(services))
	for _, svc := range services {
		group := &routeGroup{name: svc.name, path: svc.path}

		for i := 0; i < instancesPerService; i++ {
			state := &upstreamState{}
			delay := time.Duration(10+delayRng.Intn(11)) * time.Millisecond
			server := makeUpstream(state, svc.path, svc.name, i+1, delay)

			group.states = append(group.states, state)
			group.upstreams = append(group.upstreams, server)

			defer server.Close()
		}

		groups = append(groups, group)
	}

	var config strings.Builder
	config.WriteString("server:\n  address: \":8080\"\n\nroutes:\n")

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
	if err := registry.Register(cachePlugin.Name, cachePlugin.New); err != nil {
		t.Fatalf("register cache plugin: %v", err)
	}
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))

	application, err := app.New(tmpFile.Name(), registry, logger)
	if err != nil {
		t.Fatalf("create app: %v", err)
	}
	defer application.Shutdown(context.Background())

	gatewayServer := httptest.NewServer(application.Handler())
	defer gatewayServer.Close()

	client := &http.Client{
		Transport: &http.Transport{
			MaxIdleConns:        1000,
			MaxIdleConnsPerHost: 1000,
			IdleConnTimeout:     90 * time.Second,
		},
	}

	// Сбор результатов.
	var mu sync.Mutex
	secondSum := make([]time.Duration, durationSeconds)
	secondCount := make([]int, durationSeconds)
	allDurations := make([]time.Duration, 0, 1<<20)
	failed := 0

	var overallStart time.Time

	record := func(sec int, latency time.Duration, resp *http.Response, reqErr error) {
		ok := reqErr == nil && resp.StatusCode == http.StatusOK
		if reqErr == nil {
			io.Copy(io.Discard, resp.Body)
			resp.Body.Close()
		}

		mu.Lock()
		if ok {
			if sec < 0 {
				sec = 0
			}
			if sec >= durationSeconds {
				sec = durationSeconds - 1
			}
			secondSum[sec] += latency
			secondCount[sec]++
			allDurations = append(allDurations, latency)
		} else {
			failed++
		}
		mu.Unlock()

		if reqErr != nil {
			t.Errorf("request failed: %v", reqErr)
		} else if resp.StatusCode != http.StatusOK {
			t.Errorf("expected 200, got %d", resp.StatusCode)
		}
	}

	start := make(chan struct{})
	done := make(chan struct{})
	var clientsWg sync.WaitGroup

	// 100 горутин-клиентов, closed-loop: следующий запрос отправляется только
	// после получения ответа на предыдущий. Число одновременных запросов
	// ограничено числом горутин, поэтому шлюз нельзя перегрузить.
	// На каждой итерации выбирается случайный маршрут + случайное число в пути.
	for c := 0; c < goroutines; c++ {
		clientsWg.Add(1)

		go func(seed int64) {
			defer clientsWg.Done()

			rng := rand.New(rand.NewSource(seed))
			<-start

			for {
				select {
				case <-done:
					return
				default:
				}

				base := services[rng.Intn(len(services))].path
				path := fmt.Sprintf("%s/%d", base, rng.Intn(100)+1)

				sendTime := time.Now()
				resp, err := client.Get(gatewayServer.URL + path)
				latency := time.Since(sendTime)
				sec := int(sendTime.Sub(overallStart) / time.Second)

				record(sec, latency, resp, err)
			}
		}(int64(c) + 1)
	}

	overallStart = time.Now()
	close(start)
	time.Sleep(testDuration)
	close(done)

	clientsWg.Wait()
	overallElapsed := time.Since(overallStart)

	// Проверка корректности маршрутизации: апстрим не должен получать пути
	// вне своего префикса. Распределение round-robin не проверяется — с кэшем
	// до апстримов доходят только промахи, и проверка теряет смысл.
	for _, group := range groups {
		for i, state := range group.states {
			state.mu.Lock()
			wrong := append([]string(nil), state.wrong...)
			state.mu.Unlock()

			if len(wrong) > 0 {
				if len(wrong) > 5 {
					wrong = wrong[:5]
				}
				t.Errorf("route %s upstream %d received unexpected paths: %v",
					group.name, i+1, wrong)
			}
		}
	}

	// Перцентили по всем успешным запросам.
	mu.Lock()
	durations := append([]time.Duration(nil), allDurations...)
	totalFailed := failed
	mu.Unlock()

	sort.Slice(durations, func(i, j int) bool { return durations[i] < durations[j] })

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

	total := len(durations) + totalFailed

	t.Logf("goroutines: %d, duration: %v", goroutines, testDuration)
	t.Logf("total: %d, succeeded: %d, failed: %d", total, len(durations), totalFailed)
	t.Logf("overall wall-clock time: %v", overallElapsed)

	// Главная метрика: среднее время ответа за каждую секунду теста.
	for s := 0; s < durationSeconds; s++ {
		if secondCount[s] == 0 {
			t.Logf("second %2d: no samples", s+1)
			continue
		}
		t.Logf("second %2d: avg=%v (n=%d)",
			s+1, secondSum[s]/time.Duration(secondCount[s]), secondCount[s])
	}

	if len(durations) > 0 {
		var sum time.Duration
		for _, d := range durations {
			sum += d
		}
		t.Logf("overall latency: avg=%v, p50=%v, p95=%v, p99=%v, min=%v, max=%v",
			sum/time.Duration(len(durations)),
			percentile(50), percentile(95), percentile(99),
			durations[0], durations[len(durations)-1])
	}
}
