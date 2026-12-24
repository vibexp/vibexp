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

func newTestOrganization(t *testing.T) string {
	t.Helper()
	var id string
	require.NoError(t, integrationDB.QueryRow(
		`INSERT INTO organizations (name, slug) VALUES ('Tiers', $1) RETURNING id`, uuid.NewString()).Scan(&id))
	t.Cleanup(func() {
		_, err := integrationDB.Exec(`DELETE FROM organizations WHERE id = $1`, id)
		assert.NoError(t, err)
	})
	return id
}

func TestIntegrationOrganizationSearchSettings(t *testing.T) {
	ctx := context.Background()
	orgID, otherID := newTestOrganization(t), newTestOrganization(t)
	repo := NewOrganizationSearchSettingsRepository(integrationDB)
	row, err := repo.Get(ctx, orgID)
	require.NoError(t, err)
	assert.Nil(t, row)

	settings := &models.OrganizationSearchSettings{OrganizationID: orgID, Values: models.TeamSearchSettingsValues{
		RecencyRankingEnabled: true, RankWeightRelevance: 0.5, RankWeightCreated: 0.3, RankWeightUpdated: 0.2,
		RankHalfLifeDays: 30,
	}}
	require.NoError(t, repo.Upsert(ctx, settings))
	assert.Equal(t, int64(1), settings.Version)
	settings.Values.RankHalfLifeDays = 60
	require.NoError(t, repo.Upsert(ctx, settings))
	row, err = repo.Get(ctx, orgID)
	require.NoError(t, err)
	assert.Equal(t, settings.Values, row.Values)
	assert.Equal(t, int64(2), row.Version)
	row, err = repo.Get(ctx, otherID)
	require.NoError(t, err)
	assert.Nil(t, row, "another organization has none")

	for name, bad := range map[string]models.TeamSearchSettingsValues{
		"weights_nonneg":  {RankWeightRelevance: 2, RankWeightCreated: -1, RankHalfLifeDays: 1},
		"weights_nonzero": {RankHalfLifeDays: 1},
		"half_life":       {RankWeightRelevance: 1, RankHalfLifeDays: 36501},
	} {
		err = repo.Upsert(ctx, &models.OrganizationSearchSettings{OrganizationID: orgID, Values: bad})
		require.ErrorContains(t, err, "organization_search_settings_"+name)
	}
	require.NoError(t, repo.Delete(ctx, orgID))
	require.NoError(t, repo.Delete(ctx, orgID), "nothing to remove")
	row, err = repo.Get(ctx, orgID)
	require.NoError(t, err)
	assert.Nil(t, row)
}

func TestIntegrationOrganizationAISummarySettings(t *testing.T) {
	resetIntegrationTables(t)
	ctx := context.Background()
	orgID := newTestOrganization(t)
	repo, providers := NewOrganizationAISummarySettingsRepository(integrationDB), NewModelProviderRepository(integrationDB)
	provider := newTestModelProvider(createOrgTestUser(t, "tiers").ID, "Main", true)
	provider.OrganizationID = &orgID
	require.NoError(t, providers.Create(ctx, provider))

	settings := &models.OrganizationAISummarySettings{OrganizationID: orgID, Values: models.TeamAISummarySettingsValues{
		Enabled: true, ModelProviderID: &provider.ID, TopN: 5, Style: models.AISummaryStyleConcise, MaxOutputTokens: 400,
	}}
	require.NoError(t, repo.Upsert(ctx, settings))
	require.NoError(t, repo.Upsert(ctx, settings))
	row, err := repo.Get(ctx, orgID)
	require.NoError(t, err)
	assert.Equal(t, settings.Values, row.Values)
	assert.Equal(t, int64(2), row.Version)

	// Deleting the provider keeps the profile, on the default provider.
	require.NoError(t, providers.DeleteForOrganization(ctx, orgID, provider.ID))
	row, err = repo.Get(ctx, orgID)
	require.NoError(t, err)
	require.NotNil(t, row)
	assert.Nil(t, row.Values.ModelProviderID)
	assert.Equal(t, 5, row.Values.TopN)

	settings.Values.ModelProviderID, settings.Values.TopN = nil, 11
	require.Error(t, repo.Upsert(ctx, settings), "top_n is bounded")

	_, err = integrationDB.Exec(`DELETE FROM organizations WHERE id = $1`, orgID)
	require.NoError(t, err)
	row, err = repo.Get(ctx, orgID)
	require.NoError(t, err)
	assert.Nil(t, row, "the profile goes with its organization")
}

// The migration that adds the two tables and the one before it. Update both
// when it is renumbered.
const (
	migrationOrganizationProfiles         = 36
	migrationOrganizationProfilesPrevious = 35
)

// Up, down and up again: the tables hold nothing another migration reads.
func TestMigration_OrganizationSearchAISummarySettingsRoundTrip(t *testing.T) {
	db, cleanup := newScratchMigrationDB(t)
	defer cleanup()
	m := newMigrator(t, db)
	require.NoError(t, m.Migrate(migrationOrganizationProfiles))
	exists := func() (found bool) {
		require.NoError(t, db.QueryRow(`SELECT to_regclass('organization_search_settings') IS NOT NULL
			AND to_regclass('organization_ai_summary_settings') IS NOT NULL`).Scan(&found))
		return found
	}
	assert.True(t, exists())
	require.NoError(t, m.Migrate(migrationOrganizationProfilesPrevious))
	assert.False(t, exists())
	require.NoError(t, m.Migrate(migrationOrganizationProfiles))
	assert.True(t, exists())
}
