//go:build integration

package postgres

import (
	"context"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/vibexp/vibexp/internal/models"
	"github.com/vibexp/vibexp/internal/repositories"
)

// Activities carry the organization of their team (#1774), against real
// Postgres and two organizations.
func TestIntegrationActivityOrganization(t *testing.T) {
	resetIntegrationTables(t)
	ctx := context.Background()
	repo := NewActivityRepository(integrationDB)

	userID, colleagueID := insertTestUser(t), insertTestUser(t)
	homeOrg, otherOrg := defaultOrganizationID(t), newTestOrganization(t)
	homeTeam := insertTestTeam(t, userID)
	otherTeam := uuid.NewString()
	_, err := integrationDB.Exec(
		`INSERT INTO teams (id, owner_id, name, slug, organization_id) VALUES ($1, $2, 'Other', 'other', $3)`,
		otherTeam, userID, otherOrg)
	require.NoError(t, err)
	// Before newTestOrganization's cleanup: teams restrict deleting theirs.
	t.Cleanup(func() { resetIntegrationTables(t) })

	record := func(owner, description string, teamID *string) string {
		t.Helper()
		id := uuid.NewString()
		require.NoError(t, repo.Create(ctx, &models.Activity{
			ID: id, UserID: owner, ActivityType: "prompt_created", EntityType: "prompt",
			Description: description, TeamID: teamID,
		}))
		return id
	}
	deletedTeam := uuid.NewString()
	record(userID, "home", &homeTeam)
	inOther := record(userID, "other", &otherTeam)
	record(userID, "no team", nil)
	record(userID, "team deleted meanwhile", &deletedTeam)
	record(colleagueID, "colleague", &homeTeam)

	list := func(orgID *string) []string {
		t.Helper()
		got, err := repo.List(ctx, repositories.ActivityFilters{UserID: &userID, OrganizationID: orgID, Limit: 10})
		require.NoError(t, err)
		descriptions := make([]string, 0, len(got.Activities))
		for _, a := range got.Activities {
			descriptions = append(descriptions, a.Description)
		}
		assert.Equal(t, len(descriptions), got.TotalCount, "the count uses the same filter")
		return descriptions
	}
	everything := []string{"home", "other", "no team", "team deleted meanwhile"}

	assert.Equal(t, []string{"home"}, list(&homeOrg))
	assert.Equal(t, []string{"other"}, list(&otherOrg))
	assert.ElementsMatch(t, everything, list(nil), "the user's own list is not narrowed")

	stats, err := repo.GetStats(ctx, userID, &homeOrg)
	require.NoError(t, err)
	assert.Equal(t, 1, stats.TotalActivities)
	assert.Equal(t, 1, stats.ActivitiesToday)
	assert.Equal(t, 1, stats.ActivitiesThisWeek)
	assert.Equal(t, []models.ActivityTypeCount{{ActivityType: "prompt_created", Count: 1}}, stats.TopActivityTypes)
	assert.Equal(t, []models.EntityTypeCount{{EntityType: "prompt", Count: 1}}, stats.TopEntityTypes)
	require.Len(t, stats.RecentActivities, 1)
	assert.Equal(t, "home", stats.RecentActivities[0].Description)
	require.Len(t, stats.ActivitiesByDateWeek, 1)
	assert.Equal(t, 1, stats.ActivitiesByDateWeek[0].Count)
	stats, err = repo.GetStats(ctx, userID, nil)
	require.NoError(t, err)
	assert.Equal(t, len(everything), stats.TotalActivities)
	_, err = repo.GetByID(ctx, userID, inOther, &otherOrg)
	require.NoError(t, err)
	_, err = repo.GetByID(ctx, userID, inOther, &homeOrg)
	require.ErrorIs(t, err, repositories.ErrActivityNotFound)

	// The organization goes; the user keeps the activity.
	_, err = integrationDB.Exec(`DELETE FROM teams WHERE id = $1`, otherTeam)
	require.NoError(t, err)
	_, err = integrationDB.Exec(`DELETE FROM organizations WHERE id = $1`, otherOrg)
	require.NoError(t, err)
	assert.Empty(t, list(&otherOrg))
	assert.ElementsMatch(t, everything, list(nil))
	_, err = repo.GetByID(ctx, userID, inOther, nil)
	assert.NoError(t, err)
}
