package server

import (
	"context"
	"errors"
	"net/http"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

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

// setupOrganizationsRoutes registers the organization read operations. They
// have no team in the path, so no team middleware applies: the service only
// ever returns organizations the caller is a member of.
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

// currentUserOrganizations lists the user's organizations for /auth/me. Like
// the other session extras there, a failed lookup is logged and reported as
// empty rather than failing the sign-in check.
func (s *Server) currentUserOrganizations(ctx context.Context, userID string) []models.CurrentUserOrganization {
	svc := s.container.OrganizationService()
	if svc == nil {
		return nil
	}
	orgs, err := svc.ListForUser(ctx, userID)
	if err != nil {
		s.logger.With("handler", "handleGetMe", "user_id", userID, "error", err).
			Warn("Failed to list the user's organizations; reporting none")
		return nil
	}
	out := make([]models.CurrentUserOrganization, 0, len(orgs))
	for i := range orgs {
		out = append(out, models.CurrentUserOrganization{
			ID: orgs[i].ID, Name: orgs[i].Name, Slug: orgs[i].Slug, Role: orgs[i].Role,
			Permissions: authz.OrganizationRolePermissionStrings(orgs[i].Role),
		})
	}
	return out
}

// organizationsBindErrorHandler renders request-binding failures as RFC 9457
// 400s. The path id is the only parameter these operations bind.
func (s *Server) organizationsBindErrorHandler(w http.ResponseWriter, r *http.Request, _ error) {
	apierrors.WriteJSONError(w, r, apierrors.NewBadRequestError("organization_id must be a valid UUID"))
}

// organizationsResponseErrorHandler renders an *apierrors.APIError as is and
// anything else as a logged 500.
func (s *Server) organizationsResponseErrorHandler(w http.ResponseWriter, r *http.Request, err error) {
	var apiErr *apierrors.APIError
	if errors.As(err, &apiErr) {
		apierrors.WriteJSONError(w, r, apiErr)
		return
	}
	s.logger.With("error", err).Error("Organizations handler failed")
	apierrors.WriteJSONError(w, r, apierrors.NewInternalError("Internal server error"))
}
