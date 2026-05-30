package auth

import (
	"fmt"
	"strings"

	"diplo/internal/pluginconfig"
)

const (
	TypeJWT    = "jwt"
	TypeAPIKey = "api_key"
)

const (
	AlgorithmHS256 = "HS256"
	AlgorithmHS384 = "HS384"
	AlgorithmHS512 = "HS512"
)

type Config struct {
	Type      string
	Algorithm string
	Header    string
	Scheme    string
	Secret    string
	Keys      []string
}

func parseConfig(cfg map[string]any) (Config, error) {
	config := Config{
		Type:      TypeJWT,
		Algorithm: AlgorithmHS256,
		Header:    "Authorization",
		Scheme:    "Bearer",
	}

	var err error

	config.Type, err = pluginconfig.String(cfg, "type", config.Type)
	if err != nil {
		return Config{}, fmt.Errorf("auth plugin: %w", err)
	}
	config.Type = strings.ToLower(config.Type)

	config.Algorithm, err = pluginconfig.String(cfg, "algorithm", config.Algorithm)
	if err != nil {
		return Config{}, fmt.Errorf("auth plugin: %w", err)
	}
	config.Algorithm = strings.ToUpper(config.Algorithm)

	config.Header, err = pluginconfig.String(cfg, "header", config.Header)
	if err != nil {
		return Config{}, fmt.Errorf("auth plugin: %w", err)
	}

	config.Scheme, err = pluginconfig.String(cfg, "scheme", config.Scheme)
	if err != nil {
		return Config{}, fmt.Errorf("auth plugin: %w", err)
	}

	config.Secret, err = pluginconfig.String(cfg, "secret", config.Secret)
	if err != nil {
		return Config{}, fmt.Errorf("auth plugin: %w", err)
	}

	config.Keys, err = pluginconfig.StringSlice(cfg, "keys", config.Keys)
	if err != nil {
		return Config{}, fmt.Errorf("auth plugin: %w", err)
	}

	switch config.Type {
	case TypeJWT:
		if config.Secret == "" {
			return Config{}, fmt.Errorf("auth plugin: secret is required for jwt type")
		}

		switch config.Algorithm {
		case AlgorithmHS256, AlgorithmHS384, AlgorithmHS512:
		default:
			return Config{}, fmt.Errorf("auth plugin: unsupported algorithm %q", config.Algorithm)
		}

	case TypeAPIKey:
		if len(config.Keys) == 0 {
			return Config{}, fmt.Errorf("auth plugin: keys must not be empty for api_key type")
		}

	default:
		return Config{}, fmt.Errorf("auth plugin: unsupported type %q", config.Type)
	}

	if config.Header == "" {
		return Config{}, fmt.Errorf("auth plugin: header must not be empty")
	}

	return config, nil
}
