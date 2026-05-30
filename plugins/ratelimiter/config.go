package ratelimit

import (
	"fmt"

	"diplo/internal/pluginconfig"
)

const (
	IdentifierIP     = "ip"
	IdentifierUserID = "user_id"
	IdentifierHeader = "header"
)

type Config struct {
	RedisAddr     string
	RedisPassword string
	RedisDB       int

	KeyPrefix         string
	RequestsPerSecond int
	Burst             int

	Identifier     string
	UserContextKey string
	HeaderName     string

	FailClosed              bool
	FailOnMissingIdentifier bool
	TrustForwardedHeaders   bool
	HashIdentifier          bool
}

func parseConfig(cfg map[string]any) (Config, error) {
	config := Config{
		RedisAddr:     "localhost:6379",
		RedisPassword: "",
		RedisDB:       0,

		KeyPrefix:         "gateway:ratelimit",
		RequestsPerSecond: 10,
		Burst:             20,

		Identifier:     IdentifierIP,
		UserContextKey: "user_id",
		HeaderName:     "",

		FailClosed:              false,
		FailOnMissingIdentifier: false,
		TrustForwardedHeaders:   false,
		HashIdentifier:          true,
	}

	var err error

	config.RedisAddr, err = pluginconfig.String(cfg, "redis_addr", config.RedisAddr)
	if err != nil {
		return Config{}, fmt.Errorf("ratelimit plugin: %w", err)
	}

	config.RedisPassword, err = pluginconfig.String(cfg, "redis_password", config.RedisPassword)
	if err != nil {
		return Config{}, fmt.Errorf("ratelimit plugin: %w", err)
	}

	config.RedisDB, err = pluginconfig.Int(cfg, "redis_db", config.RedisDB)
	if err != nil {
		return Config{}, fmt.Errorf("ratelimit plugin: %w", err)
	}

	config.KeyPrefix, err = pluginconfig.String(cfg, "key_prefix", config.KeyPrefix)
	if err != nil {
		return Config{}, fmt.Errorf("ratelimit plugin: %w", err)
	}

	config.RequestsPerSecond, err = pluginconfig.Int(
		cfg,
		"requests_per_second",
		config.RequestsPerSecond,
	)
	if err != nil {
		return Config{}, fmt.Errorf("ratelimit plugin: %w", err)
	}

	config.Burst, err = pluginconfig.Int(cfg, "burst", config.Burst)
	if err != nil {
		return Config{}, fmt.Errorf("ratelimit plugin: %w", err)
	}

	config.Identifier, err = pluginconfig.String(cfg, "identifier", config.Identifier)
	if err != nil {
		return Config{}, fmt.Errorf("ratelimit plugin: %w", err)
	}

	config.UserContextKey, err = pluginconfig.String(cfg, "user_context_key", config.UserContextKey)
	if err != nil {
		return Config{}, fmt.Errorf("ratelimit plugin: %w", err)
	}

	config.HeaderName, err = pluginconfig.String(cfg, "header_name", config.HeaderName)
	if err != nil {
		return Config{}, fmt.Errorf("ratelimit plugin: %w", err)
	}

	config.FailClosed, err = pluginconfig.Bool(cfg, "fail_closed", config.FailClosed)
	if err != nil {
		return Config{}, fmt.Errorf("ratelimit plugin: %w", err)
	}

	config.FailOnMissingIdentifier, err = pluginconfig.Bool(
		cfg,
		"fail_on_missing_identifier",
		config.FailOnMissingIdentifier,
	)
	if err != nil {
		return Config{}, fmt.Errorf("ratelimit plugin: %w", err)
	}

	config.TrustForwardedHeaders, err = pluginconfig.Bool(
		cfg,
		"trust_forwarded_headers",
		config.TrustForwardedHeaders,
	)
	if err != nil {
		return Config{}, fmt.Errorf("ratelimit plugin: %w", err)
	}

	config.HashIdentifier, err = pluginconfig.Bool(
		cfg,
		"hash_identifier",
		config.HashIdentifier,
	)
	if err != nil {
		return Config{}, fmt.Errorf("ratelimit plugin: %w", err)
	}

	if config.RedisAddr == "" {
		return Config{}, fmt.Errorf("ratelimit plugin: redis_addr must not be empty")
	}

	if config.KeyPrefix == "" {
		return Config{}, fmt.Errorf("ratelimit plugin: key_prefix must not be empty")
	}

	if config.RequestsPerSecond <= 0 {
		return Config{}, fmt.Errorf("ratelimit plugin: requests_per_second must be positive")
	}

	if config.Burst <= 0 {
		return Config{}, fmt.Errorf("ratelimit plugin: burst must be positive")
	}

	switch config.Identifier {
	case IdentifierIP:
	case IdentifierUserID:
		if config.UserContextKey == "" {
			return Config{}, fmt.Errorf("ratelimit plugin: user_context_key must not be empty")
		}

	case IdentifierHeader:
		if config.HeaderName == "" {
			return Config{}, fmt.Errorf("ratelimit plugin: header_name must not be empty")
		}

	default:
		return Config{}, fmt.Errorf("ratelimit plugin: unknown identifier %q", config.Identifier)
	}

	return config, nil
}
