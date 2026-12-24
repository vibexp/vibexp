package server

import (
	"context"
	"strings"

	"github.com/google/uuid"
	openapi_types "github.com/oapi-codegen/runtime/types"

	"github.com/vibexp/vibexp/internal/models"
	"github.com/vibexp/vibexp/internal/repositories"
	organizationsgen "github.com/vibexp/vibexp/internal/server/gen/organizations"
)

// ListOrganizationTeams handles GET /api/v1/organizations/{organization_id}/teams
func (o *organizationsStrictServer) ListOrganizationTeams(
	ctx context.Context, request organizationsgen.ListOrganizationTeamsRequestObject,
) (organizationsgen.ListOrganizationTeamsResponseObject, error) {
	userID, err := authedUserID(ctx)
	if err != nil {
		return nil, err
	}
	page, err := boundedParam("page", request.Params.Page, 1, organizationListMaxPage)
	if err != nil {
		return nil, err
	}
	limit, err := boundedParam("limit", request.Params.Limit, organizationListDefaultLimit, organizationListMaxLimit)
	if err != nil {
		return nil, err
	}
	filter := repositories.OrganizationTeamFilter{Limit: limit, Offset: (page - 1) * limit}
	if request.Params.Search != nil {
		filter.Search = strings.TrimSpace(*request.Params.Search)
	}

	teams, total, err := o.s.container.TeamService().
		ListOrganizationTeams(ctx, userID, request.OrganizationId.String(), filter)
	if err != nil {
		return nil, organizationMemberError(err)
	}
	// Required array: never null.
	out := make([]organizationsgen.OrganizationTeam, 0, len(teams))
	for i := range teams {
		team, err := toGenOrganizationTeam(&teams[i])
		if err != nil {
			return nil, err
		}
		out = append(out, team)
	}
	return organizationsgen.ListOrganizationTeams200JSONResponse{
		Teams: out, TotalCount: total, Page: page, PerPage: limit, TotalPages: totalPagesFor(total, limit),
	}, nil
}

func toGenOrganizationTeam(t *models.OrganizationTeam) (organizationsgen.OrganizationTeam, error) {
	id, err := uuid.Parse(t.ID)
	if err != nil {
		return organizationsgen.OrganizationTeam{}, err
	}
	ownerID, err := uuid.Parse(t.OwnerID)
	if err != nil {
		return organizationsgen.OrganizationTeam{}, err
	}
	return organizationsgen.OrganizationTeam{
		Id:          id,
		Name:        t.Name,
		Slug:        t.Slug,
		Description: t.Description,
		Owner: organizationsgen.OrganizationTeamOwner{
			UserId: ownerID, Name: t.OwnerName, Email: openapi_types.Email(t.OwnerEmail),
		},
		MemberCount: t.MemberCount,
		CreatedAt:   t.CreatedAt,
		Permissions: toGenOrganizationTeamPermissions(t.Permissions),
	}, nil
}

// toGenOrganizationTeamPermissions never returns nil: the array is required.
func toGenOrganizationTeamPermissions(perms []string) []organizationsgen.OrganizationTeamPermissions {
	out := make([]organizationsgen.OrganizationTeamPermissions, 0, len(perms))
	for _, perm := range perms {
		out = append(out, organizationsgen.OrganizationTeamPermissions(perm))
	}
	return out
}
