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

// A credential bound to an organization reaches the notifications about that
// organization's teams (#1893), against real Postgres and two organizations.
func TestIntegrationNotificationOrganization(t *testing.T) {
	resetIntegrationTables(t)
	ctx := context.Background()
	repo := NewNotificationRepository(integrationDB)

	userID := insertTestUser(t)
	homeOrg, otherOrg := defaultOrganizationID(t), newTestOrganization(t)
	_, err := integrationDB.Exec(
		`INSERT INTO organization_members (organization_id, user_id, role) VALUES ($1, $2, 'member')`,
		otherOrg, userID)
	require.NoError(t, err)
	homeTeam, otherTeam := insertTestTeam(t, userID), uuid.NewString()
	_, err = integrationDB.Exec(
		`INSERT INTO teams (id, owner_id, name, slug, organization_id) VALUES ($1, $2, 'Other', 'other', $3)`,
		otherTeam, userID, otherOrg)
	require.NoError(t, err)
	// Before newTestOrganization's cleanup: teams restrict deleting theirs.
	t.Cleanup(func() { resetIntegrationTables(t) })

	ids := map[string]string{}
	for title, teamID := range map[string]string{"home": homeTeam, "other": otherTeam, "no team": ""} {
		n := &models.Notification{
			RecipientUserID: userID, TeamID: teamID, Type: "test", Category: "test", Title: title,
		}
		require.NoError(t, repo.Insert(ctx, n))
		ids[title] = n.ID
	}
	unread := func(organizationID *string) []string {
		t.Helper()
		list, err := repo.ListForUser(ctx, userID,
			repositories.NotificationListFilters{UnreadOnly: true, OrganizationID: organizationID})
		require.NoError(t, err)
		titles := make([]string, 0, len(list))
		for _, n := range list {
			titles = append(titles, n.Title)
		}
		count, err := repo.GetUnreadCount(ctx, userID, organizationID)
		require.NoError(t, err)
		assert.Len(t, titles, count, "the count uses the same filter")
		return titles
	}

	assert.Equal(t, []string{"home"}, unread(&homeOrg))
	assert.ElementsMatch(t, []string{"home", "other", "no team"}, unread(nil))

	require.NoError(t, repo.MarkRead(ctx, userID, ids["other"], &homeOrg))
	require.NoError(t, repo.MarkRead(ctx, userID, ids["no team"], &homeOrg))
	assert.Len(t, unread(nil), 3)
	require.NoError(t, repo.MarkAllRead(ctx, userID, &homeOrg))
	assert.ElementsMatch(t, []string{"other", "no team"}, unread(nil))
	require.NoError(t, repo.MarkRead(ctx, userID, ids["other"], &otherOrg))
	assert.Equal(t, []string{"no team"}, unread(nil))
	require.NoError(t, repo.MarkAllRead(ctx, userID, nil))
	assert.Empty(t, unread(nil))

	// Suspending otherOrg (non-default; default org cannot be suspended) hides
	// its notifications from GetByIDsForUser (used by digests) until reactivated.
	_, err = integrationDB.Exec(`UPDATE organizations SET status = 'suspended' WHERE id = $1`, otherOrg)
	require.NoError(t, err)

	byIDs, err := repo.GetByIDsForUser(ctx, userID, []string{ids["home"], ids["other"], ids["no team"]})
	require.NoError(t, err)
	gotTitles := make([]string, 0, len(byIDs))
	for _, n := range byIDs {
		gotTitles = append(gotTitles, n.Title)
	}
	assert.ElementsMatch(t, []string{"home", "no team"}, gotTitles)

	_, err = integrationDB.Exec(`UPDATE organizations SET status = 'active' WHERE id = $1`, otherOrg)
	require.NoError(t, err)

	// Removing membership from otherOrg hides its notifications from
	// GetByIDsForUser even while the organization is active.
	_, err = integrationDB.Exec(
		`UPDATE organization_members SET removed_at = NOW() WHERE organization_id = $1 AND user_id = $2`,
		otherOrg, userID)
	require.NoError(t, err)

	byIDs, err = repo.GetByIDsForUser(ctx, userID, []string{ids["home"], ids["other"], ids["no team"]})
	require.NoError(t, err)
	gotTitles = gotTitles[:0]
	for _, n := range byIDs {
		gotTitles = append(gotTitles, n.Title)
	}
	assert.ElementsMatch(t, []string{"home", "no team"}, gotTitles)
}
