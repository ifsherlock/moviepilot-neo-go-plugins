// Package logger routes the embedded core's diagnostics through the plugin process.
package logger

import (
	"context"
	"fmt"
	"log/slog"
)

func Debug(msg string, args ...any) {
	if slog.Default().Enabled(context.Background(), slog.LevelDebug) {
		slog.Debug(fmt.Sprintf(msg, args...))
	}
}
func Info(msg string, args ...any)  { slog.Info(fmt.Sprintf(msg, args...)) }
func Warn(msg string, args ...any)  { slog.Warn(fmt.Sprintf(msg, args...)) }
func Error(msg string, args ...any) { slog.Error(fmt.Sprintf(msg, args...)) }
