//go:build integration

package postgres

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	migrationOrgEmbeddingBefore = 29
	migrationOrgEmbeddingAfter  = 30
)

func TestMigration030_OrganizationEmbeddingProvider(t *testing.T) {
	db, cleanup := newScratchMigrationDB(t)
	defer cleanup()
	m := newMigrator(t, db)
	require.NoError(t, m.Migrate(migrationOrgEmbeddingBefore))
	teamID := seedMigrationTeam(t, db)
	teamProvider := insertMigrationEmbeddingProvider(t, db, teamID, "team")
	_, err := db.Exec(`INSERT INTO embedding_providers (user_id, name, provider_type, model)
		SELECT owner_id, 'orphan', 'openai_compatible', 'm' FROM teams WHERE id = $1`, teamID)
	require.NoError(t, err)

	require.NoError(t, m.Migrate(migrationOrgEmbeddingAfter))

	const all = "SELECT count(*) FROM embedding_providers"
	assert.Equal(t, 1, countRows(t, db, all), "the row without a team is gone")
	assert.Equal(t, 1, countRows(t, db, all+" WHERE id = $1 AND team_id = $2 AND user_id IS NOT NULL", teamProvider, teamID),
		"the team's provider is untouched")

	// owner sets the owning columns: the organization, the team and the user.
	const insert = `INSERT INTO embedding_providers (name, provider_type, model, organization_id, team_id, user_id)
		SELECT 'p', 'openai_compatible', 'm', `
	const from = ` FROM teams t JOIN organizations o ON o.id = t.organization_id WHERE t.id = $1`
	for name, owner := range map[string]string{
		"no owner":                "NULL::uuid, NULL::uuid, NULL::uuid",
		"both owners":             "o.id, t.id, NULL::uuid",
		"a team without a user":   "NULL::uuid, t.id, NULL::uuid",
		"an organization's user":  "o.id, NULL::uuid, t.owner_id",
		"a user and nothing else": "NULL::uuid, NULL::uuid, t.owner_id",
	} {
		_, err = db.Exec(insert+owner+from, teamID)
		t.Run(name, func(t *testing.T) { requirePQCode(t, err, pqCheckViolation) })
	}
	_, err = db.Exec(insert+"o.id, NULL::uuid, NULL::uuid"+from, teamID)
	require.NoError(t, err)
	_, err = db.Exec(insert+"o.id, NULL::uuid, NULL::uuid"+from, teamID)
	requirePQCode(t, err, "23505")

	// Deleting the users takes the team's provider with it, not the organization's.
	_, err = db.Exec("DELETE FROM users WHERE id = (SELECT owner_id FROM teams WHERE id = $1)", teamID)
	require.NoError(t, err)
	assert.Equal(t, 1, countRows(t, db, all))
	assert.Equal(t, 1, countRows(t, db, all+" WHERE organization_id IS NOT NULL"))

	secondTeam := seedMigrationTeam(t, db)
	insertMigrationEmbeddingProvider(t, db, secondTeam, "kept")
	require.NoError(t, m.Migrate(migrationOrgEmbeddingBefore))
	assert.False(t, columnExists(t, db, "embedding_providers", "organization_id"))
	assert.False(t, columnExists(t, db, "teams", "organization_embedding_provider_id"))
	assert.Equal(t, 1, countRows(t, db, all+" WHERE name = 'kept'"), "down keeps the team rows")
	assert.Equal(t, 1, countRows(t, db, all), "and drops the organization's")
	_, err = db.Exec("INSERT INTO embedding_providers (name, provider_type, model, team_id) VALUES ('p', 'x', 'm', $1)", secondTeam)
	requirePQCode(t, err, "23502")

	require.NoError(t, m.Migrate(migrationOrgEmbeddingAfter), "up again")
}
