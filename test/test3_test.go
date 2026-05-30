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
	"sync/atomic"
	"testing"
	"time"

	"diplo/internal/app"
	"diplo/internal/plugin"
)

func Test3(t *testing.T) {
	var callsAPI [4]int64
	upstreamsAPI := make([]*httptest.Server, 4)
	for i := range upstreamsAPI {
		idx := i
		upstreamsAPI[idx] = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			atomic.AddInt64(&callsAPI[idx], 1)
			w.WriteHeader(http.StatusOK)
			fmt.Fprintf(w, "api-%d", idx+1)
		}))
		defer upstreamsAPI[idx].Close()
	}

	var callsData [4]int64
	upstreamsData := make([]*httptest.Server, 4)
	for i := range upstreamsData {
		idx := i
		upstreamsData[idx] = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			atomic.AddInt64(&callsData[idx], 1)
			w.WriteHeader(http.StatusOK)
			fmt.Fprintf(w, "data-%d", idx+1)
		}))
		defer upstreamsData[idx].Close()
	}

	writeConfig := func(path string, content string) {
		if err := os.WriteFile(path, []byte(content), 0644); err != nil {
			t.Fatalf("write config: %v", err)
		}
	}

	configBefore := fmt.Sprintf(`
server:
  address: ":8080"
  config_reload_interval_seconds: 1

routes:
  - name: api
    path: /api
    match_type: prefix
    balancing:
      strategy: round_robin
    upstreams:
      - url: %s
      - url: %s
      - url: %s

  - name: data
    path: /data
    match_type: prefix
    balancing:
      strategy: round_robin
    upstreams:
      - url: %s
      - url: %s
      - url: %s
`,
		upstreamsAPI[0].URL, upstreamsAPI[1].URL, upstreamsAPI[2].URL,
		upstreamsData[0].URL, upstreamsData[1].URL, upstreamsData[2].URL,
	)

	configAfter := fmt.Sprintf(`
server:
  address: ":8080"
  config_reload_interval_seconds: 1

routes:
  - name: api
    path: /api
    match_type: prefix
    balancing:
      strategy: round_robin
    upstreams:
      - url: %s
      - url: %s

  - name: data
    path: /data
    match_type: prefix
    balancing:
      strategy: round_robin
    upstreams:
      - url: %s
      - url: %s
      - url: %s
      - url: %s
`,
		upstreamsAPI[0].URL, upstreamsAPI[1].URL,
		upstreamsData[0].URL, upstreamsData[1].URL, upstreamsData[2].URL, upstreamsData[3].URL,
	)

	tmpFile, err := os.CreateTemp("", "gateway-config-*.yaml")
	if err != nil {
		t.Fatalf("create temp config: %v", err)
	}
	defer os.Remove(tmpFile.Name())

	writeConfig(tmpFile.Name(), configBefore)

	registry := plugin.NewRegistry()
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))

	application, err := app.New(tmpFile.Name(), registry, logger)
	if err != nil {
		t.Fatalf("create app: %v", err)
	}
	defer application.Shutdown(context.Background())

	gatewayServer := httptest.NewServer(application.Handler())
	defer gatewayServer.Close()

	client := &http.Client{}

	get := func(path string) (int, string) {
		resp, err := client.Get(gatewayServer.URL + path)
		if err != nil {
			return 0, err.Error()
		}
		defer resp.Body.Close()
		body, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, strings.TrimSpace(string(body))
	}

	watchCtx, cancelWatch := context.WithCancel(context.Background())
	defer cancelWatch()
	go application.WatchConfig(watchCtx)

	type result struct {
		status int
		body   string
	}

	var apiResults, dataResults []result
	var apiMu, dataMu sync.Mutex

	streamCtx, cancelStream := context.WithCancel(context.Background())
	defer cancelStream()

	var streamWg sync.WaitGroup

	streamWg.Add(1)
	go func() {
		defer streamWg.Done()
		ticker := time.NewTicker(20 * time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case <-streamCtx.Done():
				return
			case <-ticker.C:
				go func() {
					status, body := get("/api/test")
					apiMu.Lock()
					apiResults = append(apiResults, result{status, body})
					apiMu.Unlock()
				}()
			}
		}
	}()

	streamWg.Add(1)
	go func() {
		defer streamWg.Done()
		ticker := time.NewTicker(20 * time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case <-streamCtx.Done():
				return
			case <-ticker.C:
				go func() {
					status, body := get("/data/test")
					dataMu.Lock()
					dataResults = append(dataResults, result{status, body})
					dataMu.Unlock()
				}()
			}
		}
	}()

	t.Logf("phase 1: /api → 3 backends, /data → 3 backends, running 1s...")
	time.Sleep(1 * time.Second)

	t.Logf("updating config: /api 3→2, /data 3→4...")
	writeConfig(tmpFile.Name(), configAfter)
	time.Sleep(2 * time.Second)

	t.Logf("phase 2: /api → 2 backends, /data → 4 backends, running 1s...")
	time.Sleep(1 * time.Second)

	cancelStream()
	streamWg.Wait()

	apiMu.Lock()
	apiTotal := len(apiResults)
	apiFailed := 0
	apiCounts := map[string]int{}
	for _, r := range apiResults {
		if r.status != http.StatusOK {
			apiFailed++
		} else {
			apiCounts[r.body]++
		}
	}
	apiMu.Unlock()

	dataMu.Lock()
	dataTotal := len(dataResults)
	dataFailed := 0
	dataCounts := map[string]int{}
	for _, r := range dataResults {
		if r.status != http.StatusOK {
			dataFailed++
		} else {
			dataCounts[r.body]++
		}
	}
	dataMu.Unlock()

	t.Logf("/api:  total=%d failed=%d | api-1=%d api-2=%d api-3=%d",
		apiTotal, apiFailed,
		apiCounts["api-1"], apiCounts["api-2"], apiCounts["api-3"],
	)
	t.Logf("/data: total=%d failed=%d | data-1=%d data-2=%d data-3=%d data-4=%d",
		dataTotal, dataFailed,
		dataCounts["data-1"], dataCounts["data-2"], dataCounts["data-3"], dataCounts["data-4"],
	)

	if apiFailed > 0 {
		t.Errorf("/api: %d requests failed during reload", apiFailed)
	}
	if dataFailed > 0 {
		t.Errorf("/data: %d requests failed during reload", dataFailed)
	}

	if apiCounts["api-3"] == 0 {
		t.Errorf("/api: api-3 received no requests before reload")
	}
	apiCallsAfter := atomic.LoadInt64(&callsAPI[2])
	apiCallsBefore := int64(apiCounts["api-3"])
	if apiCallsAfter > apiCallsBefore {
		t.Errorf("/api: api-3 still received requests after reload: before=%d total=%d",
			apiCallsBefore, apiCallsAfter)
	}

	if dataCounts["data-4"] == 0 {
		t.Errorf("/data: data-4 received no requests after reload")
	}
	t.Logf("/api  api-3:  before_reload=%d after_reload=%d (should be equal)",
		apiCallsBefore, apiCallsAfter)
	t.Logf("/data data-4: calls=%d (should be > 0, only after reload)",
		atomic.LoadInt64(&callsData[3]))
}
