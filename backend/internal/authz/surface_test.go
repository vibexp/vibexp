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

// TestRegistriesHoldOnlyKnownSurfaces catches an entry whose value is neither
// surface, which a string type allows.
func TestRegistriesHoldOnlyKnownSurfaces(t *testing.T) {
	known := []Surface{SurfaceContent, SurfaceManagement}
	for op, surface := range operationSurfaces {
		assert.Contains(t, known, surface, op)
	}
	for tool, surface := range mcpToolSurfaces {
		assert.Contains(t, known, surface, tool)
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
