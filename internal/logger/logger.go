// Package logger configures structured application logging using the standard log/slog package.
package logger

import (
	"errors"
	"fmt"
	"io"
	"log/slog"
	"strings"
)

// ErrInvalidLevel is returned when an unsupported log level name is provided.
var ErrInvalidLevel = errors.New("invalid log level")

// New creates a structured JSON *slog.Logger writing to out with the given minimum level.
// Supported level names are "debug", "info", "warn", and "error" (case-insensitive).
// An empty level defaults to "info". If out is nil, io.Discard is used.
func New(level string, out io.Writer) (*slog.Logger, error) {
	if out == nil {
		out = io.Discard
	}

	lvl, err := parseLevel(level)
	if err != nil {
		return nil, err
	}

	handler := slog.NewJSONHandler(out, &slog.HandlerOptions{
		Level: lvl,
	})

	return slog.New(handler), nil
}

func parseLevel(level string) (slog.Level, error) {
	switch strings.ToLower(strings.TrimSpace(level)) {

	case "", "info":
		return slog.LevelInfo, nil

	case "debug":
		return slog.LevelDebug, nil

	case "warn", "warning":
		return slog.LevelWarn, nil

	case "error":
		return slog.LevelError, nil

	default:
		return 0, fmt.Errorf("%w: %q", ErrInvalidLevel, level)
	}
}
