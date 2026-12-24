package server

import (
	"context"
	stderrors "errors"
	"fmt"
	"unicode/utf8"

	"github.com/google/uuid"

	apierrors "github.com/vibexp/vibexp/internal/errors"
	"github.com/vibexp/vibexp/internal/models"
	organizationsgen "github.com/vibexp/vibexp/internal/server/gen/organizations"
	"github.com/vibexp/vibexp/internal/services"
)

// The organization's embedding provider (#1755).

// organizationEmbeddingProviderPathSuffix ends its path, under
// /api/v1/organizations/{organization_id}.
const organizationEmbeddingProviderPathSuffix = "/settings/embedding-provider"

// Body fields that both the body guard and the validation errors name.
const (
	fieldProviderBaseURL        = "base_url"
	fieldProviderAPIKey         = "api_key"
	fieldProviderBatchSize      = "batch_size"
	fieldProviderRequestTimeout = "request_timeout_seconds"
	fieldProviderName           = "name"
	fieldProviderType           = "provider_type"
	fieldProviderModel          = "model"
	fieldProviderConcurrency    = "concurrency"
	fieldProviderChunkSize      = "chunk_size"
	fieldProviderChunkOverlap   = "chunk_overlap"
	fieldProviderQueryPrefix    = "query_prefix"
	fieldProviderDocumentPrefix = "document_prefix"
)

// organizationEmbeddingProviderBody is the body of its PUT, as the spec's
// UpdateOrganizationEmbeddingProviderRequest lists it.
var organizationEmbeddingProviderBody = completeBody{
	required: []string{
		fieldProviderName, fieldProviderType, fieldProviderModel, fieldProviderBaseURL, fieldProviderChunkSize,
		fieldProviderChunkOverlap, fieldProviderConcurrency,
		fieldProviderBatchSize, fieldProviderRequestTimeout, fieldProviderQueryPrefix, fieldProviderDocumentPrefix,
	},
	optional: []string{fieldProviderAPIKey},
	nullable: []string{fieldProviderQueryPrefix, fieldProviderDocumentPrefix},
}

// Limits the spec documents and the generated binder does not enforce.
const (
	maxProviderNameLen         = 255
	maxProviderBaseURLLen      = 500
	maxEmbeddingChunkSize      = 100000
	maxEmbeddingConcurrency    = 100
	msgEmbeddingProviderFields = "Embedding provider validation failed. Please check the highlighted fields."
)

// GetOrganizationEmbeddingProvider handles
// GET /api/v1/organizations/{organization_id}/settings/embedding-provider
func (o *organizationsStrictServer) GetOrganizationEmbeddingProvider(
	ctx context.Context, request organizationsgen.GetOrganizationEmbeddingProviderRequestObject,
) (organizationsgen.GetOrganizationEmbeddingProviderResponseObject, error) {
	userID, err := authedUserID(ctx)
	if err != nil {
		return nil, err
	}
	provider, err := o.s.container.OrganizationEmbeddingProviderService().
		Get(ctx, userID, request.OrganizationId.String())
	if err != nil {
		return nil, organizationEmbeddingProviderError(err)
	}
	out, err := toGenOrganizationEmbeddingProvider(provider)
	if err != nil {
		return nil, err
	}
	return organizationsgen.GetOrganizationEmbeddingProvider200JSONResponse(out), nil
}

// UpdateOrganizationEmbeddingProvider handles
// PUT /api/v1/organizations/{organization_id}/settings/embedding-provider
func (o *organizationsStrictServer) UpdateOrganizationEmbeddingProvider(
	ctx context.Context, request organizationsgen.UpdateOrganizationEmbeddingProviderRequestObject,
) (organizationsgen.UpdateOrganizationEmbeddingProviderResponseObject, error) {
	userID, err := authedUserID(ctx)
	if err != nil {
		return nil, err
	}
	if request.Body == nil {
		return nil, apierrors.NewBadRequestError(completeBodyMsgRequired)
	}
	req := saveEmbeddingProviderRequestFromGen(request.Body)
	if problems := embeddingProviderProblems(&req); len(problems) > 0 {
		return nil, apierrors.NewProviderValidationError(msgEmbeddingProviderFields, problems)
	}
	provider, err := o.s.container.OrganizationEmbeddingProviderService().
		Save(ctx, userID, request.OrganizationId.String(), req)
	if err != nil {
		return nil, organizationEmbeddingProviderError(err)
	}
	out, err := toGenOrganizationEmbeddingProvider(provider)
	if err != nil {
		return nil, err
	}
	return organizationsgen.UpdateOrganizationEmbeddingProvider200JSONResponse(out), nil
}

// DeleteOrganizationEmbeddingProvider handles
// DELETE /api/v1/organizations/{organization_id}/settings/embedding-provider
func (o *organizationsStrictServer) DeleteOrganizationEmbeddingProvider(
	ctx context.Context, request organizationsgen.DeleteOrganizationEmbeddingProviderRequestObject,
) (organizationsgen.DeleteOrganizationEmbeddingProviderResponseObject, error) {
	userID, err := authedUserID(ctx)
	if err != nil {
		return nil, err
	}
	err = o.s.container.OrganizationEmbeddingProviderService().Delete(ctx, userID, request.OrganizationId.String())
	if err != nil {
		return nil, organizationEmbeddingProviderError(err)
	}
	return organizationsgen.DeleteOrganizationEmbeddingProvider204Response{}, nil
}

// ValidateOrganizationEmbeddingProvider handles
// POST /api/v1/organizations/{organization_id}/settings/embedding-provider/validate
func (o *organizationsStrictServer) ValidateOrganizationEmbeddingProvider(
	ctx context.Context, request organizationsgen.ValidateOrganizationEmbeddingProviderRequestObject,
) (organizationsgen.ValidateOrganizationEmbeddingProviderResponseObject, error) {
	userID, err := authedUserID(ctx)
	if err != nil {
		return nil, err
	}
	if request.Body == nil {
		return nil, apierrors.NewBadRequestError(completeBodyMsgRequired)
	}
	req := models.ValidateEmbeddingProviderRequest{
		ProviderType: request.Body.ProviderType, Model: request.Body.Model, BaseURL: request.Body.BaseUrl,
		BatchSize: request.Body.BatchSize, RequestTimeoutSeconds: request.Body.RequestTimeoutSeconds,
		APIKey: request.Body.ApiKey,
	}
	problems := embeddingDestinationProblems(req.ProviderType, req.Model, req.BaseURL)
	problems = appendRequestLimitErrors(problems, req.BatchSize, req.RequestTimeoutSeconds)
	if len(problems) > 0 {
		return nil, apierrors.NewProviderValidationError(msgEmbeddingProviderFields, problems)
	}
	result, err := o.s.container.OrganizationEmbeddingProviderService().
		Validate(ctx, userID, request.OrganizationId.String(), req)
	if err != nil {
		return nil, organizationEmbeddingProviderError(err)
	}
	return organizationsgen.ValidateOrganizationEmbeddingProvider200JSONResponse(
		toGenOrganizationValidateResponse(result)), nil
}

// organizationEmbeddingProviderError adds the provider's own errors to those of
// every organization setting.
func organizationEmbeddingProviderError(err error) error {
	switch {
	case stderrors.Is(err, services.ErrProviderNotFound):
		return apierrors.NewProviderNotFoundError("")
	case stderrors.Is(err, services.ErrEmbeddingProviderAPIKeyRequired):
		return apierrors.NewProviderValidationError(msgEmbeddingProviderFields, []apierrors.ValidationError{
			apierrors.NewFieldValidationError(fieldProviderAPIKey,
				"Enter the API key again when the provider type or base URL changes, "+
					"or send an empty string to store no key", "REQUIRED"),
		})
	}
	return organizationSettingsError(err)
}

// embeddingProviderProblems checks what the generated binder does not.
func embeddingProviderProblems(req *models.SaveOrganizationEmbeddingProviderRequest) []apierrors.ValidationError {
	var problems []apierrors.ValidationError
	if req.Name == "" {
		problems = append(problems, apierrors.NewRequiredFieldError(fieldProviderName))
	}
	problems = appendMaxLengthError(problems, fieldProviderName, req.Name, maxProviderNameLen)
	problems = append(problems, embeddingDestinationProblems(req.ProviderType, req.Model, req.BaseURL)...)
	problems = appendIntRangeError(problems, fieldProviderChunkSize, &req.ChunkSize, 1, maxEmbeddingChunkSize)
	// The overlap of a valid chunk size only: otherwise its range makes no sense.
	if req.ChunkSize >= 1 {
		problems = appendIntRangeError(problems, fieldProviderChunkOverlap, &req.ChunkOverlap, 0, req.ChunkSize-1)
	}
	problems = appendIntRangeError(problems, fieldProviderConcurrency, &req.Concurrency, 1, maxEmbeddingConcurrency)
	problems = appendRequestLimitErrors(problems, &req.BatchSize, &req.RequestTimeoutSeconds)
	return appendPrefixLengthErrors(problems, req.QueryPrefix, req.DocumentPrefix)
}

// embeddingDestinationProblems checks the fields a save and a connection test share.
func embeddingDestinationProblems(providerType, model, baseURL string) []apierrors.ValidationError {
	var problems []apierrors.ValidationError
	switch providerType {
	case services.ProviderTypeOpenAICompatible:
	case "":
		problems = append(problems, apierrors.NewRequiredFieldError(fieldProviderType))
	default:
		problems = append(problems, apierrors.NewInvalidValueError(
			fieldProviderType, []string{services.ProviderTypeOpenAICompatible}))
	}
	if model == "" {
		problems = append(problems, apierrors.NewRequiredFieldError(fieldProviderModel))
	}
	problems = appendMaxLengthError(problems, fieldProviderModel, model, maxProviderNameLen)
	if baseURL == "" {
		return append(problems, apierrors.NewRequiredFieldError(fieldProviderBaseURL))
	}
	if err := services.ValidateProviderBaseURL(baseURL); err != nil {
		problems = append(problems, apierrors.NewFieldValidationError(fieldProviderBaseURL,
			"Field 'base_url' must be an http or https URL with a host and without credentials",
			apierrors.CodeInvalidFormat))
	}
	return appendMaxLengthError(problems, fieldProviderBaseURL, baseURL, maxProviderBaseURLLen)
}

func saveEmbeddingProviderRequestFromGen(
	body *organizationsgen.UpdateOrganizationEmbeddingProviderRequest,
) models.SaveOrganizationEmbeddingProviderRequest {
	return models.SaveOrganizationEmbeddingProviderRequest{
		Name:                  body.Name,
		ProviderType:          body.ProviderType,
		Model:                 body.Model,
		BaseURL:               body.BaseUrl,
		ChunkSize:             body.ChunkSize,
		ChunkOverlap:          body.ChunkOverlap,
		Concurrency:           body.Concurrency,
		BatchSize:             body.BatchSize,
		RequestTimeoutSeconds: body.RequestTimeoutSeconds,
		QueryPrefix:           body.QueryPrefix,
		DocumentPrefix:        body.DocumentPrefix,
		APIKey:                body.ApiKey,
	}
}

func toGenOrganizationEmbeddingProvider(
	provider *models.EmbeddingProviderResponse,
) (organizationsgen.OrganizationEmbeddingProvider, error) {
	id, err := uuid.Parse(provider.ID)
	if err != nil {
		return organizationsgen.OrganizationEmbeddingProvider{}, fmt.Errorf("embedding provider id: %w", err)
	}
	baseURL := ""
	if provider.BaseURL != nil {
		baseURL = *provider.BaseURL
	}
	return organizationsgen.OrganizationEmbeddingProvider{
		Id:                    id,
		Name:                  provider.Name,
		ProviderType:          provider.ProviderType,
		Model:                 provider.Model,
		BaseUrl:               baseURL,
		ChunkSize:             provider.ChunkSize,
		ChunkOverlap:          provider.ChunkOverlap,
		Concurrency:           provider.Concurrency,
		BatchSize:             provider.BatchSize,
		RequestTimeoutSeconds: provider.RequestTimeoutSeconds,
		QueryPrefix:           provider.QueryPrefix,
		DocumentPrefix:        provider.DocumentPrefix,
		HasApiKey:             provider.HasAPIKey,
		CreatedAt:             provider.CreatedAt,
		UpdatedAt:             provider.UpdatedAt,
	}, nil
}

func toGenOrganizationValidateResponse(
	result *models.ValidateEmbeddingProviderResponse,
) organizationsgen.ValidateEmbeddingProviderResponse {
	out := organizationsgen.ValidateEmbeddingProviderResponse{
		IsValid: result.IsValid,
		Message: result.Message,
	}
	out.Details = &struct {
		Dimension      *int    `json:"dimension,omitempty"`
		ErrorDetails   *string `json:"error_details,omitempty"`
		ResponseTimeMs *int    `json:"response_time_ms,omitempty"`
		StatusCode     *int    `json:"status_code,omitempty"`
	}{
		Dimension:      optionalInt(result.Details.Dimension),
		ErrorDetails:   optionalString(result.Details.ErrorDetails),
		ResponseTimeMs: optionalInt(result.Details.ResponseTime),
		StatusCode:     optionalInt(result.Details.StatusCode),
	}
	return out
}

// appendMaxLengthError reports a value longer than maxLength characters.
func appendMaxLengthError(
	problems []apierrors.ValidationError, field, value string, maxLength int,
) []apierrors.ValidationError {
	if utf8.RuneCountInString(value) <= maxLength {
		return problems
	}
	return append(problems, apierrors.NewMaxLengthError(field, maxLength))
}
