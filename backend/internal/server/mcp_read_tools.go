package server

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/vibexp/vibexp/internal/models"
	"github.com/vibexp/vibexp/internal/repositories"
	"github.com/vibexp/vibexp/internal/services"
)

// The unified read tools collapse the former per-domain read tools
// (get_artifact / get_memory / search_artifacts / search_memories) into two
// resource_type-keyed tools, mirroring delete_resource. Their params are
// homogeneous (identifiers for get; project_id + filters for list), so a single
// discriminator keeps the tool list small without the prose-gated field unions
// that would hurt a field-rich write. Blueprint reads — which had no MCP tool
// before — are covered here for free.
const getResourceToolName = "vibexp_io_get_resource"

const getResourceToolDescription = "Fetch a single resource by identifier and return its full content. " +
	"Supported resource_type values and their required identifiers: \"memory\" needs id; " +
	"\"artifact\" and \"blueprint\" need project_id and slug. The team is resolved and membership-checked per call."

const listResourcesToolName = "vibexp_io_list_resources"

const listResourcesToolDescription = "List resources in a project (or, for artifacts, across the whole team) " +
	"with filtering and pagination. Supported " +
	"resource_type values: \"memory\", \"artifact\", \"blueprint\". Requires project_id, except for artifacts: " +
	"omit it to list the team's artifacts across all projects. Use `labels` to narrow the list " +
	"to those carrying any of the given labels. Returns slim items " +
	"without full content — call get_resource for a single resource's content. The team is resolved per call. " +
	"Use `metadata` to filter on the metadata agents write: keys are ANDed, values within a key ORed, and an " +
	"empty array means \"the key exists\". Call vibexp_io_list_resource_metadata first to discover which keys " +
	"and values a team actually uses rather than guessing, and vibexp_io_list_statuses for the statuses the " +
	"`status` filter accepts."

// GetResourceParams defines the parameters for the generic get_resource tool.
// The required identifier fields vary by resource_type and are validated per type.
//
//nolint:lll // struct tag values contain verbatim tool descriptions; cannot be shortened
type GetResourceParams struct {
	TeamID       string `json:"team_id" jsonschema:"REQUIRED. Team UUID or slug to operate within."`
	ResourceType string `json:"resource_type" jsonschema:"REQUIRED. The resource type to fetch: one of \"memory\", \"artifact\", or \"blueprint\"."`
	ID           string `json:"id,omitempty" jsonschema:"Resource UUID. REQUIRED when resource_type is \"memory\"; ignored otherwise."`
	ProjectID    string `json:"project_id,omitempty" jsonschema:"Project UUID. REQUIRED when resource_type is \"artifact\" or \"blueprint\"; ignored otherwise."`
	Slug         string `json:"slug,omitempty" jsonschema:"Resource slug. REQUIRED when resource_type is \"artifact\" or \"blueprint\"; ignored otherwise."`
}

// ListResourcesParams defines the parameters for the generic list_resources tool.
//
//nolint:lll // struct tag values contain verbatim tool descriptions; cannot be shortened
type ListResourcesParams struct {
	TeamID       string              `json:"team_id" jsonschema:"REQUIRED. Team UUID or slug to operate within."`
	ResourceType string              `json:"resource_type" jsonschema:"REQUIRED. The resource type to list: one of \"memory\", \"artifact\", or \"blueprint\"."`
	ProjectID    string              `json:"project_id,omitempty" jsonschema:"Project UUID to list resources within. REQUIRED for \"memory\" and \"blueprint\"; optional for \"artifact\", where omitting it lists the whole team."`
	Page         int                 `json:"page,omitempty" jsonschema:"Page number (default: 1)"`
	Limit        int                 `json:"limit,omitempty" jsonschema:"Items per page (default: 10, max: 100; a larger value is capped at 100)"`
	Search       string              `json:"search,omitempty" jsonschema:"Search filter (memory text, or artifact/blueprint title/description)"`
	Status       string              `json:"status,omitempty" jsonschema:"Filter by status: a system status of the resource type or a custom status of the team (call vibexp_io_list_statuses). An unknown value is an error that lists the allowed ones."`
	Type         string              `json:"type,omitempty" jsonschema:"Filter by type (artifact and blueprint only)"`
	Labels       []string            `json:"labels,omitempty" jsonschema:"Filter by labels: a resource matches when it carries at least one of them. At most 25 labels, each at most 50 characters."`
	Metadata     map[string][]string `json:"metadata,omitempty" jsonschema:"Filter by metadata: an object of key to array of string values, e.g. {\"env\":[\"prod\",\"staging\"],\"scope\":[\"backend\"]}. Keys are combined with AND, values within a key with OR. An empty array means \"the key exists\". Array-valued metadata matches element-wise, and numeric or boolean values match their string form. At most 10 keys, 25 values per key, key length 255, value length 512."`
}

// blueprintListItem is the per-item shape returned by list_resources for
// blueprints: the full model minus its (potentially large) content, mirroring
// artifactSearchItem so the list stays a slim, browseable index.
type blueprintListItem struct {
	ID          string                 `json:"id"`
	ProjectID   string                 `json:"project_id"`
	Slug        string                 `json:"slug"`
	UserID      string                 `json:"user_id"`
	TeamID      string                 `json:"team_id"`
	Title       string                 `json:"title"`
	Description string                 `json:"description"`
	Type        string                 `json:"type"`
	Subtype     *string                `json:"subtype,omitempty"`
	Status      string                 `json:"status"`
	Metadata    map[string]interface{} `json:"metadata"`
	CreatedAt   string                 `json:"created_at"`
	UpdatedAt   string                 `json:"updated_at"`
}

// blueprintListResponse is the list shape returned by list_resources for blueprints.
type blueprintListResponse struct {
	Blueprints []blueprintListItem `json:"blueprints"`
	TotalCount int                 `json:"total_count"`
	Page       int                 `json:"page"`
	PerPage    int                 `json:"per_page"`
	TotalPages int                 `json:"total_pages"`
}

// normalizeMCPListPagination applies default and max bounds to page/limit for
// the MCP list tools (default page 1, default limit 10, a larger limit capped at
// REST's paginationMaxLimit).
func normalizeMCPListPagination(page, limit int) (int, int) {
	if page <= 0 {
		page = 1
	}
	if limit <= 0 {
		limit = 10
	}
	if limit > paginationMaxLimit {
		limit = paginationMaxLimit
	}
	return page, limit
}

// getResource implements the generic get_resource tool. It resolves and
// membership-checks the team, then dispatches to a per-type handler that
// validates that type's required identifiers before fetching.
func (s *Server) getResource(
	ctx context.Context,
	_ *mcp.CallToolRequest,
	params *GetResourceParams,
	userID string,
) (*mcp.CallToolResult, any, error) {
	teamID, errResult := s.resolveTeam(ctx, userID, params.TeamID)
	if errResult != nil {
		return errResult, nil, nil
	}

	switch strings.ToLower(strings.TrimSpace(params.ResourceType)) {
	case resourceTypeMemory:
		return s.getMemoryResource(ctx, params, userID, teamID)
	case resourceTypeArtifact:
		return s.getArtifactResource(ctx, params, userID, teamID)
	case resourceTypeBlueprint:
		return s.getBlueprintResource(ctx, params, userID, teamID)
	default:
		return mcpTextError(fmt.Sprintf(
			"resource_type must be one of: %s, %s, %s",
			resourceTypeMemory, resourceTypeArtifact, resourceTypeBlueprint,
		)), nil, nil
	}
}

// getMemoryResource fetches a memory by id (team-scoped at the service layer).
func (s *Server) getMemoryResource(
	ctx context.Context, params *GetResourceParams, userID, teamID string,
) (*mcp.CallToolResult, any, error) {
	id := strings.TrimSpace(params.ID)
	if id == "" {
		return mcpTextError("id is required to get a memory"), nil, nil
	}

	memory, err := s.container.MemoryService().GetMemory(userID, teamID, id)
	if err != nil {
		return s.mcpReadError(resourceTypeMemory, "get", userID, teamID, err), nil, nil
	}

	if s.metrics != nil {
		s.metrics.RecordMCPGetMemory(ctx)
	}

	s.recordMCPResourceAccess(ctx, teamID, userID, resourceTypeMemory, memory.ID)
	memory.Related = s.relatedForResource(ctx, userID, teamID, models.RelationResourceTypeMemory, memory.ID)
	memory.Similar = s.similarForResource(ctx, teamID, models.RelationResourceTypeMemory, memory.ID)
	memory.Freshness = s.freshnessForResource(ctx, teamID, models.RelationResourceTypeMemory, memory.ID)
	return mcpJSONResult(memory)
}

// getArtifactResource fetches an artifact by project_id + slug through the
// team-enforcing lookup.
func (s *Server) getArtifactResource(
	ctx context.Context, params *GetResourceParams, userID, teamID string,
) (*mcp.CallToolResult, any, error) {
	if r := validateProjectID(params.ProjectID); r != nil {
		return r, nil, nil
	}
	slug := strings.TrimSpace(params.Slug)
	if slug == "" {
		return mcpTextError("slug is required to get an artifact"), nil, nil
	}

	artifact, err := s.container.ArtifactService().GetArtifactByProjectIDAndSlugInTeam(
		userID, teamID, params.ProjectID, slug,
	)
	if err != nil {
		return s.mcpReadError(resourceTypeArtifact, "get", userID, teamID, err), nil, nil
	}

	if s.metrics != nil {
		s.metrics.RecordMCPGetArtifact(ctx)
	}

	s.recordMCPResourceAccess(ctx, teamID, userID, resourceTypeArtifact, artifact.ID)
	artifact.Related = s.relatedForResource(ctx, userID, teamID, models.RelationResourceTypeArtifact, artifact.ID)
	artifact.Similar = s.similarForResource(ctx, teamID, models.RelationResourceTypeArtifact, artifact.ID)
	artifact.Freshness = s.freshnessForResource(ctx, teamID, models.RelationResourceTypeArtifact, artifact.ID)
	return mcpJSONResult(mcpArtifactResource{Artifact: artifact})
}

// mcpArtifactResource and mcpBlueprintResource are what get_resource returns
// for an artifact and a blueprint: the full model, minus its lock.
//
// Lock state is deliberately not part of any MCP read result (issue #1288): the
// MCP lock tool (#1296) is where an agent meets locks. The models now emit
// `lock` for the REST API with no omitempty, so the key is removed here by
// shadowing it at depth 0 with the same JSON name plus omitempty and leaving it
// nil -- encoding/json resolves the name to the shallower field, which omits
// itself. (`json:"-"` would not work: such a field takes no part in that
// resolution, so the embedded one would still be emitted.)
type mcpArtifactResource struct {
	*models.Artifact
	Lock *models.ResourceLock `json:"lock,omitempty"`
}

type mcpBlueprintResource struct {
	*models.Blueprint
	Lock *models.ResourceLock `json:"lock,omitempty"`
}

// getBlueprintResource fetches a blueprint by project_id + slug through the
// team-enforcing lookup (the same one REST GetBlueprint and MCP delete use), so
// any member of the resolved team can read it and a blueprint outside teamID is
// not found (#1101).
func (s *Server) getBlueprintResource(
	ctx context.Context, params *GetResourceParams, userID, teamID string,
) (*mcp.CallToolResult, any, error) {
	if r := validateProjectID(params.ProjectID); r != nil {
		return r, nil, nil
	}
	slug := strings.TrimSpace(params.Slug)
	if slug == "" {
		return mcpTextError("slug is required to get a blueprint"), nil, nil
	}

	blueprint, err := s.container.BlueprintService().GetBlueprintByProjectIDAndSlugInTeam(
		userID, teamID, params.ProjectID, slug,
	)
	if err != nil {
		return s.mcpReadError(resourceTypeBlueprint, "get", userID, teamID, err), nil, nil
	}

	s.recordMCPResourceAccess(ctx, teamID, userID, resourceTypeBlueprint, blueprint.ID)
	blueprint.Related = s.relatedForResource(ctx, userID, teamID, models.RelationResourceTypeBlueprint, blueprint.ID)
	blueprint.Similar = s.similarForResource(ctx, teamID, models.RelationResourceTypeBlueprint, blueprint.ID)
	blueprint.Freshness = s.freshnessForResource(ctx, teamID, models.RelationResourceTypeBlueprint, blueprint.ID)
	return mcpJSONResult(mcpBlueprintResource{Blueprint: blueprint})
}

// listResources implements the generic list_resources tool.
func (s *Server) listResources(
	ctx context.Context,
	_ *mcp.CallToolRequest,
	params *ListResourcesParams,
	userID string,
) (*mcp.CallToolResult, any, error) {
	teamID, errResult := s.resolveTeam(ctx, userID, params.TeamID)
	if errResult != nil {
		return errResult, nil, nil
	}

	resourceType := strings.ToLower(strings.TrimSpace(params.ResourceType))

	// Artifacts can be listed team-wide, like REST's listArtifacts (#1683).
	teamWideArtifacts := resourceType == resourceTypeArtifact && params.ProjectID == ""
	if r := validateProjectID(params.ProjectID); r != nil && !teamWideArtifacts {
		slog.Warn(
			"MCP tool rejected: invalid project_id",
			"tool", listResourcesToolName,
			"user_id", userID,
			"team_id", teamID,
			"project_id", params.ProjectID,
		)
		return r, nil, nil
	}

	if r := validateMCPMetadataFilter(params.Metadata); r != nil {
		slog.Warn(
			"MCP tool rejected: invalid metadata filter",
			"tool", listResourcesToolName,
			"user_id", userID,
			"team_id", teamID,
		)
		return r, nil, nil
	}

	// Same parsing and limits as REST's `labels` query parameter.
	labels, err := parseLabelsFilter(strings.Join(params.Labels, ","))
	if err != nil {
		return mcpTextError(errorMessage(err)), nil, nil
	}

	switch resourceType {
	case resourceTypeMemory:
		return s.listMemoryResources(params, userID, teamID, labels)
	case resourceTypeArtifact:
		return s.listArtifactResources(params, userID, teamID, labels)
	case resourceTypeBlueprint:
		return s.listBlueprintResources(params, userID, teamID, labels)
	default:
		return mcpTextError(fmt.Sprintf(
			"resource_type must be one of: %s, %s, %s",
			resourceTypeMemory, resourceTypeArtifact, resourceTypeBlueprint,
		)), nil, nil
	}
}

// listMemoryResources lists memories in a project (slim items, text truncated).
func (s *Server) listMemoryResources(
	params *ListResourcesParams, userID, teamID string, labels []string,
) (*mcp.CallToolResult, any, error) {
	page, limit := normalizeMCPListPagination(params.Page, params.Limit)
	projectID := params.ProjectID
	filters := services.MemoryFilters{
		TeamID:         teamID,
		ProjectID:      &projectID,
		Search:         params.Search,
		Status:         optionalString(params.Status),
		Labels:         labels,
		MetadataFilter: repositories.MetadataFilter(params.Metadata),
		Page:           page,
		Limit:          limit,
	}

	response, err := s.container.MemoryService().ListMemories(userID, filters)
	if err != nil {
		return s.mcpReadError(resourceTypeMemory, "list", userID, teamID, err), nil, nil
	}

	if s.metrics != nil {
		s.metrics.RecordMCPListMemories(context.Background())
	}

	return mcpJSONResult(&memorySearchResponse{
		Memories:   buildMemorySearchItems(response.Memories),
		TotalCount: response.TotalCount,
		Page:       response.Page,
		PerPage:    response.PerPage,
		TotalPages: response.TotalPages,
	})
}

// listArtifactResources lists artifacts in a project, or across the team when
// no project is given (slim items, no content).
func (s *Server) listArtifactResources(
	params *ListResourcesParams, userID, teamID string, labels []string,
) (*mcp.CallToolResult, any, error) {
	page, limit := normalizeMCPListPagination(params.Page, params.Limit)
	filters := services.ArtifactFilters{
		ProjectID:      params.ProjectID,
		Status:         params.Status,
		Type:           params.Type,
		Search:         params.Search,
		TeamID:         teamID,
		Labels:         labels,
		MetadataFilter: repositories.MetadataFilter(params.Metadata),
		Page:           page,
		Limit:          limit,
	}

	response, err := s.container.ArtifactService().ListArtifactsByProject(userID, params.ProjectID, filters)
	if err != nil {
		return s.mcpReadError(resourceTypeArtifact, "list", userID, teamID, err), nil, nil
	}

	if s.metrics != nil {
		s.metrics.RecordMCPListArtifacts(context.Background())
	}

	return mcpJSONResult(&artifactSearchResponse{
		Artifacts:  buildArtifactSearchItems(response.Artifacts),
		TotalCount: response.TotalCount,
		Page:       response.Page,
		PerPage:    response.PerPage,
		TotalPages: response.TotalPages,
	})
}

// listBlueprintResources lists blueprints in a project (slim items, no content).
// Blueprint listing is team-membership-scoped (the resolved team is applied as a
// filter and the repository checks membership), mirroring the REST blueprint
// list handler.
func (s *Server) listBlueprintResources(
	params *ListResourcesParams, userID, teamID string, labels []string,
) (*mcp.CallToolResult, any, error) {
	page, limit := normalizeMCPListPagination(params.Page, params.Limit)
	filters := services.BlueprintFilters{
		Status:         params.Status,
		Type:           params.Type,
		TeamID:         teamID,
		Search:         params.Search,
		Labels:         labels,
		MetadataFilter: repositories.MetadataFilter(params.Metadata),
		Page:           page,
		Limit:          limit,
	}

	response, err := s.container.BlueprintService().ListBlueprintsByProject(userID, params.ProjectID, filters)
	if err != nil {
		return s.mcpReadError(resourceTypeBlueprint, "list", userID, teamID, err), nil, nil
	}

	return mcpJSONResult(&blueprintListResponse{
		Blueprints: buildBlueprintListItems(response.Blueprints),
		TotalCount: response.TotalCount,
		Page:       response.Page,
		PerPage:    response.PerPage,
		TotalPages: response.TotalPages,
	})
}

// buildBlueprintListItems converts service blueprints to the slim list-item
// shape (dropping content), mirroring buildArtifactSearchItems.
func buildBlueprintListItems(blueprints []models.Blueprint) []blueprintListItem {
	items := make([]blueprintListItem, 0, len(blueprints))
	for _, b := range blueprints {
		items = append(items, blueprintListItem{
			ID:          b.ID,
			ProjectID:   b.ProjectID,
			Slug:        b.Slug,
			UserID:      b.UserID,
			TeamID:      b.TeamID,
			Title:       b.Title,
			Description: b.Description,
			Type:        b.Type,
			Subtype:     b.Subtype,
			Status:      b.Status,
			Metadata:    b.Metadata,
			CreatedAt:   b.CreatedAt.UTC().Format("2006-01-02T15:04:05Z"),
			UpdatedAt:   b.UpdatedAt.UTC().Format("2006-01-02T15:04:05Z"),
		})
	}
	return items
}

// mcpReadError logs a read failure and returns the IsError result to hand back.
func (s *Server) mcpReadError(resourceType, op, userID, teamID string, err error) *mcp.CallToolResult {
	// An unknown status filter is the caller's mistake, not a failed read: hand
	// back the service's message, which lists the allowed values (#1266), and
	// name the tool that describes them (#1268).
	if errors.Is(err, services.ErrInvalidStatus) {
		return mcpTextError(err.Error() + statusListHint)
	}
	slog.Error(
		"Failed to read resource via MCP",
		"tool", getResourceToolName,
		"op", op,
		"resource_type", resourceType,
		"user_id", userID,
		"team_id", teamID,
		"error", fmt.Sprintf("%+v", err),
	)
	return mcpTextError(fmt.Sprintf("Failed to %s %s: %v", op, resourceType, err))
}
