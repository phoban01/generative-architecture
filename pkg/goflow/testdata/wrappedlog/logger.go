// Package wrappedlog stands in for a project's logger wrapper, such as
// cluster-api-provider-aws's pkg/logger: a type with logging methods and a
// FromContext constructor. A project declares it under logging.
package wrappedlog

import "context"

// Logger wraps a logger.
type Logger struct{}

// FromContext returns the logger of the context.
func FromContext(ctx context.Context) *Logger { return &Logger{} }

// Info logs a message.
func (l *Logger) Info(msg string, kv ...any) {}

// Error logs an error.
func (l *Logger) Error(err error, msg string, kv ...any) {}

// WithValues returns a logger with more values.
func (l *Logger) WithValues(kv ...any) *Logger { return l }
