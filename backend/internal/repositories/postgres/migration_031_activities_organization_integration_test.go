//go:build integration

package postgres

import (
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	migrationActivitiesOrganizationBefore = 30
	migrationActivitiesOrganizationAfter  = 31
)

// Backfill and up/down round trip of migration 031 on its own scratch database.
func TestMigration031_ActivitiesOrganizationBackfill(t *testing.T) {
	db, cleanup := newScratchMigrationDB(t)
	defer cleanup()
	m := newMigrator(t, db)
	require.NoError(t, m.Migrate(migrationActivitiesOrganizationBefore))

	user := uuid.NewString()
	seedSchemaUser(t, db, user, "owner@example.com", "Owner")
	activity := func(description, entityType string, metadata any) {
		t.Helper()
		_, err := db.Exec(`INSERT INTO activities (user_id, activity_type, entity_type, entity_id, description, metadata)
			VALUES ($1, 'x', $2, $3, $4, $5)`, user, entityType, uuid.NewString(), description, metadata)
		require.NoError(t, err)
	}
	// None of these resources exists, as after a deletion.
	inTeam := []string{"prompt", "artifact", "blueprint", "memory", "agent", "project"}
	for _, entityType := range inTeam {
		activity("team", entityType, `{"slug": "a"}`)
	}
	activity("team", "prompt", nil)
	for _, entityType := range []string{"user", "api_key", "session", "system"} {
		activity("none", entityType, `{}`)
	}
	activity("none", "prompt", `{"manual_creation": true, "created_via": "api"}`)

	assertBackfilled := func() {
		t.Helper()
		assert.Equal(t, len(inTeam)+1, countRows(t, db, `SELECT count(*) FROM activities a
			JOIN organizations o ON o.id = a.organization_id WHERE o.is_default AND a.description = 'team'`))
		assert.Equal(t, 5, countRows(t, db,
			"SELECT count(*) FROM activities WHERE organization_id IS NULL AND description = 'none'"))
	}
	require.NoError(t, m.Migrate(migrationActivitiesOrganizationAfter), "migrate up")
	assertBackfilled()

	require.NoError(t, m.Migrate(migrationActivitiesOrganizationBefore), "migrate down")
	assert.Equal(t, len(inTeam)+6, countRows(t, db, "SELECT count(*) FROM activities"))
	assert.Equal(t, 0, countRows(t, db, `SELECT count(*) FROM information_schema.columns
		WHERE table_name = 'activities' AND column_name = 'organization_id'`))

	require.NoError(t, m.Migrate(migrationActivitiesOrganizationAfter), "and up again")
	assertBackfilled()
}
