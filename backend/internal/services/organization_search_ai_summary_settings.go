package services

import (
	"context"
	"errors"
	"fmt"

	"github.com/vibexp/vibexp/internal/authz"
	"github.com/vibexp/vibexp/internal/models"
	"github.com/vibexp/vibexp/internal/repositories"
	"github.com/vibexp/vibexp/internal/services/audit"
)

// OrganizationSearchSettingsServiceInterface manages the search ranking profile
// an organization's teams inherit (#1757).
//
// Every method needs org.settings.update and returns the errors of
// OrganizationAuthorizationServiceInterface.Authorize. Reads fail closed. Each
// Update and each Reset that removes a row writes one
// organization.settings.updated audit event.
type OrganizationSearchSettingsServiceInterface interface {
	Get(ctx context.Context, userID, organizationID string) (*models.OrganizationSearchSettingsView, error)
	// Update replaces the whole profile. A degenerate one is ErrInvalidSearchSettings.
	Update(
		ctx context.Context, userID, organizationID string, values models.TeamSearchSettingsValues,
	) (*models.OrganizationSearchSettingsView, error)
	// Reset removes the profile, so the instance defaults apply. It is a no-op
	// when there is none.
	Reset(ctx context.Context, userID, organizationID string) error
	// CopyFromTeam copies a shared team's stored search settings into the
	// organization (#1996).
	CopyFromTeam(
		ctx context.Context, userID, organizationID string, input OrganizationSettingsCopyInput,
	) (*models.OrganizationSearchSettingsView, error)
}

// OrganizationAISummarySettingsServiceInterface manages the AI summary profile
// an organization's teams inherit, with the contract of
// OrganizationSearchSettingsServiceInterface.
type OrganizationAISummarySettingsServiceInterface interface {
	Get(ctx context.Context, userID, organizationID string) (*models.OrganizationAISummarySettingsView, error)
	// Update replaces the whole profile. One outside the hard limits, or a
	// model_provider_id that is not a provider of the organization itself, is
	// ErrInvalidAISummarySettings.
	Update(
		ctx context.Context, userID, organizationID string, values models.TeamAISummarySettingsValues,
	) (*models.OrganizationAISummarySettingsView, error)
	Reset(ctx context.Context, userID, organizationID string) error
	// CopyFromTeam copies a shared team's stored AI summary settings into the
	// organization, mapping any team-owned model provider or falling back to
	// the organization's default (#1996).
	CopyFromTeam(
		ctx context.Context, userID, organizationID string, input OrganizationSettingsCopyInput,
	) (*models.CopyOrganizationAISummarySettingsResult, error)
}

// organizationProfile is what the two services share: one whole-row profile V
// per organization over the instance defaults.
type organizationProfile[V any] struct {
	authorizer OrganizationAuthorizationServiceInterface
	recorder   audit.Recorder
	surface    string
	audited    func(V) map[string]any
	// load returns nil when the organization has no row.
	load     func(ctx context.Context, organizationID string) (*V, error)
	store    func(ctx context.Context, organizationID string, values V) error
	remove   func(ctx context.Context, organizationID string) error
	instance func(ctx context.Context) (V, error)
}

// organizationProfileState is the profile in effect for an organization.
type organizationProfileState[V any] struct {
	Source           models.SettingSource
	Values           V
	InstanceDefaults V
}

func (p organizationProfile[V]) authorize(ctx context.Context, userID, organizationID string) error {
	return p.authorizer.Can(ctx, userID, organizationID, authz.OrganizationSettingsUpdate)
}

func (p organizationProfile[V]) read(ctx context.Context, organizationID string) (organizationProfileState[V], error) {
	row, err := p.load(ctx, organizationID)
	if err != nil {
		return organizationProfileState[V]{}, fmt.Errorf("read the organization's %s settings: %w", p.surface, err)
	}
	defaults, err := p.instance(ctx)
	if err != nil {
		return organizationProfileState[V]{}, fmt.Errorf("read the instance %s defaults: %w", p.surface, err)
	}
	if row == nil {
		return organizationProfileState[V]{
			Source: models.SettingSourceInstance, Values: defaults, InstanceDefaults: defaults,
		}, nil
	}
	return organizationProfileState[V]{
		Source: models.SettingSourceOrganization, Values: *row, InstanceDefaults: defaults,
	}, nil
}

// replace stores values. The state before the write is read first and must be
// readable: it is the response's instance defaults and the audit event's old side.
func (p organizationProfile[V]) replace(
	ctx context.Context, userID, organizationID string, values V,
) (organizationProfileState[V], error) {
	before, err := p.read(ctx, organizationID)
	if err != nil {
		return organizationProfileState[V]{}, err
	}
	if err := p.store(ctx, organizationID, values); err != nil {
		return organizationProfileState[V]{}, fmt.Errorf("store the organization's %s settings: %w", p.surface, err)
	}
	p.record(ctx, organizationID, teamSettingsChange{
		ActorID: userID, Action: teamSettingsActionUpdate,
		Before: p.audited(before.Values), BeforeSource: inheritedMarker(before.Source), After: p.audited(values),
	})
	return organizationProfileState[V]{
		Source: models.SettingSourceOrganization, Values: values, InstanceDefaults: before.InstanceDefaults,
	}, nil
}

func (p organizationProfile[V]) reset(ctx context.Context, userID, organizationID string) error {
	if err := p.authorize(ctx, userID, organizationID); err != nil {
		return err
	}
	before, err := p.read(ctx, organizationID)
	if err != nil {
		return err
	}
	if before.Source != models.SettingSourceOrganization {
		return nil
	}
	if err := p.remove(ctx, organizationID); err != nil {
		return fmt.Errorf("remove the organization's %s settings: %w", p.surface, err)
	}
	p.record(ctx, organizationID, teamSettingsChange{
		ActorID: userID, Action: teamSettingsActionReset,
		Before: p.audited(before.Values),
		After:  p.audited(before.InstanceDefaults), AfterSource: teamSettingsSourceInstanceDefault,
	})
	return nil
}

func (p organizationProfile[V]) record(ctx context.Context, organizationID string, change teamSettingsChange) {
	change.Surface = p.surface
	recordOrganizationSettingsChange(ctx, p.recorder, organizationID, teamSettingsSurfaceLabels[p.surface], change)
}

// copySource is the per-setting half of copyFromTeam: the setting's name in
// errors, the team repository the source team is resolved through, how the
// source team's stored values are read, and an optional transform that
// validates (and may rewrite) them before they are stored.
type copySource[V any] struct {
	settingName string
	teams       repositories.TeamRepository
	load        func(ctx context.Context, teamID string) (*V, error)
	transform   func(ctx context.Context, sourceTeam *models.Team, values V) (V, map[string]any, error)
}

// copyFromTeam copies one shared team's stored profile into the organization
// using the #1995 copy contract: authorize org.settings.update, verify the
// source is a shared team of the organization, require a stored team row,
// refuse overwriting an existing organization row unless replace is true,
// transform/validate the copied values, store, and record one copy audit event.
func (p organizationProfile[V]) copyFromTeam(
	ctx context.Context, userID, organizationID string, input OrganizationSettingsCopyInput, src copySource[V],
) (organizationProfileState[V], error) {
	sourceTeam, err := resolveCopySourceTeam(ctx, p.authorizer, src.teams, userID, organizationID, input.SourceTeamID)
	if err != nil {
		return organizationProfileState[V]{}, err
	}
	sourceValues, err := src.load(ctx, sourceTeam.ID)
	if err != nil {
		return organizationProfileState[V]{}, fmt.Errorf("read source team %s: %w", src.settingName, err)
	}
	if sourceValues == nil {
		return organizationProfileState[V]{}, &SourceTeamSettingNotFoundError{Setting: src.settingName}
	}
	before, err := p.read(ctx, organizationID)
	if err != nil {
		return organizationProfileState[V]{}, err
	}
	alreadyExists := before.Source == models.SettingSourceOrganization
	if err = requireReplaceIfExists(alreadyExists, input.Replace, src.settingName); err != nil {
		return organizationProfileState[V]{}, err
	}

	nextValues := *sourceValues
	var extraDetails map[string]any
	if src.transform != nil {
		nextValues, extraDetails, err = src.transform(ctx, sourceTeam, nextValues)
		if err != nil {
			return organizationProfileState[V]{}, err
		}
	}
	if err = p.store(ctx, organizationID, nextValues); err != nil {
		return organizationProfileState[V]{}, fmt.Errorf("store the organization's %s settings: %w", p.surface, err)
	}
	recordOrganizationSettingsCopy(ctx, p.recorder, organizationSettingsCopyAudit{
		OrganizationID: organizationID,
		ActorID:        userID,
		Surface:        p.surface,
		SourceTeam:     sourceTeam,
		Replaced:       alreadyExists,
		Before:         p.audited(before.Values),
		BeforeSource:   inheritedMarker(before.Source),
		After:          p.audited(nextValues),
		ExtraDetails:   extraDetails,
	})
	return organizationProfileState[V]{
		Source:           models.SettingSourceOrganization,
		Values:           nextValues,
		InstanceDefaults: before.InstanceDefaults,
	}, nil
}

// inheritedMarker is the audit marker of a side that comes from source; empty
// for values the organization stored itself.
func inheritedMarker(source models.SettingSource) string {
	if source == models.SettingSourceInstance {
		return teamSettingsSourceInstanceDefault
	}
	return ""
}

// OrganizationSearchSettingsService implements OrganizationSearchSettingsServiceInterface.
type OrganizationSearchSettingsService struct {
	profile      organizationProfile[models.TeamSearchSettingsValues]
	teams        repositories.TeamRepository
	teamSettings repositories.TeamSearchSettingsRepository
}

var _ OrganizationSearchSettingsServiceInterface = (*OrganizationSearchSettingsService)(nil)

// NewOrganizationSearchSettingsService creates the service; a nil recorder audits nothing.
func NewOrganizationSearchSettingsService(
	repo repositories.OrganizationSearchSettingsRepository,
	teamSettings repositories.TeamSearchSettingsRepository,
	teams repositories.TeamRepository,
	instance InstanceSearchSettingsReader,
	authorizer OrganizationAuthorizationServiceInterface, recorder audit.Recorder,
) *OrganizationSearchSettingsService {
	return &OrganizationSearchSettingsService{
		teams:        teams,
		teamSettings: teamSettings,
		profile: organizationProfile[models.TeamSearchSettingsValues]{
			authorizer: authorizer, recorder: recorder,
			surface: teamSettingsSurfaceSearch, audited: searchSettingsAuditValues,
			load: func(ctx context.Context, organizationID string) (*models.TeamSearchSettingsValues, error) {
				row, err := repo.Get(ctx, organizationID)
				if err != nil || row == nil {
					return nil, err
				}
				return &row.Values, nil
			},
			store: func(ctx context.Context, organizationID string, values models.TeamSearchSettingsValues) error {
				return repo.Upsert(ctx, &models.OrganizationSearchSettings{OrganizationID: organizationID, Values: values})
			},
			remove: repo.Delete,
			instance: func(ctx context.Context) (models.TeamSearchSettingsValues, error) {
				view, err := instance.Get(ctx)
				if err != nil {
					return models.TeamSearchSettingsValues{}, err
				}
				return view.Values.TeamValues(), nil
			},
		},
	}
}

// Get implements OrganizationSearchSettingsServiceInterface.
func (s *OrganizationSearchSettingsService) Get(
	ctx context.Context, userID, organizationID string,
) (*models.OrganizationSearchSettingsView, error) {
	if err := s.profile.authorize(ctx, userID, organizationID); err != nil {
		return nil, err
	}
	state, err := s.profile.read(ctx, organizationID)
	if err != nil {
		return nil, err
	}
	view := models.OrganizationSearchSettingsView(state)
	return &view, nil
}

// Update implements OrganizationSearchSettingsServiceInterface.
func (s *OrganizationSearchSettingsService) Update(
	ctx context.Context, userID, organizationID string, values models.TeamSearchSettingsValues,
) (*models.OrganizationSearchSettingsView, error) {
	if err := s.profile.authorize(ctx, userID, organizationID); err != nil {
		return nil, err
	}
	if err := ValidateSearchSettings(values); err != nil {
		return nil, err
	}
	state, err := s.profile.replace(ctx, userID, organizationID, values)
	if err != nil {
		return nil, err
	}
	view := models.OrganizationSearchSettingsView(state)
	return &view, nil
}

// Reset implements OrganizationSearchSettingsServiceInterface.
func (s *OrganizationSearchSettingsService) Reset(ctx context.Context, userID, organizationID string) error {
	return s.profile.reset(ctx, userID, organizationID)
}

// CopyFromTeam implements OrganizationSearchSettingsServiceInterface.
func (s *OrganizationSearchSettingsService) CopyFromTeam(
	ctx context.Context, userID, organizationID string, input OrganizationSettingsCopyInput,
) (*models.OrganizationSearchSettingsView, error) {
	src := copySource[models.TeamSearchSettingsValues]{
		settingName: "search settings", teams: s.teams,
		load: func(ctx context.Context, teamID string) (*models.TeamSearchSettingsValues, error) {
			row, err := s.teamSettings.Get(ctx, teamID)
			if err != nil || row == nil {
				return nil, err
			}
			v := valuesFromStored(row)
			return &v, nil
		},
		transform: func(_ context.Context, _ *models.Team, values models.TeamSearchSettingsValues) (
			models.TeamSearchSettingsValues, map[string]any, error,
		) {
			if err := ValidateSearchSettings(values); err != nil {
				return values, nil, err
			}
			return values, nil, nil
		},
	}
	state, err := s.profile.copyFromTeam(ctx, userID, organizationID, input, src)
	if err != nil {
		return nil, err
	}
	view := models.OrganizationSearchSettingsView(state)
	return &view, nil
}

// OrganizationAISummarySettingsService implements
// OrganizationAISummarySettingsServiceInterface.
type OrganizationAISummarySettingsService struct {
	profile      organizationProfile[models.TeamAISummarySettingsValues]
	teams        repositories.TeamRepository
	teamSettings repositories.TeamAISummarySettingsRepository
	// providers is the ownership check on a submitted model_provider_id: the
	// column's foreign key only proves that the provider exists.
	providers repositories.ModelProviderRepository
}

var _ OrganizationAISummarySettingsServiceInterface = (*OrganizationAISummarySettingsService)(nil)

// NewOrganizationAISummarySettingsService creates the service; a nil recorder audits nothing.
func NewOrganizationAISummarySettingsService(
	repo repositories.OrganizationAISummarySettingsRepository,
	teamSettings repositories.TeamAISummarySettingsRepository,
	teams repositories.TeamRepository,
	providers repositories.ModelProviderRepository,
	instance InstanceAISummarySettingsReader, authorizer OrganizationAuthorizationServiceInterface,
	recorder audit.Recorder,
) *OrganizationAISummarySettingsService {
	profile := organizationProfile[models.TeamAISummarySettingsValues]{
		authorizer: authorizer, recorder: recorder,
		surface: teamSettingsSurfaceAISummary, audited: aiSummarySettingsAuditValues,
		load: func(ctx context.Context, organizationID string) (*models.TeamAISummarySettingsValues, error) {
			row, err := repo.Get(ctx, organizationID)
			if err != nil || row == nil {
				return nil, err
			}
			return &row.Values, nil
		},
		store: func(ctx context.Context, organizationID string, values models.TeamAISummarySettingsValues) error {
			return repo.Upsert(ctx, &models.OrganizationAISummarySettings{OrganizationID: organizationID, Values: values})
		},
		remove: repo.Delete,
		instance: func(ctx context.Context) (models.TeamAISummarySettingsValues, error) {
			view, err := instance.Get(ctx)
			if err != nil {
				return models.TeamAISummarySettingsValues{}, err
			}
			return view.Values.TeamValues(), nil
		},
	}
	return &OrganizationAISummarySettingsService{
		profile:      profile,
		teams:        teams,
		teamSettings: teamSettings,
		providers:    providers,
	}
}

// Get implements OrganizationAISummarySettingsServiceInterface.
func (s *OrganizationAISummarySettingsService) Get(
	ctx context.Context, userID, organizationID string,
) (*models.OrganizationAISummarySettingsView, error) {
	if err := s.profile.authorize(ctx, userID, organizationID); err != nil {
		return nil, err
	}
	state, err := s.profile.read(ctx, organizationID)
	if err != nil {
		return nil, err
	}
	view := models.OrganizationAISummarySettingsView(state)
	return &view, nil
}

// Update implements OrganizationAISummarySettingsServiceInterface.
func (s *OrganizationAISummarySettingsService) Update(
	ctx context.Context, userID, organizationID string, values models.TeamAISummarySettingsValues,
) (*models.OrganizationAISummarySettingsView, error) {
	if err := s.profile.authorize(ctx, userID, organizationID); err != nil {
		return nil, err
	}
	if err := ValidateAISummarySettings(values); err != nil {
		return nil, err
	}
	if err := s.requireOwnProvider(ctx, organizationID, values.ModelProviderID); err != nil {
		return nil, err
	}
	state, err := s.profile.replace(ctx, userID, organizationID, values)
	if err != nil {
		return nil, err
	}
	view := models.OrganizationAISummarySettingsView(state)
	return &view, nil
}

// Reset implements OrganizationAISummarySettingsServiceInterface.
func (s *OrganizationAISummarySettingsService) Reset(ctx context.Context, userID, organizationID string) error {
	return s.profile.reset(ctx, userID, organizationID)
}

// CopyFromTeam implements OrganizationAISummarySettingsServiceInterface.
func (s *OrganizationAISummarySettingsService) CopyFromTeam(
	ctx context.Context, userID, organizationID string, input OrganizationSettingsCopyInput,
) (*models.CopyOrganizationAISummarySettingsResult, error) {
	result := &models.CopyOrganizationAISummarySettingsResult{
		ProviderMapping: models.AISummaryProviderMappingUnchanged,
	}
	src := copySource[models.TeamAISummarySettingsValues]{
		settingName: "AI summary settings", teams: s.teams,
		load: func(ctx context.Context, teamID string) (*models.TeamAISummarySettingsValues, error) {
			row, err := s.teamSettings.Get(ctx, teamID)
			if err != nil || row == nil {
				return nil, err
			}
			v := aiSummaryValuesFromStored(row)
			return &v, nil
		},
		transform: func(ctx context.Context, sourceTeam *models.Team, values models.TeamAISummarySettingsValues) (
			models.TeamAISummarySettingsValues, map[string]any, error,
		) {
			if err := ValidateAISummarySettings(values); err != nil {
				return values, nil, err
			}
			mapped, err := s.mapCopiedProvider(ctx, organizationID, sourceTeam.ID, values.ModelProviderID)
			if err != nil {
				return values, nil, err
			}
			values.ModelProviderID = mapped.providerID
			result.ProviderMapping = mapped.mapping
			result.SourceProviderName = mapped.sourceName
			result.MappedProviderID = mapped.mappedID
			return values, map[string]any{"provider_mapping": string(mapped.mapping)}, nil
		},
	}
	state, err := s.profile.copyFromTeam(ctx, userID, organizationID, input, src)
	if err != nil {
		return nil, err
	}
	view := models.OrganizationAISummarySettingsView(state)
	result.Settings = &view
	return result, nil
}

type copiedAISummaryProvider struct {
	providerID *string
	mapping    models.AISummaryProviderMapping
	sourceName *string
	mappedID   *string
}

// mapCopiedProvider guarantees a copied AI summary setting never points at a
// team-owned provider: an existing org provider stays as is, a team provider is
// matched to the org's copy by (type, base_url, name) when present, and any
// unmatched provider falls back to the organization's default (nil).
func (s *OrganizationAISummarySettingsService) mapCopiedProvider(
	ctx context.Context, organizationID, sourceTeamID string, sourceProviderID *string,
) (copiedAISummaryProvider, error) {
	if sourceProviderID == nil || *sourceProviderID == "" {
		return copiedAISummaryProvider{mapping: models.AISummaryProviderMappingUnchanged}, nil
	}
	orgProv, err := s.providers.GetByIDForOrganization(ctx, organizationID, *sourceProviderID)
	if err == nil && orgProv != nil {
		id := orgProv.ID
		name := orgProv.Name
		return copiedAISummaryProvider{
			providerID: &id,
			mapping:    models.AISummaryProviderMappingUnchanged,
			sourceName: &name,
		}, nil
	}
	if err != nil && !errors.Is(err, repositories.ErrModelProviderNotFound) {
		return copiedAISummaryProvider{}, fmt.Errorf("lookup organization model provider: %w", err)
	}

	teamProv, err := s.providers.GetByID(ctx, sourceTeamID, *sourceProviderID)
	if errors.Is(err, repositories.ErrModelProviderNotFound) {
		return copiedAISummaryProvider{mapping: models.AISummaryProviderMappingFellBackToDefault}, nil
	}
	if err != nil {
		return copiedAISummaryProvider{}, fmt.Errorf("lookup source team model provider: %w", err)
	}

	name := teamProv.Name
	orgProviders, err := s.providers.ListForOrganization(ctx, organizationID)
	if err != nil {
		return copiedAISummaryProvider{}, fmt.Errorf("list organization model providers: %w", err)
	}
	for i := range orgProviders {
		if sameModelProviderIdentity(teamProv, &orgProviders[i]) {
			id := orgProviders[i].ID
			return copiedAISummaryProvider{
				providerID: &id,
				mapping:    models.AISummaryProviderMappingMapped,
				sourceName: &name,
				mappedID:   &id,
			}, nil
		}
	}
	return copiedAISummaryProvider{
		mapping:    models.AISummaryProviderMappingFellBackToDefault,
		sourceName: &name,
	}, nil
}

// requireOwnProvider refuses a provider the organization does not own itself,
// one of its teams' included: the profile applies to every team.
func (s *OrganizationAISummarySettingsService) requireOwnProvider(
	ctx context.Context, organizationID string, providerID *string,
) error {
	if providerID == nil {
		return nil
	}
	_, err := s.providers.GetByIDForOrganization(ctx, organizationID, *providerID)
	if errors.Is(err, repositories.ErrModelProviderNotFound) {
		return fmt.Errorf("%w: model_provider_id %q is not a model provider of this organization",
			ErrInvalidAISummarySettings, *providerID)
	}
	if err != nil {
		return fmt.Errorf("resolve the organization's model provider: %w", err)
	}
	return nil
}
