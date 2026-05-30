package cache

import (
	"fmt"

	"github.com/redis/go-redis/v9"
	"golang.org/x/sync/singleflight"

	"diplo/internal/plugin"
)

const Name = "cache"

type Cache struct {
	config Config
	client *redis.Client
	group  singleflight.Group
}

type cachedResponse struct {
	StatusCode int                 `json:"status_code"`
	Headers    map[string][]string `json:"headers"`
	Body       []byte              `json:"body"`
}

type varyMetadata struct {
	Headers []string `json:"headers"`
}

func New(cfg map[string]any) (plugin.Plugin, error) {
	config, err := parseConfig(cfg)
	if err != nil {
		return nil, err
	}

	client, err := acquireRedisClient(config)
	if err != nil {
		return nil, fmt.Errorf("cache plugin: %w", err)
	}

	return &Cache{
		config: config,
		client: client,
	}, nil
}

func (c *Cache) Name() string {
	return Name
}

func (c *Cache) Handle(ctx *plugin.Context, next plugin.NextFunc) error {
	if !c.shouldCache(ctx) {
		return next(ctx)
	}

	varyKey, err := c.varyKey(ctx)
	if err != nil {
		return err
	}

	varyHeaders, hasVary := c.lookupVary(ctx.Request.Context(), varyKey)
	singleflightKey := varyKey

	if hasVary {
		fullKey, err := c.fullKey(ctx, varyHeaders)
		if err != nil {
			return err
		}

		singleflightKey = fullKey

		if cached, ok := c.lookup(ctx.Request.Context(), fullKey); ok {
			c.writeCached(ctx, cached)
			return plugin.ErrAbort
		}
	}

	if !c.config.EnableSingleflight {
		return c.fetchAndStore(ctx, next, varyKey)
	}

	executed := false

	result, err, _ := c.group.Do(singleflightKey, func() (any, error) {
		executed = true

		if hasVary {
			fullKey, err := c.fullKey(ctx, varyHeaders)
			if err != nil {
				return nil, err
			}

			if cached, ok := c.lookup(ctx.Request.Context(), fullKey); ok {
				return cached, nil
			}
		}

		return c.fetchAndStoreReturningCached(ctx, next, varyKey)
	})
	if err != nil {
		return err
	}

	if !executed {
		if cached, ok := result.(*cachedResponse); ok && cached != nil {
			c.writeCached(ctx, cached)
			return plugin.ErrAbort
		}

		return c.fetchAndStore(ctx, next, varyKey)
	}

	return nil
}

func (c *Cache) fetchAndStore(
	ctx *plugin.Context,
	next plugin.NextFunc,
	varyKey string,
) error {
	_, err := c.fetchAndStoreReturningCached(ctx, next, varyKey)
	return err
}

func (c *Cache) fetchAndStoreReturningCached(
	ctx *plugin.Context,
	next plugin.NextFunc,
	varyKey string,
) (*cachedResponse, error) {
	if err := next(ctx); err != nil {
		return nil, err
	}

	ctx.Response.Header().Set("X-Cache", "MISS")

	if !c.isCacheable(ctx.Response) {
		return nil, nil
	}

	upstreamVary, ok := parseVaryHeader(ctx.Response.Header().Get("Vary"))
	if !ok {
		return nil, nil
	}

	c.storeVary(ctx.Request.Context(), varyKey, upstreamVary)

	fullKey, err := c.fullKey(ctx, upstreamVary)
	if err != nil {
		return nil, err
	}

	cached := c.cachedFromResponse(ctx.Response)
	c.store(ctx.Request.Context(), fullKey, cached)

	return cached, nil
}

func (c *Cache) RequiresResponseBuffer() bool {
	return true
}

func (c *Cache) Close() error {
	return releaseRedisClient()
}
