package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/vibexp/vibexp/internal/models"
	"github.com/vibexp/vibexp/internal/repositories"
	"github.com/vibexp/vibexp/internal/services"
)

// listProjectsToolDescription is the agent-facing description of the deprecated
// vibexp_io_list_projects tool.
//
//nolint:lll // verbatim agent-facing description
const listProjectsToolDescription = "DEPRECATED — use vibexp_io_list_teams_and_projects instead, " +
	"which returns a much smaller payload and can find a project across ALL your teams " +
	"without knowing which team holds it. This tool will be removed in a future release. " +
	"Lists projects within one team, with optional search and pagination."

// ListProjectsParams defines the parameters for listing projects
//
//nolint:lll // struct tag values contain verbatim tool descriptions; cannot be shortened
type ListProjectsParams struct {
	TeamID    string `json:"team_id"              jsonschema:"REQUIRED. Team UUID or slug to operate within."`
	Search    string `json:"search,omitempty"     jsonschema:"Search in project name/description"`
	SortBy    string `json:"sort_by,omitempty"    jsonschema:"Field to sort by"`
	SortOrder string `json:"sort_order,omitempty" jsonschema:"Sort direction: asc or desc"`
	Page      int    `json:"page,omitempty"       jsonschema:"Page number (default: 1)"`
	Limit     int    `json:"limit,omitempty"      jsonschema:"Items per page (default: 10, max: 10)"`
}

// projectFiltersFromParams builds a ProjectFilters from MCP params applying defaults and caps
func projectFiltersFromParams(params *ListProjectsParams) services.ProjectFilters {
	page := params.Page
	if page <= 0 {
		page = 1
	}

	limit := params.Limit
	if limit <= 0 {
		limit = 10
	}

	if limit > 10 {
		limit = 10
	}

	return services.ProjectFilters{
		Search:    params.Search,
		SortBy:    params.SortBy,
		SortOrder: params.SortOrder,
		Page:      page,
		Limit:     limit,
	}
}

// listProjects implements the tool that lists projects for the resolved team.
func (s *Server) listProjects(
	ctx context.Context, _ *mcp.CallToolRequest, params *ListProjectsParams, userID string,
) (*mcp.CallToolResult, any, error) {
	access, errResult := s.resolveTeam(ctx, userID, params.TeamID, "vibexp_io_list_projects")
	if errResult != nil {
		return errResult, nil, nil
	}
	teamID := access.TeamID

	filters := projectFiltersFromParams(params)
	filters.TeamID = teamID

	response, err := s.container.ProjectService().ListProjects(userID, filters)
	if err != nil {
		slog.With(
			"tool", "vibexp_io_list_projects",
			"user_id", userID,
			"team_id", teamID,
			"error", fmt.Sprintf("%+v", err),
		).Error("Failed to list projects via MCP")

		return &mcp.CallToolResult{
			Content: []mcp.Content{
				&mcp.TextContent{Text: fmt.Sprintf("Failed to list projects: %v", err)},
			},
			IsError: true,
		}, nil, nil
	}

	jsonData, err := json.MarshalIndent(response, "", "  ")
	if err != nil {
		return nil, nil, fmt.Errorf("failed to marshal response to JSON: %w", err)
	}

	return &mcp.CallToolResult{
		Content: []mcp.Content{
			&mcp.TextContent{Text: string(jsonData)},
		},
		StructuredContent: response,
	}, response, nil
}

// createProjectToolDescription is the agent-facing description of the
// vibexp_io_create_project tool.
//
//nolint:lll // verbatim agent-facing description
const createProjectToolDescription = "Create a project in a team. Only team owners and admins can create projects. " +
	"Search with vibexp_io_list_teams_and_projects first (a `query` on the repository name or URL) and reuse an " +
	"existing project instead of creating a duplicate. For a repository, pass git_url as https://host/owner/repo " +
	"without a trailing .git: git_url is unique per team by exact match, so one spelling keeps it findable. " +
	"Returns the new project's id, slug and full_url; pass the id as project_id to the other create tools."

// CreateProjectParams defines the parameters for creating a project.
//
//nolint:lll // struct tag values contain verbatim tool descriptions; cannot be shortened
type CreateProjectParams struct {
	TeamID      string `json:"team_id"               jsonschema:"REQUIRED. Team UUID or slug to operate within."`
	Name        string `json:"name"                  jsonschema:"REQUIRED. Project name, 1-255 characters."`
	Slug        string `json:"slug"                  jsonschema:"REQUIRED. URL slug, 1-100 characters, lowercase letters and digits in hyphen-separated groups (e.g. my-project); unique in the team."`
	Description string `json:"description,omitempty" jsonschema:"Optional description, at most 1000 characters."`
	GitURL      string `json:"git_url,omitempty"     jsonschema:"Optional repository URL, http(s), at most 500 characters, e.g. https://github.com/owner/repo (no .git). Unique in the team."`
	Homepage    string `json:"homepage,omitempty"    jsonschema:"Optional homepage URL, http(s), at most 500 characters."`
}

// projectWriteResponse is the slim result of vibexp_io_create_project.
type projectWriteResponse struct {
	ID      string `json:"id"`
	Slug    string `json:"slug"`
	FullURL string `json:"full_url"`
}

// mcpProjectCreateFailedPrefix starts every client-error message of vibexp_io_create_project.
const mcpProjectCreateFailedPrefix = "Failed to create project: "

// mcpProjectCreateDeniedMsg is returned to an agent whose role cannot create projects.
const mcpProjectCreateDeniedMsg = "Only team owners and admins can create projects. Nothing was created."

// buildProjectURL returns the web URL of a project page.
func buildProjectURL(baseURL, teamID, slug string) string {
	return fmt.Sprintf("%s/teams/%s/projects/%s",
		strings.TrimRight(baseURL, "/"), url.PathEscape(teamID), url.PathEscape(slug))
}

// createProject implements the tool that creates a project in the resolved team.
func (s *Server) createProject(
	ctx context.Context, req *mcp.CallToolRequest, params *CreateProjectParams, userID string,
) (*mcp.CallToolResult, any, error) {
	ctx = withMCPWriteOrigin(ctx, req)
	access, errResult := s.resolveTeam(ctx, userID, params.TeamID, "vibexp_io_create_project")
	if errResult != nil {
		return errResult, nil, nil
	}
	teamID := access.TeamID
	ctx = services.WithTeamAccess(ctx, access)

	// TeamID stays nil: the team is already resolved and membership-checked.
	createReq := &models.CreateProjectRequest{
		Name:        params.Name,
		Slug:        params.Slug,
		Description: params.Description,
		GitURL:      params.GitURL,
		Homepage:    params.Homepage,
	}

	project, err := s.container.ProjectService().CreateProject(ctx, userID, teamID, createReq)
	if err != nil {
		return mcpCreateProjectError(userID, teamID, err), nil, nil
	}

	s.recordAuditWrite(ctx,
		auditRecord(teamID, resourceTypeProject, auditVerbCreate, project.ID, projectAuditState(project)))

	if s.metrics != nil {
		s.metrics.RecordMCPCreateProject(ctx)
	}

	result := &projectWriteResponse{
		ID:      project.ID,
		Slug:    project.Slug,
		FullURL: buildProjectURL(s.config.Frontend.BaseURL, teamID, project.Slug),
	}
	jsonData, err := json.MarshalIndent(result, "", "  ")
	if err != nil {
		return nil, nil, fmt.Errorf("failed to marshal response to JSON: %w", err)
	}

	return &mcp.CallToolResult{
		Content:           []mcp.Content{&mcp.TextContent{Text: string(jsonData)}},
		StructuredContent: result,
	}, result, nil
}

// mcpCreateProjectError maps a CreateProject error to the text handed to the
// agent. Known client errors carry their own message; anything else is logged
// and reported generically, so internal details never reach the agent.
func mcpCreateProjectError(userID, teamID string, err error) *mcp.CallToolResult {
	var conflict *services.ProjectConflictError
	var msg string
	switch {
	case errors.Is(err, services.ErrPermissionDenied):
		msg = mcpProjectCreateDeniedMsg
	case errors.Is(err, services.ErrProjectValidation):
		msg = mcpProjectCreateFailedPrefix + err.Error() + ". Nothing was created."
	case errors.As(err, &conflict) && conflict.Field == "git_url":
		msg = mcpProjectCreateFailedPrefix + conflict.Error() + ". Use that project instead of creating another."
	case errors.As(err, &conflict):
		// A taken slug does not mean the same repository: the holder may be
		// another repo's project, so do not steer the agent into it.
		msg = mcpProjectCreateFailedPrefix + conflict.Error() +
			". Choose a different slug, or use that project only if its git_url is this repository."
	case errors.Is(err, repositories.ErrProjectSlugExists):
		msg = mcpProjectCreateFailedPrefix + "a project with that slug already exists in this team."
	case errors.Is(err, repositories.ErrProjectGitURLExists):
		msg = mcpProjectCreateFailedPrefix + "a project with that git_url already exists in this team."
	default:
		slog.Error("Failed to create project via MCP",
			"tool", "vibexp_io_create_project", "user_id", userID, "team_id", teamID, "error", err)
		msg = "Failed to create project due to an internal error. Nothing was created."
	}
	return &mcp.CallToolResult{
		Content: []mcp.Content{&mcp.TextContent{Text: msg}},
		IsError: true,
	}
}
