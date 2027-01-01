package server

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/vibexp/vibexp/internal/models"
	"github.com/vibexp/vibexp/internal/services"
)

// SemanticSearchParams defines the arguments for the vibexp_io_search MCP tool.
// They mirror the HTTP search payload (POST /api/v1/{team_id}/search), with
// team_id supplied per call (UUID or slug) and membership-validated.
//
//nolint:lll // struct tag values contain verbatim tool descriptions; cannot be shortened
type SemanticSearchParams struct {
	TeamID        string   `json:"team_id" jsonschema:"REQUIRED. Team UUID or slug to operate within."`
	Query         string   `json:"query" jsonschema:"The natural-language search query. Required, max 1000 chars."`
	Types         []string `json:"types,omitempty" jsonschema:"Subset of prompts,artifacts,blueprints,memories; omit for all."`
	ProjectID     string   `json:"project_id,omitempty" jsonschema:"Optional project UUID; restrict the searching team's results to one project while still searching shared teams in full."`
	IncludeShared *bool    `json:"include_shared,omitempty" jsonschema:"Include resources from teams shared with this team in the same organization (default true). Set false to search only this team."`
	Page          int      `json:"page,omitempty" jsonschema:"1-based page number (default 1, max 10000)."`
	Limit         int      `json:"limit,omitempty" jsonschema:"Results per page (default 10, max 100)."`
}

// semanticSearchToolDescription is the agent-facing description of vibexp_io_search.
const semanticSearchToolDescription = "Semantic (RAG) retrieval across the current team's prompts, artifacts, " +
	"blueprints, and memories — and, by default, teams shared with it in the same organization. Use this when you " +
	"need to *find* relevant team or organization knowledge by meaning — e.g. \"how did we configure the staging " +
	"database?\" or \"prior decisions about pricing\" — rather than by an exact id, slug, or filter. Prefer " +
	"vibexp_io_search_artifacts when you already know the project and want an exact, filterable artifact listing; " +
	"prefer this tool for open-ended, cross-entity discovery. " +
	"Pass a single natural-language query; optionally narrow with types (plural: prompts, artifacts, blueprints, " +
	"memories) and/or project_id (a project UUID — narrows the searching team only, while shared teams are still " +
	"searched in full), set include_shared=false to exclude shared teams, and paginate with page/limit. Omitting " +
	"types searches all four entity types; omitting project_id searches across all projects. " +
	"Returns relevance-ranked results: each has type (singular: prompt, artifact, blueprint, memory), id, title, " +
	"slug, team_id, team_name, team_slug, shared (boolean), project_id, project_name, a short excerpt, a score in " +
	"[0,1] (higher is more relevant), chunk_id, and updated_at, plus pagination metadata (total_count, page, " +
	"per_page, total_pages)."

// normalizeSearchPagination validates the integer page/limit of a search
// request (the REST body and the MCP tool, whose fields are omitempty) with
// the same bounds as validatePaginationParams. Zero means "not provided" and
// yields the default; any other out-of-range value is a bad-request error
// naming the allowed range -- never silently replaced by the default (#1107).
// limitName is the parameter name the error message uses (`per_page` on the
// REST body, `limit` on the MCP tool).
func normalizeSearchPagination(page, limit int, limitName string) (int, int, error) {
	if page == 0 {
		page = paginationDefaultPage
	}
	page, err := checkBounded(page, paginationMaxPage, paginationMsgPageRange)
	if err != nil {
		return 0, 0, err
	}
	if limit == 0 {
		limit = paginationDefaultLimit
	}
	limit, err = checkBounded(limit, paginationMaxLimit,
		fmt.Sprintf("%s must be between 1 and %d", limitName, paginationMaxLimit))
	if err != nil {
		return 0, 0, err
	}
	return page, limit, nil
}

// addSearchTools registers the semantic search MCP tool.
func (m *MCPToolsManager) addSearchTools(mcpServer *mcp.Server, userID string) {
	mcp.AddTool(mcpServer, &mcp.Tool{
		Name:        "vibexp_io_search",
		Description: semanticSearchToolDescription,
	}, func(
		ctx context.Context, req *mcp.CallToolRequest, params *SemanticSearchParams,
	) (*mcp.CallToolResult, any, error) {
		return m.server.search(ctx, req, params, userID)
	})
}

// searchToolTextError builds an error CallToolResult carrying a plain-text message.
func searchToolTextError(text string) *mcp.CallToolResult {
	return &mcp.CallToolResult{
		Content: []mcp.Content{&mcp.TextContent{Text: text}},
		IsError: true,
	}
}

// search implements the vibexp_io_search tool: it resolves the per-call team,
// then wraps the team-scoped SearchService.Search, reusing the exact response
// shape of the HTTP search endpoint.
func (s *Server) search(
	ctx context.Context,
	_ *mcp.CallToolRequest,
	params *SemanticSearchParams,
	userID string,
) (*mcp.CallToolResult, any, error) {
	access, errResult := s.resolveTeam(ctx, userID, params.TeamID, "vibexp_io_search")
	if errResult != nil {
		return errResult, nil, nil
	}
	teamID := access.TeamID
	ctx = services.WithTeamAccess(ctx, access)

	query := strings.TrimSpace(params.Query)
	if query == "" {
		return searchToolTextError("query is required and must not be empty"), nil, nil
	}

	page, limit, err := normalizeSearchPagination(params.Page, params.Limit, "limit")
	if err != nil {
		return searchToolTextError(errorMessage(err)), nil, nil
	}
	searchReq := &models.SearchRequest{
		Query:         query,
		Types:         params.Types,
		ProjectID:     strings.TrimSpace(params.ProjectID),
		IncludeShared: params.IncludeShared,
		Page:          page,
		PerPage:       limit,
	}

	// Mirror handleSearch's validation before reaching the billed embeddings service.
	if err = validate.Struct(searchReq); err != nil {
		return searchToolTextError(fmt.Sprintf("invalid search parameters: %v", err)), nil, nil
	}

	response, err := s.container.SearchService().Search(ctx, teamID, searchReq)
	if err != nil {
		slog.With(
			"tool", "vibexp_io_search",
			"user_id", userID,
			"team_id", teamID,
			"error", fmt.Sprintf("%+v", err),
		).Error("Failed to perform semantic search via MCP")

		return searchToolTextError("Failed to perform search. Please try again later."), nil, nil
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
