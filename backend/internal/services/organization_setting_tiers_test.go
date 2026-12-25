package services

import (
	"context"
	"errors"
	"log/slog"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/vibexp/vibexp/internal/models"
	"github.com/vibexp/vibexp/internal/repositories"
	"github.com/vibexp/vibexp/internal/repositories/mocks"
)

// StubOverrides is stubOverrides for the external test package.
type StubOverrides = stubOverrides

// StubOrganizationSearch is an organization with the given search profile, or
// none. A write panics.
type StubOrganizationSearch struct {
	repositories.OrganizationSearchSettingsRepository
	Row *models.OrganizationSearchSettings
	Err error
}

// Get returns the stubbed row.
func (s StubOrganizationSearch) Get(context.Context, string) (*models.OrganizationSearchSettings, error) {
	return s.Row, s.Err
}

// StubOrganizationAISummary is StubOrganizationSearch for the AI summary.
type StubOrganizationAISummary struct {
	repositories.OrganizationAISummarySettingsRepository
	Row *models.OrganizationAISummarySettings
	Err error
}

// Get returns the stubbed row.
func (s StubOrganizationAISummary) Get(context.Context, string) (*models.OrganizationAISummarySettings, error) {
	return s.Row, s.Err
}

// resolvableAISummaryDefaults adds the fail-open read to instanceAISummaryDefaults.
type resolvableAISummaryDefaults struct{ instanceAISummaryDefaults }

// Resolve returns the built-in defaults.
func (resolvableAISummaryDefaults) Resolve(context.Context) models.InstanceAISummarySettingsValues {
	return models.DefaultInstanceAISummarySettings()
}

func searchRow(halfLife float64) *models.TeamSearchSettings {
	return &models.TeamSearchSettings{TeamID: settingsAuditTeam, RankWeightRelevance: 1, RankHalfLifeDays: halfLife}
}

func organizationSearchRow() *models.OrganizationSearchSettings {
	return &models.OrganizationSearchSettings{
		OrganizationID: testProviderOrgID,
		Values:         models.TeamSearchSettingsValues{RankWeightRelevance: 1, RankHalfLifeDays: organizationHalfLife},
	}
}

// The team, organization and instance profiles are told apart by their half-life.
const (
	teamHalfLife         = 3
	organizationHalfLife = 11
)

func instanceHalfLife(t *testing.T) float64 {
	t.Helper()
	view, err := instanceSearchDefaults{}.Get(context.Background())
	require.NoError(t, err)
	return view.Values.RankHalfLifeDays
}

func TestSearchSettingTiers_Precedence(t *testing.T) {
	for name, tt := range map[string]struct {
		overrides stubOverrides
		team, org bool
		source    models.SettingSource
	}{
		"team":                            {true, true, true, models.SettingSourceTeam},
		"organization":                    {true, false, true, models.SettingSourceOrganization},
		"instance":                        {true, false, false, models.SettingSourceInstance},
		"overrides off, organization":     {false, true, true, models.SettingSourceOrganization},
		"overrides off, team row ignored": {false, true, false, models.SettingSourceInstance},
	} {
		t.Run(name, func(t *testing.T) {
			ctx := context.Background()
			repo := mocks.NewMockTeamSearchSettingsRepository(t)
			var row *models.TeamSearchSettings
			if tt.team {
				row = searchRow(teamHalfLife)
			}
			repo.EXPECT().Get(mock.Anything, settingsAuditTeam).Return(row, nil).Maybe()
			org := StubOrganizationSearch{}
			if tt.org {
				org.Row = organizationSearchRow()
			}
			want := map[models.SettingSource]float64{
				models.SettingSourceTeam: teamHalfLife, models.SettingSourceOrganization: organizationHalfLife,
				models.SettingSourceInstance: instanceHalfLife(t),
			}[tt.source]

			svc := NewTeamSearchSettingsService(repo, org, tt.overrides, allowAllAuthz{}, instanceSearchDefaults{},
				slog.New(slog.DiscardHandler))
			view, err := svc.Get(ctx, settingsAuditTeam)
			require.NoError(t, err)
			assert.Equal(t, string(tt.source), view.Source)
			assert.InDelta(t, want, view.Values.RankHalfLifeDays, 0)
			assert.Equal(t, bool(tt.overrides), view.TeamOverrideAllowed)
			assert.Equal(t, tt.org, view.OrganizationDefaults != nil)
			assert.InDelta(t, instanceHalfLife(t), view.InstanceDefaults.RankHalfLifeDays, 0)

			instance, err := instanceSearchDefaults{}.Get(ctx)
			require.NoError(t, err)
			open := svc.tiers.resolveOpen(ctx, slog.New(slog.DiscardHandler), settingsAuditTeam, instance.Values.TeamValues())
			assert.Equal(t, tt.source, open.Source, "search itself resolves the same tier")
			assert.InDelta(t, want, open.Values.RankHalfLifeDays, 0)
		})
	}
}

// Search and summaries skip a tier they cannot read; the settings page fails.
func TestSearchSettingTiers_FailedReads(t *testing.T) {
	down := errors.New("database is down")
	for name, tt := range map[string]struct {
		overrides TeamOverrideChecker
		teamErr   error
		org       StubOrganizationSearch
		open      models.SettingSource
	}{
		"team row": {
			stubOverrides(true), down, StubOrganizationSearch{Row: organizationSearchRow()},
			models.SettingSourceOrganization,
		},
		"organization row": {stubOverrides(false), nil, StubOrganizationSearch{Err: down}, models.SettingSourceInstance},
		"policy": {
			unreadableOverrides{}, nil, StubOrganizationSearch{Row: organizationSearchRow()},
			models.SettingSourceInstance,
		},
		"no policy at all": {nil, nil, StubOrganizationSearch{}, models.SettingSourceInstance},
	} {
		t.Run(name, func(t *testing.T) {
			ctx := context.Background()
			repo := mocks.NewMockTeamSearchSettingsRepository(t)
			var row *models.TeamSearchSettings
			if tt.teamErr == nil {
				row = searchRow(teamHalfLife)
			}
			repo.EXPECT().Get(mock.Anything, settingsAuditTeam).Return(row, tt.teamErr).Maybe()
			svc := NewTeamSearchSettingsService(repo, tt.org, tt.overrides, allowAllAuthz{}, instanceSearchDefaults{},
				slog.New(slog.DiscardHandler))

			got := svc.tiers.resolveOpen(ctx, slog.New(slog.DiscardHandler), settingsAuditTeam, models.TeamSearchSettingsValues{})
			assert.Equal(t, tt.open, got.Source)
			_, err := svc.Get(ctx, settingsAuditTeam)
			require.Error(t, err)
		})
	}
}

// With overrides off a team cannot store a profile. It can still remove the one
// it has, which changes nothing about the values in effect.
func TestSearchSettings_OverridesOff(t *testing.T) {
	ctx := context.Background()
	repo := mocks.NewMockTeamSearchSettingsRepository(t)
	stored := searchRow(teamHalfLife)
	repo.EXPECT().Get(mock.Anything, settingsAuditTeam).
		RunAndReturn(func(context.Context, string) (*models.TeamSearchSettings, error) { return stored, nil }).Maybe()
	events := &auditEvents{}
	svc := NewTeamSearchSettingsService(repo, StubOrganizationSearch{Row: organizationSearchRow()},
		stubOverrides(false), allowAllAuthz{}, instanceSearchDefaults{}, slog.New(slog.DiscardHandler),
		WithTeamSearchSettingsAuditRecorder(events))

	_, err := svc.Update(ctx, settingsAuditActor, settingsAuditTeam, searchAuditProfile())
	var refused *TeamOverrideRefusedError
	require.ErrorAs(t, err, &refused)
	assert.Equal(t, models.OrganizationSettingGroupSearch, refused.Group)
	assert.Empty(t, events.got)

	before, err := svc.Get(ctx, settingsAuditTeam)
	require.NoError(t, err)
	repo.EXPECT().Delete(mock.Anything, settingsAuditTeam).
		RunAndReturn(func(context.Context, string) error { stored = nil; return nil }).Once()
	require.NoError(t, svc.Reset(ctx, settingsAuditActor, settingsAuditTeam))
	after, err := svc.Get(ctx, settingsAuditTeam)
	require.NoError(t, err)
	assert.Equal(t, before, after)

	metadata := events.only(t).Metadata
	assert.Equal(t, map[string]any{"old": float64(teamHalfLife), "new": float64(organizationHalfLife)},
		metadata["rank_half_life_days"])
	assert.NotContains(t, metadata, "before_source")
	assert.Equal(t, "organization_default", metadata["after_source"])
}

func TestSearchSettings_FirstSaveOverAnOrganizationProfileAudits(t *testing.T) {
	repo := mocks.NewMockTeamSearchSettingsRepository(t)
	repo.EXPECT().Get(mock.Anything, settingsAuditTeam).Return(nil, nil)
	repo.EXPECT().Upsert(mock.Anything, mock.Anything).Return(nil)
	events := &auditEvents{}
	svc := NewTeamSearchSettingsService(repo, StubOrganizationSearch{Row: organizationSearchRow()},
		stubOverrides(true), allowAllAuthz{}, instanceSearchDefaults{}, slog.New(slog.DiscardHandler),
		WithTeamSearchSettingsAuditRecorder(events))

	view, err := svc.Update(context.Background(), settingsAuditActor, settingsAuditTeam, searchAuditProfile())
	require.NoError(t, err)
	assert.Equal(t, models.TeamSearchSettingsSourceTeam, view.Source)
	assert.InDelta(t, organizationHalfLife, view.OrganizationDefaults.RankHalfLifeDays, 0)
	assert.Equal(t, "organization_default", events.only(t).Metadata["before_source"])
}

func TestAISummarySettings_OrganizationTier(t *testing.T) {
	ctx := context.Background()
	providerID := "33333333-4444-4555-8666-777777777777"
	org := &models.OrganizationAISummarySettings{OrganizationID: testProviderOrgID, Values: models.TeamAISummarySettingsValues{
		Enabled: true, ModelProviderID: &providerID, TopN: 2, Style: models.AISummaryStyleConcise, MaxOutputTokens: 100,
	}}
	teamRow := &models.TeamAISummarySettings{
		TeamID: settingsAuditTeam, TopN: 9, Style: models.AISummaryStyleDetailed, MaxOutputTokens: 900,
	}
	newService := func(overrides stubOverrides) (*TeamAISummarySettingsService, *mocks.MockTeamAISummarySettingsRepository) {
		repo := mocks.NewMockTeamAISummarySettingsRepository(t)
		repo.EXPECT().Get(mock.Anything, settingsAuditTeam).Return(teamRow, nil).Maybe()
		providers := mocks.NewMockModelProviderRepository(t)
		providers.EXPECT().Count(mock.Anything, settingsAuditTeam).Return(1, nil).Maybe()
		providers.EXPECT().CountForOrganization(mock.Anything, testProviderOrgID).Return(1, nil).Maybe()
		return NewTeamAISummarySettingsService(repo, StubOrganizationAISummary{Row: org}, overrides,
			NewModelProviderResolver(providers, overrides), allowAllAuthz{}, resolvableAISummaryDefaults{},
			WithTeamAISummarySettingsLogger(slog.New(slog.DiscardHandler))), repo
	}

	svc, _ := newService(true)
	view, err := svc.Get(ctx, settingsAuditTeam)
	require.NoError(t, err)
	assert.Equal(t, "team", view.Source)
	assert.Equal(t, &org.Values, view.OrganizationDefaults)
	assert.True(t, view.TeamOverrideAllowed)

	svc, repo := newService(false)
	view, err = svc.Get(ctx, settingsAuditTeam)
	require.NoError(t, err)
	assert.Equal(t, "organization", view.Source)
	assert.Equal(t, org.Values, view.Values)
	assert.False(t, view.TeamOverrideAllowed)
	resolved, err := svc.Resolve(ctx, settingsAuditTeam)
	require.NoError(t, err)
	assert.Equal(t, "organization", resolved.Source)
	assert.Equal(t, &providerID, resolved.Values.ModelProviderID)
	assert.True(t, svc.Availability(ctx, settingsAuditTeam).Enabled)

	_, err = svc.Update(ctx, settingsAuditActor, settingsAuditTeam, org.Values)
	var refused *TeamOverrideRefusedError
	require.ErrorAs(t, err, &refused)
	assert.Equal(t, models.OrganizationSettingGroupAISummary, refused.Group)
	repo.EXPECT().Delete(mock.Anything, settingsAuditTeam).Return(nil).Once()
	require.NoError(t, svc.Reset(ctx, settingsAuditActor, settingsAuditTeam))
}

// Stored events and the audit page rely on the instance_default marker: its
// keys and value do not change.
func TestTeamSettingsChangeMetadata_InstanceDefaultMarker(t *testing.T) {
	values, changed := map[string]any{"top_n": 5}, map[string]any{"top_n": 6}
	field := func(before, after any) map[string]any { return map[string]any{"old": before, "new": after} }

	firstSave := teamSettingsChangeMetadata(teamSettingsChange{
		Surface: "ai_summary", Action: "update", Before: values, After: changed, BeforeSource: "instance_default",
	})
	assert.Equal(t, "instance_default", firstSave["before_source"])
	assert.NotContains(t, firstSave, "after_source")
	assert.Equal(t, field(5, 6), firstSave["top_n"])

	reset := teamSettingsChangeMetadata(teamSettingsChange{
		Surface: "ai_summary", Action: "reset", Before: changed, After: values, AfterSource: "instance_default",
	})
	assert.Equal(t, "instance_default", reset["after_source"])
	assert.NotContains(t, reset, "before_source")

	stored := teamSettingsChangeMetadata(teamSettingsChange{
		Surface: "ai_summary", Action: "update", Before: values, After: changed,
	})
	assert.NotContains(t, stored, "before_source")
	assert.NotContains(t, stored, "after_source")
}
