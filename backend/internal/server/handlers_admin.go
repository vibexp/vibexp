package server

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/google/uuid"
	openapi_types "github.com/oapi-codegen/runtime/types"

	apierrors "github.com/vibexp/vibexp/internal/errors"
	"github.com/vibexp/vibexp/internal/models"
	admingen "github.com/vibexp/vibexp/internal/server/gen/admin"
)

// adminMsgInternalError is the generic problem detail for unexpected failures
// in the admin strict handlers.
const adminMsgInternalError = "Internal server error"

// adminStrictServer implements the generated Admin StrictServerInterface. The
// /api/v1/admin surface is guarded by adminRouteGuard, so every request
// reaching these methods is already an authenticated instance admin — except on
// the authentication settings' provider and allowlist operations
// (handlers_admin_instance_auth.go), which a userless setup session also
// reaches.
type adminStrictServer struct {
	s *Server
}

var _ admingen.StrictServerInterface = (*adminStrictServer)(nil)

// GetAdminStats returns instance-wide entity counts plus the running app version.
func (a *adminStrictServer) GetAdminStats(
	ctx context.Context, _ admingen.GetAdminStatsRequestObject,
) (admingen.GetAdminStatsResponseObject, error) {
	counts, err := a.s.container.AdminService().GetInstanceCounts(ctx)
	if err != nil {
		a.s.logger.With(
			"service", serverLogServiceName,
			"handler", "GetAdminStats",
			"error", err,
		).Error("Failed to get instance counts")
		return nil, apierrors.NewInternalError(adminMsgInternalError)
	}

	return admingen.GetAdminStats200JSONResponse(admingen.AdminStatsResponse{
		Counts: admingen.AdminInstanceCounts{
			Users:     counts.Users,
			Teams:     counts.Teams,
			Prompts:   counts.Prompts,
			Artifacts: counts.Artifacts,
			Memories:  counts.Memories,
		},
		Version: a.appVersion(),
	}), nil
}

// validateAdminSortEnum rejects a sort enum value that the generated binding
// accepted verbatim. oapi-codegen binds an enum query parameter as a plain
// string (BindQueryParameterOptions{Type: "string"}) and never consults the
// enum, so an unknown sort_by/sort_order would silently fall back to the default
// ordering. The generated Valid() helper is the enum definition; calling it here
// is what turns an out-of-enum value into a 400.
func validateAdminSortEnum(name, value string, valid bool) error {
	if !valid {
		return apierrors.NewBadRequestError(fmt.Sprintf("invalid %s value %q", name, value))
	}
	return nil
}

// adminLookupEmailMaxLen is the longest address a lookup takes: the spec's
// maxLength, which the generated binder does not enforce.
const adminLookupEmailMaxLen = 320

// LookupAdminUser returns the account whose email address is exactly the one in
// the body (#1783). An address no account has, and a value that is no address
// at all, are the same 404: the answer says only that no account has it.
func (a *adminStrictServer) LookupAdminUser(
	ctx context.Context, request admingen.LookupAdminUserRequestObject,
) (admingen.LookupAdminUserResponseObject, error) {
	if request.Body == nil || strings.TrimSpace(request.Body.Email) == "" {
		return nil, apierrors.NewBadRequestError("email is required")
	}
	if len(request.Body.Email) > adminLookupEmailMaxLen {
		return nil, apierrors.NewBadRequestError(
			fmt.Sprintf("email must be at most %d characters", adminLookupEmailMaxLen))
	}

	detail, err := a.s.container.AdminService().LookupUser(ctx, request.Body.Email)
	if err != nil {
		return nil, a.adminInternalError("LookupAdminUser", err)
	}
	if detail == nil {
		return nil, apierrors.NewResourceNotFoundError("user", "User not found")
	}

	genDetail, convErr := toGenAdminUserDetail(detail)
	if convErr != nil {
		return nil, a.adminInternalError("LookupAdminUser", convErr)
	}
	return admingen.LookupAdminUser200JSONResponse(genDetail), nil
}

// GetAdminUser returns one account with the organizations it belongs to; an
// unknown id 404s.
func (a *adminStrictServer) GetAdminUser(
	ctx context.Context, request admingen.GetAdminUserRequestObject,
) (admingen.GetAdminUserResponseObject, error) {
	detail, err := a.s.container.AdminService().GetUserDetail(ctx, request.Id.String())
	if err != nil {
		a.s.logger.With(
			"service", serverLogServiceName, "handler", "GetAdminUser", "error", err,
		).Error("Failed to get admin user")
		return nil, apierrors.NewInternalError(adminMsgInternalError)
	}
	if detail == nil {
		return nil, apierrors.NewResourceNotFoundError("user", "User not found")
	}

	genDetail, convErr := toGenAdminUserDetail(detail)
	if convErr != nil {
		a.s.logger.With(
			"service", serverLogServiceName, "handler", "GetAdminUser", "error", convErr,
		).Error("Failed to convert admin user detail")
		return nil, apierrors.NewInternalError(adminMsgInternalError)
	}
	return admingen.GetAdminUser200JSONResponse(genDetail), nil
}

// toGenAdminUserDetail converts a domain user detail to the generated type. The
// organizations slice is always non-nil so the required array serializes as [].
// It is the whole of what an instance admin reads of an account: every field is
// copied here by name, so nothing of an organization but its id and name can
// reach the response.
func toGenAdminUserDetail(d *models.AdminUserDetail) (admingen.AdminUserDetail, error) {
	id, err := uuid.Parse(d.ID)
	if err != nil {
		return admingen.AdminUserDetail{}, fmt.Errorf("user id %q is not a UUID: %w", d.ID, err)
	}
	organizations := make([]admingen.AdminUserOrganization, 0, len(d.Organizations))
	for _, o := range d.Organizations {
		organizationID, parseErr := uuid.Parse(o.ID)
		if parseErr != nil {
			return admingen.AdminUserDetail{}, fmt.Errorf("organization id %q is not a UUID: %w", o.ID, parseErr)
		}
		organizations = append(organizations, admingen.AdminUserOrganization{Id: organizationID, Name: o.Name})
	}
	return admingen.AdminUserDetail{
		Id:            id,
		Email:         openapi_types.Email(d.Email),
		Name:          d.Name,
		IdpProvider:   d.IDPProvider,
		Status:        admingen.AdminUserDetailStatus(d.Status),
		CreatedAt:     d.CreatedAt,
		Organizations: organizations,

		SignInMethods:    nonNilStrings(d.SignIn.Methods),
		HasPassword:      d.SignIn.HasPassword,
		PasswordDisabled: d.SignIn.PasswordDisabled,
		PendingSetup:     d.SignIn.PendingSetup,
	}, nil
}

// adminInternalError logs an unexpected failure and returns the generic 500.
func (a *adminStrictServer) adminInternalError(handler string, err error) error {
	a.s.logger.With(
		"service", serverLogServiceName, "handler", handler, "error", err,
	).Error("Admin request failed")
	return apierrors.NewInternalError(adminMsgInternalError)
}

// parseAdminUUID parses an id the database handed back.
func parseAdminUUID(what, id string) (openapi_types.UUID, error) {
	parsed, err := uuid.Parse(id)
	if err != nil {
		return openapi_types.UUID{}, fmt.Errorf("%s id %q is not a UUID: %w", what, id, err)
	}
	return parsed, nil
}

// adminBindErrorHandler translates parameter-binding failures from the generated
// layer into this domain's RFC 9457 400 responses.
func (s *Server) adminBindErrorHandler(w http.ResponseWriter, r *http.Request, err error) {
	apierrors.WriteJSONError(w, r, apierrors.NewBadRequestError(err.Error()))
}

// abortStartedExport aborts the connection when err ended a CSV export whose
// response had already started, and returns otherwise.
func (s *Server) abortStartedExport(w http.ResponseWriter, err error) {
	// A CSV export that failed mid-stream has already sent its 200 and part of
	// the body. Writing a problem document now would only append JSON to the
	// CSV, and ending the response normally would hand the admin a well-formed
	// but silently short file. Aborting resets the connection instead
	// (panicLoggerMiddleware re-panics http.ErrAbortHandler for net/http).
	//
	// Two kinds of error reach here once the export response started: a
	// producer failure (the pipe's adminExportStreamError) and a consumer one
	// (the client went away, or the write deadline passed), which io.Copy
	// reports unwrapped. The generated text/csv visitor sets Content-Type
	// before WriteHeader, so that header is what marks a started export.
	var streamErr *adminExportStreamError
	if errors.As(err, &streamErr) {
		s.logger.With("error", err).Error("CSV export aborted mid-stream")
		panic(http.ErrAbortHandler) //nolint:forbidigo // intentional connection abort, see above
	}
	if w.Header().Get("Content-Type") == adminExportContentType {
		s.logger.With("error", err).Warn("CSV export client went away mid-stream")
		panic(http.ErrAbortHandler) //nolint:forbidigo // intentional connection abort, see above
	}
}

// adminResponseErrorHandler writes errors returned by the strict handler
// implementations. *apierrors.APIError carries the intended RFC 9457 error;
// anything else is defensive and maps to a generic 500.
func (s *Server) adminResponseErrorHandler(w http.ResponseWriter, r *http.Request, err error) {
	s.abortStartedExport(w, err)

	// A blocked hard delete is a documented 409 payload, not a problem document:
	// the SPA renders the blocker list so the admin knows which teams to transfer
	// (#455). It travels as an error because the strict server's handler
	// signature only carries a response object OR an error.
	var blockedErr *adminDeleteBlockedError
	if errors.As(err, &blockedErr) {
		writeJSON(w, http.StatusConflict, toGenDeleteBlockedResponse(blockedErr), s.logger)
		return
	}

	var apiErr *apierrors.APIError
	if errors.As(err, &apiErr) {
		apierrors.WriteJSONError(w, r, apiErr)
		return
	}

	s.logger.With("error", err).Error("Admin strict handler failed")
	apierrors.WriteJSONError(w, r, apierrors.NewInternalError(adminMsgInternalError))
}
