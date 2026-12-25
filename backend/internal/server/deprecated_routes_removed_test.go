package server

import (
	"log/slog"
	"net/http"
	"testing"

	"github.com/go-chi/chi/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/vibexp/vibexp/internal/config"
)

// The team invitation operations, the writes of a team's own embedding provider
// and copying a provider between teams were deprecated by organizations and are
// gone (#1775). It asserts on the route table: on an authenticated prefix, a
// response status cannot tell a removed route from a refused one.
func TestDeprecatedTeamRoutes_Removed(t *testing.T) {
	srv := New("8080", nil, "test-api-key", &config.Config{}, slog.New(slog.DiscardHandler))
	const team, id = "/api/v1/550e8400-e29b-41d4-a716-446655440000", "/650e8400-e29b-41d4-a716-446655440001"
	matches := func(method, path string) bool {
		return srv.router.Match(chi.NewRouteContext(), method, path)
	}

	type route struct{ method, path string }
	const invitations = "/api/v1/teams/550e8400-e29b-41d4-a716-446655440000/invitations"
	removed := []route{
		{http.MethodPost, invitations}, {http.MethodGet, invitations}, {http.MethodDelete, invitations + id},
		{http.MethodPost, team + "/settings/embedding-providers/copy"},
		{http.MethodPost, team + "/settings/model-providers/copy"},
	}
	for _, mount := range []string{team + "/embedding-providers", team + "/settings/embedding-providers"} {
		removed = append(removed,
			route{http.MethodPost, mount}, route{http.MethodPost, mount + "/validate"},
			route{http.MethodPut, mount + id}, route{http.MethodDelete, mount + id})
		require.True(t, matches(http.MethodGet, mount), "reading a team's provider stays")
		require.True(t, matches(http.MethodGet, mount+id), "reading a team's provider stays")
	}
	require.Len(t, removed, 13)
	require.True(t, matches(http.MethodPost, team+"/settings/types/copy"), "copying custom types stays")

	for _, r := range removed {
		assert.False(t, matches(r.method, r.path), "%s %s is still registered", r.method, r.path)
	}
}
