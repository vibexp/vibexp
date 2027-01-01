//go:build integration

package postgres

import (
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	migrationTeamSharesBefore = 33
	migrationTeamSharesAfter  = 34
)

func TestMigration034_TeamShares(t *testing.T) {
	db, cleanup := newScratchMigrationDB(t)
	defer cleanup()
	m := newMigrator(t, db)
	require.NoError(t, m.Migrate(migrationTeamSharesBefore))
	require.NoError(t, m.Migrate(migrationTeamSharesAfter), "migrate up")

	exec := func(query string, args ...any) {
		t.Helper()
		_, err := db.Exec(query, args...)
		require.NoError(t, err)
	}
	count := func(query string, args ...any) int {
		t.Helper()
		var n int
		require.NoError(t, db.QueryRow(query, args...).Scan(&n))
		return n
	}

	var orgA, orgB string
	require.NoError(t, db.QueryRow(`SELECT id FROM organizations WHERE is_default`).Scan(&orgA))
	require.NoError(t, db.QueryRow(`INSERT INTO organizations (name, slug) VALUES ('Org B', 'org-b') RETURNING id`).Scan(&orgB))

	owner := uuid.NewString()
	seedSchemaUser(t, db, owner, "owner@teamshares.test", "Owner")

	newTeam := func(org, slug string) string {
		id := uuid.NewString()
		exec(`INSERT INTO teams (id, owner_id, organization_id, name, slug, is_personal) VALUES ($1, $2, $3, $4, $4, false)`,
			id, owner, org, slug)
		return id
	}
	teamA1 := newTeam(orgA, "a1")
	teamA2 := newTeam(orgA, "a2")
	teamA3 := newTeam(orgA, "a3")
	teamB1 := newTeam(orgB, "b1")
	teamB2 := newTeam(orgB, "b2")

	// Valid selected share and all-org share.
	exec(`INSERT INTO team_shares (organization_id, source_team_id, target_team_id, created_by) VALUES ($1, $2, $3, $4)`,
		orgA, teamA1, teamA2, owner)
	exec(`INSERT INTO team_shares (organization_id, source_team_id, target_team_id, created_by) VALUES ($1, $2, NULL, $3)`,
		orgA, teamA3, owner)

	// DB rejects cross-organization target.
	_, err := db.Exec(`INSERT INTO team_shares (organization_id, source_team_id, target_team_id, created_by) VALUES ($1, $2, $3, $4)`,
		orgA, teamA1, teamB1, owner)
	require.Error(t, err, "cross-organization target must violate composite FK")

	// DB rejects cross-organization source.
	_, err = db.Exec(`INSERT INTO team_shares (organization_id, source_team_id, target_team_id, created_by) VALUES ($1, $2, $3, $4)`,
		orgA, teamB1, teamA2, owner)
	require.Error(t, err, "cross-organization source must violate composite FK")

	// DB rejects self-target.
	_, err = db.Exec(`INSERT INTO team_shares (organization_id, source_team_id, target_team_id, created_by) VALUES ($1, $2, $2, $3)`,
		orgA, teamA1, owner)
	require.Error(t, err, "self-target must violate CHECK constraint")

	// DB rejects duplicate (source, target).
	_, err = db.Exec(`INSERT INTO team_shares (organization_id, source_team_id, target_team_id, created_by) VALUES ($1, $2, $3, $4)`,
		orgA, teamA1, teamA2, owner)
	require.Error(t, err, "duplicate selected target must violate unique index")

	// DB rejects duplicate all-org row.
	_, err = db.Exec(`INSERT INTO team_shares (organization_id, source_team_id, target_team_id, created_by) VALUES ($1, $2, NULL, $3)`,
		orgA, teamA3, owner)
	require.Error(t, err, "duplicate all-org share must violate partial unique index")

	// Deleting target team cascades and removes its share row.
	exec(`DELETE FROM teams WHERE id = $1`, teamA2)
	assert.Zero(t, count(`SELECT count(*) FROM team_shares WHERE source_team_id = $1`, teamA1))

	// Deleting source team cascades and removes its share row.
	exec(`DELETE FROM teams WHERE id = $1`, teamA3)
	assert.Zero(t, count(`SELECT count(*) FROM team_shares WHERE source_team_id = $1`, teamA3))

	// Purging an organization (deleting its teams then the organization, matching
	// OrganizationPurgeRepository since teams.organization_id is ON DELETE RESTRICT)
	// cascades and removes all of its share rows.
	exec(`INSERT INTO team_shares (organization_id, source_team_id, target_team_id, created_by) VALUES ($1, $2, $3, $4)`,
		orgB, teamB1, teamB2, owner)
	assert.Equal(t, 1, count(`SELECT count(*) FROM team_shares WHERE organization_id = $1`, orgB))
	exec(`DELETE FROM teams WHERE organization_id = $1`, orgB)
	assert.Zero(t, count(`SELECT count(*) FROM team_shares WHERE organization_id = $1`, orgB))
	exec(`DELETE FROM organizations WHERE id = $1`, orgB)

	// Down migration drops team_shares cleanly.
	require.NoError(t, m.Migrate(migrationTeamSharesBefore), "migrate down")
	var tableExists bool
	require.NoError(t, db.QueryRow(`SELECT to_regclass('public.team_shares') IS NOT NULL`).Scan(&tableExists))
	assert.False(t, tableExists)
}
