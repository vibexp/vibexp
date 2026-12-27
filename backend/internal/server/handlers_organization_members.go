package server

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"unicode/utf8"

	"github.com/google/uuid"
	openapi_types "github.com/oapi-codegen/runtime/types"

	apierrors "github.com/vibexp/vibexp/internal/errors"
	"github.com/vibexp/vibexp/internal/models"
	"github.com/vibexp/vibexp/internal/repositories"
	organizationsgen "github.com/vibexp/vibexp/internal/server/gen/organizations"
	"github.com/vibexp/vibexp/internal/services"
)

// Bounds of paging an organization's lists, as documented in the spec.
const (
	organizationListDefaultLimit = 20
	organizationListMaxLimit     = 100
	organizationListMaxPage      = 1000000
)

// ListOrganizationMembers handles GET /api/v1/organizations/{organization_id}/members
func (o *organizationsStrictServer) ListOrganizationMembers(
	ctx context.Context, request organizationsgen.ListOrganizationMembersRequestObject,
) (organizationsgen.ListOrganizationMembersResponseObject, error) {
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
	filter := repositories.OrganizationMemberFilter{Limit: limit, Offset: (page - 1) * limit}
	if request.Params.Search != nil {
		filter.Search = strings.TrimSpace(*request.Params.Search)
	}
	if status := request.Params.Status; status != nil {
		if !status.Valid() {
			return nil, apierrors.NewBadRequestError("status must be active or removed")
		}
		filter.Removed = *status == organizationsgen.OrganizationMemberStatusRemoved
	}

	members, total, err := o.s.container.OrganizationMemberService().
		ListMembers(ctx, userID, request.OrganizationId.String(), filter)
	if err != nil {
		return nil, organizationMemberError(err)
	}
	// Required array: never null.
	out := make([]organizationsgen.OrganizationMember, 0, len(members))
	for i := range members {
		member, err := toGenOrganizationMember(&members[i])
		if err != nil {
			return nil, err
		}
		out = append(out, member)
	}
	return organizationsgen.ListOrganizationMembers200JSONResponse{
		Members: out, TotalCount: total, Page: page, PerPage: limit, TotalPages: totalPagesFor(total, limit),
	}, nil
}

// boundedParam returns an optional paging parameter, or a 400 naming the range
// when it is outside 1..maximum.
func boundedParam(name string, value *int, fallback, maximum int) (int, error) {
	if value == nil {
		return fallback, nil
	}
	return checkBounded(*value, maximum, fmt.Sprintf("%s must be between 1 and %d", name, maximum))
}

// UpdateOrganizationMemberRole handles
// PATCH /api/v1/organizations/{organization_id}/members/{user_id}
func (o *organizationsStrictServer) UpdateOrganizationMemberRole(
	ctx context.Context, request organizationsgen.UpdateOrganizationMemberRoleRequestObject,
) (organizationsgen.UpdateOrganizationMemberRoleResponseObject, error) {
	userID, err := authedUserID(ctx)
	if err != nil {
		return nil, err
	}
	if request.Body == nil || !request.Body.Role.Valid() {
		return nil, apierrors.NewBadRequestError("role must be owner, admin or member")
	}
	member, err := o.s.container.OrganizationMemberService().UpdateRole(ctx, userID,
		request.OrganizationId.String(), request.UserId.String(), models.OrganizationRole(request.Body.Role))
	if err != nil {
		return nil, organizationMemberError(err)
	}
	out, err := toGenOrganizationMember(member)
	if err != nil {
		return nil, err
	}
	return organizationsgen.UpdateOrganizationMemberRole200JSONResponse(out), nil
}

// RemoveOrganizationMember handles
// DELETE /api/v1/organizations/{organization_id}/members/{user_id}
func (o *organizationsStrictServer) RemoveOrganizationMember(
	ctx context.Context, request organizationsgen.RemoveOrganizationMemberRequestObject,
) (organizationsgen.RemoveOrganizationMemberResponseObject, error) {
	userID, err := authedUserID(ctx)
	if err != nil {
		return nil, err
	}
	teamOwnerID := ""
	if request.Params.NewTeamOwnerId != nil {
		teamOwnerID = request.Params.NewTeamOwnerId.String()
	}
	err = o.s.container.OrganizationMemberService().RemoveMember(ctx, userID,
		request.OrganizationId.String(), request.UserId.String(), teamOwnerID)
	if err != nil {
		return nil, organizationMemberError(err)
	}
	return organizationsgen.RemoveOrganizationMember204Response{}, nil
}

// RestoreOrganizationMember handles
// POST /api/v1/organizations/{organization_id}/members/{user_id}/restore
func (o *organizationsStrictServer) RestoreOrganizationMember(
	ctx context.Context, request organizationsgen.RestoreOrganizationMemberRequestObject,
) (organizationsgen.RestoreOrganizationMemberResponseObject, error) {
	userID, err := authedUserID(ctx)
	if err != nil {
		return nil, err
	}
	member, err := o.s.container.OrganizationMemberService().RestoreMember(ctx, userID,
		request.OrganizationId.String(), request.UserId.String())
	if err != nil {
		return nil, organizationMemberError(err)
	}
	out, err := toGenOrganizationMember(member)
	if err != nil {
		return nil, err
	}
	return organizationsgen.RestoreOrganizationMember200JSONResponse(out), nil
}

// workspaceTeamNameMaxLength is the longest team name, as the spec documents it.
const workspaceTeamNameMaxLength = 100

// TransferOrganizationMemberWorkspace handles
// POST /api/v1/organizations/{organization_id}/members/{user_id}/transfer-workspace
func (o *organizationsStrictServer) TransferOrganizationMemberWorkspace(
	ctx context.Context, request organizationsgen.TransferOrganizationMemberWorkspaceRequestObject,
) (organizationsgen.TransferOrganizationMemberWorkspaceResponseObject, error) {
	userID, err := authedUserID(ctx)
	if err != nil {
		return nil, err
	}
	if request.Body == nil {
		return nil, apierrors.NewBadRequestError("name is required")
	}
	name := strings.TrimSpace(request.Body.Name)
	if name == "" || utf8.RuneCountInString(name) > workspaceTeamNameMaxLength {
		return nil, apierrors.NewBadRequestError(
			fmt.Sprintf("name is required and must be at most %d characters", workspaceTeamNameMaxLength))
	}
	ownerID := ""
	if request.Body.OwnerUserId != nil {
		ownerID = request.Body.OwnerUserId.String()
	}
	team, err := o.s.container.OrganizationMemberService().TransferMemberWorkspace(ctx, userID,
		request.OrganizationId.String(), request.UserId.String(), ownerID, name)
	if errors.Is(err, services.ErrInvalidTeamOwner) {
		return nil, apierrors.NewBadRequestError("owner_user_id must be another active member of this organization")
	}
	if err != nil {
		return nil, organizationMemberError(err)
	}
	out, err := toGenOrganizationTeam(team)
	if err != nil {
		return nil, err
	}
	return organizationsgen.TransferOrganizationMemberWorkspace200JSONResponse(out), nil
}

// TransferOrganizationOwnership handles
// POST /api/v1/organizations/{organization_id}/transfer-ownership
func (o *organizationsStrictServer) TransferOrganizationOwnership(
	ctx context.Context, request organizationsgen.TransferOrganizationOwnershipRequestObject,
) (organizationsgen.TransferOrganizationOwnershipResponseObject, error) {
	userID, err := authedUserID(ctx)
	if err != nil {
		return nil, err
	}
	if request.Body == nil || request.Body.NewOwnerId == uuid.Nil {
		return nil, apierrors.NewBadRequestError("new_owner_id is required")
	}
	org, err := o.s.container.OrganizationMemberService().TransferOwnership(ctx, userID,
		request.OrganizationId.String(), request.Body.NewOwnerId.String())
	if err != nil {
		return nil, organizationMemberError(err)
	}
	out, err := toGenOrganization(org)
	if err != nil {
		return nil, err
	}
	return organizationsgen.TransferOrganizationOwnership200JSONResponse(out), nil
}

// organizationMemberError maps the service's errors; anything it does not know
// is returned as is and becomes a logged 500. A non-member's denial wraps both
// ErrOrganizationNotFound and ErrPermissionDenied, so the 404 is checked first.
func organizationMemberError(err error) error {
	switch {
	case errors.Is(err, services.ErrOrganizationNotFound), errors.Is(err, repositories.ErrOrganizationNotFound):
		return apierrors.NewResourceNotFoundError("organization", "Organization not found")
	case errors.Is(err, repositories.ErrOrganizationMemberNotFound):
		return apierrors.NewResourceNotFoundError("organization member", "User is not a member of this organization")
	case errors.Is(err, services.ErrPermissionDenied):
		return apierrors.NewForbiddenError("You do not have permission to perform this action on this organization")
	case errors.Is(err, services.ErrOrganizationOwnerOnly):
		return apierrors.NewForbiddenError(
			"Only an organization owner can change or remove an owner, or make someone an owner")
	case errors.Is(err, services.ErrLastOrganizationOwner):
		return apierrors.NewLastOrganizationOwnerError()
	case errors.Is(err, services.ErrOrganizationRemoveSelf):
		return apierrors.NewBadRequestError("You cannot remove yourself from the organization")
	case errors.Is(err, services.ErrInvalidTeamOwner):
		return apierrors.NewBadRequestError("new_team_owner_id must be another member of this organization")
	case errors.Is(err, services.ErrOrganizationTransferToSelf):
		return apierrors.NewBadRequestError("You already own this organization")
	}
	return removedMemberError(err)
}

// removedMemberError maps the errors about the state of a removed member
// (#1747), and returns anything else as is.
func removedMemberError(err error) error {
	switch {
	case errors.Is(err, repositories.ErrOrganizationMemberActive):
		return organizationMemberConflict("The user is an active member of this organization")
	case errors.Is(err, repositories.ErrOrganizationMemberPurgeDue):
		return organizationMemberConflict(
			"The user was removed more than 30 days ago; their private workspace can no longer be restored")
	case errors.Is(err, repositories.ErrOrganizationMemberAccountDeleted):
		return organizationMemberConflict("The user's account has been deleted and cannot be restored")
	case errors.Is(err, repositories.ErrOrganizationWorkspaceTransferred):
		return organizationMemberConflict("The user's private workspace was already transferred")
	}
	return err
}

// organizationMemberConflict is a 409 about the state of a removed member.
func organizationMemberConflict(detail string) error {
	return apierrors.NewAPIError(apierrors.CodeResourceConflict,
		apierrors.GetErrorTitle(apierrors.CodeResourceConflict), detail, http.StatusConflict)
}

func toGenOrganizationMember(m *models.OrganizationMemberDetail) (organizationsgen.OrganizationMember, error) {
	id, err := uuid.Parse(m.UserID)
	if err != nil {
		return organizationsgen.OrganizationMember{}, err
	}
	return organizationsgen.OrganizationMember{
		UserId:     id,
		Email:      openapi_types.Email(m.Email),
		Name:       m.Name,
		AvatarUrl:  m.AvatarURL,
		Role:       organizationsgen.OrganizationRole(m.Role),
		TeamCount:  m.TeamCount,
		JoinedAt:   m.JoinedAt,
		RemovedAt:  m.RemovedAt,
		PurgeAfter: m.PurgeAfter,
	}, nil
}
