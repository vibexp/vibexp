//go:build integration

package postgres

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/vibexp/vibexp/internal/models"
	"github.com/vibexp/vibexp/internal/repositories"
)

func TestIntegrationOrganizationFreshness_Settings(t *testing.T) {
	resetFreshnessTables(t)
	ctx := context.Background()
	repo := NewOrganizationFreshnessRepository(integrationDB)
	organizationID, otherID := newTestOrganization(t), newTestOrganization(t)

	stored, err := repo.GetSettings(ctx, organizationID)
	require.NoError(t, err)
	assert.Nil(t, stored)
	for _, values := range []models.FreshnessSettingsValues{
		{IntervalSeconds: 7200, ReversibilityEnabled: true}, {IntervalSeconds: 3600},
	} {
		require.NoError(t, repo.SaveSettings(ctx, organizationID, values))
		stored, err = repo.GetSettings(ctx, organizationID)
		require.NoError(t, err)
		assert.Equal(t, &values, stored)
	}
	stored, err = repo.GetSettings(ctx, otherID)
	require.NoError(t, err)
	assert.Nil(t, stored, "another organization has none")

	require.ErrorContains(t, repo.SaveSettings(ctx, organizationID, models.FreshnessSettingsValues{IntervalSeconds: 3599}),
		"organization_freshness_settings_interval_floor")
	require.NoError(t, repo.DeleteSettings(ctx, organizationID))
	require.NoError(t, repo.DeleteSettings(ctx, organizationID), "nothing to remove")
	stored, err = repo.GetSettings(ctx, organizationID)
	require.NoError(t, err)
	assert.Nil(t, stored)
}

func TestIntegrationOrganizationFreshness_Rules(t *testing.T) {
	resetFreshnessTables(t)
	ctx := context.Background()
	repo := NewOrganizationFreshnessRepository(integrationDB)
	organizationID, otherID := newTestOrganization(t), newTestOrganization(t)

	rules, err := repo.ListRules(ctx, organizationID)
	require.NoError(t, err)
	assert.NotNil(t, rules)
	assert.Empty(t, rules)

	first, second := addOrganizationRule(t, organizationID), addOrganizationRule(t, organizationID)
	assert.NotEmpty(t, first.ID)
	assert.NotNil(t, first.Mediums, "no mediums are stored as the empty list")
	second.Mediums, second.Enabled = []string{"web"}, false
	_, err = repo.UpdateRule(ctx, second)
	require.NoError(t, err)
	rules, err = repo.ListRules(ctx, organizationID)
	require.NoError(t, err)
	assert.Equal(t, []*models.OrganizationFreshnessRule{first, second}, rules, "oldest first")

	// Another organization's rule cannot be told apart from a missing one.
	foreign := *first
	foreign.OrganizationID = otherID
	_, err = repo.UpdateRule(ctx, &foreign)
	require.ErrorIs(t, err, repositories.ErrFreshnessRuleNotFound)
	_, err = repo.DeleteRule(ctx, otherID, first.ID)
	require.ErrorIs(t, err, repositories.ErrFreshnessRuleNotFound)

	deleted, err := repo.DeleteRule(ctx, organizationID, first.ID)
	require.NoError(t, err)
	assert.Equal(t, first, deleted)
	rules, err = repo.ListRules(ctx, organizationID)
	require.NoError(t, err)
	assert.Equal(t, []*models.OrganizationFreshnessRule{second}, rules)

	missing := &models.OrganizationFreshnessRule{
		OrganizationID: uuid.NewString(), ResourceTypes: []string{"prompt"}, ThresholdDays: 1,
	}
	require.ErrorIs(t, repo.CreateRule(ctx, missing), repositories.ErrOrganizationNotFound)
}

// staleRules evaluates the team and returns the rules that mark the prompt, nil
// when it is fresh.
func staleRules(t *testing.T, teamID, promptID string) []string {
	t.Helper()
	require.NoError(t, newIntegrationEvaluator().Evaluate(context.Background(), teamID))
	return markedBy(t, promptID)
}

func markedBy(t *testing.T, promptID string) []string {
	t.Helper()
	row, err := NewResourceFreshnessRepository(integrationDB).GetByResource(context.Background(), "prompt", promptID)
	require.NoError(t, err)
	if row == nil {
		return nil
	}
	return row.MatchedRuleIDs
}

func insertOldPrompt(t *testing.T, teamID string) string {
	t.Helper()
	var userID string
	require.NoError(t, integrationDB.QueryRow(`SELECT owner_id FROM teams WHERE id = $1`, teamID).Scan(&userID))
	projectID := insertTestProject(t, userID, teamID)
	promptID := insertTestPrompt(t, userID, teamID, projectID, "old", "body", "published")
	touchResource(t, "prompts", promptID, "", daysAgo(120), nil)
	return promptID
}

// What the rules of the two tiers do to a team's content, a private workspace
// included.
func TestIntegrationOrganizationFreshness_RulesReachTheTeams(t *testing.T) {
	for name, personal := range map[string]bool{"team": false, "private workspace": true} {
		t.Run(name, func(t *testing.T) {
			resetFreshnessTables(t)
			ctx := context.Background()
			organizationID := newTestOrganization(t)
			teamID := insertOrganizationTeam(t, organizationID, personal)
			allowFreshnessOverrides(t, organizationID, true)
			promptID := insertOldPrompt(t, teamID)
			teamRules := NewFreshnessRuleRepository(integrationDB)

			assert.Nil(t, staleRules(t, teamID, promptID), "no rules at all")
			inherited := addOrganizationRule(t, organizationID)
			assert.Equal(t, []string{inherited.ID}, staleRules(t, teamID, promptID))

			own := addTeamRule(t, teamID, true)
			assert.Equal(t, []string{own.ID}, staleRules(t, teamID, promptID), "replaces the inherited rule")
			own.Enabled = false
			require.NoError(t, teamRules.Update(ctx, own))
			assert.Nil(t, staleRules(t, teamID, promptID), "one disabled rule means no rules")

			allowFreshnessOverrides(t, organizationID, false)
			assert.Equal(t, []string{inherited.ID}, staleRules(t, teamID, promptID), "the team's rule does not count")
			allowFreshnessOverrides(t, organizationID, true)
			_, err := teamRules.Delete(ctx, teamID, own.ID)
			require.NoError(t, err)
			assert.Equal(t, []string{inherited.ID}, staleRules(t, teamID, promptID), "the last own rule is gone")
		})
	}
}

// Reversal on access uses the inherited toggle and the inherited rule's mediums.
func TestIntegrationOrganizationFreshness_ReversalUsesTheInheritedSettings(t *testing.T) {
	resetFreshnessTables(t)
	ctx := context.Background()
	repo := NewOrganizationFreshnessRepository(integrationDB)
	organizationID := newTestOrganization(t)
	teamID := insertOrganizationTeam(t, organizationID, false)
	promptID := insertOldPrompt(t, teamID)
	rule := addOrganizationRule(t, organizationID)
	rule.Mediums = []string{"web"}
	_, err := repo.UpdateRule(ctx, rule)
	require.NoError(t, err)
	require.NoError(t, repo.SaveSettings(ctx, organizationID, models.FreshnessSettingsValues{IntervalSeconds: 3600}))
	require.NotNil(t, staleRules(t, teamID, promptID))

	require.NoError(t, clearAccess(t, teamID, promptID, "web"))
	assert.NotNil(t, markedBy(t, promptID), "the organization turned reversal off")
	require.NoError(t, repo.DeleteSettings(ctx, organizationID))
	require.NoError(t, clearAccess(t, teamID, promptID, "mcp"))
	assert.NotNil(t, markedBy(t, promptID), "the rule does not watch this medium")
	require.NoError(t, clearAccess(t, teamID, promptID, "web"))
	assert.Nil(t, markedBy(t, promptID))
}

// Deleting a rule reaches every team at once, and only the marks of that rule.
func TestIntegrationOrganizationFreshness_DeleteRuleClearsItsMarks(t *testing.T) {
	resetFreshnessTables(t)
	ctx := context.Background()
	organizationID := newTestOrganization(t)
	rule, other := addOrganizationRule(t, organizationID), addOrganizationRule(t, organizationID)
	prompts := map[string]string{}
	for range 2 {
		teamID := insertOrganizationTeam(t, organizationID, false)
		prompts[teamID] = insertOldPrompt(t, teamID)
		assert.ElementsMatch(t, []string{rule.ID, other.ID}, staleRules(t, teamID, prompts[teamID]))
	}
	repo := NewOrganizationFreshnessRepository(integrationDB)
	_, err := repo.DeleteRule(ctx, organizationID, rule.ID)
	require.NoError(t, err)
	for _, promptID := range prompts {
		assert.Equal(t, []string{other.ID}, markedBy(t, promptID))
	}
	_, err = repo.DeleteRule(ctx, organizationID, other.ID)
	require.NoError(t, err)
	for teamID, promptID := range prompts {
		assert.Nil(t, markedBy(t, promptID))
		assert.Nil(t, freshnessSchedule(t, teamID), "nothing left to evaluate")
	}
}

// A team that is being deleted holds back a change of its organization, and does
// not fail it: neither by its schedule nor by a deadlock with its cascade.
func TestIntegrationOrganizationFreshness_WriteDuringTeamDelete(t *testing.T) {
	ctx := context.Background()
	repo := NewOrganizationFreshnessRepository(integrationDB)
	for name, change := range map[string]func(organizationID, ruleID string) error{
		"create rule": func(organizationID, _ string) error {
			return repo.CreateRule(ctx, &models.OrganizationFreshnessRule{
				OrganizationID: organizationID, ResourceTypes: []string{"prompt"}, ThresholdDays: 1,
			})
		},
		"delete rule": func(organizationID, ruleID string) error {
			_, err := repo.DeleteRule(ctx, organizationID, ruleID)
			return err
		},
		"override policy": func(organizationID, _ string) error {
			_, err := NewOrganizationRepository(integrationDB).ReplaceTeamOverridePolicy(ctx, organizationID,
				models.TeamOverridePolicy{models.OrganizationSettingGroupFreshness: false})
			return err
		},
	} {
		t.Run(name, func(t *testing.T) {
			resetFreshnessTables(t)
			organizationID := newTestOrganization(t)
			if name == "override policy" {
				seedTeamOverridePolicy(t, organizationID,
					models.TeamOverridePolicy{models.OrganizationSettingGroupFreshness: true})
			}
			leaving, staying := insertOrganizationTeam(t, organizationID, false), insertOrganizationTeam(t, organizationID, false)
			rule := addOrganizationRule(t, organizationID)
			require.NotNil(t, staleRules(t, leaving, insertOldPrompt(t, leaving)))
			mustExec(t, `DELETE FROM schedules WHERE team_id = $1`, leaving) // so that a sync inserts it

			tx, err := integrationDB.BeginTx(ctx, nil)
			require.NoError(t, err)
			defer func() { _ = tx.Rollback() }()
			_, err = tx.ExecContext(ctx, `SELECT 1 FROM teams WHERE id = $1 FOR UPDATE`, leaving)
			require.NoError(t, err)
			done := make(chan error, 1)
			go func() { done <- change(organizationID, rule.ID) }()
			require.Eventually(t, func() bool {
				var waiting bool
				err := integrationDB.QueryRow(`SELECT EXISTS (SELECT 1 FROM pg_stat_activity
					WHERE datname = current_database() AND wait_event_type = 'Lock')`).Scan(&waiting)
				return err == nil && waiting
			}, 5*time.Second, 10*time.Millisecond, "the change waits for the deletion")
			_, err = tx.ExecContext(ctx, `DELETE FROM teams WHERE id = $1`, leaving)
			require.NoError(t, err)
			require.NoError(t, tx.Commit())

			require.NoError(t, <-done)
			assert.Nil(t, freshnessSchedule(t, leaving))
			assert.Equal(t, name != "delete rule", freshnessSchedule(t, staying) != nil)
		})
	}
}

// The migration that adds the two tables and the one before it. Update both
// when it is renumbered.
const (
	migrationOrganizationFreshness         = 30
	migrationOrganizationFreshnessPrevious = 29
)

func TestMigration_OrganizationFreshnessRoundTrip(t *testing.T) {
	db, cleanup := newScratchMigrationDB(t)
	defer cleanup()
	m := newMigrator(t, db)
	for _, step := range []struct {
		version uint
		exists  bool
	}{
		{migrationOrganizationFreshness, true},
		{migrationOrganizationFreshnessPrevious, false},
		{migrationOrganizationFreshness, true},
	} {
		require.NoError(t, m.Migrate(step.version))
		assert.Equal(t, step.exists, tableExists(t, db, "organization_freshness_settings"))
		assert.Equal(t, step.exists, tableExists(t, db, "organization_freshness_rules"))
	}
}
