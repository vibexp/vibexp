package server

import (
	"context"
	stderrors "errors"
	"fmt"
	"net/http"

	"github.com/google/uuid"
	openapi_types "github.com/oapi-codegen/runtime/types"

	apierrors "github.com/vibexp/vibexp/internal/errors"
	"github.com/vibexp/vibexp/internal/models"
	embeddingprovidersgen "github.com/vibexp/vibexp/internal/server/gen/embeddingproviders"
	"github.com/vibexp/vibexp/internal/services"
)

// embeddingProvidersStrictServer implements the generated
// embeddingprovidersgen.StrictServerInterface (issue #472, epic #122): the six
// embedding-provider CRUD/validate operations, each mounted twice (bare and
// under `settings/`), and the settings-only copy. The mounts share the
// unexported implementations, so the generated methods below are thin adapters
// and the behaviour of a pair cannot drift.
//
// Errors are returned as *apierrors.APIError and written by
// embeddingProvidersResponseErrorHandler, which keeps the RFC 9457 bodies and
// the PROVIDER_* codes byte-identical to the hand-marshaled handlers this
// replaced.
type embeddingProvidersStrictServer struct {
	s *Server
}

var _ embeddingprovidersgen.StrictServerInterface = (*embeddingProvidersStrictServer)(nil)

// --- Bare mount (/api/v1/{team_id}/embedding-providers) ----------------------

func (e *embeddingProvidersStrictServer) ListEmbeddingProviders(
	ctx context.Context, request embeddingprovidersgen.ListEmbeddingProvidersRequestObject,
) (embeddingprovidersgen.ListEmbeddingProvidersResponseObject, error) {
	providers, err := e.list(ctx, request.TeamId)
	if err != nil {
		return nil, err
	}
	return embeddingprovidersgen.ListEmbeddingProviders200JSONResponse(providers), nil
}

func (e *embeddingProvidersStrictServer) GetEmbeddingProvider(
	ctx context.Context, request embeddingprovidersgen.GetEmbeddingProviderRequestObject,
) (embeddingprovidersgen.GetEmbeddingProviderResponseObject, error) {
	provider, err := e.get(ctx, request.TeamId, request.Id)
	if err != nil {
		return nil, err
	}
	return embeddingprovidersgen.GetEmbeddingProvider200JSONResponse(provider), nil
}

// --- Settings mount (/api/v1/{team_id}/settings/embedding-providers) ---------

func (e *embeddingProvidersStrictServer) ListEmbeddingProvidersSettings(
	ctx context.Context, request embeddingprovidersgen.ListEmbeddingProvidersSettingsRequestObject,
) (embeddingprovidersgen.ListEmbeddingProvidersSettingsResponseObject, error) {
	providers, err := e.list(ctx, request.TeamId)
	if err != nil {
		return nil, err
	}
	return embeddingprovidersgen.ListEmbeddingProvidersSettings200JSONResponse(providers), nil
}

func (e *embeddingProvidersStrictServer) GetEmbeddingProviderSettings(
	ctx context.Context, request embeddingprovidersgen.GetEmbeddingProviderSettingsRequestObject,
) (embeddingprovidersgen.GetEmbeddingProviderSettingsResponseObject, error) {
	provider, err := e.get(ctx, request.TeamId, request.Id)
	if err != nil {
		return nil, err
	}
	return embeddingprovidersgen.GetEmbeddingProviderSettings200JSONResponse(provider), nil
}

// --- Shared implementations --------------------------------------------------

// list is the shared implementation behind ListEmbeddingProviders and its
// settings twin.
func (e *embeddingProvidersStrictServer) list(
	ctx context.Context, teamID openapi_types.UUID,
) ([]embeddingprovidersgen.EmbeddingProviderResponse, error) {
	providers, err := e.s.container.EmbeddingProviderService().
		GetEmbeddingProvidersByTeamID(ctx, teamID.String())
	if err != nil {
		e.s.logger.With(
			"service", serverLogServiceName,
			"handler", "ListEmbeddingProviders",
			"user_id", loggableUserID(ctx),
			"error", fmt.Sprintf("%+v", err),
		).Error("Failed to get embedding providers")
		return nil, apierrors.NewDatabaseError(
			"Failed to retrieve embedding providers. Please try again later.",
		)
	}

	// The response is a bare JSON array, so an empty result must marshal as `[]`
	// and never `null`. Generated response types cannot use models.JSONArray[T],
	// so the guarantee is made here at the single construction site (#125).
	out := make([]embeddingprovidersgen.EmbeddingProviderResponse, 0, len(providers))
	for i := range providers {
		out = append(out, toGenEmbeddingProviderResponse(providers[i]))
	}
	return out, nil
}

// get is the shared implementation behind GetEmbeddingProvider and its settings
// twin.
func (e *embeddingProvidersStrictServer) get(
	ctx context.Context, teamID openapi_types.UUID, providerID string,
) (embeddingprovidersgen.EmbeddingProviderResponse, error) {
	var zero embeddingprovidersgen.EmbeddingProviderResponse

	if apiErr := requireProviderID(providerID); apiErr != nil {
		return zero, apiErr
	}

	provider, err := e.s.container.EmbeddingProviderService().
		GetEmbeddingProvider(ctx, teamID.String(), providerID)
	if err != nil {
		e.s.logger.With(
			"service", serverLogServiceName,
			"handler", "GetEmbeddingProvider",
			"user_id", loggableUserID(ctx),
			"provider_id", providerID,
			"error", fmt.Sprintf("%+v", err),
		).Error("Failed to get embedding provider")
		if stderrors.Is(err, services.ErrProviderNotFound) {
			return zero, apierrors.NewProviderNotFoundError(providerID)
		}
		return zero, apierrors.NewDatabaseError(fmt.Sprintf(
			"Failed to retrieve embedding provider '%s'. Please try again later.", providerID,
		))
	}

	return toGenEmbeddingProviderResponse(*provider), nil
}

// --- Validation --------------------------------------------------------------

// requireProviderID rejects an empty {id} path segment with the same
// PROVIDER_VALIDATION_FAILED body the chi handlers produced. chi cannot actually
// route an empty segment to these operations, so this is a defensive guard kept
// for parity.
func requireProviderID(providerID string) error {
	if providerID != "" {
		return nil
	}
	return apierrors.NewProviderValidationError(
		msgProviderIDRequiredInPath,
		[]apierrors.ValidationError{apierrors.NewRequiredFieldError("id")},
	)
}

// loggableUserID returns the authenticated user id for log lines on the two read
// operations, which do not otherwise need it. It never fails the request: the
// auth middleware guarantees the value, and a missing one must not turn a
// readable error log into a 401.
func loggableUserID(ctx context.Context) string {
	userID, _ := ctx.Value(contextKeyUserID).(string)
	return userID
}

// providerPermissionError maps a service permission failure to this domain's
// 403, mirroring writeIfPermissionDenied for the strict-server path. It returns
// nil when err is not a permission failure, so callers keep their "check this
// first" ordering.
func providerPermissionError(err error) error {
	if !stderrors.Is(err, services.ErrPermissionDenied) {
		return nil
	}
	return apierrors.NewForbiddenError(providerPermissionMessage)
}

// --- Conversion --------------------------------------------------------------

// derefConfiguration unwraps the generated `*map[string]interface{}` into the
// domain's plain map, keeping nil as nil so an omitted `configuration` is not
// turned into an empty object.
func derefConfiguration(cfg *map[string]interface{}) map[string]interface{} {
	if cfg == nil {
		return nil
	}
	return *cfg
}

// toGenEmbeddingProviderResponse converts the domain read model to the generated
// response type. api_key_encrypted has no counterpart in the generated struct,
// so the encrypted key cannot leak by construction — the old hand-marshaled path
// had to nil it out explicitly.
func toGenEmbeddingProviderResponse(
	provider models.EmbeddingProviderResponse,
) embeddingprovidersgen.EmbeddingProviderResponse {
	return embeddingprovidersgen.EmbeddingProviderResponse{
		Id:                    provider.ID,
		UserId:                provider.UserID,
		TeamId:                parseOptionalUUID(provider.TeamID),
		Name:                  provider.Name,
		ProviderType:          provider.ProviderType,
		Model:                 provider.Model,
		ChunkSize:             provider.ChunkSize,
		ChunkOverlap:          provider.ChunkOverlap,
		Concurrency:           provider.Concurrency,
		BatchSize:             provider.BatchSize,
		RequestTimeoutSeconds: provider.RequestTimeoutSeconds,
		QueryPrefix:           provider.QueryPrefix,
		DocumentPrefix:        provider.DocumentPrefix,
		IsDefault:             provider.IsDefault,
		BaseUrl:               provider.BaseURL,
		Configuration:         provider.Configuration,
		CreatedAt:             provider.CreatedAt,
		UpdatedAt:             provider.UpdatedAt,
		Version:               provider.Version,
		HasApiKey:             provider.HasAPIKey,
	}
}

// parseOptionalUUID converts the stored team id to the generated
// `format: uuid` field. A stored value that is not a UUID is dropped rather than
// emitted, because an invalid uuid would fail spec validation for every caller.
func parseOptionalUUID(value *string) *openapi_types.UUID {
	if value == nil || *value == "" {
		return nil
	}
	parsed, err := uuid.Parse(*value)
	if err != nil {
		return nil
	}
	return &parsed
}

func optionalInt(value int) *int {
	if value == 0 {
		return nil
	}
	return &value
}

func optionalString(value string) *string {
	if value == "" {
		return nil
	}
	return &value
}

// --- Transport error handlers -------------------------------------------------

// embeddingProvidersBindErrorHandler translates parameter- and body-binding
// failures from the generated layer into this domain's RFC 9457 400 responses.
// A malformed JSON body keeps the exact message the hand-written decoder used,
// so clients that matched on it are unaffected.
func (s *Server) embeddingProvidersBindErrorHandler(w http.ResponseWriter, r *http.Request, err error) {
	var invalidParam *embeddingprovidersgen.InvalidParamFormatError
	if stderrors.As(err, &invalidParam) {
		if invalidParam.ParamName == "team_id" {
			apierrors.WriteJSONError(w, r, apierrors.NewBadRequestError("team_id must be a valid UUID"))
			return
		}
		apierrors.WriteJSONError(w, r, apierrors.NewBadRequestError(err.Error()))
		return
	}

	apierrors.WriteJSONError(w, r, apierrors.NewBadRequestError(msgInvalidBodyWellFormedJSON))
}

// embeddingProvidersResponseErrorHandler writes errors returned by the strict
// handler implementations. *apierrors.APIError carries the intended RFC 9457
// error; anything else is defensive and maps to a generic 500.
func (s *Server) embeddingProvidersResponseErrorHandler(w http.ResponseWriter, r *http.Request, err error) {
	var apiErr *apierrors.APIError
	if stderrors.As(err, &apiErr) {
		apierrors.WriteJSONError(w, r, apiErr)
		return
	}

	s.logger.With("error", err).Error("EmbeddingProviders strict handler failed")
	apierrors.WriteJSONError(w, r, apierrors.NewInternalError("Internal server error"))
}
