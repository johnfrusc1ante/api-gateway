package cache

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"sort"
	"strings"

	"diplo/internal/plugin"
)

const bodyHashContextKey = "cache_body_hash"

func (c *Cache) varyKey(ctx *plugin.Context) (string, error) {
	parts, err := c.baseKeyParts(ctx)
	if err != nil {
		return "", err
	}

	raw := strings.Join(parts, "|")
	hash := sha256.Sum256([]byte(raw))

	return c.config.KeyPrefix + ":vary:" + hex.EncodeToString(hash[:]), nil
}

func (c *Cache) fullKey(ctx *plugin.Context, varyHeaders []string) (string, error) {
	parts, err := c.baseKeyParts(ctx)
	if err != nil {
		return "", err
	}

	sorted := append([]string(nil), varyHeaders...)
	sort.Strings(sorted)

	for _, header := range sorted {
		value := ctx.Request.Header.Get(header)
		parts = append(parts, header+":"+value)
	}

	raw := strings.Join(parts, "|")
	hash := sha256.Sum256([]byte(raw))

	return c.config.KeyPrefix + ":resp:" + hex.EncodeToString(hash[:]), nil
}

func (c *Cache) baseKeyParts(ctx *plugin.Context) ([]string, error) {
	req := ctx.Request

	parts := []string{
		req.Method,
		req.URL.Path,
		req.URL.RawQuery,
	}

	if c.config.IncludeBodyInKey {
		bodyHash, err := c.requestBodyHash(ctx)
		if err != nil {
			return nil, err
		}

		parts = append(parts, "body:"+bodyHash)
	}

	if c.config.CacheAuthorizedRequests {
		c.addIdentityPart(ctx, &parts)
	}

	return parts, nil
}

func (c *Cache) requestBodyHash(ctx *plugin.Context) (string, error) {
	if value, ok := ctx.Get(bodyHashContextKey); ok {
		if hash, ok := value.(string); ok {
			return hash, nil
		}
	}

	req := ctx.Request
	if req == nil || req.Body == nil {
		hash := sha256.Sum256(nil)
		result := hex.EncodeToString(hash[:])
		ctx.Set(bodyHashContextKey, result)

		return result, nil
	}

	body, err := io.ReadAll(req.Body)
	if err != nil {
		return "", fmt.Errorf("read request body for cache key: %w", err)
	}

	req.Body = io.NopCloser(bytes.NewReader(body))

	hash := sha256.Sum256(body)
	result := hex.EncodeToString(hash[:])

	ctx.Set(bodyHashContextKey, result)

	return result, nil
}

func (c *Cache) addIdentityPart(ctx *plugin.Context, parts *[]string) {
	if c.config.UserContextKey != "" {
		if value, ok := ctx.Get(c.config.UserContextKey); ok {
			if id, ok := value.(string); ok && id != "" {
				*parts = append(*parts, "user:"+id)
				return
			}
		}
	}

	auth := ctx.Request.Header.Get("Authorization")
	if auth != "" {
		hash := sha256.Sum256([]byte(auth))
		*parts = append(*parts, "auth:"+hex.EncodeToString(hash[:]))
	}
}
