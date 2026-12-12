package logging

import (
	"io"
	"log/slog"
	"os"
	"strings"
)

// Setup builds the process logger. The level comes from the log_level key
// in config/app.toml and can be overridden with HARBOR_LOG_LEVEL.
func Setup(level string, w io.Writer) *slog.Logger {
	if env := os.Getenv("HARBOR_LOG_LEVEL"); env != "" {
		level = env
	}
	opts := &slog.HandlerOptions{Level: ParseLevel(level)}
	logger := slog.New(slog.NewJSONHandler(w, opts))
	slog.SetDefault(logger)
	return logger
}

// ParseLevel maps a level name to a slog level, defaulting to info.
func ParseLevel(name string) slog.Level {
	switch strings.ToLower(name) {
	case "debug":
		return slog.LevelDebug
	case "warn", "warning":
		return slog.LevelWarn
	case "error":
		return slog.LevelError
	default:
		return slog.LevelInfo
	}
}
