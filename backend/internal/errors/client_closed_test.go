package errors

import (
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"

	"github.com/go-chi/chi/v5/middleware"
	"github.com/stretchr/testify/assert"

	"github.com/vibexp/vibexp/internal/contextkeys"
	"github.com/vibexp/vibexp/internal/logging/logtest"
)

func TestClientClosedRequest(t *testing.T) {
	live := context.Background()
	closed, cancel := context.WithCancel(live)
	cancel()
	late, cancelLate := context.WithDeadline(live, time.Now().Add(-time.Second))
	defer cancelLate()

	cases := []struct {
		name   string
		ctx    context.Context
		status int
		want   int
	}{
		{"closed: a server error is not one", closed, http.StatusInternalServerError, StatusClientClosedRequest},
		{"closed: 503 too", closed, http.StatusServiceUnavailable, StatusClientClosedRequest},
		{"closed: other answers are kept", closed, http.StatusNotFound, http.StatusNotFound},
		{"our own timeout stays an error", late, http.StatusInternalServerError, http.StatusInternalServerError},
		{"live: a server error stays one", live, http.StatusInternalServerError, http.StatusInternalServerError},
	}
	for _, tc := range cases {
		for _, withRequest := range []bool{true, false} {
			t.Run(tc.name, func(t *testing.T) {
				logger, logs := logtest.New()
				previous := slog.Default()
				slog.SetDefault(logger)
				defer slog.SetDefault(previous)

				h := ClientClosedRequest(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					// Other middleware wraps the writer again.
					w = middleware.NewWrapResponseWriter(w, 1)
					if !withRequest { // what writeErrorResponse does for handlers that pass none
						r = &http.Request{URL: &url.URL{Path: "/unknown"}}
					}
					WriteJSONError(w, r, NewAPIError("X", "X", "x", tc.status))
				}))
				ctx := context.WithValue(tc.ctx, contextkeys.Logger, logger)
				rec := httptest.NewRecorder()
				h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/x", nil).WithContext(ctx))

				assert.Equal(t, tc.want, rec.Code)
				isError := logs.LastEntry().Level == slog.LevelError
				assert.Equal(t, tc.want >= http.StatusInternalServerError, isError)
			})
		}
	}
}

func TestClientClosedRequest_StillStreams(t *testing.T) {
	rec := httptest.NewRecorder()
	ClientClosedRequest(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, direct := w.(http.Flusher)
		assert.True(t, direct)
		assert.NoError(t, http.NewResponseController(w).Flush())
	})).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/x", nil))
	assert.True(t, rec.Flushed)
}
