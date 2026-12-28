//go:build integration

package postgres

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/vibexp/vibexp/internal/models"
	"github.com/vibexp/vibexp/internal/repositories"
	"github.com/vibexp/vibexp/internal/services"
)

const (
	migrationOrganizationFreshnessTargets         = 33
	migrationOrganizationFreshnessTargetsPrevious = 32
)

// AC6: The migration works up, down and up again.
func TestMigration_OrganizationFreshnessRuleTargetsRoundTrip(t *testing.T) {
	db, cleanup := newScratchMigrationDB(t)
	defer cleanup()
	m := newMigrator(t, db)
	for _, step := range []struct {
		version uint
		exists  bool
	}{
		{migrationOrganizationFreshnessTargets, true},
		{migrationOrganizationFreshnessTargetsPrevious, false},
		{migrationOrganizationFreshnessTargets, true},
	} {
		require.NoError(t, m.Migrate(step.version))
		assert.Equal(t, step.exists, columnExists(t, db, "organization_freshness_rules", "team_id"))
		assert.Equal(t, step.exists, columnExists(t, db, "organization_freshness_rules", "project_id"))
	}
}

func insertOldPromptInProject(t *testing.T, teamID, projectID, name string) string {
	t.Helper()
	var userID string
	require.NoError(t, integrationDB.QueryRow(`SELECT owner_id FROM teams WHERE id = $1`, teamID).Scan(&userID))
	promptID := insertTestPrompt(t, userID, teamID, projectID, name, "body", "published")
	touchResource(t, "prompts", promptID, "", daysAgo(120), nil)
	return promptID
}

func insertTeamProject(t *testing.T, teamID string) string {
	t.Helper()
	var userID string
	require.NoError(t, integrationDB.QueryRow(`SELECT owner_id FROM teams WHERE id = $1`, teamID).Scan(&userID))
	return insertTestProject(t, userID, teamID)
}

// AC1 & AC2: Targeted rules mark nothing stale outside their target; untargeted
// rules behave identically to before.
func TestIntegrationOrganizationFreshnessTargets_EvaluatorScoping(t *testing.T) {
	resetFreshnessTables(t)
	ctx := context.Background()
	repo := NewOrganizationFreshnessRepository(integrationDB)
	orgID := newTestOrganization(t)

	teamA := insertOrganizationTeam(t, orgID, false)
	teamB := insertOrganizationTeam(t, orgID, false)
	projA1 := insertTeamProject(t, teamA)
	projA2 := insertTeamProject(t, teamA)
	projB1 := insertTeamProject(t, teamB)

	promptA1 := insertOldPromptInProject(t, teamA, projA1, "a1-old")
	promptA2 := insertOldPromptInProject(t, teamA, projA2, "a2-old")
	promptB1 := insertOldPromptInProject(t, teamB, projB1, "b1-old")

	// Project-targeted rule on Team A / Project A1 marks ONLY promptA1.
	projRule := &models.OrganizationFreshnessRule{
		OrganizationID: orgID, TeamID: &teamA, ProjectID: &projA1,
		ResourceTypes: []string{"prompt"}, ThresholdDays: 30, Enabled: true,
	}
	require.NoError(t, repo.CreateRule(ctx, projRule))
	require.NotNil(t, projRule.TeamName)
	require.NotNil(t, projRule.ProjectName)

	assert.Equal(t, []string{projRule.ID}, staleRules(t, teamA, promptA1))
	assert.Nil(t, markedBy(t, promptA2), "other project in same team must not be marked")
	assert.Nil(t, staleRules(t, teamB, promptB1), "other team must not be marked")
	assert.NotNil(t, freshnessSchedule(t, teamA), "targeted team gets a schedule")
	assert.Nil(t, freshnessSchedule(t, teamB), "untargeted team needs no schedule")

	// Team-targeted rule on Team A marks both projects of Team A, nothing in Team B.
	teamRule := &models.OrganizationFreshnessRule{
		OrganizationID: orgID, TeamID: &teamA,
		ResourceTypes: []string{"prompt"}, ThresholdDays: 30, Enabled: true,
	}
	require.NoError(t, repo.CreateRule(ctx, teamRule))
	assert.ElementsMatch(t, []string{projRule.ID, teamRule.ID}, staleRules(t, teamA, promptA1))
	assert.Equal(t, []string{teamRule.ID}, markedBy(t, promptA2))
	assert.Nil(t, staleRules(t, teamB, promptB1))

	// Untargeted rule marks every project of every team (AC2).
	allRule := addOrganizationRule(t, orgID)
	assert.ElementsMatch(t, []string{projRule.ID, teamRule.ID, allRule.ID}, staleRules(t, teamA, promptA1))
	assert.ElementsMatch(t, []string{teamRule.ID, allRule.ID}, markedBy(t, promptA2))
	assert.Equal(t, []string{allRule.ID}, staleRules(t, teamB, promptB1))

	// ListRules returns target names for targeted rules and nil for untargeted ones.
	listed, err := repo.ListRules(ctx, orgID)
	require.NoError(t, err)
	require.Len(t, listed, 3)
	assert.Equal(t, projRule.TeamName, listed[0].TeamName)
	assert.Equal(t, projRule.ProjectName, listed[0].ProjectName)
	assert.Equal(t, teamRule.TeamName, listed[1].TeamName)
	assert.Nil(t, listed[1].ProjectName)
	assert.Nil(t, listed[2].TeamName)
	assert.Nil(t, listed[2].ProjectName)
}

// AC3: Deleting the project or team deletes the rule; moving the team to
// another organization deletes the rule and clears its freshness marks.
func TestIntegrationOrganizationFreshnessTargets_CascadesAndTeamMove(t *testing.T) {
	t.Run("deleting project and deleting team cascade rules", func(t *testing.T) {
		resetFreshnessTables(t)
		ctx := context.Background()
		repo := NewOrganizationFreshnessRepository(integrationDB)
		orgID := newTestOrganization(t)
		teamID := insertOrganizationTeam(t, orgID, false)
		projID := insertTeamProject(t, teamID)

		projRule := &models.OrganizationFreshnessRule{
			OrganizationID: orgID, TeamID: &teamID, ProjectID: &projID,
			ResourceTypes: []string{"prompt"}, ThresholdDays: 30, Enabled: true,
		}
		teamRule := &models.OrganizationFreshnessRule{
			OrganizationID: orgID, TeamID: &teamID,
			ResourceTypes: []string{"prompt"}, ThresholdDays: 30, Enabled: true,
		}
		allRule := addOrganizationRule(t, orgID)
		require.NoError(t, repo.CreateRule(ctx, projRule))
		require.NoError(t, repo.CreateRule(ctx, teamRule))

		mustExec(t, `DELETE FROM projects WHERE id = $1`, projID)
		rules, err := repo.ListRules(ctx, orgID)
		require.NoError(t, err)
		require.Len(t, rules, 2)
		assert.Equal(t, []string{allRule.ID, teamRule.ID}, []string{rules[0].ID, rules[1].ID})

		mustExec(t, `DELETE FROM teams WHERE id = $1`, teamID)
		rules, err = repo.ListRules(ctx, orgID)
		require.NoError(t, err)
		require.Len(t, rules, 1)
		assert.Equal(t, allRule.ID, rules[0].ID)
	})

	t.Run("moving team to another org deletes targeted rules and strips marks", func(t *testing.T) {
		resetFreshnessTables(t)
		f := newTeamMoveFixture(t)
		ctx := context.Background()
		repo := NewOrganizationFreshnessRepository(integrationDB)

		promptID := insertOldPromptInProject(t, f.team, f.project, "moved-old")
		projRule := &models.OrganizationFreshnessRule{
			OrganizationID: f.from, TeamID: &f.team, ProjectID: &f.project,
			ResourceTypes: []string{"prompt"}, ThresholdDays: 30, Enabled: true,
		}
		teamRule := &models.OrganizationFreshnessRule{
			OrganizationID: f.from, TeamID: &f.team,
			ResourceTypes: []string{"prompt"}, ThresholdDays: 30, Enabled: true,
		}
		allRule := addOrganizationRule(t, f.from)
		require.NoError(t, repo.CreateRule(ctx, projRule))
		require.NoError(t, repo.CreateRule(ctx, teamRule))

		assert.ElementsMatch(t, []string{projRule.ID, teamRule.ID, allRule.ID}, staleRules(t, f.team, promptID))

		// Dry run keeps rules intact.
		dryReq := f.request()
		dryReq.DryRun = true
		_, err := f.moveWith(dryReq)
		require.NoError(t, err)
		rules, err := repo.ListRules(ctx, f.from)
		require.NoError(t, err)
		assert.Len(t, rules, 3)

		// Real move deletes both targeted rules, leaves untargeted rule in source org,
		// and strips the deleted rules' IDs from resource_freshness.
		_, err = f.moveWith(f.request())
		require.NoError(t, err)
		rules, err = repo.ListRules(ctx, f.from)
		require.NoError(t, err)
		require.Len(t, rules, 1)
		assert.Equal(t, allRule.ID, rules[0].ID)
		assert.Equal(t, []string{allRule.ID}, markedBy(t, promptID))
	})
}

// AC4: Copied project and whole-team rules give the same freshness result for
// that team once switched as the originals did.
func TestIntegrationOrganizationFreshnessTargets_CopyMatchesOriginalEvaluation(t *testing.T) {
	resetFreshnessTables(t)
	ctx := context.Background()
	orgID := newTestOrganization(t)
	adminID := createOrgTestUser(t, "freshness-copy-admin").ID
	mustExec(t, `INSERT INTO organization_members (organization_id, user_id, role) VALUES ($1, $2, 'admin')`,
		orgID, adminID)
	allowFreshnessOverrides(t, orgID, true)

	teamA := insertOrganizationTeam(t, orgID, false)
	teamB := insertOrganizationTeam(t, orgID, false)
	projA1 := insertTeamProject(t, teamA)
	projA2 := insertTeamProject(t, teamA)
	projB1 := insertTeamProject(t, teamB)

	promptA1 := insertOldPromptInProject(t, teamA, projA1, "copy-a1")
	promptA2 := insertOldPromptInProject(t, teamA, projA2, "copy-a2")
	promptB1 := insertOldPromptInProject(t, teamB, projB1, "copy-b1")

	teamRuleRepo := NewFreshnessRuleRepository(integrationDB)
	origProjRule := &models.FreshnessRule{
		TeamID: teamA, ProjectID: &projA1, ResourceTypes: []string{"prompt"}, ThresholdDays: 30, Enabled: true,
	}
	require.NoError(t, teamRuleRepo.Create(ctx, origProjRule))
	origWholeRule := &models.FreshnessRule{
		TeamID: teamA, ResourceTypes: []string{"prompt"}, ThresholdDays: 30, Enabled: true,
	}
	require.NoError(t, teamRuleRepo.Create(ctx, origWholeRule))

	// Evaluate before copy: promptA1 matches both team rules; promptA2 matches only whole-team rule; teamB is fresh.
	assert.ElementsMatch(t, []string{origProjRule.ID, origWholeRule.ID}, staleRules(t, teamA, promptA1))
	assert.Equal(t, []string{origWholeRule.ID}, markedBy(t, promptA2))
	assert.Nil(t, staleRules(t, teamB, promptB1))

	// Copy Team A's rules to the organization using default source_team target.
	orgRepo := NewOrganizationFreshnessRepository(integrationDB)
	orgSvc := services.NewOrganizationFreshnessService(
		orgRepo,
		NewTeamFreshnessSettingsRepository(integrationDB),
		teamRuleRepo,
		NewTeamRepository(integrationDB),
		services.NewOrganizationAuthorizationService(
			NewOrganizationRepository(integrationDB),
			nil,
		),
		nil,
	)
	copied, err := orgSvc.CopyRulesFromTeam(ctx, adminID, orgID, services.CopyOrganizationFreshnessRulesInput{
		SourceTeamID: teamA,
	})
	require.NoError(t, err)
	require.Len(t, copied, 2)

	// Switch off team overrides so the copied organization rules take effect.
	allowFreshnessOverrides(t, orgID, false)
	assert.ElementsMatch(t, []string{copied[0].ID, copied[1].ID}, staleRules(t, teamA, promptA1))
	assert.Equal(t, []string{copied[1].ID}, markedBy(t, promptA2))
	assert.Nil(t, staleRules(t, teamB, promptB1), "source_team copy must not affect Team B")
}

// AC5: A project of a private workspace or of another organization is refused
// as a target.
func TestIntegrationOrganizationFreshnessTargets_RefusesInvalidTargets(t *testing.T) {
	resetFreshnessTables(t)
	ctx := context.Background()
	repo := NewOrganizationFreshnessRepository(integrationDB)
	orgA := newTestOrganization(t)
	orgB := newTestOrganization(t)

	sharedA := insertOrganizationTeam(t, orgA, false)
	privateA := insertOrganizationTeam(t, orgA, true)
	sharedB := insertOrganizationTeam(t, orgB, false)
	projPrivateA := insertTeamProject(t, privateA)
	projSharedB := insertTeamProject(t, sharedB)

	// Private workspace team / project refused.
	err := repo.CreateRule(ctx, &models.OrganizationFreshnessRule{
		OrganizationID: orgA, TeamID: &privateA, ResourceTypes: []string{"prompt"}, ThresholdDays: 30, Enabled: true,
	})
	require.ErrorIs(t, err, repositories.ErrTeamNotFound)

	err = repo.CreateRule(ctx, &models.OrganizationFreshnessRule{
		OrganizationID: orgA, TeamID: &privateA, ProjectID: &projPrivateA,
		ResourceTypes: []string{"prompt"}, ThresholdDays: 30, Enabled: true,
	})
	require.ErrorIs(t, err, repositories.ErrTeamNotFound)

	// Foreign-organization team / project refused.
	err = repo.CreateRule(ctx, &models.OrganizationFreshnessRule{
		OrganizationID: orgA, TeamID: &sharedB, ProjectID: &projSharedB,
		ResourceTypes: []string{"prompt"}, ThresholdDays: 30, Enabled: true,
	})
	require.ErrorIs(t, err, repositories.ErrTeamNotFound)

	// Valid shared team paired with another team's project refused.
	err = repo.CreateRule(ctx, &models.OrganizationFreshnessRule{
		OrganizationID: orgA, TeamID: &sharedA, ProjectID: &projPrivateA,
		ResourceTypes: []string{"prompt"}, ThresholdDays: 30, Enabled: true,
	})
	require.ErrorIs(t, err, repositories.ErrFreshnessRuleTargetProjectNotFound)

	err = repo.CreateRule(ctx, &models.OrganizationFreshnessRule{
		OrganizationID: orgA, TeamID: &sharedA, ProjectID: &projSharedB,
		ResourceTypes: []string{"prompt"}, ThresholdDays: 30, Enabled: true,
	})
	require.ErrorIs(t, err, repositories.ErrFreshnessRuleTargetProjectNotFound)
}

func TestIntegrationOrganizationFreshnessTargets_UpdateRuleTargets(t *testing.T) {
	resetFreshnessTables(t)
	ctx := context.Background()
	repo := NewOrganizationFreshnessRepository(integrationDB)
	orgA := newTestOrganization(t)
	orgB := newTestOrganization(t)

	teamA := insertOrganizationTeam(t, orgA, false)
	teamB := insertOrganizationTeam(t, orgA, false)
	privateA := insertOrganizationTeam(t, orgA, true)
	foreignB := insertOrganizationTeam(t, orgB, false)
	projA1 := insertTeamProject(t, teamA)
	projA2 := insertTeamProject(t, teamA)
	projB1 := insertTeamProject(t, teamB)
	projForeign := insertTeamProject(t, foreignB)

	promptA1 := insertOldPromptInProject(t, teamA, projA1, "upd-a1")
	promptA2 := insertOldPromptInProject(t, teamA, projA2, "upd-a2")
	promptB1 := insertOldPromptInProject(t, teamB, projB1, "upd-b1")

	// Start untargeted: marks all three prompts.
	rule := addOrganizationRule(t, orgA)
	assert.Equal(t, []string{rule.ID}, staleRules(t, teamA, promptA1))
	assert.Equal(t, []string{rule.ID}, markedBy(t, promptA2))
	assert.Equal(t, []string{rule.ID}, staleRules(t, teamB, promptB1))

	// Narrow target to (teamA, projA1): returns TeamName/ProjectName and clears other marks on re-eval.
	rule.TeamID, rule.ProjectID = &teamA, &projA1
	previous, err := repo.UpdateRule(ctx, rule)
	require.NoError(t, err)
	assert.Nil(t, previous.TeamID)
	assert.Nil(t, previous.ProjectID)
	require.NotNil(t, rule.TeamName)
	require.NotNil(t, rule.ProjectName)
	assert.Equal(t, []string{rule.ID}, staleRules(t, teamA, promptA1))
	assert.Nil(t, markedBy(t, promptA2), "narrowing target must clear other project in Team A")
	assert.Nil(t, staleRules(t, teamB, promptB1), "narrowing target must clear Team B")

	// Clear target back to all teams: TeamName/ProjectName reset to nil and all teams evaluate it again.
	rule.TeamID, rule.ProjectID = nil, nil
	previous, err = repo.UpdateRule(ctx, rule)
	require.NoError(t, err)
	assert.Equal(t, &teamA, previous.TeamID)
	assert.Equal(t, &projA1, previous.ProjectID)
	assert.Nil(t, rule.TeamName)
	assert.Nil(t, rule.ProjectName)
	assert.Equal(t, []string{rule.ID}, staleRules(t, teamA, promptA1))
	assert.Equal(t, []string{rule.ID}, markedBy(t, promptA2))
	assert.Equal(t, []string{rule.ID}, staleRules(t, teamB, promptB1))

	// Invalid targets on UpdateRule are refused.
	for name, tt := range map[string]struct {
		teamID, projectID *string
		wantErr           error
	}{
		"private workspace":  {&privateA, nil, repositories.ErrTeamNotFound},
		"foreign org team":   {&foreignB, &projForeign, repositories.ErrTeamNotFound},
		"mismatched project": {&teamA, &projB1, repositories.ErrFreshnessRuleTargetProjectNotFound},
	} {
		t.Run(name, func(t *testing.T) {
			attempt := *rule
			attempt.TeamID, attempt.ProjectID = tt.teamID, tt.projectID
			_, updateErr := repo.UpdateRule(ctx, &attempt)
			require.ErrorIs(t, updateErr, tt.wantErr)
		})
	}
}
