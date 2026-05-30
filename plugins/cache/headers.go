package cache

import (
	"net/http"
	"strings"

	"diplo/internal/plugin"
)

func (c *Cache) cloneCacheableHeaders(headers http.Header) map[string][]string {
	skip := make(map[string]struct{}, len(c.config.SkipResponseHeaders))

	for _, header := range c.config.SkipResponseHeaders {
		skip[strings.ToLower(header)] = struct{}{}
	}

	cloned := make(map[string][]string, len(headers))

	for key, values := range headers {
		if _, ok := skip[strings.ToLower(key)]; ok {
			continue
		}

		cloned[key] = append([]string(nil), values...)
	}

	return cloned
}

func (c *Cache) writeCached(ctx *plugin.Context, cached *cachedResponse) {
	for key, values := range cached.Headers {
		for _, value := range values {
			ctx.Response.Header().Add(key, value)
		}
	}

	ctx.Response.Header().Set("X-Cache", "HIT")
	ctx.Response.WriteHeader(cached.StatusCode)

	_, _ = ctx.Response.Write(cached.Body)
}

func parseVaryHeader(value string) ([]string, bool) {
	if strings.TrimSpace(value) == "" {
		return nil, true
	}

	parts := strings.Split(value, ",")
	result := make([]string, 0, len(parts))
	seen := make(map[string]struct{}, len(parts))

	for _, part := range parts {
		header := strings.TrimSpace(part)
		if header == "" {
			continue
		}

		if header == "*" {
			return nil, false
		}

		header = http.CanonicalHeaderKey(header)

		if _, ok := seen[header]; ok {
			continue
		}

		seen[header] = struct{}{}
		result = append(result, header)
	}

	return result, true
}

func hasVaryStar(value string) bool {
	if strings.TrimSpace(value) == "" {
		return false
	}

	for _, part := range strings.Split(value, ",") {
		if strings.TrimSpace(part) == "*" {
			return true
		}
	}

	return false
}
