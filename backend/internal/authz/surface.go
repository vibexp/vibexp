package authz

import (
	"maps"
	"slices"
)

// Surface says what a team-scoped route or MCP tool exposes. Access levels
// other than team membership are admitted per surface: an organization admin who
// is not a member of a team gets its management surface and never its content
// (epic #1725).
//
// The classification grants nothing by itself. A team member reaches both
// surfaces, and the permission matrix still decides what they may do there.
type Surface string

const (
	// SurfaceContent is everything a team writes, and everything derived from
	// it: resources, projects, feeds, comments, relations, agents, search, and
	// the analytics that name or count them.
	//
	// It is also the answer when in doubt. Wrongly calling a route content
	// refuses someone a page; wrongly calling it management shows a team's
	// content to a person who is not in the team.
	SurfaceContent Surface = "content"

	// SurfaceManagement is the team itself and its configuration: identity,
	// membership, invitations, providers, integrations, statuses, types and
	// other settings. Nothing on it may return what a team wrote.
	SurfaceManagement Surface = "management"
)

// OperationSurface returns the surface of a team-scoped REST operation. The path
// is the OpenAPI path template, e.g. "/api/v1/{team_id}/prompts/{slug}". ok is
// false for an operation that is not registered, which callers must treat as
// refused for anyone who is not a team member.
func OperationSurface(method, path string) (surface Surface, ok bool) {
	surface, ok = operationSurfaces[method+" "+path]
	return surface, ok
}

// MCPToolSurface returns the surface of a team-scoped MCP tool. ok is false for
// a tool that is not registered, with the same meaning as in OperationSurface.
func MCPToolSurface(tool string) (surface Surface, ok bool) {
	surface, ok = mcpToolSurfaces[tool]
	return surface, ok
}

// RegisteredOperations returns every classified "METHOD /path".
func RegisteredOperations() []string {
	return slices.Sorted(maps.Keys(operationSurfaces))
}

// RegisteredMCPTools returns the name of every classified MCP tool.
func RegisteredMCPTools() []string {
	return slices.Sorted(maps.Keys(mcpToolSurfaces))
}
