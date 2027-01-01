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
	"github.com/vibexp/vibexp/internal/services"
	"github.com/vibexp/vibexp/internal/services/resourceaccess"
)

// Prompt Tool Parameters

// CreatePromptParams defines the parameters for creating a new prompt.
//
//nolint:lll // struct tag values contain verbatim tool descriptions; cannot be shortened
type CreatePromptParams struct {
	TeamID      string   `json:"team_id" jsonschema:"REQUIRED. Team UUID or slug to operate within."`
	ProjectID   string   `json:"project_id" jsonschema:"Project UUID — required"`
	Name        string   `json:"name" jsonschema:"Human-readable prompt name (max 50 chars)"`
	Slug        string   `json:"slug" jsonschema:"Unique identifier for the prompt (max 255 chars)"`
	Body        string   `json:"body" jsonschema:"Full prompt body"`
	Description string   `json:"description,omitempty" jsonschema:"Brief description (max 200 chars)"`
	Status      string   `json:"status,omitempty" jsonschema:"One of \"draft\", \"published\", or a custom status of the team (call vibexp_io_list_statuses)"`
	MCPExpose   *bool    `json:"mcp_expose,omitempty" jsonschema:"Whether to expose this prompt as an MCP prompt primitive"`
	Labels      []string `json:"labels,omitempty" jsonschema:"Up to 10 labels (max 50 chars each)"`
}

// UpdatePromptParams defines the parameters for updating an existing prompt by slug.
// All editable fields are optional; only provided fields are changed.
//
//nolint:lll // struct tag values contain verbatim tool descriptions; cannot be shortened
type UpdatePromptParams struct {
	TeamID      string   `json:"team_id" jsonschema:"REQUIRED. Team UUID or slug to operate within."`
	Slug        string   `json:"slug" jsonschema:"Slug identifier of the prompt to update"`
	Name        string   `json:"name,omitempty" jsonschema:"New name (max 50 chars)"`
	Body        string   `json:"body,omitempty" jsonschema:"New body"`
	Description string   `json:"description,omitempty" jsonschema:"New description (max 200 chars)"`
	Status      string   `json:"status,omitempty" jsonschema:"New status: one of \"draft\", \"published\", or a custom status of the team (call vibexp_io_list_statuses)"`
	ProjectID   string   `json:"project_id,omitempty" jsonschema:"New project UUID (move the prompt to another project)"`
	MCPExpose   *bool    `json:"mcp_expose,omitempty" jsonschema:"Whether to expose this prompt as an MCP prompt primitive"`
	Labels      []string `json:"labels,omitempty" jsonschema:"Up to 10 labels (max 50 chars each)"`
}

// RenderPromptParams defines the parameters for the render_prompt tool, which
// renders a live, MCP-exposed prompt by slug. It is the tool-based fallback
// for prompts beyond the prompt-primitive cap (maxPromptPrimitives): every such
// prompt is still reachable here even when it is not exposed as a slash-command
// primitive.
//
//nolint:lll // struct tag values contain verbatim tool descriptions; cannot be shortened
type RenderPromptParams struct {
	TeamID    string            `json:"team_id" jsonschema:"REQUIRED. Team UUID or slug to operate within."`
	Slug      string            `json:"slug" jsonschema:"REQUIRED. Slug of the prompt to render (unique within the team)."`
	Arguments map[string]string `json:"arguments,omitempty" jsonschema:"Values for the prompt's {{placeholders}}, keyed by placeholder name."`
	Strict    bool              `json:"strict,omitempty" jsonschema:"When true, resolve only explicit @prompt:slug references (a bare @word stays literal text) and fail the render if one does not resolve. Recommended for unattended agents."`
}

// promptWriteResponse is the slim response returned by create/update prompt tools.
type promptWriteResponse struct {
	ID      string `json:"id"`
	Slug    string `json:"slug"`
	FullURL string `json:"full_url"`
}

// buildPromptURL constructs the canonical web URL for a prompt. Prompts are
// routed by slug alone (frontend route /prompts/:slug), unlike artifacts which
// embed the project id in the path.
func buildPromptURL(baseURL, slug string) string {
	return fmt.Sprintf("%s/prompts/%s",
		strings.TrimRight(baseURL, "/"),
		url.PathEscape(slug),
	)
}

// Prompt Tool Implementations

// createPrompt implements the tool that creates a new prompt in the resolved team.
func (s *Server) createPrompt(
	ctx context.Context, req *mcp.CallToolRequest, params *CreatePromptParams, userID string,
) (*mcp.CallToolResult, any, error) {
	ctx = withMCPWriteOrigin(ctx, req)
	access, errResult := s.resolveTeam(ctx, userID, params.TeamID, "vibexp_io_create_prompt")
	if errResult != nil {
		return errResult, nil, nil
	}
	teamID := access.TeamID
	ctx = services.WithTeamAccess(ctx, access)

	if r := validateProjectID(params.ProjectID); r != nil {
		slog.With(
			"tool", "vibexp_io_create_prompt",
			"user_id", userID,
			"team_id", teamID,
			"project_id", params.ProjectID,
		).Warn("MCP tool rejected: invalid project_id")
		return r, nil, nil
	}

	createReq := &models.CreatePromptRequest{
		ProjectID:   params.ProjectID,
		Name:        params.Name,
		Slug:        params.Slug,
		Body:        params.Body,
		Description: params.Description,
		Status:      params.Status,
		MCPExpose:   params.MCPExpose,
		Labels:      params.Labels,
	}

	prompt, err := s.container.PromptService().CreatePrompt(ctx, userID, teamID, createReq)
	if err != nil {
		slog.With(
			"user_id", userID,
			"team_id", teamID,
		).With("error", err).Error("Failed to create prompt via MCP")
		return &mcp.CallToolResult{
			Content: []mcp.Content{&mcp.TextContent{Text: fmt.Sprintf("Failed to create prompt: %v", err)}},
			IsError: true,
		}, nil, nil
	}

	s.recordResourceWrite(ctx, userID, models.WriteActionCreate, writtenPrompt(teamID, prompt))
	s.recordAuditWrite(ctx,
		auditRecord(teamID, resourceTypePrompt, auditVerbCreate, prompt.ID, promptAuditState(prompt)))

	if s.metrics != nil {
		s.metrics.RecordMCPCreatePrompt(ctx)
	}

	return marshalPromptWriteResult(s.config.Frontend.BaseURL, prompt)
}

// buildPromptUpdateRequest builds an UpdatePromptRequest from non-empty params fields.
func buildPromptUpdateRequest(params *UpdatePromptParams) *models.UpdatePromptRequest {
	updateReq := &models.UpdatePromptRequest{}
	if params.Name != "" {
		updateReq.Name = &params.Name
	}
	if params.Body != "" {
		updateReq.Body = &params.Body
	}
	if params.Description != "" {
		updateReq.Description = &params.Description
	}
	if params.Status != "" {
		updateReq.Status = &params.Status
	}
	if params.ProjectID != "" {
		updateReq.ProjectID = &params.ProjectID
	}
	if params.MCPExpose != nil {
		updateReq.MCPExpose = params.MCPExpose
	}
	if params.Labels != nil {
		updateReq.Labels = params.Labels
	}
	return updateReq
}

// updatePrompt implements the tool that updates a specific prompt (by slug) in the resolved team.
func (s *Server) updatePrompt(
	ctx context.Context, req *mcp.CallToolRequest, params *UpdatePromptParams, userID string,
) (*mcp.CallToolResult, any, error) {
	ctx = withMCPWriteOrigin(ctx, req)
	access, errResult := s.resolveTeam(ctx, userID, params.TeamID, "vibexp_io_update_prompt")
	if errResult != nil {
		return errResult, nil, nil
	}
	teamID := access.TeamID
	ctx = services.WithTeamAccess(ctx, access)

	updateReq := buildPromptUpdateRequest(params)

	before := s.promptAuditBefore(userID, teamID, params.Slug)
	updateReq.WriteOrigin = resourceaccess.WriteOriginFromContext(ctx)
	prompt, err := s.container.PromptService().UpdatePromptBySlug(ctx, userID, teamID, params.Slug, updateReq)
	if err != nil {
		slog.With(
			"tool", "vibexp_io_update_prompt",
			"user_id", userID,
			"team_id", teamID,
			"slug", params.Slug,
			"error", fmt.Sprintf("%+v", err),
		).Error("Failed to update prompt via MCP")

		return &mcp.CallToolResult{
			Content: []mcp.Content{&mcp.TextContent{Text: fmt.Sprintf("Failed to update prompt: %v", err)}},
			IsError: true,
		}, nil, nil
	}

	s.recordResourceWrite(ctx, userID, models.WriteActionUpdate, writtenPrompt(teamID, prompt))
	s.recordAuditWrite(ctx,
		s.auditUpdatedWrite(userID, teamID, resourceTypePrompt, prompt.ID, before, promptAuditState(prompt)))

	if s.metrics != nil {
		s.metrics.RecordMCPUpdatePrompt(ctx)
	}

	return marshalPromptWriteResult(s.config.Frontend.BaseURL, prompt)
}

// marshalPromptWriteResult builds the slim create/update response and marshals it
// to JSON text plus StructuredContent, mirroring the artifact write tools.
func marshalPromptWriteResult(baseURL string, prompt *models.Prompt) (*mcp.CallToolResult, any, error) {
	result := &promptWriteResponse{
		ID:      prompt.ID,
		Slug:    prompt.Slug,
		FullURL: buildPromptURL(baseURL, prompt.Slug),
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

// renderPrompt implements the render_prompt tool: it renders a live,
// MCP-exposed prompt by slug in the resolved team, substituting the given
// argument values for its placeholders. The rendered body is returned as the
// text content so a client can use it directly; the full render response
// (including any missing placeholders / warnings) is the structured content.
func (s *Server) renderPrompt(
	ctx context.Context,
	_ *mcp.CallToolRequest,
	params *RenderPromptParams,
	userID string,
) (*mcp.CallToolResult, any, error) {
	access, errResult := s.resolveTeam(ctx, userID, params.TeamID, "vibexp_io_render_prompt")
	if errResult != nil {
		return errResult, nil, nil
	}
	teamID := access.TeamID

	slug := strings.TrimSpace(params.Slug)
	if slug == "" {
		return mcpTextError("slug is required to render a prompt"), nil, nil
	}

	// render_prompt is the fallback for prompts eligible to be MCP primitives, so
	// it must honor the same gate: only live (not draft), MCP-exposed prompts are
	// renderable. This keeps mcp_expose=false (and drafts) out of MCP even though
	// the caller supplies an explicit slug.
	prompt, err := s.container.PromptService().GetPromptBySlug(userID, teamID, slug)
	if err != nil {
		slog.Error(
			"Failed to load prompt for render via MCP",
			"tool", "vibexp_io_render_prompt",
			"user_id", userID,
			"team_id", teamID,
			"prompt_slug", slug,
			"error", fmt.Sprintf("%+v", err),
		)
		return mcpTextError(fmt.Sprintf("Failed to render prompt: %v", err)), nil, nil
	}
	if !models.IsLiveStatus(models.StatusResourceTypePrompt, prompt.Status) || !prompt.MCPExpose {
		return mcpTextError(fmt.Sprintf(
			"prompt %q is not available for rendering: it must not be a draft and must be MCP-exposed (mcp_expose=true)", slug,
		)), nil, nil
	}

	rendered, err := s.container.PromptService().RenderPrompt(
		userID, teamID, slug, params.Arguments, services.RenderOptions{Strict: params.Strict},
	)
	if err != nil {
		var unresolved *services.ErrUnresolvedReferences
		if errors.As(err, &unresolved) {
			return mcpTextError(fmt.Sprintf(
				"Failed to render prompt: unresolved references (strict mode): %s",
				strings.Join(unresolved.Slugs, ", "),
			)), nil, nil
		}
		slog.Error(
			"Failed to render prompt via MCP",
			"tool", "vibexp_io_render_prompt",
			"user_id", userID,
			"team_id", teamID,
			"prompt_slug", slug,
			"error", fmt.Sprintf("%+v", err),
		)
		return mcpTextError(fmt.Sprintf("Failed to render prompt: %v", err)), nil, nil
	}

	return &mcp.CallToolResult{
		Content:           []mcp.Content{&mcp.TextContent{Text: rendered.RenderedBody}},
		StructuredContent: rendered,
	}, rendered, nil
}
