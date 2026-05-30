package logger

import (
	"errors"
	"log/slog"
	"net/http"
	"os"
	"sync"
	"time"

	"diplo/internal/httphelper"
	"diplo/internal/plugin"
)

const Name = "logger"

type Logger struct {
	config Config
	level  slog.Level

	mu        sync.Mutex
	logger    *slog.Logger
	file      *os.File
	routeName string
}

func New(cfg map[string]any) (plugin.Plugin, error) {
	config, err := parseConfig(cfg)
	if err != nil {
		return nil, err
	}

	level, err := parseLevel(config.Level)
	if err != nil {
		return nil, err
	}

	l := &Logger{
		config: config,
		level:  level,
	}

	if !config.WriteToFile {
		l.logger = newSlogLogger(os.Stdout, config.Format, level)
	}

	return l, nil
}

func (l *Logger) Name() string {
	return Name
}

func (l *Logger) RequiresResponseBuffer() bool {
	return l.config.LogResponseBody
}

func (l *Logger) Handle(ctx *plugin.Context, next plugin.NextFunc) error {
	start := time.Now()

	requestBody := ""

	if l.shouldLogRequestBody(ctx.Request) {
		body, err := readRequestBodyPreview(ctx.Request, l.config.BodySizeLimit)
		if err == nil {
			requestBody = body
		}
	}

	err := next(ctx)

	duration := time.Since(start)

	level := slog.LevelInfo
	statusCode := ctx.Response.Status()

	if err != nil && !errors.Is(err, plugin.ErrAbort) {
		level = slog.LevelError
		statusCode = http.StatusInternalServerError
	}

	responseBodyBytes := ctx.Response.BodyBytes()

	attrs := []any{
		"route", ctx.Route.Name,
		"target", ctx.Route.Target,
		"method", ctx.Request.Method,
		"path", ctx.Request.URL.Path,
		"status", statusCode,
		"duration_ms", duration.Milliseconds(),
		"client_ip", httphelper.ClientIP(ctx.Request, false),
		"user_agent", ctx.Request.UserAgent(),
		"response_size_bytes", ctx.Response.BodySize(),
	}

	if requestBody != "" {
		attrs = append(attrs, "request_body", requestBody)
	}

	if l.shouldLogResponseBody(ctx.Response.Header()) {
		responseBody := bodyPreview(responseBodyBytes, l.config.BodySizeLimit)
		if responseBody != "" {
			attrs = append(attrs, "response_body", responseBody)
		}
	}

	if grpcService, ok := ctx.Get("grpc_service"); ok {
		attrs = append(attrs, "grpc_service", grpcService)
	}

	if grpcMethod, ok := ctx.Get("grpc_method"); ok {
		attrs = append(attrs, "grpc_method", grpcMethod)
	}

	if err != nil && !errors.Is(err, plugin.ErrAbort) {
		attrs = append(attrs, "error", err.Error())
	}

	accessLogger, loggerErr := l.loggerForRoute(ctx.Route.Name)
	if loggerErr != nil {
		slog.Default().Error("logger plugin failed", "error", loggerErr)
		return err
	}

	accessLogger.Log(ctx.Request.Context(), level, "request completed", attrs...)

	return err
}
