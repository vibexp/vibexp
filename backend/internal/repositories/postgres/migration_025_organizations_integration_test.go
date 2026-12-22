//go:build integration

package postgres

import (
	"database/sql"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	migrationOrganizationsBefore = 24
	migrationOrganizationsAfter  = 25
)

// orgMigrationSeed is a pre-organization instance: two owners who each have a
// personal and a shared team (both shared teams use the same slug), a user with
// no team, a pending invitation, and a team whose owner has no membership row.
type orgMigrationSeed struct {
	alice, bob, carol                    string
	alicePersonal, bobPersonal           string
	aliceShared, bobShared, orphanedTeam string
}

func seedPreOrganizationDB(t *testing.T, db *sql.DB) orgMigrationSeed {
	t.Helper()
	exec := func(query string, args ...any) {
		t.Helper()
		_, err := db.Exec(query, args...)
		require.NoError(t, err)
	}
	user := func(name string) string {
		id := uuid.New().String()
		exec("INSERT INTO users (id, email, name) VALUES ($1, $2, $3)", id, name+"@example.com", name)
		return id
	}
	member := func(team, userID, role string) {
		exec("INSERT INTO team_members (team_id, user_id, role) VALUES ($1, $2, $3)", team, userID, role)
	}
	team := func(owner, slug string, personal bool) string {
		id := uuid.New().String()
		exec("INSERT INTO teams (id, owner_id, name, slug, is_personal) VALUES ($1, $2, $3, $3, $4)",
			id, owner, slug, personal)
		return id
	}

	s := orgMigrationSeed{alice: user("alice"), bob: user("bob"), carol: user("carol")}
	s.alicePersonal, s.bobPersonal = team(s.alice, "private-workspace", true), team(s.bob, "private-workspace", true)
	s.aliceShared, s.bobShared = team(s.alice, "engineering", false), team(s.bob, "engineering", false)
	s.orphanedTeam = team(s.bob, "orphaned", false)
	member(s.alicePersonal, s.alice, "owner")
	member(s.bobPersonal, s.bob, "owner")
	member(s.aliceShared, s.alice, "owner")
	member(s.aliceShared, s.bob, "admin")
	member(s.bobShared, s.bob, "owner")
	exec("UPDATE users SET default_team_id = $2 WHERE id = $1", s.alice, s.alicePersonal)
	exec("UPDATE users SET default_team_id = $2 WHERE id = $1", s.bob, s.bobPersonal)
	exec(`INSERT INTO team_invitations (team_id, inviter_id, invitee_email, role, token, status, expires_at)
		VALUES ($1, $2, 'dave@example.com', 'member', 'tok', 'pending', now() + interval '1 day')`, s.aliceShared, s.alice)
	return s
}

// Backfill and up/down round trip of migration 025 on its own scratch database.
func TestMigration025_OrganizationsBackfill(t *testing.T) {
	db, cleanup := newScratchMigrationDB(t)
	defer cleanup()
	m := newMigrator(t, db)
	require.NoError(t, m.Migrate(migrationOrganizationsBefore))
	s := seedPreOrganizationDB(t, db)

	require.NoError(t, m.Migrate(migrationOrganizationsAfter), "migrate up")
	assertOrganizationsBackfilled(t, db, s)

	require.NoError(t, m.Migrate(migrationOrganizationsBefore), "migrate down over populated rows")
	assert.Equal(t, 5, countRows(t, db, "SELECT count(*) FROM teams"))
	assert.Equal(t, 6, countRows(t, db, "SELECT count(*) FROM team_members"))
	assert.Equal(t, 0, countRows(t, db, `SELECT count(*) FROM information_schema.columns
		WHERE table_schema = 'public' AND column_name = 'organization_id'`))
	assert.Equal(t, 0, countRows(t, db, `SELECT count(*) FROM information_schema.tables
		WHERE table_schema = 'public' AND table_name LIKE 'organization%'`))

	require.NoError(t, m.Migrate(migrationOrganizationsAfter), "and up again")
	assertOrganizationsBackfilled(t, db, s)
}

func assertOrganizationsBackfilled(t *testing.T, db *sql.DB, s orgMigrationSeed) {
	t.Helper()
	assert.Equal(t, 1, countRows(t, db,
		"SELECT count(*) FROM organizations WHERE is_default AND status = 'active' AND name = 'Default organization'"))
	assert.Equal(t, 1, countRows(t, db, "SELECT count(*) FROM organizations"))
	assert.Equal(t, 5, countRows(t, db,
		"SELECT count(*) FROM teams t JOIN organizations o ON o.id = t.organization_id WHERE o.is_default"))
	assert.Equal(t, 3, countRows(t, db, "SELECT count(*) FROM organization_members WHERE role = 'member'"))
	assert.Equal(t, 3, countRows(t, db, `SELECT count(*) FROM organization_members om JOIN users u ON u.id = om.user_id
		WHERE om.default_team_id IS NOT DISTINCT FROM u.default_team_id`))
	assert.Equal(t, 6, countRows(t, db,
		"SELECT count(*) FROM team_members tm JOIN teams t ON t.id = tm.team_id AND t.organization_id = tm.organization_id"),
		"five seeded memberships plus the repaired owner")
	assert.Equal(t, 1, countRows(t, db,
		"SELECT count(*) FROM team_members WHERE team_id = $1 AND user_id = $2 AND role = 'owner'", s.orphanedTeam, s.bob))
	assert.Equal(t, 1, countRows(t, db,
		"SELECT count(*) FROM team_members WHERE team_id = $1 AND user_id = $2 AND role = 'admin'", s.aliceShared, s.bob),
		"existing roles are untouched")
	assert.Equal(t, 1, countRows(t, db, "SELECT count(*) FROM team_invitations WHERE status = 'pending'"))
}

func TestMigration025_OrganizationConstraints(t *testing.T) {
	db, cleanup := newScratchMigrationDB(t)
	defer cleanup()
	m := newMigrator(t, db)
	require.NoError(t, m.Migrate(migrationOrganizationsBefore))
	s := seedPreOrganizationDB(t, db)
	require.NoError(t, m.Migrate(migrationOrganizationsAfter))

	_, err := db.Exec("INSERT INTO organizations (name, slug, is_default) VALUES ('Second', 'second', true)")
	requirePQCode(t, err, "23505")

	var other string
	require.NoError(t, db.QueryRow(
		"INSERT INTO organizations (name, slug) VALUES ('Other', 'other') RETURNING id").Scan(&other))

	_, err = db.Exec("INSERT INTO teams (owner_id, name, slug) VALUES ($1, 'No org', 'no-org')", s.alice)
	requirePQCode(t, err, "23502")

	addMember := `INSERT INTO team_members (team_id, user_id, organization_id) VALUES ($1, $2, $3)`
	var defaultOrg string
	require.NoError(t, db.QueryRow("SELECT id FROM organizations WHERE is_default").Scan(&defaultOrg))
	outsider := uuid.New().String()
	_, err = db.Exec("INSERT INTO users (id, email, name) VALUES ($1, 'eve@example.com', 'Eve')", outsider)
	require.NoError(t, err)
	_, err = db.Exec(addMember, s.aliceShared, outsider, defaultOrg)
	requirePQCode(t, err, "23503") // not a member of the team's organization

	_, err = db.Exec("INSERT INTO organization_members (organization_id, user_id) VALUES ($1, $2)", other, outsider)
	require.NoError(t, err)
	_, err = db.Exec(addMember, s.aliceShared, outsider, other)
	requirePQCode(t, err, "23503") // the row names an organization that is not the team's

	_, err = db.Exec("DELETE FROM organizations WHERE is_default")
	requirePQCode(t, err, "23503") // an organization with teams cannot be deleted

	_, err = db.Exec("DELETE FROM users WHERE id = $1", s.bob)
	require.NoError(t, err, "deleting a user still cascades through teams and memberships")
	assert.Equal(t, 0, countRows(t, db, "SELECT count(*) FROM team_members WHERE user_id = $1", s.bob))
}
