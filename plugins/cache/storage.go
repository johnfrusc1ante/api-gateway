package cache

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"

	"github.com/redis/go-redis/v9"

	"diplo/internal/plugin"
)

func (c *Cache) lookupVary(ctx context.Context, key string) ([]string, bool) {
	data, err := c.client.Get(ctx, key).Bytes()
	if err != nil {
		if !errors.Is(err, redis.Nil) {
			slog.Default().Warn("cache vary lookup failed", "key", key, "error", err)
		}
		return nil, false
	}

	var meta varyMetadata
	if err := json.Unmarshal(data, &meta); err != nil {
		slog.Default().Warn("cache vary unmarshal failed", "key", key, "error", err)
		return nil, false
	}

	return meta.Headers, true
}

func (c *Cache) storeVary(ctx context.Context, key string, headers []string) {
	if headers == nil {
		headers = []string{}
	}

	data, err := json.Marshal(varyMetadata{
		Headers: headers,
	})
	if err != nil {
		slog.Default().Warn("cache vary marshal failed", "key", key, "error", err)
		return
	}

	if err := c.client.Set(ctx, key, data, c.config.TTL).Err(); err != nil {
		slog.Default().Warn("cache vary store failed", "key", key, "error", err)
	}
}

func (c *Cache) lookup(ctx context.Context, key string) (*cachedResponse, bool) {
	data, err := c.client.Get(ctx, key).Bytes()
	if err != nil {
		if !errors.Is(err, redis.Nil) {
			slog.Default().Warn("cache lookup failed", "key", key, "error", err)
		}
		return nil, false
	}

	var cached cachedResponse
	if err := json.Unmarshal(data, &cached); err != nil {
		slog.Default().Warn("cache unmarshal failed", "key", key, "error", err)
		return nil, false
	}

	return &cached, true
}

func (c *Cache) cachedFromResponse(response plugin.Response) *cachedResponse {
	return &cachedResponse{
		StatusCode: response.Status(),
		Headers:    c.cloneCacheableHeaders(response.Header()),
		Body:       append([]byte(nil), response.BodyBytes()...),
	}
}

func (c *Cache) store(ctx context.Context, key string, cached *cachedResponse) {
	if cached == nil {
		return
	}

	data, err := json.Marshal(cached)
	if err != nil {
		slog.Default().Warn("cache marshal failed", "key", key, "error", err)
		return
	}

	if err := c.client.Set(ctx, key, data, c.config.TTL).Err(); err != nil {
		slog.Default().Warn("cache store failed", "key", key, "error", err)
	}
}
