//go:build integration

package postgres

import (
	"context"
	"slices"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/vibexp/vibexp/internal/models"
	"github.com/vibexp/vibexp/internal/repositories"
)

type teamShareFixture struct {
	repo                               repositories.TeamShareRepository
	orgA, orgB                         string
	owner                              string
	source, target1, target2, personal string
	otherOrgTeam                       string
}

func newTeamShareFixture(t *testing.T) *teamShareFixture {
	t.Helper()
	dropOrganizationsAfter(t)
	f := &teamShareFixture{
		repo:  NewTeamShareRepository(integrationDB),
		owner: createOrgTestUser(t, "share-owner").ID,
	}
	f.orgA = f.insert(t, `INSERT INTO organizations (name, slug) VALUES ('Org A', 'share-org-a') RETURNING id`)
	f.orgB = f.insert(t, `INSERT INTO organizations (name, slug) VALUES ('Org B', 'share-org-b') RETURNING id`)
	f.source = f.insert(t, `INSERT INTO teams (organization_id, owner_id, name, slug, is_personal)
		VALUES ($1, $2, 'Platform', 'platform', false) RETURNING id`, f.orgA, f.owner)
	f.target1 = f.insert(t, `INSERT INTO teams (organization_id, owner_id, name, slug, is_personal)
		VALUES ($1, $2, 'Product', 'product', false) RETURNING id`, f.orgA, f.owner)
	f.target2 = f.insert(t, `INSERT INTO teams (organization_id, owner_id, name, slug, is_personal)
		VALUES ($1, $2, 'Design', 'design', false) RETURNING id`, f.orgA, f.owner)
	f.personal = f.insert(t, `INSERT INTO teams (organization_id, owner_id, name, slug, is_personal)
		VALUES ($1, $2, 'Private Workspace', 'private-workspace', true) RETURNING id`, f.orgA, f.owner)
	f.otherOrgTeam = f.insert(t, `INSERT INTO teams (organization_id, owner_id, name, slug, is_personal)
		VALUES ($1, $2, 'Foreign', 'foreign', false) RETURNING id`, f.orgB, f.owner)
	return f
}

func (f *teamShareFixture) insert(t *testing.T, query string, args ...any) string {
	t.Helper()
	var id string
	require.NoError(t, integrationDB.QueryRow(query, args...).Scan(&id))
	return id
}

func TestIntegrationTeamShare_Lifecycle(t *testing.T) {
	ctx := context.Background()
	f := newTeamShareFixture(t)

	// Starts off (keyword-only organization with no embedding provider configured).
	initial, err := f.repo.GetForTeam(ctx, f.orgA, f.source)
	require.NoError(t, err)
	assert.Equal(t, models.TeamSharingModeOff, initial.Mode)
	assert.Empty(t, initial.TargetTeamIDs)

	// Personal workspace and foreign team are hidden on GetForTeam.
	_, err = f.repo.GetForTeam(ctx, f.orgA, f.personal)
	assert.ErrorIs(t, err, repositories.ErrTeamNotFound)
	_, err = f.repo.GetForTeam(ctx, f.orgA, f.otherOrgTeam)
	assert.ErrorIs(t, err, repositories.ErrTeamNotFound)

	// Switch to selected teams.
	wantTargets := []string{f.target1, f.target2}
	slices.Sort(wantTargets)
	ch, err := f.repo.Replace(ctx, f.orgA, f.source, f.owner, models.TeamSharingModeSelected, []string{f.target2, f.target1})
	require.NoError(t, err)
	assert.True(t, ch.Changed)
	assert.Equal(t, "Platform", ch.SourceTeamName)
	assert.Equal(t, models.TeamSharingModeOff, ch.Previous.Mode)
	assert.Equal(t, models.TeamSharingModeSelected, ch.Current.Mode)
	assert.Equal(t, models.JSONArray[string](wantTargets), ch.Current.TargetTeamIDs)

	got, err := f.repo.GetForTeam(ctx, f.orgA, f.source)
	require.NoError(t, err)
	assert.Equal(t, models.TeamSharingModeSelected, got.Mode)
	assert.Equal(t, models.JSONArray[string](wantTargets), got.TargetTeamIDs)

	// Repeating the same targets in any order reports Changed=false.
	same, err := f.repo.Replace(ctx, f.orgA, f.source, f.owner, models.TeamSharingModeSelected, []string{f.target1, f.target2})
	require.NoError(t, err)
	assert.False(t, same.Changed)

	// Switch to all teams in the organization.
	chAll, err := f.repo.Replace(ctx, f.orgA, f.source, f.owner, models.TeamSharingModeAll, nil)
	require.NoError(t, err)
	assert.True(t, chAll.Changed)
	assert.Equal(t, models.TeamSharingModeSelected, chAll.Previous.Mode)
	assert.Equal(t, models.TeamSharingModeAll, chAll.Current.Mode)
	assert.Empty(t, chAll.Current.TargetTeamIDs)

	got, err = f.repo.GetForTeam(ctx, f.orgA, f.source)
	require.NoError(t, err)
	assert.Equal(t, models.TeamSharingModeAll, got.Mode)
	assert.Empty(t, got.TargetTeamIDs)

	// Switch back to off.
	chOff, err := f.repo.Replace(ctx, f.orgA, f.source, f.owner, models.TeamSharingModeOff, nil)
	require.NoError(t, err)
	assert.True(t, chOff.Changed)
	assert.Equal(t, models.TeamSharingModeAll, chOff.Previous.Mode)
	assert.Equal(t, models.TeamSharingModeOff, chOff.Current.Mode)

	got, err = f.repo.GetForTeam(ctx, f.orgA, f.source)
	require.NoError(t, err)
	assert.Equal(t, models.TeamSharingModeOff, got.Mode)
}

func TestIntegrationTeamShare_Validation(t *testing.T) {
	ctx := context.Background()
	f := newTeamShareFixture(t)

	_, err := f.repo.Replace(ctx, f.orgA, f.personal, f.owner, models.TeamSharingModeAll, nil)
	assert.ErrorIs(t, err, repositories.ErrTeamSharePersonalSource)

	_, err = f.repo.Replace(ctx, f.orgA, f.otherOrgTeam, f.owner, models.TeamSharingModeAll, nil)
	assert.ErrorIs(t, err, repositories.ErrTeamNotFound)

	_, err = f.repo.Replace(ctx, f.orgA, f.source, f.owner, models.TeamSharingModeSelected, []string{f.personal})
	assert.ErrorIs(t, err, repositories.ErrTeamSharePersonalTarget)

	_, err = f.repo.Replace(ctx, f.orgA, f.source, f.owner, models.TeamSharingModeSelected, []string{f.source})
	assert.ErrorIs(t, err, repositories.ErrTeamShareSelfTarget)

	_, err = f.repo.Replace(ctx, f.orgA, f.source, f.owner, models.TeamSharingModeSelected, []string{f.otherOrgTeam})
	assert.ErrorIs(t, err, repositories.ErrTeamShareTargetNotFound)

	_, err = f.repo.Replace(ctx, f.orgA, f.source, f.owner, models.TeamSharingModeSelected, []string{uuid.NewString()})
	assert.ErrorIs(t, err, repositories.ErrTeamShareTargetNotFound)

	_, err = f.repo.Replace(ctx, f.orgA, f.source, f.owner, models.TeamSharingModeSelected, nil)
	assert.ErrorIs(t, err, repositories.ErrTeamShareTargetsRequired)
}

func TestIntegrationTeamShare_EmbeddingSwitchOverGate(t *testing.T) {
	ctx := context.Background()

	t.Run("organization embedding provider succeeds", func(t *testing.T) {
		f := newTeamShareFixture(t)
		orgProv := f.insert(t, `INSERT INTO embedding_providers (organization_id, name, provider_type, model)
			VALUES ($1, 'Org Embedding', 'openai', 'text-embedding-3-small') RETURNING id`, f.orgA)
		mustExec(t, `UPDATE teams SET organization_embedding_provider_id = $2 WHERE organization_id = $1`, f.orgA, orgProv)

		ch, err := f.repo.Replace(ctx, f.orgA, f.source, f.owner, models.TeamSharingModeAll, nil)
		require.NoError(t, err)
		assert.Equal(t, models.TeamSharingModeAll, ch.Current.Mode)
	})

	t.Run("legacy provider on source blocks all and selected but allows off", func(t *testing.T) {
		f := newTeamShareFixture(t)
		// Enable first, then simulate a legacy provider row.
		_, err := f.repo.Replace(ctx, f.orgA, f.source, f.owner, models.TeamSharingModeAll, nil)
		require.NoError(t, err)

		mustExec(t, `INSERT INTO embedding_providers (team_id, user_id, name, provider_type, model)
			VALUES ($1, $2, 'Legacy', 'openai', 'legacy-model')`, f.source, f.owner)

		_, err = f.repo.Replace(ctx, f.orgA, f.source, f.owner, models.TeamSharingModeAll, nil)
		assert.ErrorIs(t, err, repositories.ErrTeamShareLegacyEmbeddingProvider)

		_, err = f.repo.Replace(ctx, f.orgA, f.source, f.owner, models.TeamSharingModeSelected, []string{f.target1})
		assert.ErrorIs(t, err, repositories.ErrTeamShareLegacyEmbeddingProvider)

		// Disabling sharing is still allowed.
		ch, err := f.repo.Replace(ctx, f.orgA, f.source, f.owner, models.TeamSharingModeOff, nil)
		require.NoError(t, err)
		assert.Equal(t, models.TeamSharingModeOff, ch.Current.Mode)
	})

	t.Run("legacy provider on selected target blocks that target but not unrelated targets", func(t *testing.T) {
		f := newTeamShareFixture(t)
		mustExec(t, `INSERT INTO embedding_providers (team_id, user_id, name, provider_type, model)
			VALUES ($1, $2, 'Legacy Target', 'openai', 'legacy-model')`, f.target1, f.owner)

		_, err := f.repo.Replace(ctx, f.orgA, f.source, f.owner, models.TeamSharingModeSelected, []string{f.target1})
		assert.ErrorIs(t, err, repositories.ErrTeamShareLegacyEmbeddingProvider)

		// Unrelated target2 without a legacy provider succeeds.
		ch, err := f.repo.Replace(ctx, f.orgA, f.source, f.owner, models.TeamSharingModeSelected, []string{f.target2})
		require.NoError(t, err)
		assert.Equal(t, models.TeamSharingModeSelected, ch.Current.Mode)
	})

	t.Run("legacy provider on any team in organization (including personal) blocks all mode", func(t *testing.T) {
		f := newTeamShareFixture(t)
		mustExec(t, `INSERT INTO embedding_providers (team_id, user_id, name, provider_type, model)
			VALUES ($1, $2, 'Legacy Private', 'openai', 'legacy-model')`, f.personal, f.owner)

		_, err := f.repo.Replace(ctx, f.orgA, f.source, f.owner, models.TeamSharingModeAll, nil)
		assert.ErrorIs(t, err, repositories.ErrTeamShareLegacyEmbeddingProvider)

		// Selected between two clean teams still succeeds.
		ch, err := f.repo.Replace(ctx, f.orgA, f.source, f.owner, models.TeamSharingModeSelected, []string{f.target1})
		require.NoError(t, err)
		assert.Equal(t, models.TeamSharingModeSelected, ch.Current.Mode)
	})
}
