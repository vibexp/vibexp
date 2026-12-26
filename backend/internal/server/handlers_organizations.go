package server

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	openapi_types "github.com/oapi-codegen/runtime/types"

	"github.com/vibexp/vibexp/internal/authz"
	apierrors "github.com/vibexp/vibexp/internal/errors"
	"github.com/vibexp/vibexp/internal/models"
	organizationsgen "github.com/vibexp/vibexp/internal/server/gen/organizations"
	"github.com/vibexp/vibexp/internal/services"
)

// organizationsStrictServer implements the Organizations domain (#1736). Errors
// are returned as *apierrors.APIError and rendered by the response error handler.
type organizationsStrictServer struct {
	s *Server
}

var _ organizationsgen.StrictServerInterface = (*organizationsStrictServer)(nil)

// setupOrganizationsRoutes registers the organization operations. They have no
// team in the path, so no team middleware applies: the services answer a caller
// who is not a member of the organization as if it did not exist.
func (s *Server) setupOrganizationsRoutes(r chi.Router) {
	strict := organizationsgen.NewStrictHandlerWithOptions(
		&organizationsStrictServer{s: s},
		nil,
		organizationsgen.StrictHTTPServerOptions{
			RequestErrorHandlerFunc:  s.organizationsBindErrorHandler,
			ResponseErrorHandlerFunc: s.organizationsResponseErrorHandler,
		},
	)
	organizationsgen.HandlerWithOptions(strict, organizationsgen.ChiServerOptions{
		BaseRouter:       r,
		ErrorHandlerFunc: s.organizationsBindErrorHandler,
		Middlewares: []organizationsgen.MiddlewareFunc{
			requireCompleteBody(organizationSettingsBody),
			requireCompleteBody(organizationDefinitionBody),
		},
	})
}

// ListOrganizations handles GET /api/v1/organizations
func (o *organizationsStrictServer) ListOrganizations(
	ctx context.Context, _ organizationsgen.ListOrganizationsRequestObject,
) (organizationsgen.ListOrganizationsResponseObject, error) {
	userID, err := authedUserID(ctx)
	if err != nil {
		return nil, err
	}
	orgs, err := o.s.container.OrganizationService().ListForUser(ctx, userID)
	if err != nil {
		return nil, err
	}
	// Required array: never null.
	out := make([]organizationsgen.Organization, 0, len(orgs))
	for i := range orgs {
		org, err := toGenOrganization(&orgs[i])
		if err != nil {
			return nil, err
		}
		out = append(out, org)
	}
	return organizationsgen.ListOrganizations200JSONResponse{Organizations: out}, nil
}

// GetOrganization handles GET /api/v1/organizations/{organization_id}
func (o *organizationsStrictServer) GetOrganization(
	ctx context.Context, request organizationsgen.GetOrganizationRequestObject,
) (organizationsgen.GetOrganizationResponseObject, error) {
	userID, err := authedUserID(ctx)
	if err != nil {
		return nil, err
	}
	org, err := o.s.container.OrganizationService().GetForUser(ctx, userID, request.OrganizationId.String())
	if errors.Is(err, services.ErrOrganizationNotFound) {
		return nil, apierrors.NewResourceNotFoundError("organization", "Organization not found")
	}
	if err != nil {
		return nil, err
	}
	out, err := toGenOrganization(org)
	if err != nil {
		return nil, err
	}
	return organizationsgen.GetOrganization200JSONResponse(out), nil
}

func toGenOrganization(o *models.UserOrganization) (organizationsgen.Organization, error) {
	id, err := uuid.Parse(o.ID)
	if err != nil {
		return organizationsgen.Organization{}, err
	}
	// Required array: never null, also for a role that grants nothing.
	granted := authz.OrganizationRolePermissions(o.Role)
	permissions := make(organizationsgen.OrganizationPermissions, 0, len(granted))
	for _, perm := range granted {
		permissions = append(permissions, organizationsgen.OrganizationPermission(perm))
	}
	return organizationsgen.Organization{
		Id:          id,
		Name:        o.Name,
		Slug:        o.Slug,
		Status:      organizationsgen.OrganizationStatus(o.Status),
		Role:        organizationsgen.OrganizationRole(o.Role),
		Permissions: permissions,
		CreatedAt:   o.CreatedAt,
		UpdatedAt:   o.UpdatedAt,
	}, nil
}

// organizationsOfUser lists the user's organizations for a response about the user
// themselves. A failed lookup is logged and reported as empty rather than failing
// the sign-in, or the check of one.
func (s *Server) organizationsOfUser(ctx context.Context, userID string) []models.UserOrganization {
	svc := s.container.OrganizationService()
	if svc == nil {
		return nil
	}
	orgs, err := svc.ListForUser(ctx, userID)
	if err != nil {
		s.logger.With("user_id", userID, "error", err).
			Warn("Failed to list the user's organizations; reporting none")
		return nil
	}
	return orgs
}

// currentUserOrganizations maps organizations for /auth/me.
func currentUserOrganizations(orgs []models.UserOrganization) []models.CurrentUserOrganization {
	out := make([]models.CurrentUserOrganization, 0, len(orgs))
	for i := range orgs {
		out = append(out, models.CurrentUserOrganization{
			ID: orgs[i].ID, Name: orgs[i].Name, Slug: orgs[i].Slug, Status: orgs[i].Status, Role: orgs[i].Role,
			Permissions:   authz.OrganizationRolePermissionStrings(orgs[i].Role),
			DefaultTeamID: orgs[i].DefaultTeamID,
		})
	}
	return out
}

// organizationsBindErrorHandler renders request-binding failures as RFC 9457
// 400s: a parameter of the wrong format, or a body that does not decode.
func (s *Server) organizationsBindErrorHandler(w http.ResponseWriter, r *http.Request, err error) {
	msg := msgInvalidRequestBody
	if errors.Is(err, openapi_types.ErrValidationEmail) {
		msg = "every address in emails must be a valid email address"
		if strings.Contains(r.URL.Path, organizationEmailProviderPathSuffix) {
			msg = "from_address and reply_to must be valid email addresses"
		}
	}
	var param *organizationsgen.InvalidParamFormatError
	if errors.As(err, &param) {
		msg = param.ParamName + " is invalid"
		if strings.HasSuffix(param.ParamName, "_id") {
			msg = param.ParamName + " must be a valid UUID"
		}
	}
	apierrors.WriteJSONError(w, r, apierrors.NewBadRequestError(msg))
}

// organizationsResponseErrorHandler renders an *apierrors.APIError as is and
// anything else as a logged 500.
func (s *Server) organizationsResponseErrorHandler(w http.ResponseWriter, r *http.Request, err error) {
	s.abortStartedExport(w, err)

	var apiErr *apierrors.APIError
	if errors.As(err, &apiErr) {
		apierrors.WriteJSONError(w, r, apiErr)
		return
	}
	s.logger.With("error", err).Error("Organizations handler failed")
	apierrors.WriteJSONError(w, r, apierrors.NewInternalError("Internal server error"))
}
