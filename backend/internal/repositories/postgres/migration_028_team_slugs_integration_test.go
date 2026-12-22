//go:build integration

package postgres

import (
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	migrationTeamSlugsBefore = 27
	migrationTeamSlugsAfter  = 28
)

// Collisions between two owners, an existing "-1" slug, a slug of the full
// width, a shared team with the reserved slug, and an owner with two personal
// teams: everything migration 028 has to resolve before its indexes hold.
func TestMigration028_ResolvesCollisions(t *testing.T) {
	db, cleanup := newScratchMigrationDB(t)
	defer cleanup()
	m := newMigrator(t, db)
	require.NoError(t, m.Migrate(migrationTeamSlugsBefore))

	alice, bob := uuid.New().String(), uuid.New().String()
	seedSchemaUser(t, db, alice, "alice@example.com", "alice")
	seedSchemaUser(t, db, bob, "bob@example.com", "bob")
	long := strings.Repeat("x", 50)
	names := map[string]string{}
	seed := func(key, owner, slug string, personal bool, day int) {
		id := uuid.New().String()
		names[id] = key
		seedSchemaTeam(t, db, id, owner, key, slug)
		_, err := db.Exec("UPDATE teams SET is_personal = $2, created_at = timestamptz '2026-01-01' + $3 * interval '1 day' WHERE id = $1",
			id, personal, day)
		require.NoError(t, err)
		if key == "alice default" {
			_, err = db.Exec("UPDATE users SET default_team_id = $2 WHERE id = $1", owner, id)
			require.NoError(t, err)
		}
	}
	seed("bob engineering", bob, "engineering", false, 1)
	seed("alice engineering", alice, "engineering", false, 2)
	seed("alice engineering-1", alice, "engineering-1", false, 3)
	seed("alice long", alice, long, false, 4)
	seed("bob long", bob, long, false, 5)
	seed("bob personal", bob, "private-workspace", true, 6)
	seed("alice old personal", alice, "old", true, 7)
	// Also the suffix alice's own shared team is renamed to.
	seed("alice default", alice, "engineering-2", true, 8)
	seed("alice reserved", alice, "private-workspace", false, 9)

	slugs := func() map[string]string {
		rows, err := db.Query("SELECT id, slug || CASE WHEN is_personal THEN ' (personal)' ELSE '' END FROM teams")
		require.NoError(t, err)
		defer rows.Close() //nolint:errcheck
		got := map[string]string{}
		for rows.Next() {
			var id, slug string
			require.NoError(t, rows.Scan(&id, &slug))
			got[names[id]] = slug
		}
		require.NoError(t, rows.Err())
		return got
	}
	want := map[string]string{
		"bob engineering":     "engineering",
		"alice engineering":   "engineering-2",
		"alice engineering-1": "engineering-1",
		"alice long":          long,
		"bob long":            long[:48] + "-1",
		"bob personal":        "private-workspace (personal)",
		"alice old personal":  "old",
		"alice default":       "engineering-2 (personal)",
		"alice reserved":      "private-workspace-1",
	}

	require.NoError(t, m.Migrate(migrationTeamSlugsAfter))
	assert.Equal(t, want, slugs())
	assert.Equal(t, 3, countRows(t, db, `SELECT count(*) FROM audit_events e JOIN teams t ON t.id::text = e.team_id AND t.organization_id::text = e.organization_id
		WHERE e.operation = 'team.updated' AND e.actor_type = 'system' AND e.metadata->'slug'->>'new' = t.slug`),
		"one audit event per rename")
	assert.Equal(t, 1, countRows(t, db, "SELECT count(*) FROM audit_events WHERE metadata ? 'is_personal' AND organization_id IS NOT NULL"))

	insert := `INSERT INTO teams (owner_id, name, slug, is_personal, organization_id)
		SELECT $1, 'n', $2, $3, id FROM organizations WHERE is_default`
	_, err := db.Exec(insert, alice, "engineering", false)
	requirePQCode(t, err, "23505")
	_, err = db.Exec(insert, bob, "second-home", true)
	requirePQCode(t, err, "23505")

	// Alice's personal and shared team share "engineering-2", which the
	// constraint restored by the down migration does not allow.
	require.NoError(t, m.Migrate(migrationTeamSlugsBefore), "migrate down")
	assert.Equal(t, 1, countRows(t, db, "SELECT count(*) FROM teams WHERE slug = 'engineering-2-1' AND NOT is_personal"))
	require.NoError(t, m.Migrate(migrationTeamSlugsAfter), "and up again")
}
