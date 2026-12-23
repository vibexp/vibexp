//go:build integration

package postgres

import (
	"database/sql"
	"testing"

	"github.com/stretchr/testify/require"
)

// The migration fixtures run both on a database held at an old version and on
// the fully migrated one, so these two helpers write what the schema in front
// of them needs: from migration 025 on, a user's organization membership and a
// team's organization.

func hasOrganizations(t *testing.T, db *sql.DB) bool {
	t.Helper()
	return countRows(t, db, "SELECT count(*) FROM pg_class WHERE oid = to_regclass('public.organizations')") == 1
}

func seedSchemaUser(t *testing.T, db *sql.DB, id, email, name string) {
	t.Helper()
	_, err := db.Exec("INSERT INTO users (id, email, name) VALUES ($1, $2, $3)", id, email, name)
	require.NoError(t, err)
	if hasOrganizations(t, db) {
		_, err = db.Exec(`INSERT INTO organization_members (organization_id, user_id)
			SELECT id, $1 FROM organizations WHERE is_default`, id)
		require.NoError(t, err)
	}
}

func seedSchemaTeam(t *testing.T, db *sql.DB, id, ownerID, name, slug string) {
	t.Helper()
	query := "INSERT INTO teams (id, owner_id, name, slug) VALUES ($1, $2, $3, $4)"
	if hasOrganizations(t, db) {
		// Since then every owner has a membership row, and access rests on it.
		query = `WITH team AS (
				INSERT INTO teams (id, owner_id, name, slug, organization_id)
				SELECT $1, $2, $3, $4, id FROM organizations WHERE is_default
				RETURNING id, organization_id, owner_id)
			INSERT INTO team_members (team_id, organization_id, user_id, role)
			SELECT id, organization_id, owner_id, 'owner' FROM team`
	}
	_, err := db.Exec(query, id, ownerID, name, slug)
	require.NoError(t, err)
}
