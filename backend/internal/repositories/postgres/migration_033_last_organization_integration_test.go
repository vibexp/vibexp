//go:build integration

package postgres

import (
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	migrationLastOrganizationBefore = 32
	migrationLastOrganizationAfter  = 33
)

func TestMigration033_LastOrganization(t *testing.T) {
	db, cleanup := newScratchMigrationDB(t)
	defer cleanup()
	m := newMigrator(t, db)
	require.NoError(t, m.Migrate(migrationLastOrganizationBefore))
	exec := func(query string, args ...any) {
		t.Helper()
		_, err := db.Exec(query, args...)
		require.NoError(t, err)
	}
	text := func(query string, args ...any) string {
		t.Helper()
		var got string
		require.NoError(t, db.QueryRow(query, args...).Scan(&got))
		return got
	}
	first := text(`SELECT id FROM organizations WHERE is_default`)
	second := text(`INSERT INTO organizations (name, slug) VALUES ('Second', 'second') RETURNING id`)
	user := func(name string) string {
		id := uuid.NewString()
		seedSchemaUser(t, db, id, name+"@example.com", name)
		return id
	}
	team := func(owner, organization, slug string, personal bool) string {
		id := uuid.NewString()
		exec(`INSERT INTO teams (id, owner_id, organization_id, name, slug, is_personal) VALUES ($1, $2, $3, $4, $4, $5)`,
			id, owner, organization, slug, personal)
		return id
	}
	setDefaults := func(user string, ofUser, ofMembership any) {
		exec(`UPDATE users SET default_team_id = $2 WHERE id = $1`, user, ofUser)
		exec(`UPDATE organization_members SET default_team_id = $2 WHERE user_id = $1 AND organization_id = $3`,
			user, ofMembership, first)
	}
	remove := func(user string) {
		exec(`UPDATE organization_members SET removed_at = now(), purge_after = now() WHERE user_id = $1 AND organization_id = $2`,
			user, first)
	}

	type want struct{ defaultTeam, last string } // of the first organization; "" is NULL
	wants := map[string]want{}

	inSync := user("in-sync")
	home := team(inSync, first, "private-workspace", true)
	setDefaults(inSync, home, home)
	wants[inSync] = want{home, first}

	differs := user("differs")
	stale, read := team(differs, first, "private-workspace", true), team(differs, first, "read", false)
	setDefaults(differs, read, stale)
	wants[differs] = want{read, first}

	unset := user("unset")
	workspace := team(unset, first, "private-workspace", true)
	wants[unset] = want{workspace, first}

	bare := user("bare")
	wants[bare] = want{"", first}

	inBoth := user("in-both")
	exec(`INSERT INTO organization_members (organization_id, user_id) VALUES ($1, $2)`, second, inBoth)
	ofFirst, ofSecond := team(inBoth, first, "private-workspace", true), team(inBoth, second, "private-workspace", true)
	setDefaults(inBoth, ofSecond, nil)
	wants[inBoth] = want{ofFirst, second}

	removed := user("removed")
	frozen := team(removed, first, "private-workspace", true)
	setDefaults(removed, frozen, frozen)
	remove(removed)
	wants[removed] = want{frozen, ""}

	transferred := user("transferred")
	remove(transferred)
	wants[transferred] = want{"", ""}

	moved := user("moved")
	exec(`INSERT INTO organization_members (organization_id, user_id) VALUES ($1, $2)`, second, moved)
	left := team(moved, first, "private-workspace", true)
	setDefaults(moved, left, left)
	remove(moved)
	wants[moved] = want{left, second}

	check := func() {
		t.Helper()
		for id, want := range wants {
			name := text(`SELECT name FROM users WHERE id = $1`, id)
			assert.Equal(t, want.defaultTeam, text(`SELECT COALESCE(default_team_id::text, '') FROM organization_members
				WHERE user_id = $1 AND organization_id = $2`, id, first), "%s: default team", name)
			assert.Equal(t, want.last,
				text(`SELECT COALESCE(last_organization_id::text, '') FROM users WHERE id = $1`, id), "%s: last organization", name)
		}
		assert.Equal(t, ofSecond, text(`SELECT default_team_id FROM organization_members
			WHERE user_id = $1 AND organization_id = $2`, inBoth, second), "each membership has its own")
	}
	require.NoError(t, m.Migrate(migrationLastOrganizationAfter), "migrate up")
	check()

	require.NoError(t, m.Migrate(migrationLastOrganizationBefore), "migrate down over populated rows")
	for id, team := range map[string]string{inSync: home, differs: read, unset: workspace, bare: "", inBoth: ofSecond, removed: frozen} {
		assert.Equal(t, team, text(`SELECT COALESCE(default_team_id::text, '') FROM users WHERE id = $1`, id),
			text(`SELECT name FROM users WHERE id = $1`, id))
	}

	require.NoError(t, m.Migrate(migrationLastOrganizationAfter), "and up again")
	check()
}
