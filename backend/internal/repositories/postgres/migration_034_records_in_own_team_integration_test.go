//go:build integration

package postgres

import (
	"database/sql"
	"fmt"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	// The last migration of v0.23.1, the release this upgrade starts from.
	migrationOwnTeamRelease = 30
	migrationOwnTeamBefore  = 33
	migrationOwnTeamAfter   = 34
)

// ownTeamFixture is a v0.23.1 database with every kind of misplaced record.
// Alpha has two projects, beta one, and gamma neither a project nor a feed.
type ownTeamFixture struct {
	t                          *testing.T
	db                         *sql.DB
	user                       string
	alpha, beta, gamma         string
	alphaOld, alphaNew, betaPr string
	alphaFeed, betaFeed        string
	ids                        map[string]string
}

func (f *ownTeamFixture) exec(query string, args ...any) {
	f.t.Helper()
	_, err := f.db.Exec(query, args...)
	require.NoError(f.t, err)
}

func (f *ownTeamFixture) str(query string, args ...any) string {
	f.t.Helper()
	var s sql.NullString
	require.NoError(f.t, f.db.QueryRow(query, args...).Scan(&s), query)
	return s.String
}

func (f *ownTeamFixture) project(team, slug, created string) string {
	id := uuid.New().String()
	f.exec(`INSERT INTO projects (id, user_id, name, slug, team_id, created_at) VALUES ($1, $2, $3, $3, $4, $5)`,
		id, f.user, slug, team, created)
	return id
}

func (f *ownTeamFixture) feed(team, name string) string {
	id := uuid.New().String()
	f.exec(`INSERT INTO feeds (id, team_id, name, created_by_user_id) VALUES ($1, $2, $3, $4)`, id, team, name, f.user)
	return id
}

func (f *ownTeamFixture) artifact(key, team, project, slug string) {
	f.ids[key] = uuid.New().String()
	f.exec(`INSERT INTO artifacts (id, slug, user_id, content, title, team_id, project_id, updated_at, version)
		VALUES ($1, $2, $3, 'c', $2, $4, $5, '2026-01-02', 7)`, f.ids[key], slug, f.user, team, project)
}

// blueprint creates one a second after the previous, so the order is defined.
func (f *ownTeamFixture) blueprint(key, team, project, path string) {
	f.ids[key] = uuid.New().String()
	f.exec(`INSERT INTO blueprints (id, slug, user_id, content, title, team_id, project_id, path, created_at, updated_at, version)
		VALUES ($1, $2, $3, 'c', $2, $4, $5, $6, timestamptz '2026-01-01' + $7 * interval '1 second', '2026-01-02', 7)`,
		f.ids[key], key, f.user, team, project, path, len(f.ids))
}

func (f *ownTeamFixture) memory(key, team, project string) {
	f.ids[key] = uuid.New().String()
	f.exec(`INSERT INTO memories (id, user_id, text, team_id, project_id, updated_at, version)
		VALUES ($1, $2, 'm', $3, $4, '2026-01-02', 7)`, f.ids[key], f.user, team, project)
}

func (f *ownTeamFixture) feedItem(key, team, feed string, project any) {
	f.ids[key] = uuid.New().String()
	f.exec(`INSERT INTO feed_items (id, team_id, feed_id, project_id, title, content, excerpt, ai_assistant_name, posted_by_user_id)
		VALUES ($1, $2, $3, $4, 't', 'c', 'e', 'ai', $5)`, f.ids[key], team, feed, project, f.user)
}

func (f *ownTeamFixture) projectOf(table, key string) string {
	f.t.Helper()
	return f.str("SELECT project_id FROM "+table+" WHERE id = $1", f.ids[key])
}

func (f *ownTeamFixture) path(key string) string {
	f.t.Helper()
	return f.str("SELECT path || CASE WHEN path_derived THEN '' ELSE ' (fixed)' END FROM blueprints WHERE id = $1", f.ids[key])
}

// snapshot is every row of every table the migration writes to.
func (f *ownTeamFixture) snapshot() map[string]string {
	f.t.Helper()
	got := map[string]string{}
	for _, table := range []string{"prompts", "artifacts", "blueprints", "memories", "feed_items",
		"resource_relations", "resource_freshness", "freshness_rules", "resource_write_events", "projects", "feeds"} {
		got[table] = f.str("SELECT string_agg(r::text, E'\n' ORDER BY id) FROM " + table + " r")
	}
	return got
}

func newOwnTeamFixture(t *testing.T, db *sql.DB) *ownTeamFixture {
	t.Helper()
	f := &ownTeamFixture{t: t, db: db, user: uuid.New().String(), ids: map[string]string{},
		alpha: uuid.New().String(), beta: uuid.New().String(), gamma: uuid.New().String()}
	seedSchemaUser(t, db, f.user, "alice@example.com", "alice")
	seedSchemaTeam(t, db, f.alpha, f.user, "alpha", "alpha")
	seedSchemaTeam(t, db, f.beta, f.user, "beta", "beta")
	seedSchemaTeam(t, db, f.gamma, f.user, "gamma", "gamma")
	f.alphaNew = f.project(f.alpha, "newer", "2026-01-02")
	f.alphaOld = f.project(f.alpha, "older", "2026-01-01")
	f.betaPr = f.project(f.beta, "beta", "2026-01-01")
	f.alphaFeed = f.feed(f.alpha, "alpha")
	f.betaFeed = f.feed(f.beta, "beta")
	return f
}

func (f *ownTeamFixture) seedMisplaced() {
	// The same slug in each other's project.
	f.artifact("alpha artifact", f.alpha, f.betaPr, "same")
	f.artifact("beta artifact", f.beta, f.alphaOld, "same")
	f.artifact("placed artifact", f.alpha, f.alphaNew, "placed")
	f.exec(`UPDATE artifacts SET locked_by = $2, locked_at = '2026-01-03', lock_comment = 'keep' WHERE id = $1`,
		f.ids["alpha artifact"], f.user)

	f.blueprint("own-claude", f.alpha, f.alphaOld, "CLAUDE.md")
	f.blueprint("lost-claude", f.alpha, f.betaPr, "CLAUDE.md")
	f.blueprint("lost-claude-2", f.alpha, f.betaPr, "CLAUDE-2.md")
	f.blueprint("own-skill", f.alpha, f.alphaOld, ".claude/skills/go/SKILL.md")
	f.blueprint("lost-skill", f.alpha, f.betaPr, ".claude/skills/go/SKILL.md")
	f.blueprint("own-dotfile", f.alpha, f.alphaOld, "sub/.cursorrules")
	f.blueprint("lost-dotfile", f.alpha, f.betaPr, "sub/.cursorrules")
	f.blueprint("beta-claude", f.beta, f.alphaNew, "CLAUDE.md")

	f.memory("alpha memory", f.alpha, f.betaPr)
	f.memory("gamma memory", f.gamma, f.betaPr)
	f.memory("placed memory", f.alpha, f.alphaNew)
	f.ids["alpha prompt"] = uuid.New().String()
	f.exec(`INSERT INTO prompts (id, name, slug, body, user_id, team_id, project_id, updated_at, version)
		VALUES ($1, 'p', 'p', 'b', $2, $3, $4, '2026-01-02', 7)`, f.ids["alpha prompt"], f.user, f.alpha, f.betaPr)

	f.feedItem("both", f.alpha, f.betaFeed, f.betaPr)
	f.feedItem("project only", f.alpha, f.alphaFeed, f.betaPr)
	f.feedItem("feed only", f.alpha, f.betaFeed, f.alphaNew)
	f.feedItem("gamma item", f.gamma, f.betaFeed, nil)

	f.ids["relation"], f.ids["state"], f.ids["rule"] = uuid.New().String(), uuid.New().String(), uuid.New().String()
	f.exec(`INSERT INTO resource_relations (id, team_id, project_id, from_type, from_id, to_type, to_id, relation_type, origin, status)
		VALUES ($1, $2, $3, 'artifact', $4, 'memory', $5, 'explained-by', 'ai', 'confirmed')`,
		f.ids["relation"], f.alpha, f.betaPr, f.ids["alpha artifact"], f.ids["alpha memory"])
	// The state's record is well placed: the state follows it, not the rule.
	f.exec(`INSERT INTO resource_freshness (id, team_id, project_id, resource_type, resource_id, status, since, reason)
		VALUES ($1, $2, $3, 'memory', $4, 'stale', now(), 'r')`, f.ids["state"], f.alpha, f.betaPr, f.ids["placed memory"])
	f.exec(`INSERT INTO freshness_rules (id, team_id, project_id, resource_types, threshold_days)
		VALUES ($1, $2, $3, '{memory}', 30)`, f.ids["rule"], f.alpha, f.betaPr)
	f.exec(`INSERT INTO resource_write_events (team_id, project_id, resource_type, resource_id, action, source)
		VALUES ($1, $2, 'memory', $3, 'create', 'web')`, f.alpha, f.betaPr, f.ids["alpha memory"])
}

func (f *ownTeamFixture) assertMoved() {
	t := f.t
	t.Helper()
	for key, table := range map[string]string{"alpha artifact": "artifacts", "lost-claude": "blueprints",
		"alpha memory": "memories", "alpha prompt": "prompts", "relation": "resource_relations", "rule": "freshness_rules"} {
		assert.Equal(t, f.alphaOld, f.projectOf(table, key), "%s goes to the team's oldest project", key)
	}
	assert.Equal(t, f.betaPr, f.projectOf("artifacts", "beta artifact"))
	assert.Equal(t, f.betaPr, f.projectOf("blueprints", "beta-claude"))
	assert.Equal(t, f.alphaNew, f.projectOf("artifacts", "placed artifact"), "a well placed record stays")
	assert.Equal(t, f.alphaNew, f.projectOf("resource_freshness", "state"))
	assert.Equal(t, "false", f.str("SELECT enabled FROM freshness_rules WHERE id = $1", f.ids["rule"]))

	for key, want := range map[string]string{
		"own-claude":    "CLAUDE.md",
		"lost-claude":   "CLAUDE-3.md (fixed)", // CLAUDE-2.md belongs to one that moves too
		"lost-claude-2": "CLAUDE-2.md",
		"own-skill":     ".claude/skills/go/SKILL.md",
		"lost-skill":    ".claude/skills/go-2/SKILL.md (fixed)",
		"lost-dotfile":  "sub/.cursorrules-2 (fixed)",
		"beta-claude":   "CLAUDE.md",
	} {
		assert.Equal(t, want, f.path(key), key)
	}

	item := func(key string) [2]string {
		return [2]string{f.str("SELECT feed_id FROM feed_items WHERE id = $1", f.ids[key]), f.projectOf("feed_items", key)}
	}
	assert.Equal(t, [2]string{f.alphaFeed, ""}, item("both"))
	assert.Equal(t, [2]string{f.alphaFeed, ""}, item("project only"))
	assert.Equal(t, [2]string{f.alphaFeed, f.alphaNew}, item("feed only"))

	// Gamma had nowhere to put them.
	gammaProject := f.str("SELECT id FROM projects WHERE team_id = $1", f.gamma)
	assert.Equal(t, gammaProject, f.projectOf("memories", "gamma memory"))
	gammaFeed := f.str("SELECT id FROM feeds WHERE team_id = $1", f.gamma)
	assert.Equal(t, [2]string{gammaFeed, ""}, item("gamma item"))

	assert.Zero(t, countRows(t, f.db, `SELECT count(*) FROM (
			SELECT updated_at::timestamp, version, slug FROM artifacts UNION ALL SELECT updated_at::timestamp, version, slug FROM blueprints
			UNION ALL SELECT updated_at::timestamp, version, slug FROM prompts UNION ALL SELECT updated_at, version, 'm' FROM memories) r
		WHERE updated_at <> '2026-01-02' OR version <> 7 OR slug LIKE '%-%-%-%-%'`), "a move is not an edit")
	assert.Equal(t, "keep", f.str("SELECT lock_comment FROM artifacts WHERE id = $1 AND locked_by IS NOT NULL", f.ids["alpha artifact"]))
	assert.Equal(t, 1, countRows(t, f.db, "SELECT count(*) FROM resource_write_events WHERE project_id = $1", f.betaPr), "history stays")

	assert.Equal(t, 10, countRows(t, f.db, `SELECT count(*) FROM audit_events
		WHERE operation LIKE '%.move' AND actor_type = 'system' AND resource_name IS NULL AND organization_id IS NOT NULL
		  AND project_id = metadata->>'to_project_id' AND metadata->>'from_project_id' IS NOT NULL`),
		"one audit event per prompt, artifact, blueprint and memory")
}

func TestMigration034_MovesMisplacedRecordsAndBack(t *testing.T) {
	db, cleanup := newScratchMigrationDB(t)
	defer cleanup()
	m := newMigrator(t, db)
	require.NoError(t, m.Migrate(migrationOwnTeamRelease))
	f := newOwnTeamFixture(t, db)
	f.seedMisplaced()
	require.NoError(t, m.Migrate(migrationOwnTeamBefore))
	before := f.snapshot()

	require.NoError(t, m.Migrate(migrationOwnTeamAfter))
	f.assertMoved()

	// Down restores everything but what it created and the rule it switched off.
	f.exec("UPDATE freshness_rules SET enabled = true")
	require.NoError(t, m.Migrate(migrationOwnTeamBefore), "migrate down")
	f.exec("DELETE FROM projects WHERE team_id = $1", f.gamma)
	f.exec("DELETE FROM feeds WHERE team_id = $1", f.gamma)
	assert.Equal(t, before, f.snapshot())

	f.exec("DELETE FROM audit_events")
	require.NoError(t, m.Migrate(migrationOwnTeamAfter), "and up again")
	f.assertMoved()
}

// What was changed after the move is not overwritten by the down migration,
// and what no longer fits in the old project stays.
func TestMigration034_DownKeepsLaterChanges(t *testing.T) {
	db, cleanup := newScratchMigrationDB(t)
	defer cleanup()
	m := newMigrator(t, db)
	require.NoError(t, m.Migrate(migrationOwnTeamRelease))
	f := newOwnTeamFixture(t, db)
	f.seedMisplaced()
	require.NoError(t, m.Migrate(migrationOwnTeamAfter))

	f.exec("UPDATE memories SET project_id = $2 WHERE id = $1", f.ids["alpha memory"], f.alphaNew)
	f.exec("UPDATE blueprints SET path = 'docs/CLAUDE.md' WHERE id = $1", f.ids["lost-claude"])
	f.artifact("beta taken", f.beta, f.betaPr, "taken")
	f.exec("UPDATE artifacts SET slug = 'taken' WHERE id = $1", f.ids["alpha artifact"])

	require.NoError(t, m.Migrate(migrationOwnTeamBefore), "migrate down")
	assert.Equal(t, f.alphaNew, f.projectOf("memories", "alpha memory"), "moved again")
	assert.Equal(t, f.betaPr, f.projectOf("blueprints", "lost-claude"))
	assert.Equal(t, "docs/CLAUDE.md (fixed)", f.path("lost-claude"), "path changed again")
	assert.Equal(t, ".claude/skills/go/SKILL.md", f.path("lost-skill"))
	assert.Equal(t, f.alphaOld, f.projectOf("artifacts", "alpha artifact"), "slug taken in the old project")
	assert.Equal(t, f.alphaOld, f.projectOf("artifacts", "beta artifact"))
}

func TestMigration034_FailureLeavesEverythingAsItWas(t *testing.T) {
	db, cleanup := newScratchMigrationDB(t)
	defer cleanup()
	m := newMigrator(t, db)
	require.NoError(t, m.Migrate(migrationOwnTeamRelease))
	f := newOwnTeamFixture(t, db)
	f.seedMisplaced()
	require.NoError(t, m.Migrate(migrationOwnTeamBefore))
	before := f.snapshot()

	// Makes a statement fail after the records were moved.
	f.exec("CREATE FUNCTION clear_feed_items_project() RETURNS void LANGUAGE sql AS ''")
	require.ErrorContains(t, m.Migrate(migrationOwnTeamAfter), "clear_feed_items_project")
	assert.Equal(t, before, f.snapshot())
	assert.False(t, tableExists(t, db, "misplaced_record_moves"))
	assert.Zero(t, countRows(t, db, "SELECT count(*) FROM audit_events WHERE operation LIKE '%.move'"))

	f.exec("DROP FUNCTION clear_feed_items_project()")
	require.NoError(t, m.Force(migrationOwnTeamBefore))
	require.NoError(t, m.Migrate(migrationOwnTeamAfter))
	f.assertMoved()
}

func TestMigration034_WellPlacedRecordsAndConstraints(t *testing.T) {
	db, cleanup := newScratchMigrationDB(t)
	defer cleanup()
	m := newMigrator(t, db)
	require.NoError(t, m.Migrate(migrationOwnTeamRelease))
	f := newOwnTeamFixture(t, db)
	f.artifact("artifact", f.alpha, f.alphaNew, "a")
	f.blueprint("blueprint", f.alpha, f.alphaNew, "CLAUDE.md")
	f.memory("memory", f.alpha, f.alphaNew)
	f.feedItem("item", f.alpha, f.alphaFeed, f.alphaNew)
	f.feedItem("no project", f.alpha, f.alphaFeed, nil)
	require.NoError(t, m.Migrate(migrationOwnTeamBefore))
	before := f.snapshot()

	require.NoError(t, m.Migrate(migrationOwnTeamAfter))
	assert.Equal(t, before, f.snapshot())
	assert.Zero(t, countRows(t, db, "SELECT (SELECT count(*) FROM misplaced_record_moves) + (SELECT count(*) FROM audit_events)"))

	for table, key := range map[string]string{"artifacts": "artifact", "blueprints": "blueprint", "memories": "memory", "feed_items": "item"} {
		_, err := db.Exec(fmt.Sprintf("UPDATE %s SET project_id = $2 WHERE id = $1", table), f.ids[key], f.betaPr)
		requirePQCode(t, err, "23503")
	}
	_, err := db.Exec("UPDATE feed_items SET feed_id = $2 WHERE id = $1", f.ids["item"], f.betaFeed)
	requirePQCode(t, err, "23503")

	// Deleting a project takes its records and keeps its feed items.
	f.exec("DELETE FROM projects WHERE id = $1", f.alphaNew)
	assert.Zero(t, countRows(t, db, "SELECT count(*) FROM memories"))
	assert.Equal(t, 2, countRows(t, db, "SELECT count(*) FROM feed_items WHERE team_id = $1 AND project_id IS NULL", f.alpha))
	f.exec("DELETE FROM teams WHERE id = $1", f.alpha)
	assert.Zero(t, countRows(t, db, "SELECT count(*) FROM feed_items"))
}

// During a rolling upgrade the old server still writes, and takes its locks in
// another order than the migration. The migration must give way instead of ending
// in a deadlock, which would leave the schema version dirty and the new server
// unable to start.
func TestMigration034_GivesWayToARunningTransaction(t *testing.T) {
	cases := map[string]struct {
		first string
		then  []string
	}{
		"deleting a team or a user": {
			first: "DELETE FROM artifacts WHERE false",
			then: []string{
				"DELETE FROM feeds WHERE false", "DELETE FROM projects WHERE false",
				"DELETE FROM prompts WHERE false", "DELETE FROM teams WHERE false",
				"DELETE FROM users WHERE false",
			},
		},
		"retiring an account": {
			first: "SELECT 1 FROM users FOR UPDATE",
			then:  []string{"UPDATE prompts SET locked_by = NULL WHERE false"},
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			db, cleanup := newScratchMigrationDB(t)
			defer cleanup()
			m := newMigrator(t, db)
			require.NoError(t, m.Migrate(migrationOwnTeamRelease))
			f := newOwnTeamFixture(t, db)
			f.seedMisplaced()
			require.NoError(t, m.Migrate(migrationOwnTeamBefore))

			tx, err := db.Begin()
			require.NoError(t, err)
			defer tx.Rollback() //nolint:errcheck
			_, err = tx.Exec(tc.first)
			require.NoError(t, err)

			migrated := make(chan error, 1)
			go func() { migrated <- m.Migrate(migrationOwnTeamAfter) }()
			require.Eventually(t, func() bool {
				var waiting int
				err := db.QueryRow(`SELECT count(*) FROM pg_stat_activity
					WHERE datname = current_database() AND wait_event_type = 'Lock'`).Scan(&waiting)
				return err == nil && waiting > 0
			}, 10*time.Second, 5*time.Millisecond, "the migration waits for the transaction")

			for _, statement := range tc.then {
				_, err = tx.Exec(statement)
				require.NoError(t, err, statement)
			}
			require.NoError(t, tx.Commit())
			require.NoError(t, <-migrated)
			f.assertMoved()
		})
	}
}
