package server

import (
	"context"
	"errors"
	"strings"

	"github.com/google/uuid"

	apierrors "github.com/vibexp/vibexp/internal/errors"
	"github.com/vibexp/vibexp/internal/repositories"
	admingen "github.com/vibexp/vibexp/internal/server/gen/admin"
	organizationsgen "github.com/vibexp/vibexp/internal/server/gen/organizations"
	"github.com/vibexp/vibexp/internal/services"
)

// What an organization's administrators see of its shared teams and their
// projects (#1773): the organization's counterpart of
// /api/v1/admin/teams/{id}/config/* and /api/v1/admin/projects.
//
// The reads and their redaction are the admin handlers' own; the response types
// are the same Go types (oapi-codegen-organizations-overlay.yaml). What differs
// is the check in front, OrganizationTeamViewService, and that nothing about a
// team outside the organization is shown.

// adminReads gives access to the reads shared with the instance's admin views.
func (o *organizationsStrictServer) adminReads() *adminStrictServer {
	return &adminStrictServer{s: o.s}
}

// readTeamConfig checks that the caller may read the team's configuration, then
// reads it.
func readTeamConfig[T any](
	ctx context.Context, o *organizationsStrictServer, organizationID, teamID uuid.UUID, handler string,
	read func(ctx context.Context, handler, teamID string) (T, error),
) (T, error) {
	var none T
	userID, err := authedUserID(ctx)
	if err != nil {
		return none, err
	}
	if err := o.s.container.OrganizationTeamViewService().
		AuthorizeTeam(ctx, userID, organizationID.String(), teamID.String()); err != nil {
		return none, organizationTeamViewError(err)
	}
	return read(ctx, handler, teamID.String())
}

// GetOrganizationTeamSearchConfig handles
// GET /api/v1/organizations/{organization_id}/teams/{team_id}/config/search
func (o *organizationsStrictServer) GetOrganizationTeamSearchConfig(
	ctx context.Context, request organizationsgen.GetOrganizationTeamSearchConfigRequestObject,
) (organizationsgen.GetOrganizationTeamSearchConfigResponseObject, error) {
	config, err := readTeamConfig(ctx, o, request.OrganizationId, request.TeamId,
		"GetOrganizationTeamSearchConfig", o.adminReads().teamSearchConfig)
	if err != nil {
		return nil, err
	}
	return organizationsgen.GetOrganizationTeamSearchConfig200JSONResponse(config), nil
}

// GetOrganizationTeamAISummaryConfig handles
// GET /api/v1/organizations/{organization_id}/teams/{team_id}/config/ai-summary
func (o *organizationsStrictServer) GetOrganizationTeamAISummaryConfig(
	ctx context.Context, request organizationsgen.GetOrganizationTeamAISummaryConfigRequestObject,
) (organizationsgen.GetOrganizationTeamAISummaryConfigResponseObject, error) {
	config, err := readTeamConfig(ctx, o, request.OrganizationId, request.TeamId,
		"GetOrganizationTeamAISummaryConfig", o.adminReads().teamAISummaryConfig)
	if err != nil {
		return nil, err
	}
	return organizationsgen.GetOrganizationTeamAISummaryConfig200JSONResponse(config), nil
}

// GetOrganizationTeamFreshnessConfig handles
// GET /api/v1/organizations/{organization_id}/teams/{team_id}/config/freshness
func (o *organizationsStrictServer) GetOrganizationTeamFreshnessConfig(
	ctx context.Context, request organizationsgen.GetOrganizationTeamFreshnessConfigRequestObject,
) (organizationsgen.GetOrganizationTeamFreshnessConfigResponseObject, error) {
	config, err := readTeamConfig(ctx, o, request.OrganizationId, request.TeamId,
		"GetOrganizationTeamFreshnessConfig", o.adminReads().teamFreshnessConfig)
	if err != nil {
		return nil, err
	}
	return organizationsgen.GetOrganizationTeamFreshnessConfig200JSONResponse(config), nil
}

// GetOrganizationTeamArtifactTypes handles
// GET /api/v1/organizations/{organization_id}/teams/{team_id}/config/artifact-types
func (o *organizationsStrictServer) GetOrganizationTeamArtifactTypes(
	ctx context.Context, request organizationsgen.GetOrganizationTeamArtifactTypesRequestObject,
) (organizationsgen.GetOrganizationTeamArtifactTypesResponseObject, error) {
	config, err := readTeamConfig(ctx, o, request.OrganizationId, request.TeamId,
		"GetOrganizationTeamArtifactTypes", o.adminReads().teamArtifactTypes)
	if err != nil {
		return nil, err
	}
	return organizationsgen.GetOrganizationTeamArtifactTypes200JSONResponse(config), nil
}

// GetOrganizationTeamModelProviders handles
// GET /api/v1/organizations/{organization_id}/teams/{team_id}/config/model-providers
func (o *organizationsStrictServer) GetOrganizationTeamModelProviders(
	ctx context.Context, request organizationsgen.GetOrganizationTeamModelProvidersRequestObject,
) (organizationsgen.GetOrganizationTeamModelProvidersResponseObject, error) {
	config, err := readTeamConfig(ctx, o, request.OrganizationId, request.TeamId,
		"GetOrganizationTeamModelProviders", o.adminReads().teamModelProviders)
	if err != nil {
		return nil, err
	}
	return organizationsgen.GetOrganizationTeamModelProviders200JSONResponse(config), nil
}

// GetOrganizationTeamEmbeddingProviders handles
// GET /api/v1/organizations/{organization_id}/teams/{team_id}/config/embedding-providers
func (o *organizationsStrictServer) GetOrganizationTeamEmbeddingProviders(
	ctx context.Context, request organizationsgen.GetOrganizationTeamEmbeddingProvidersRequestObject,
) (organizationsgen.GetOrganizationTeamEmbeddingProvidersResponseObject, error) {
	config, err := readTeamConfig(ctx, o, request.OrganizationId, request.TeamId,
		"GetOrganizationTeamEmbeddingProviders", o.adminReads().teamEmbeddingProviders)
	if err != nil {
		return nil, err
	}
	return organizationsgen.GetOrganizationTeamEmbeddingProviders200JSONResponse(config), nil
}

// GetOrganizationTeamEmailProvider handles
// GET /api/v1/organizations/{organization_id}/teams/{team_id}/config/email-provider
func (o *organizationsStrictServer) GetOrganizationTeamEmailProvider(
	ctx context.Context, request organizationsgen.GetOrganizationTeamEmailProviderRequestObject,
) (organizationsgen.GetOrganizationTeamEmailProviderResponseObject, error) {
	config, err := readTeamConfig(ctx, o, request.OrganizationId, request.TeamId,
		"GetOrganizationTeamEmailProvider", o.adminReads().teamEmailProvider)
	if err != nil {
		return nil, err
	}
	return organizationsgen.GetOrganizationTeamEmailProvider200JSONResponse(config), nil
}

// GetOrganizationTeamGitHubConfig handles
// GET /api/v1/organizations/{organization_id}/teams/{team_id}/config/github
func (o *organizationsStrictServer) GetOrganizationTeamGitHubConfig(
	ctx context.Context, request organizationsgen.GetOrganizationTeamGitHubConfigRequestObject,
) (organizationsgen.GetOrganizationTeamGitHubConfigResponseObject, error) {
	config, err := readTeamConfig(ctx, o, request.OrganizationId, request.TeamId,
		"GetOrganizationTeamGitHubConfig", o.adminReads().teamGitHubConfig)
	if err != nil {
		return nil, err
	}
	return organizationsgen.GetOrganizationTeamGitHubConfig200JSONResponse(config), nil
}

// ListOrganizationTeamSettingsAudit handles
// GET /api/v1/organizations/{organization_id}/teams/{team_id}/config/settings-audit
func (o *organizationsStrictServer) ListOrganizationTeamSettingsAudit(
	ctx context.Context, request organizationsgen.ListOrganizationTeamSettingsAuditRequestObject,
) (organizationsgen.ListOrganizationTeamSettingsAuditResponseObject, error) {
	page, limit, err := boundSettingsAuditPaging(request.Params.Page, request.Params.Limit)
	if err != nil {
		return nil, err
	}
	audit, err := readTeamConfig(ctx, o, request.OrganizationId, request.TeamId, "ListOrganizationTeamSettingsAudit",
		func(ctx context.Context, handler, teamID string) (admingen.AdminTeamSettingsAuditListResponse, error) {
			return o.adminReads().teamSettingsAudit(ctx, handler, teamID, page, limit)
		})
	if err != nil {
		return nil, err
	}
	if err := o.hideForeignSources(ctx, request.OrganizationId.String(), audit.Entries); err != nil {
		return nil, err
	}
	return organizationsgen.ListOrganizationTeamSettingsAudit200JSONResponse(audit), nil
}

// hideForeignSources removes what identifies the source of a copied setting
// unless it came from a shared team of the organization: anything else could
// name a private workspace or another organization's team.
func (o *organizationsStrictServer) hideForeignSources(
	ctx context.Context, organizationID string, entries []admingen.AdminTeamSettingsAuditEntry,
) error {
	sources := make([]string, 0, len(entries))
	for i := range entries {
		if entries[i].SourceTeamId != nil {
			sources = append(sources, entries[i].SourceTeamId.String())
		}
	}
	shared, err := o.s.container.OrganizationTeamViewService().SharedTeams(ctx, organizationID, sources)
	if err != nil {
		return err
	}
	for i := range entries {
		entry := &entries[i]
		if entry.SourceTeamId != nil && shared[entry.SourceTeamId.String()] {
			continue
		}
		entry.SourceTeamId, entry.SourceTeamName, entry.SourceResourceId = nil, nil, nil
		delete(entry.Detail, "source_name")
		// A copy keeps its source's name unless it was given another.
		delete(entry.Detail, "created_name")
	}
	return nil
}

// ListOrganizationProjects handles GET /api/v1/organizations/{organization_id}/projects
func (o *organizationsStrictServer) ListOrganizationProjects(
	ctx context.Context, request organizationsgen.ListOrganizationProjectsRequestObject,
) (organizationsgen.ListOrganizationProjectsResponseObject, error) {
	userID, err := authedUserID(ctx)
	if err != nil {
		return nil, err
	}
	filters, err := toOrganizationProjectFilters(request.Params)
	if err != nil {
		return nil, err
	}
	list, err := o.s.container.OrganizationTeamViewService().
		ListProjects(ctx, userID, request.OrganizationId.String(), filters)
	if err != nil {
		return nil, organizationTeamViewError(err)
	}
	projects, err := toGenAdminProjectList(list)
	if err != nil {
		return nil, err
	}
	return organizationsgen.ListOrganizationProjects200JSONResponse(projects), nil
}

func toOrganizationProjectFilters(
	p organizationsgen.ListOrganizationProjectsParams,
) (repositories.AdminProjectFilters, error) {
	var filters repositories.AdminProjectFilters
	page, err := boundedParam("page", p.Page, 1, organizationListMaxPage)
	if err != nil {
		return filters, err
	}
	limit, err := boundedParam("limit", p.Limit, organizationListDefaultLimit, organizationListMaxLimit)
	if err != nil {
		return filters, err
	}
	filters.Page, filters.Limit = page, limit
	if p.Search != nil {
		search := strings.TrimSpace(*p.Search)
		filters.Search = &search
	}
	if p.TeamId != nil {
		teamID := p.TeamId.String()
		filters.TeamID = &teamID
	}
	if p.SortBy != nil {
		if err := validateAdminSortEnum("sort_by", string(*p.SortBy), p.SortBy.Valid()); err != nil {
			return filters, err
		}
		filters.SortBy = string(*p.SortBy)
	}
	if p.SortOrder != nil {
		if err := validateAdminSortEnum("sort_order", string(*p.SortOrder), p.SortOrder.Valid()); err != nil {
			return filters, err
		}
		filters.SortOrder = string(*p.SortOrder)
	}
	return filters, nil
}

// GetOrganizationProject handles
// GET /api/v1/organizations/{organization_id}/projects/{project_id}
func (o *organizationsStrictServer) GetOrganizationProject(
	ctx context.Context, request organizationsgen.GetOrganizationProjectRequestObject,
) (organizationsgen.GetOrganizationProjectResponseObject, error) {
	userID, err := authedUserID(ctx)
	if err != nil {
		return nil, err
	}
	detail, err := o.s.container.OrganizationTeamViewService().
		GetProject(ctx, userID, request.OrganizationId.String(), request.ProjectId.String())
	if err != nil {
		return nil, organizationTeamViewError(err)
	}
	project, err := toGenAdminProjectDetail(detail)
	if err != nil {
		return nil, err
	}
	return organizationsgen.GetOrganizationProject200JSONResponse{
		Id: project.Id, Name: project.Name, Slug: project.Slug, Team: project.Team, Owner: project.Owner,
		ResourceCounts: project.ResourceCounts, CreatedAt: project.CreatedAt, UpdatedAt: project.UpdatedAt,
	}, nil
}

// GetOrganizationProjectConfig handles
// GET /api/v1/organizations/{organization_id}/projects/{project_id}/config
func (o *organizationsStrictServer) GetOrganizationProjectConfig(
	ctx context.Context, request organizationsgen.GetOrganizationProjectConfigRequestObject,
) (organizationsgen.GetOrganizationProjectConfigResponseObject, error) {
	userID, err := authedUserID(ctx)
	if err != nil {
		return nil, err
	}
	rules, err := o.s.container.OrganizationTeamViewService().
		GetProjectConfig(ctx, userID, request.OrganizationId.String(), request.ProjectId.String())
	if err != nil {
		return nil, organizationTeamViewError(err)
	}
	config, err := toGenAdminProjectConfig(rules)
	if err != nil {
		return nil, err
	}
	return organizationsgen.GetOrganizationProjectConfig200JSONResponse(config), nil
}

// GetOrganizationProjectResourceCreationMetrics handles
// GET /api/v1/organizations/{organization_id}/projects/{project_id}/resource-creation-metrics
func (o *organizationsStrictServer) GetOrganizationProjectResourceCreationMetrics(
	ctx context.Context, request organizationsgen.GetOrganizationProjectResourceCreationMetricsRequestObject,
) (organizationsgen.GetOrganizationProjectResourceCreationMetricsResponseObject, error) {
	userID, err := authedUserID(ctx)
	if err != nil {
		return nil, err
	}
	granularity, err := adminGranularityParam(request.Params.Granularity)
	if err != nil {
		return nil, err
	}
	metrics, err := o.s.container.OrganizationTeamViewService().GetProjectCreationMetrics(ctx, userID,
		request.OrganizationId.String(), request.ProjectId.String(), services.AdminTimeseriesQuery{
			From: request.Params.From, To: request.Params.To, Granularity: granularity,
		})
	if err != nil {
		return nil, organizationTeamViewError(err)
	}
	return organizationsgen.GetOrganizationProjectResourceCreationMetrics200JSONResponse(
		toGenAdminProjectCreationMetrics(metrics),
	), nil
}

// GetOrganizationProjectResourceAccessMetrics handles
// GET /api/v1/organizations/{organization_id}/projects/{project_id}/resource-access-metrics
func (o *organizationsStrictServer) GetOrganizationProjectResourceAccessMetrics(
	ctx context.Context, request organizationsgen.GetOrganizationProjectResourceAccessMetricsRequestObject,
) (organizationsgen.GetOrganizationProjectResourceAccessMetricsResponseObject, error) {
	userID, err := authedUserID(ctx)
	if err != nil {
		return nil, err
	}
	granularity, err := adminGranularityParam(request.Params.Granularity)
	if err != nil {
		return nil, err
	}
	metrics, err := o.s.container.OrganizationTeamViewService().GetProjectAccessMetrics(ctx, userID,
		request.OrganizationId.String(), request.ProjectId.String(), services.AdminTimeseriesQuery{
			From: request.Params.From, To: request.Params.To, Granularity: granularity,
		})
	if err != nil {
		return nil, organizationTeamViewError(err)
	}
	return organizationsgen.GetOrganizationProjectResourceAccessMetrics200JSONResponse(
		o.adminReads().toGenAdminProjectAccessMetrics(metrics),
	), nil
}

// organizationTeamViewError maps the service's own errors, and leaves the rest
// to organizationMemberError.
func organizationTeamViewError(err error) error {
	var rangeErr *services.ErrAdminTimeseriesRange
	switch {
	case errors.As(err, &rangeErr):
		return apierrors.NewBadRequestError(rangeErr.Detail)
	case errors.Is(err, repositories.ErrTeamNotFound):
		return apierrors.NewResourceNotFoundError("team", "Team not found")
	case errors.Is(err, services.ErrOrganizationProjectNotFound):
		return apierrors.NewResourceNotFoundError("project", projectMsgNotFound)
	}
	return organizationMemberError(err)
}
