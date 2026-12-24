package services

import (
	"context"
	"errors"
	"fmt"

	"github.com/vibexp/vibexp/internal/authz"
	"github.com/vibexp/vibexp/internal/config"
	"github.com/vibexp/vibexp/internal/models"
	"github.com/vibexp/vibexp/internal/repositories"
	"github.com/vibexp/vibexp/internal/services/audit"
)

// ErrEmbeddingProviderAPIKeyRequired is returned when a save leaves out the API
// key while a key is stored and the provider type or base URL changes. The
// stored key was issued for the old destination and must not be sent to a new
// one, and dropping it silently would break the provider.
var ErrEmbeddingProviderAPIKeyRequired = errors.New(
	"the API key is required when the provider type or base URL changes")

// organizationSettingsLabelEmbeddingProvider is the resource name of the
// organization.settings.updated event an embedding provider change records.
const organizationSettingsLabelEmbeddingProvider = "Embedding provider"

// OrganizationEmbeddingProviderServiceInterface manages the one embedding
// provider of an organization (#1755). Every method needs org.settings.update
// and returns the errors of OrganizationAuthorizationServiceInterface.Can.
type OrganizationEmbeddingProviderServiceInterface interface {
	// Get returns the provider without its API key, or ErrProviderNotFound when
	// the organization has none.
	Get(ctx context.Context, userID, organizationID string) (*models.EmbeddingProviderResponse, error)
	// Save creates or replaces the provider. It embeds nothing: teams that still
	// have a provider of their own keep using it, teams with content but no
	// provider stay on keyword search until they are switched over (#1756), and
	// teams without content use this one at once. A new model puts teams with
	// content back on keyword search. ErrEmbeddingProviderAPIKeyRequired when the
	// stored key may not be kept. A save that changes something records one audit
	// event.
	Save(ctx context.Context, userID, organizationID string, req models.SaveOrganizationEmbeddingProviderRequest,
	) (*models.EmbeddingProviderResponse, error)
	// Delete removes the provider, or returns ErrProviderNotFound when there is
	// none. Teams without a provider of their own fall back to keyword search.
	Delete(ctx context.Context, userID, organizationID string) error
	// Validate runs the connection test and stores nothing. Without an API key in
	// req it uses the stored one, but only for the stored provider type and base
	// URL.
	Validate(ctx context.Context, userID, organizationID string, req models.ValidateEmbeddingProviderRequest,
	) (*models.ValidateEmbeddingProviderResponse, error)
	// GetSwitchOver returns where each team stands with respect to the provider
	// (#1756): a preview before a start, the progress after it.
	// ErrProviderNotFound when the organization has none.
	GetSwitchOver(ctx context.Context, userID, organizationID string) (*models.EmbeddingSwitchOver, error)
	// StartSwitchOver queues the switches of the named teams, or of every team
	// and private workspace when teamIDs is nil, and returns the new state. Teams
	// with nothing left to do and those already under way are left alone, so it
	// is also the retry. ErrTeamNotFound, and nothing is queued, when an id is no
	// team of the organization. One audit event records what was queued.
	StartSwitchOver(ctx context.Context, userID, organizationID string, teamIDs []string,
	) (*models.EmbeddingSwitchOver, error)
}

// OrganizationEmbeddingProviderService implements
// OrganizationEmbeddingProviderServiceInterface.
type OrganizationEmbeddingProviderService struct {
	repo repositories.EmbeddingProviderRepository
	// switches moves teams onto the provider (#1756).
	switches repositories.EmbeddingSwitchRepository
	enc      EncryptionServiceInterface
	authz    OrganizationAuthorizationServiceInterface
	audit    audit.Recorder
	// guard bounds the connection test, which requests a caller-supplied URL (#464).
	guard *ssrfGuard
}

var _ OrganizationEmbeddingProviderServiceInterface = (*OrganizationEmbeddingProviderService)(nil)

// NewOrganizationEmbeddingProviderService creates the service; a nil recorder
// audits nothing.
func NewOrganizationEmbeddingProviderService(
	repo repositories.EmbeddingProviderRepository, switches repositories.EmbeddingSwitchRepository,
	enc EncryptionServiceInterface, cfg *config.Config,
	authorizer OrganizationAuthorizationServiceInterface, recorder audit.Recorder,
) *OrganizationEmbeddingProviderService {
	return &OrganizationEmbeddingProviderService{
		repo: repo, switches: switches, enc: enc, authz: authorizer, audit: recorder, guard: ssrfGuardForConfig(cfg),
	}
}

// Get implements OrganizationEmbeddingProviderServiceInterface.
func (s *OrganizationEmbeddingProviderService) Get(
	ctx context.Context, userID, organizationID string,
) (*models.EmbeddingProviderResponse, error) {
	if err := s.authz.Can(ctx, userID, organizationID, authz.OrganizationSettingsUpdate); err != nil {
		return nil, err
	}
	provider, err := s.repo.GetForOrganization(ctx, organizationID)
	if errors.Is(err, repositories.ErrEmbeddingProviderNotFound) {
		return nil, ErrProviderNotFound
	}
	if err != nil {
		return nil, err
	}
	return embeddingProviderResponse(provider), nil
}

// Save implements OrganizationEmbeddingProviderServiceInterface.
func (s *OrganizationEmbeddingProviderService) Save(
	ctx context.Context, userID, organizationID string, req models.SaveOrganizationEmbeddingProviderRequest,
) (*models.EmbeddingProviderResponse, error) {
	if err := s.authz.Can(ctx, userID, organizationID, authz.OrganizationSettingsUpdate); err != nil {
		return nil, err
	}
	previous, saved, err := s.repo.SaveForOrganization(ctx, organizationID,
		func(stored *models.EmbeddingProvider) (*models.EmbeddingProvider, error) {
			return s.buildProvider(stored, req)
		})
	if errors.Is(err, repositories.ErrOrganizationNotFound) {
		return nil, ErrOrganizationNotFound
	}
	if err != nil {
		return nil, err
	}
	s.recordSave(ctx, userID, organizationID, previous, saved, req.APIKey)
	return embeddingProviderResponse(saved), nil
}

// buildProvider is the provider req describes, with the API key it ends up with.
func (s *OrganizationEmbeddingProviderService) buildProvider(
	stored *models.EmbeddingProvider, req models.SaveOrganizationEmbeddingProviderRequest,
) (*models.EmbeddingProvider, error) {
	encryptedKey, err := s.keyToStore(stored, req)
	if err != nil {
		return nil, err
	}
	return &models.EmbeddingProvider{
		Name:                  req.Name,
		ProviderType:          req.ProviderType,
		Model:                 req.Model,
		BaseURL:               &req.BaseURL,
		ChunkSize:             req.ChunkSize,
		ChunkOverlap:          req.ChunkOverlap,
		Concurrency:           req.Concurrency,
		BatchSize:             req.BatchSize,
		RequestTimeoutSeconds: req.RequestTimeoutSeconds,
		QueryPrefix:           nilIfEmpty(req.QueryPrefix),
		DocumentPrefix:        nilIfEmpty(req.DocumentPrefix),
		APIKeyEncrypted:       encryptedKey,
	}, nil
}

// keyToStore returns the ciphertext to store: the new key, none for an explicit
// empty key, or the stored one while the destination stays the same.
func (s *OrganizationEmbeddingProviderService) keyToStore(
	stored *models.EmbeddingProvider, req models.SaveOrganizationEmbeddingProviderRequest,
) (*string, error) {
	switch {
	case req.APIKey != nil && *req.APIKey == "":
		return nil, nil
	case req.APIKey != nil:
		encrypted, err := s.enc.Encrypt(*req.APIKey)
		if err != nil {
			return nil, fmt.Errorf("failed to encrypt API key: %w", err)
		}
		return &encrypted, nil
	case stored == nil || !nonEmpty(stored.APIKeyEncrypted):
		return nil, nil
	case !sameEmbeddingDestination(stored, req.ProviderType, req.BaseURL):
		return nil, ErrEmbeddingProviderAPIKeyRequired
	}
	return stored.APIKeyEncrypted, nil
}

// Delete implements OrganizationEmbeddingProviderServiceInterface.
func (s *OrganizationEmbeddingProviderService) Delete(ctx context.Context, userID, organizationID string) error {
	if err := s.authz.Can(ctx, userID, organizationID, authz.OrganizationSettingsUpdate); err != nil {
		return err
	}
	deleted, err := s.repo.DeleteForOrganization(ctx, organizationID)
	if errors.Is(err, repositories.ErrEmbeddingProviderNotFound) {
		return ErrProviderNotFound
	}
	if err != nil {
		return err
	}
	recordOrganizationSettingsChange(ctx, s.audit, organizationID, organizationSettingsLabelEmbeddingProvider,
		providerChange(providerWrite{
			ActorID: userID, Surface: teamSettingsSurfaceEmbeddingProvider, Action: teamSettingsActionDelete,
			ProviderID: deleted.ID, Before: embeddingProviderAuditValues(deleted),
			APIKeySet: nonEmpty(deleted.APIKeyEncrypted),
		}))
	return nil
}

// Validate implements OrganizationEmbeddingProviderServiceInterface.
func (s *OrganizationEmbeddingProviderService) Validate(
	ctx context.Context, userID, organizationID string, req models.ValidateEmbeddingProviderRequest,
) (*models.ValidateEmbeddingProviderResponse, error) {
	// The test makes the server request a caller-supplied URL, so it is gated
	// like a write even though it stores nothing (#464).
	if err := s.authz.Can(ctx, userID, organizationID, authz.OrganizationSettingsUpdate); err != nil {
		return nil, err
	}
	if req.APIKey == nil {
		key, err := s.storedKeyFor(ctx, organizationID, req)
		if err != nil {
			return nil, err
		}
		req.APIKey = key
	}
	return probeEmbeddingProvider(ctx, s.guard, req), nil
}

// storedKeyFor returns the stored API key when req tests the stored
// destination, and nil otherwise: a key must never reach a URL it was not
// stored for.
func (s *OrganizationEmbeddingProviderService) storedKeyFor(
	ctx context.Context, organizationID string, req models.ValidateEmbeddingProviderRequest,
) (*string, error) {
	stored, err := s.repo.GetForOrganization(ctx, organizationID)
	if errors.Is(err, repositories.ErrEmbeddingProviderNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if !nonEmpty(stored.APIKeyEncrypted) || !sameEmbeddingDestination(stored, req.ProviderType, req.BaseURL) {
		return nil, nil
	}
	key, err := s.enc.Decrypt(*stored.APIKeyEncrypted)
	if err != nil {
		return nil, fmt.Errorf("failed to decrypt embedding provider API key: %w", err)
	}
	return &key, nil
}

// recordSave records a create, or an update that changed something. A key sent
// with an update always counts as changed: whether it equals the stored one is
// not worth decrypting for. An empty key counts only when it removed one.
func (s *OrganizationEmbeddingProviderService) recordSave(
	ctx context.Context, userID, organizationID string, previous, saved *models.EmbeddingProvider, sentKey *string,
) {
	write := providerWrite{
		ActorID: userID, Surface: teamSettingsSurfaceEmbeddingProvider, Action: teamSettingsActionCreate,
		ProviderID: saved.ID, After: embeddingProviderAuditValues(saved), APIKeySet: nonEmpty(sentKey),
	}
	if previous != nil {
		write.Action = teamSettingsActionUpdate
		write.Before = embeddingProviderAuditValues(previous)
		write.APIKeySet = nonEmpty(sentKey) || (sentKey != nil && nonEmpty(previous.APIKeyEncrypted))
		if !write.APIKeySet && len(changedSettingsFields(write.Before, write.After)) == 0 {
			return
		}
	}
	recordOrganizationSettingsChange(
		ctx, s.audit, organizationID, organizationSettingsLabelEmbeddingProvider, providerChange(write))
}

// sameEmbeddingDestination reports whether a request goes where the stored
// provider's API key was meant to go.
func sameEmbeddingDestination(stored *models.EmbeddingProvider, providerType, baseURL string) bool {
	return stored.ProviderType == providerType && derefString(stored.BaseURL) == baseURL
}

// nilIfEmpty stores an empty optional text as none.
func nilIfEmpty(value *string) *string {
	if !nonEmpty(value) {
		return nil
	}
	return value
}

// embeddingProviderResponse is the provider as the API may return it: whether a
// key is stored, never the key, not even encrypted.
func embeddingProviderResponse(provider *models.EmbeddingProvider) *models.EmbeddingProviderResponse {
	response := &models.EmbeddingProviderResponse{
		EmbeddingProvider: *provider,
		HasAPIKey:         nonEmpty(provider.APIKeyEncrypted),
	}
	response.APIKeyEncrypted = nil
	return response
}
