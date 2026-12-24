package services

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/vibexp/vibexp/internal/authz"
	"github.com/vibexp/vibexp/internal/config"
	"github.com/vibexp/vibexp/internal/models"
	"github.com/vibexp/vibexp/internal/repositories"
	"github.com/vibexp/vibexp/internal/services/audit"
)

// organizationModelProviderDefaultIndex allows one default per organization.
const organizationModelProviderDefaultIndex = "idx_model_providers_organization_default"

// OrganizationModelProviderServiceInterface manages the model providers an
// organization owns and its teams inherit (#1754).
//
// Every method needs org.settings.update and returns the errors of
// OrganizationAuthorizationServiceInterface.Authorize. An id of a provider the
// organization does not own itself, one of its teams' included, is
// ErrModelProviderNotFound. No method returns an API key.
type OrganizationModelProviderServiceInterface interface {
	// List returns the organization's providers, the default first. Never nil.
	List(ctx context.Context, userID, organizationID string) ([]models.ModelProviderResponse, error)
	// Create stores a provider. ErrModelProviderAlreadyExists means the name is
	// taken, ErrModelProviderConflict that another default was set meanwhile.
	Create(ctx context.Context, userID, organizationID string, req models.CreateModelProviderRequest,
	) (*models.ModelProviderResponse, error)
	// Update changes the fields the request sets. Changing base_url or
	// provider_type of a provider with a stored key needs an api_key in the same
	// request, "" to clear it: ErrModelProviderKeyRequired otherwise.
	Update(ctx context.Context, userID, organizationID, providerID string, req models.UpdateModelProviderRequest,
	) (*models.ModelProviderResponse, error)
	// Delete removes a provider, the last one included.
	Delete(ctx context.Context, userID, organizationID, providerID string) error
	// Validate probes an unsaved configuration and stores nothing.
	Validate(ctx context.Context, userID, organizationID string, req models.ValidateModelProviderRequest,
	) (*models.ValidateModelProviderResponse, error)
	// ListModels lists the models behind inline connection details. A blank
	// api_key with a provider_id uses that provider's stored key, but only for
	// its stored base_url and provider_type: ErrModelProviderKeyRequired
	// otherwise.
	ListModels(ctx context.Context, userID, organizationID string, req models.ListProviderModelsRequest,
	) (*models.ProviderModelList, error)
}

// OrganizationModelProviderService implements
// OrganizationModelProviderServiceInterface.
type OrganizationModelProviderService struct {
	repo  repositories.ModelProviderRepository
	authz OrganizationAuthorizationServiceInterface
	audit audit.Recorder
	// core lends the parts that do not depend on the owner: encryption, field
	// updates and the SSRF-guarded probes. Its team operations are never called.
	core *ModelProviderService
}

var _ OrganizationModelProviderServiceInterface = (*OrganizationModelProviderService)(nil)

// NewOrganizationModelProviderService creates the service; a nil recorder
// audits nothing.
func NewOrganizationModelProviderService(
	repo repositories.ModelProviderRepository,
	enc EncryptionServiceInterface,
	cfg *config.Config,
	authorizer OrganizationAuthorizationServiceInterface,
	recorder audit.Recorder,
) *OrganizationModelProviderService {
	return &OrganizationModelProviderService{
		repo:  repo,
		authz: authorizer,
		audit: recorder,
		core:  &ModelProviderService{enc: enc, guard: ssrfGuardForConfig(cfg)},
	}
}

func (s *OrganizationModelProviderService) authorize(ctx context.Context, userID, organizationID string) error {
	return s.authz.Can(ctx, userID, organizationID, authz.OrganizationSettingsUpdate)
}

// List implements OrganizationModelProviderServiceInterface.
func (s *OrganizationModelProviderService) List(
	ctx context.Context, userID, organizationID string,
) ([]models.ModelProviderResponse, error) {
	if err := s.authorize(ctx, userID, organizationID); err != nil {
		return nil, err
	}
	providers, err := s.repo.ListForOrganization(ctx, organizationID)
	if err != nil {
		return nil, err
	}
	out := make([]models.ModelProviderResponse, 0, len(providers))
	for i := range providers {
		out = append(out, maskedModelProvider(&providers[i]))
	}
	return out, nil
}

// Create implements OrganizationModelProviderServiceInterface.
func (s *OrganizationModelProviderService) Create(
	ctx context.Context, userID, organizationID string, req models.CreateModelProviderRequest,
) (*models.ModelProviderResponse, error) {
	if err := s.authorize(ctx, userID, organizationID); err != nil {
		return nil, err
	}
	provider, err := s.core.buildModelProvider(userID, req)
	if err != nil {
		return nil, err
	}
	provider.OrganizationID = &organizationID
	if req.IsDefault == nil {
		// Without a default the teams would inherit nothing.
		hasDefault, err := organizationHasDefaultProvider(ctx, s.repo, organizationID)
		if err != nil {
			return nil, err
		}
		provider.IsDefault = !hasDefault
	}
	if err := s.repo.Create(ctx, provider); err != nil {
		return nil, organizationModelProviderWriteError(err, provider.Name)
	}
	s.record(ctx, organizationID, providerWrite{
		ActorID: userID, Action: teamSettingsActionCreate, ProviderID: provider.ID,
		After:     modelProviderAuditValues(provider),
		APIKeySet: nonEmpty(req.APIKey), ConfigurationSet: configurationSet(provider.Configuration),
	})
	out := maskedModelProvider(provider)
	return &out, nil
}

// Update implements OrganizationModelProviderServiceInterface.
func (s *OrganizationModelProviderService) Update(
	ctx context.Context, userID, organizationID, providerID string, req models.UpdateModelProviderRequest,
) (*models.ModelProviderResponse, error) {
	if err := s.authorize(ctx, userID, organizationID); err != nil {
		return nil, err
	}
	provider, err := s.get(ctx, organizationID, providerID)
	if err != nil {
		return nil, err
	}
	before := *provider
	if err := s.core.updateProviderFields(req, provider); err != nil {
		return nil, err
	}
	if req.APIKey == nil && nonEmpty(before.APIKeyEncrypted) && !sameModelProviderDestination(&before, provider) {
		return nil, ErrModelProviderKeyRequired
	}
	provider.UpdatedAt = time.Now()
	if err := s.repo.Update(ctx, provider); err != nil {
		return nil, organizationModelProviderWriteError(err, provider.Name)
	}
	s.record(ctx, organizationID, providerWrite{
		ActorID: userID, Action: teamSettingsActionUpdate, ProviderID: providerID,
		Before: modelProviderAuditValues(&before), After: modelProviderAuditValues(provider),
		APIKeySet: req.APIKey != nil, ConfigurationSet: provider.Configuration != before.Configuration,
	})
	out := maskedModelProvider(provider)
	return &out, nil
}

// Delete implements OrganizationModelProviderServiceInterface.
func (s *OrganizationModelProviderService) Delete(
	ctx context.Context, userID, organizationID, providerID string,
) error {
	if err := s.authorize(ctx, userID, organizationID); err != nil {
		return err
	}
	existing, err := s.get(ctx, organizationID, providerID)
	if err != nil {
		return err
	}
	err = s.repo.DeleteForOrganization(ctx, organizationID, providerID)
	if errors.Is(err, repositories.ErrModelProviderNotFound) {
		return fmt.Errorf("%w: %s", ErrModelProviderNotFound, providerID)
	}
	if err != nil {
		return err
	}
	s.record(ctx, organizationID, providerWrite{
		ActorID: userID, Action: teamSettingsActionDelete, ProviderID: providerID,
		Before: modelProviderAuditValues(existing),
	})
	return nil
}

// Validate implements OrganizationModelProviderServiceInterface.
func (s *OrganizationModelProviderService) Validate(
	ctx context.Context, userID, organizationID string, req models.ValidateModelProviderRequest,
) (*models.ValidateModelProviderResponse, error) {
	if err := s.authorize(ctx, userID, organizationID); err != nil {
		return nil, err
	}
	return s.core.probeProvider(ctx, req)
}

// ListModels implements OrganizationModelProviderServiceInterface.
func (s *OrganizationModelProviderService) ListModels(
	ctx context.Context, userID, organizationID string, req models.ListProviderModelsRequest,
) (*models.ProviderModelList, error) {
	if err := s.authorize(ctx, userID, organizationID); err != nil {
		return nil, err
	}
	apiKey, err := s.listingAPIKey(ctx, organizationID, req)
	if err != nil {
		return nil, err
	}
	return s.core.fetchProviderModels(ctx, req, apiKey)
}

func (s *OrganizationModelProviderService) listingAPIKey(
	ctx context.Context, organizationID string, req models.ListProviderModelsRequest,
) (string, error) {
	if nonEmpty(req.APIKey) {
		return *req.APIKey, nil
	}
	if req.ProviderID == "" {
		return "", nil
	}
	provider, err := s.get(ctx, organizationID, req.ProviderID)
	if err != nil {
		return "", err
	}
	if !nonEmpty(provider.APIKeyEncrypted) {
		return "", nil
	}
	requested := &models.ModelProvider{ProviderType: req.ProviderType, BaseURL: &req.BaseURL}
	if !sameModelProviderDestination(provider, requested) {
		return "", ErrModelProviderKeyRequired
	}
	return s.core.storedAPIKey(provider)
}

func (s *OrganizationModelProviderService) get(
	ctx context.Context, organizationID, providerID string,
) (*models.ModelProvider, error) {
	provider, err := s.repo.GetByIDForOrganization(ctx, organizationID, providerID)
	if errors.Is(err, repositories.ErrModelProviderNotFound) {
		return nil, fmt.Errorf("%w: %s", ErrModelProviderNotFound, providerID)
	}
	return provider, err
}

func (s *OrganizationModelProviderService) record(ctx context.Context, organizationID string, w providerWrite) {
	w.Surface = teamSettingsSurfaceModelProvider
	recordOrganizationSettingsChange(
		ctx, s.audit, organizationID, teamSettingsSurfaceLabels[teamSettingsSurfaceModelProvider], providerChange(w))
}

// sameModelProviderDestination reports whether both would send an API key to
// the same place: the same provider type and exactly the same base URL.
func sameModelProviderDestination(a, b *models.ModelProvider) bool {
	return a.ProviderType == b.ProviderType && derefOrEmpty(a.BaseURL) == derefOrEmpty(b.BaseURL)
}

// organizationModelProviderWriteError names what a failed create or update ran
// into; anything else is returned as is.
func organizationModelProviderWriteError(err error, name string) error {
	switch {
	case errors.Is(err, repositories.ErrModelProviderConflict),
		strings.Contains(err.Error(), organizationModelProviderDefaultIndex):
		return fmt.Errorf("%w: %w", ErrModelProviderConflict, err)
	case isDuplicateProviderError(err):
		return fmt.Errorf("%w: %s", ErrModelProviderAlreadyExists, name)
	}
	return err
}
