package server

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/google/uuid"
	openapi_types "github.com/oapi-codegen/runtime/types"

	apierrors "github.com/vibexp/vibexp/internal/errors"
	"github.com/vibexp/vibexp/internal/models"
	"github.com/vibexp/vibexp/internal/repositories"
	organizationsgen "github.com/vibexp/vibexp/internal/server/gen/organizations"
	"github.com/vibexp/vibexp/internal/services"
)

// Bounds of one invitation request, as documented in the spec.
const (
	organizationInviteMaxEmails = 50
	organizationInviteMaxTeams  = 50
	// The width of organization_invitations.invitee_email.
	organizationInviteMaxEmailLength = 255
)

// codeInvalidTeam is the field-level code of an assigned team that cannot be used.
const codeInvalidTeam = "invalid_team"

// ListOrganizationInvitations handles
// GET /api/v1/organizations/{organization_id}/invitations
func (o *organizationsStrictServer) ListOrganizationInvitations(
	ctx context.Context, request organizationsgen.ListOrganizationInvitationsRequestObject,
) (organizationsgen.ListOrganizationInvitationsResponseObject, error) {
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
	invitations, total, err := o.s.container.OrganizationInvitationService().
		ListPending(ctx, userID, request.OrganizationId.String(), limit, (page-1)*limit)
	if err != nil {
		return nil, organizationInvitationError(err)
	}
	// Required array: never null.
	out := make([]organizationsgen.OrganizationInvitation, 0, len(invitations))
	for i := range invitations {
		invitation, err := toGenOrganizationInvitation(&invitations[i])
		if err != nil {
			return nil, err
		}
		out = append(out, invitation)
	}
	return organizationsgen.ListOrganizationInvitations200JSONResponse{
		Invitations: out, TotalCount: total, Page: page, PerPage: limit, TotalPages: totalPagesFor(total, limit),
	}, nil
}

// CreateOrganizationInvitations handles
// POST /api/v1/organizations/{organization_id}/invitations
func (o *organizationsStrictServer) CreateOrganizationInvitations(
	ctx context.Context, request organizationsgen.CreateOrganizationInvitationsRequestObject,
) (organizationsgen.CreateOrganizationInvitationsResponseObject, error) {
	userID, err := authedUserID(ctx)
	if err != nil {
		return nil, err
	}
	req, err := organizationInviteRequest(request.Body)
	if err != nil {
		return nil, err
	}
	result, err := o.s.container.OrganizationInvitationService().
		Invite(ctx, userID, request.OrganizationId.String(), req)
	if err != nil {
		return nil, organizationInvitationError(err)
	}
	// Required arrays: never null.
	out := organizationsgen.CreateOrganizationInvitations201JSONResponse{
		Invitations:    make([]organizationsgen.OrganizationInvitation, 0, len(result.Invitations)),
		AlreadyInvited: make([]openapi_types.Email, 0, len(result.AlreadyInvited)),
	}
	for _, invitation := range result.Invitations {
		converted, err := toGenOrganizationInvitation(invitation)
		if err != nil {
			return nil, err
		}
		out.Invitations = append(out.Invitations, converted)
	}
	for _, email := range result.AlreadyInvited {
		out.AlreadyInvited = append(out.AlreadyInvited, openapi_types.Email(email))
	}
	return out, nil
}

// organizationInviteRequest validates the body: the generated code checks only
// the types.
func organizationInviteRequest(
	body *organizationsgen.CreateOrganizationInvitationsJSONRequestBody,
) (services.OrganizationInviteRequest, error) {
	var req services.OrganizationInviteRequest
	if body == nil {
		return req, apierrors.NewBadRequestError(msgInvalidRequestBody)
	}
	if len(body.Emails) < 1 || len(body.Emails) > organizationInviteMaxEmails {
		return req, apierrors.NewBadRequestError("emails must have between 1 and 50 addresses")
	}
	if !body.Role.Valid() {
		return req, apierrors.NewBadRequestError("role must be admin or member")
	}
	req.Role = models.OrganizationRole(body.Role)
	for _, email := range body.Emails {
		if len(email) > organizationInviteMaxEmailLength {
			return req, apierrors.NewBadRequestError("an address must have at most 255 characters")
		}
		req.Emails = append(req.Emails, string(email))
	}
	if body.TeamAssignments == nil {
		return req, nil
	}
	if len(*body.TeamAssignments) > organizationInviteMaxTeams {
		return req, apierrors.NewBadRequestError("team_assignments must have at most 50 teams")
	}
	seen := make(map[uuid.UUID]bool, len(*body.TeamAssignments))
	for _, assignment := range *body.TeamAssignments {
		role, err := parseTeamMemberRole(string(assignment.Role))
		if err != nil {
			return req, apierrors.NewBadRequestError("a team role must be admin or member")
		}
		if seen[assignment.TeamId] {
			return req, apierrors.NewBadRequestError("team_assignments names a team more than once")
		}
		seen[assignment.TeamId] = true
		req.TeamAssignments = append(req.TeamAssignments,
			models.OrganizationTeamAssignment{TeamID: assignment.TeamId.String(), Role: role})
	}
	return req, nil
}

// RevokeOrganizationInvitation handles
// DELETE /api/v1/organizations/{organization_id}/invitations/{invitation_id}
func (o *organizationsStrictServer) RevokeOrganizationInvitation(
	ctx context.Context, request organizationsgen.RevokeOrganizationInvitationRequestObject,
) (organizationsgen.RevokeOrganizationInvitationResponseObject, error) {
	userID, err := authedUserID(ctx)
	if err != nil {
		return nil, err
	}
	err = o.s.container.OrganizationInvitationService().
		Revoke(ctx, userID, request.OrganizationId.String(), request.InvitationId.String())
	if err != nil {
		return nil, organizationInvitationError(err)
	}
	return organizationsgen.RevokeOrganizationInvitation204Response{}, nil
}

// ResendOrganizationInvitation handles
// POST /api/v1/organizations/{organization_id}/invitations/{invitation_id}/resend
func (o *organizationsStrictServer) ResendOrganizationInvitation(
	ctx context.Context, request organizationsgen.ResendOrganizationInvitationRequestObject,
) (organizationsgen.ResendOrganizationInvitationResponseObject, error) {
	userID, err := authedUserID(ctx)
	if err != nil {
		return nil, err
	}
	invitation, err := o.s.container.OrganizationInvitationService().
		Resend(ctx, userID, request.OrganizationId.String(), request.InvitationId.String())
	if err != nil {
		return nil, organizationInvitationError(err)
	}
	out, err := toGenOrganizationInvitation(invitation)
	if err != nil {
		return nil, err
	}
	return organizationsgen.ResendOrganizationInvitation200JSONResponse(out), nil
}

// organizationInvitationError maps the errors invitations add to those of the
// member operations.
func organizationInvitationError(err error) error {
	var notAllowed *services.InviteesNotAllowedError
	var members *services.OrganizationMembersExistError
	var teams *services.InvalidTeamAssignmentsError
	switch {
	case errors.As(err, &notAllowed):
		return inviteesNotAllowedAPIError(notAllowed.Emails)
	case errors.As(err, &members):
		return apierrors.NewOrganizationMembersExistError(members.Emails)
	case errors.As(err, &teams):
		return invalidTeamsAPIError(teams.TeamIDs)
	case errors.Is(err, repositories.ErrOrganizationInvitationNotFound):
		return apierrors.NewResourceNotFoundError("organization invitation", "Invitation not found")
	case errors.Is(err, services.ErrOwnerInvitationNotResendable):
		return apierrors.NewForbiddenError("Only an instance administrator can send an owner invitation again")
	case errors.Is(err, repositories.ErrOrganizationInvitationNotPending):
		return apierrors.NewInvitationNotPendingError()
	}
	return organizationMemberError(err)
}

func invalidTeamsAPIError(teamIDs []string) error {
	fields := make([]apierrors.ValidationError, 0, len(teamIDs))
	for _, id := range teamIDs {
		fields = append(fields, apierrors.ValidationError{
			Field: "team_assignments", Message: id + " is not a shared team of this organization", Code: codeInvalidTeam,
		})
	}
	return apierrors.NewValidationError("No invitations were sent. Some teams cannot be assigned.", fields)
}

func toGenOrganizationInvitation(inv *models.OrganizationInvitation) (organizationsgen.OrganizationInvitation, error) {
	var out organizationsgen.OrganizationInvitation
	id, err := uuid.Parse(inv.ID)
	if err != nil {
		return out, err
	}
	organizationID, err := uuid.Parse(inv.OrganizationID)
	if err != nil {
		return out, err
	}
	inviterID, err := uuid.Parse(inv.InviterID)
	if err != nil {
		return out, err
	}
	// Required array: never null.
	assignments := make([]organizationsgen.OrganizationTeamAssignment, 0, len(inv.TeamAssignments))
	for _, assignment := range inv.TeamAssignments {
		teamID, err := uuid.Parse(assignment.TeamID)
		if err != nil {
			return out, err
		}
		assignments = append(assignments, organizationsgen.OrganizationTeamAssignment{
			TeamId: teamID, Role: organizationsgen.OrganizationTeamAssignmentRole(assignment.Role),
		})
	}
	var token *string
	if inv.Token != "" {
		token = &inv.Token
	}
	return organizationsgen.OrganizationInvitation{
		Id: id, OrganizationId: organizationID, InviterId: inviterID,
		InviteeEmail: openapi_types.Email(inv.InviteeEmail), Role: organizationsgen.OrganizationRole(inv.Role),
		TeamAssignments: assignments, Token: token, Status: organizationsgen.OrganizationInvitationStatus(inv.Status),
		ExpiresAt: inv.ExpiresAt, CreatedAt: inv.CreatedAt,
	}, nil
}

// parseTeamMemberRole converts string role to TeamMemberRole type
func parseTeamMemberRole(roleStr string) (models.TeamMemberRole, error) {
	switch role := models.TeamMemberRole(roleStr); role {
	case models.TeamMemberRoleMember, models.TeamMemberRoleAdmin:
		return role, nil
	default:
		return "", fmt.Errorf("invalid role: %s", roleStr)
	}
}

// inviteesNotAllowedAPIError is the validation error for invited addresses the
// access allowlist does not admit: one field-level entry per address, so the
// form can say which ones to remove. Nothing was created.
func inviteesNotAllowedAPIError(emails []string) *apierrors.APIError {
	fields := make([]apierrors.ValidationError, 0, len(emails))
	for _, email := range emails {
		fields = append(fields, apierrors.ValidationError{
			Field:   invitationFieldEmails,
			Message: email + " is not permitted by this instance's access allowlist",
			Code:    codeEmailNotAllowed,
		})
	}
	detail := "No invitations were sent. Not permitted by the access allowlist: " + strings.Join(emails, ", ")
	return apierrors.NewValidationError(detail, fields)
}

// invitationFieldEmails is the request field that lists the invited addresses.
const invitationFieldEmails = "emails"

// codeEmailNotAllowed is the field-level code of an address the access
// allowlist does not admit, on invitations and on admin user creation.
const codeEmailNotAllowed = "email_not_allowed"
