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

// StubOrganizationFreshness is an organization with the given settings and
// rules. A write panics.
type StubOrganizationFreshness struct {
	repositories.OrganizationFreshnessRepository
	Settings          *models.FreshnessSettingsValues
	Rules             []*models.OrganizationFreshnessRule
	SettingsErr, RErr error
}

// GetSettings returns the stubbed settings.
func (s StubOrganizationFreshness) GetSettings(context.Context, string) (*models.FreshnessSettingsValues, error) {
	return s.Settings, s.SettingsErr
}

// ListRules returns the stubbed rules.
func (s StubOrganizationFreshness) ListRules(context.Context, string) ([]*models.OrganizationFreshnessRule, error) {
	return s.Rules, s.RErr
}

// newFreshnessTiers is a service for a team with the given row and rules.
func newFreshnessTiers(
	t *testing.T, overrides TeamOverrideChecker, settings *models.TeamFreshnessSettings, rules []*models.FreshnessRule,
	organization StubOrganizationFreshness,
) *freshnessAuditFixture {
	t.Helper()
	f := &freshnessAuditFixture{
		rules: mocks.NewMockFreshnessRuleRepository(t), settings: mocks.NewMockTeamFreshnessSettingsRepository(t),
		events: &auditEvents{},
	}
	f.settings.EXPECT().Get(mock.Anything, settingsAuditTeam).Return(settings, nil).Maybe()
	f.rules.EXPECT().ListByTeam(mock.Anything, settingsAuditTeam, false).Return(rules, nil).Maybe()
	schedules := mocks.NewMockFreshnessScheduleRepository(t)
	schedules.EXPECT().SyncTeam(mock.Anything, settingsAuditTeam).Return(nil).Maybe()
	f.svc = NewFreshnessService(FreshnessServiceDeps{
		Rules: f.rules, Settings: f.settings, Schedules: schedules,
		Freshness: mocks.NewMockResourceFreshnessRepository(t),
		Resolver:  NewFreshnessResolver(f.settings, f.rules, organization, overrides),
		Authz:     allowAllAuthz{}, Logger: slog.New(slog.DiscardHandler), AuditRecorder: f.events,
	})
	return f
}

func TestFreshnessResolver_Settings(t *testing.T) {
	teamRow := &models.TeamFreshnessSettings{IntervalSeconds: 3601}
	organizationRow := &models.FreshnessSettingsValues{IntervalSeconds: 3602}
	for name, tt := range map[string]struct {
		allowed      stubOverrides
		team         *models.TeamFreshnessSettings
		organization *models.FreshnessSettingsValues
		source       models.SettingSource
		values       models.FreshnessSettingsValues
	}{
		"team":                      {true, teamRow, organizationRow, models.SettingSourceTeam, models.FreshnessSettingsValues{IntervalSeconds: 3601}},
		"team without its own":      {true, nil, organizationRow, models.SettingSourceOrganization, *organizationRow},
		"overrides off":             {false, teamRow, organizationRow, models.SettingSourceOrganization, *organizationRow},
		"overrides off, no tier":    {false, teamRow, nil, models.SettingSourceInstance, models.DefaultFreshnessSettingsValues()},
		"nothing stored on a level": {true, nil, nil, models.SettingSourceInstance, models.DefaultFreshnessSettingsValues()},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFreshnessTiers(t, tt.allowed, tt.team, nil, StubOrganizationFreshness{Settings: tt.organization})
			view, err := f.svc.GetSettings(context.Background(), settingsAuditTeam)
			require.NoError(t, err)
			assert.Equal(t, &models.TeamFreshnessSettingsView{
				Source: tt.source, Values: tt.values, Defaults: models.DefaultFreshnessSettingsValues(),
				OrganizationDefaults: tt.organization, TeamOverrideAllowed: bool(tt.allowed),
			}, view)
			reversible, err := f.svc.resolver.ReversibilityEnabled(context.Background(), settingsAuditTeam)
			require.NoError(t, err)
			assert.Equal(t, tt.values.ReversibilityEnabled, reversible)
		})
	}
}

func TestFreshnessResolver_Rules(t *testing.T) {
	own := []*models.FreshnessRule{{ID: "own", Enabled: true}, {ID: "own-disabled"}}
	inherited := []*models.OrganizationFreshnessRule{{ID: "org", Enabled: true}, {ID: "org-disabled"}}
	for name, tt := range map[string]struct {
		allowed   stubOverrides
		own       []*models.FreshnessRule
		inherited []*models.OrganizationFreshnessRule
		source    models.SettingSource
		enabled   []string
	}{
		"own rules replace the inherited": {true, own, inherited, models.SettingSourceTeam, []string{"own"}},
		"one disabled rule means none":    {true, own[1:], inherited, models.SettingSourceTeam, []string{}},
		"no own rule":                     {true, nil, inherited, models.SettingSourceOrganization, []string{"org"}},
		"overrides off":                   {false, own, inherited, models.SettingSourceOrganization, []string{"org"}},
		"overrides off, none inherited":   {false, own, nil, models.SettingSourceInstance, []string{}},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFreshnessTiers(t, tt.allowed, nil, tt.own, StubOrganizationFreshness{Rules: tt.inherited})
			view, err := f.svc.ListRules(context.Background(), settingsAuditTeam)
			require.NoError(t, err)
			assert.Equal(t, tt.source, view.Source)
			assert.Equal(t, tt.own, view.Rules, "listed even without effect")
			if len(tt.inherited) == 0 {
				assert.Empty(t, view.OrganizationRules)
			} else {
				assert.Equal(t, tt.inherited, view.OrganizationRules)
			}

			rules, err := f.svc.resolver.EnabledRules(context.Background(), settingsAuditTeam)
			require.NoError(t, err)
			ids := make([]string, 0, len(rules))
			for _, rule := range rules {
				ids = append(ids, rule.ID)
				assert.Nil(t, rule.ProjectID)
			}
			assert.Equal(t, tt.enabled, ids)
		})
	}
}

// A guessed tier would clear or mark a team's content by the wrong rules.
func TestFreshnessResolver_FailsClosed(t *testing.T) {
	ctx, down := context.Background(), errors.New("database is down")
	row := &models.TeamFreshnessSettings{IntervalSeconds: 3601}
	rules := []*models.FreshnessRule{{ID: "own", Enabled: true}}

	resolver := newFreshnessTiers(t, unreadableOverrides{}, row, rules, StubOrganizationFreshness{}).svc.resolver
	_, err := resolver.EnabledRules(ctx, settingsAuditTeam)
	require.Error(t, err)
	_, err = resolver.ReversibilityEnabled(ctx, settingsAuditTeam)
	require.Error(t, err)

	resolver = newFreshnessTiers(t, stubOverrides(true), row, rules,
		StubOrganizationFreshness{SettingsErr: down, RErr: down}).svc.resolver
	_, err = resolver.EnabledRules(ctx, settingsAuditTeam)
	require.ErrorIs(t, err, down)
	_, err = resolver.Settings(ctx, settingsAuditTeam)
	require.ErrorIs(t, err, down)

	settings, teamRules := mocks.NewMockTeamFreshnessSettingsRepository(t), mocks.NewMockFreshnessRuleRepository(t)
	settings.EXPECT().Get(mock.Anything, settingsAuditTeam).Return(nil, down)
	teamRules.EXPECT().ListByTeam(mock.Anything, settingsAuditTeam, false).Return(nil, down)
	resolver = NewFreshnessResolver(settings, teamRules, StubOrganizationFreshness{}, stubOverrides(true))
	_, err = resolver.EnabledRules(ctx, settingsAuditTeam)
	require.ErrorIs(t, err, down)
	_, err = resolver.Settings(ctx, settingsAuditTeam)
	require.ErrorIs(t, err, down)
}

func TestFreshness_OverridesOff(t *testing.T) {
	ctx := context.Background()
	f := newFreshnessTiers(t, stubOverrides(false), &models.TeamFreshnessSettings{IntervalSeconds: 3601}, nil,
		StubOrganizationFreshness{Settings: &models.FreshnessSettingsValues{IntervalSeconds: 3602}})
	var refused *TeamOverrideRefusedError
	_, err := f.svc.CreateRule(ctx, settingsAuditActor, settingsAuditTeam, freshnessAuditInput())
	require.ErrorAs(t, err, &refused)
	assert.Equal(t, models.OrganizationSettingGroupFreshness, refused.Group)
	_, err = f.svc.UpdateRule(ctx, settingsAuditActor, settingsAuditTeam, "rule-1", freshnessAuditInput())
	require.ErrorAs(t, err, &refused)
	_, err = f.svc.UpdateSettings(ctx, settingsAuditActor, settingsAuditTeam, models.DefaultFreshnessSettingsValues())
	require.ErrorAs(t, err, &refused)
	assert.Empty(t, f.events.got)

	// Removing what the team stored always works.
	f.settings.EXPECT().Delete(mock.Anything, settingsAuditTeam).Return(nil)
	require.NoError(t, f.svc.ResetSettings(ctx, settingsAuditActor, settingsAuditTeam))
	metadata := f.events.only(t).Metadata
	assert.Equal(t, map[string]any{"old": 3601, "new": 3602}, metadata["interval_seconds"])
	assert.Equal(t, "organization_default", metadata["after_source"])

	f.events.got = nil
	f.rules.EXPECT().GetByID(mock.Anything, settingsAuditTeam, "rule-1").Return(&models.FreshnessRule{ID: "rule-1"}, nil)
	f.svc.freshness.(*mocks.MockResourceFreshnessRepository).EXPECT().RemoveRule(mock.Anything, "rule-1").Return(0, nil)
	f.rules.EXPECT().Delete(mock.Anything, settingsAuditTeam, "rule-1").Return(true, nil)
	require.NoError(t, f.svc.DeleteRule(ctx, settingsAuditActor, settingsAuditTeam, "rule-1"))
}

// The metrics name the rules that apply, so the marks of inherited ones have a bar.
func TestFreshness_ByRuleMetricsUseTheInheritedRules(t *testing.T) {
	f := newFreshnessTiers(t, stubOverrides(true), nil, nil, StubOrganizationFreshness{
		Rules: []*models.OrganizationFreshnessRule{{ID: "org", ResourceTypes: []string{"prompt"}, ThresholdDays: 9}},
	})
	state := f.svc.freshness.(*mocks.MockResourceFreshnessRepository)
	state.EXPECT().CountStaleByRule(mock.Anything, settingsAuditTeam).
		Return([]models.FreshnessBucketCount{{Key: "org", Count: 3}}, nil)
	state.EXPECT().CountStale(mock.Anything, settingsAuditTeam).Return(3, nil)
	metrics, err := f.svc.GetByRuleMetrics(context.Background(), settingsAuditTeam)
	require.NoError(t, err)
	assert.Equal(t, []models.FreshnessRuleImpact{
		{RuleID: "org", ResourceTypes: []string{"prompt"}, ThresholdDays: 9, Count: 3},
	}, []models.FreshnessRuleImpact(metrics.Counts))
}

func newOrganizationFreshness(t *testing.T, role models.OrganizationRole) (
	*OrganizationFreshnessService, *mocks.MockOrganizationFreshnessRepository, *auditEvents,
) {
	t.Helper()
	repo, events := mocks.NewMockOrganizationFreshnessRepository(t), &auditEvents{}
	return NewOrganizationFreshnessService(
		repo, mocks.NewMockTeamFreshnessSettingsRepository(t), mocks.NewMockFreshnessRuleRepository(t),
		mocks.NewMockTeamRepository(t), organizationAuthorizer(t, role), events,
	), repo, events
}

// The strict mock fails the test when a member reaches the store.
func TestOrganizationFreshness_NeedsSettingsUpdate(t *testing.T) {
	ctx := context.Background()
	svc, _, events := newOrganizationFreshness(t, models.OrganizationRoleMember)
	_, getErr := svc.GetSettings(ctx, testAuthzUserID, testAuthzOrgID)
	_, updateErr := svc.UpdateSettings(ctx, testAuthzUserID, testAuthzOrgID, models.DefaultFreshnessSettingsValues())
	_, listErr := svc.ListRules(ctx, testAuthzUserID, testAuthzOrgID)
	_, createErr := svc.CreateRule(ctx, testAuthzUserID, testAuthzOrgID, freshnessAuditInput())
	_, replaceErr := svc.UpdateRule(ctx, testAuthzUserID, testAuthzOrgID, "rule-1", freshnessAuditInput())
	for _, err := range []error{
		getErr, updateErr, listErr, createErr, replaceErr,
		svc.ResetSettings(ctx, testAuthzUserID, testAuthzOrgID),
		svc.DeleteRule(ctx, testAuthzUserID, testAuthzOrgID, "rule-1"),
	} {
		require.ErrorIs(t, err, ErrPermissionDenied)
	}
	assert.Empty(t, events.got)
}

func TestOrganizationFreshness_SettingsLifecycle(t *testing.T) {
	ctx := context.Background()
	svc, repo, events := newOrganizationFreshness(t, models.OrganizationRoleAdmin)
	var stored *models.FreshnessSettingsValues
	repo.EXPECT().GetSettings(mock.Anything, testAuthzOrgID).RunAndReturn(
		func(context.Context, string) (*models.FreshnessSettingsValues, error) { return stored, nil })
	repo.EXPECT().SaveSettings(mock.Anything, testAuthzOrgID, mock.Anything).RunAndReturn(
		func(_ context.Context, _ string, values models.FreshnessSettingsValues) error {
			stored = &values
			return nil
		})
	defaults := models.DefaultFreshnessSettingsValues()

	view, err := svc.GetSettings(ctx, testAuthzUserID, testAuthzOrgID)
	require.NoError(t, err)
	assert.Equal(t, &models.OrganizationFreshnessSettingsView{
		Source: models.SettingSourceInstance, Values: defaults, Defaults: defaults}, view)
	require.NoError(t, svc.ResetSettings(ctx, testAuthzUserID, testAuthzOrgID), "nothing to remove")
	_, err = svc.UpdateSettings(ctx, testAuthzUserID, testAuthzOrgID, models.FreshnessSettingsValues{IntervalSeconds: 60})
	require.ErrorIs(t, err, ErrInvalidFreshnessSettings)
	assert.Empty(t, events.got)

	values := models.FreshnessSettingsValues{IntervalSeconds: 7200}
	view, err = svc.UpdateSettings(ctx, testAuthzUserID, testAuthzOrgID, values)
	require.NoError(t, err)
	assert.Equal(t, &models.OrganizationFreshnessSettingsView{
		Source: models.SettingSourceOrganization, Values: values, Defaults: defaults}, view)
	event := events.only(t)
	assert.Equal(t, models.AuditOpOrganizationSettingsUpdated, event.Operation)
	assert.Equal(t, testAuthzOrgID, event.OrganizationID)
	assert.Equal(t, teamSettingsSurfaceFreshness, event.Metadata["surface"])
	assert.Equal(t, "instance_default", event.Metadata["before_source"])

	events.got = nil
	repo.EXPECT().DeleteSettings(mock.Anything, testAuthzOrgID).Return(nil).Once()
	require.NoError(t, svc.ResetSettings(ctx, testAuthzUserID, testAuthzOrgID))
	assert.Equal(t, "instance_default", events.only(t).Metadata["after_source"])
}

func TestOrganizationFreshness_RulesLifecycle(t *testing.T) {
	ctx := context.Background()
	svc, repo, events := newOrganizationFreshness(t, models.OrganizationRoleOwner)
	repo.EXPECT().CreateRule(mock.Anything, mock.Anything).RunAndReturn(
		func(_ context.Context, rule *models.OrganizationFreshnessRule) error { rule.ID = "rule-1"; return nil })
	rule, err := svc.CreateRule(ctx, testAuthzUserID, testAuthzOrgID, freshnessAuditInput())
	require.NoError(t, err)
	assert.Equal(t, &models.OrganizationFreshnessRule{
		ID: "rule-1", OrganizationID: testAuthzOrgID, ResourceTypes: []string{"prompt", "memory"},
		Mediums: []string{"web"}, ThresholdDays: 30, Enabled: true,
	}, rule)
	event := events.only(t)
	assert.Equal(t, models.AuditOpOrganizationSettingsUpdated, event.Operation)
	assert.Equal(t, testAuthzOrgID, event.OrganizationID)
	assert.Equal(t, teamSettingsActionCreate, event.Metadata["action"])
	assert.Equal(t, "rule-1", event.Metadata["rule_id"])
	assert.Equal(t, map[string]any{"new": nil}, event.Metadata["team_id"])
	assert.Equal(t, map[string]any{"new": nil}, event.Metadata["project_id"])

	events.got = nil
	previous := *rule
	previous.ThresholdDays = 14
	repo.EXPECT().UpdateRule(mock.Anything, rule).Return(&previous, nil)
	_, err = svc.UpdateRule(ctx, testAuthzUserID, testAuthzOrgID, "rule-1", freshnessAuditInput())
	require.NoError(t, err)
	assert.Equal(t, map[string]any{"old": 14, "new": 30}, events.only(t).Metadata["threshold_days"])

	events.got = nil
	repo.EXPECT().DeleteRule(mock.Anything, testAuthzOrgID, "rule-1").Return(rule, nil).Once()
	require.NoError(t, svc.DeleteRule(ctx, testAuthzUserID, testAuthzOrgID, "rule-1"))
	assert.Equal(t, map[string]any{"old": 30}, events.only(t).Metadata["threshold_days"])

	events.got = nil
	repo.EXPECT().DeleteRule(mock.Anything, testAuthzOrgID, "gone").Return(nil, repositories.ErrFreshnessRuleNotFound)
	require.ErrorIs(t, svc.DeleteRule(ctx, testAuthzUserID, testAuthzOrgID, "gone"), repositories.ErrFreshnessRuleNotFound)
	bad := freshnessAuditInput()
	bad.ThresholdDays = 0
	_, err = svc.CreateRule(ctx, testAuthzUserID, testAuthzOrgID, bad)
	require.ErrorIs(t, err, ErrInvalidFreshnessRule)
	_, err = svc.UpdateRule(ctx, testAuthzUserID, testAuthzOrgID, "rule-1", bad)
	require.ErrorIs(t, err, ErrInvalidFreshnessRule)
	assert.Empty(t, events.got)
}
