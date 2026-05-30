package cache

import (
	"fmt"
	"time"

	"diplo/internal/pluginconfig"
)

type Config struct {
	RedisAddr     string
	RedisPassword string
	RedisDB       int

	TTL       time.Duration
	KeyPrefix string
	Methods   []string

	CacheAuthorizedRequests bool
	CacheSetCookieResponses bool
	RespectCacheControl     bool
	RespectExpires          bool
	EnableSingleflight      bool
	IncludeBodyInKey        bool

	UserContextKey      string
	SkipResponseHeaders []string
	MaxBodySizeBytes    int
}

func parseConfig(cfg map[string]any) (Config, error) {
	config := Config{
		RedisAddr:     "localhost:6379",
		RedisPassword: "",
		RedisDB:       0,

		TTL:       60 * time.Second,
		KeyPrefix: "gateway:cache",
		Methods:   []string{"GET"},

		CacheAuthorizedRequests: false,
		CacheSetCookieResponses: false,
		RespectCacheControl:     true,
		RespectExpires:          true,
		EnableSingleflight:      true,
		IncludeBodyInKey:        false,

		UserContextKey: "user_id",
		SkipResponseHeaders: []string{
			"Set-Cookie",
		},
		MaxBodySizeBytes: 1024 * 1024,
	}

	var err error

	config.RedisAddr, err = pluginconfig.String(cfg, "redis_addr", config.RedisAddr)
	if err != nil {
		return Config{}, fmt.Errorf("cache plugin: %w", err)
	}

	config.RedisPassword, err = pluginconfig.String(cfg, "redis_password", config.RedisPassword)
	if err != nil {
		return Config{}, fmt.Errorf("cache plugin: %w", err)
	}

	config.RedisDB, err = pluginconfig.Int(cfg, "redis_db", config.RedisDB)
	if err != nil {
		return Config{}, fmt.Errorf("cache plugin: %w", err)
	}

	ttlSeconds, err := pluginconfig.Int(cfg, "ttl_seconds", int(config.TTL.Seconds()))
	if err != nil {
		return Config{}, fmt.Errorf("cache plugin: %w", err)
	}
	if ttlSeconds <= 0 {
		return Config{}, fmt.Errorf("cache plugin: ttl_seconds must be positive")
	}
	config.TTL = time.Duration(ttlSeconds) * time.Second

	config.KeyPrefix, err = pluginconfig.String(cfg, "key_prefix", config.KeyPrefix)
	if err != nil {
		return Config{}, fmt.Errorf("cache plugin: %w", err)
	}

	config.Methods, err = pluginconfig.StringSlice(cfg, "methods", config.Methods)
	if err != nil {
		return Config{}, fmt.Errorf("cache plugin: %w", err)
	}

	config.CacheAuthorizedRequests, err = pluginconfig.Bool(
		cfg,
		"cache_authorized_requests",
		config.CacheAuthorizedRequests,
	)
	if err != nil {
		return Config{}, fmt.Errorf("cache plugin: %w", err)
	}

	config.CacheSetCookieResponses, err = pluginconfig.Bool(
		cfg,
		"cache_set_cookie_responses",
		config.CacheSetCookieResponses,
	)
	if err != nil {
		return Config{}, fmt.Errorf("cache plugin: %w", err)
	}

	config.RespectCacheControl, err = pluginconfig.Bool(
		cfg,
		"respect_cache_control",
		config.RespectCacheControl,
	)
	if err != nil {
		return Config{}, fmt.Errorf("cache plugin: %w", err)
	}

	config.RespectExpires, err = pluginconfig.Bool(
		cfg,
		"respect_expires",
		config.RespectExpires,
	)
	if err != nil {
		return Config{}, fmt.Errorf("cache plugin: %w", err)
	}

	config.EnableSingleflight, err = pluginconfig.Bool(
		cfg,
		"enable_singleflight",
		config.EnableSingleflight,
	)
	if err != nil {
		return Config{}, fmt.Errorf("cache plugin: %w", err)
	}

	config.IncludeBodyInKey, err = pluginconfig.Bool(
		cfg,
		"include_body_in_key",
		config.IncludeBodyInKey,
	)
	if err != nil {
		return Config{}, fmt.Errorf("cache plugin: %w", err)
	}

	config.UserContextKey, err = pluginconfig.String(cfg, "user_context_key", config.UserContextKey)
	if err != nil {
		return Config{}, fmt.Errorf("cache plugin: %w", err)
	}

	config.SkipResponseHeaders, err = pluginconfig.StringSlice(
		cfg,
		"skip_response_headers",
		config.SkipResponseHeaders,
	)
	if err != nil {
		return Config{}, fmt.Errorf("cache plugin: %w", err)
	}

	config.MaxBodySizeBytes, err = pluginconfig.Int(
		cfg,
		"max_body_size_bytes",
		config.MaxBodySizeBytes,
	)
	if err != nil {
		return Config{}, fmt.Errorf("cache plugin: %w", err)
	}

	if config.RedisAddr == "" {
		return Config{}, fmt.Errorf("cache plugin: redis_addr must not be empty")
	}

	if config.KeyPrefix == "" {
		return Config{}, fmt.Errorf("cache plugin: key_prefix must not be empty")
	}

	if len(config.Methods) == 0 {
		return Config{}, fmt.Errorf("cache plugin: methods must not be empty")
	}

	if config.MaxBodySizeBytes < 0 {
		return Config{}, fmt.Errorf("cache plugin: max_body_size_bytes must not be negative")
	}

	return config, nil
}
