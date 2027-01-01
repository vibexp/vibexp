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

// OperationPolicy is the access classification of one team-scoped REST
// operation (#1734, #1706).
//
// Surface separates management operations (open to organization managers who
// are not in the team) from content operations. ReaderAllowed is default-deny
// (false): only operations explicitly marked true admit a share reader on a
// shared team.
type OperationPolicy struct {
	Surface       Surface
	ReaderAllowed bool
}

// OperationAccess returns the full access policy of a team-scoped REST
// operation. The path is the OpenAPI path template, e.g.
// "/api/v1/{team_id}/prompts/{slug}". ok is false for an operation that is not
// registered, which callers must treat as refused for anyone who is not a team
// member.
func OperationAccess(method, path string) (policy OperationPolicy, ok bool) {
	policy, ok = operationSurfaces[method+" "+path]
	return policy, ok
}

// OperationSurface returns the surface of a team-scoped REST operation. The path
// is the OpenAPI path template, e.g. "/api/v1/{team_id}/prompts/{slug}". ok is
// false for an operation that is not registered, which callers must treat as
// refused for anyone who is not a team member.
func OperationSurface(method, path string) (surface Surface, ok bool) {
	policy, ok := operationSurfaces[method+" "+path]
	return policy.Surface, ok
}

// OperationAllowsReader reports whether a team-scoped REST operation admits a
// share reader on a shared team. Unregistered operations always return false
// (default-deny).
func OperationAllowsReader(method, path string) bool {
	policy, ok := operationSurfaces[method+" "+path]
	return ok && policy.ReaderAllowed
}

// MCPToolAccess returns the full access policy of a team-scoped MCP tool. ok is
// false for a tool that is not registered, which callers must treat as refused
// for anyone who is not a team member.
func MCPToolAccess(tool string) (policy OperationPolicy, ok bool) {
	policy, ok = mcpToolSurfaces[tool]
	return policy, ok
}

// MCPToolSurface returns the surface of a team-scoped MCP tool. ok is false for
// a tool that is not registered, with the same meaning as in OperationSurface.
func MCPToolSurface(tool string) (surface Surface, ok bool) {
	policy, ok := mcpToolSurfaces[tool]
	return policy.Surface, ok
}

// MCPToolAllowsReader reports whether a team-scoped MCP tool admits a share
// reader on a shared team. Unregistered tools always return false
// (default-deny).
func MCPToolAllowsReader(tool string) bool {
	policy, ok := mcpToolSurfaces[tool]
	return ok && policy.ReaderAllowed
}

// RegisteredOperations returns every classified "METHOD /path".
func RegisteredOperations() []string {
	return slices.Sorted(maps.Keys(operationSurfaces))
}

// RegisteredMCPTools returns the name of every classified MCP tool.
func RegisteredMCPTools() []string {
	return slices.Sorted(maps.Keys(mcpToolSurfaces))
}
