//go:build integration

package postgres

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/vibexp/vibexp/internal/models"
	"github.com/vibexp/vibexp/internal/repositories"
)

// Every table whose rows belong to a team and to a project has a foreign key on
// both columns, so the database refuses a project of another team (#1884). A new
// table of that kind needs the key too.
func TestIntegrationProjectTeam_EveryTableHasTheForeignKey(t *testing.T) {
	// They record what happened, and outlive the project.
	exempt := map[string]bool{"audit_events": true, "resource_write_events": true}

	rows, err := integrationDB.Query(`
		SELECT t.table_name, EXISTS (
			SELECT 1 FROM pg_constraint k
			WHERE k.contype = 'f' AND k.convalidated
			  AND k.conrelid = quote_ident(t.table_name)::regclass AND k.confrelid = 'projects'::regclass
			  AND ARRAY(SELECT a.attname::text FROM pg_attribute a
			            WHERE a.attrelid = k.conrelid AND a.attnum = ANY(k.conkey) ORDER BY 1)
			      = ARRAY['project_id', 'team_id'])
		FROM information_schema.tables t
		WHERE t.table_schema = 'public' AND t.table_type = 'BASE TABLE'
		  AND 2 = (SELECT count(*) FROM information_schema.columns c
		           WHERE c.table_schema = t.table_schema AND c.table_name = t.table_name
		             AND c.column_name IN ('team_id', 'project_id'))`)
	require.NoError(t, err)
	defer func() { require.NoError(t, rows.Close()) }()
	keys := map[string]bool{}
	for rows.Next() {
		var table string
		var hasKey bool
		require.NoError(t, rows.Scan(&table, &hasKey))
		keys[table] = hasKey
		assert.NotEqual(t, exempt[table], hasKey, table)
	}
	require.NoError(t, rows.Err())
	assert.Contains(t, keys, "prompts")
}

// twoTeams is a team with a project, and another one whose records are put into
// that project.
type twoTeams struct {
	userID, teamID, projectID    string
	theirs, theirTeam, theirProj string
}

func newTwoTeams(t *testing.T) twoTeams {
	t.Helper()
	s := twoTeams{userID: insertTestUser(t), theirs: insertTestUser(t)}
	s.teamID, s.theirTeam = insertTestTeam(t, s.userID), insertTestTeam(t, s.theirs)
	s.projectID = insertTestProject(t, s.userID, s.teamID)
	s.theirProj = insertTestProject(t, s.theirs, s.theirTeam)
	return s
}

// theirRecords adds one record of the other team per type, in its own project.
func (s twoTeams) theirRecords(t *testing.T) map[string]string {
	t.Helper()
	feed, item := uuid.NewString(), uuid.NewString()
	_, err := integrationDB.Exec(`INSERT INTO feeds (id, team_id, name, created_by_user_id) VALUES ($1, $2, 'feed', $3)`,
		feed, s.theirTeam, s.theirs)
	require.NoError(t, err)
	_, err = integrationDB.Exec(`INSERT INTO feed_items
			(id, team_id, feed_id, project_id, title, content, excerpt, ai_assistant_name, posted_by_user_id)
		VALUES ($1, $2, $3, $4, 'item', 'c', 'c', 'a', $5)`, item, s.theirTeam, feed, s.theirProj, s.theirs)
	require.NoError(t, err)
	return map[string]string{
		"prompts":    insertTestPrompt(t, s.theirs, s.theirTeam, s.theirProj, "needle", "b", "published"),
		"artifacts":  insertTestArtifact(t, s.theirs, s.theirTeam, s.theirProj, "needle", "c", "active"),
		"blueprints": insertTestBlueprintRow(t, s.theirs, s.theirTeam, s.theirProj),
		"memories":   insertTestMemory(t, s.theirs, s.theirTeam, s.theirProj, "needle"),
		"feed_items": item,
	}
}

const moveToProject = ` SET project_id = $2 WHERE id = $1`

// misplace moves records into the project with the foreign keys switched off.
func (s twoTeams) misplace(t *testing.T, records map[string]string) {
	t.Helper()
	tx, err := integrationDB.Begin()
	require.NoError(t, err)
	defer tx.Rollback() //nolint:errcheck
	_, err = tx.Exec(`SET LOCAL session_replication_role = replica`)
	require.NoError(t, err)
	for table, id := range records {
		_, err = tx.Exec(`UPDATE `+table+moveToProject, id, s.projectID)
		require.NoError(t, err)
	}
	require.NoError(t, tx.Commit())
	t.Cleanup(func() { resetIntegrationTables(t) })
}

// The database refuses to move a record into a project of another team, and to
// store one there.
func TestIntegrationProjectTeam_MisplacedRecordIsRefused(t *testing.T) {
	resetIntegrationTables(t)
	s := newTwoTeams(t)
	for table, id := range s.theirRecords(t) {
		_, err := integrationDB.Exec(`UPDATE `+table+moveToProject, id, s.projectID)
		requirePQCode(t, err, "23503")
		_, err = integrationDB.Exec(`UPDATE `+table+moveToProject, id, insertTestProject(t, s.theirs, s.theirTeam))
		require.NoError(t, err, "%s: another project of the same team", table)
	}
	_, err := integrationDB.Exec(`INSERT INTO memories (user_id, team_id, project_id, text) VALUES ($1, $2, $3, 'm')`,
		s.theirs, s.theirTeam, s.projectID)
	requirePQCode(t, err, "23503")
}

// The figures of a project count the records of its own team only.
func TestIntegrationProjectTeam_FiguresCountTheTeamsOwnRecords(t *testing.T) {
	ctx := context.Background()
	resetIntegrationTables(t)
	s := newTwoTeams(t)
	insertTestArtifact(t, s.userID, s.teamID, s.projectID, "own", "c", "active")
	s.misplace(t, s.theirRecords(t))
	_, err := integrationDB.Exec(`INSERT INTO team_members (team_id, user_id, role, organization_id)
		SELECT id, $2, 'owner', organization_id FROM teams WHERE id = $1 ON CONFLICT DO NOTHING`, s.teamID, s.userID)
	require.NoError(t, err)
	var slug string
	require.NoError(t, integrationDB.QueryRow(`SELECT slug FROM projects WHERE id = $1`, s.projectID).Scan(&slug))
	repo := NewProjectRepository(integrationDB)

	stats, err := repo.GetProjectStats(ctx, s.teamID, s.userID, slug)
	require.NoError(t, err)
	assert.Equal(t, &models.ProjectStatsResponse{TotalArtifacts: 1}, stats)

	created, err := repo.GetProjectResourceCreationMetrics(ctx, s.teamID, s.userID, slug, time.Now().Add(-48*time.Hour))
	require.NoError(t, err)
	require.Len(t, created, 1)
	assert.Equal(t, "artifacts", created[0].ResourceType)
	assert.Equal(t, 1, created[0].Count)

	bySource, err := NewResourceWriteEventRepository(integrationDB).
		GetProjectCreationCountsBySource(ctx, s.teamID, slug, time.Now().Add(-48*time.Hour))
	require.NoError(t, err)
	require.Len(t, bySource, 1, "the sources add up to the total")
	assert.Equal(t, 1, bySource[0].Count)
}

// The views about a person name a project only when it belongs to the record's
// team: an organization's admin sees them too.
func TestIntegrationProjectTeam_PersonViewsNameOnlyProjectsOfTheTeam(t *testing.T) {
	ctx := context.Background()
	resetIntegrationTables(t)
	s := newTwoTeams(t)
	records := s.theirRecords(t)
	s.misplace(t, map[string]string{"memories": records["memories"], "artifacts": records["artifacts"]})
	repo := NewAdminRepository(integrationDB)

	counts, err := repo.GetUserResourceCounts(ctx, s.theirs)
	require.NoError(t, err)
	named := map[string]bool{}
	for _, c := range counts {
		named[c.ResourceType] = c.ProjectName != nil
	}
	assert.False(t, named["memory"] || named["artifact"], "a project of another team is named")
	assert.True(t, named["prompt"] && named["blueprint"], "a project of the record's team is not named")

	events, err := repo.ListUserTimeline(ctx, s.theirs, nil, 100)
	require.NoError(t, err)
	require.NotEmpty(t, events)
	for _, e := range events {
		if e.ResourceID == records["memories"] || e.ResourceID == records["artifacts"] {
			assert.Nil(t, e.ProjectName, e.ResourceType)
		}
	}
}

// Search names the project of a result only when it belongs to the result's
// team, by keyword and by embedding.
func TestIntegrationProjectTeam_SearchNamesOnlyProjectsOfTheTeam(t *testing.T) {
	ctx := context.Background()
	resetIntegrationTables(t)
	s := newTwoTeams(t)
	var name string
	require.NoError(t, integrationDB.QueryRow(`SELECT name FROM projects WHERE id = $1`, s.theirProj).Scan(&name))
	misplaced := insertTestMemory(t, s.theirs, s.theirTeam, s.theirProj, "needle misplaced")
	want := map[string]string{
		insertTestMemory(t, s.theirs, s.theirTeam, s.theirProj, "needle at home"): name,
		misplaced: "",
	}
	s.misplace(t, map[string]string{"memories": misplaced})
	vec := make([]float32, 1024)
	vec[0] = 1
	for id := range want {
		insertTestEmbedding(t, testEmbedding{
			userID: s.theirs, teamID: s.theirTeam, entityType: "memory", entityID: id,
			modelID: "m", content: "needle", vec: vec,
		})
	}

	repo, page := NewSearchRepository(integrationDB), repositories.Page{Limit: 10}
	keyword, _, err := repo.SearchKeyword(ctx, s.theirTeam, "needle", []string{"memory"}, "", page)
	require.NoError(t, err)
	similar, _, err := repo.SearchSimilar(ctx, s.theirTeam, vec, "m", []string{"memory"}, "", page)
	require.NoError(t, err)
	for _, rows := range [][]models.SearchResultRow{keyword, similar} {
		got := map[string]string{}
		for _, row := range rows {
			got[row.EntityID] = row.ProjectName
		}
		assert.Equal(t, want, got)
	}
}
