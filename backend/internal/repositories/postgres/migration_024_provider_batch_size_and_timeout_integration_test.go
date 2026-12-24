//go:build integration

package postgres

import (
	"database/sql"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/vibexp/vibexp/internal/models"
)

// Migration 024_consolidated (#1665; originally migration 027) adds
// embedding_providers.batch_size and request_timeout_seconds. It runs on its OWN
// scratch database because it migrates DOWN, which would corrupt the shared
// integrationDB.

// migration024Previous is the version immediately before 024.
const migration024Previous = 23

// insertMigrationEmbeddingProvider inserts a provider with only the columns that
// exist before 024, so the new ones take their defaults.
func insertMigrationEmbeddingProvider(t *testing.T, db *sql.DB, teamID, name string) string {
	t.Helper()
	var id string
	require.NoError(t, db.QueryRow(
		`INSERT INTO embedding_providers (user_id, team_id, name, provider_type, model)
		 SELECT owner_id, id, $2, 'openai_compatible', 'm' FROM teams WHERE id = $1
		 RETURNING id`, teamID, name).Scan(&id))
	return id
}

func TestMigration024_ProviderBatchSizeAndTimeout(t *testing.T) {
	db, cleanup := newScratchMigrationDB(t)
	defer cleanup()
	m := newMigrator(t, db)

	require.NoError(t, m.Migrate(migration024Previous), "migrate to the previous version")
	require.False(t, columnExists(t, db, "embedding_providers", "batch_size"))
	teamID := seedMigrationTeam(t, db)
	existing := insertMigrationEmbeddingProvider(t, db, teamID, "existing")

	require.NoError(t, m.Migrate(24), "migrate to 024")

	t.Run("an existing provider gets today's hardcoded values", func(t *testing.T) {
		var batch, timeout int
		require.NoError(t, db.QueryRow(
			"SELECT batch_size, request_timeout_seconds FROM embedding_providers WHERE id = $1", existing,
		).Scan(&batch, &timeout))
		assert.Equal(t, 32, batch)
		assert.Equal(t, 30, timeout)
	})

	t.Run("the CHECKs match the Go bounds", func(t *testing.T) {
		cases := []struct {
			column string
			value  int
			ok     bool
		}{
			{"batch_size", models.EmbeddingBatchSizeMin, true},
			{"batch_size", models.EmbeddingBatchSizeMax, true},
			{"batch_size", models.EmbeddingBatchSizeMin - 1, false},
			{"batch_size", models.EmbeddingBatchSizeMax + 1, false},
			{"request_timeout_seconds", models.EmbeddingRequestTimeoutSecondsMin, true},
			{"request_timeout_seconds", models.EmbeddingRequestTimeoutSecondsMax, true},
			{"request_timeout_seconds", models.EmbeddingRequestTimeoutSecondsMin - 1, false},
			{"request_timeout_seconds", models.EmbeddingRequestTimeoutSecondsMax + 1, false},
		}
		for _, tc := range cases {
			// #nosec G202 -- the column name comes from the fixed table above.
			_, err := db.Exec("UPDATE embedding_providers SET "+tc.column+" = $1 WHERE id = $2", tc.value, existing)
			if tc.ok {
				assert.NoError(t, err, "%s = %d must be accepted", tc.column, tc.value)
			} else {
				requirePQCode(t, err, pqCheckViolation)
			}
		}
	})

	require.NoError(t, m.Migrate(migration024Previous), "migrate back down")
	assert.False(t, columnExists(t, db, "embedding_providers", "batch_size"))
	assert.False(t, columnExists(t, db, "embedding_providers", "request_timeout_seconds"))
	assert.Equal(t, 1, countRows(t, db, "SELECT count(*) FROM embedding_providers WHERE id = $1", existing),
		"the down migration keeps the provider rows")
}
