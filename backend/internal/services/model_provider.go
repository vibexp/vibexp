package services

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/vibexp/vibexp/internal/authz"
	"github.com/vibexp/vibexp/internal/config"
	"github.com/vibexp/vibexp/internal/models"
	"github.com/vibexp/vibexp/internal/repositories"
	"github.com/vibexp/vibexp/internal/services/audit"
)

type ModelProviderService struct {
	repo repositories.ModelProviderRepository
	enc  EncryptionServiceInterface
	// guard bounds every outbound request made with a caller-supplied base_url (#464).
	guard *ssrfGuard
	// authz gates the mutating provider operations; provider rows hold encrypted
	// API keys and choose where the team's model traffic goes (#464).
	authz AuthorizationServiceInterface
	// overrides says whether the team's organization lets it have providers of
	// its own, and providers which ones it may use (#1754).
	overrides TeamOverrideChecker
	providers *ModelProviderResolver
	// audit records the compensating trail for a cross-team copy (#828/#830):
	// a credential arriving from another team is the one provider mutation the
	// destination's own members did not author.
	audit TeamSettingsAuditServiceInterface
	teamSettingsAuditor
}

// ModelProviderServiceOption customizes a ModelProviderService.
type ModelProviderServiceOption func(*ModelProviderService)

// WithModelProviderAuditRecorder records changes in the instance audit log (#1520).
func WithModelProviderAuditRecorder(recorder audit.Recorder) ModelProviderServiceOption {
	return func(s *ModelProviderService) { s.recorder = recorder }
}

// Ensure ModelProviderService implements ModelProviderServiceInterface
var _ ModelProviderServiceInterface = (*ModelProviderService)(nil)

func NewModelProviderService(
	repo repositories.ModelProviderRepository,
	enc EncryptionServiceInterface,
	cfg *config.Config,
	authz AuthorizationServiceInterface,
	overrides TeamOverrideChecker,
	audit TeamSettingsAuditServiceInterface,
	opts ...ModelProviderServiceOption,
) *ModelProviderService {
	mps := &ModelProviderService{
		repo:      repo,
		enc:       enc,
		guard:     ssrfGuardForConfig(cfg),
		authz:     authz,
		overrides: overrides,
		providers: NewModelProviderResolver(repo, overrides),
		audit:     audit,
	}
	for _, opt := range opts {
		opt(mps)
	}
	return mps
}

// authorizeProviderMutation gates create/update/delete/validate. A nil authz is
// a wiring bug — fail closed rather than allow.
func (mps *ModelProviderService) authorizeProviderMutation(
	ctx context.Context, userID, teamID string,
) error {
	if mps.authz == nil {
		return fmt.Errorf("%w: authorization service is not configured", ErrPermissionDenied)
	}
	return mps.authz.Can(ctx, userID, teamID, authz.TeamUpdate)
}

// authorizeProviderOverride gates what gives the team a provider of its own:
// create, update and copy. Deleting is not gated by it, so a team can always
// remove a key it stored.
func (mps *ModelProviderService) authorizeProviderOverride(ctx context.Context, teamID string) error {
	if mps.overrides == nil {
		return fmt.Errorf("team override policy is not configured")
	}
	return mps.overrides.AuthorizeTeamWrite(ctx, teamID, models.OrganizationSettingGroupModelProviders)
}

// encrypt delegates to the shared, fail-closed EncryptionService, preserving the
// empty-string passthrough so a provider stored without an API key round-trips as
// "" rather than erroring (the shared service rejects empty input).
func (mps *ModelProviderService) encrypt(plaintext string) (string, error) {
	if plaintext == "" {
		return "", nil
	}
	return mps.enc.Encrypt(plaintext)
}

func (mps *ModelProviderService) decrypt(ciphertext string) (string, error) {
	if ciphertext == "" {
		return "", nil
	}
	return mps.enc.Decrypt(ciphertext)
}

func (mps *ModelProviderService) prepareAPIKey(req models.CreateModelProviderRequest) (*string, error) {
	if req.APIKey == nil || *req.APIKey == "" {
		return nil, nil
	}

	encrypted, err := mps.encrypt(*req.APIKey)
	if err != nil {
		return nil, fmt.Errorf("failed to encrypt API key: %w", err)
	}
	return &encrypted, nil
}

func (mps *ModelProviderService) prepareConfiguration(req models.CreateModelProviderRequest) (string, error) {
	if req.Configuration == nil {
		return "{}", nil
	}

	configBytes, err := json.Marshal(req.Configuration)
	if err != nil {
		return "", fmt.Errorf("failed to marshal configuration: %w", err)
	}
	return string(configBytes), nil
}

// buildModelProvider builds the row a create stores. The caller sets its owner.
func (mps *ModelProviderService) buildModelProvider(
	userID string, req models.CreateModelProviderRequest,
) (*models.ModelProvider, error) {
	encryptedAPIKey, err := mps.prepareAPIKey(req)
	if err != nil {
		return nil, err
	}
	configJSON, err := mps.prepareConfiguration(req)
	if err != nil {
		return nil, err
	}

	isDefault := false
	if req.IsDefault != nil {
		isDefault = *req.IsDefault
	}

	now := time.Now()
	return &models.ModelProvider{
		UserID:          userID,
		Name:            req.Name,
		ProviderType:    req.ProviderType,
		Model:           req.Model,
		IsDefault:       isDefault,
		BaseURL:         req.BaseURL,
		APIKeyEncrypted: encryptedAPIKey,
		Configuration:   configJSON,
		CreatedAt:       now,
		UpdatedAt:       now,
	}, nil
}

func (mps *ModelProviderService) CreateModelProvider(
	ctx context.Context,
	teamID, userID string,
	req models.CreateModelProviderRequest,
) (*models.ModelProvider, error) {
	if mps == nil || mps.repo == nil {
		return nil, fmt.Errorf("ModelProviderService is nil")
	}

	if authzErr := mps.authorizeProviderMutation(ctx, userID, teamID); authzErr != nil {
		return nil, authzErr
	}

	if err := mps.authorizeProviderOverride(ctx, teamID); err != nil {
		return nil, err
	}

	provider, err := mps.buildModelProvider(userID, req)
	if err != nil {
		return nil, err
	}
	provider.TeamID = &teamID

	if err := mps.repo.Create(ctx, provider); err != nil {
		if isDuplicateProviderError(err) {
			return nil, fmt.Errorf("%w: %s", ErrModelProviderAlreadyExists, req.Name)
		}
		return nil, fmt.Errorf("failed to create model provider: %w", err)
	}

	mps.record(ctx, providerChange(providerWrite{
		TeamID: teamID, ActorID: userID, Surface: teamSettingsSurfaceModelProvider, Action: teamSettingsActionCreate,
		ProviderID: provider.ID, After: modelProviderAuditValues(provider),
		APIKeySet:        nonEmpty(req.APIKey),
		ConfigurationSet: configurationSet(provider.Configuration),
	}))

	return provider, nil
}

// GetModelProvidersByTeamID returns the team's own providers.
func (mps *ModelProviderService) GetModelProvidersByTeamID(
	ctx context.Context, teamID string,
) ([]models.ModelProviderResponse, error) {
	if mps == nil || mps.repo == nil {
		return nil, fmt.Errorf("ModelProviderService is nil")
	}

	// Use repository to list providers with no filters (get all for the team)
	filters := repositories.ModelProviderFilters{
		Page:  1,
		Limit: 1000, // Get all providers for the team
	}

	providers, _, err := mps.repo.List(ctx, teamID, filters)
	if err != nil {
		return nil, fmt.Errorf("failed to query model providers: %w", err)
	}

	// Convert to response format
	responses := make([]models.ModelProviderResponse, 0, len(providers))
	for i := range providers {
		responses = append(responses, maskedModelProvider(&providers[i]))
	}

	return responses, nil
}

// ListForTeam implements ModelProviderServiceInterface.
func (mps *ModelProviderService) ListForTeam(
	ctx context.Context, teamID string,
) ([]models.ModelProviderResponse, error) {
	responses, err := mps.GetModelProvidersByTeamID(ctx, teamID)
	if err != nil {
		return nil, err
	}
	scope, err := mps.providers.policy(ctx, teamID)
	if err != nil {
		return nil, err
	}
	inherited, err := mps.repo.ListForOrganization(ctx, scope.OrganizationID)
	if err != nil {
		return nil, fmt.Errorf("failed to query the organization's model providers: %w", err)
	}
	for i := range inherited {
		responses = append(responses, inheritedModelProvider(&inherited[i]))
	}
	return responses, nil
}

// maskedModelProvider is the read model of a stored provider: has_api_key says
// whether a key is stored, and the key itself is dropped.
func maskedModelProvider(provider *models.ModelProvider) models.ModelProviderResponse {
	response := models.ModelProviderResponse{
		ModelProvider: *provider,
		HasAPIKey:     nonEmpty(provider.APIKeyEncrypted),
	}
	response.APIKeyEncrypted = nil
	return response
}

// inheritedModelProvider is what a team sees of a provider of its organization.
// Every member of the team can read it, so it leaves out the base URL and the
// free-form configuration, which only the organization's admins maintain.
func inheritedModelProvider(provider *models.ModelProvider) models.ModelProviderResponse {
	response := maskedModelProvider(provider)
	response.Inherited = true
	response.BaseURL = nil
	response.Configuration = "{}"
	return response
}

// GetModelProvider returns a provider of the team or, as an inherited one, of
// its organization.
func (mps *ModelProviderService) GetModelProvider(
	ctx context.Context, teamID, providerID string,
) (*models.ModelProviderResponse, error) {
	if mps == nil || mps.repo == nil {
		return nil, fmt.Errorf("ModelProviderService is nil")
	}

	provider, err := mps.providers.OwnedByTeamOrOrganization(ctx, teamID, providerID)
	if err != nil {
		// The cause stays wrapped, for a caller that has to tell a missing
		// provider from a failed read.
		return nil, fmt.Errorf("%w: %s: %w", ErrModelProviderNotFound, providerID, err)
	}

	response := maskedModelProvider(provider)
	if provider.OrganizationID != nil {
		response = inheritedModelProvider(provider)
	}
	return &response, nil
}

func (mps *ModelProviderService) updateProviderFields(
	req models.UpdateModelProviderRequest,
	provider *models.ModelProvider,
) error {
	if req.Name != nil {
		provider.Name = *req.Name
	}
	if req.ProviderType != nil {
		provider.ProviderType = *req.ProviderType
	}
	if req.Model != nil {
		provider.Model = *req.Model
	}
	if req.IsDefault != nil {
		provider.IsDefault = *req.IsDefault
	}
	if req.BaseURL != nil {
		provider.BaseURL = req.BaseURL
	}

	if err := mps.applyAPIKeyUpdate(req, provider); err != nil {
		return err
	}

	return applyModelConfigurationUpdate(req, provider)
}

// applyAPIKeyUpdate re-encrypts and applies an API-key change from the update
// request, treating an explicit empty string as "clear the stored key". A nil
// APIKey (field omitted) preserves the stored key untouched.
func (mps *ModelProviderService) applyAPIKeyUpdate(
	req models.UpdateModelProviderRequest, provider *models.ModelProvider,
) error {
	if req.APIKey == nil {
		return nil
	}
	var encryptedAPIKey *string
	if *req.APIKey != "" {
		encrypted, err := mps.encrypt(*req.APIKey)
		if err != nil {
			return fmt.Errorf("failed to encrypt API key: %w", err)
		}
		encryptedAPIKey = &encrypted
	}
	provider.APIKeyEncrypted = encryptedAPIKey
	return nil
}

// applyModelConfigurationUpdate marshals and applies a configuration change from
// the update request.
func applyModelConfigurationUpdate(
	req models.UpdateModelProviderRequest, provider *models.ModelProvider,
) error {
	if req.Configuration == nil {
		return nil
	}
	configBytes, err := json.Marshal(req.Configuration)
	if err != nil {
		return fmt.Errorf("failed to marshal configuration: %w", err)
	}
	provider.Configuration = string(configBytes)
	return nil
}

func (mps *ModelProviderService) UpdateModelProvider(
	ctx context.Context,
	teamID, userID, providerID string,
	req models.UpdateModelProviderRequest,
) (*models.ModelProvider, error) {
	if mps == nil || mps.repo == nil {
		return nil, fmt.Errorf("ModelProviderService is nil")
	}

	if authzErr := mps.authorizeProviderMutation(ctx, userID, teamID); authzErr != nil {
		return nil, authzErr
	}

	if overrideErr := mps.authorizeProviderOverride(ctx, teamID); overrideErr != nil {
		return nil, overrideErr
	}

	provider, err := mps.repo.GetByID(ctx, teamID, providerID)
	if err != nil {
		return nil, fmt.Errorf("%w: %s", ErrModelProviderNotFound, providerID)
	}
	before := modelProviderAuditValues(provider)
	beforeConfiguration := provider.Configuration

	err = mps.updateProviderFields(req, provider)
	if err != nil {
		return nil, err
	}

	provider.UpdatedAt = time.Now()

	err = mps.repo.Update(ctx, provider)
	if err != nil {
		return nil, fmt.Errorf("failed to update model provider: %w", err)
	}

	mps.record(ctx, providerChange(providerWrite{
		TeamID: teamID, ActorID: userID, Surface: teamSettingsSurfaceModelProvider, Action: teamSettingsActionUpdate,
		ProviderID: providerID, Before: before, After: modelProviderAuditValues(provider),
		APIKeySet:        req.APIKey != nil,
		ConfigurationSet: provider.Configuration != beforeConfiguration,
	}))

	return provider, nil
}

func (mps *ModelProviderService) DeleteModelProvider(
	ctx context.Context, teamID, userID, providerID string,
) error {
	if mps == nil || mps.repo == nil {
		return fmt.Errorf("ModelProviderService is nil")
	}

	if authzErr := mps.authorizeProviderMutation(ctx, userID, teamID); authzErr != nil {
		return authzErr
	}

	// First, verify the provider exists and belongs to the team (security check)
	existing, err := mps.repo.GetByID(ctx, teamID, providerID)
	if err != nil {
		return fmt.Errorf("%w: %s", ErrModelProviderNotFound, providerID)
	}

	if err = mps.requireDeletableProvider(ctx, teamID); err != nil {
		return err
	}

	err = mps.repo.Delete(ctx, teamID, providerID)
	if err != nil {
		return fmt.Errorf("failed to delete model provider: %w", err)
	}

	mps.record(ctx, providerChange(providerWrite{
		TeamID: teamID, ActorID: userID, Surface: teamSettingsSurfaceModelProvider, Action: teamSettingsActionDelete,
		ProviderID: providerID, Before: modelProviderAuditValues(existing),
	}))

	return nil
}

// requireDeletableProvider keeps a team from deleting the last provider it can
// use. The last one of its own may go when the organization has one to inherit,
// and always while overrides are off, because it is not in use then.
func (mps *ModelProviderService) requireDeletableProvider(ctx context.Context, teamID string) error {
	scope, err := mps.providers.policy(ctx, teamID)
	if err != nil {
		return err
	}
	if !teamModelProvidersAllowed(scope) {
		return nil
	}
	count, err := mps.repo.Count(ctx, teamID)
	if err != nil {
		return fmt.Errorf("failed to count model providers: %w", err)
	}
	if count > 1 {
		return nil
	}
	inherits, err := organizationHasDefaultProvider(ctx, mps.repo, scope.OrganizationID)
	if err != nil {
		return err
	}
	if !inherits {
		return ErrLastModelProviderDelete
	}
	return nil
}

// modelProviderAuditValues is the audited field allowlist of a model
// provider. The API key and the free-form configuration are never read here;
// a write names them in changed_fields only.
func modelProviderAuditValues(provider *models.ModelProvider) map[string]any {
	return map[string]any{
		"name":          provider.Name,
		"provider_type": provider.ProviderType,
		"model":         provider.Model,
		"is_default":    provider.IsDefault,
		"base_url":      optionalAuditString(provider.BaseURL),
	}
}

func (mps *ModelProviderService) GetDefaultModelProvider(
	ctx context.Context, teamID string,
) (*models.ModelProvider, error) {
	if mps == nil || mps.repo == nil {
		return nil, fmt.Errorf("ModelProviderService is nil")
	}

	provider, err := mps.repo.GetDefault(ctx, teamID)
	if err != nil {
		return nil, fmt.Errorf("no default model provider found: %w", err)
	}

	return provider, nil
}

func (mps *ModelProviderService) ValidateModelProvider(
	ctx context.Context, teamID, userID string, req models.ValidateModelProviderRequest,
) (*models.ValidateModelProviderResponse, error) {
	if mps == nil {
		return nil, fmt.Errorf("ModelProviderService is nil")
	}

	// /validate makes the server fetch a caller-supplied URL, so it is gated like
	// a mutation even though it persists nothing (#464).
	if authzErr := mps.authorizeProviderMutation(ctx, userID, teamID); authzErr != nil {
		return nil, authzErr
	}
	return mps.probeProvider(ctx, req)
}

// probeProvider tests a provider configuration. The caller has authorized it.
func (mps *ModelProviderService) probeProvider(
	ctx context.Context, req models.ValidateModelProviderRequest,
) (*models.ValidateModelProviderResponse, error) {
	if req.ProviderType != ProviderTypeOpenAICompatible {
		return &models.ValidateModelProviderResponse{
			Message: fmt.Sprintf("Unsupported provider type: %s", req.ProviderType),
		}, nil
	}
	return mps.validateOpenAICompatibleProvider(ctx, req)
}

// validateOpenAICompatibleProvider builds a ModelProvider from the request and
// runs its connectivity + auth probe. Reusing NewModelProvider means validation
// exercises the exact seam a future runtime consumer resolves against. A
// misconfigured (unreachable/unauthorized) provider is reported in the response
// body, never as an error.
func (mps *ModelProviderService) validateOpenAICompatibleProvider(
	ctx context.Context,
	req models.ValidateModelProviderRequest,
) (*models.ValidateModelProviderResponse, error) {
	response := &models.ValidateModelProviderResponse{
		IsValid: false,
		Message: "Validation failed",
	}

	baseURL := req.BaseURL

	// Reject the destination before dialling it so the probe cannot be used as a
	// port scanner; the transport's dial-time hook is the backstop (#464).
	if err := mps.guard.validateOutboundHost(ctx, baseURL); err != nil {
		logProviderValidationFailure("model", baseURL, err)
		response.Message = "The provider URL is not an allowed destination"
		response.Details.ErrorDetails = providerErrDestinationNotAllowed
		return response, nil
	}

	row := &models.ModelProvider{
		ProviderType: req.ProviderType,
		BaseURL:      &baseURL,
	}

	apiKey := ""
	if req.APIKey != nil {
		apiKey = *req.APIKey
	}

	provider, err := NewModelProvider(row, apiKey, req.Model, validateModelProviderTimeout, mps.guard)
	if err != nil {
		logProviderValidationFailure("model", baseURL, err)
		response.Message = "Unsupported or misconfigured provider"
		response.Details.ErrorDetails = providerErrMisconfigured
		return response, nil
	}

	return provider.Validate(ctx)
}

// ListProviderModels lists the models a provider exposes from inline connection
// details, so a model can be picked before the provider is saved (#1070). Like
// ValidateModelProvider it makes the server fetch a caller-supplied URL with
// team credentials, so it is gated like a mutation and SSRF-guarded (#464), and
// a provider that cannot list is reported in the body, not as an error.
func (mps *ModelProviderService) ListProviderModels(
	ctx context.Context, teamID, userID string, req models.ListProviderModelsRequest,
) (*models.ProviderModelList, error) {
	if mps == nil {
		return nil, fmt.Errorf("ModelProviderService is nil")
	}

	if authzErr := mps.authorizeProviderMutation(ctx, userID, teamID); authzErr != nil {
		return nil, authzErr
	}

	apiKey, err := mps.resolveListingAPIKey(ctx, teamID, req)
	if err != nil {
		return nil, err
	}
	return mps.fetchProviderModels(ctx, req, apiKey)
}

// fetchProviderModels lists the models behind req.BaseURL. The caller has
// authorized it and resolved the key.
func (mps *ModelProviderService) fetchProviderModels(
	ctx context.Context, req models.ListProviderModelsRequest, apiKey string,
) (*models.ProviderModelList, error) {
	unsupported := &models.ProviderModelList{Models: []models.ProviderModel{}}

	if req.ProviderType != ProviderTypeOpenAICompatible {
		unsupported.Message = providerErrMisconfigured
		return unsupported, nil
	}

	// Reject the destination before dialling it so the listing cannot be used as
	// a port scanner; the transport's dial-time hook is the backstop (#464).
	if guardErr := mps.guard.validateOutboundHost(ctx, req.BaseURL); guardErr != nil {
		logProviderValidationFailure("model", req.BaseURL, guardErr)
		unsupported.Message = providerErrDestinationNotAllowed
		return unsupported, nil
	}

	lister, err := NewOpenAICompatibleModelLister(req.BaseURL, apiKey, validateModelProviderTimeout, mps.guard)
	if err != nil {
		logProviderValidationFailure("model", req.BaseURL, err)
		unsupported.Message = providerErrMisconfigured
		return unsupported, nil
	}

	return lister.ListModels(ctx)
}

// resolveListingAPIKey returns the key a listing authenticates with: the inline
// one when supplied, otherwise the stored key of req.ProviderID — the same rule
// an update applies to a blank key. Neither yields "" (an unauthenticated
// endpoint such as a local Ollama).
//
// The lookup sees the team's own providers only, never its organization's: the
// caller chooses base_url, so an inherited key could be sent anywhere.
func (mps *ModelProviderService) resolveListingAPIKey(
	ctx context.Context, teamID string, req models.ListProviderModelsRequest,
) (string, error) {
	if req.APIKey != nil && *req.APIKey != "" {
		return *req.APIKey, nil
	}
	if req.ProviderID == "" {
		return "", nil
	}
	if mps.repo == nil {
		return "", fmt.Errorf("ModelProviderService is nil")
	}

	provider, err := mps.repo.GetByID(ctx, teamID, req.ProviderID)
	if err != nil {
		return "", fmt.Errorf("%w: %s", ErrModelProviderNotFound, req.ProviderID)
	}
	return mps.storedAPIKey(provider)
}

// storedAPIKey decrypts the provider's stored key; "" when it has none.
func (mps *ModelProviderService) storedAPIKey(provider *models.ModelProvider) (string, error) {
	if provider.APIKeyEncrypted == nil {
		return "", nil
	}
	apiKey, err := mps.decrypt(*provider.APIKeyEncrypted)
	if err != nil {
		return "", fmt.Errorf("failed to decrypt stored API key: %w", err)
	}
	return apiKey, nil
}
