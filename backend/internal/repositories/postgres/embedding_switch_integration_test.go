//go:build integration

package postgres

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/pgvector/pgvector-go"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/vibexp/vibexp/internal/models"
	"github.com/vibexp/vibexp/internal/repositories"
)

// switchFixture is an organization of its own with a provider, so that no other
// test's teams take part.
type switchFixture struct {
	orgID, ownerID string
	provider       *models.EmbeddingProvider
	repo           repositories.EmbeddingSwitchRepository
	embeddings     repositories.EmbeddingRepository
}

func newSwitchFixture(t *testing.T) *switchFixture {
	t.Helper()
	f := &switchFixture{
		orgID: insertScratchOrganization(t), ownerID: createOrgTestUser(t, "switch-"+uuid.NewString()).ID,
		repo: NewEmbeddingSwitchRepository(integrationDB), embeddings: NewEmbeddingRepository(integrationDB),
	}
	// Runs before the organization is deleted, which its teams would prevent.
	t.Cleanup(func() { f.exec(t, "DELETE FROM teams WHERE organization_id = $1", f.orgID) })
	f.exec(t, `INSERT INTO organization_members (organization_id, user_id, role) VALUES ($1, $2, 'owner')`,
		f.orgID, f.ownerID)
	return f
}

func (f *switchFixture) exec(t *testing.T, query string, args ...any) {
	t.Helper()
	_, err := integrationDB.Exec(query, args...)
	require.NoError(t, err)
}

func (f *switchFixture) saveProvider(t *testing.T, model string) {
	t.Helper()
	var err error
	_, f.provider, err = NewEmbeddingProviderRepository(integrationDB).SaveForOrganization(
		context.Background(), f.orgID, saveAs(organizationEmbeddingProvider(model)))
	require.NoError(t, err)
}

// team adds a team with one memory for each model listed, embedded with it; ""
// stands for one that is not embedded.
func (f *switchFixture) team(t *testing.T, name string, personal bool, embedded ...string) string {
	t.Helper()
	var id string
	require.NoError(t, integrationDB.QueryRow(
		`INSERT INTO teams (organization_id, owner_id, name, slug, is_personal) VALUES ($1, $2, $3, $4, $5) RETURNING id`,
		f.orgID, f.ownerID, name, "s-"+uuid.NewString(), personal).Scan(&id))
	for _, model := range embedded {
		insertTeamMemory(t, id)
		if model == "" {
			continue
		}
		var memoryID string
		require.NoError(t, integrationDB.QueryRow(
			`SELECT m.id FROM memories m WHERE m.team_id = $1
			 AND NOT EXISTS (SELECT 1 FROM embeddings e WHERE e.entity_id = m.id) LIMIT 1`, id).Scan(&memoryID))
		f.embed(t, id, memoryID, model, "old", false)
	}
	return id
}

func (f *switchFixture) embed(t *testing.T, teamID, memoryID, model, content string, onlyIfMissing bool) bool {
	t.Helper()
	now := time.Now()
	written, err := f.embeddings.ReplaceForModel(context.Background(), "memory", memoryID, model, []*models.Embedding{{
		UserID: f.ownerID, TeamID: teamID, EntityType: "memory", EntityID: memoryID, ModelID: model, Content: content,
		VectorEmbeddings: pgvector.NewVector(make([]float32, 1024)), CreatedAt: now, UpdatedAt: now,
	}}, onlyIfMissing)
	require.NoError(t, err)
	return written
}

func (f *switchFixture) states(t *testing.T) map[string]models.EmbeddingSwitchTeam {
	t.Helper()
	teams, err := f.repo.ListTeams(context.Background(), f.provider)
	require.NoError(t, err)
	byID := make(map[string]models.EmbeddingSwitchTeam, len(teams))
	for _, team := range teams {
		byID[team.TeamID] = team
	}
	return byID
}

func (f *switchFixture) start(t *testing.T, teamIDs []string) []string {
	t.Helper()
	provider, started, err := f.repo.Start(context.Background(), f.orgID, f.ownerID, teamIDs)
	require.NoError(t, err)
	assert.Equal(t, f.provider.ID, provider.ID)
	ids := make([]string, 0, len(started))
	for _, team := range started {
		ids = append(ids, team.TeamID)
	}
	return ids
}

func (f *switchFixture) claim(t *testing.T, worker string, lease time.Duration) *models.EmbeddingSwitch {
	t.Helper()
	claimed, err := f.repo.Claim(context.Background(), worker, lease)
	require.NoError(t, err)
	return claimed
}

func (f *switchFixture) activeModel(t *testing.T, teamID string) string {
	t.Helper()
	active, err := NewEmbeddingProviderRepository(integrationDB).GetActiveProvider(context.Background(), teamID)
	if err != nil {
		require.ErrorIs(t, err, repositories.ErrNoActiveEmbeddingProvider)
		return ""
	}
	return active.Model
}

func TestIntegrationEmbeddingSwitch_Preview(t *testing.T) {
	f := newSwitchFixture(t)
	other := f.team(t, "Other model", false, "old", "old")
	insertLegacyTeamProvider(t, other, "old", true, time.Now())
	same := f.team(t, "Same model", false, "new")
	insertLegacyTeamProvider(t, same, "new", true, time.Now())
	keyword := f.team(t, "Keyword", false, "", "")
	empty := f.team(t, "Empty", false)
	workspace := f.team(t, "Private", true, "")
	f.saveProvider(t, "new")

	states := f.states(t)

	require.Len(t, states, 5)
	old, current := "old", "new"
	assert.Equal(t, models.EmbeddingSwitchTeam{
		TeamID: other, Name: "Other model", LegacyModel: &old, Documents: 2, Missing: 2,
	}, states[other])
	assert.Equal(t, models.EmbeddingSwitchTeam{
		TeamID: same, Name: "Same model", LegacyModel: &current, Documents: 1,
	}, states[same])
	assert.Equal(t, models.EmbeddingSwitchTeam{
		TeamID: keyword, Name: "Keyword", Documents: 2, Missing: 2,
	}, states[keyword])
	assert.Equal(t, models.EmbeddingSwitchTeam{TeamID: empty, Name: "Empty", Switched: true}, states[empty])
	assert.True(t, states[workspace].IsPersonal)

	assert.ElementsMatch(t, []string{other, same, keyword, workspace}, f.start(t, nil), "all but the switched one")
	assert.Empty(t, f.start(t, nil), "a waiting switch is not queued twice")
}

// What a team sees of itself agrees with what its organization sees of it.
func TestIntegrationEmbeddingSwitch_GetForTeam(t *testing.T) {
	ctx := context.Background()
	f := newSwitchFixture(t)
	legacy := f.team(t, "Legacy", false, "old")
	insertLegacyTeamProvider(t, legacy, "old", true, time.Now())
	empty := f.team(t, "Empty", false)

	over, err := f.repo.GetForTeam(ctx, legacy)
	require.NoError(t, err)
	assert.Nil(t, over, "the organization has no provider")

	f.saveProvider(t, "new")
	assertTeam := func(teamID string, want models.TeamEmbeddingSwitchOver) {
		t.Helper()
		got, getErr := f.repo.GetForTeam(ctx, teamID)
		require.NoError(t, getErr)
		require.NotNil(t, got)
		assert.Equal(t, want, *got)
		assert.Equal(t, f.states(t)[teamID].Switched, got.Switched)
	}
	assertTeam(legacy, models.TeamEmbeddingSwitchOver{Model: "new", Status: models.EmbeddingSwitchNotStarted})
	assertTeam(empty, models.TeamEmbeddingSwitchOver{
		Model: "new", Switched: true, Status: models.EmbeddingSwitchNotStarted,
	})

	f.start(t, []string{legacy})
	assertTeam(legacy, models.TeamEmbeddingSwitchOver{Model: "new", Status: models.EmbeddingSwitchPending})
	claimed := f.claim(t, "w1", time.Minute)
	require.NotNil(t, claimed)
	counts := models.EmbeddingSwitchCounts{Embedded: 1}
	renewed, err := f.repo.Renew(ctx, legacy, "w1", time.Minute, counts)
	require.NoError(t, err)
	require.True(t, renewed)
	assertTeam(legacy, models.TeamEmbeddingSwitchOver{
		Model: "new", Status: models.EmbeddingSwitchRunning, EmbeddedCount: 1,
	})
	completed, err := f.repo.Complete(ctx, claimed, "w1", counts)
	require.NoError(t, err)
	require.True(t, completed)
	assertTeam(legacy, models.TeamEmbeddingSwitchOver{
		Model: "new", Switched: true, Status: models.EmbeddingSwitchDone, EmbeddedCount: 1,
	})

	// A provider of its own outranks the organization's, whatever the team points at.
	insertLegacyTeamProvider(t, empty, "old", true, time.Now())
	assertTeam(empty, models.TeamEmbeddingSwitchOver{Model: "new", Status: models.EmbeddingSwitchNotStarted})

	workspace := f.team(t, "Private", true, "")
	f.start(t, []string{empty})
	require.NotNil(t, f.claim(t, "w1", time.Minute))
	failed, err := f.repo.Fail(ctx, empty, "w1", models.EmbeddingSwitchProviderRejected, models.EmbeddingSwitchCounts{})
	require.NoError(t, err)
	require.True(t, failed)
	assertTeam(empty, models.TeamEmbeddingSwitchOver{Model: "new", Status: models.EmbeddingSwitchFailed})
	assertTeam(workspace, models.TeamEmbeddingSwitchOver{Model: "new", Status: models.EmbeddingSwitchNotStarted})

	missing, err := f.repo.GetForTeam(ctx, uuid.NewString())
	require.NoError(t, err)
	assert.Nil(t, missing)
}

// The preview counts exactly what a switch embeds.
func TestIntegrationEmbeddingSwitch_CountsEveryEmbeddableType(t *testing.T) {
	for _, entityType := range coverageEntityTypes {
		assert.Contains(t, listSwitchTeamsSQL, "'"+entityType+"'")
	}
	assert.Equal(t, len(coverageEntityTypes), strings.Count(listSwitchTeamsSQL, "UNION ALL")+1)
}

func TestIntegrationEmbeddingSwitch_StartNamedTeams(t *testing.T) {
	ctx := context.Background()
	f := newSwitchFixture(t)
	first, second := f.team(t, "First", false, ""), f.team(t, "Second", false, "")
	workspace := f.team(t, "Private", true, "")

	_, _, err := f.repo.Start(ctx, f.orgID, f.ownerID, nil)
	require.ErrorIs(t, err, repositories.ErrEmbeddingProviderNotFound)
	_, _, err = f.repo.Start(ctx, uuid.NewString(), f.ownerID, nil)
	require.ErrorIs(t, err, repositories.ErrOrganizationNotFound)
	f.saveProvider(t, "new")

	foreign := seedMigrationTeam(t, integrationDB.DB)
	for name, id := range map[string]string{"another organization's team": foreign, "a private workspace": workspace} {
		_, _, err = f.repo.Start(ctx, f.orgID, f.ownerID, []string{first, id})
		require.ErrorIs(t, err, repositories.ErrTeamNotFound, name)
	}
	assert.Nil(t, f.states(t)[first].Status, "a refused start queues nothing")
	assert.Empty(t, f.start(t, []string{}), "an empty list names no team")

	assert.Equal(t, []string{first}, f.start(t, []string{first}))
	assert.Nil(t, f.states(t)[second].Status)
}

func TestIntegrationEmbeddingSwitch_OneTeamAtATime(t *testing.T) {
	ctx := context.Background()
	f := newSwitchFixture(t)
	f.team(t, "First", false, "")
	f.team(t, "Second", false, "")
	f.saveProvider(t, "new")
	require.Len(t, f.start(t, nil), 2)

	running := f.claim(t, "w1", time.Hour)
	require.NotNil(t, running)
	assert.Equal(t, f.provider.ID, running.ProviderID)
	assert.Equal(t, "new", running.ModelID)
	assert.Nil(t, f.claim(t, "w2", time.Hour), "the organization has one running")
	target, err := NewEmbeddingProviderRepository(integrationDB).GetSwitchTarget(ctx, running.TeamID)
	require.NoError(t, err)
	assert.Equal(t, f.provider.ID, target.ID)

	// Another organization is not held up.
	other := newSwitchFixture(t)
	other.team(t, "Elsewhere", false, "")
	other.saveProvider(t, "new")
	other.start(t, nil)
	elsewhere := other.claim(t, "w2", time.Hour)
	require.NotNil(t, elsewhere)
	assert.Equal(t, other.orgID, elsewhere.OrganizationID)

	// A lease that ran out goes to the next worker, and the first one is told.
	counts := models.EmbeddingSwitchCounts{Embedded: 3, Skipped: 1}
	held, err := f.repo.Renew(ctx, running.TeamID, "w1", -time.Second, counts)
	require.NoError(t, err)
	assert.True(t, held)
	assert.Equal(t, counts, f.states(t)[running.TeamID].Counts)
	again := f.claim(t, "w3", time.Hour)
	require.NotNil(t, again)
	assert.Equal(t, 3, again.Embedded, "the count goes on where it was")
	assert.Equal(t, running.TeamID, again.TeamID, "it is resumed before a pending one")
	held, err = f.repo.Renew(ctx, running.TeamID, "w1", time.Hour, counts)
	require.NoError(t, err)
	assert.False(t, held)
	done, err := f.repo.Complete(ctx, running, "w1", counts)
	require.NoError(t, err)
	assert.False(t, done)
	assert.Empty(t, f.activeModel(t, running.TeamID), "a lost claim switches nothing")

	failed, err := f.repo.Fail(ctx, again.TeamID, "w3", models.EmbeddingSwitchProviderRejected, counts)
	require.NoError(t, err)
	assert.True(t, failed)
	state := f.states(t)[again.TeamID]
	assert.Equal(t, models.EmbeddingSwitchFailed, *state.Status)
	assert.Equal(t, models.EmbeddingSwitchProviderRejected, *state.FailureReason)
	next := f.claim(t, "w3", time.Hour)
	require.NotNil(t, next, "a failed team does not hold up the next")
	assert.NotEqual(t, again.TeamID, next.TeamID)

	assert.Equal(t, []string{again.TeamID}, f.start(t, []string{again.TeamID}), "a failed team can be retried alone")
	assert.Equal(t, models.EmbeddingSwitchRunning, *f.states(t)[next.TeamID].Status)
	assert.Zero(t, f.states(t)[again.TeamID].Counts, "a retry counts from zero")
}

func TestIntegrationEmbeddingSwitch_Complete(t *testing.T) {
	ctx := context.Background()
	f := newSwitchFixture(t)
	teamID := f.team(t, "Team", false, "old", "old")
	insertLegacyTeamProvider(t, teamID, "old", true, time.Now())
	bystander := f.team(t, "Bystander", false, "old")
	f.saveProvider(t, "new")
	f.start(t, []string{teamID})
	claimed := f.claim(t, "w", time.Hour)
	require.NotNil(t, claimed)

	missing, err := NewEmbeddingBackfillRepository(integrationDB).ListEntities(ctx, "memory", "new", teamID, true, 10, 0)
	require.NoError(t, err)
	require.Len(t, missing, 2)
	for _, entity := range missing {
		assert.True(t, f.embed(t, teamID, entity.EntityID, "new", "new", true))
		assert.False(t, f.embed(t, teamID, entity.EntityID, "new", "late", true), "a fill never replaces")
	}
	vectors := func(team, model string) int {
		return countRows(t, integrationDB.DB,
			"SELECT count(*) FROM embeddings WHERE team_id = $1 AND model_id = $2 AND content <> 'late'", team, model)
	}
	assert.Equal(t, 2, vectors(teamID, "old"), "both sets exist until the end")
	assert.Equal(t, 2, vectors(teamID, "new"))
	assert.Equal(t, "old", f.activeModel(t, teamID), "search stays on the old one")

	done, err := f.repo.Complete(ctx, claimed, "w", models.EmbeddingSwitchCounts{Embedded: 2})
	require.NoError(t, err)
	assert.True(t, done)

	assert.Equal(t, "new", f.activeModel(t, teamID))
	assert.Zero(t, vectors(teamID, "old"))
	assert.Equal(t, 2, vectors(teamID, "new"))
	assert.Equal(t, 1, vectors(bystander, "old"), "another team is not touched")
	assert.Zero(t, countRows(t, integrationDB.DB, "SELECT count(*) FROM embedding_providers WHERE team_id = $1", teamID))
	state := f.states(t)[teamID]
	assert.True(t, state.Switched)
	assert.Equal(t, models.EmbeddingSwitchDone, *state.Status)
	target, err := NewEmbeddingProviderRepository(integrationDB).GetSwitchTarget(ctx, teamID)
	require.NoError(t, err)
	assert.Nil(t, target)

	// A switched team can still miss something, and is startable then.
	insertTeamMemory(t, teamID)
	f.exec(t, "UPDATE embedding_switches SET skipped_count = 1 WHERE team_id = $1", teamID)
	assert.NotContains(t, f.start(t, nil), teamID, "what was skipped is not tried by a start of all teams")
	assert.Equal(t, []string{teamID}, f.start(t, []string{teamID}))
}

func TestIntegrationEmbeddingSwitch_ProviderChanges(t *testing.T) {
	ctx := context.Background()
	providers := NewEmbeddingProviderRepository(integrationDB)
	tests := map[string]func(*testing.T, *switchFixture){
		"another model": func(t *testing.T, f *switchFixture) { f.saveProvider(t, "newer") },
		"deleted": func(t *testing.T, f *switchFixture) {
			_, err := providers.DeleteForOrganization(ctx, f.orgID)
			require.NoError(t, err)
		},
	}
	for name, change := range tests {
		t.Run(name, func(t *testing.T) {
			f := newSwitchFixture(t)
			teamID := f.team(t, "Team", false, "old")
			insertLegacyTeamProvider(t, teamID, "old", true, time.Now())
			f.saveProvider(t, "new")
			f.start(t, nil)
			claimed := f.claim(t, "w", time.Hour)
			require.NotNil(t, claimed)

			change(t, f)

			held, err := f.repo.Renew(ctx, teamID, "w", time.Hour, models.EmbeddingSwitchCounts{})
			require.NoError(t, err)
			assert.False(t, held, "the worker is stopped")
			done, err := f.repo.Complete(ctx, claimed, "w", models.EmbeddingSwitchCounts{})
			require.NoError(t, err)
			assert.False(t, done)
			assert.Equal(t, "old", f.activeModel(t, teamID), "the team keeps its search")
		})
	}

	t.Run("the same model keeps it running", func(t *testing.T) {
		f := newSwitchFixture(t)
		teamID := f.team(t, "Team", false, "")
		f.saveProvider(t, "new")
		f.start(t, nil)
		require.NotNil(t, f.claim(t, "w", time.Hour))
		f.saveProvider(t, "new")
		held, err := f.repo.Renew(ctx, teamID, "w", time.Hour, models.EmbeddingSwitchCounts{})
		require.NoError(t, err)
		assert.True(t, held)
	})
}

// While both sets of vectors exist, similar resources come from the one the
// team still searches with.
func TestIntegrationEmbedding_SimilarDuringASwitch(t *testing.T) {
	ctx := context.Background()
	f := newSwitchFixture(t)
	teamID := f.team(t, "Team", false, "old", "old")
	insertLegacyTeamProvider(t, teamID, "old", true, time.Now())
	f.saveProvider(t, "new")
	f.start(t, nil)
	require.NotNil(t, f.claim(t, "w", time.Hour))
	var memoryID string
	require.NoError(t, integrationDB.QueryRow("SELECT id FROM memories WHERE team_id = $1 LIMIT 1", teamID).Scan(&memoryID))
	f.exec(t, "UPDATE embeddings SET vector_embeddings = array_fill(1, ARRAY[1024])::vector WHERE team_id = $1", teamID)
	f.embed(t, teamID, memoryID, "new", "new", true)
	// Written later than the new one, as an edit does.
	f.exec(t, "UPDATE embeddings SET content = content WHERE team_id = $1 AND model_id = 'old'", teamID)

	similar, err := f.embeddings.FindSimilarInTeam(ctx, teamID, "memory", memoryID, 5)

	require.NoError(t, err)
	assert.Len(t, similar, 1, "the other memory has no vector of the new model yet")

	f.saveProvider(t, "newer")
	similar, err = f.embeddings.FindSimilarInTeam(ctx, teamID, "memory", memoryID, 5)
	require.NoError(t, err)
	assert.Len(t, similar, 1, "nor after the switch was dropped")
}

func TestIntegrationEmbedding_DeleteOtherModels(t *testing.T) {
	f := newSwitchFixture(t)
	teamID := f.team(t, "Team", false, "old", "old")
	var id string
	require.NoError(t, integrationDB.QueryRow("SELECT id FROM memories WHERE team_id = $1 LIMIT 1", teamID).Scan(&id))
	f.embed(t, teamID, id, "new", "new", false)
	count := func() int {
		return countRows(t, integrationDB.DB, "SELECT count(*) FROM embeddings WHERE team_id = $1", teamID)
	}
	require.Equal(t, 3, count())

	require.NoError(t, f.embeddings.DeleteOtherModels(context.Background(), "memory", id, "new"))
	assert.Equal(t, 2, count(), "the other memory keeps its embedding")
	require.NoError(t, f.embeddings.DeleteOtherModels(context.Background(), "memory", id, ""))
	assert.Equal(t, 1, count())
}
