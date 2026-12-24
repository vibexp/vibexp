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

// TestOrganizationMemberInsights_CoverOnlyTheOrganizationsTeams pins that every
// number an organization's administrators see leaves out other organizations and
// private workspaces (#1772). The admin insights fixture has every resource type
// in team A; team B is moved around.
func TestOrganizationMemberInsights_CoverOnlyTheOrganizationsTeams(t *testing.T) {
	ctx := context.Background()
	repo := NewOrganizationMemberInsightsRepository(integrationDB)
	f := seedAdminInsightsFixture(t)
	var home string
	require.NoError(t, integrationDB.QueryRowContext(ctx, `SELECT id FROM organizations WHERE is_default`).Scan(&home))
	other := uuid.NewString()
	mustExec(t, `INSERT INTO organizations (id, name, slug) VALUES ($1, 'Other', $2)`, other, "other-"+other[:8])
	t.Cleanup(func() {
		mustExec(t, `DELETE FROM teams WHERE organization_id = $1`, other)
		mustExec(t, `DELETE FROM organizations WHERE id = $1`, other)
	})

	insertAccessEvent(t, f.teamA, f.user, "prompt", f.edited, "web", insightsDay)
	insertAccessEvent(t, f.teamB, f.user, "prompt", f.edited, "cli", insightsDay)
	insertAccessEvent(t, f.teamA, f.teammate, "prompt", f.edited, "web", insightsDay)

	from, to := time.Date(2026, 3, 10, 0, 0, 0, 0, time.UTC), time.Date(2026, 3, 13, 0, 0, 0, 0, time.UTC)
	// seen is what one organization sees: resources and creations per team or
	// type, and accesses per source.
	seen := func(organizationID string) (perTeam, created, accessed map[string]int64) {
		perTeam, created, accessed = map[string]int64{}, map[string]int64{}, map[string]int64{}
		counts, err := repo.GetResourceCounts(ctx, organizationID, f.user)
		require.NoError(t, err)
		for _, c := range counts {
			perTeam[c.TeamID] += c.Count
			assert.Equal(t, c.TeamID == f.teamA, c.IsMember, "is_member")
		}
		series, err := repo.GetCreationSeries(ctx, organizationID, f.user, from, to, "day")
		require.NoError(t, err)
		for _, p := range series {
			created[p.Entity] += p.Count
		}
		points, err := repo.GetAccessBySourceSeries(ctx, organizationID, f.user, from, to, "day")
		require.NoError(t, err)
		for _, p := range points {
			accessed[p.Source] += p.Count
		}
		return perTeam, created, accessed
	}
	teamAOnly := map[string]int64{
		"prompt": 2, "artifact": 1, "blueprint": 1, "memory": 1, "agent": 1,
		"feed": 1, "feed_item": 1, "comment": 1, "attachment": 1,
	}
	assertTeamAOnly := func(t *testing.T) {
		t.Helper()
		perTeam, created, accessed := seen(home)
		assert.Equal(t, map[string]int64{f.teamA: 10}, perTeam)
		assert.Equal(t, teamAOnly, created)
		assert.Equal(t, map[string]int64{"web": 1}, accessed)
	}

	t.Run("a team the member left still counts", func(t *testing.T) {
		perTeam, created, accessed := seen(home)
		assert.Equal(t, map[string]int64{f.teamA: 10, f.teamB: 2}, perTeam)
		assert.EqualValues(t, 3, created["prompt"])
		assert.EqualValues(t, 2, created["memory"])
		assert.Equal(t, map[string]int64{"web": 1, "cli": 1}, accessed)
	})
	t.Run("a private workspace does not", func(t *testing.T) {
		mustExec(t, `UPDATE teams SET is_personal = true WHERE id = $1`, f.teamB)
		assertTeamAOnly(t)
		mustExec(t, `UPDATE teams SET is_personal = false WHERE id = $1`, f.teamB)
	})
	t.Run("another organization's team does not", func(t *testing.T) {
		mustExec(t, `DELETE FROM team_members WHERE team_id = $1`, f.teamB)
		mustExec(t, `UPDATE teams SET organization_id = $2 WHERE id = $1`, f.teamB, other)
		assertTeamAOnly(t)

		perTeam, created, accessed := seen(other)
		assert.Equal(t, map[string]int64{f.teamB: 2}, perTeam)
		assert.Equal(t, map[string]int64{"prompt": 1, "memory": 1}, created)
		assert.Equal(t, map[string]int64{"cli": 1}, accessed)
	})
}

func TestOrganizationMemberInsights_ListTeams(t *testing.T) {
	ctx := context.Background()
	repo := NewOrganizationMemberInsightsRepository(integrationDB)
	user := insertAdminListUser(t, "omt"+uuid.NewString()[:8], "user")
	team, workspace := insertTestTeam(t, user), insertTestTeam(t, user)
	mustExec(t, `UPDATE teams SET is_personal = true WHERE id = $1`, workspace)
	insertTestTeam(t, insertAdminListUser(t, "omt"+uuid.NewString()[:8], "stranger"))
	var home string
	require.NoError(t, integrationDB.QueryRowContext(ctx, `SELECT id FROM organizations WHERE is_default`).Scan(&home))

	got, err := repo.ListTeams(ctx, home, user)
	require.NoError(t, err)
	assert.Equal(t, []models.OrganizationMemberTeam{
		{ID: team, Name: "Team " + team[:8], Role: models.TeamMemberRoleOwner},
	}, got)

	got, err = repo.ListTeams(ctx, uuid.NewString(), user)
	require.NoError(t, err)
	assert.Empty(t, got)
}

// TestOrganizationMemberInsights_IsPendingSetup pins that it agrees with the
// pending_setup of the instance admin's user detail.
func TestOrganizationMemberInsights_IsPendingSetup(t *testing.T) {
	ctx := context.Background()
	repo, admin := NewOrganizationMemberInsightsRepository(integrationDB), NewAdminRepository(integrationDB)
	user := insertAdminListUser(t, "omp"+uuid.NewString()[:8], "user")
	check := func(want bool) {
		t.Helper()
		got, err := repo.IsPendingSetup(ctx, user)
		require.NoError(t, err)
		assert.Equal(t, want, got)
		detail, err := admin.GetUserDetail(ctx, user)
		require.NoError(t, err)
		assert.Equal(t, detail.SignIn.PendingSetup, got)
	}

	check(true)
	mustExec(t, `INSERT INTO user_credentials (user_id, password_hash) VALUES ($1, 'hash')`, user)
	check(false)
	mustExec(t, `DELETE FROM user_credentials WHERE user_id = $1`, user)
	mustExec(t, `INSERT INTO user_identities (user_id, provider, subject) VALUES ($1, 'google', 'sub-' || $2)`, user, user)
	check(false)
	mustExec(t, `DELETE FROM user_identities WHERE user_id = $1`, user)
	mustExec(t, `UPDATE users SET status = 'deleted' WHERE id = $1`, user)
	check(false)

	_, err := repo.IsPendingSetup(ctx, uuid.NewString())
	require.ErrorIs(t, err, repositories.ErrUserNotFound)
}
