//go:build integration

package postgres

import (
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

// A server that is still running locks these tables in another order than the
// consolidated migration changes them. The migration must give way, not deadlock.
func TestMigration032_GivesWayToARunningTransaction(t *testing.T) {
	cases := map[string][]string{
		"a sign-in": {
			"UPDATE users SET name = name", "SELECT 1 FROM organization_members FOR UPDATE",
			"UPDATE organization_members SET role = role",
		},
		"a membership change": {
			"SELECT 1 FROM organizations FOR UPDATE", "UPDATE organization_members SET role = role",
			"UPDATE users SET name = name",
		},
		"an invitation": {
			"DELETE FROM organization_invitations WHERE false", "SELECT 1 FROM users FOR UPDATE",
			"UPDATE blueprints SET title = title WHERE false",
		},
	}
	for name, statements := range cases {
		t.Run(name, func(t *testing.T) {
			db, cleanup := newScratchMigrationDB(t)
			defer cleanup()
			m := newMigrator(t, db)
			require.NoError(t, m.Migrate(migrationLastOrganizationBefore))
			seedSchemaUser(t, db, uuid.NewString(), "alice@example.com", "alice")

			tx, err := db.Begin()
			require.NoError(t, err)
			defer tx.Rollback() //nolint:errcheck
			_, err = tx.Exec(statements[0])
			require.NoError(t, err)
			migrated := make(chan error, 1)
			go func() { migrated <- m.Migrate(migrationLastOrganizationAfter) }()
			require.Eventually(t, func() bool {
				return countRows(t, db, `SELECT count(*) FROM pg_stat_activity
					WHERE datname = current_database() AND wait_event_type = 'Lock'`) > 0
			}, 10*time.Second, 5*time.Millisecond, "the migration waits for the transaction")

			for _, statement := range statements[1:] {
				_, err = tx.Exec(statement)
				require.NoError(t, err, statement)
			}
			require.NoError(t, tx.Commit())
			require.NoError(t, <-migrated)
		})
	}
}
