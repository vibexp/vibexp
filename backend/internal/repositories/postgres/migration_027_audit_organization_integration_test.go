//go:build integration

package postgres

import (
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	migrationAuditOrganizationBefore = 26
	migrationAuditOrganizationAfter  = 27
)

// Backfill and up/down round trip of migration 027 on its own scratch database.
func TestMigration027_AuditEventsOrganizationBackfill(t *testing.T) {
	db, cleanup := newScratchMigrationDB(t)
	defer cleanup()
	m := newMigrator(t, db)
	require.NoError(t, m.Migrate(migrationAuditOrganizationBefore))

	owner, team := uuid.NewString(), uuid.NewString()
	seedSchemaUser(t, db, owner, "owner@example.com", "Owner")
	seedSchemaTeam(t, db, team, owner, "Acme", "acme")
	event := func(operation string, teamID any) {
		t.Helper()
		_, err := db.Exec(`INSERT INTO audit_events (actor_type, operation, source, outcome, team_id)
			VALUES ('user', $1, 'web', 'success', $2)`, operation, teamID)
		require.NoError(t, err)
	}
	event("prompt.create", team)
	event("team.deleted", uuid.NewString()) // a team that no longer exists
	event("auth.login", nil)

	assertBackfilled := func() {
		t.Helper()
		assert.Equal(t, 2, countRows(t, db, `SELECT count(*) FROM audit_events e
			JOIN organizations o ON o.id::text = e.organization_id
			WHERE o.is_default AND e.operation IN ('prompt.create', 'team.deleted')`))
		assert.Equal(t, 1, countRows(t, db,
			"SELECT count(*) FROM audit_events WHERE organization_id IS NULL AND operation = 'auth.login'"))
	}
	require.NoError(t, m.Migrate(migrationAuditOrganizationAfter), "migrate up")
	assertBackfilled()

	require.NoError(t, m.Migrate(migrationAuditOrganizationBefore), "migrate down")
	assert.Equal(t, 3, countRows(t, db, "SELECT count(*) FROM audit_events"))
	assert.Equal(t, 0, countRows(t, db, `SELECT count(*) FROM information_schema.columns
		WHERE table_name = 'audit_events' AND column_name = 'organization_id'`))

	require.NoError(t, m.Migrate(migrationAuditOrganizationAfter), "and up again")
	assertBackfilled()
}
