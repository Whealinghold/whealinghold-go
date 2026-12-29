package metrics

import (
	"context"
	"log/slog"
)

// CountLogs wraps inner so every WARN and ERROR record bumps s.LogWarn or s.LogError.
// A record the inner handler would drop is still counted, so the figure does not
// depend on -log-level.
func CountLogs(inner slog.Handler, s *Set) slog.Handler { return &countHandler{inner: inner, s: s} }

type countHandler struct {
	inner slog.Handler
	s     *Set
}

func (h *countHandler) Enabled(ctx context.Context, l slog.Level) bool {
	return l >= slog.LevelWarn || h.inner.Enabled(ctx, l)
}

func (h *countHandler) Handle(ctx context.Context, r slog.Record) error {
	switch {
	case r.Level >= slog.LevelError:
		h.s.LogError.Add(1)
	case r.Level >= slog.LevelWarn:
		h.s.LogWarn.Add(1)
	}
	if h.inner.Enabled(ctx, r.Level) {
		return h.inner.Handle(ctx, r)
	}
	return nil
}

func (h *countHandler) WithAttrs(a []slog.Attr) slog.Handler {
	return &countHandler{inner: h.inner.WithAttrs(a), s: h.s}
}

func (h *countHandler) WithGroup(n string) slog.Handler {
	return &countHandler{inner: h.inner.WithGroup(n), s: h.s}
}
