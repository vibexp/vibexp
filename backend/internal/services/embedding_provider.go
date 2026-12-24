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
)

// Per-request batch size and timeout of a connection test that omits them: the
// values that were hardcoded before they became provider settings (#1665).
const (
	defaultEmbeddingBatchSize             = maxEmbeddingBatchSize
	defaultEmbeddingRequestTimeoutSeconds = int(generateEmbeddingsTimeout / time.Second)
)

// Ensure EmbeddingProviderService satisfies the narrow resolver seam consumed by
// the embedding worker and query embedder.
var _ ActiveEmbeddingProviderResolver = (*EmbeddingProviderService)(nil)

// EmbeddingProviderService reads team embedding providers and resolves the one a
// team embeds with. Teams can no longer write providers (#1755): the
// organization's is managed by OrganizationEmbeddingProviderService.
type EmbeddingProviderService struct {
	repo repositories.EmbeddingProviderRepository
	enc  EncryptionServiceInterface
	// guard bounds the runtime embedding traffic of a stored provider (#464).
	guard *ssrfGuard
	// authz and organizations answer a refused team write: the caller's own
	// permission first, then the organization that manages the provider.
	authz         AuthorizationServiceInterface
	organizations TeamOverrideChecker
}

// Ensure EmbeddingProviderService implements EmbeddingProviderServiceInterface
var _ EmbeddingProviderServiceInterface = (*EmbeddingProviderService)(nil)

func NewEmbeddingProviderService(
	repo repositories.EmbeddingProviderRepository,
	enc EncryptionServiceInterface,
	cfg *config.Config,
	authz AuthorizationServiceInterface,
	organizations TeamOverrideChecker,
) *EmbeddingProviderService {
	return &EmbeddingProviderService{
		repo: repo, enc: enc, guard: ssrfGuardForConfig(cfg), authz: authz, organizations: organizations,
	}
}

// ErrEmbeddingProviderOrganizationOnly is wrapped by the error every team
// embedding provider write gets.
var ErrEmbeddingProviderOrganizationOnly = errors.New("embedding providers are managed by the organization")

// EmbeddingProviderOrganizationOnlyError is that error. It names the
// organization, so the API can say where the provider is set.
type EmbeddingProviderOrganizationOnlyError struct {
	OrganizationID string
}

// Error implements error.
func (e *EmbeddingProviderOrganizationOnlyError) Error() string {
	return fmt.Sprintf("the embedding provider is managed by organization %s", e.OrganizationID)
}

// Unwrap makes errors.Is(err, ErrEmbeddingProviderOrganizationOnly) hold.
func (e *EmbeddingProviderOrganizationOnlyError) Unwrap() error {
	return ErrEmbeddingProviderOrganizationOnly
}

// RefuseTeamWrite implements EmbeddingProviderServiceInterface. A nil authz or
// organizations is a wiring bug; it still refuses.
func (eps *EmbeddingProviderService) RefuseTeamWrite(ctx context.Context, userID, teamID string) error {
	if eps.authz == nil || eps.organizations == nil {
		return fmt.Errorf("%w: authorization service is not configured", ErrPermissionDenied)
	}
	if err := eps.authz.Can(ctx, userID, teamID, authz.TeamUpdate); err != nil {
		return err
	}
	scope, err := eps.organizations.ForTeam(ctx, teamID)
	if err != nil {
		return fmt.Errorf("resolve the team's organization: %w", err)
	}
	return &EmbeddingProviderOrganizationOnlyError{OrganizationID: scope.OrganizationID}
}

func (eps *EmbeddingProviderService) decrypt(ciphertext string) (string, error) {
	if ciphertext == "" {
		return "", nil
	}
	return eps.enc.Decrypt(ciphertext)
}

func (eps *EmbeddingProviderService) GetEmbeddingProvidersByTeamID(
	ctx context.Context, teamID string,
) ([]models.EmbeddingProviderResponse, error) {
	if eps == nil || eps.repo == nil {
		return nil, fmt.Errorf("EmbeddingProviderService is nil")
	}

	// Use repository to list providers with no filters (get all for user)
	filters := repositories.EmbeddingProviderFilters{
		Page:  1,
		Limit: 1000, // Get all providers for the user
	}

	providers, _, err := eps.repo.List(ctx, teamID, filters)
	if err != nil {
		return nil, fmt.Errorf("failed to query embedding providers: %w", err)
	}

	// Convert to response format
	responses := make([]models.EmbeddingProviderResponse, 0, len(providers))
	for _, provider := range providers {
		responses = append(responses, *embeddingProviderResponse(&provider))
	}

	return responses, nil
}

func (eps *EmbeddingProviderService) GetEmbeddingProvider(
	ctx context.Context, teamID, providerID string,
) (*models.EmbeddingProviderResponse, error) {
	if eps == nil || eps.repo == nil {
		return nil, fmt.Errorf("EmbeddingProviderService is nil")
	}

	provider, err := eps.repo.GetByID(ctx, teamID, providerID)
	if err != nil {
		return nil, fmt.Errorf("%w: %s", ErrProviderNotFound, providerID)
	}

	return embeddingProviderResponse(provider), nil
}

// embeddingProviderAuditValues is the audited field allowlist of an embedding
// provider. The API key is never read here; a write names it in changed_fields
// only.
func embeddingProviderAuditValues(provider *models.EmbeddingProvider) map[string]any {
	return map[string]any{
		"name":                    provider.Name,
		"provider_type":           provider.ProviderType,
		"model":                   provider.Model,
		"base_url":                optionalAuditString(provider.BaseURL),
		"chunk_size":              provider.ChunkSize,
		"chunk_overlap":           provider.ChunkOverlap,
		"concurrency":             provider.Concurrency,
		"batch_size":              provider.BatchSize,
		"request_timeout_seconds": provider.RequestTimeoutSeconds,
		"query_prefix":            optionalAuditString(provider.QueryPrefix),
		"document_prefix":         optionalAuditString(provider.DocumentPrefix),
	}
}

// ResolveActiveProvider resolves the provider a team embeds with into a
// ready-to-use EmbeddingProvider, decrypting its stored API key: the team's own
// legacy provider while it has one, otherwise its organization's once the team
// has been switched to it (#1755). The
// vector width is the fixed EmbeddingVectorDimensions constant, so document and
// query embeddings share one model and one width. It returns (nil, nil) when
// neither applies, signalling the embedding pipeline to no-op so entity
// writes still succeed.
func (eps *EmbeddingProviderService) ResolveActiveProvider(
	ctx context.Context, teamID string,
) (*ResolvedEmbeddingProvider, error) {
	if eps == nil || eps.repo == nil {
		return nil, fmt.Errorf("EmbeddingProviderService is nil")
	}

	row, err := eps.repo.GetActiveProvider(ctx, teamID)
	if err != nil {
		if errors.Is(err, repositories.ErrNoActiveEmbeddingProvider) {
			return nil, nil
		}
		return nil, fmt.Errorf("failed to resolve active embedding provider: %w", err)
	}
	return eps.resolveProvider(row)
}

// ResolveSwitchTarget implements EmbeddingSwitchTargetResolver.
func (eps *EmbeddingProviderService) ResolveSwitchTarget(
	ctx context.Context, teamID string,
) (*ResolvedEmbeddingProvider, error) {
	row, err := eps.repo.GetSwitchTarget(ctx, teamID)
	if err != nil || row == nil {
		return nil, err
	}
	return eps.resolveProvider(row)
}

func (eps *EmbeddingProviderService) resolveProvider(
	row *models.EmbeddingProvider,
) (*ResolvedEmbeddingProvider, error) {
	apiKey := ""
	if row.APIKeyEncrypted != nil {
		var err error
		if apiKey, err = eps.decrypt(*row.APIKeyEncrypted); err != nil {
			return nil, fmt.Errorf("failed to decrypt embedding provider API key: %w", err)
		}
	}

	// The model and vector width come from the stored row + the fixed constant, so
	// document and query embeddings for this team always share one model and width.
	// The row's batch_size and request_timeout_seconds size each request (#1665).
	provider, err := NewGenerationProvider(row, apiKey, row.Model, EmbeddingVectorDimensions, eps.guard)
	if err != nil {
		return nil, err
	}

	return &ResolvedEmbeddingProvider{
		ID:             row.ID,
		Provider:       provider,
		ChunkSize:      row.ChunkSize,
		ChunkOverlap:   row.ChunkOverlap,
		Concurrency:    row.Concurrency,
		BatchSize:      effectiveBatchSize(row.BatchSize),
		RequestTimeout: effectiveRequestTimeout(row.RequestTimeoutSeconds),
		QueryPrefix:    derefString(row.QueryPrefix),
		DocumentPrefix: derefString(row.DocumentPrefix),
	}, nil
}

// derefString returns the pointed-to string, or "" for a nil pointer. Used to
// flatten the nullable prefix columns into the resolved provider.
func derefString(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

// embeddingValidationProbeText is the sample input sent to a provider during
// validation. It is short and neutral; only the returned vector's shape matters.
const embeddingValidationProbeText = "VibeXP embedding provider validation probe."

// validationProbeRow is the provider row the /validate probe is built from. The
// probe runs with the batch size and request timeout that would be saved, so a
// slow provider that needs a longer timeout validates with it (#1665); omitted
// values are the create-path defaults.
func validationProbeRow(req models.ValidateEmbeddingProviderRequest) *models.EmbeddingProvider {
	baseURL := req.BaseURL
	return &models.EmbeddingProvider{
		ProviderType:          req.ProviderType,
		BaseURL:               &baseURL,
		BatchSize:             intValueOr(req.BatchSize, defaultEmbeddingBatchSize),
		RequestTimeoutSeconds: intValueOr(req.RequestTimeoutSeconds, defaultEmbeddingRequestTimeoutSeconds),
	}
}

// probeEmbeddingProvider runs the connection test: it builds the provider the
// way real embeddings do and requests one probe embedding. Reusing
// NewGenerationProvider means a provider passes only if it is reachable,
// authenticates, AND returns a vector of exactly EmbeddingVectorDimensions -- the
// fixed width the vector(N) column requires -- so a model that emits a different
// dimension is rejected before anything is embedded with it. The outcome is in
// the response; an unsupported provider type is an invalid one.
func probeEmbeddingProvider(
	ctx context.Context, guard *ssrfGuard, req models.ValidateEmbeddingProviderRequest,
) *models.ValidateEmbeddingProviderResponse {
	response := &models.ValidateEmbeddingProviderResponse{
		IsValid: false,
		Message: "Validation failed",
	}

	if req.ProviderType != ProviderTypeOpenAICompatible {
		response.Message = fmt.Sprintf("Unsupported provider type: %s", req.ProviderType)
		return response
	}

	baseURL := req.BaseURL

	// Reject the destination before dialling it, so the caller cannot use the
	// probe as a port scanner. The transport's dial-time hook is the backstop
	// (and what covers DNS rebinding); this exists to give a clear, non-oracular
	// answer instead of a connection error (#464).
	if err := guard.validateOutboundHost(ctx, baseURL); err != nil {
		logProviderValidationFailure("embedding", baseURL, err)
		response.Message = "The provider URL is not an allowed destination"
		response.Details.ErrorDetails = providerErrDestinationNotAllowed
		return response
	}

	row := validationProbeRow(req)

	apiKey := ""
	if req.APIKey != nil {
		apiKey = *req.APIKey
	}

	provider, err := NewGenerationProvider(row, apiKey, req.Model, EmbeddingVectorDimensions, guard)
	if err != nil {
		logProviderValidationFailure("embedding", baseURL, err)
		response.Message = "Unsupported or misconfigured provider"
		response.Details.ErrorDetails = providerErrMisconfigured
		return response
	}

	startTime := time.Now()
	vectors, err := provider.GenerateEmbeddings(ctx, []string{embeddingValidationProbeText})
	response.Details.ResponseTime = int(time.Since(startTime).Milliseconds())
	if err != nil {
		logProviderValidationFailure("embedding", baseURL, err)
		response.Message = describeEmbeddingValidationError(err)
		response.Details.ErrorDetails = categoriseEmbeddingValidationError(err)
		return response
	}
	// GenerateEmbeddings already guarantees exactly one vector of
	// EmbeddingVectorDimensions on a nil error (it errors otherwise, handled
	// above); the dimension mismatch surfaces as an error and is reported by
	// describeEmbeddingValidationError. This guard only avoids indexing an empty
	// slice if that contract ever changes.
	if len(vectors) == 0 {
		response.Message = "Provider returned no embedding vector"
		return response
	}

	response.IsValid = true
	response.Message = "Embedding provider validation successful"
	response.Details.Dimension = len(vectors[0])
	return response
}

// describeEmbeddingValidationError maps a generation error to a concise,
// user-facing validation message without leaking internals.
func describeEmbeddingValidationError(err error) string {
	msg := err.Error()
	switch {
	case strings.Contains(msg, "status 401"):
		return "Authentication failed - please check your API key"
	case strings.Contains(msg, "status 404"):
		return "Embeddings endpoint not found - please check your base URL"
	case strings.Contains(msg, "expected") && strings.Contains(msg, "length"):
		return fmt.Sprintf("Provider must return %d-dimensional embeddings", EmbeddingVectorDimensions)
	default:
		return "Failed to validate embedding provider"
	}
}

// categoriseEmbeddingValidationError maps a probe failure to a fixed category
// for the response. Anything it cannot classify collapses to
// providerErrConnectionFailed, so an unrecognised transport error can never leak
// the URL or the distinction between a refused and an accepted connection.
func categoriseEmbeddingValidationError(err error) string {
	msg := err.Error()
	switch {
	case strings.Contains(msg, "status 401"):
		return providerErrUnauthorized
	case strings.Contains(msg, "expected") && strings.Contains(msg, "length"):
		return providerErrBadDimension
	default:
		return providerErrConnectionFailed
	}
}

// intValueOr returns *value, or fallback when it is nil.
func intValueOr(value *int, fallback int) int {
	if value == nil {
		return fallback
	}
	return *value
}
