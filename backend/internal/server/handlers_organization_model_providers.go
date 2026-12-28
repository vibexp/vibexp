package server

import (
	"context"
	"errors"
	"unicode/utf8"

	"github.com/google/uuid"

	apierrors "github.com/vibexp/vibexp/internal/errors"
	"github.com/vibexp/vibexp/internal/models"
	modelprovidersgen "github.com/vibexp/vibexp/internal/server/gen/modelproviders"
	organizationsgen "github.com/vibexp/vibexp/internal/server/gen/organizations"
	"github.com/vibexp/vibexp/internal/services"
)

// Model providers of an organization (#1754, epic #1727). The operations are
// generated into the Organizations domain but reuse the schemas of the teams'
// providers, so the generated types of the two domains are identical and
// convert into each other. Request and response mapping therefore stays with
// the team handlers, in model_provider_strict_handlers.go.

// Storage limits of model_providers, as the spec's maxLength for the first two.
const (
	modelProviderNameMaxLen    = 255
	modelProviderTypeMaxLen    = 100
	modelProviderBaseURLMaxLen = 500
)

// ListOrganizationModelProviders handles
// GET /api/v1/organizations/{organization_id}/settings/model-providers
func (o *organizationsStrictServer) ListOrganizationModelProviders(
	ctx context.Context, request organizationsgen.ListOrganizationModelProvidersRequestObject,
) (organizationsgen.ListOrganizationModelProvidersResponseObject, error) {
	userID, err := authedUserID(ctx)
	if err != nil {
		return nil, err
	}
	providers, err := o.s.container.OrganizationModelProviderService().List(ctx, userID, request.OrganizationId.String())
	if err != nil {
		return nil, organizationModelProviderError(err, "")
	}
	// A bare array: never null.
	out := make(organizationsgen.ListOrganizationModelProviders200JSONResponse, 0, len(providers))
	for i := range providers {
		out = append(out, toGenOrganizationModelProvider(providers[i]))
	}
	return out, nil
}

// CreateOrganizationModelProvider handles
// POST /api/v1/organizations/{organization_id}/settings/model-providers
func (o *organizationsStrictServer) CreateOrganizationModelProvider(
	ctx context.Context, request organizationsgen.CreateOrganizationModelProviderRequestObject,
) (organizationsgen.CreateOrganizationModelProviderResponseObject, error) {
	userID, err := authedUserID(ctx)
	if err != nil {
		return nil, err
	}
	if request.Body == nil {
		return nil, apierrors.NewBadRequestError(msgInvalidBodyWellFormedJSON)
	}
	body := modelprovidersgen.CreateModelProviderJSONRequestBody(*request.Body)
	req := createModelProviderRequestFromGen(&body)
	if apiErr := validateOrganizationModelProviderFields(
		&req.Name, &req.ProviderType, &req.Model, req.BaseURL); apiErr != nil {
		return nil, apiErr
	}
	provider, err := o.s.container.OrganizationModelProviderService().Create(
		ctx, userID, request.OrganizationId.String(), req)
	if err != nil {
		return nil, organizationModelProviderError(err, "")
	}
	return organizationsgen.CreateOrganizationModelProvider201JSONResponse(
		toGenOrganizationModelProvider(*provider)), nil
}

// UpdateOrganizationModelProvider handles
// PATCH /api/v1/organizations/{organization_id}/settings/model-providers/{provider_id}
func (o *organizationsStrictServer) UpdateOrganizationModelProvider(
	ctx context.Context, request organizationsgen.UpdateOrganizationModelProviderRequestObject,
) (organizationsgen.UpdateOrganizationModelProviderResponseObject, error) {
	userID, err := authedUserID(ctx)
	if err != nil {
		return nil, err
	}
	if request.Body == nil {
		return nil, apierrors.NewBadRequestError(msgInvalidBodyWellFormedJSON)
	}
	body := modelprovidersgen.UpdateModelProviderJSONRequestBody(*request.Body)
	req := updateModelProviderRequestFromGen(&body)
	if apiErr := validateOrganizationModelProviderFields(
		req.Name, req.ProviderType, req.Model, req.BaseURL); apiErr != nil {
		return nil, apiErr
	}
	providerID := request.ProviderId.String()
	provider, err := o.s.container.OrganizationModelProviderService().Update(
		ctx, userID, request.OrganizationId.String(), providerID, req)
	if err != nil {
		return nil, organizationModelProviderError(err, providerID)
	}
	return organizationsgen.UpdateOrganizationModelProvider200JSONResponse(
		toGenOrganizationModelProvider(*provider)), nil
}

// DeleteOrganizationModelProvider handles
// DELETE /api/v1/organizations/{organization_id}/settings/model-providers/{provider_id}
func (o *organizationsStrictServer) DeleteOrganizationModelProvider(
	ctx context.Context, request organizationsgen.DeleteOrganizationModelProviderRequestObject,
) (organizationsgen.DeleteOrganizationModelProviderResponseObject, error) {
	userID, err := authedUserID(ctx)
	if err != nil {
		return nil, err
	}
	providerID := request.ProviderId.String()
	if err := o.s.container.OrganizationModelProviderService().Delete(
		ctx, userID, request.OrganizationId.String(), providerID); err != nil {
		return nil, organizationModelProviderError(err, providerID)
	}
	return organizationsgen.DeleteOrganizationModelProvider204Response{}, nil
}

// ValidateOrganizationModelProvider handles
// POST /api/v1/organizations/{organization_id}/settings/model-providers/validate
func (o *organizationsStrictServer) ValidateOrganizationModelProvider(
	ctx context.Context, request organizationsgen.ValidateOrganizationModelProviderRequestObject,
) (organizationsgen.ValidateOrganizationModelProviderResponseObject, error) {
	userID, err := authedUserID(ctx)
	if err != nil {
		return nil, err
	}
	if request.Body == nil {
		return nil, apierrors.NewBadRequestError(msgInvalidBodyWellFormedJSON)
	}
	body := modelprovidersgen.ValidateModelProviderJSONRequestBody(*request.Body)
	req := validateModelProviderRequestFromGen(&body)
	if apiErr := validateModelProviderProbeFields(&req); apiErr != nil {
		return nil, apiErr
	}
	result, err := o.s.container.OrganizationModelProviderService().Validate(
		ctx, userID, request.OrganizationId.String(), req)
	if err != nil {
		return nil, organizationModelProviderError(err, "")
	}
	return organizationsgen.ValidateOrganizationModelProvider200JSONResponse(
		toGenValidateModelProviderResponse(result)), nil
}

// ListOrganizationProviderModels handles
// POST /api/v1/organizations/{organization_id}/settings/model-providers/models
func (o *organizationsStrictServer) ListOrganizationProviderModels(
	ctx context.Context, request organizationsgen.ListOrganizationProviderModelsRequestObject,
) (organizationsgen.ListOrganizationProviderModelsResponseObject, error) {
	userID, err := authedUserID(ctx)
	if err != nil {
		return nil, err
	}
	if request.Body == nil {
		return nil, apierrors.NewBadRequestError(msgInvalidBodyWellFormedJSON)
	}
	body := modelprovidersgen.ListProviderModelsJSONRequestBody(*request.Body)
	req := listProviderModelsRequestFromGen(&body)
	if apiErr := validateListProviderModelsFields(&req); apiErr != nil {
		return nil, apiErr
	}
	result, err := o.s.container.OrganizationModelProviderService().ListModels(
		ctx, userID, request.OrganizationId.String(), req)
	if err != nil {
		return nil, organizationModelProviderError(err, req.ProviderID)
	}
	list := toGenProviderModelList(result)
	out := organizationsgen.ListOrganizationProviderModels200JSONResponse{
		Supported: list.Supported,
		Models:    make([]organizationsgen.ProviderModel, 0, len(list.Models)),
	}
	for _, model := range list.Models {
		out.Models = append(out.Models, organizationsgen.ProviderModel(model))
	}
	if list.Message != nil {
		message := organizationsgen.ProviderModelListMessage(*list.Message)
		out.Message = &message
	}
	return out, nil
}

// CopyOrganizationModelProvidersFromTeam handles
// POST /api/v1/organizations/{organization_id}/settings/model-providers/copy-from-team
func (o *organizationsStrictServer) CopyOrganizationModelProvidersFromTeam(
	ctx context.Context, request organizationsgen.CopyOrganizationModelProvidersFromTeamRequestObject,
) (organizationsgen.CopyOrganizationModelProvidersFromTeamResponseObject, error) {
	userID, err := authedUserID(ctx)
	if err != nil {
		return nil, err
	}
	if request.Body == nil {
		return nil, apierrors.NewBadRequestError(completeBodyMsgRequired)
	}
	var providerIDs []string
	if request.Body.ProviderIds != nil {
		providerIDs = make([]string, 0, len(*request.Body.ProviderIds))
		for _, id := range *request.Body.ProviderIds {
			providerIDs = append(providerIDs, id.String())
		}
	}
	input := services.CopyOrganizationModelProvidersInput{
		OrganizationSettingsCopyInput: services.OrganizationSettingsCopyInput{
			SourceTeamID: request.Body.SourceTeamId.String(),
			Replace:      request.Body.Replace != nil && *request.Body.Replace,
		},
		ProviderIDs: providerIDs,
	}
	res, err := o.s.container.OrganizationModelProviderService().CopyFromTeam(
		ctx, userID, request.OrganizationId.String(), input)
	if err != nil {
		return nil, organizationModelProviderError(err, "")
	}
	out, err := toGenCopyOrganizationModelProvidersResponse(res)
	if err != nil {
		return nil, err
	}
	return organizationsgen.CopyOrganizationModelProvidersFromTeam200JSONResponse(out), nil
}

func toGenCopyOrganizationModelProvidersResponse(
	res *models.CopyOrganizationModelProvidersResult,
) (organizationsgen.CopyOrganizationModelProvidersResponse, error) {
	copied := make([]organizationsgen.ModelProviderResponse, 0, len(res.Copied))
	for i := range res.Copied {
		copied = append(copied, toGenOrganizationModelProvider(res.Copied[i]))
	}
	replaced := make([]organizationsgen.ModelProviderResponse, 0, len(res.Replaced))
	for i := range res.Replaced {
		replaced = append(replaced, toGenOrganizationModelProvider(res.Replaced[i]))
	}
	skipped := make([]organizationsgen.SkippedModelProviderCopy, 0, len(res.Skipped))
	for _, s := range res.Skipped {
		srcID, err := uuid.Parse(s.SourceProviderID)
		if err != nil {
			return organizationsgen.CopyOrganizationModelProvidersResponse{}, err
		}
		dstID, err := uuid.Parse(s.ExistingProviderID)
		if err != nil {
			return organizationsgen.CopyOrganizationModelProvidersResponse{}, err
		}
		skipped = append(skipped, organizationsgen.SkippedModelProviderCopy{
			SourceProviderId:   srcID,
			ExistingProviderId: dstID,
			Name:               s.Name,
			Reason:             organizationsgen.SkippedModelProviderCopyReason(s.Reason),
		})
	}
	return organizationsgen.CopyOrganizationModelProvidersResponse{
		Copied:   copied,
		Replaced: replaced,
		Skipped:  skipped,
	}, nil
}

func toGenOrganizationModelProvider(provider models.ModelProviderResponse) organizationsgen.ModelProviderResponse {
	return organizationsgen.ModelProviderResponse(toGenModelProviderResponse(provider))
}

// validateOrganizationModelProviderFields checks the text fields of a create or
// an update. A nil field is not sent and stays as it is; name, provider_type
// and model must not be empty when they are. The lengths are what the database
// stores, so a longer value is a 400 and not a failed write.
func validateOrganizationModelProviderFields(name, providerType, model, baseURL *string) error {
	var invalid []apierrors.ValidationError
	check := func(field string, value *string, maxLen int, optional bool) {
		switch {
		case value == nil:
		case *value == "" && !optional:
			invalid = append(invalid, apierrors.NewRequiredFieldError(field))
		case utf8.RuneCountInString(*value) > maxLen:
			invalid = append(invalid, apierrors.NewMaxLengthError(field, maxLen))
		}
	}
	check("name", name, modelProviderNameMaxLen, false)
	check("provider_type", providerType, modelProviderTypeMaxLen, false)
	check("model", model, modelProviderNameMaxLen, false)
	check("base_url", baseURL, modelProviderBaseURLMaxLen, true)
	if len(invalid) == 0 {
		return nil
	}
	return apierrors.NewModelProviderValidationError(msgModelProviderValidationFailed, invalid)
}

// organizationModelProviderError maps what the service returns to an API error;
// whatever is left goes through organizationSettingsError.
func organizationModelProviderError(err error, providerID string) error {
	switch {
	case errors.Is(err, services.ErrModelProviderNotFound):
		return apierrors.NewModelProviderNotFoundError(providerID)
	case errors.Is(err, services.ErrModelProviderAlreadyExists):
		return apierrors.NewModelProviderAlreadyExistsError("")
	case errors.Is(err, services.ErrModelProviderConflict):
		return apierrors.NewResourceConflictError("model provider",
			"The model providers were changed by someone else at the same time. Reload them and try again.")
	case errors.Is(err, services.ErrModelProviderKeyRequired):
		return apierrors.NewModelProviderValidationError(
			"The stored API key is only used with the base URL and provider type it was entered for. "+
				"Send api_key to use another one.",
			[]apierrors.ValidationError{apierrors.NewRequiredFieldError("api_key")})
	}
	return organizationSettingsError(err)
}
