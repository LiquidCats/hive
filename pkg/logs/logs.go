package logs

import (
	"io"
	"log/slog"

	"github.com/LiquidCats/libraries/logger"
)

// New returns a JSON logger that writes errors with their stack trace.
func New(w io.Writer, level slog.Level, addSource bool) logger.Logger {
	opts := []logger.Opt{logger.WithTimestamp(), logger.WithStack()}
	if addSource {
		opts = append(opts, logger.WithCaller())
	}

	return logger.FromSlog(slog.New(slog.NewJSONHandler(w, &slog.HandlerOptions{
		AddSource:   addSource,
		Level:       level,
		ReplaceAttr: nil,
	})), opts...)
}
