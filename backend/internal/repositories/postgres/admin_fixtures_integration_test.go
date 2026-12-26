//go:build integration

package postgres

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/vibexp/vibexp/internal/models"
)

// Fixtures of the admin and organization views' integration tests. The tests of
// the instance-wide users and teams lists, which most of them were written for,
// went with those lists (#1783).
//
// The database is shared, so every fixture is scoped by a per-test token or by
// ids of its own rather than by truncating tables other tests rely on.

// adminListFixture names three seeded rows of a list by how much they hold, for
// expectedAdminOrder.
type adminListFixture struct {
	heavy string // at least one of every resource type
	light string // one prompt only
	empty string // nothing at all
}

// insertAdminListUser seeds a user whose email carries token (for scoping) and
// label (for identification), returning its id.
func insertAdminListUser(t *testing.T, token, label string) string {
	t.Helper()
	id := uuid.New().String()
	_, err := integrationDB.ExecContext(context.Background(),
		`WITH u AS (INSERT INTO users (id, email, name) VALUES ($1, $2, $3) RETURNING id)
		 INSERT INTO organization_members (organization_id, user_id)
		 SELECT o.id, u.id FROM u CROSS JOIN organizations o WHERE o.is_default`,
		id, token+"-"+label+"@admin-list.test", "Admin List "+label)
	require.NoError(t, err)
	return id
}

// adminListExec runs one fixture statement.
func adminListExec(t *testing.T, query string, args ...any) {
	t.Helper()
	_, err := integrationDB.ExecContext(context.Background(), query, args...)
	require.NoError(t, err)
}

func int64p(v int64) *int64 { return &v }

// expectedAdminOrder orders the fixture's users by vals (heavy, light, empty) in
// dir, breaking ties by ascending id exactly as the ", u.id" tie-breaker does.
func expectedAdminOrder(f adminListFixture, vals [3]int64, dir string) []string {
	type row struct {
		id string
		v  int64
	}
	rows := []row{{f.heavy, vals[0]}, {f.light, vals[1]}, {f.empty, vals[2]}}
	less := func(a, b row) bool {
		if a.v != b.v {
			if dir == "asc" {
				return a.v < b.v
			}
			return a.v > b.v
		}
		return a.id < b.id
	}
	for i := range rows {
		for j := i + 1; j < len(rows); j++ {
			if less(rows[j], rows[i]) {
				rows[i], rows[j] = rows[j], rows[i]
			}
		}
	}
	return []string{rows[0].id, rows[1].id, rows[2].id}
}

// insertAdminTeamListTeam seeds a team named after token and label, owned by
// ownerID, returning its id. No team_members row is added.
func insertAdminTeamListTeam(t *testing.T, token, label, ownerID string, createdAt time.Time) string {
	t.Helper()
	id := uuid.New().String()
	adminListExec(t, "INSERT INTO teams (id, owner_id, name, slug, created_at, organization_id) VALUES ($1, $2, $3, $4, $5, (SELECT id FROM organizations WHERE is_default))",
		id, ownerID, token+" "+label, token+"-"+label, createdAt)
	return id
}

// accessDay is the day most fixture accesses happen on.
var accessDay = time.Date(2026, 4, 7, 12, 0, 0, 0, time.UTC)

// insertAccessEvent records one resource access at an explicit time.
func insertAccessEvent(t *testing.T, teamID, userID, resourceType, resourceID, source string, at time.Time) {
	t.Helper()
	adminListExec(t, "INSERT INTO resource_access_events "+
		"(team_id, user_id, resource_type, resource_id, source, created_at) VALUES ($1, $2, $3, $4, $5, $6)",
		teamID, userID, resourceType, resourceID, source, at)
}

// adminAccessFixture is the seeded population.
type adminAccessFixture struct {
	user, teamA, teamB, projectA, projectB string
	prompt, memory, agent, deleted         string
}

// seedAdminAccessFixture seeds, for one user across two teams (one of which
// the user is NOT a member of):
//
//	prompt (team A)  4 accesses: 3 web on accessDay, 1 mcp the next day
//	memory (team B)  2 cli accesses
//	project B        2 web accesses (ties with the memory)
//	agent (team A)   1 api access
//	deleted artifact 1 web access (resource_id joins nothing)
//
// plus a teammate's 5 accesses to the prompt and one of the user's accesses
// just outside the window, both of which must be excluded.
func seedAdminAccessFixture(t *testing.T) adminAccessFixture {
	t.Helper()
	f := adminAccessFixture{
		user: insertAdminListUser(t, "acc"+uuid.New().String()[:8], "user"),
	}
	teammate := insertAdminListUser(t, "acc"+uuid.New().String()[:8], "teammate")
	f.teamA = insertTestTeam(t, f.user)
	f.teamB = insertTestTeam(t, teammate)
	f.projectA = insertTestProject(t, f.user, f.teamA)
	f.projectB = insertTestProject(t, teammate, f.teamB)

	f.prompt = insertTestPrompt(t, f.user, f.teamA, f.projectA, "secret title", "body", "published")
	f.memory = uuid.New().String()
	adminListExec(t, "INSERT INTO memories (id, user_id, team_id, project_id, text) VALUES ($1, $2, $3, $4, 'm')",
		f.memory, teammate, f.teamB, f.projectB)
	f.agent = insertTestAgent(t, f.user, f.teamA)
	f.deleted = uuid.New().String()

	for i := 0; i < 3; i++ {
		insertAccessEvent(t, f.teamA, f.user, "prompt", f.prompt, "web", accessDay)
	}
	insertAccessEvent(t, f.teamA, f.user, "prompt", f.prompt, "mcp", accessDay.AddDate(0, 0, 1))
	insertAccessEvent(t, f.teamB, f.user, "memory", f.memory, "cli", accessDay)
	insertAccessEvent(t, f.teamB, f.user, "memory", f.memory, "cli", accessDay)
	insertAccessEvent(t, f.teamB, f.user, "project", f.projectB, "web", accessDay)
	insertAccessEvent(t, f.teamB, f.user, "project", f.projectB, "web", accessDay)
	insertAccessEvent(t, f.teamA, f.user, "agent", f.agent, "api", accessDay)
	insertAccessEvent(t, f.teamA, f.user, "artifact", f.deleted, "web", accessDay)
	for i := 0; i < 5; i++ {
		insertAccessEvent(t, f.teamA, teammate, "prompt", f.prompt, "web", accessDay)
	}
	insertAccessEvent(t, f.teamA, f.user, "prompt", f.prompt, "web", accessDay.AddDate(0, 0, -10))
	return f
}

// normalizeSourcePoints puts buckets in UTC so assertions compare instants.
func normalizeSourcePoints(points []models.AdminSourcePoint) []models.AdminSourcePoint {
	out := make([]models.AdminSourcePoint, len(points))
	for i, p := range points {
		out[i] = models.AdminSourcePoint{Bucket: p.Bucket.UTC(), Source: p.Source, Count: p.Count}
	}
	return out
}

// insightsDay is the fixed day most fixture rows are created on.
var insightsDay = time.Date(2026, 3, 10, 12, 0, 0, 0, time.UTC)

// adminInsightsFixture is the seeded population.
type adminInsightsFixture struct {
	user, teammate           string
	teamA, teamB             string
	projectA1, projectA2     string
	projectB                 string
	phantomPrompt, edited    string
	expectedEvents           int
	expectedUpdatedResources []string
}

// seedAdminInsightsFixture seeds, for one user:
//
//	team A (member): 2 prompts + 1 artifact + 1 blueprint in project A1,
//	  1 memory in project A2 (naive timestamp at a day edge), 1 agent, 1 feed,
//	  1 feed item (posted_at, attached to project A1), 1 comment, 1 attachment
//	team B (NOT a member): 1 prompt in project B, 1 memory in project B
//
// plus a teammate's prompt in project A1 that must be excluded everywhere.
// One of the user's prompts is "phantom-updated" (updated_at 500ms after
// created_at, as split time.Now() calls produce) and one is genuinely edited.
func seedAdminInsightsFixture(t *testing.T) adminInsightsFixture {
	t.Helper()
	ctx := context.Background()
	f := adminInsightsFixture{
		user:     insertAdminListUser(t, "ins"+uuid.New().String()[:8], "user"),
		teammate: insertAdminListUser(t, "ins"+uuid.New().String()[:8], "teammate"),
	}
	f.teamA = insertTestTeam(t, f.user)
	f.teamB = insertTestTeam(t, f.teammate)
	membership := "INSERT INTO team_members (team_id, user_id, role, organization_id) VALUES ($1, $2, $3, (SELECT organization_id FROM teams WHERE id = $1))"
	adminListExec(t, membership, f.teamA, f.teammate, "member")

	f.projectA1 = insertTestProject(t, f.user, f.teamA)
	f.projectA2 = insertTestProject(t, f.user, f.teamA)
	f.projectB = insertTestProject(t, f.teammate, f.teamB)

	f.phantomPrompt = insertTestPrompt(t, f.user, f.teamA, f.projectA1, "p", "body", "published")
	f.edited = insertTestPrompt(t, f.user, f.teamA, f.projectA1, "p", "body", "published")
	insertTestPrompt(t, f.user, f.teamB, f.projectB, "p", "body", "published")
	insertTestPrompt(t, f.teammate, f.teamA, f.projectA1, "teammate", "body", "published")
	artifactID := insertTestArtifact(t, f.user, f.teamA, f.projectA1, "a", "content", "active")
	adminListExec(t, "INSERT INTO blueprints (id, user_id, team_id, project_id, slug, title, content, path) "+
		"VALUES ($1, $2, $3, $4, $5, 'b', 'content', 'CLAUDE.md')",
		uuid.New().String(), f.user, f.teamA, f.projectA1, "bp-"+uuid.New().String()[:8])
	insertTestAgent(t, f.user, f.teamA)
	feedID := uuid.New().String()
	adminListExec(t, "INSERT INTO feeds (id, team_id, name, created_by_user_id) VALUES ($1, $2, 'feed', $3)",
		feedID, f.teamA, f.user)
	adminListExec(t, "INSERT INTO feed_items "+
		"(id, team_id, feed_id, project_id, title, content, excerpt, ai_assistant_name, posted_by_user_id, posted_at) "+
		"VALUES ($1, $2, $3, $4, 'item', 'content', 'excerpt', 'Claude Code', $5, $6)",
		uuid.New().String(), f.teamA, feedID, f.projectA1, f.user,
		time.Date(2026, 3, 11, 23, 59, 59, 0, time.UTC))
	adminListExec(t, "INSERT INTO comments (team_id, resource_type, resource_id, user_id, content) "+
		"VALUES ($1, 'artifact', $2, $3, 'nice')", f.teamA, artifactID, f.user)
	adminListExec(t, "INSERT INTO attachments "+
		"(team_id, user_id, owner_type, owner_id, file_name, content_type, size_bytes, gcs_object_key) "+
		"VALUES ($1, $2, 'artifact', $3, $4, 'text/plain', 1, $4)",
		f.teamA, f.user, artifactID, "a-"+uuid.New().String())

	// Memories are inserted with explicit NAIVE timestamps (the table's family),
	// so the BEFORE UPDATE trigger never gets a chance to bump updated_at. The
	// team-A one sits exactly on a day boundary; the team-B one one second
	// before the end of the series window below.
	memory := "INSERT INTO memories (id, user_id, team_id, project_id, text, created_at, updated_at) " +
		"VALUES ($1, $2, $3, $4, 'remember', $5::timestamp, $5::timestamp)"
	adminListExec(t, memory, uuid.New().String(), f.user, f.teamA, f.projectA2, "2026-03-11 00:00:00")
	adminListExec(t, memory, uuid.New().String(), f.user, f.teamB, f.projectB, "2026-03-12 23:59:59")

	// Pin every aware creation time to insightsDay (updated_at == created_at, so
	// no update events), then shape the two prompts under test.
	for _, stmt := range []string{
		"UPDATE prompts SET created_at = $2, updated_at = $2 WHERE user_id = $1",
		"UPDATE artifacts SET created_at = $2, updated_at = $2 WHERE user_id = $1",
		"UPDATE blueprints SET created_at = $2, updated_at = $2 WHERE user_id = $1",
		"UPDATE agents SET created_at = $2, updated_at = $2 WHERE user_id = $1",
		"UPDATE feeds SET created_at = $2, updated_at = $2 WHERE created_by_user_id = $1",
		"UPDATE comments SET created_at = $2, updated_at = $2 WHERE user_id = $1",
		"UPDATE attachments SET created_at = $2 WHERE user_id = $1",
	} {
		_, err := integrationDB.ExecContext(ctx, stmt, f.user, insightsDay)
		require.NoError(t, err)
	}
	adminListExec(t, "UPDATE prompts SET updated_at = created_at + interval '500 milliseconds' WHERE id = $1",
		f.phantomPrompt)
	adminListExec(t, "UPDATE prompts SET updated_at = created_at + interval '2 days' WHERE id = $1", f.edited)

	// 12 authored resources → 12 created events, plus the one real edit.
	f.expectedEvents = 13
	f.expectedUpdatedResources = []string{f.edited}
	return f
}

// seedAdminTeamListResources seeds heavy's and light's projects and resources.
func seedAdminTeamListResources(t *testing.T, heavy, light, hOwner, lOwner string) {
	t.Helper()
	projectH := insertTestProject(t, hOwner, heavy)
	insertTestProject(t, hOwner, heavy)
	projectL := insertTestProject(t, lOwner, light)

	for range 3 {
		insertTestPrompt(t, hOwner, heavy, projectH, "p", "body", "published")
	}
	insertTestPrompt(t, lOwner, light, projectL, "p", "body", "published")
	insertTestMemory(t, hOwner, heavy, projectH, "remember")
	artifactID := insertTestArtifact(t, hOwner, heavy, projectH, "a", "content", "active")
	adminListExec(t, "INSERT INTO blueprints (id, user_id, team_id, project_id, slug, title, content, path) "+
		"VALUES ($1, $2, $3, $4, $5, 'b', 'content', 'CLAUDE.md')",
		uuid.New().String(), hOwner, heavy, projectH, "bp-"+uuid.New().String()[:8])
	insertTestAgent(t, hOwner, heavy)

	feedID := uuid.New().String()
	adminListExec(t, "INSERT INTO feeds (id, team_id, name, created_by_user_id) VALUES ($1, $2, 'feed', $3)",
		feedID, heavy, hOwner)
	for range 2 {
		adminListExec(t, "INSERT INTO feed_items "+
			"(id, team_id, feed_id, title, content, excerpt, ai_assistant_name, posted_by_user_id) "+
			"VALUES ($1, $2, $3, 'item', 'content', 'excerpt', 'Claude Code', $4)",
			uuid.New().String(), heavy, feedID, hOwner)
	}
	adminListExec(t, "INSERT INTO comments (team_id, resource_type, resource_id, user_id, content) "+
		"VALUES ($1, 'artifact', $2, $3, 'nice')", heavy, artifactID, hOwner)
	adminListExec(t, "INSERT INTO attachments "+
		"(team_id, user_id, owner_type, owner_id, file_name, content_type, size_bytes, gcs_object_key) "+
		"VALUES ($1, NULL, 'artifact', $2, $3, 'text/plain', 1, $3)", heavy, artifactID, "a-"+uuid.New().String())
}
