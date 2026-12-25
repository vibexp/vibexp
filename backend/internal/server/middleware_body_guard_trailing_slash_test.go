package server

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/vibexp/vibexp/internal/config"
)

// The router serves /x/ as /x (#800), so a body guard that compared the raw path
// would let the trailing-slash form of a guarded operation through (#1834).

func TestAdminBodyGuard_ClaimsTheTrailingSlashFormOfEveryPath(t *testing.T) {
	for _, g := range adminGuardedBodies {
		pattern := g.path.String()
		path := strings.NewReplacer("^", "", "$", "", "[^/]+", "some-id").Replace(pattern)
		for _, form := range []string{path, path + "/"} {
			t.Run(g.method+" "+form, func(t *testing.T) {
				got, ok := guardedBodyFor(httptest.NewRequest(g.method, form, nil))
				require.True(t, ok)
				assert.Equal(t, pattern, got.path.String())
			})
		}
	}
}

// No service is wired, so a request the guard lets through panics.
func TestBodyGuards_RefuseBadBodiesOnTheTrailingSlashForm(t *testing.T) {
	admin := mountAdminStrictRouter(newAdminTestServer(&config.Config{}, &adminMockContainer{}))
	search := createTestTeamSettingsServer(nil)
	summary := createTestTeamAISummarySettingsServer(nil)
	const summaryPath = "/api/v1/" + testTeamSettingsTeamID + "/settings/ai-summary"

	cases := []struct {
		name    string
		handler http.Handler
		method  string
		path    string
		body    string
		want    string
	}{
		{"admin: unknown field", admin, http.MethodPatch,
			"/api/v1/admin/users/" + testTeamSettingsUserID, `{"email":"x@example.com"}`, "email"},
		{"admin: missing field", admin, http.MethodPut,
			"/api/v1/admin/settings/audit-log", `{}`, "Missing required field(s)"},
		{"admin: null field", admin, http.MethodPut,
			"/api/v1/admin/settings/auth/policy", `{"allow_signup":null}`, "field(s)"},
		{"team search: unknown field", search, http.MethodPut,
			teamSettingsPath, strings.Replace(validUpdateBody, "{", `{"rank_candidate_cap":5,`, 1), "rank_candidate_cap"},
		{"team search: missing field", search, http.MethodPut,
			teamSettingsPath, `{"rank_weight_relevance":1}`, "rank_weight_created"},
		{"team AI summary: missing field", summary, http.MethodPut,
			summaryPath, `{"top_n":5}`, "enabled"},
	}
	for _, tc := range cases {
		for _, path := range []string{tc.path, tc.path + "/"} {
			t.Run(tc.name+" "+path, func(t *testing.T) {
				w := httptest.NewRecorder()
				require.NotPanics(t, func() {
					tc.handler.ServeHTTP(w, makeTeamSettingsRequest(tc.method, path, tc.body))
				}, "the request reached the handler")
				assert.Equal(t, http.StatusBadRequest, w.Code, w.Body.String())
				assert.Contains(t, w.Body.String(), tc.want)
			})
		}
	}
}
