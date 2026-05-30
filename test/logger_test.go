package test

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"diplo/internal/app"
	"diplo/internal/plugin"
	loggerPlugin "diplo/plugins/logger"
)

func TestLogger(t *testing.T) {
	tempDir := t.TempDir()

	oldWorkDir, err := os.Getwd()
	if err != nil {
		t.Fatalf("get work dir: %v", err)
	}

	if err := os.Chdir(tempDir); err != nil {
		t.Fatalf("change work dir: %v", err)
	}
	defer os.Chdir(oldWorkDir)

	const requestBody = `{"message":"hello logger"}`

	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		bodyBytes, err := io.ReadAll(r.Body)
		if err != nil {
			t.Fatalf("read upstream request body: %v", err)
		}

		if string(bodyBytes) != requestBody {
			t.Fatalf("upstream received wrong body: expected %q, got %q", requestBody, string(bodyBytes))
		}

		w.Header().Set("Content-Type", "text/plain")
		w.WriteHeader(http.StatusOK)
		fmt.Fprint(w, "logged upstream response")
	}))
	defer upstream.Close()

	configYAML := fmt.Sprintf(`
server:
  address: ":8080"

routes:
  - name: logged-route
    path: /api/logged
    match_type: exact
    upstreams:
      - url: %s
    plugins:
      - name: logger
        config:
          format: text
          level: info
          write_to_file: true
          log_request_body: true
          log_response_body: true
          body_size_limit: 1024
          allowed_body_content_types:
            - application/json
            - text/plain
`, upstream.URL)

	configPath := filepath.Join(tempDir, "gateway-logger-config.yaml")

	if err := os.WriteFile(configPath, []byte(configYAML), 0644); err != nil {
		t.Fatalf("write config: %v", err)
	}

	registry := plugin.NewRegistry()

	if err := registry.Register(loggerPlugin.Name, loggerPlugin.New); err != nil {
		t.Fatalf("register logger plugin: %v", err)
	}

	coreLogger := slog.New(slog.NewTextHandler(io.Discard, nil))

	application, err := app.New(configPath, registry, coreLogger)
	if err != nil {
		t.Fatalf("create app: %v", err)
	}

	gateway := httptest.NewServer(application.Handler())

	req, err := http.NewRequest(
		http.MethodPost,
		gateway.URL+"/api/logged",
		bytes.NewBufferString(requestBody),
	)
	if err != nil {
		t.Fatalf("create request: %v", err)
	}

	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "logger-test-client")

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("send request: %v", err)
	}

	responseBytes, err := io.ReadAll(resp.Body)
	resp.Body.Close()
	if err != nil {
		t.Fatalf("read response body: %v", err)
	}

	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected status 200, got %d, body=%q", resp.StatusCode, string(responseBytes))
	}

	if string(responseBytes) != "logged upstream response" {
		t.Fatalf("unexpected response body: %q", string(responseBytes))
	}

	gateway.Close()

	if err := application.Shutdown(context.Background()); err != nil {
		t.Fatalf("shutdown app: %v", err)
	}

	logPath := filepath.Join(tempDir, "logs", "logged-route.log")

	logBytes, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatalf("read log file: %v", err)
	}

	logContent := string(logBytes)

	requiredParts := []string{
		"request completed",
		"route=logged-route",
		"method=POST",
		"path=/api/logged",
		"status=200",
		"request_body=",
		`request_body="{\"message\":\"hello logger\"}"`,
		"response_body=",
		"logged upstream response",
		"user_agent=logger-test-client",
	}

	for _, part := range requiredParts {
		if !strings.Contains(logContent, part) {
			t.Fatalf("log file does not contain %q\nfull log:\n%s", part, logContent)
		}
	}

	t.Logf("response status: %d", resp.StatusCode)
	t.Logf("response body: %q", string(responseBytes))
	t.Logf("log file: %s", logPath)
	t.Logf("log content: %s", strings.TrimSpace(logContent))
}
