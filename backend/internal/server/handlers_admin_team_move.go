package server

import (
	"context"
	"errors"

	"github.com/google/uuid"
	openapi_types "github.com/oapi-codegen/runtime/types"

	apierrors "github.com/vibexp/vibexp/internal/errors"
	"github.com/vibexp/vibexp/internal/models"
	"github.com/vibexp/vibexp/internal/repositories"
	admingen "github.com/vibexp/vibexp/internal/server/gen/admin"
	"github.com/vibexp/vibexp/internal/services"
)

// MoveAdminOrganizationTeam handles
// POST /api/v1/admin/organizations/{organization_id}/teams/{team_id}/move
func (a *adminStrictServer) MoveAdminOrganizationTeam(
	ctx context.Context, request admingen.MoveAdminOrganizationTeamRequestObject,
) (admingen.MoveAdminOrganizationTeamResponseObject, error) {
	const handler = "MoveAdminOrganizationTeam"
	body := request.Body
	if body == nil {
		return nil, apierrors.NewBadRequestError(msgRequestBodyRequired)
	}
	move := services.AdminTeamMove{
		TeamID: request.TeamId.String(), FromOrganizationID: request.OrganizationId.String(),
		ToOrganizationID: body.DestinationOrganizationId.String(),
		DryRun:           body.DryRun != nil && *body.DryRun,
	}
	if body.OwnerUserId != nil {
		move.NewOwnerID = body.OwnerUserId.String()
	}
	if body.Slug != nil {
		move.Slug = *body.Slug
		if len(move.Slug) > models.MaxTeamSlugLength || !adminOrganizationSlugRE.MatchString(move.Slug) ||
			move.Slug == models.PersonalTeamSlug {
			return nil, apierrors.NewBadRequestError("slug must have 1 to 50 lowercase letters, digits and " +
				"single hyphens between them, and must not be " + models.PersonalTeamSlug)
		}
	}
	moved, err := a.s.container.AdminOrganizationService().MoveTeam(ctx, a.actingAdminID(ctx), move)
	if err != nil {
		return nil, a.adminOrganizationError(handler, err)
	}
	out, err := toGenTeamMoveReport(move, moved)
	if err != nil {
		return nil, a.logConversionFailure(handler, err)
	}
	return admingen.MoveAdminOrganizationTeam200JSONResponse(out), nil
}

// teamMoveRefusals are the texts of the 409 responses.
var teamMoveRefusals = []struct {
	err     error
	message string
}{
	{repositories.ErrTeamSlugTaken, "A team of the destination already has this slug. Send another one as slug"},
	{repositories.ErrTeamMoveOrganizationSuspended, "A team cannot be moved from or to a suspended organization"},
	{repositories.ErrTeamMovePrivateWorkspace, "A private workspace cannot be moved"},
	{repositories.ErrTeamMoveHasActiveShares, "This team has active team shares. Remove its shares before moving it"},
	{services.ErrTeamMoveSameOrganization, "The team is in this organization already"},
	{services.ErrTeamMoveNobodyStays, "No member of the team is in the destination. " +
		"Add at least one of them to the destination first"},
	{services.ErrTeamMoveOwnerNeeded, "The owner and all admins of the team would lose access. " +
		"Name a member who stays as owner_user_id"},
	{services.ErrTeamMoveOwnerNotStaying, "The new owner has to be a member of the team who is in the destination"},
	{services.ErrTeamMoveOwnerStays, "The owner is in the destination and stays the owner"},
}

// teamMoveError returns nil for an error that is not about moving a team.
func teamMoveError(err error) error {
	switch {
	case errors.Is(err, repositories.ErrTeamNotFound):
		return apierrors.NewResourceNotFoundError("team", "Team not found")
	case errors.Is(err, repositories.ErrTeamMoveDestinationNotFound):
		return apierrors.NewResourceNotFoundError("organization", "Destination organization not found")
	}
	for _, refusal := range teamMoveRefusals {
		if errors.Is(err, refusal.err) {
			return adminConflictError(refusal.message)
		}
	}
	return nil
}

func toGenTeamMoveReport(move services.AdminTeamMove, moved *models.TeamMove) (admingen.AdminTeamMoveReport, error) {
	out := admingen.AdminTeamMoveReport{
		DryRun: move.DryRun, TeamName: moved.TeamName, TeamSlug: moved.TeamSlug,
		OwnerChanged: moved.OwnerID != moved.PreviousOwnerID,
		// Required arrays: never null.
		Members:                      []admingen.AdminTeamMovePerson{},
		MembersLosingAccess:          []admingen.AdminTeamMovePerson{},
		CopiedStatuses:               toGenTeamMoveDefinitions(moved.Statuses),
		CopiedTypes:                  toGenTeamMoveDefinitions(moved.Types),
		InactiveSettings:             make([]string, 0, len(moved.SettingsInactive)),
		AiSummaryProviderCleared:     moved.AISummaryProviderCleared,
		InvitationsChanged:           moved.InvitationsChanged,
		MembersNeedingNewCredentials: moved.MembersWithOldCredentials,
		Search:                       admingen.AdminTeamMoveReportSearch(moved.Search),
	}
	for id, field := range map[string]*openapi_types.UUID{
		move.TeamID: &out.TeamId, move.ToOrganizationID: &out.OrganizationId, moved.OwnerID: &out.OwnerUserId,
	} {
		parsed, err := uuid.Parse(id)
		if err != nil {
			return out, err
		}
		*field = parsed
	}
	for _, member := range moved.Members {
		userID, err := uuid.Parse(member.UserID)
		if err != nil {
			return out, err
		}
		person := admingen.AdminTeamMovePerson{
			UserId: userID, Email: openapi_types.Email(member.Email), Name: member.Name,
			Role: admingen.AdminTeamMovePersonRole(member.Role),
		}
		if member.Stays {
			out.Members = append(out.Members, person)
		} else {
			out.MembersLosingAccess = append(out.MembersLosingAccess, person)
		}
	}
	for _, group := range moved.SettingsInactive {
		out.InactiveSettings = append(out.InactiveSettings, string(group))
	}
	return out, nil
}

func toGenTeamMoveDefinitions(definitions []models.TeamMoveDefinition) []admingen.AdminTeamMoveDefinition {
	out := make([]admingen.AdminTeamMoveDefinition, 0, len(definitions))
	for _, d := range definitions {
		out = append(out, admingen.AdminTeamMoveDefinition{ResourceType: d.ResourceType, Slug: d.Slug, Name: d.Name})
	}
	return out
}
