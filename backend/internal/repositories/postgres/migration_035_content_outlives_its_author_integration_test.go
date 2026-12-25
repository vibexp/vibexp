//go:build integration

package postgres

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	migrationAuthorBefore = 34
	migrationAuthorAfter  = 35
)

const authorKeysSQL = `
	SELECT count(*) FROM pg_constraint
	WHERE confrelid = 'users'::regclass AND contype = 'f' AND convalidated AND confdeltype = $1`

// Only the keys from shared content and from team ownership change, down
// restores them, and an account that is already retired keeps its share links
// and its agents' credentials: ending those is not the upgrade's decision.
func TestMigration035_UpDownUp(t *testing.T) {
	db, cleanup := newScratchMigrationDB(t)
	defer cleanup()
	m := newMigrator(t, db)
	require.NoError(t, m.Migrate(migrationOwnTeamRelease))
	f := newOwnTeamFixture(t, db)
	f.seedMisplaced()
	require.NoError(t, m.Migrate(migrationAuthorBefore))
	f.exec(`UPDATE users SET status = 'deleted' WHERE id = $1`, f.user)
	f.exec(`INSERT INTO agents (user_id, team_id, name, description, credentials) VALUES ($1, $2, 'a', 'd', '{"t": 1}')`,
		f.user, f.alpha)
	f.exec(`INSERT INTO prompt_shares (prompt_id, share_token, share_type, created_by)
		SELECT id, 'link', 'public', user_id FROM prompts LIMIT 1`)
	cascading := countRows(t, db, authorKeysSQL, "c")
	require.Zero(t, countRows(t, db, authorKeysSQL, "a"))

	for range 2 {
		require.NoError(t, m.Migrate(migrationAuthorAfter))
		assert.Equal(t, 13, countRows(t, db, authorKeysSQL, "a"))
		assert.Equal(t, cascading-13, countRows(t, db, authorKeysSQL, "c"))
		_, err := db.Exec(`DELETE FROM users WHERE id = $1`, f.user)
		require.Error(t, err)

		require.NoError(t, m.Migrate(migrationAuthorBefore))
		assert.Equal(t, cascading, countRows(t, db, authorKeysSQL, "c"))
		assert.Zero(t, countRows(t, db, authorKeysSQL, "a"))
		assert.Zero(t, countRows(t, db, `SELECT count(*) FROM pg_proc WHERE proname LIKE '%deleted_user'`))
	}
	assert.Equal(t, 1, countRows(t, db, `SELECT count(*) FROM agents WHERE credentials IS NOT NULL`))
	assert.Equal(t, 1, countRows(t, db, `SELECT count(*) FROM prompt_shares`))
}

// A server that is still running reads and writes these tables in another order
// than the migration locks them. The migration must give way, not deadlock.
func TestMigration035_GivesWayToARunningTransaction(t *testing.T) {
	cases := map[string][]string{
		"a reader": {"SELECT 1 FROM embeddings", "SELECT 1 FROM agents", "SELECT 1 FROM projects", "SELECT 1 FROM users"},
		"a team delete": {
			"DELETE FROM artifacts WHERE false", "DELETE FROM feeds WHERE false", "DELETE FROM projects WHERE false",
			"DELETE FROM teams WHERE false", "DELETE FROM users WHERE false",
		},
		"an account being retired": {
			"SELECT 1 FROM users FOR UPDATE", "UPDATE prompts SET locked_by = NULL WHERE false",
			"UPDATE users SET name = name",
		},
		"a sign-in": {
			"DELETE FROM sessions WHERE false", "UPDATE user_identities SET subject = subject WHERE false",
			"UPDATE users SET name = name",
		},
	}
	for name, statements := range cases {
		t.Run(name, func(t *testing.T) {
			db, cleanup := newScratchMigrationDB(t)
			defer cleanup()
			m := newMigrator(t, db)
			require.NoError(t, m.Migrate(migrationAuthorBefore))
			newOwnTeamFixture(t, db)

			tx, err := db.Begin()
			require.NoError(t, err)
			defer tx.Rollback() //nolint:errcheck
			_, err = tx.Exec(statements[0])
			require.NoError(t, err)
			migrated := make(chan error, 1)
			go func() { migrated <- m.Migrate(migrationAuthorAfter) }()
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
			assert.Equal(t, 13, countRows(t, db, authorKeysSQL, "a"))
		})
	}
}
