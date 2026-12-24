//go:build integration

package postgres

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	migrationOAuthOrganizationBefore = 32
	migrationOAuthOrganizationAfter  = 33
)

// A connection made before the upgrade belongs to the default organization, and
// a grant can no longer be stored without one.
func TestMigration033_BindsExistingGrantsToTheDefaultOrganization(t *testing.T) {
	db, cleanup := newScratchMigrationDB(t)
	defer cleanup()
	m := newMigrator(t, db)
	require.NoError(t, m.Migrate(migrationOAuthOrganizationBefore))
	insert := func(table, signature string) error {
		_, err := db.Exec(`INSERT INTO `+table+` (signature, request_id, client_id) VALUES ($1, 'r', 'c')`, signature)
		return err
	}
	for _, table := range oauthSubjectTables {
		require.NoError(t, insert(table, "before"), table)
	}

	require.NoError(t, m.Migrate(migrationOAuthOrganizationAfter))
	for _, table := range oauthSubjectTables {
		var isDefault bool
		require.NoError(t, db.QueryRow(`SELECT o.is_default FROM `+table+` g
			JOIN organizations o ON o.id = g.organization_id WHERE g.signature = 'before'`).Scan(&isDefault), table)
		assert.True(t, isDefault, table)
		require.Error(t, insert(table, "without"), table)
	}

	require.NoError(t, m.Migrate(migrationOAuthOrganizationBefore))
	for _, table := range oauthSubjectTables {
		require.NoError(t, insert(table, "after the downgrade"), table)
	}
}
