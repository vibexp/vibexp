package server

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/google/uuid"

	apierrors "github.com/vibexp/vibexp/internal/errors"
	"github.com/vibexp/vibexp/internal/models"
	"github.com/vibexp/vibexp/internal/repositories"
	organizationsgen "github.com/vibexp/vibexp/internal/server/gen/organizations"
	"github.com/vibexp/vibexp/internal/services"
)

// The statuses and types an organization defines for all of its teams (#1760).
// The operations belong to the Organizations domain and are served by
// organizationsStrictServer.

// The collections, under /api/v1/organizations/{organization_id}.
const (
	organizationStatusesPath        = "/settings/statuses"
	organizationStatusesPromotePath = organizationStatusesPath + "/promote"
	organizationTypesPath           = "/settings/types"
	organizationTypesPromotePath    = organizationTypesPath + "/promote"
)

// organizationDefinitionResourceType is the body field naming the resource a
// status or type is for.
const organizationDefinitionResourceType = "resource_type"

// organizationDefinitionBody names the fields of the status and type request
// bodies, for requireCompleteBody: create and rename require every field and
// reject unknown keys, while promote requires resource_type/slug and accepts
// optional name.
func organizationDefinitionBody(r *http.Request) (completeBody, bool) {
	path := completeBodyPath(r)
	switch r.Method {
	case http.MethodPost:
		if strings.HasSuffix(path, organizationStatusesPath) || strings.HasSuffix(path, organizationTypesPath) {
			return completeBody{required: []string{organizationDefinitionResourceType, "slug", auditFieldName}}, true
		}
		if strings.HasSuffix(path, organizationStatusesPromotePath) ||
			strings.HasSuffix(path, organizationTypesPromotePath) {
			return completeBody{
				required: []string{organizationDefinitionResourceType, "slug"},
				optional: []string{auditFieldName},
			}, true
		}
	case http.MethodPatch:
		if strings.Contains(path, organizationStatusesPath+"/") {
			return completeBody{required: []string{auditFieldName}}, true
		}
	}
	return completeBody{}, false
}

// ListOrganizationStatuses handles
// GET /api/v1/organizations/{organization_id}/settings/statuses
func (o *organizationsStrictServer) ListOrganizationStatuses(
	ctx context.Context, request organizationsgen.ListOrganizationStatusesRequestObject,
) (organizationsgen.ListOrganizationStatusesResponseObject, error) {
	userID, err := authedUserID(ctx)
	if err != nil {
		return nil, err
	}
	items, err := o.s.container.OrganizationStatusService().List(
		ctx, userID, request.OrganizationId.String(), string(request.Params.ResourceType))
	if err != nil {
		return nil, organizationDefinitionError(err)
	}
	// Required array: never null.
	statuses := make([]organizationsgen.StatusDefinition, 0, len(items))
	for i := range items {
		status, err := toGenOrganizationStatus(&items[i])
		if err != nil {
			return nil, err
		}
		statuses = append(statuses, status)
	}
	return organizationsgen.ListOrganizationStatuses200JSONResponse{Statuses: statuses}, nil
}

// CreateOrganizationStatus handles
// POST /api/v1/organizations/{organization_id}/settings/statuses
func (o *organizationsStrictServer) CreateOrganizationStatus(
	ctx context.Context, request organizationsgen.CreateOrganizationStatusRequestObject,
) (organizationsgen.CreateOrganizationStatusResponseObject, error) {
	userID, err := authedUserID(ctx)
	if err != nil {
		return nil, err
	}
	if request.Body == nil {
		return nil, apierrors.NewBadRequestError(completeBodyMsgRequired)
	}
	created, err := o.s.container.OrganizationStatusService().Create(ctx, services.CreateOrganizationStatusParams{
		OrganizationID: request.OrganizationId.String(),
		UserID:         userID,
		ResourceType:   string(request.Body.ResourceType),
		Slug:           request.Body.Slug,
		Name:           request.Body.Name,
	})
	if err != nil {
		return nil, organizationDefinitionError(err)
	}
	status, err := toGenOrganizationStatus(created)
	if err != nil {
		return nil, err
	}
	return organizationsgen.CreateOrganizationStatus201JSONResponse(status), nil
}

// UpdateOrganizationStatus handles
// PATCH /api/v1/organizations/{organization_id}/settings/statuses/{id}
func (o *organizationsStrictServer) UpdateOrganizationStatus(
	ctx context.Context, request organizationsgen.UpdateOrganizationStatusRequestObject,
) (organizationsgen.UpdateOrganizationStatusResponseObject, error) {
	userID, err := authedUserID(ctx)
	if err != nil {
		return nil, err
	}
	if request.Body == nil {
		return nil, apierrors.NewBadRequestError(completeBodyMsgRequired)
	}
	renamed, err := o.s.container.OrganizationStatusService().Rename(
		ctx, userID, request.OrganizationId.String(), request.Id.String(), request.Body.Name)
	if err != nil {
		return nil, organizationDefinitionError(err)
	}
	status, err := toGenOrganizationStatus(renamed)
	if err != nil {
		return nil, err
	}
	return organizationsgen.UpdateOrganizationStatus200JSONResponse(status), nil
}

// DeleteOrganizationStatus handles
// DELETE /api/v1/organizations/{organization_id}/settings/statuses/{id}
func (o *organizationsStrictServer) DeleteOrganizationStatus(
	ctx context.Context, request organizationsgen.DeleteOrganizationStatusRequestObject,
) (organizationsgen.DeleteOrganizationStatusResponseObject, error) {
	userID, err := authedUserID(ctx)
	if err != nil {
		return nil, err
	}
	deletion, err := o.s.container.OrganizationStatusService().Delete(
		ctx, userID, request.OrganizationId.String(), request.Id.String())
	if err != nil {
		return nil, organizationDefinitionError(err)
	}
	return organizationsgen.DeleteOrganizationStatus200JSONResponse{
		ReassignedCount: deletion.ReassignedCount,
		ReassignedTo:    deletion.ReassignedTo,
	}, nil
}

// ListOrganizationTypes handles
// GET /api/v1/organizations/{organization_id}/settings/types
func (o *organizationsStrictServer) ListOrganizationTypes(
	ctx context.Context, request organizationsgen.ListOrganizationTypesRequestObject,
) (organizationsgen.ListOrganizationTypesResponseObject, error) {
	userID, err := authedUserID(ctx)
	if err != nil {
		return nil, err
	}
	items, err := o.s.container.OrganizationTypeService().List(
		ctx, userID, request.OrganizationId.String(), request.Params.ResourceType)
	if err != nil {
		return nil, organizationDefinitionError(err)
	}
	// Required array: never null.
	types := make([]organizationsgen.Type, 0, len(items))
	for i := range items {
		item, err := toGenOrganizationType(&items[i])
		if err != nil {
			return nil, err
		}
		types = append(types, item)
	}
	return organizationsgen.ListOrganizationTypes200JSONResponse{Types: types, TotalCount: len(types)}, nil
}

// CreateOrganizationType handles
// POST /api/v1/organizations/{organization_id}/settings/types
func (o *organizationsStrictServer) CreateOrganizationType(
	ctx context.Context, request organizationsgen.CreateOrganizationTypeRequestObject,
) (organizationsgen.CreateOrganizationTypeResponseObject, error) {
	userID, err := authedUserID(ctx)
	if err != nil {
		return nil, err
	}
	if request.Body == nil {
		return nil, apierrors.NewBadRequestError(completeBodyMsgRequired)
	}
	created, err := o.s.container.OrganizationTypeService().Create(ctx, services.CreateOrganizationTypeParams{
		OrganizationID: request.OrganizationId.String(),
		UserID:         userID,
		ResourceType:   request.Body.ResourceType,
		Slug:           request.Body.Slug,
		Name:           request.Body.Name,
	})
	if err != nil {
		return nil, organizationDefinitionError(err)
	}
	item, err := toGenOrganizationType(created)
	if err != nil {
		return nil, err
	}
	return organizationsgen.CreateOrganizationType201JSONResponse(item), nil
}

// DeleteOrganizationType handles
// DELETE /api/v1/organizations/{organization_id}/settings/types/{id}
func (o *organizationsStrictServer) DeleteOrganizationType(
	ctx context.Context, request organizationsgen.DeleteOrganizationTypeRequestObject,
) (organizationsgen.DeleteOrganizationTypeResponseObject, error) {
	userID, err := authedUserID(ctx)
	if err != nil {
		return nil, err
	}
	if err := o.s.container.OrganizationTypeService().Delete(
		ctx, userID, request.OrganizationId.String(), request.Id.String()); err != nil {
		return nil, organizationDefinitionError(err)
	}
	return organizationsgen.DeleteOrganizationType204Response{}, nil
}

// PreviewPromoteOrganizationStatus handles
// GET /api/v1/organizations/{organization_id}/settings/statuses/promote-preview
func (o *organizationsStrictServer) PreviewPromoteOrganizationStatus(
	ctx context.Context, request organizationsgen.PreviewPromoteOrganizationStatusRequestObject,
) (organizationsgen.PreviewPromoteOrganizationStatusResponseObject, error) {
	userID, err := authedUserID(ctx)
	if err != nil {
		return nil, err
	}
	preview, err := o.s.container.OrganizationStatusService().PreviewPromote(
		ctx, userID, request.OrganizationId.String(), string(request.Params.ResourceType), request.Params.Slug)
	if err != nil {
		return nil, organizationDefinitionError(err)
	}
	body, err := toGenPromoteDefinitionPreview(preview)
	if err != nil {
		return nil, err
	}
	return organizationsgen.PreviewPromoteOrganizationStatus200JSONResponse(body), nil
}

// PromoteOrganizationStatus handles
// POST /api/v1/organizations/{organization_id}/settings/statuses/promote
func (o *organizationsStrictServer) PromoteOrganizationStatus(
	ctx context.Context, request organizationsgen.PromoteOrganizationStatusRequestObject,
) (organizationsgen.PromoteOrganizationStatusResponseObject, error) {
	userID, err := authedUserID(ctx)
	if err != nil {
		return nil, err
	}
	if request.Body == nil {
		return nil, apierrors.NewBadRequestError(completeBodyMsgRequired)
	}
	promoted, err := o.s.container.OrganizationStatusService().Promote(ctx, services.PromoteOrganizationStatusParams{
		OrganizationID: request.OrganizationId.String(),
		UserID:         userID,
		ResourceType:   string(request.Body.ResourceType),
		Slug:           request.Body.Slug,
		Name:           request.Body.Name,
	})
	if err != nil {
		return nil, organizationDefinitionError(err)
	}
	status, err := toGenOrganizationStatus(promoted.Status)
	if err != nil {
		return nil, err
	}
	return organizationsgen.PromoteOrganizationStatus201JSONResponse{
		Status:                status,
		PromotedTeamsCount:    promoted.PromotedTeamsCount,
		AffectedResourceCount: promoted.AffectedResourceCount,
	}, nil
}

// PreviewPromoteOrganizationType handles
// GET /api/v1/organizations/{organization_id}/settings/types/promote-preview
func (o *organizationsStrictServer) PreviewPromoteOrganizationType(
	ctx context.Context, request organizationsgen.PreviewPromoteOrganizationTypeRequestObject,
) (organizationsgen.PreviewPromoteOrganizationTypeResponseObject, error) {
	userID, err := authedUserID(ctx)
	if err != nil {
		return nil, err
	}
	preview, err := o.s.container.OrganizationTypeService().PreviewPromote(
		ctx, userID, request.OrganizationId.String(), request.Params.ResourceType, request.Params.Slug)
	if err != nil {
		return nil, organizationDefinitionError(err)
	}
	body, err := toGenPromoteDefinitionPreview(preview)
	if err != nil {
		return nil, err
	}
	return organizationsgen.PreviewPromoteOrganizationType200JSONResponse(body), nil
}

// PromoteOrganizationType handles
// POST /api/v1/organizations/{organization_id}/settings/types/promote
func (o *organizationsStrictServer) PromoteOrganizationType(
	ctx context.Context, request organizationsgen.PromoteOrganizationTypeRequestObject,
) (organizationsgen.PromoteOrganizationTypeResponseObject, error) {
	userID, err := authedUserID(ctx)
	if err != nil {
		return nil, err
	}
	if request.Body == nil {
		return nil, apierrors.NewBadRequestError(completeBodyMsgRequired)
	}
	promoted, err := o.s.container.OrganizationTypeService().Promote(ctx, services.PromoteOrganizationTypeParams{
		OrganizationID: request.OrganizationId.String(),
		UserID:         userID,
		ResourceType:   request.Body.ResourceType,
		Slug:           request.Body.Slug,
		Name:           request.Body.Name,
	})
	if err != nil {
		return nil, organizationDefinitionError(err)
	}
	item, err := toGenOrganizationType(promoted.Type)
	if err != nil {
		return nil, err
	}
	return organizationsgen.PromoteOrganizationType201JSONResponse{
		Type:                  item,
		PromotedTeamsCount:    promoted.PromotedTeamsCount,
		AffectedResourceCount: promoted.AffectedResourceCount,
	}, nil
}

func toGenPromoteDefinitionPreview(
	preview *models.PromoteOrganizationDefinitionPreview,
) (organizationsgen.PromoteOrganizationDefinitionPreview, error) {
	distinct := make([]string, 0, len(preview.DistinctNames))
	distinct = append(distinct, preview.DistinctNames...)
	teams := make([]organizationsgen.PromoteDefinitionAffectedTeam, 0, len(preview.AffectedTeams))
	for i := range preview.AffectedTeams {
		item := preview.AffectedTeams[i]
		teamID, err := uuid.Parse(item.TeamID)
		if err != nil {
			return organizationsgen.PromoteOrganizationDefinitionPreview{},
				fmt.Errorf("affected team id %q is not a UUID: %w", item.TeamID, err)
		}
		defID, err := uuid.Parse(item.DefinitionID)
		if err != nil {
			return organizationsgen.PromoteOrganizationDefinitionPreview{},
				fmt.Errorf("affected definition id %q is not a UUID: %w", item.DefinitionID, err)
		}
		teams = append(teams, organizationsgen.PromoteDefinitionAffectedTeam{
			TeamId:        teamID,
			TeamName:      item.TeamName,
			DefinitionId:  defID,
			CurrentName:   item.CurrentName,
			ResourceCount: item.ResourceCount,
		})
	}
	return organizationsgen.PromoteOrganizationDefinitionPreview{
		ResourceType:       preview.ResourceType,
		Slug:               preview.Slug,
		SuggestedName:      preview.SuggestedName,
		HasNameConflict:    preview.HasNameConflict,
		DistinctNames:      distinct,
		TotalResourceCount: preview.TotalResourceCount,
		AffectedTeams:      teams,
	}, nil
}

// toGenOrganizationStatus converts a status to the spec type. A system status
// has no id and no timestamps, so those keys are omitted for it.
func toGenOrganizationStatus(item *services.ManagedStatus) (organizationsgen.StatusDefinition, error) {
	status := organizationsgen.StatusDefinition{
		ResourceType: organizationsgen.StatusResourceType(item.ResourceType),
		Slug:         item.Slug,
		Name:         item.Name,
		IsSystem:     item.IsSystem,
		Source:       organizationsgen.DefinitionSource(item.Source),
		IsLive:       item.IsLive,
		UsageCount:   item.UsageCount,
		CreatedAt:    item.CreatedAt,
		UpdatedAt:    item.UpdatedAt,
	}
	if item.ID != nil {
		id, err := uuid.Parse(*item.ID)
		if err != nil {
			return organizationsgen.StatusDefinition{}, fmt.Errorf("status id %q is not a UUID: %w", *item.ID, err)
		}
		status.Id = &id
	}
	return status, nil
}

// toGenOrganizationType converts a type to the spec type. Neither a system type
// nor an organization's has a team.
func toGenOrganizationType(item *models.Type) (organizationsgen.Type, error) {
	id, err := uuid.Parse(item.ID)
	if err != nil {
		return organizationsgen.Type{}, fmt.Errorf("type id %q is not a UUID: %w", item.ID, err)
	}
	return organizationsgen.Type{
		Id:           id,
		ResourceType: item.ResourceType,
		Slug:         item.Slug,
		Name:         item.Name,
		IsSystem:     item.IsSystem,
		Source:       organizationsgen.DefinitionSource(item.Source()),
		CreatedAt:    item.CreatedAt,
	}, nil
}

// organizationDefinitionError maps an error of the organization status and type
// services to its documented response. What is wrong with the definition itself
// is worded as on the team endpoints.
func organizationDefinitionError(err error) error {
	var usedByTeams *repositories.SlugUsedByTeamsError
	var locked *repositories.LockedResourcesCountError
	switch {
	case errors.As(err, &usedByTeams):
		return apierrors.NewResourceExistsError("", slugUsedByTeamsDetail(usedByTeams))
	case errors.As(err, &locked):
		return apierrors.NewHasLockedResourcesCountError(lockedCountDetail(locked), locked.Count)
	case errors.Is(err, services.ErrOrganizationNotFound), errors.Is(err, services.ErrPermissionDenied):
		return organizationSettingsError(err)
	case errors.Is(err, services.ErrOrganizationStatusLimitReached),
		errors.Is(err, repositories.ErrDefinitionPromotionNameRequired):
		return apierrors.NewBadRequestError(err.Error())
	}
	if apiErr := statusesClientError(err); apiErr != nil {
		return apiErr
	}
	if apiErr := typesClientError(err); apiErr != nil {
		return apiErr
	}
	return err
}

// slugUsedByTeamsDetail names the teams that already use a slug.
func slugUsedByTeamsDetail(err *repositories.SlugUsedByTeamsError) string {
	teams := strings.Join(err.TeamNames, ", ")
	if more := err.TeamCount - len(err.TeamNames); more > 0 {
		teams = fmt.Sprintf("%s and %d more", teams, more)
	}
	return "This slug is already used by teams of the organization: " + teams +
		". Promote it to the organization instead, or choose another slug."
}

// lockedCountDetail says how many locked resources prevent a delete.
func lockedCountDetail(err *repositories.LockedResourcesCountError) string {
	use := "use this status"
	if errors.Is(err, repositories.ErrTypeUsedByLockedResource) {
		use = "use this type"
	}
	return fmt.Sprintf("Locked resources in the organization's teams %s (%d), so it cannot be deleted. "+
		"They have to be unlocked first. The number includes private workspaces.", use, err.Count)
}
