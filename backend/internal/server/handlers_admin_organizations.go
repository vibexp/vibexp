package server

import (
	"context"
	"errors"
	"net/mail"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/google/uuid"
	openapi_types "github.com/oapi-codegen/runtime/types"

	apierrors "github.com/vibexp/vibexp/internal/errors"
	"github.com/vibexp/vibexp/internal/models"
	"github.com/vibexp/vibexp/internal/repositories"
	admingen "github.com/vibexp/vibexp/internal/server/gen/admin"
	"github.com/vibexp/vibexp/internal/services"
)

// Organizations as instance admins manage them (#1779).

// Bounds of the request fields, as documented in the spec.
const (
	adminOrganizationNameMaxLength = 100
	adminOrganizationSlugMaxLength = 50
)

// adminOrganizationFieldOwnerEmail is the request field of the first owner.
const adminOrganizationFieldOwnerEmail = "owner_email"

var adminOrganizationSlugRE = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)

// ListAdminOrganizations handles GET /api/v1/admin/organizations
func (a *adminStrictServer) ListAdminOrganizations(
	ctx context.Context, request admingen.ListAdminOrganizationsRequestObject,
) (admingen.ListAdminOrganizationsResponseObject, error) {
	page, limit := derefPageLimit(request.Params.Page, request.Params.Limit)
	list, err := a.s.container.AdminOrganizationService().List(ctx, page, limit)
	if err != nil {
		return nil, a.adminOrganizationError("ListAdminOrganizations", err)
	}
	// Required array: never null.
	out := make([]admingen.AdminOrganization, 0, len(list.Organizations))
	for i := range list.Organizations {
		org, err := toGenAdminOrganization(&list.Organizations[i])
		if err != nil {
			return nil, a.logConversionFailure("ListAdminOrganizations", err)
		}
		out = append(out, org)
	}
	return admingen.ListAdminOrganizations200JSONResponse{
		Organizations: out, TotalCount: list.TotalCount, Page: list.Page, PerPage: list.PerPage,
		TotalPages: totalPagesFor(list.TotalCount, list.PerPage),
	}, nil
}

// CreateAdminOrganization handles POST /api/v1/admin/organizations
func (a *adminStrictServer) CreateAdminOrganization(
	ctx context.Context, request admingen.CreateAdminOrganizationRequestObject,
) (admingen.CreateAdminOrganizationResponseObject, error) {
	req, err := adminOrganizationCreateRequest(request.Body)
	if err != nil {
		return nil, err
	}
	created, err := a.s.container.AdminOrganizationService().Create(ctx, a.actingAdminID(ctx), req)
	if err != nil {
		return nil, a.adminOrganizationError("CreateAdminOrganization", err)
	}
	organization, err := toGenAdminOrganization(&created.Organization)
	if err != nil {
		return nil, a.logConversionFailure("CreateAdminOrganization", err)
	}
	invitation, err := toGenAdminOwnerInvitation(&created.Invitation)
	if err != nil {
		return nil, a.logConversionFailure("CreateAdminOrganization", err)
	}
	return admingen.CreateAdminOrganization201JSONResponse{
		Organization: organization, OwnerInvitation: invitation,
	}, nil
}

func toGenAdminOwnerInvitation(
	invitation *models.OrganizationInvitation,
) (admingen.AdminOrganizationOwnerInvitation, error) {
	id, err := uuid.Parse(invitation.ID)
	if err != nil {
		return admingen.AdminOrganizationOwnerInvitation{}, err
	}
	return admingen.AdminOrganizationOwnerInvitation{
		Id: id, InviteeEmail: openapi_types.Email(invitation.InviteeEmail),
		Token: invitation.Token, ExpiresAt: invitation.ExpiresAt,
	}, nil
}

// UpdateAdminOrganization handles PATCH /api/v1/admin/organizations/{organization_id}
func (a *adminStrictServer) UpdateAdminOrganization(
	ctx context.Context, request admingen.UpdateAdminOrganizationRequestObject,
) (admingen.UpdateAdminOrganizationResponseObject, error) {
	change, err := adminOrganizationUpdate(request.Body)
	if err != nil {
		return nil, err
	}
	updated, err := a.s.container.AdminOrganizationService().
		Update(ctx, a.actingAdminID(ctx), request.OrganizationId.String(), change)
	if err != nil {
		return nil, a.adminOrganizationError("UpdateAdminOrganization", err)
	}
	out, err := toGenAdminOrganization(updated)
	if err != nil {
		return nil, a.logConversionFailure("UpdateAdminOrganization", err)
	}
	return admingen.UpdateAdminOrganization200JSONResponse(out), nil
}

// SetAdminOrganizationDefault handles
// POST /api/v1/admin/organizations/{organization_id}/default
func (a *adminStrictServer) SetAdminOrganizationDefault(
	ctx context.Context, request admingen.SetAdminOrganizationDefaultRequestObject,
) (admingen.SetAdminOrganizationDefaultResponseObject, error) {
	out, err := a.changeOrganization(ctx, "SetAdminOrganizationDefault", request.OrganizationId.String(),
		a.s.container.AdminOrganizationService().MakeDefault)
	if err != nil {
		return nil, err
	}
	return admingen.SetAdminOrganizationDefault200JSONResponse(out), nil
}

// adminOrganizationUpdate validates the body: the generated code checks only the
// types. It needs at least one field.
func adminOrganizationUpdate(body *admingen.AdminOrganizationUpdateRequest) (services.AdminOrganizationUpdate, error) {
	var change services.AdminOrganizationUpdate
	if body == nil {
		return change, apierrors.NewBadRequestError(msgRequestBodyRequired)
	}
	if body.Name == nil && body.Slug == nil {
		return change, apierrors.NewBadRequestError("the body needs a name, a slug or both")
	}
	if body.Name != nil {
		name, err := adminOrganizationName(*body.Name)
		if err != nil {
			return change, err
		}
		change.Name = &name
	}
	if body.Slug != nil {
		if err := adminOrganizationSlug(*body.Slug); err != nil {
			return change, err
		}
		change.Slug = body.Slug
	}
	return change, nil
}

// adminOrganizationCreateRequest validates the body: the generated code checks
// only the types.
func adminOrganizationCreateRequest(
	body *admingen.AdminOrganizationCreateRequest,
) (services.AdminOrganizationCreateRequest, error) {
	var req services.AdminOrganizationCreateRequest
	if body == nil {
		return req, apierrors.NewBadRequestError(msgRequestBodyRequired)
	}
	name, err := adminOrganizationName(body.Name)
	if err != nil {
		return req, err
	}
	if err = adminOrganizationSlug(body.Slug); err != nil {
		return req, err
	}
	email, err := adminOrganizationEmail(adminOrganizationFieldOwnerEmail, body.OwnerEmail)
	if err != nil {
		return req, err
	}
	return services.AdminOrganizationCreateRequest{Name: name, Slug: body.Slug, OwnerEmail: email}, nil
}

func adminOrganizationEmail(field string, value openapi_types.Email) (string, error) {
	email := models.NormalizeEmail(string(value))
	if _, err := mail.ParseAddress(email); err != nil || len(email) > organizationInviteMaxEmailLength {
		return "", apierrors.NewBadRequestError(field + " must be a valid address of at most 255 characters")
	}
	return email, nil
}

// adminOrganizationSlug checks a slug of a new or an updated organization.
func adminOrganizationSlug(slug string) error {
	if len(slug) > adminOrganizationSlugMaxLength || !adminOrganizationSlugRE.MatchString(slug) {
		return apierrors.NewBadRequestError(
			"slug must have 1 to 50 lowercase letters, digits and single hyphens between them")
	}
	return nil
}

func adminOrganizationName(value string) (string, error) {
	name := strings.TrimSpace(value)
	if name == "" || utf8.RuneCountInString(name) > adminOrganizationNameMaxLength {
		return "", apierrors.NewBadRequestError("name must have 1 to 100 characters")
	}
	return name, nil
}

func (a *adminStrictServer) adminOrganizationError(handler string, err error) error {
	var notAllowed *services.InviteesNotAllowedError
	switch {
	case errors.As(err, &notAllowed):
		message := "the address is not permitted by this instance's access allowlist"
		return apierrors.NewValidationError("The organization was not created: "+message,
			[]apierrors.ValidationError{{Field: adminOrganizationFieldOwnerEmail, Message: message, Code: codeEmailNotAllowed}})
	case errors.Is(err, repositories.ErrOrganizationSlugTaken):
		return adminConflictError("Another organization already has this slug")
	case errors.Is(err, services.ErrDefaultOrganizationPermanent):
		return adminConflictError("The default organization cannot be suspended or deleted")
	case errors.Is(err, services.ErrOrganizationNotSuspended):
		return adminConflictError("Suspend the organization before deleting it")
	case errors.Is(err, services.ErrOrganizationDeletionScheduled):
		return adminConflictError("Cancel the scheduled deletion before reactivating the organization")
	case errors.Is(err, services.ErrOrganizationDeletionStarted):
		return adminConflictError("The deletion has started and can no longer be cancelled")
	case errors.Is(err, services.ErrOrganizationNotActive):
		return adminConflictError(
			"Only an active organization without a scheduled deletion can become the default")
	case errors.Is(err, services.ErrOrganizationHasNoOwner):
		return adminConflictError(
			"The organization needs an active owner to become the default. A pending owner invitation is not enough")
	case errors.Is(err, services.ErrOwnersNeedSuccessor):
		return adminConflictError(
			"The current owners can be replaced only by an active member. Invite the new owner without replacing them")
	case errors.Is(err, repositories.ErrOrganizationNotFound):
		return apierrors.NewResourceNotFoundError("organization", "Organization not found")
	}
	if refused := teamMoveError(err); refused != nil {
		return refused
	}
	a.s.logger.With("service", serverLogServiceName, "handler", handler, "error", err).
		Error("Admin organization request failed")
	return apierrors.NewInternalError(adminMsgInternalError)
}

func toGenAdminOrganization(o *models.AdminOrganization) (admingen.AdminOrganization, error) {
	id, err := uuid.Parse(o.ID)
	if err != nil {
		return admingen.AdminOrganization{}, err
	}
	// Required arrays: never null.
	owners := make([]admingen.AdminOrganizationOwner, 0, len(o.Owners))
	for _, owner := range o.Owners {
		userID, err := uuid.Parse(owner.UserID)
		if err != nil {
			return admingen.AdminOrganization{}, err
		}
		owners = append(owners, admingen.AdminOrganizationOwner{
			UserId: userID, Email: openapi_types.Email(owner.Email), Name: owner.Name,
		})
	}
	pending := make([]admingen.AdminOrganizationPendingOwnerInvitation, 0, len(o.PendingOwnerInvitations))
	for _, invitation := range o.PendingOwnerInvitations {
		pending = append(pending, admingen.AdminOrganizationPendingOwnerInvitation{
			Email: openapi_types.Email(invitation.Email), ExpiresAt: invitation.ExpiresAt,
		})
	}
	return admingen.AdminOrganization{
		Id: id, Name: o.Name, Slug: o.Slug, Status: admingen.AdminOrganizationStatus(o.Status),
		PurgeAfter: o.PurgeAfter, IsDefault: o.IsDefault, Owners: owners, PendingOwnerInvitations: pending,
		Usage: admingen.AdminOrganizationUsage{
			Members: o.Usage.Members, Teams: o.Usage.Teams, Projects: o.Usage.Projects,
			Resources: o.Usage.Resources, AttachmentBytes: o.Usage.AttachmentBytes,
		},
		CreatedAt: o.CreatedAt, UpdatedAt: o.UpdatedAt,
	}, nil
}
