package logger

import (
	"fmt"
	"log/slog"
	"strings"

	"diplo/internal/pluginconfig"
)

const (
	FormatJSON = "json"
	FormatText = "text"

	LevelDebug = "debug"
	LevelInfo  = "info"
	LevelWarn  = "warn"
	LevelError = "error"
)

type Config struct {
	Format                  string
	Level                   string
	WriteToFile             bool
	LogRequestBody          bool
	LogResponseBody         bool
	BodySizeLimit           int
	AllowedBodyContentTypes []string
}

func parseConfig(cfg map[string]any) (Config, error) {
	config := Config{
		Format:          FormatJSON,
		Level:           LevelInfo,
		WriteToFile:     true,
		LogRequestBody:  false,
		LogResponseBody: false,
		BodySizeLimit:   0,
		AllowedBodyContentTypes: []string{
			"application/json",
			"text/plain",
			"text/html",
			"application/xml",
			"text/xml",
			"application/x-www-form-urlencoded",
		},
	}

	var err error

	config.Format, err = pluginconfig.String(cfg, "format", config.Format)
	if err != nil {
		return Config{}, fmt.Errorf("logger plugin: %w", err)
	}
	config.Format = strings.ToLower(config.Format)

	config.Level, err = pluginconfig.String(cfg, "level", config.Level)
	if err != nil {
		return Config{}, fmt.Errorf("logger plugin: %w", err)
	}
	config.Level = strings.ToLower(config.Level)

	config.WriteToFile, err = pluginconfig.Bool(cfg, "write_to_file", config.WriteToFile)
	if err != nil {
		return Config{}, fmt.Errorf("logger plugin: %w", err)
	}

	config.LogRequestBody, err = pluginconfig.Bool(cfg, "log_request_body", config.LogRequestBody)
	if err != nil {
		return Config{}, fmt.Errorf("logger plugin: %w", err)
	}

	config.LogResponseBody, err = pluginconfig.Bool(cfg, "log_response_body", config.LogResponseBody)
	if err != nil {
		return Config{}, fmt.Errorf("logger plugin: %w", err)
	}

	config.BodySizeLimit, err = pluginconfig.Int(cfg, "body_size_limit", config.BodySizeLimit)
	if err != nil {
		return Config{}, fmt.Errorf("logger plugin: %w", err)
	}

	config.AllowedBodyContentTypes, err = pluginconfig.StringSlice(
		cfg,
		"allowed_body_content_types",
		config.AllowedBodyContentTypes,
	)
	if err != nil {
		return Config{}, fmt.Errorf("logger plugin: %w", err)
	}

	if config.Format != FormatJSON && config.Format != FormatText {
		return Config{}, fmt.Errorf("logger plugin: unsupported format %q", config.Format)
	}

	if _, err := parseLevel(config.Level); err != nil {
		return Config{}, err
	}

	if config.BodySizeLimit < 0 {
		return Config{}, fmt.Errorf("logger plugin: body_size_limit must not be negative")
	}

	if (config.LogRequestBody || config.LogResponseBody) && config.BodySizeLimit == 0 {
		return Config{}, fmt.Errorf("logger plugin: body_size_limit must be greater than 0 when body logging is enabled")
	}

	return config, nil
}

func parseLevel(level string) (slog.Level, error) {
	switch level {
	case LevelDebug:
		return slog.LevelDebug, nil

	case LevelInfo:
		return slog.LevelInfo, nil

	case LevelWarn:
		return slog.LevelWarn, nil

	case LevelError:
		return slog.LevelError, nil

	default:
		return slog.LevelInfo, fmt.Errorf("logger plugin: unsupported level %q", level)
	}
}
