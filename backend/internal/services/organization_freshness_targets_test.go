package services

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/vibexp/vibexp/internal/models"
	"github.com/vibexp/vibexp/internal/repositories"
	"github.com/vibexp/vibexp/internal/repositories/mocks"
)

const (
	freshnessTargetTeamA    = "11111111-1111-1111-1111-111111111111"
	freshnessTargetTeamB    = "22222222-2222-2222-2222-222222222222"
	freshnessTargetProjectA = "33333333-3333-3333-3333-333333333333"
)

func TestOrganizationFreshness_RuleTargetsValidationAndAudit(t *testing.T) {
	ctx := context.Background()
	svc, repo, events := newOrganizationFreshness(t, models.OrganizationRoleAdmin)

	t.Run("project without team is rejected before reaching repo", func(t *testing.T) {
		input := freshnessAuditInput()
		input.ProjectID = strPtr(freshnessTargetProjectA)
		_, err := svc.CreateRule(ctx, testAuthzUserID, testAuthzOrgID, input)
		require.ErrorIs(t, err, ErrInvalidFreshnessRule)
		_, err = svc.UpdateRule(ctx, testAuthzUserID, testAuthzOrgID, "rule-1", input)
		require.ErrorIs(t, err, ErrInvalidFreshnessRule)
		assert.Empty(t, events.got)
	})

	t.Run("team and project targets are stored and audited", func(t *testing.T) {
		teamID := freshnessTargetTeamA
		projectID := freshnessTargetProjectA
		input := freshnessAuditInput()
		input.TeamID = &teamID
		input.ProjectID = &projectID

		repo.EXPECT().CreateRule(mock.Anything, mock.MatchedBy(func(r *models.OrganizationFreshnessRule) bool {
			return r.TeamID != nil && *r.TeamID == teamID &&
				r.ProjectID != nil && *r.ProjectID == projectID
		})).RunAndReturn(func(_ context.Context, r *models.OrganizationFreshnessRule) error {
			r.ID = "rule-targeted"
			r.TeamName = strPtr("Platform")
			r.ProjectName = strPtr("Core")
			return nil
		}).Once()

		created, err := svc.CreateRule(ctx, testAuthzUserID, testAuthzOrgID, input)
		require.NoError(t, err)
		assert.Equal(t, &teamID, created.TeamID)
		assert.Equal(t, &projectID, created.ProjectID)
		assert.Equal(t, strPtr("Platform"), created.TeamName)
		assert.Equal(t, strPtr("Core"), created.ProjectName)

		event := events.only(t)
		assert.Equal(t, map[string]any{"new": teamID}, event.Metadata["team_id"])
		assert.Equal(t, map[string]any{"new": projectID}, event.Metadata["project_id"])
		events.got = nil

		// Updating back to all-teams clears both targets in audit metadata.
		allTeams := freshnessAuditInput()
		repo.EXPECT().UpdateRule(mock.Anything, mock.MatchedBy(func(r *models.OrganizationFreshnessRule) bool {
			return r.ID == "rule-targeted" && r.TeamID == nil && r.ProjectID == nil
		})).Return(created, nil).Once()

		updated, err := svc.UpdateRule(ctx, testAuthzUserID, testAuthzOrgID, "rule-targeted", allTeams)
		require.NoError(t, err)
		assert.Nil(t, updated.TeamID)
		assert.Nil(t, updated.ProjectID)

		updateEvent := events.only(t)
		assert.Equal(t, map[string]any{"old": teamID, "new": nil}, updateEvent.Metadata["team_id"])
		assert.Equal(t, map[string]any{"old": projectID, "new": nil}, updateEvent.Metadata["project_id"])
		events.got = nil
	})

	t.Run("repo target errors map to ErrInvalidFreshnessRule", func(t *testing.T) {
		input := freshnessAuditInput()
		input.TeamID = strPtr(freshnessTargetTeamA)
		repo.EXPECT().CreateRule(mock.Anything, mock.Anything).Return(repositories.ErrTeamNotFound).Once()
		_, err := svc.CreateRule(ctx, testAuthzUserID, testAuthzOrgID, input)
		require.ErrorIs(t, err, ErrInvalidFreshnessRule)

		input.ProjectID = strPtr(freshnessTargetProjectA)
		repo.EXPECT().UpdateRule(mock.Anything, mock.Anything).
			Return(nil, repositories.ErrFreshnessRuleTargetProjectNotFound).Once()
		_, err = svc.UpdateRule(ctx, testAuthzUserID, testAuthzOrgID, "rule-1", input)
		require.ErrorIs(t, err, ErrInvalidFreshnessRule)
	})
}

func TestFreshnessResolver_TargetsFilterByTeamAndCarryProject(t *testing.T) {
	teamA := settingsAuditTeam
	teamB := freshnessTargetTeamB
	projectA := freshnessTargetProjectA

	orgRules := []*models.OrganizationFreshnessRule{
		{ID: "org-all", ResourceTypes: []string{"prompt"}, ThresholdDays: 30, Enabled: true},
		{ID: "org-team-a", TeamID: &teamA, ResourceTypes: []string{"memory"}, ThresholdDays: 14, Enabled: true},
		{
			ID: "org-project-a", TeamID: &teamA, ProjectID: &projectA,
			ResourceTypes: []string{"artifact"}, ThresholdDays: 7, Enabled: true,
		},
		{ID: "org-team-b", TeamID: &teamB, ResourceTypes: []string{"blueprint"}, ThresholdDays: 60, Enabled: true},
	}

	f := newFreshnessTiers(t, stubOverrides(false), nil, nil, StubOrganizationFreshness{Rules: orgRules})

	view, err := f.svc.ListRules(context.Background(), teamA)
	require.NoError(t, err)
	assert.Equal(t, models.SettingSourceOrganization, view.Source)
	require.Len(t, view.OrganizationRules, 3)
	assert.Equal(t, []string{"org-all", "org-team-a", "org-project-a"}, []string{
		view.OrganizationRules[0].ID, view.OrganizationRules[1].ID, view.OrganizationRules[2].ID,
	})

	enabled, err := f.svc.resolver.EnabledRules(context.Background(), teamA)
	require.NoError(t, err)
	require.Len(t, enabled, 3)
	assert.Nil(t, enabled[0].ProjectID)
	assert.Nil(t, enabled[1].ProjectID)
	assert.Equal(t, &projectA, enabled[2].ProjectID)

	// By-rule metrics include only rules applying to this team and preserve ProjectID.
	state := f.svc.freshness.(*mocks.MockResourceFreshnessRepository)
	state.EXPECT().CountStaleByRule(mock.Anything, teamA).Return([]models.FreshnessBucketCount{
		{Key: "org-project-a", Count: 2},
	}, nil)
	state.EXPECT().CountStale(mock.Anything, teamA).Return(2, nil)
	metrics, err := f.svc.GetByRuleMetrics(context.Background(), teamA)
	require.NoError(t, err)
	require.Len(t, metrics.Counts, 3)
	assert.Equal(t, "org-project-a", metrics.Counts[0].RuleID)
	assert.Equal(t, &projectA, metrics.Counts[0].ProjectID)
	assert.Equal(t, 2, metrics.Counts[0].Count)
}

func TestFreshnessResolver_OnlyOtherTeamTargetedMeansNoInheritedRules(t *testing.T) {
	teamB := freshnessTargetTeamB
	orgRules := []*models.OrganizationFreshnessRule{
		{ID: "org-team-b", TeamID: &teamB, ResourceTypes: []string{"prompt"}, ThresholdDays: 30, Enabled: true},
	}
	f := newFreshnessTiers(t, stubOverrides(false), nil, nil, StubOrganizationFreshness{Rules: orgRules})

	view, err := f.svc.ListRules(context.Background(), settingsAuditTeam)
	require.NoError(t, err)
	assert.Equal(t, models.SettingSourceInstance, view.Source)
	assert.Empty(t, view.OrganizationRules)

	enabled, err := f.svc.resolver.EnabledRules(context.Background(), settingsAuditTeam)
	require.NoError(t, err)
	assert.Empty(t, enabled)
}

func newOrganizationFreshnessCopyHarness(t *testing.T, role models.OrganizationRole) (
	*OrganizationFreshnessService,
	*mocks.MockOrganizationFreshnessRepository,
	*mocks.MockFreshnessRuleRepository,
	*mocks.MockTeamRepository,
	*auditEvents,
) {
	t.Helper()
	repo := mocks.NewMockOrganizationFreshnessRepository(t)
	teamRules := mocks.NewMockFreshnessRuleRepository(t)
	teams := mocks.NewMockTeamRepository(t)
	events := &auditEvents{}
	svc := NewOrganizationFreshnessService(
		repo, mocks.NewMockTeamFreshnessSettingsRepository(t), teamRules,
		teams, organizationAuthorizer(t, role), events,
	)
	return svc, repo, teamRules, teams, events
}

func TestOrganizationFreshness_CopyRulesFromTeam(t *testing.T) {
	ctx := context.Background()
	sharedTeam := &models.Team{
		ID: freshnessTargetTeamA, OrganizationID: testAuthzOrgID, Name: "Platform", IsPersonal: false,
	}
	projectA := freshnessTargetProjectA
	projectRule := &models.FreshnessRule{
		ID: "team-rule-project", TeamID: sharedTeam.ID, ProjectID: &projectA,
		ResourceTypes: []string{"prompt"}, Mediums: []string{"mcp"}, ThresholdDays: 14, Enabled: true,
	}
	wholeTeamRule := &models.FreshnessRule{
		ID: "team-rule-whole", TeamID: sharedTeam.ID, ProjectID: nil,
		ResourceTypes: []string{"memory", "artifact"}, Mediums: []string{}, ThresholdDays: 30, Enabled: false,
	}

	t.Run("default target scopes whole-team rules to source_team and preserves project rules", func(t *testing.T) {
		svc, repo, teamRules, teams, events := newOrganizationFreshnessCopyHarness(t, models.OrganizationRoleAdmin)
		teams.EXPECT().GetByID(mock.Anything, sharedTeam.ID).Return(sharedTeam, nil)
		teamRules.EXPECT().ListByTeam(mock.Anything, sharedTeam.ID, false).
			Return([]*models.FreshnessRule{projectRule, wholeTeamRule}, nil)
		repo.EXPECT().CreateRules(mock.Anything, testAuthzOrgID, mock.Anything).RunAndReturn(
			func(_ context.Context, _ string, rules []*models.OrganizationFreshnessRule) error {
				require.Len(t, rules, 2)
				assert.Equal(t, strPtr(sharedTeam.ID), rules[0].TeamID)
				assert.Equal(t, &projectA, rules[0].ProjectID)
				assert.Equal(t, strPtr(sharedTeam.ID), rules[1].TeamID)
				assert.Nil(t, rules[1].ProjectID)
				assert.False(t, rules[1].Enabled)
				rules[0].ID, rules[1].ID = "org-rule-1", "org-rule-2"
				return nil
			})

		copied, err := svc.CopyRulesFromTeam(ctx, testAuthzUserID, testAuthzOrgID, CopyOrganizationFreshnessRulesInput{
			SourceTeamID: sharedTeam.ID,
		})
		require.NoError(t, err)
		require.Len(t, copied, 2)
		event := events.only(t)
		assert.Equal(t, models.AuditOpOrganizationSettingsUpdated, event.Operation)
		assert.Equal(t, teamSettingsActionCopy, event.Metadata["action"])
		assert.Equal(t, sharedTeam.ID, event.Metadata["source_team_id"])
		assert.Equal(t, "Platform", event.Metadata["source_team_name"])
		assert.Equal(t, "source_team", event.Metadata["whole_team_target"])
		assert.Equal(t, 2, event.Metadata["copied_count"])
		assert.Equal(t, []string{"org-rule-1", "org-rule-2"}, event.Metadata["copied_rule_ids"])
	})

	t.Run("all_teams clears team_id only on whole-team rules, keeping project rules targeted", func(t *testing.T) {
		svc, repo, teamRules, teams, events := newOrganizationFreshnessCopyHarness(t, models.OrganizationRoleOwner)
		teams.EXPECT().GetByID(mock.Anything, sharedTeam.ID).Return(sharedTeam, nil)
		teamRules.EXPECT().ListByTeam(mock.Anything, sharedTeam.ID, false).
			Return([]*models.FreshnessRule{projectRule, wholeTeamRule}, nil)
		repo.EXPECT().CreateRules(mock.Anything, testAuthzOrgID, mock.Anything).RunAndReturn(
			func(_ context.Context, _ string, rules []*models.OrganizationFreshnessRule) error {
				require.Len(t, rules, 2)
				assert.Equal(t, strPtr(sharedTeam.ID), rules[0].TeamID)
				assert.Equal(t, &projectA, rules[0].ProjectID)
				assert.Nil(t, rules[1].TeamID)
				assert.Nil(t, rules[1].ProjectID)
				rules[0].ID, rules[1].ID = "org-rule-1", "org-rule-2"
				return nil
			})

		copied, err := svc.CopyRulesFromTeam(ctx, testAuthzUserID, testAuthzOrgID, CopyOrganizationFreshnessRulesInput{
			SourceTeamID:    sharedTeam.ID,
			WholeTeamTarget: models.FreshnessRuleCopyWholeTeamTargetAllTeams,
		})
		require.NoError(t, err)
		require.Len(t, copied, 2)
		assert.Equal(t, "all_teams", events.only(t).Metadata["whole_team_target"])
	})

	t.Run("rule_ids subset deduplicates and copies only selected rules", func(t *testing.T) {
		svc, repo, teamRules, teams, _ := newOrganizationFreshnessCopyHarness(t, models.OrganizationRoleAdmin)
		teams.EXPECT().GetByID(mock.Anything, sharedTeam.ID).Return(sharedTeam, nil)
		teamRules.EXPECT().ListByTeam(mock.Anything, sharedTeam.ID, false).
			Return([]*models.FreshnessRule{projectRule, wholeTeamRule}, nil)
		repo.EXPECT().CreateRules(mock.Anything, testAuthzOrgID, mock.Anything).RunAndReturn(
			func(_ context.Context, _ string, rules []*models.OrganizationFreshnessRule) error {
				require.Len(t, rules, 1)
				assert.Equal(t, &projectA, rules[0].ProjectID)
				rules[0].ID = "org-rule-only"
				return nil
			})

		copied, err := svc.CopyRulesFromTeam(ctx, testAuthzUserID, testAuthzOrgID, CopyOrganizationFreshnessRulesInput{
			SourceTeamID: sharedTeam.ID,
			RuleIDs:      []string{projectRule.ID, projectRule.ID},
		})
		require.NoError(t, err)
		require.Len(t, copied, 1)
	})

	t.Run("errors: member forbidden, private workspace, foreign org, empty team, unknown rule, bad target", func(t *testing.T) {
		memberSvc, _, _, _, events := newOrganizationFreshnessCopyHarness(t, models.OrganizationRoleMember)
		_, err := memberSvc.CopyRulesFromTeam(ctx, testAuthzUserID, testAuthzOrgID, CopyOrganizationFreshnessRulesInput{
			SourceTeamID: sharedTeam.ID,
		})
		require.ErrorIs(t, err, ErrPermissionDenied)
		assert.Empty(t, events.got)

		svc, _, teamRules, teams, events := newOrganizationFreshnessCopyHarness(t, models.OrganizationRoleAdmin)
		teams.EXPECT().GetByID(mock.Anything, "private-1").Return(&models.Team{
			ID: "private-1", OrganizationID: testAuthzOrgID, IsPersonal: true,
		}, nil)
		_, err = svc.CopyRulesFromTeam(ctx, testAuthzUserID, testAuthzOrgID, CopyOrganizationFreshnessRulesInput{
			SourceTeamID: "private-1",
		})
		require.ErrorIs(t, err, ErrOrganizationCopySourceTeamNotFound)

		teams.EXPECT().GetByID(mock.Anything, "foreign-1").Return(&models.Team{
			ID: "foreign-1", OrganizationID: "other-org", IsPersonal: false,
		}, nil)
		_, err = svc.CopyRulesFromTeam(ctx, testAuthzUserID, testAuthzOrgID, CopyOrganizationFreshnessRulesInput{
			SourceTeamID: "foreign-1",
		})
		require.ErrorIs(t, err, ErrOrganizationCopySourceTeamNotFound)

		teams.EXPECT().GetByID(mock.Anything, sharedTeam.ID).Return(sharedTeam, nil).Times(3)
		_, err = svc.CopyRulesFromTeam(ctx, testAuthzUserID, testAuthzOrgID, CopyOrganizationFreshnessRulesInput{
			SourceTeamID:    sharedTeam.ID,
			WholeTeamTarget: "everyone",
		})
		require.ErrorIs(t, err, ErrInvalidFreshnessRule)

		teamRules.EXPECT().ListByTeam(mock.Anything, sharedTeam.ID, false).Return(nil, nil).Once()
		var missing *SourceTeamSettingNotFoundError
		_, err = svc.CopyRulesFromTeam(ctx, testAuthzUserID, testAuthzOrgID, CopyOrganizationFreshnessRulesInput{
			SourceTeamID: sharedTeam.ID,
		})
		require.ErrorAs(t, err, &missing)

		teamRules.EXPECT().ListByTeam(mock.Anything, sharedTeam.ID, false).
			Return([]*models.FreshnessRule{projectRule}, nil).Once()
		_, err = svc.CopyRulesFromTeam(ctx, testAuthzUserID, testAuthzOrgID, CopyOrganizationFreshnessRulesInput{
			SourceTeamID: sharedTeam.ID,
			RuleIDs:      []string{"missing-rule-id"},
		})
		require.ErrorIs(t, err, repositories.ErrFreshnessRuleNotFound)
		assert.Empty(t, events.got)
	})
}
