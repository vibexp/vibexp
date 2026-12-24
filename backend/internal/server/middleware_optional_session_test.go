package server

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestOptionalSessionMiddleware_OnlyABrowserSessionCounts(t *testing.T) {
	f := newAllowlistFixture(t, allowlistGuest())
	for name, tc := range map[string]struct {
		decorate func(*http.Request)
		want     string
	}{
		"session":   {func(r *http.Request) { r.AddCookie(f.sessionCookie(t)) }, allowlistUserID},
		"API key":   {func(r *http.Request) { r.Header.Set("Authorization", "Bearer "+allowlistAPIToken) }, ""},
		"anonymous": {func(*http.Request) {}, ""},
	} {
		t.Run(name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, "/", nil)
			tc.decorate(req)
			var got string
			called := false
			next := http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
				called = true
				got = f.srv.getUserIDFromContext(r)
			})
			f.srv.optionalSessionMiddleware(next).ServeHTTP(httptest.NewRecorder(), req)
			assert.True(t, called)
			assert.Equal(t, tc.want, got)
		})
	}
}
