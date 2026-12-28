//go:build integration

package postgres

import (
	"context"
	"fmt"
	"log/slog"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/vibexp/vibexp/internal/models"
	"github.com/vibexp/vibexp/internal/services"
)

// The schedules of the freshness job, for a team's own rules and for those it
// inherits from its organization (#768, #1761).

func newIntegrationResolver() *services.FreshnessResolver {
	return services.NewFreshnessResolver(
		NewTeamFreshnessSettingsRepository(integrationDB), NewFreshnessRuleRepository(integrationDB),
		NewOrganizationFreshnessRepository(integrationDB),
		services.NewTeamOverridePolicyService(
			NewOrganizationRepository(integrationDB), nil, nil, slog.New(slog.DiscardHandler)))
}

// insertOrganizationTeam adds a team to an organization, with an owner of its
// own; personal makes it that owner's private workspace.
func insertOrganizationTeam(t *testing.T, organizationID string, personal bool) string {
	t.Helper()
	userID, teamID := uuid.NewString(), uuid.NewString()
	mustExec(t, `INSERT INTO users (id, email, name) VALUES ($1, $2, 'Owner')`, userID, userID+"@integration.test")
	mustExec(t, `INSERT INTO organization_members (organization_id, user_id) VALUES ($1, $2)`, organizationID, userID)
	mustExec(t, `INSERT INTO teams (id, owner_id, name, slug, organization_id, is_personal)
		VALUES ($1, $2, 'Team', $3, $4, $5)`, teamID, userID, "team-"+teamID, organizationID, personal)
	t.Cleanup(func() {
		mustExec(t, `DELETE FROM teams WHERE id = $1`, teamID)
		mustExec(t, `DELETE FROM users WHERE id = $1`, userID)
	})
	return teamID
}

func mustExec(t *testing.T, query string, args ...any) {
	t.Helper()
	_, err := integrationDB.ExecContext(context.Background(), query, args...)
	require.NoError(t, err)
}

func allowFreshnessOverrides(t *testing.T, organizationID string, allowed bool) {
	t.Helper()
	if allowed {
		seedTeamOverridePolicy(t, organizationID, models.TeamOverridePolicy{models.OrganizationSettingGroupFreshness: true})
		return
	}
	_, err := NewOrganizationRepository(integrationDB).ReplaceTeamOverridePolicy(context.Background(), organizationID,
		models.TeamOverridePolicy{models.OrganizationSettingGroupFreshness: false})
	require.NoError(t, err)
}

func addTeamRule(t *testing.T, teamID string, enabled bool) *models.FreshnessRule {
	t.Helper()
	rule := &models.FreshnessRule{TeamID: teamID, ResourceTypes: []string{"prompt"}, ThresholdDays: 30, Enabled: enabled}
	require.NoError(t, NewFreshnessRuleRepository(integrationDB).Create(context.Background(), rule))
	return rule
}

func addOrganizationRule(t *testing.T, organizationID string) *models.OrganizationFreshnessRule {
	t.Helper()
	rule := &models.OrganizationFreshnessRule{
		OrganizationID: organizationID, ResourceTypes: []string{"prompt"}, ThresholdDays: 30, Enabled: true,
	}
	require.NoError(t, NewOrganizationFreshnessRepository(integrationDB).CreateRule(context.Background(), rule))
	return rule
}

// freshnessSchedule returns the team's schedule, or nil.
func freshnessSchedule(t *testing.T, teamID string) *models.Schedule {
	t.Helper()
	rows, err := integrationDB.QueryContext(context.Background(),
		`SELECT `+scheduleColumns+` FROM schedules WHERE team_id = $1 AND job_type = $2`,
		teamID, models.JobTypeFreshnessEvaluate)
	require.NoError(t, err)
	defer func() { assert.NoError(t, rows.Close()) }()
	if !rows.Next() {
		require.NoError(t, rows.Err())
		return nil
	}
	var s models.Schedule
	require.NoError(t, rows.Scan(scanScheduleDest(&s)...))
	return &s
}

// setNextRun moves the team's next run relative to the database clock.
func setNextRun(t *testing.T, teamID string, in time.Duration) {
	t.Helper()
	mustExec(t, `UPDATE schedules SET next_run_at = now() + make_interval(secs => $2) WHERE team_id = $1`,
		teamID, in.Seconds())
}

func syncAll(t *testing.T) (written, removed int64) {
	t.Helper()
	written, removed, err := NewFreshnessScheduleRepository(integrationDB).SyncAll(context.Background())
	require.NoError(t, err)
	return written, removed
}

// The SQL resolves the interval itself. It must agree with the resolver that
// everything else uses, for every combination of the tiers.
func TestIntegrationFreshnessSchedule_IntervalAgreesWithTheResolver(t *testing.T) {
	resetFreshnessTables(t)
	ctx := context.Background()
	for i := range 8 {
		allowed, teamRow, organizationRow := i&1 != 0, i&2 != 0, i&4 != 0
		t.Run(fmt.Sprintf("allowed=%v team=%v organization=%v", allowed, teamRow, organizationRow), func(t *testing.T) {
			organizationID := newTestOrganization(t)
			teamID := insertOrganizationTeam(t, organizationID, false)
			allowFreshnessOverrides(t, organizationID, allowed)
			if teamRow {
				require.NoError(t, NewTeamFreshnessSettingsRepository(integrationDB).Upsert(ctx,
					&models.TeamFreshnessSettings{TeamID: teamID, IntervalSeconds: 3601}))
			}
			if organizationRow {
				require.NoError(t, NewOrganizationFreshnessRepository(integrationDB).SaveSettings(ctx, organizationID,
					models.FreshnessSettingsValues{IntervalSeconds: 3602}))
			}
			addTeamRule(t, teamID, true)
			require.NoError(t, NewFreshnessScheduleRepository(integrationDB).SyncTeam(ctx, teamID))

			view, err := newIntegrationResolver().Settings(ctx, teamID)
			require.NoError(t, err)
			schedule := freshnessSchedule(t, teamID)
			require.NotNil(t, schedule)
			assert.Equal(t, view.Values.IntervalSeconds, schedule.IntervalSeconds)
		})
	}
}

func TestIntegrationFreshnessSchedule_WhoNeedsOne(t *testing.T) {
	resetFreshnessTables(t)
	ctx := context.Background()
	repo := NewFreshnessScheduleRepository(integrationDB)
	teamID := insertOrganizationTeam(t, newTestOrganization(t), false)

	require.NoError(t, repo.SyncTeam(ctx, teamID))
	assert.Nil(t, freshnessSchedule(t, teamID), "nothing to evaluate")

	// Only an evaluation run clears what a disabled rule marked. Overrides are
	// off here, so this is also a rule that has no effect.
	rule := addTeamRule(t, teamID, false)
	require.NoError(t, repo.SyncTeam(ctx, teamID))
	require.NotNil(t, freshnessSchedule(t, teamID), "a disabled rule")

	_, err := NewFreshnessRuleRepository(integrationDB).Delete(ctx, teamID, rule.ID)
	require.NoError(t, err)
	mustExec(t, `INSERT INTO projects (id, user_id, team_id, name, slug)
		SELECT $1, owner_id, id, 'P', 'p' FROM teams WHERE id = $2`, uuid.NewString(), teamID)
	mustExec(t, `INSERT INTO resource_freshness
			(team_id, project_id, resource_type, resource_id, status, matched_rule_ids, reason, since)
		SELECT team_id, id, 'prompt', gen_random_uuid(), 'stale', ARRAY[$2::uuid], 'rule_run', now()
		FROM projects WHERE team_id = $1`, teamID, rule.ID)
	require.NoError(t, repo.SyncTeam(ctx, teamID))
	require.NotNil(t, freshnessSchedule(t, teamID), "a resource is still marked")

	mustExec(t, `DELETE FROM resource_freshness WHERE team_id = $1`, teamID)
	require.NoError(t, repo.SyncTeam(ctx, teamID))
	assert.Nil(t, freshnessSchedule(t, teamID), "nothing left")
}

// An organization's change must not make all of its teams due at one moment.
func TestIntegrationFreshnessSchedule_OrganizationChangeSpreadsTheRuns(t *testing.T) {
	resetFreshnessTables(t)
	organizationID, otherID := newTestOrganization(t), newTestOrganization(t)
	teams := map[string]bool{}
	for i := range 4 {
		teams[insertOrganizationTeam(t, organizationID, i == 0)] = true // the first is a private workspace
	}
	outsider := insertOrganizationTeam(t, otherID, false)

	rule := addOrganizationRule(t, organizationID)
	assert.Nil(t, freshnessSchedule(t, outsider), "another organization's team")
	var first, last time.Time
	runs := map[int64]bool{}
	for teamID := range teams {
		schedule := freshnessSchedule(t, teamID)
		require.NotNil(t, schedule)
		assert.Equal(t, models.DefaultFreshnessIntervalSeconds, schedule.IntervalSeconds)
		runs[schedule.NextRunAt.Unix()] = true
		if first.IsZero() || schedule.NextRunAt.Before(first) {
			first = schedule.NextRunAt
		}
		if schedule.NextRunAt.After(last) {
			last = schedule.NextRunAt
		}
	}
	assert.Len(t, runs, len(teams), "no two teams share a start")
	assert.Equal(t, 30*time.Second, last.Sub(first))

	// A later change brings a far run forward and never moves a near one away.
	overdue, waiting := "", ""
	for teamID := range teams {
		if overdue == "" {
			overdue = teamID
			setNextRun(t, teamID, -time.Hour)
		} else {
			waiting = teamID
			setNextRun(t, teamID, 20*time.Hour)
		}
	}
	before := freshnessSchedule(t, overdue).NextRunAt
	rule.ThresholdDays = 60
	previous, err := NewOrganizationFreshnessRepository(integrationDB).UpdateRule(context.Background(), rule)
	require.NoError(t, err)
	assert.Equal(t, 30, previous.ThresholdDays)
	assert.Equal(t, 60, rule.ThresholdDays)
	assert.True(t, before.Equal(freshnessSchedule(t, overdue).NextRunAt))
	assert.WithinDuration(t, time.Now(), freshnessSchedule(t, waiting).NextRunAt, 5*time.Minute)

	written, removed := syncAll(t)
	assert.Zero(t, written)
	assert.Zero(t, removed)
}

// The runs of a large organization wrap after an hour instead of reaching days ahead.
func TestIntegrationFreshnessSchedule_SpreadStaysWithinAnHour(t *testing.T) {
	resetFreshnessTables(t)
	organizationID := newTestOrganization(t)
	owner := insertOrganizationTeam(t, organizationID, false)
	t.Cleanup(func() { mustExec(t, `DELETE FROM teams WHERE organization_id = $1`, organizationID) })
	mustExec(t, `INSERT INTO teams (owner_id, name, slug, organization_id)
		SELECT owner_id, 'Team ' || n, 'many-' || n, organization_id FROM teams, generate_series(1, 400) n WHERE id = $1`,
		owner)
	addOrganizationRule(t, organizationID)
	var count int
	var spread float64
	require.NoError(t, integrationDB.QueryRow(`
		SELECT count(*), extract(epoch FROM max(s.next_run_at) - min(s.next_run_at))
		FROM schedules s JOIN teams t ON t.id = s.team_id WHERE t.organization_id = $1`, organizationID).
		Scan(&count, &spread))
	assert.Equal(t, 401, count)
	assert.InDelta(t, 3590, spread, 0.001)
}

// The hourly sweep repairs what no write path reached, and nothing else.
func TestIntegrationFreshnessSchedule_SweepRepairsOnlyWhatIsWrong(t *testing.T) {
	resetFreshnessTables(t)
	ctx := context.Background()
	organizationID, emptyID, otherID := newTestOrganization(t), newTestOrganization(t), newTestOrganization(t)
	healthy, moved, leaving :=
		insertOrganizationTeam(t, organizationID, false), insertOrganizationTeam(t, organizationID, false),
		insertOrganizationTeam(t, organizationID, false)
	addOrganizationRule(t, organizationID)
	addOrganizationRule(t, otherID)
	require.NoError(t, NewOrganizationFreshnessRepository(integrationDB).SaveSettings(ctx, otherID,
		models.FreshnessSettingsValues{IntervalSeconds: 7200}))
	require.NoError(t, NewScheduleRepository(integrationDB).MarkRun(ctx, freshnessSchedule(t, healthy).ID))
	before := freshnessSchedule(t, healthy)

	created := insertOrganizationTeam(t, organizationID, true)
	mustExec(t, `INSERT INTO schedules (team_id, job_type, interval_seconds, next_run_at)
		VALUES ($1, 'some_other_job', 3600, now())`, created)
	moveTeam(t, moved, otherID)
	moveTeam(t, leaving, emptyID)

	written, removed := syncAll(t)
	assert.Equal(t, int64(2), written)
	assert.Equal(t, int64(1), removed)
	assert.Equal(t, before, freshnessSchedule(t, healthy), "a healthy team is not made due again (#767)")
	require.NotNil(t, freshnessSchedule(t, created), "a new team; another job's schedule does not count")
	assert.Equal(t, 7200, freshnessSchedule(t, moved).IntervalSeconds, "the interval of its new organization")
	assert.Nil(t, freshnessSchedule(t, leaving), "its new organization has no rules")
	assert.Equal(t, 1, countRows(t, integrationDB.DB,
		`SELECT count(*) FROM schedules WHERE team_id = $1 AND job_type = 'some_other_job'`, created))

	written, removed = syncAll(t)
	assert.Zero(t, written)
	assert.Zero(t, removed)
}

func moveTeam(t *testing.T, teamID, organizationID string) {
	t.Helper()
	mustExec(t, `INSERT INTO organization_members (organization_id, user_id)
		SELECT $2, owner_id FROM teams WHERE id = $1`, teamID, organizationID)
	mustExec(t, `UPDATE teams SET organization_id = $2 WHERE id = $1`, teamID, organizationID)
}

func TestIntegrationFreshnessSchedule_FollowsTheOverridePolicy(t *testing.T) {
	resetFreshnessTables(t)
	ctx := context.Background()
	organizationID := newTestOrganization(t)
	teamID := insertOrganizationTeam(t, organizationID, false)
	seedTeamOverridePolicy(t, organizationID, models.TeamOverridePolicy{
		models.OrganizationSettingGroupFreshness: true,
		models.OrganizationSettingGroupSearch:    true,
	})
	require.NoError(t, NewTeamFreshnessSettingsRepository(integrationDB).Upsert(ctx,
		&models.TeamFreshnessSettings{TeamID: teamID, IntervalSeconds: 3600}))
	addOrganizationRule(t, organizationID)
	assert.Equal(t, 3600, freshnessSchedule(t, teamID).IntervalSeconds)

	setNextRun(t, teamID, 20*time.Hour)
	before := freshnessSchedule(t, teamID)
	_, err := NewOrganizationRepository(integrationDB).ReplaceTeamOverridePolicy(ctx, organizationID,
		models.TeamOverridePolicy{
			models.OrganizationSettingGroupFreshness: true, models.OrganizationSettingGroupSearch: false,
		})
	require.NoError(t, err)
	assert.Equal(t, before, freshnessSchedule(t, teamID), "another group does not matter")

	allowFreshnessOverrides(t, organizationID, false)
	after := freshnessSchedule(t, teamID)
	assert.Equal(t, models.DefaultFreshnessIntervalSeconds, after.IntervalSeconds, "the team's settings do not count now")
	assert.WithinDuration(t, time.Now(), after.NextRunAt, 5*time.Minute)
}
