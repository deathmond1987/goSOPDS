package converter

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"time"

	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
)

func newZapLogger(l *slog.Logger) *zap.Logger {
	return zap.New(&slogCore{l: l}, zap.ErrorOutput(zapcore.AddSync(io.Discard)))
}

type slogCore struct {
	l *slog.Logger
}

func (c *slogCore) Enabled(zapcore.Level) bool { return true }

func (c *slogCore) With(fs []zapcore.Field) zapcore.Core {
	args := fieldsToArgs(fs)
	if len(args) == 0 {
		return c
	}
	return &slogCore{l: c.l.With(args...)}
}

func (c *slogCore) Check(ent zapcore.Entry, ce *zapcore.CheckedEntry) *zapcore.CheckedEntry {
	return ce.AddCore(ent, c)
}

func (c *slogCore) Write(ent zapcore.Entry, fs []zapcore.Field) error {
	args := fieldsToArgs(fs)
	if ent.Stack != "" {
		args = append(args, slog.String("stack", ent.Stack))
	}
	c.l.Log(context.Background(), slogLevel(ent.Level), ent.Message, args...)
	return nil
}

func (c *slogCore) Sync() error { return nil }

func slogLevel(l zapcore.Level) slog.Level {
	switch {
	case l < zapcore.InfoLevel:
		return slog.LevelDebug
	case l < zapcore.WarnLevel:
		return slog.LevelInfo
	case l < zapcore.ErrorLevel:
		return slog.LevelWarn
	default:
		return slog.LevelError
	}
}

func fieldsToArgs(fs []zapcore.Field) []any {
	args := make([]any, 0, len(fs))
	for _, f := range fs {
		switch f.Type {
		case zapcore.StringType:
			args = append(args, slog.String(f.Key, f.String))
		case zapcore.BoolType:
			args = append(args, slog.Bool(f.Key, f.Integer != 0))
		case zapcore.Int64Type, zapcore.Int32Type, zapcore.Int16Type, zapcore.Int8Type:
			args = append(args, slog.Int64(f.Key, f.Integer))
		case zapcore.Uint64Type, zapcore.Uint32Type, zapcore.Uint16Type, zapcore.Uint8Type:
			args = append(args, slog.Uint64(f.Key, uint64(f.Integer)))
		case zapcore.Float64Type, zapcore.Float32Type:
			if v, ok := f.Interface.(float64); ok {
				args = append(args, slog.Float64(f.Key, v))
			}
		case zapcore.DurationType:
			args = append(args, slog.Duration(f.Key, time.Duration(f.Integer)))
		case zapcore.ErrorType:
			if err, ok := f.Interface.(error); ok {
				args = append(args, slog.String(f.Key, err.Error()))
			}
		default:
			args = append(args, slog.String(f.Key, fmt.Sprint(f.Interface)))
		}
	}
	return args
}
