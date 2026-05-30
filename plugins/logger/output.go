package logger

import (
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"unicode"
)

const defaultLogDir = "./logs"

func (l *Logger) loggerForRoute(routeName string) (*slog.Logger, error) {
	if !l.config.WriteToFile {
		return l.logger, nil
	}

	l.mu.Lock()
	defer l.mu.Unlock()

	if l.logger != nil {
		return l.logger, nil
	}

	if routeName == "" {
		routeName = "unknown-route"
	}

	if err := os.MkdirAll(defaultLogDir, 0755); err != nil {
		return nil, fmt.Errorf("logger plugin: create log directory: %w", err)
	}

	filePath := filepath.Join(defaultLogDir, safeFileName(routeName)+".log")

	file, err := os.OpenFile(filePath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0644)
	if err != nil {
		return nil, fmt.Errorf("logger plugin: open log file: %w", err)
	}

	l.file = file
	l.routeName = routeName
	l.logger = newSlogLogger(file, l.config.Format, l.level)

	return l.logger, nil
}

func (l *Logger) Close() error {
	l.mu.Lock()
	defer l.mu.Unlock()

	if l.file == nil {
		return nil
	}

	err := l.file.Close()
	l.file = nil
	l.logger = nil
	l.routeName = ""

	return err
}

func newSlogLogger(writer io.Writer, format string, level slog.Level) *slog.Logger {
	options := &slog.HandlerOptions{
		Level: level,
	}

	switch format {
	case FormatText:
		return slog.New(slog.NewTextHandler(writer, options))
	default:
		return slog.New(slog.NewJSONHandler(writer, options))
	}
}

func safeFileName(value string) string {
	value = strings.TrimSpace(value)

	var builder strings.Builder

	for _, r := range value {
		switch {
		case unicode.IsLetter(r), unicode.IsDigit(r):
			builder.WriteRune(r)
		case r == '-', r == '_', r == '.':
			builder.WriteRune(r)
		default:
			builder.WriteRune('_')
		}
	}

	result := strings.Trim(builder.String(), "._-")
	if result == "" {
		return "route"
	}

	return result
}
