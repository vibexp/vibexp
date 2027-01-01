package authz

import (
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestOperationSurface(t *testing.T) {
	tests := []struct {
		name, method, path string
		want               Surface
		wantOK             bool
	}{
		{"content", "GET", "/api/v1/{team_id}/prompts/{slug}", SurfaceContent, true},
		{"management", "PUT", "/api/v1/teams/{id}", SurfaceManagement, true},
		{"unknown path", "GET", "/api/v1/{team_id}/not-a-route", "", false},
		{"unknown method on a known path", "PATCH", "/api/v1/teams/{id}", "", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, ok := OperationSurface(tt.method, tt.path)
			assert.Equal(t, tt.want, got)
			assert.Equal(t, tt.wantOK, ok)
		})
	}
}

func TestMCPToolSurface(t *testing.T) {
	got, ok := MCPToolSurface("vibexp_io_search")
	assert.True(t, ok)
	assert.Equal(t, SurfaceContent, got)

	got, ok = MCPToolSurface("vibexp_io_list_statuses")
	assert.True(t, ok)
	assert.Equal(t, SurfaceManagement, got)

	_, ok = MCPToolSurface("vibexp_io_not_a_tool")
	assert.False(t, ok, "an unregistered tool must not resolve to a surface")
}

func TestMCPToolAccessAndReaderAllowlist(t *testing.T) {
	tests := []struct {
		name   string
		tool   string
		want   OperationPolicy
		wantOK bool
	}{
		{"reader-allowed content tool", "vibexp_io_search", OperationPolicy{Surface: SurfaceContent, ReaderAllowed: true}, true},
		{"reader-allowed get resource", "vibexp_io_get_resource", OperationPolicy{Surface: SurfaceContent, ReaderAllowed: true}, true},
		{"reader-allowed management tool", "vibexp_io_list_statuses", OperationPolicy{Surface: SurfaceManagement, ReaderAllowed: true}, true},
		{"write tool denied to readers", "vibexp_io_create_artifact", OperationPolicy{Surface: SurfaceContent, ReaderAllowed: false}, true},
		{"feed tool denied to readers", "vibexp_io_list_feeds", OperationPolicy{Surface: SurfaceContent, ReaderAllowed: false}, true},
		{"link tool denied to readers", "vibexp_io_link_resources", OperationPolicy{Surface: SurfaceContent, ReaderAllowed: false}, true},
		{"unknown tool default-denied", "vibexp_io_not_a_tool", OperationPolicy{}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, ok := MCPToolAccess(tt.tool)
			assert.Equal(t, tt.want, got)
			assert.Equal(t, tt.wantOK, ok)
			assert.Equal(t, tt.wantOK && tt.want.ReaderAllowed, MCPToolAllowsReader(tt.tool))
		})
	}
}

func TestOperationAccessAndReaderAllowlist(t *testing.T) {
	tests := []struct {
		name, method, path string
		want               OperationPolicy
		wantOK             bool
	}{
		{
			"reader-allowed content GET",
			"GET", "/api/v1/{team_id}/prompts/{slug}",
			OperationPolicy{Surface: SurfaceContent, ReaderAllowed: true}, true,
		},
		{
			"reader-allowed content POST render",
			"POST", "/api/v1/{team_id}/prompts/{slug}/render",
			OperationPolicy{Surface: SurfaceContent, ReaderAllowed: true}, true,
		},
		{
			"reader-allowed content POST search",
			"POST", "/api/v1/{team_id}/search",
			OperationPolicy{Surface: SurfaceContent, ReaderAllowed: true}, true,
		},
		{
			"reader-allowed management GET team",
			"GET", "/api/v1/teams/{id}",
			OperationPolicy{Surface: SurfaceManagement, ReaderAllowed: true}, true,
		},
		{
			"reader-allowed management GET statuses",
			"GET", "/api/v1/{team_id}/statuses",
			OperationPolicy{Surface: SurfaceManagement, ReaderAllowed: true}, true,
		},
		{
			"non-reader management write",
			"PUT", "/api/v1/teams/{id}",
			OperationPolicy{Surface: SurfaceManagement, ReaderAllowed: false}, true,
		},
		{
			"non-reader content read (feeds)",
			"GET", "/api/v1/{team_id}/feeds",
			OperationPolicy{Surface: SurfaceContent, ReaderAllowed: false}, true,
		},
		{
			"non-reader content read (versions)",
			"GET", "/api/v1/{team_id}/prompts/{slug}/versions",
			OperationPolicy{Surface: SurfaceContent, ReaderAllowed: false}, true,
		},
		{
			"unknown path",
			"GET", "/api/v1/{team_id}/not-a-route",
			OperationPolicy{}, false,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, ok := OperationAccess(tt.method, tt.path)
			assert.Equal(t, tt.want, got)
			assert.Equal(t, tt.wantOK, ok)
			assert.Equal(t, tt.wantOK && tt.want.ReaderAllowed, OperationAllowsReader(tt.method, tt.path))
		})
	}
}

// TestRegistriesHoldOnlyKnownSurfaces catches an entry whose value is neither
// surface, which a string type allows.
func TestRegistriesHoldOnlyKnownSurfaces(t *testing.T) {
	known := []Surface{SurfaceContent, SurfaceManagement}
	for op, policy := range operationSurfaces {
		assert.Contains(t, known, policy.Surface, op)
	}
	for tool, policy := range mcpToolSurfaces {
		assert.Contains(t, known, policy.Surface, tool)
	}
}

// TestRegisteredListsMatchTheLookups pins that the lists the gates iterate name
// exactly what the lookups answer for, in a stable order.
func TestRegisteredListsMatchTheLookups(t *testing.T) {
	operations := RegisteredOperations()
	assert.Len(t, operations, len(operationSurfaces))
	assert.True(t, slices.IsSorted(operations))
	for _, op := range operations {
		method, path, _ := strings.Cut(op, " ")
		_, ok := OperationSurface(method, path)
		assert.True(t, ok, op)
	}

	tools := RegisteredMCPTools()
	assert.Len(t, tools, len(mcpToolSurfaces))
	assert.True(t, slices.IsSorted(tools))
	for _, tool := range tools {
		_, ok := MCPToolSurface(tool)
		assert.True(t, ok, tool)
	}
}
