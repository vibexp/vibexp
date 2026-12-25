package logging

import (
	"context"
	"errors"
	"log/slog"
	"strings"
)

// errorAttr is the attribute key errors are logged under.
const errorAttr = "error"

// cancelledHandler lowers an ERROR entry to WARN when its "error" attribute is a
// cancelled context (#1934). That is what a request the client has closed looks
// like to the code behind it, and handlers log every failure of theirs as ERROR.
// The entry is kept, so cancelled work outside a request stays visible too. An
// exceeded deadline is not touched.
type cancelledHandler struct {
	slog.Handler
	cancelled bool
}

func (h cancelledHandler) Handle(ctx context.Context, record slog.Record) error {
	if record.Level != slog.LevelError {
		return h.Handler.Handle(ctx, record)
	}
	cancelled := h.cancelled
	record.Attrs(func(a slog.Attr) bool {
		cancelled = cancelled || isCancelled(a)
		return !cancelled
	})
	if cancelled {
		record.Level = slog.LevelWarn
		if !h.Enabled(ctx, record.Level) {
			return nil
		}
	}
	return h.Handler.Handle(ctx, record)
}

func (h cancelledHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	cancelled := h.cancelled
	for _, a := range attrs {
		cancelled = cancelled || isCancelled(a)
	}
	return cancelledHandler{Handler: h.Handler.WithAttrs(attrs), cancelled: cancelled}
}

func (h cancelledHandler) WithGroup(name string) slog.Handler {
	return cancelledHandler{Handler: h.Handler.WithGroup(name), cancelled: h.cancelled}
}

// isCancelled recognises the error itself and, because most handlers log
// fmt.Sprintf("%+v", err), its text.
func isCancelled(a slog.Attr) bool {
	if a.Key != errorAttr {
		return false
	}
	if err, ok := a.Value.Any().(error); ok {
		return errors.Is(err, context.Canceled)
	}
	return a.Value.Kind() == slog.KindString && strings.Contains(a.Value.String(), context.Canceled.Error())
}
