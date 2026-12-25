//go:build integration

package postgres

import (
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	migrationAPIKeysOrganizationBefore = 30
	migrationAPIKeysOrganizationAfter  = 31
)

// A key made before the upgrade belongs to the default organization, and a key
// can no longer be stored without one.
func TestMigration031_BindsExistingKeysToTheDefaultOrganization(t *testing.T) {
	db, cleanup := newScratchMigrationDB(t)
	defer cleanup()
	m := newMigrator(t, db)
	require.NoError(t, m.Migrate(migrationAPIKeysOrganizationBefore))
	userID := uuid.NewString()
	seedSchemaUser(t, db, userID, "alice@example.com", "alice")
	insert := `INSERT INTO api_keys (user_id, name, key_hash, key_prefix) VALUES ($1, 'k', $2, 'p')`
	_, err := db.Exec(insert, userID, "before")
	require.NoError(t, err)

	require.NoError(t, m.Migrate(migrationAPIKeysOrganizationAfter))

	var isDefault bool
	require.NoError(t, db.QueryRow(`
		SELECT o.is_default FROM api_keys k JOIN organizations o ON o.id = k.organization_id
		WHERE k.key_hash = 'before'`).Scan(&isDefault))
	assert.True(t, isDefault)
	_, err = db.Exec(insert, userID, "without")
	require.Error(t, err)

	require.NoError(t, m.Migrate(migrationAPIKeysOrganizationBefore))
	_, err = db.Exec(insert, userID, "after the downgrade")
	require.NoError(t, err)
}
