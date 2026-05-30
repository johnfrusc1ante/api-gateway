package cache

import (
	"net/http"
	"strings"
	"time"

	"diplo/internal/plugin"
)

func (c *Cache) shouldCache(ctx *plugin.Context) bool {
	if ctx == nil || ctx.Request == nil {
		return false
	}

	if !c.config.CacheAuthorizedRequests {
		if ctx.Request.Header.Get("Authorization") != "" {
			return false
		}

		if c.config.UserContextKey != "" {
			if _, ok := ctx.Get(c.config.UserContextKey); ok {
				return false
			}
		}
	}

	method := strings.ToUpper(ctx.Request.Method)
	for _, allowed := range c.config.Methods {
		if method == strings.ToUpper(allowed) {
			return true
		}
	}

	return false
}

func (c *Cache) isCacheable(response plugin.Response) bool {
	if response == nil {
		return false
	}

	if response.Status() < 200 || response.Status() >= 300 {
		return false
	}

	if c.config.MaxBodySizeBytes > 0 && len(response.BodyBytes()) > c.config.MaxBodySizeBytes {
		return false
	}

	headers := response.Header()

	if c.config.RespectCacheControl {
		cacheControl := strings.ToLower(headers.Get("Cache-Control"))

		if strings.Contains(cacheControl, "no-store") ||
			strings.Contains(cacheControl, "no-cache") ||
			strings.Contains(cacheControl, "private") {
			return false
		}
	}

	if c.config.RespectExpires {
		expires := headers.Get("Expires")
		if expires != "" {
			expireTime, err := http.ParseTime(expires)
			if err == nil && !expireTime.After(time.Now()) {
				return false
			}
		}
	}

	if !c.config.CacheSetCookieResponses && headers.Get("Set-Cookie") != "" {
		return false
	}

	if hasVaryStar(headers.Get("Vary")) {
		return false
	}

	return true
}
