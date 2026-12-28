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
	// CopyFromTeam copies one or all of a shared team's model providers (with
	// their stored keys) to the organization without re-entering keys (#1997).
	CopyFromTeam(ctx context.Context, userID, organizationID string, input CopyOrganizationModelProvidersInput,
	) (*models.CopyOrganizationModelProvidersResult, error)
}

// CopyOrganizationModelProvidersInput is the request for CopyFromTeam (#1997).
type CopyOrganizationModelProvidersInput struct {
	OrganizationSettingsCopyInput
	ProviderIDs []string
}

// OrganizationModelProviderService implements
// OrganizationModelProviderServiceInterface.
type OrganizationModelProviderService struct {
	repo  repositories.ModelProviderRepository
	teams repositories.TeamRepository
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
	teams repositories.TeamRepository,
	enc EncryptionServiceInterface,
	cfg *config.Config,
	authorizer OrganizationAuthorizationServiceInterface,
	recorder audit.Recorder,
) *OrganizationModelProviderService {
	return &OrganizationModelProviderService{
		repo:  repo,
		teams: teams,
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

// CopyFromTeam implements OrganizationModelProviderServiceInterface (#1997).
func (s *OrganizationModelProviderService) CopyFromTeam(
	ctx context.Context, userID, organizationID string, input CopyOrganizationModelProvidersInput,
) (*models.CopyOrganizationModelProvidersResult, error) {
	sourceTeam, err := resolveCopySourceTeam(ctx, s.authz, s.teams, userID, organizationID, input.SourceTeamID)
	if err != nil {
		return nil, err
	}
	selected, err := s.selectSourceProviders(ctx, sourceTeam.ID, input.ProviderIDs)
	if err != nil {
		return nil, err
	}
	orgProviders, err := s.repo.ListForOrganization(ctx, organizationID)
	if err != nil {
		return nil, fmt.Errorf("list organization model providers: %w", err)
	}
	plans, orgHasDefault, err := planModelProviderCopies(selected, orgProviders, input.Replace)
	if err != nil {
		return nil, err
	}
	if err = s.prepareCopiedKeys(plans); err != nil {
		return nil, err
	}
	res, auditMeta, err := s.applyModelProviderCopies(ctx, userID, organizationID, orgHasDefault, plans)
	if err != nil {
		return nil, err
	}
	if len(res.Copied) > 0 || len(res.Replaced) > 0 {
		s.recordCopyAudit(ctx, userID, organizationID, sourceTeam, res, auditMeta)
	}
	return res, nil
}

type modelProviderCopyAction int

const (
	modelProviderCopyCreate modelProviderCopyAction = iota
	modelProviderCopyReplace
	modelProviderCopySkip
)

type modelProviderCopyPlan struct {
	action          modelProviderCopyAction
	source          models.ModelProvider
	existing        *models.ModelProvider
	reencryptedKey  *string
	hasStoredAPIKey bool
}

type modelProviderCopyAuditMeta struct {
	before        map[string]any
	after         map[string]any
	anyAPIKeySet  bool
	anyConfigSet  bool
	copiedNames   []string
	replacedNames []string
	skippedNames  []string
}

func (s *OrganizationModelProviderService) selectSourceProviders(
	ctx context.Context, teamID string, requestedIDs []string,
) ([]models.ModelProvider, error) {
	all, err := listAllTeamModelProviders(ctx, s.repo, teamID)
	if err != nil {
		return nil, err
	}
	if len(requestedIDs) == 0 {
		if len(all) == 0 {
			return nil, &SourceTeamSettingNotFoundError{Setting: "model providers"}
		}
		return all, nil
	}
	byID := make(map[string]models.ModelProvider, len(all))
	for i := range all {
		byID[all[i].ID] = all[i]
	}
	seen := make(map[string]struct{}, len(requestedIDs))
	selected := make([]models.ModelProvider, 0, len(requestedIDs))
	for _, id := range requestedIDs {
		if _, dup := seen[id]; dup {
			continue
		}
		seen[id] = struct{}{}
		provider, ok := byID[id]
		if !ok {
			return nil, fmt.Errorf("%w: %s", ErrModelProviderNotFound, id)
		}
		selected = append(selected, provider)
	}
	return selected, nil
}

func listAllTeamModelProviders(
	ctx context.Context, repo repositories.ModelProviderRepository, teamID string,
) ([]models.ModelProvider, error) {
	const pageSize = 100
	var all []models.ModelProvider
	for page := 1; ; page++ {
		batch, total, err := repo.List(ctx, teamID, repositories.ModelProviderFilters{
			Page: page, Limit: pageSize,
		})
		if err != nil {
			return nil, fmt.Errorf("list source team model providers: %w", err)
		}
		all = append(all, batch...)
		if len(batch) == 0 || len(all) >= total {
			return all, nil
		}
	}
}

func planModelProviderCopies(
	selected, orgProviders []models.ModelProvider, replace bool,
) ([]modelProviderCopyPlan, bool, error) {
	orgHasDefault := false
	byName := make(map[string]*models.ModelProvider, len(orgProviders))
	for i := range orgProviders {
		if orgProviders[i].IsDefault {
			orgHasDefault = true
		}
		byName[orgProviders[i].Name] = &orgProviders[i]
	}

	plans := make([]modelProviderCopyPlan, 0, len(selected))
	for i := range selected {
		src := selected[i]
		existing := findMatchingOrgModelProvider(&src, orgProviders, byName)
		if existing == nil {
			plans = append(plans, modelProviderCopyPlan{action: modelProviderCopyCreate, source: src})
			continue
		}
		if sameModelProviderIdentity(&src, existing) && !replace {
			plans = append(plans, modelProviderCopyPlan{
				action: modelProviderCopySkip, source: src, existing: existing,
			})
			continue
		}
		if !replace {
			return nil, orgHasDefault, &OrganizationSettingAlreadyExistsError{Setting: "model provider"}
		}
		plans = append(plans, modelProviderCopyPlan{
			action: modelProviderCopyReplace, source: src, existing: existing,
		})
	}
	return plans, orgHasDefault, nil
}

func findMatchingOrgModelProvider(
	src *models.ModelProvider, orgProviders []models.ModelProvider, byName map[string]*models.ModelProvider,
) *models.ModelProvider {
	if exact, ok := byName[src.Name]; ok {
		return exact
	}
	for i := range orgProviders {
		if sameModelProviderIdentity(src, &orgProviders[i]) {
			return &orgProviders[i]
		}
	}
	return nil
}

func (s *OrganizationModelProviderService) prepareCopiedKeys(plans []modelProviderCopyPlan) error {
	for i := range plans {
		if plans[i].action == modelProviderCopySkip {
			continue
		}
		if !nonEmpty(plans[i].source.APIKeyEncrypted) {
			continue
		}
		if s.core.enc == nil {
			return ErrEncryptionUnavailable
		}
		plain, err := s.core.storedAPIKey(&plans[i].source)
		if err != nil {
			return fmt.Errorf("decrypt source model provider api key: %w", err)
		}
		sealed, err := s.core.encrypt(plain)
		if err != nil {
			return fmt.Errorf("encrypt copied model provider api key: %w", err)
		}
		plans[i].reencryptedKey = &sealed
		plans[i].hasStoredAPIKey = true
	}
	return nil
}

func (s *OrganizationModelProviderService) applyModelProviderCopies(
	ctx context.Context, userID, organizationID string, orgHasDefault bool, plans []modelProviderCopyPlan,
) (*models.CopyOrganizationModelProvidersResult, modelProviderCopyAuditMeta, error) {
	res := &models.CopyOrganizationModelProvidersResult{
		Copied:   make([]models.ModelProviderResponse, 0),
		Replaced: make([]models.ModelProviderResponse, 0),
		Skipped:  make([]models.SkippedModelProviderCopy, 0),
	}
	meta := modelProviderCopyAuditMeta{
		before: make(map[string]any),
		after:  make(map[string]any),
	}
	now := time.Now()
	for i := range plans {
		p := &plans[i]
		switch p.action {
		case modelProviderCopySkip:
			res.Skipped = append(res.Skipped, models.SkippedModelProviderCopy{
				SourceProviderID:   p.source.ID,
				ExistingProviderID: p.existing.ID,
				Name:               p.existing.Name,
				Reason:             models.SkippedModelProviderReasonAlreadyExists,
			})
			meta.skippedNames = append(meta.skippedNames, p.existing.Name)
		case modelProviderCopyCreate:
			dst, err := s.createCopiedProvider(ctx, userID, organizationID, p, &orgHasDefault, now)
			if err != nil {
				return nil, meta, err
			}
			res.Copied = append(res.Copied, maskedModelProvider(dst))
			meta.after[dst.Name] = modelProviderAuditValues(dst)
			meta.copiedNames = append(meta.copiedNames, dst.Name)
			meta.anyAPIKeySet = meta.anyAPIKeySet || p.hasStoredAPIKey
			meta.anyConfigSet = meta.anyConfigSet || configurationSet(dst.Configuration)
		case modelProviderCopyReplace:
			updated, err := s.replaceCopiedProvider(ctx, userID, p, &orgHasDefault, now)
			if err != nil {
				return nil, meta, err
			}
			res.Replaced = append(res.Replaced, maskedModelProvider(updated))
			meta.before[p.existing.Name] = modelProviderAuditValues(p.existing)
			meta.after[updated.Name] = modelProviderAuditValues(updated)
			meta.replacedNames = append(meta.replacedNames, updated.Name)
			meta.anyAPIKeySet = meta.anyAPIKeySet || p.hasStoredAPIKey
			meta.anyConfigSet = meta.anyConfigSet || configurationSet(updated.Configuration)
		}
	}
	return res, meta, nil
}

func (s *OrganizationModelProviderService) createCopiedProvider(
	ctx context.Context, userID, organizationID string,
	p *modelProviderCopyPlan, orgHasDefault *bool, now time.Time,
) (*models.ModelProvider, error) {
	makeDefault := !*orgHasDefault && p.source.IsDefault
	dst := &models.ModelProvider{
		UserID:          userID,
		OrganizationID:  &organizationID,
		Name:            p.source.Name,
		ProviderType:    p.source.ProviderType,
		Model:           p.source.Model,
		IsDefault:       makeDefault,
		BaseURL:         cloneStringPtr(p.source.BaseURL),
		APIKeyEncrypted: p.reencryptedKey,
		Configuration:   defaultProviderConfiguration(p.source.Configuration),
		CreatedAt:       now,
		UpdatedAt:       now,
	}
	if err := s.repo.Create(ctx, dst); err != nil {
		return nil, organizationModelProviderWriteError(err, dst.Name)
	}
	if makeDefault {
		*orgHasDefault = true
	}
	return dst, nil
}

func (s *OrganizationModelProviderService) replaceCopiedProvider(
	ctx context.Context, userID string, p *modelProviderCopyPlan, orgHasDefault *bool, now time.Time,
) (*models.ModelProvider, error) {
	updated := *p.existing
	updated.UserID = userID
	updated.Name = p.source.Name
	updated.ProviderType = p.source.ProviderType
	updated.Model = p.source.Model
	updated.BaseURL = cloneStringPtr(p.source.BaseURL)
	updated.APIKeyEncrypted = p.reencryptedKey
	updated.Configuration = defaultProviderConfiguration(p.source.Configuration)
	updated.UpdatedAt = now
	if !*orgHasDefault && p.source.IsDefault {
		updated.IsDefault = true
	}
	if err := s.repo.Update(ctx, &updated); err != nil {
		return nil, organizationModelProviderWriteError(err, updated.Name)
	}
	if updated.IsDefault {
		*orgHasDefault = true
	}
	return &updated, nil
}

func (s *OrganizationModelProviderService) recordCopyAudit(
	ctx context.Context, userID, organizationID string, sourceTeam *models.Team,
	res *models.CopyOrganizationModelProvidersResult, meta modelProviderCopyAuditMeta,
) {
	var withheld []string
	if meta.anyAPIKeySet {
		withheld = append(withheld, "api_key")
	}
	if meta.anyConfigSet {
		withheld = append(withheld, "configuration")
	}
	var before map[string]any
	if len(meta.before) > 0 {
		before = meta.before
	}
	recordOrganizationSettingsCopy(ctx, s.audit, organizationSettingsCopyAudit{
		OrganizationID: organizationID,
		ActorID:        userID,
		Surface:        teamSettingsSurfaceModelProvider,
		SourceTeam:     sourceTeam,
		Replaced:       len(res.Replaced) > 0,
		Before:         before,
		After:          meta.after,
		Withheld:       withheld,
		ExtraDetails: map[string]any{
			"copied_count":   len(res.Copied),
			"replaced_count": len(res.Replaced),
			"skipped_count":  len(res.Skipped),
		},
	})
}

func cloneStringPtr(s *string) *string {
	if s == nil {
		return nil
	}
	v := *s
	return &v
}

func defaultProviderConfiguration(raw string) string {
	if strings.TrimSpace(raw) == "" {
		return "{}"
	}
	return raw
}
