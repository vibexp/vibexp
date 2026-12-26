//go:build integration

package postgres

import (
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const migrationOwnerInvitations = 34

// An owner invitation can be stored after the upgrade; the downgrade deletes it
// and keeps the others.
func TestMigration034_OwnerInvitations(t *testing.T) {
	db, cleanup := newScratchMigrationDB(t)
	defer cleanup()
	m := newMigrator(t, db)
	require.NoError(t, m.Migrate(migrationOwnerInvitations))
	require.NoError(t, m.Steps(-1))
	userID := uuid.NewString()
	seedSchemaUser(t, db, userID, "alice@example.com", "alice")
	insert := func(role string) error {
		_, err := db.Exec(`
			INSERT INTO organization_invitations (organization_id, inviter_id, invitee_email, role, token, expires_at)
			SELECT id, $1, 'bob@example.com', $2::text, $2::text, now() FROM organizations WHERE is_default`, userID, role)
		return err
	}
	require.Error(t, insert("owner"))
	require.NoError(t, insert("admin"))

	require.NoError(t, m.Migrate(migrationOwnerInvitations))
	require.NoError(t, insert("owner"))
	require.NoError(t, insert("member"))
	require.Error(t, insert("root"))

	require.NoError(t, m.Steps(-1))
	var left int
	require.NoError(t, db.QueryRow(`SELECT count(*) FROM organization_invitations WHERE role <> 'owner'`).Scan(&left))
	assert.Equal(t, 2, left)
	require.Error(t, insert("owner"))
}
