package server

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/vibexp/vibexp/internal/authz"
	"github.com/vibexp/vibexp/internal/repositories"
	"github.com/vibexp/vibexp/internal/services"
)

// teamAccessDeniedText is the generic, anti-enumeration message returned when a
// supplied team identifier does not match any team the user can access. It does
// NOT distinguish "team does not exist" from "you have no access" so callers
// cannot probe for the existence of other teams.
const teamAccessDeniedText = "Access denied: the supplied team_id does not match any team you can access. " +
	"Call vibexp_io_list_teams_and_projects to list the teams you can use."

// sharedTeamReadOnlyText is returned when a share reader invokes an MCP tool
// that is not in the reader allowlist (writes, feeds, locks, deletions, links).
// Do not mention Suggestions here — #1723 updates this message once #1704 ships.
const sharedTeamReadOnlyText = "Read-only access: this team is shared with you as read-only. " +
	"Writes and member-only operations require membership in the team."

// teamRequiredText is returned when team_id is missing or blank.
const teamRequiredText = "team_id is required. It accepts a team UUID or slug. " +
	"Call vibexp_io_list_teams_and_projects to discover the teams you can access — " +
	"it also finds a project across all your member and shared teams when you pass a query."

// mcpTextError builds an IsError CallToolResult carrying a single plain-text message.
func mcpTextError(text string) *mcp.CallToolResult {
	return &mcp.CallToolResult{
		Content: []mcp.Content{&mcp.TextContent{Text: text}},
		IsError: true,
	}
}

// resolveTeam resolves an untrusted per-call team identifier (a UUID or slug)
// to the user's TeamAccess and checks that the named MCP tool is allowed for
// that access level (#812, #1733, #1710).
//
// TeamRepository.ResolveByIdentifier turns the identifier into a team within
// the credential's organization, considering both member teams and teams shared
// with the user (preferring member teams over shared teams). The shared
// TeamAccessResolver (#1733, #1706) then decides the authoritative access level
// (keeping org-bound credentials and suspended-org refusal intact).
//
// Access rules:
//   - Team members (TeamAccessMember) are admitted to every tool.
//   - Share readers (TeamAccessShared and TeamAccessManagerShared) are admitted
//     only to tools marked ReaderAllowed in authz.mcpToolSurfaces; all other
//     tools return the generic read-only refusal.
//   - Organization managers without share access (TeamAccessManager) and users
//     with no access (TeamAccessNone) are refused on every tool with the generic
//     anti-enumeration error.
//
// resolveTeam MUST be the first statement in every team-scoped MCP tool handler.
// On success it returns the resolved TeamAccess (with canonical TeamID) and a
// nil errResult; on any failure it returns a zero TeamAccess and a non-nil
// *mcp.CallToolResult the handler must return directly to the MCP layer.
func (s *Server) resolveTeam(
	ctx context.Context, userID, teamIdentifier, toolName string,
) (services.TeamAccess, *mcp.CallToolResult) {
	identifier := strings.TrimSpace(teamIdentifier)
	if identifier == "" {
		return services.TeamAccess{}, mcpTextError(teamRequiredText)
	}

	organizationID, err := credentialOrganization(ctx)
	if err != nil {
		return services.TeamAccess{}, mcpTextError(teamAccessDeniedText)
	}
	team, err := s.container.TeamRepository().ResolveByIdentifier(ctx, userID, organizationID, identifier)
	if err != nil {
		// Both arms return the SAME generic message: a not-found and an
		// infrastructure failure must stay indistinguishable to the caller, or
		// the anti-enumeration property is lost.
		if errors.Is(err, repositories.ErrTeamNotFound) {
			slog.With(
				"user_id", userID,
				"team_identifier", identifier,
			).Warn("MCP tool rejected: team_id did not match any accessible team")
		} else {
			slog.With(
				"user_id", userID,
				"error", fmt.Sprintf("%+v", err),
			).Error("Failed to resolve team identifier for MCP tool")
		}
		return services.TeamAccess{}, mcpTextError(teamAccessDeniedText)
	}

	access, err := s.container.TeamAccessResolver().ResolveTeamAccess(ctx, userID, team.ID)
	if err != nil {
		slog.With(
			"user_id", userID,
			"team_id", team.ID,
			"error", fmt.Sprintf("%+v", err),
		).Error("Failed to resolve team access for MCP tool")
		return services.TeamAccess{}, mcpTextError(teamAccessDeniedText)
	}

	if access.IsMember() {
		return access, nil
	}

	if access.IsShareReader() {
		if authz.MCPToolAllowsReader(toolName) {
			return access, nil
		}
		slog.With(
			"user_id", userID,
			"team_id", team.ID,
			"tool", toolName,
		).Warn("MCP tool rejected: shared team is read-only")
		return services.TeamAccess{}, mcpTextError(sharedTeamReadOnlyText)
	}

	slog.With(
		"user_id", userID,
		"team_id", team.ID,
	).Warn("MCP tool rejected: no access to the team")
	return services.TeamAccess{}, mcpTextError(teamAccessDeniedText)
}
