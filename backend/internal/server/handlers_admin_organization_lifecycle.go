package server

import (
	"context"
	"errors"

	apierrors "github.com/vibexp/vibexp/internal/errors"
	"github.com/vibexp/vibexp/internal/models"
	admingen "github.com/vibexp/vibexp/internal/server/gen/admin"
	"github.com/vibexp/vibexp/internal/services"
)

// Suspending, deleting and re-owning an organization (#1780).

// adminOrganizationFieldEmail is the request field of an appointed owner.
const adminOrganizationFieldEmail = "email"

// changeOrganization runs one step of an organization's lifecycle and converts
// the result.
func (a *adminStrictServer) changeOrganization(
	ctx context.Context, handler, organizationID string,
	change func(ctx context.Context, adminID, organizationID string) (*models.AdminOrganization, error),
) (admingen.AdminOrganization, error) {
	organization, err := change(ctx, a.actingAdminID(ctx), organizationID)
	if err != nil {
		return admingen.AdminOrganization{}, a.adminOrganizationError(handler, err)
	}
	out, err := toGenAdminOrganization(organization)
	if err != nil {
		return admingen.AdminOrganization{}, a.logConversionFailure(handler, err)
	}
	return out, nil
}

// SuspendAdminOrganization handles
// POST /api/v1/admin/organizations/{organization_id}/suspend
func (a *adminStrictServer) SuspendAdminOrganization(
	ctx context.Context, request admingen.SuspendAdminOrganizationRequestObject,
) (admingen.SuspendAdminOrganizationResponseObject, error) {
	out, err := a.changeOrganization(ctx, "SuspendAdminOrganization", request.OrganizationId.String(),
		a.s.container.AdminOrganizationService().Suspend)
	if err != nil {
		return nil, err
	}
	return admingen.SuspendAdminOrganization200JSONResponse(out), nil
}

// ReactivateAdminOrganization handles
// POST /api/v1/admin/organizations/{organization_id}/reactivate
func (a *adminStrictServer) ReactivateAdminOrganization(
	ctx context.Context, request admingen.ReactivateAdminOrganizationRequestObject,
) (admingen.ReactivateAdminOrganizationResponseObject, error) {
	out, err := a.changeOrganization(ctx, "ReactivateAdminOrganization", request.OrganizationId.String(),
		a.s.container.AdminOrganizationService().Reactivate)
	if err != nil {
		return nil, err
	}
	return admingen.ReactivateAdminOrganization200JSONResponse(out), nil
}

// ScheduleAdminOrganizationDeletion handles
// POST /api/v1/admin/organizations/{organization_id}/deletion
func (a *adminStrictServer) ScheduleAdminOrganizationDeletion(
	ctx context.Context, request admingen.ScheduleAdminOrganizationDeletionRequestObject,
) (admingen.ScheduleAdminOrganizationDeletionResponseObject, error) {
	out, err := a.changeOrganization(ctx, "ScheduleAdminOrganizationDeletion", request.OrganizationId.String(),
		a.s.container.AdminOrganizationService().ScheduleDeletion)
	if err != nil {
		return nil, err
	}
	return admingen.ScheduleAdminOrganizationDeletion200JSONResponse(out), nil
}

// CancelAdminOrganizationDeletion handles
// DELETE /api/v1/admin/organizations/{organization_id}/deletion
func (a *adminStrictServer) CancelAdminOrganizationDeletion(
	ctx context.Context, request admingen.CancelAdminOrganizationDeletionRequestObject,
) (admingen.CancelAdminOrganizationDeletionResponseObject, error) {
	out, err := a.changeOrganization(ctx, "CancelAdminOrganizationDeletion", request.OrganizationId.String(),
		a.s.container.AdminOrganizationService().CancelDeletion)
	if err != nil {
		return nil, err
	}
	return admingen.CancelAdminOrganizationDeletion200JSONResponse(out), nil
}

// AppointAdminOrganizationOwner handles
// POST /api/v1/admin/organizations/{organization_id}/owners
func (a *adminStrictServer) AppointAdminOrganizationOwner(
	ctx context.Context, request admingen.AppointAdminOrganizationOwnerRequestObject,
) (admingen.AppointAdminOrganizationOwnerResponseObject, error) {
	const handler = "AppointAdminOrganizationOwner"
	if request.Body == nil {
		return nil, apierrors.NewBadRequestError(msgRequestBodyRequired)
	}
	email, err := adminOrganizationEmail(adminOrganizationFieldEmail, request.Body.Email)
	if err != nil {
		return nil, err
	}
	demote := request.Body.DemoteCurrentOwners != nil && *request.Body.DemoteCurrentOwners
	appointed, err := a.s.container.AdminOrganizationService().
		AppointOwner(ctx, a.actingAdminID(ctx), request.OrganizationId.String(), email, demote)
	var notAllowed *services.InviteesNotAllowedError
	if errors.As(err, &notAllowed) {
		message := "the address is not permitted by this instance's access allowlist"
		return nil, apierrors.NewValidationError("The owner was not invited: "+message,
			[]apierrors.ValidationError{{Field: adminOrganizationFieldEmail, Message: message, Code: codeEmailNotAllowed}})
	}
	if err != nil {
		return nil, a.adminOrganizationError(handler, err)
	}
	organization, err := toGenAdminOrganization(&appointed.Organization)
	if err != nil {
		return nil, a.logConversionFailure(handler, err)
	}
	out := admingen.AppointAdminOrganizationOwner200JSONResponse{Organization: organization}
	if appointed.Invitation != nil {
		invitation, err := toGenAdminOwnerInvitation(appointed.Invitation)
		if err != nil {
			return nil, a.logConversionFailure(handler, err)
		}
		out.OwnerInvitation = &invitation
	}
	return out, nil
}
