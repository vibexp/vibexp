package server

import (
	"context"
	"errors"

	"github.com/google/uuid"
	openapi_types "github.com/oapi-codegen/runtime/types"

	apierrors "github.com/vibexp/vibexp/internal/errors"
	"github.com/vibexp/vibexp/internal/models"
	"github.com/vibexp/vibexp/internal/repositories"
	organizationsgen "github.com/vibexp/vibexp/internal/server/gen/organizations"
	"github.com/vibexp/vibexp/internal/services"
)

// Intra-organization team sharing endpoints (#1705).

const organizationTeamSharingPathSuffix = "/sharing"

var organizationTeamSharingBody = completeBody{
	required: []string{"mode"},
	optional: []string{"target_team_ids"},
}

// GetOrganizationTeamSharing handles
// GET /api/v1/organizations/{organization_id}/teams/{team_id}/sharing
func (o *organizationsStrictServer) GetOrganizationTeamSharing(
	ctx context.Context, request organizationsgen.GetOrganizationTeamSharingRequestObject,
) (organizationsgen.GetOrganizationTeamSharingResponseObject, error) {
	userID, err := authedUserID(ctx)
	if err != nil {
		return nil, err
	}
	sharing, err := o.s.container.OrganizationTeamSharingService().
		Get(ctx, userID, request.OrganizationId.String(), request.TeamId.String())
	if err != nil {
		return nil, organizationTeamSharingError(err)
	}
	out, err := toGenOrganizationTeamSharing(sharing)
	if err != nil {
		return nil, err
	}
	return organizationsgen.GetOrganizationTeamSharing200JSONResponse(out), nil
}

// UpdateOrganizationTeamSharing handles
// PUT /api/v1/organizations/{organization_id}/teams/{team_id}/sharing
func (o *organizationsStrictServer) UpdateOrganizationTeamSharing(
	ctx context.Context, request organizationsgen.UpdateOrganizationTeamSharingRequestObject,
) (organizationsgen.UpdateOrganizationTeamSharingResponseObject, error) {
	userID, err := authedUserID(ctx)
	if err != nil {
		return nil, err
	}
	if request.Body == nil {
		return nil, apierrors.NewBadRequestError(completeBodyMsgRequired)
	}
	if !request.Body.Mode.Valid() {
		return nil, apierrors.NewBadRequestError(services.ErrTeamSharingInvalidMode.Error())
	}
	var targetTeamIDs []string
	if request.Body.TargetTeamIds != nil {
		targetTeamIDs = make([]string, 0, len(*request.Body.TargetTeamIds))
		for _, id := range *request.Body.TargetTeamIds {
			targetTeamIDs = append(targetTeamIDs, id.String())
		}
	}
	sharing, err := o.s.container.OrganizationTeamSharingService().Update(
		ctx, userID, request.OrganizationId.String(), request.TeamId.String(),
		models.TeamSharingMode(request.Body.Mode), targetTeamIDs,
	)
	if err != nil {
		return nil, organizationTeamSharingError(err)
	}
	out, err := toGenOrganizationTeamSharing(sharing)
	if err != nil {
		return nil, err
	}
	return organizationsgen.UpdateOrganizationTeamSharing200JSONResponse(out), nil
}

// teamSharingBadRequests maps domain validation errors to 400 Bad Request messages.
var teamSharingBadRequests = []struct {
	err     error
	message string
}{
	{services.ErrTeamSharingInvalidMode, "mode must be off, all, or selected"},
	{services.ErrTeamSharingTargetsNotAllowed, "target_team_ids must be empty unless mode is selected"},
	{services.ErrTeamSharingTargetsRequired, "target_team_ids must name at least one team when mode is selected"},
	{services.ErrTeamSharingDuplicateTargets, "target_team_ids must not contain duplicate team IDs"},
	{services.ErrTeamSharingSelfTarget, "A team cannot be shared with itself"},
	{services.ErrTeamSharingPersonalSource, "A personal workspace cannot be shared"},
	{services.ErrTeamSharingPersonalTarget, "A personal workspace cannot be a sharing target"},
	{services.ErrTeamSharingTargetNotFound, "Every target team must belong to this organization"},
	{
		services.ErrTeamSharingLegacyEmbeddingProv,
		"Cannot enable sharing while the source team or a receiving team still uses a legacy team-level " +
			"embedding provider. Switch those teams to the organization embedding provider first.",
	},
}

func organizationTeamSharingError(err error) error {
	if errors.Is(err, repositories.ErrTeamNotFound) {
		return apierrors.NewResourceNotFoundError("team", "Team not found")
	}
	for _, bad := range teamSharingBadRequests {
		if errors.Is(err, bad.err) {
			return apierrors.NewBadRequestError(bad.message)
		}
	}
	return organizationMemberError(err)
}

func toGenOrganizationTeamSharing(s *models.TeamSharing) (organizationsgen.OrganizationTeamSharing, error) {
	teamID, err := uuid.Parse(s.TeamID)
	if err != nil {
		return organizationsgen.OrganizationTeamSharing{}, err
	}
	// Required array: never null.
	targets := make([]openapi_types.UUID, 0, len(s.TargetTeamIDs))
	for _, raw := range s.TargetTeamIDs {
		parsed, err := uuid.Parse(raw)
		if err != nil {
			return organizationsgen.OrganizationTeamSharing{}, err
		}
		targets = append(targets, parsed)
	}
	return organizationsgen.OrganizationTeamSharing{
		TeamId:        teamID,
		Mode:          organizationsgen.TeamSharingMode(s.Mode),
		TargetTeamIds: targets,
	}, nil
}
