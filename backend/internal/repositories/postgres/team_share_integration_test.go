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

func TestIntegrationTeamShare_HasReadAccess(t *testing.T) {
	ctx := context.Background()
	f := newTeamShareFixture(t)

	target1Member := createOrgTestUser(t, "share-target1-member").ID
	target2Member := createOrgTestUser(t, "share-target2-member").ID
	privateOnlyMember := createOrgTestUser(t, "share-private-only").ID
	teamlessMember := createOrgTestUser(t, "share-teamless").ID
	removedMember := createOrgTestUser(t, "share-removed").ID
	foreignMember := createOrgTestUser(t, "share-foreign").ID

	for _, u := range []string{target1Member, target2Member, privateOnlyMember, teamlessMember} {
		mustExec(t, `INSERT INTO organization_members (organization_id, user_id, role) VALUES ($1, $2, 'member')`, f.orgA, u)
	}
	mustExec(t, `INSERT INTO organization_members (organization_id, user_id, role, removed_at)
		VALUES ($1, $2, 'member', now())`, f.orgA, removedMember)
	mustExec(t, `INSERT INTO organization_members (organization_id, user_id, role) VALUES ($1, $2, 'member')`, f.orgB, foreignMember)

	mustExec(t, `INSERT INTO team_members (team_id, organization_id, user_id, role) VALUES ($1, $2, $3, 'member')`,
		f.target1, f.orgA, target1Member)
	mustExec(t, `INSERT INTO team_members (team_id, organization_id, user_id, role) VALUES ($1, $2, $3, 'member')`,
		f.target2, f.orgA, target2Member)
	privWS := f.insert(t, `INSERT INTO teams (organization_id, owner_id, name, slug, is_personal)
		VALUES ($1, $2, 'Private Workspace', 'private-workspace', true) RETURNING id`, f.orgA, privateOnlyMember)
	mustExec(t, `INSERT INTO team_members (team_id, organization_id, user_id, role) VALUES ($1, $2, $3, 'owner')`,
		privWS, f.orgA, privateOnlyMember)
	mustExec(t, `INSERT INTO team_members (team_id, organization_id, user_id, role) VALUES ($1, $2, $3, 'member')`,
		f.target1, f.orgA, removedMember)
	mustExec(t, `INSERT INTO team_members (team_id, organization_id, user_id, role) VALUES ($1, $2, $3, 'member')`,
		f.otherOrgTeam, f.orgB, foreignMember)

	check := func(userID string) bool {
		t.Helper()
		ok, err := f.repo.HasReadAccess(ctx, f.orgA, f.source, userID)
		require.NoError(t, err)
		return ok
	}

	// Initially off: nobody has share-reader access.
	assert.False(t, check(target1Member))
	assert.False(t, check(target2Member))

	// Share with target1 only.
	_, err := f.repo.Replace(ctx, f.orgA, f.source, f.owner, models.TeamSharingModeSelected, []string{f.target1})
	require.NoError(t, err)
	assert.True(t, check(target1Member), "member of selected target team gets read access")
	assert.False(t, check(target2Member), "member of unselected team stays denied")
	assert.False(t, check(privateOnlyMember), "user outside selected target stays denied")
	assert.False(t, check(teamlessMember), "teamless org member stays denied")
	assert.False(t, check(removedMember), "removed org member stays denied")
	assert.False(t, check(foreignMember), "member of another organization stays denied")

	// Share with all teams in the organization.
	_, err = f.repo.Replace(ctx, f.orgA, f.source, f.owner, models.TeamSharingModeAll, nil)
	require.NoError(t, err)
	assert.True(t, check(target1Member))
	assert.True(t, check(target2Member))
	assert.True(t, check(privateOnlyMember), "all-teams share admits org members with only a private workspace")
	assert.False(t, check(teamlessMember), "all-teams share requires an active team_members row in the org")
	assert.False(t, check(removedMember), "removed org member stays denied under all-teams share")
	assert.False(t, check(foreignMember), "another organization stays denied under all-teams share")

	// Suspended organization denies everyone.
	mustExec(t, `UPDATE organizations SET status = 'suspended' WHERE id = $1`, f.orgA)
	assert.False(t, check(target1Member))
	assert.False(t, check(privateOnlyMember))
	mustExec(t, `UPDATE organizations SET status = 'active' WHERE id = $1`, f.orgA)
	assert.True(t, check(target1Member))

	// Turning sharing off revokes access immediately.
	_, err = f.repo.Replace(ctx, f.orgA, f.source, f.owner, models.TeamSharingModeOff, nil)
	require.NoError(t, err)
	assert.False(t, check(target1Member))
	assert.False(t, check(privateOnlyMember))
}

func TestIntegrationTeamShare_ListSharedSourceTeamIDs(t *testing.T) {
	ctx := context.Background()
	f := newTeamShareFixture(t)
	allSource := f.insert(t, `INSERT INTO teams (organization_id, owner_id, name, slug, is_personal)
		VALUES ($1, $2, 'Org Brain', 'org-brain', false) RETURNING id`, f.orgA, f.owner)
	unshared := f.insert(t, `INSERT INTO teams (organization_id, owner_id, name, slug, is_personal)
		VALUES ($1, $2, 'Secret', 'secret', false) RETURNING id`, f.orgA, f.owner)

	// f.source is shared with target1 only; allSource is shared with all teams in orgA;
	// f.otherOrgTeam is shared with all teams in orgB.
	_, err := f.repo.Replace(ctx, f.orgA, f.source, f.owner, models.TeamSharingModeSelected, []string{f.target1})
	require.NoError(t, err)
	_, err = f.repo.Replace(ctx, f.orgA, allSource, f.owner, models.TeamSharingModeAll, nil)
	require.NoError(t, err)
	_, err = f.repo.Replace(ctx, f.orgB, f.otherOrgTeam, f.owner, models.TeamSharingModeAll, nil)
	require.NoError(t, err)

	// target1 gets both f.source (selected) and allSource (all), never unshared or orgB.
	ids, err := f.repo.ListSharedSourceTeamIDs(ctx, f.target1, nil)
	require.NoError(t, err)
	assert.ElementsMatch(t, []string{f.source, allSource}, ids)
	assert.NotContains(t, ids, unshared)
	assert.NotContains(t, ids, f.otherOrgTeam)

	// target2 gets allSource only (not f.source which is selected for target1).
	ids, err = f.repo.ListSharedSourceTeamIDs(ctx, f.target2, nil)
	require.NoError(t, err)
	assert.Equal(t, []string{allSource}, ids)

	// Personal workspace also receives org-wide "all" shares, never selected shares for other teams.
	ids, err = f.repo.ListSharedSourceTeamIDs(ctx, f.personal, nil)
	require.NoError(t, err)
	assert.Equal(t, []string{allSource}, ids)

	// allSource never includes itself when shared with "all".
	ids, err = f.repo.ListSharedSourceTeamIDs(ctx, allSource, nil)
	require.NoError(t, err)
	assert.Empty(t, ids)

	// Credential bound to orgA matches target1; credential bound to orgB returns empty.
	ids, err = f.repo.ListSharedSourceTeamIDs(ctx, f.target1, &f.orgA)
	require.NoError(t, err)
	assert.ElementsMatch(t, []string{f.source, allSource}, ids)
	ids, err = f.repo.ListSharedSourceTeamIDs(ctx, f.target1, &f.orgB)
	require.NoError(t, err)
	assert.Empty(t, ids)

	// Removing f.source's share takes effect immediately.
	_, err = f.repo.Replace(ctx, f.orgA, f.source, f.owner, models.TeamSharingModeOff, nil)
	require.NoError(t, err)
	ids, err = f.repo.ListSharedSourceTeamIDs(ctx, f.target1, nil)
	require.NoError(t, err)
	assert.Equal(t, []string{allSource}, ids)

	// Suspending orgA shuts off shared-team expansion completely.
	mustExec(t, `UPDATE organizations SET status = 'suspended' WHERE id = $1`, f.orgA)
	ids, err = f.repo.ListSharedSourceTeamIDs(ctx, f.target1, nil)
	require.NoError(t, err)
	assert.Empty(t, ids)
}

func TestIntegrationTeamShare_ListSharedSourceTeams(t *testing.T) {
	ctx := context.Background()
	f := newTeamShareFixture(t)
	allSource := f.insert(t, `INSERT INTO teams (organization_id, owner_id, name, slug, is_personal)
		VALUES ($1, $2, 'Alpha Brain', 'alpha-brain', false) RETURNING id`, f.orgA, f.owner)

	_, err := f.repo.Replace(ctx, f.orgA, f.source, f.owner, models.TeamSharingModeSelected, []string{f.target1})
	require.NoError(t, err)
	_, err = f.repo.Replace(ctx, f.orgA, allSource, f.owner, models.TeamSharingModeAll, nil)
	require.NoError(t, err)

	teams, err := f.repo.ListSharedSourceTeams(ctx, f.target1, &f.orgA)
	require.NoError(t, err)
	require.Len(t, teams, 2)
	assert.Equal(t, allSource, teams[0].ID)
	assert.Equal(t, "Alpha Brain", teams[0].Name)
	assert.Equal(t, "alpha-brain", teams[0].Slug)
	assert.Equal(t, f.source, teams[1].ID)

	// Cross-org credential sees nothing.
	crossOrg, err := f.repo.ListSharedSourceTeams(ctx, f.target1, &f.orgB)
	require.NoError(t, err)
	assert.Empty(t, crossOrg)
}

func TestIntegrationTeamShare_ListSharedWithUser(t *testing.T) {
	ctx := context.Background()
	f := newTeamShareFixture(t)

	// Add a second non-personal source team in Org A so pagination and
	// multi-team listing are exercised, plus a shared source in Org B.
	source2 := f.insert(t, `INSERT INTO teams (organization_id, owner_id, name, slug, is_personal)
		VALUES ($1, $2, 'Architecture', 'architecture', false) RETURNING id`, f.orgA, f.owner)
	orgBTarget := f.insert(t, `INSERT INTO teams (organization_id, owner_id, name, slug, is_personal)
		VALUES ($1, $2, 'Foreign Target', 'foreign-target', false) RETURNING id`, f.orgB, f.owner)

	target1Member := createOrgTestUser(t, "list-share-target1").ID
	target2Member := createOrgTestUser(t, "list-share-target2").ID
	privateOnlyMember := createOrgTestUser(t, "list-share-private").ID
	teamlessMember := createOrgTestUser(t, "list-share-teamless").ID
	removedMember := createOrgTestUser(t, "list-share-removed").ID
	dualOrgMember := createOrgTestUser(t, "list-share-dual").ID

	for _, u := range []string{f.owner, target1Member, target2Member, privateOnlyMember, teamlessMember, dualOrgMember} {
		mustExec(t, `INSERT INTO organization_members (organization_id, user_id, role) VALUES ($1, $2, 'member')`, f.orgA, u)
	}
	mustExec(t, `INSERT INTO organization_members (organization_id, user_id, role, removed_at)
		VALUES ($1, $2, 'member', now())`, f.orgA, removedMember)
	for _, u := range []string{f.owner, dualOrgMember} {
		mustExec(t, `INSERT INTO organization_members (organization_id, user_id, role) VALUES ($1, $2, 'member')`, f.orgB, u)
	}

	mustExec(t, `INSERT INTO team_members (team_id, organization_id, user_id, role) VALUES ($1, $2, $3, 'owner')`,
		f.source, f.orgA, f.owner)
	mustExec(t, `INSERT INTO team_members (team_id, organization_id, user_id, role) VALUES ($1, $2, $3, 'owner')`,
		f.target1, f.orgA, f.owner)
	mustExec(t, `INSERT INTO team_members (team_id, organization_id, user_id, role) VALUES ($1, $2, $3, 'member')`,
		f.target1, f.orgA, target1Member)
	mustExec(t, `INSERT INTO team_members (team_id, organization_id, user_id, role) VALUES ($1, $2, $3, 'member')`,
		f.target2, f.orgA, target2Member)
	privWS := f.insert(t, `INSERT INTO teams (organization_id, owner_id, name, slug, is_personal)
		VALUES ($1, $2, 'Private Workspace', 'private-workspace', true) RETURNING id`, f.orgA, privateOnlyMember)
	mustExec(t, `INSERT INTO team_members (team_id, organization_id, user_id, role) VALUES ($1, $2, $3, 'owner')`,
		privWS, f.orgA, privateOnlyMember)
	mustExec(t, `INSERT INTO team_members (team_id, organization_id, user_id, role) VALUES ($1, $2, $3, 'member')`,
		f.target1, f.orgA, removedMember)
	mustExec(t, `INSERT INTO team_members (team_id, organization_id, user_id, role) VALUES ($1, $2, $3, 'member')`,
		f.target1, f.orgA, dualOrgMember)
	mustExec(t, `INSERT INTO team_members (team_id, organization_id, user_id, role) VALUES ($1, $2, $3, 'member')`,
		orgBTarget, f.orgB, dualOrgMember)

	listIDs := func(userID, orgID string, limit, offset int) ([]string, int) {
		t.Helper()
		teams, total, err := f.repo.ListSharedWithUser(ctx, userID, orgID, limit, offset)
		require.NoError(t, err)
		ids := make([]string, len(teams))
		for i := range teams {
			ids[i] = teams[i].ID
		}
		return ids, total
	}

	// Selected share: only target1 members see f.source; owner (already a member) does NOT.
	_, err := f.repo.Replace(ctx, f.orgA, f.source, f.owner, models.TeamSharingModeSelected, []string{f.target1})
	require.NoError(t, err)

	ids, total := listIDs(target1Member, f.orgA, 20, 0)
	assert.Equal(t, 1, total)
	assert.Equal(t, []string{f.source}, ids)

	ids, total = listIDs(f.owner, f.orgA, 20, 0)
	assert.Zero(t, total)
	assert.Empty(t, ids, "member of source team must never receive it as shared")

	for name, uid := range map[string]string{
		"untargeted":   target2Member,
		"private-only": privateOnlyMember,
		"teamless":     teamlessMember,
		"removed":      removedMember,
	} {
		got, cnt := listIDs(uid, f.orgA, 20, 0)
		assert.Zero(t, cnt, name)
		assert.Empty(t, got, name)
	}

	// Share source2 with all teams in Org A and otherOrgTeam with all teams in Org B.
	_, err = f.repo.Replace(ctx, f.orgA, source2, f.owner, models.TeamSharingModeAll, nil)
	require.NoError(t, err)
	_, err = f.repo.Replace(ctx, f.orgB, f.otherOrgTeam, f.owner, models.TeamSharingModeAll, nil)
	require.NoError(t, err)

	// Private-only user sees all-shared source2 only.
	ids, total = listIDs(privateOnlyMember, f.orgA, 20, 0)
	assert.Equal(t, 1, total)
	assert.Equal(t, []string{source2}, ids)

	// Dual-org user: scoped to Org A sees Org A's two shares, scoped to Org B sees Org B's one share,
	// unscoped sees all three.
	idsA, totalA := listIDs(dualOrgMember, f.orgA, 20, 0)
	assert.Equal(t, 2, totalA)
	assert.ElementsMatch(t, []string{f.source, source2}, idsA)

	idsB, totalB := listIDs(dualOrgMember, f.orgB, 20, 0)
	assert.Equal(t, 1, totalB)
	assert.Equal(t, []string{f.otherOrgTeam}, idsB)

	idsAll, totalAll := listIDs(dualOrgMember, "", 20, 0)
	assert.Equal(t, 3, totalAll)
	assert.ElementsMatch(t, []string{f.source, source2, f.otherOrgTeam}, idsAll)

	// Pagination + limit=0 count-only fast path.
	countOnly, countTotal := listIDs(dualOrgMember, f.orgA, 0, 0)
	assert.Equal(t, 2, countTotal)
	assert.Empty(t, countOnly)

	p1, t1 := listIDs(dualOrgMember, f.orgA, 1, 0)
	p2, t2 := listIDs(dualOrgMember, f.orgA, 1, 1)
	assert.Equal(t, 2, t1)
	assert.Equal(t, 2, t2)
	assert.Len(t, p1, 1)
	assert.Len(t, p2, 1)
	assert.NotEqual(t, p1[0], p2[0])

	// Personal source team defense-in-depth: never returned even if raw row exists.
	mustExec(t, `INSERT INTO team_shares (organization_id, source_team_id, target_team_id, created_by)
		VALUES ($1, $2, NULL, $3)`, f.orgA, f.personal, f.owner)
	idsAfterPersonal, totalAfterPersonal := listIDs(target1Member, f.orgA, 20, 0)
	assert.Equal(t, 2, totalAfterPersonal)
	assert.NotContains(t, idsAfterPersonal, f.personal)

	// Suspended Org A returns zero shared teams from Org A while Org B stays visible.
	mustExec(t, `UPDATE organizations SET status = 'suspended' WHERE id = $1`, f.orgA)
	idsSusp, totalSusp := listIDs(dualOrgMember, f.orgA, 20, 0)
	assert.Zero(t, totalSusp)
	assert.Empty(t, idsSusp)
	idsUnscopedSusp, totalUnscopedSusp := listIDs(dualOrgMember, "", 20, 0)
	assert.Equal(t, 1, totalUnscopedSusp)
	assert.Equal(t, []string{f.otherOrgTeam}, idsUnscopedSusp)
	mustExec(t, `UPDATE organizations SET status = 'active' WHERE id = $1`, f.orgA)

	// Removing sharing immediately removes the team from the list.
	_, err = f.repo.Replace(ctx, f.orgA, f.source, f.owner, models.TeamSharingModeOff, nil)
	require.NoError(t, err)
	idsFinal, totalFinal := listIDs(target1Member, f.orgA, 20, 0)
	assert.Equal(t, 1, totalFinal)
	assert.Equal(t, []string{source2}, idsFinal)
}
