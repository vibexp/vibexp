package server

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/vibexp/vibexp/internal/authz"
)

// surfaceRegistryFile is where a new route or tool is classified.
const surfaceRegistryFile = "internal/authz/surface_registry.go"

// isTeamScopedPath reports whether a documented path names a team in its URL,
// either as the leading {team_id} segment or as /teams/{id}.
func isTeamScopedPath(path string) bool {
	const byTeamID, byTeam = "/api/v1/{team_id}", "/api/v1/teams/{id}"
	return path == byTeam || strings.HasPrefix(path, byTeam+"/") ||
		path == byTeamID || strings.HasPrefix(path, byTeamID+"/")
}

// TestEveryTeamScopedOperationIsClassified closes new endpoints by default: an
// operation nobody has classified as content or management fails here. The
// drift gate (openapi_drift_test.go) already ties the spec to the live router,
// so covering the spec covers the routes.
func TestEveryTeamScopedOperationIsClassified(t *testing.T) {
	teamScoped := make(map[string]struct{})
	for op := range collectSpecOps(t) {
		method, path, ok := strings.Cut(op, " ")
		require.True(t, ok, "malformed operation %q", op)
		if !isTeamScopedPath(path) {
			continue
		}
		teamScoped[op] = struct{}{}
		if _, classified := authz.OperationSurface(method, path); !classified {
			t.Errorf("team-scoped operation %q is not classified: add it to operationSurfaces in %s "+
				"as SurfaceContent or, only if it never returns what a team wrote, SurfaceManagement",
				op, surfaceRegistryFile)
		}
	}
	require.NotEmpty(t, teamScoped, "no team-scoped operations found in the spec")

	for _, op := range authz.RegisteredOperations() {
		if _, ok := teamScoped[op]; !ok {
			t.Errorf("%s classifies %q, which the spec does not have: remove or rename the entry",
				surfaceRegistryFile, op)
		}
	}
}

// TestEveryTeamScopedMCPToolIsClassified does the same for MCP tools, taking a
// team_id input as what makes a tool team-scoped.
func TestEveryTeamScopedMCPToolIsClassified(t *testing.T) {
	teamScoped := make(map[string]struct{})
	for _, tool := range listRegisteredMCPTools(t) {
		if !takesTeamID(t, tool) {
			continue
		}
		teamScoped[tool.Name] = struct{}{}
		if _, classified := authz.MCPToolSurface(tool.Name); !classified {
			t.Errorf("team-scoped MCP tool %q is not classified: add it to mcpToolSurfaces in %s "+
				"as SurfaceContent or, only if it never returns what a team wrote, SurfaceManagement",
				tool.Name, surfaceRegistryFile)
		}
	}
	require.NotEmpty(t, teamScoped, "no team-scoped MCP tools found")

	for _, tool := range authz.RegisteredMCPTools() {
		if _, ok := teamScoped[tool]; !ok {
			t.Errorf("%s classifies %q, which is not a registered tool with a team_id: remove the entry",
				surfaceRegistryFile, tool)
		}
	}
}

// TestContentRoutesAreNeverManagement pins the direction that matters for
// confidentiality: moving one of these areas to management would show a team's
// content to people who are not in the team.
func TestContentRoutesAreNeverManagement(t *testing.T) {
	contentAreas := []string{
		"agents", "artifacts", "attachments", "blueprints", "comments", "feed-items", "feeds",
		"knowledge-pulse", "memories", "metadata", "projects", "prompts", "relations", "search",
	}
	for _, area := range contentAreas {
		matched := 0
		for _, op := range authz.RegisteredOperations() {
			method, path, _ := strings.Cut(op, " ")
			prefix := "/api/v1/{team_id}/" + area
			if path != prefix && !strings.HasPrefix(path, prefix+"/") {
				continue
			}
			matched++
			surface, _ := authz.OperationSurface(method, path)
			assert.Equal(t, authz.SurfaceContent, surface, op)
		}
		assert.NotZero(t, matched, "no operation under %q: update this list", area)
	}
}

// TestReaderAllowlistGuardrails pins the default-deny reader allowlist (#1706):
// no mutating verb, no feeds/comments/versions/locks/shares/agents/analytics/
// settings/providers/freshness/GitHub route may ever be reader-allowed, and
// POST is limited to the three read-only POST operations.
func TestReaderAllowlistGuardrails(t *testing.T) {
	allowedReaderPOSTs := map[string]bool{
		"POST /api/v1/{team_id}/prompts/{slug}/render": true,
		"POST /api/v1/{team_id}/search":                true,
		"POST /api/v1/{team_id}/search/summary":        true,
	}
	forbiddenSubstrings := []string{
		"/agents", "/comments", "/feeds", "/feed-items", "/freshness",
		"/integrations", "/knowledge-pulse", "/settings", "/email-provider",
		"/embedding-providers", "/model-providers", "/versions", "/lock",
		"/share", "/stats", "-metrics", "/top-accessed-resources", "/migration",
	}

	readerAllowedCount := 0
	for _, op := range authz.RegisteredOperations() {
		method, path, _ := strings.Cut(op, " ")
		if !authz.OperationAllowsReader(method, path) {
			continue
		}
		readerAllowedCount++
		switch method {
		case "GET":
			// allowed if not in a forbidden area below
		case "POST":
			assert.True(t, allowedReaderPOSTs[op], "unexpected reader-allowed POST operation %q", op)
		default:
			t.Errorf("mutating method %q must never be reader-allowed (%q)", method, op)
		}
		for _, bad := range forbiddenSubstrings {
			assert.NotContains(t, path, bad, "operation %q must not be reader-allowed", op)
		}
	}
	assert.NotZero(t, readerAllowedCount)
}

// TestMCPReaderAllowlistGuardrails pins the default-deny MCP reader allowlist
// (#1710): no create/update/delete/upload/lock/link/post/reply/feed tool may
// ever be reader-allowed, and the allowlist matches the exact read-only MCP
// tool set.
func TestMCPReaderAllowlistGuardrails(t *testing.T) {
	forbiddenParts := []string{
		"_create_", "_update_", "_delete_", "_upload_",
		"_lock_", "_link_", "_post_", "_reply_", "_feed",
	}

	var readerAllowed []string
	for _, tool := range authz.RegisteredMCPTools() {
		if !authz.MCPToolAllowsReader(tool) {
			continue
		}
		readerAllowed = append(readerAllowed, tool)
		for _, bad := range forbiddenParts {
			assert.NotContains(t, tool, bad, "MCP tool %q must never be reader-allowed", tool)
		}
	}

	assert.ElementsMatch(t, []string{
		"vibexp_io_search",
		"vibexp_io_get_resource",
		"vibexp_io_list_resources",
		"vibexp_io_render_prompt",
		"vibexp_io_list_attachments",
		"vibexp_io_list_resource_metadata",
		"vibexp_io_list_projects",
		"vibexp_io_list_statuses",
		"vibexp_io_list_teams_and_projects",
	}, readerAllowed)
}

// listRegisteredMCPTools returns the tools a real client is offered.
func listRegisteredMCPTools(t *testing.T) []*mcp.Tool {
	t.Helper()
	var tools []*mcp.Tool
	for tool, err := range connectMCPTools(t, newServerWithNullLogger(t)).Tools(context.Background(), nil) {
		require.NoError(t, err)
		tools = append(tools, tool)
	}
	return tools
}

// takesTeamID reports whether the tool's input schema has a team_id property.
func takesTeamID(t *testing.T, tool *mcp.Tool) bool {
	t.Helper()
	raw, err := json.Marshal(tool.InputSchema)
	require.NoError(t, err)
	var schema struct {
		Properties map[string]json.RawMessage `json:"properties"`
	}
	require.NoError(t, json.Unmarshal(raw, &schema))
	_, ok := schema.Properties["team_id"]
	return ok
}
