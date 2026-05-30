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

	"github.com/golang-jwt/jwt/v5"

	"diplo/internal/app"
	"diplo/internal/plugin"
	authPlugin "diplo/plugins/auth"
)

func TestAuthA(t *testing.T) {
	const (
		validAPIKey = "valid-test-key"
		jwtSecret   = "test-secret"
	)

	var apiKeyCalls int
	var jwtCalls int
	var mu sync.Mutex

	apiKeyUpstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		apiKeyCalls++
		mu.Unlock()

		w.WriteHeader(http.StatusOK)
		fmt.Fprint(w, "api key upstream response")
	}))
	defer apiKeyUpstream.Close()

	jwtUpstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		jwtCalls++
		mu.Unlock()

		w.WriteHeader(http.StatusOK)
		fmt.Fprint(w, "jwt upstream response")
	}))
	defer jwtUpstream.Close()

	configYAML := fmt.Sprintf(`
server:
  address: ":8080"

routes:
  - name: api-key-route
    path: /api/key-protected
    match_type: exact
    upstreams:
      - url: %s
    plugins:
      - name: auth
        config:
          type: api_key
          header: X-API-Key
          scheme: ""
          keys:
            - "%s"

  - name: jwt-route
    path: /api/jwt-protected
    match_type: exact
    upstreams:
      - url: %s
    plugins:
      - name: auth
        config:
          type: jwt
          header: Authorization
          scheme: Bearer
          algorithm: HS256
          secret: "%s"
`, apiKeyUpstream.URL, validAPIKey, jwtUpstream.URL, jwtSecret)

	tmpFile, err := os.CreateTemp("", "gateway-auth-config-*.yaml")
	if err != nil {
		t.Fatalf("create temp config: %v", err)
	}
	defer os.Remove(tmpFile.Name())

	if err := os.WriteFile(tmpFile.Name(), []byte(configYAML), 0644); err != nil {
		t.Fatalf("write config: %v", err)
	}

	registry := plugin.NewRegistry()
	if err := registry.Register(authPlugin.Name, authPlugin.New); err != nil {
		t.Fatalf("register auth plugin: %v", err)
	}

	logger := slog.New(slog.NewTextHandler(io.Discard, nil))

	application, err := app.New(tmpFile.Name(), registry, logger)
	if err != nil {
		t.Fatalf("create app: %v", err)
	}
	defer application.Shutdown(context.Background())

	gateway := httptest.NewServer(application.Handler())
	defer gateway.Close()

	validJWT := makeTestJWT(t, jwtSecret)

	tests := []struct {
		name        string
		path        string
		headerName  string
		headerValue string
		wantStatus  int
		wantBody    string
	}{
		{
			name:       "api key missing",
			path:       "/api/key-protected",
			wantStatus: http.StatusUnauthorized,
		},
		{
			name:        "api key invalid",
			path:        "/api/key-protected",
			headerName:  "X-API-Key",
			headerValue: "wrong-key",
			wantStatus:  http.StatusUnauthorized,
		},
		{
			name:        "api key valid",
			path:        "/api/key-protected",
			headerName:  "X-API-Key",
			headerValue: validAPIKey,
			wantStatus:  http.StatusOK,
			wantBody:    "api key upstream response",
		},
		{
			name:       "jwt missing",
			path:       "/api/jwt-protected",
			wantStatus: http.StatusUnauthorized,
		},
		{
			name:        "jwt invalid",
			path:        "/api/jwt-protected",
			headerName:  "Authorization",
			headerValue: "Bearer invalid-token",
			wantStatus:  http.StatusUnauthorized,
		},
		{
			name:        "jwt valid",
			path:        "/api/jwt-protected",
			headerName:  "Authorization",
			headerValue: "Bearer " + validJWT,
			wantStatus:  http.StatusOK,
			wantBody:    "jwt upstream response",
		},
	}

	client := &http.Client{}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req, err := http.NewRequest(http.MethodGet, gateway.URL+tt.path, nil)
			if err != nil {
				t.Fatalf("create request: %v", err)
			}

			if tt.headerName != "" {
				req.Header.Set(tt.headerName, tt.headerValue)
			}

			resp, err := client.Do(req)
			if err != nil {
				t.Fatalf("send request: %v", err)
			}
			defer resp.Body.Close()

			bodyBytes, err := io.ReadAll(resp.Body)
			if err != nil {
				t.Fatalf("read body: %v", err)
			}

			body := string(bodyBytes)

			if resp.StatusCode != tt.wantStatus {
				t.Fatalf("expected status %d, got %d, body=%q", tt.wantStatus, resp.StatusCode, body)
			}

			if tt.wantBody != "" && body != tt.wantBody {
				t.Fatalf("expected body %q, got %q", tt.wantBody, body)
			}

			t.Logf("%s: status=%d, body=%q", tt.name, resp.StatusCode, body)
		})
	}

	mu.Lock()
	actualAPIKeyCalls := apiKeyCalls
	actualJWTCalls := jwtCalls
	mu.Unlock()

	if actualAPIKeyCalls != 1 {
		t.Fatalf("api key upstream: expected 1 call, got %d", actualAPIKeyCalls)
	}

	if actualJWTCalls != 1 {
		t.Fatalf("jwt upstream: expected 1 call, got %d", actualJWTCalls)
	}

	t.Logf("api key upstream calls: expected 1, received %d", actualAPIKeyCalls)
	t.Logf("jwt upstream calls: expected 1, received %d", actualJWTCalls)
}

func makeTestJWT(t *testing.T, secret string) string {
	t.Helper()

	claims := jwt.RegisteredClaims{
		Subject:   "test-user-id",
		Issuer:    "test-suite",
		IssuedAt:  jwt.NewNumericDate(time.Now()),
		ExpiresAt: jwt.NewNumericDate(time.Now().Add(time.Hour)),
	}

	token := jwt.NewWithClaims(jwt.SigningMethodHS256, claims)

	signed, err := token.SignedString([]byte(secret))
	if err != nil {
		t.Fatalf("sign jwt: %v", err)
	}

	return signed
}
