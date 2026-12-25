package errors

import (
	"context"
	"errors"
	"net/http"
)

// StatusClientClosedRequest is recorded for a request whose client went away
// before the answer was ready (nginx's 499). Nobody receives it: it keeps such a
// request out of the 5xx count of the access log, the metrics and the traces.
const StatusClientClosedRequest = 499

// ClientClosedRequest is middleware that turns a 5xx into
// StatusClientClosedRequest when the client has closed the request (#1934). The
// cancelled context makes the work behind the request fail, so without this
// every abandoned page load counts as a server error.
//
// It must be mounted inside everything that records the status, and outside
// anything that puts a deadline on the request context: a timeout on our side
// stays a 5xx.
func ClientClosedRequest(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		next.ServeHTTP(&clientAwareWriter{ResponseWriter: w, ctx: r.Context()}, r)
	})
}

type clientAwareWriter struct {
	http.ResponseWriter
	ctx context.Context
}

func (w *clientAwareWriter) clientClosed() bool {
	return errors.Is(w.ctx.Err(), context.Canceled)
}

// WriteHeader implements http.ResponseWriter.
func (w *clientAwareWriter) WriteHeader(status int) {
	if status >= http.StatusInternalServerError && w.clientClosed() {
		status = StatusClientClosedRequest
	}
	w.ResponseWriter.WriteHeader(status)
}

// Unwrap lets http.ResponseController reach the underlying writer.
func (w *clientAwareWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

// Flush keeps http.Flusher available to streaming handlers.
func (w *clientAwareWriter) Flush() {
	if flusher, ok := w.ResponseWriter.(http.Flusher); ok {
		flusher.Flush()
	}
}

// clientClosed reports whether the client of the request w answers is gone. It
// looks at the writer because many handlers report an error without the request.
func clientClosed(w http.ResponseWriter) bool {
	for {
		if aware, ok := w.(*clientAwareWriter); ok {
			return aware.clientClosed()
		}
		wrapped, ok := w.(interface{ Unwrap() http.ResponseWriter })
		if !ok {
			return false
		}
		w = wrapped.Unwrap()
	}
}
