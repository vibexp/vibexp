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

// teamMoveFixture is a team of organization from with its owner ann, its admin
// ben and its member cy. ben and cy are in organization to as well.
type teamMoveFixture struct {
	repo           repositories.AdminOrganizationRepository
	from, to, team string
	ann, ben, cy   string
	project        string
}

func newTeamMoveFixture(t *testing.T) *teamMoveFixture {
	t.Helper()
	dropOrganizationsAfter(t)
	f := &teamMoveFixture{repo: NewAdminOrganizationRepository(integrationDB)}
	f.ann, f.ben, f.cy = createOrgTestUser(t, "ann").ID, createOrgTestUser(t, "ben").ID, createOrgTestUser(t, "cy").ID
	f.from, f.to = f.insert(t, `INSERT INTO organizations (name, slug) VALUES ('From', 'from') RETURNING id`),
		f.insert(t, `INSERT INTO organizations (name, slug) VALUES ('To', 'to') RETURNING id`)
	mustExec(t, `INSERT INTO organization_members (organization_id, user_id, role)
		SELECT o, u, 'member' FROM unnest($1::uuid[]) o, unnest($2::uuid[]) u WHERE NOT (o = $3 AND u = $4)`,
		"{"+f.from+","+f.to+"}", "{"+f.ann+","+f.ben+","+f.cy+"}", f.to, f.ann)
	f.team = f.insert(t, `INSERT INTO teams (organization_id, owner_id, name, slug)
		VALUES ($1, $2, 'Platform', 'platform') RETURNING id`, f.from, f.ann)
	mustExec(t, `INSERT INTO team_members (team_id, organization_id, user_id, role) VALUES
		($1, $2, $3, 'owner'), ($1, $2, $4, 'admin'), ($1, $2, $5, 'member')`, f.team, f.from, f.ann, f.ben, f.cy)
	f.project = f.insert(t, `INSERT INTO projects (user_id, team_id, name, slug)
		VALUES ($1, $2, 'P', 'p') RETURNING id`, f.ann, f.team)
	return f
}

func (f *teamMoveFixture) insert(t *testing.T, query string, args ...any) string {
	t.Helper()
	var id string
	require.NoError(t, integrationDB.QueryRow(query, args...).Scan(&id))
	return id
}

func (f *teamMoveFixture) count(t *testing.T, query string, args ...any) int {
	t.Helper()
	var n int
	require.NoError(t, integrationDB.QueryRow(query, args...).Scan(&n))
	return n
}

func (f *teamMoveFixture) request() models.TeamMoveRequest {
	return models.TeamMoveRequest{
		TeamID: f.team, FromOrganizationID: f.from, ToOrganizationID: f.to, RequestedBy: f.ben,
	}
}

func (f *teamMoveFixture) moveWith(req models.TeamMoveRequest) (*models.TeamMove, error) {
	return f.repo.MoveTeam(context.Background(), req, func([]models.TeamMoveMember) (string, error) { return f.ben, nil })
}

// provider gives the organization an embedding provider and returns its id.
func (f *teamMoveFixture) provider(t *testing.T, organizationID, model string) string {
	t.Helper()
	return f.insert(t, `INSERT INTO embedding_providers (organization_id, name, provider_type, model)
		VALUES ($1, 'E', 'openai', $2) RETURNING id`, organizationID, model)
}

// embedded switches the team to the provider, with one embedding of model.
func (f *teamMoveFixture) embedded(t *testing.T, providerID, model string) {
	t.Helper()
	mustExec(t, `UPDATE teams SET organization_embedding_provider_id = $2 WHERE id = $1`, f.team, providerID)
	mustExec(t, `INSERT INTO embeddings (entity_type, entity_id, vector_embeddings, model_id, user_id, team_id)
		VALUES ('artifact', $1, array_fill(0.1, ARRAY[1024])::vector, $2, $3, $4)`, uuid.NewString(), model, f.ann, f.team)
}

// seed fills the team with everything that depends on its organization.
func (f *teamMoveFixture) seed(t *testing.T) {
	t.Helper()
	mustExec(t, `INSERT INTO team_statuses (organization_id, resource_type, slug, name) VALUES
		($1, 'artifact', 'in-review', 'In review'), ($1, 'artifact', 'unused', 'Unused'),
		($1, 'memory', 'in-review', 'Other resource'), ($1, 'prompt', 'shared', 'Theirs'),
		($2, 'prompt', 'shared', 'Ours')`, f.from, f.to)
	mustExec(t, `INSERT INTO types (organization_id, resource_type, slug, name, is_system) VALUES
		($1, 'artifacts', 'rfc', 'RFC', false), ($1, 'artifacts', 'unused', 'Unused', false)`, f.from)
	mustExec(t, `INSERT INTO artifacts (title, user_id, slug, project_id, team_id, content, status, type)
		VALUES ('A', $1, 'a', $2, $3, 'c', 'in-review', 'rfc')`, f.ann, f.project, f.team)
	mustExec(t, `
		WITH shared AS (
			INSERT INTO prompts (name, slug, body, user_id, project_id, team_id, status)
			SELECT s, s, 'b', $1, $2, $3, 'shared' FROM unnest(ARRAY['by-ann', 'by-ben']) s RETURNING id, slug
		)
		INSERT INTO prompt_shares (prompt_id, share_token, share_type, created_by)
		SELECT id, slug, 'public', CASE slug WHEN 'by-ann' THEN $1::uuid ELSE $4::uuid END FROM shared`,
		f.ann, f.project, f.team, f.ben)

	mustExec(t, `UPDATE organization_members SET default_team_id = $1 WHERE organization_id = $2`, f.team, f.from)
	mustExec(t, `INSERT INTO organization_invitations
			(organization_id, inviter_id, invitee_email, role, token, expires_at, team_assignments)
		VALUES ($1, $2, 'new@example.com', 'member', 'tok', now() + interval '1 day',
			jsonb_build_array(jsonb_build_object('team_id', $3::text, 'role', 'member'),
				jsonb_build_object('team_id', $4::text, 'role', 'admin')))`, f.from, f.ann, f.team, uuid.NewString())
	mustExec(t, `INSERT INTO api_keys (user_id, organization_id, name, key_hash, key_prefix)
		VALUES ($1, $3, 'k', 'h1', 'p'), ($2, $3, 'k', 'h2', 'p')`, f.ann, f.ben, f.from)

	seedTeamOverridePolicy(t, f.from, models.TeamOverridePolicy{models.OrganizationSettingGroupAISummary: true})
	model := f.insert(t, `INSERT INTO model_providers (organization_id, name, provider_type, model)
		VALUES ($1, 'M', 'openai', 'gpt') RETURNING id`, f.from)
	mustExec(t, `INSERT INTO team_ai_summary_settings (team_id, enabled, top_n, style, max_output_tokens, model_provider_id)
		VALUES ($1, true, 5, 'concise', 500, $2)`, f.team, model)
}

func (f *teamMoveFixture) assertReport(t *testing.T, moved *models.TeamMove) {
	t.Helper()
	assert.Equal(t, "From", moved.FromOrganizationName)
	assert.Equal(t, "To", moved.ToOrganizationName)
	assert.Equal(t, f.ann, moved.PreviousOwnerID)
	assert.Equal(t, f.ben, moved.OwnerID)
	stays := map[string]bool{}
	for _, member := range moved.Members {
		stays[member.UserID] = member.Stays
	}
	assert.Equal(t, map[string]bool{f.ann: false, f.ben: true, f.cy: true}, stays)
	assert.Equal(t, []models.TeamMoveDefinition{{ResourceType: "artifact", Slug: "in-review", Name: "In review"}},
		moved.Statuses, "only what is used and missing")
	assert.Equal(t, []models.TeamMoveDefinition{{ResourceType: "artifacts", Slug: "rfc", Name: "RFC"}}, moved.Types)
	assert.Equal(t, []models.OrganizationSettingGroup{models.OrganizationSettingGroupAISummary}, moved.SettingsInactive)
	assert.True(t, moved.AISummaryProviderCleared)
	assert.Equal(t, 1, moved.InvitationsChanged)
	assert.Equal(t, 1, moved.MembersWithOldCredentials, "ben; ann leaves the team")
	assert.Equal(t, models.TeamMoveSearchReembedding, moved.Search)
}

func TestIntegrationTeamMove(t *testing.T) {
	f := newTeamMoveFixture(t)
	f.seed(t)
	f.embedded(t, f.provider(t, f.from, "old-model"), "old-model")
	target := f.provider(t, f.to, "new-model")
	req := f.request()

	req.DryRun = true
	moved, err := f.moveWith(req)
	require.NoError(t, err)
	f.assertReport(t, moved)
	assert.Equal(t, 1, f.count(t, `SELECT count(*) FROM teams WHERE id = $1 AND organization_id = $2 AND owner_id = $3`,
		f.team, f.from, f.ann), "a dry run changes nothing")
	assert.Equal(t, 3, f.count(t, `SELECT count(*) FROM team_members WHERE organization_id = $1`, f.from))
	assert.Equal(t, 2, f.count(t, `SELECT count(*) FROM prompt_shares`))
	assert.Equal(t, 1, f.count(t, `SELECT count(*) FROM embeddings`))
	assert.Zero(t, f.count(t, `SELECT count(*) FROM embedding_switches`))
	assert.Zero(t, f.count(t, `SELECT count(*) FROM team_statuses WHERE team_id IS NOT NULL`))

	req.DryRun = false
	moved, err = f.moveWith(req)
	require.NoError(t, err)
	f.assertReport(t, moved)
	f.assertMoved(t, target)
}

func (f *teamMoveFixture) assertMoved(t *testing.T, provider string) {
	t.Helper()
	ctx := context.Background()
	assert.Equal(t, 1, f.count(t, `SELECT count(*) FROM teams WHERE id = $1 AND organization_id = $2 AND owner_id = $3`,
		f.team, f.to, f.ben))
	assert.Equal(t, 2, f.count(t, `SELECT count(*) FROM team_members WHERE team_id = $1 AND organization_id = $2
		AND (user_id, role) IN (($3, 'owner'), ($4, 'member'))`, f.team, f.to, f.ben, f.cy))
	assert.Equal(t, 2, f.count(t, `SELECT count(*) FROM team_members`), "ann lost access")
	assert.Equal(t, 1, f.count(t, `SELECT count(*) FROM prompt_shares WHERE share_token = 'by-ben'`))
	assert.Equal(t, 1, f.count(t, `SELECT count(*) FROM prompt_shares`))
	assert.Zero(t, f.count(t, `SELECT count(*) FROM organization_members WHERE default_team_id = $1`, f.team))
	assert.Equal(t, 1, f.count(t, `SELECT jsonb_array_length(team_assignments) FROM organization_invitations`))
	assert.Zero(t, f.count(t, `SELECT count(*) FROM team_ai_summary_settings WHERE model_provider_id IS NOT NULL`))

	statuses := NewTeamStatusRepository(integrationDB)
	confirmed, err := statuses.ConfirmSlug(ctx, f.team, models.StatusResourceTypeArtifact, "in-review")
	require.NoError(t, err)
	assert.True(t, confirmed, "the artifact keeps its status")
	list, err := statuses.List(ctx, f.team, models.StatusResourceTypePrompt)
	require.NoError(t, err)
	require.Len(t, list, 1)
	assert.Equal(t, "Ours", list[0].Name, "the destination's status of the same slug")
	assert.Equal(t, 1, f.count(t, `SELECT count(*) FROM types WHERE team_id = $1 AND slug = 'rfc'`, f.team))

	assert.Zero(t, f.count(t, `SELECT count(*) FROM embeddings`))
	assert.Equal(t, 1, f.count(t, `SELECT count(*) FROM embedding_switches WHERE team_id = $1 AND organization_id = $2
		AND provider_id = $3 AND model_id = 'new-model' AND status = 'pending'`, f.team, f.to, provider))
}

func TestIntegrationTeamMove_Search(t *testing.T) {
	for name, tt := range map[string]struct {
		destinationModel string
		ownProvider      bool
		want             models.TeamMoveSearch
		embeddings       int
		switched         bool
	}{
		"the same model":        {destinationModel: "m", want: models.TeamMoveSearchUnchanged, embeddings: 1, switched: true},
		"another model":         {destinationModel: "n", want: models.TeamMoveSearchReembedding},
		"no provider":           {want: models.TeamMoveSearchKeywordOnly},
		"a provider of its own": {destinationModel: "n", ownProvider: true, want: models.TeamMoveSearchUnchanged, embeddings: 1},
	} {
		t.Run(name, func(t *testing.T) {
			f := newTeamMoveFixture(t)
			f.embedded(t, f.provider(t, f.from, "m"), "m")
			if tt.destinationModel != "" {
				f.provider(t, f.to, tt.destinationModel)
			}
			if tt.ownProvider {
				mustExec(t, `INSERT INTO embedding_providers (team_id, user_id, name, provider_type, model)
					VALUES ($1, $2, 'Own', 'openai', 'm')`, f.team, f.ann)
			}
			moved, err := f.moveWith(f.request())
			require.NoError(t, err)
			assert.Equal(t, tt.want, moved.Search)
			assert.Equal(t, tt.embeddings, f.count(t, `SELECT count(*) FROM embeddings`))
			_, err = NewEmbeddingProviderRepository(integrationDB).GetActiveProvider(context.Background(), f.team)
			if tt.switched || tt.ownProvider {
				assert.NoError(t, err)
			} else {
				assert.ErrorIs(t, err, repositories.ErrNoActiveEmbeddingProvider)
			}
		})
	}
}

func TestIntegrationTeamMove_Refusals(t *testing.T) {
	f := newTeamMoveFixture(t)
	private := f.insert(t, `INSERT INTO teams (organization_id, owner_id, name, slug, is_personal)
		VALUES ($1, $2, 'W', 'private-workspace', true) RETURNING id`, f.from, f.ben)
	mustExec(t, `INSERT INTO teams (organization_id, owner_id, name, slug) VALUES ($1, $2, 'T', 'platform')`, f.to, f.ben)
	with := func(change func(*models.TeamMoveRequest)) models.TeamMoveRequest {
		req := f.request()
		change(&req)
		return req
	}
	for want, req := range map[error]models.TeamMoveRequest{
		repositories.ErrTeamSlugTaken:               f.request(),
		repositories.ErrTeamMovePrivateWorkspace:    with(func(r *models.TeamMoveRequest) { r.TeamID = private }),
		repositories.ErrTeamNotFound:                with(func(r *models.TeamMoveRequest) { r.TeamID = uuid.NewString() }),
		repositories.ErrOrganizationNotFound:        with(func(r *models.TeamMoveRequest) { r.FromOrganizationID = uuid.NewString() }),
		repositories.ErrTeamMoveDestinationNotFound: with(func(r *models.TeamMoveRequest) { r.ToOrganizationID = uuid.NewString() }),
	} {
		_, err := f.moveWith(req)
		assert.ErrorIs(t, err, want)
	}
	for _, suspended := range []string{f.from, f.to} {
		mustExec(t, `UPDATE organizations SET status = 'suspended' WHERE id = $1`, suspended)
		_, err := f.moveWith(f.request())
		assert.ErrorIs(t, err, repositories.ErrTeamMoveOrganizationSuspended)
		mustExec(t, `UPDATE organizations SET status = 'active' WHERE id = $1`, suspended)
	}
	assert.Equal(t, 3, f.count(t, `SELECT count(*) FROM team_members WHERE organization_id = $1`, f.from))

	moved, err := f.moveWith(with(func(r *models.TeamMoveRequest) { r.Slug = "platform-2" }))
	require.NoError(t, err)
	assert.Equal(t, "platform-2", moved.TeamSlug)
}

func TestIntegrationTeamMove_RefusesActiveShares(t *testing.T) {
	for _, dryRun := range []bool{false, true} {
		name := "live"
		if dryRun {
			name = "dry run"
		}
		t.Run(name, func(t *testing.T) {
			f := newTeamMoveFixture(t)
			peer := f.insert(t, `INSERT INTO teams (organization_id, owner_id, name, slug)
				VALUES ($1, $2, 'Peer', 'peer') RETURNING id`, f.from, f.ann)
			req := f.request()
			req.DryRun = dryRun

			// Refused when the moved team is a share source.
			mustExec(t, `INSERT INTO team_shares (organization_id, source_team_id, target_team_id, created_by)
				VALUES ($1, $2, NULL, $3)`, f.from, f.team, f.ann)
			_, err := f.moveWith(req)
			assert.ErrorIs(t, err, repositories.ErrTeamMoveHasActiveShares)

			// Refused when the moved team is a share target.
			mustExec(t, `DELETE FROM team_shares WHERE organization_id = $1`, f.from)
			mustExec(t, `INSERT INTO team_shares (organization_id, source_team_id, target_team_id, created_by)
				VALUES ($1, $2, $3, $4)`, f.from, peer, f.team, f.ann)
			_, err = f.moveWith(req)
			assert.ErrorIs(t, err, repositories.ErrTeamMoveHasActiveShares)

			// Removing shares unblocks the move.
			mustExec(t, `DELETE FROM team_shares WHERE organization_id = $1`, f.from)
			moved, err := f.moveWith(req)
			require.NoError(t, err)
			assert.Equal(t, f.team, req.TeamID)
			assert.Equal(t, "Platform", moved.TeamName)
		})
	}
}

// TestIntegrationTeamMove_MemberAddedMeanwhile: somebody added while the move
// runs waits for it, and gets in only if they are in the destination.
func TestIntegrationTeamMove_MemberAddedMeanwhile(t *testing.T) {
	for name, inDestination := range map[string]bool{"in the destination": true, "not in it": false} {
		t.Run(name, func(t *testing.T) {
			f := newTeamMoveFixture(t)
			ctx := context.Background()
			dee := createOrgTestUser(t, "dee").ID
			mustExec(t, `INSERT INTO organization_members (organization_id, user_id, role) VALUES ($1, $2, 'member')`, f.from, dee)
			if inDestination {
				mustExec(t, `INSERT INTO organization_members (organization_id, user_id, role) VALUES ($1, $2, 'member')`, f.to, dee)
			}
			added := make(chan error, 1)
			_, err := f.repo.MoveTeam(ctx, f.request(), func([]models.TeamMoveMember) (string, error) {
				go func() {
					added <- NewTeamMemberRepository(integrationDB).Create(ctx, &models.TeamMember{
						TeamID: f.team, UserID: dee, Role: models.TeamMemberRoleMember, CreatedAt: time.Now(), UpdatedAt: time.Now(),
					})
				}()
				require.Eventually(t, func() bool {
					return f.count(t, `SELECT count(*) FROM pg_stat_activity
						WHERE wait_event_type = 'Lock' AND query LIKE '%INSERT INTO team_members%' AND datname = current_database()`) > 0
				}, 5*time.Second, 10*time.Millisecond, "the insert waits for the move")
				return f.ben, nil
			})
			require.NoError(t, err)
			err = <-added
			if inDestination {
				require.NoError(t, err)
			} else {
				require.ErrorIs(t, err, repositories.ErrOrganizationMemberNotFound)
			}
			assert.Zero(t, f.count(t, `SELECT count(*) FROM team_members WHERE team_id = $1 AND organization_id <> $2`, f.team, f.to))
		})
	}
}

// TestIntegrationTeamMove_DeletesCrossTeamRelations verifies #1711: moving a
// team to another organization deletes cross-team relations where the moved
// team is either the linking team or the target team, while keeping same-team
// relations intact.
func TestIntegrationTeamMove_DeletesCrossTeamRelations(t *testing.T) {
	f := newTeamMoveFixture(t)
	otherTeam := f.insert(t, `INSERT INTO teams (organization_id, owner_id, name, slug)
		VALUES ($1, $2, 'Other', 'other') RETURNING id`, f.from, f.ann)
	otherProj := f.insert(t, `INSERT INTO projects (user_id, team_id, name, slug)
		VALUES ($1, $2, 'OtherP', 'other-p') RETURNING id`, f.ann, otherTeam)

	artA := uuid.NewString()
	bpA := uuid.NewString()
	artOther := uuid.NewString()
	bpOther := uuid.NewString()

	// 1. Same-team relation in moved team (must survive).
	mustExec(t, `INSERT INTO resource_relations
		(team_id, project_id, from_type, from_id, to_type, to_id, target_team_id, relation_type, origin, status)
		VALUES ($1, $2, 'artifact', $3, 'blueprint', $4, NULL, 'governed-by', 'human', 'confirmed')`,
		f.team, f.project, artA, bpA)
	// 2. Outgoing cross-team relation from moved team -> otherTeam (must be deleted).
	mustExec(t, `INSERT INTO resource_relations
		(team_id, project_id, from_type, from_id, to_type, to_id, target_team_id, relation_type, origin, status)
		VALUES ($1, $2, 'artifact', $3, 'blueprint', $4, $5, 'governed-by', 'human', 'confirmed')`,
		f.team, f.project, artA, bpOther, otherTeam)
	// 3. Incoming cross-team relation from otherTeam -> moved team (must be deleted).
	mustExec(t, `INSERT INTO resource_relations
		(team_id, project_id, from_type, from_id, to_type, to_id, target_team_id, relation_type, origin, status)
		VALUES ($1, $2, 'artifact', $3, 'blueprint', $4, $5, 'governed-by', 'human', 'confirmed')`,
		otherTeam, otherProj, artOther, bpA, f.team)

	_, err := f.moveWith(f.request())
	require.NoError(t, err)

	assert.Equal(t, 1, f.count(t, `SELECT count(*) FROM resource_relations WHERE team_id = $1 AND target_team_id IS NULL`, f.team),
		"same-team relation in moved team must survive")
	assert.Zero(t, f.count(t, `SELECT count(*) FROM resource_relations WHERE team_id = $1 AND target_team_id IS NOT NULL`, f.team),
		"outgoing cross-team relation from moved team must be deleted")
	assert.Zero(t, f.count(t, `SELECT count(*) FROM resource_relations WHERE target_team_id = $1`, f.team),
		"incoming cross-team relation targeting moved team must be deleted")
}

// TestIntegrationTeamMove_DeletesCrossTeamPromptReferences verifies #1712:
// moving a team to another organization deletes cross-team prompt_references
// rows in both directions (outgoing from moved team and incoming to moved team)
// while keeping same-team prompt_references intact.
func TestIntegrationTeamMove_DeletesCrossTeamPromptReferences(t *testing.T) {
	f := newTeamMoveFixture(t)
	otherTeam := f.insert(t, `INSERT INTO teams (organization_id, owner_id, name, slug)
		VALUES ($1, $2, 'Other', 'other') RETURNING id`, f.from, f.ann)
	otherProj := f.insert(t, `INSERT INTO projects (user_id, team_id, name, slug)
		VALUES ($1, $2, 'OtherP', 'other-p') RETURNING id`, f.ann, otherTeam)

	promptMovedA := f.insert(t, `INSERT INTO prompts (user_id, team_id, project_id, name, slug, body, status)
		VALUES ($1, $2, $3, 'Moved A', 'moved-a', 'body', 'published') RETURNING id`, f.ann, f.team, f.project)
	promptMovedB := f.insert(t, `INSERT INTO prompts (user_id, team_id, project_id, name, slug, body, status)
		VALUES ($1, $2, $3, 'Moved B', 'moved-b', 'body', 'published') RETURNING id`, f.ann, f.team, f.project)
	promptOtherA := f.insert(t, `INSERT INTO prompts (user_id, team_id, project_id, name, slug, body, status)
		VALUES ($1, $2, $3, 'Other A', 'other-a', 'body', 'published') RETURNING id`, f.ann, otherTeam, otherProj)
	promptOtherB := f.insert(t, `INSERT INTO prompts (user_id, team_id, project_id, name, slug, body, status)
		VALUES ($1, $2, $3, 'Other B', 'other-b', 'body', 'published') RETURNING id`, f.ann, otherTeam, otherProj)

	// 1. Same-team reference in moved team (must survive).
	mustExec(t, `INSERT INTO prompt_references (prompt_id, referenced_prompt_id) VALUES ($1, $2)`, promptMovedA, promptMovedB)
	// 2. Same-team reference in other team (must survive).
	mustExec(t, `INSERT INTO prompt_references (prompt_id, referenced_prompt_id) VALUES ($1, $2)`, promptOtherA, promptOtherB)
	// 3. Outgoing cross-team reference: moved team -> other team (must be deleted).
	mustExec(t, `INSERT INTO prompt_references (prompt_id, referenced_prompt_id) VALUES ($1, $2)`, promptMovedA, promptOtherA)
	// 4. Incoming cross-team reference: other team -> moved team (must be deleted).
	mustExec(t, `INSERT INTO prompt_references (prompt_id, referenced_prompt_id) VALUES ($1, $2)`, promptOtherA, promptMovedB)

	_, err := f.moveWith(f.request())
	require.NoError(t, err)

	assert.Equal(t, 1, f.count(t, `SELECT count(*) FROM prompt_references WHERE prompt_id = $1 AND referenced_prompt_id = $2`,
		promptMovedA, promptMovedB), "same-team prompt reference in moved team must survive")
	assert.Equal(t, 1, f.count(t, `SELECT count(*) FROM prompt_references WHERE prompt_id = $1 AND referenced_prompt_id = $2`,
		promptOtherA, promptOtherB), "same-team prompt reference in other team must survive")
	assert.Zero(t, f.count(t, `SELECT count(*) FROM prompt_references WHERE prompt_id = $1 AND referenced_prompt_id = $2`,
		promptMovedA, promptOtherA), "outgoing cross-team prompt reference from moved team must be deleted")
	assert.Zero(t, f.count(t, `SELECT count(*) FROM prompt_references WHERE prompt_id = $1 AND referenced_prompt_id = $2`,
		promptOtherA, promptMovedB), "incoming cross-team prompt reference targeting moved team must be deleted")
}
