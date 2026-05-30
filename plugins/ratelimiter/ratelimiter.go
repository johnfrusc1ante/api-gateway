package ratelimit

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"net/http"
	"strconv"
	"time"

	"github.com/redis/go-redis/v9"

	"diplo/internal/httphelper"
	"diplo/internal/plugin"
)

const Name = "ratelimiter"

// Lua script for atomic token bucket operation.
//
// KEYS[1] - bucket key
// ARGV[1] - max tokens (burst)
// ARGV[2] - refill rate (tokens per second)
// ARGV[3] - current timestamp in microseconds
// ARGV[4] - TTL for the key in seconds
//
// Returns: { allowed (1 or 0), tokens_remaining, retry_after_ms }
const tokenBucketScript = `
local key = KEYS[1]
local max_tokens = tonumber(ARGV[1])
local refill_rate = tonumber(ARGV[2])
local now = tonumber(ARGV[3])
local ttl = tonumber(ARGV[4])

local bucket = redis.call('HMGET', key, 'tokens', 'last_refill')
local tokens = tonumber(bucket[1])
local last_refill = tonumber(bucket[2])

if tokens == nil then
    tokens = max_tokens
    last_refill = now
else
    local elapsed = (now - last_refill) / 1000000.0
    local refilled = elapsed * refill_rate
    tokens = math.min(max_tokens, tokens + refilled)
    last_refill = now
end

local allowed = 0
local retry_after_ms = 0

if tokens >= 1 then
    tokens = tokens - 1
    allowed = 1
else
    retry_after_ms = math.ceil((1 - tokens) / refill_rate * 1000)
end

redis.call('HMSET', key, 'tokens', tokens, 'last_refill', last_refill)
redis.call('EXPIRE', key, ttl)

return { allowed, math.floor(tokens), retry_after_ms }
`

type RateLimit struct {
	config Config
	client *redis.Client
	script *redis.Script
}

func New(cfg map[string]any) (plugin.Plugin, error) {
	config, err := parseConfig(cfg)
	if err != nil {
		return nil, err
	}

	client, err := acquireRedisClient(config)
	if err != nil {
		return nil, fmt.Errorf("ratelimit plugin: %w", err)
	}

	return &RateLimit{
		config: config,
		client: client,
		script: redis.NewScript(tokenBucketScript),
	}, nil
}

func (r *RateLimit) Name() string {
	return Name
}

func (r *RateLimit) Handle(ctx *plugin.Context, next plugin.NextFunc) error {
	identifier := r.identifier(ctx)
	if identifier == "" {
		if r.config.FailOnMissingIdentifier {
			return ctx.Abort(http.StatusTooManyRequests, "rate limit identifier missing")
		}

		return next(ctx)
	}

	key := r.redisKey(identifier)

	allowed, remaining, retryAfterMs, err := r.checkLimit(ctx.Request.Context(), key)
	if err != nil {
		slog.Default().Warn("ratelimit check failed", "key", key, "error", err)

		if r.config.FailClosed {
			return ctx.Abort(http.StatusServiceUnavailable, "service unavailable")
		}

		return next(ctx)
	}

	r.setRateLimitHeaders(ctx, remaining)

	if !allowed {
		retryAfterSec := (retryAfterMs + 999) / 1000
		ctx.Response.Header().Set("Retry-After", strconv.FormatInt(retryAfterSec, 10))

		attrs := []any{
			"key", key,
			"identifier_type", r.config.Identifier,
			"retry_after_ms", retryAfterMs,
		}

		if !r.config.HashIdentifier {
			attrs = append(attrs, "identifier", identifier)
		}

		slog.Default().Warn("ratelimit rejected", attrs...)

		return ctx.Abort(http.StatusTooManyRequests, "too many requests")
	}

	return next(ctx)
}

func (r *RateLimit) checkLimit(ctx context.Context, key string) (bool, int64, int64, error) {
	now := time.Now().UnixMicro()
	ttl := int(math.Ceil(float64(r.config.Burst)/float64(r.config.RequestsPerSecond))) + 60

	result, err := r.script.Run(
		ctx,
		r.client,
		[]string{key},
		r.config.Burst,
		r.config.RequestsPerSecond,
		now,
		ttl,
	).Result()
	if err != nil {
		return false, 0, 0, err
	}

	values, ok := result.([]any)
	if !ok || len(values) != 3 {
		return false, 0, 0, errors.New("unexpected script result")
	}

	allowed, err := redisInt64(values[0])
	if err != nil {
		return false, 0, 0, fmt.Errorf("unexpected allowed value: %w", err)
	}

	tokens, err := redisInt64(values[1])
	if err != nil {
		return false, 0, 0, fmt.Errorf("unexpected tokens value: %w", err)
	}

	retryAfterMs, err := redisInt64(values[2])
	if err != nil {
		return false, 0, 0, fmt.Errorf("unexpected retry_after value: %w", err)
	}

	return allowed == 1, tokens, retryAfterMs, nil
}

func (r *RateLimit) identifier(ctx *plugin.Context) string {
	if ctx == nil || ctx.Request == nil {
		return ""
	}

	switch r.config.Identifier {
	case IdentifierUserID:
		if value, ok := ctx.Get(r.config.UserContextKey); ok {
			if id, ok := value.(string); ok && id != "" {
				return "user:" + id
			}
		}

		return ""

	case IdentifierHeader:
		value := ctx.Request.Header.Get(r.config.HeaderName)
		if value == "" {
			return ""
		}

		return "header:" + value

	default:
		return "ip:" + httphelper.ClientIP(ctx.Request, r.config.TrustForwardedHeaders)
	}
}

func (r *RateLimit) redisKey(identifier string) string {
	if !r.config.HashIdentifier {
		return r.config.KeyPrefix + ":" + identifier
	}

	hash := sha256.Sum256([]byte(identifier))
	return r.config.KeyPrefix + ":" + hex.EncodeToString(hash[:])
}

func (r *RateLimit) setRateLimitHeaders(ctx *plugin.Context, remaining int64) {
	headers := ctx.Response.Header()

	headers.Set("X-RateLimit-Limit", strconv.Itoa(r.config.Burst))
	headers.Set("X-RateLimit-Remaining", strconv.FormatInt(remaining, 10))
}

func (r *RateLimit) Close() error {
	return releaseRedisClient()
}

func redisInt64(value any) (int64, error) {
	switch v := value.(type) {
	case int64:
		return v, nil

	case int:
		return int64(v), nil

	case string:
		return strconv.ParseInt(v, 10, 64)

	case []byte:
		return strconv.ParseInt(string(v), 10, 64)

	default:
		return 0, fmt.Errorf("got %T", value)
	}
}
