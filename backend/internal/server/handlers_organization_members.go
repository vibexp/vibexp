package server

import (
	"context"
	"errors"
	"strings"

	"github.com/google/uuid"
	openapi_types "github.com/oapi-codegen/runtime/types"

	apierrors "github.com/vibexp/vibexp/internal/errors"
	"github.com/vibexp/vibexp/internal/models"
	"github.com/vibexp/vibexp/internal/repositories"
	organizationsgen "github.com/vibexp/vibexp/internal/server/gen/organizations"
	"github.com/vibexp/vibexp/internal/services"
)

// Bounds of the member directory's paging, as documented in the spec.
const (
	organizationMembersDefaultLimit = 20
	organizationMembersMaxLimit     = 100
	organizationMembersMaxPage      = 1000000
)

// ListOrganizationMembers handles GET /api/v1/organizations/{organization_id}/members
func (o *organizationsStrictServer) ListOrganizationMembers(
	ctx context.Context, request organizationsgen.ListOrganizationMembersRequestObject,
) (organizationsgen.ListOrganizationMembersResponseObject, error) {
	userID, err := authedUserID(ctx)
	if err != nil {
		return nil, err
	}
	page, err := boundedParam("page", request.Params.Page, 1, organizationMembersMaxPage)
	if err != nil {
		return nil, err
	}
	limit, err := boundedParam("limit", request.Params.Limit, organizationMembersDefaultLimit, organizationMembersMaxLimit)
	if err != nil {
		return nil, err
	}
	filter := repositories.OrganizationMemberFilter{Limit: limit, Offset: (page - 1) * limit}
	if request.Params.Search != nil {
		filter.Search = strings.TrimSpace(*request.Params.Search)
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
		Members: out, TotalCount: total, Page: page, PerPage: limit, TotalPages: (total + limit - 1) / limit,
	}, nil
}

// boundedParam returns an optional paging parameter, or a 400 when it is
// outside 1..maximum.
func boundedParam(name string, value *int, fallback, maximum int) (int, error) {
	if value == nil {
		return fallback, nil
	}
	if *value < 1 || *value > maximum {
		return 0, apierrors.NewBadRequestError(name + " is out of range")
	}
	return *value, nil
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
		return apierrors.NewForbiddenError("Only an organization owner can change an owner or make someone an owner")
	case errors.Is(err, services.ErrLastOrganizationOwner):
		return apierrors.NewLastOrganizationOwnerError()
	case errors.Is(err, services.ErrOrganizationTransferToSelf):
		return apierrors.NewBadRequestError("You already own this organization")
	}
	return err
}

func toGenOrganizationMember(m *models.OrganizationMemberDetail) (organizationsgen.OrganizationMember, error) {
	id, err := uuid.Parse(m.UserID)
	if err != nil {
		return organizationsgen.OrganizationMember{}, err
	}
	return organizationsgen.OrganizationMember{
		UserId:    id,
		Email:     openapi_types.Email(m.Email),
		Name:      m.Name,
		AvatarUrl: m.AvatarURL,
		Role:      organizationsgen.OrganizationRole(m.Role),
		TeamCount: m.TeamCount,
		JoinedAt:  m.JoinedAt,
	}, nil
}
