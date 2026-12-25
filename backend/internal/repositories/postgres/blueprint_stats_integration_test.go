//go:build integration

package postgres

import (
	"context"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/vibexp/vibexp/internal/models"
)

// Blueprint statistics cover the caller's blueprints in one team, against two
// teams of one organization and a team of another.
func TestIntegrationBlueprintGetStats(t *testing.T) {
	resetIntegrationTables(t)
	ctx := context.Background()
	repo := NewBlueprintRepository(integrationDB)

	userID, colleagueID := insertTestUser(t), insertTestUser(t)
	addTeam := func(slug, organizationID string) string {
		t.Helper()
		id := uuid.NewString()
		_, err := integrationDB.Exec(
			`INSERT INTO teams (id, owner_id, name, slug, organization_id) VALUES ($1, $2, $3, $3, $4)`,
			id, colleagueID, slug, organizationID)
		require.NoError(t, err)
		for _, member := range []string{userID, colleagueID} {
			_, err = integrationDB.Exec(
				`INSERT INTO organization_members (organization_id, user_id, role) VALUES ($1, $2, 'member')
				ON CONFLICT DO NOTHING`, organizationID, member)
			require.NoError(t, err)
			_, err = integrationDB.Exec(
				`INSERT INTO team_members (team_id, user_id, role, organization_id) VALUES ($1, $2, 'member', $3)`,
				id, member, organizationID)
			require.NoError(t, err)
		}
		return id
	}
	home, otherOrg := defaultOrganizationID(t), newTestOrganization(t)
	first, second := addTeam("first", home), addTeam("second", home)
	elsewhere := addTeam("elsewhere", otherOrg)
	// Before newTestOrganization's cleanup: teams restrict deleting theirs.
	t.Cleanup(func() { resetIntegrationTables(t) })

	add := func(author, teamID, blueprintType, status string) {
		t.Helper()
		project, slug := uuid.NewString(), uuid.NewString()
		_, err := integrationDB.Exec(
			`INSERT INTO projects (id, user_id, team_id, name, slug) VALUES ($1, $2, $3, $4, $4)`,
			project, author, teamID, slug)
		require.NoError(t, err)
		_, err = integrationDB.Exec(
			`INSERT INTO blueprints (id, user_id, team_id, project_id, title, slug, content, type, status, path)
			VALUES ($1, $2, $3, $4, $5, $5, 'content', $6, $7, $8)`,
			uuid.NewString(), author, teamID, project, slug, blueprintType, status, slug+".md")
		require.NoError(t, err)
	}
	add(userID, first, "general", "active")
	add(userID, first, "cursor", "active")
	add(userID, second, "general", "expired")
	add(userID, elsewhere, "codex", "draft")
	add(colleagueID, first, "general", "active")

	stats := func(teamID string) *models.BlueprintStatsResponse {
		t.Helper()
		got, err := repo.GetStats(ctx, userID, teamID)
		require.NoError(t, err)
		return got
	}
	assert.Equal(t, &models.BlueprintStatsResponse{
		TotalProjects: 2, TotalBlueprints: 2, AddedThisWeek: 2,
		TotalByType: map[string]int{"general": 1, "cursor": 1}, TotalByStatus: map[string]int{"active": 2},
	}, stats(first))
	assert.Equal(t, &models.BlueprintStatsResponse{
		TotalProjects: 1, TotalBlueprints: 1, AddedThisWeek: 1,
		TotalByType: map[string]int{"general": 1}, TotalByStatus: map[string]int{"expired": 1},
	}, stats(second))
	assert.Equal(t, map[string]int{"draft": 1}, stats(elsewhere).TotalByStatus)

	_, err := integrationDB.Exec(`DELETE FROM team_members WHERE team_id = $1 AND user_id = $2`, first, userID)
	require.NoError(t, err)
	assert.Equal(t, &models.BlueprintStatsResponse{TotalByType: map[string]int{}, TotalByStatus: map[string]int{}},
		stats(first), "a former member of the team")
	assert.Equal(t, 1, stats(second).TotalBlueprints, "the teams the user is still in")
}
