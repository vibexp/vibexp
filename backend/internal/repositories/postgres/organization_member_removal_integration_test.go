//go:build integration

package postgres

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/lib/pq"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/vibexp/vibexp/internal/models"
	"github.com/vibexp/vibexp/internal/repositories"
)

// removalFixture is an organization with an owner who removes a member. The
// member has a private workspace with a prompt in it.
type removalFixture struct {
	*orgInvitationFixture
	orgs                         repositories.OrganizationRepository
	member                       string
	workspace, workspacePromptID string
}

func newRemovalFixture(t *testing.T) *removalFixture {
	t.Helper()
	f := &removalFixture{orgInvitationFixture: newOrgInvitationFixture(t), orgs: NewOrganizationRepository(integrationDB)}
	setOrgRole(t, f.inviter, models.OrganizationRoleOwner)
	f.member = createOrgTestUser(t, "leaver").ID
	f.workspace = f.teamOf(t, f.member, "workspace", true)
	project := insertTestProject(t, f.member, f.workspace)
	f.workspacePromptID = insertTestPrompt(t, f.member, f.workspace, project, "secret", "body", "published")
	return f
}

func (f *removalFixture) teamOf(t *testing.T, ownerID, name string, personal bool) string {
	t.Helper()
	now := time.Now()
	team := &models.Team{
		OrganizationID: f.orgID, OwnerID: ownerID, Name: name, Slug: name, IsPersonal: personal,
		CreatedAt: now, UpdatedAt: now,
	}
	require.NoError(t, NewTeamRepository(integrationDB).Create(context.Background(), team))
	return team.ID
}

func (f *removalFixture) removal(teamOwnerID string) repositories.OrganizationMemberRemoval {
	return repositories.OrganizationMemberRemoval{
		OrganizationID: f.orgID, ActorID: f.inviter, UserID: f.member, TeamOwnerID: teamOwnerID, RetentionDays: 30,
	}
}

func (f *removalFixture) remove(t *testing.T) *models.RemovedOrganizationMember {
	t.Helper()
	removed, err := f.orgs.RemoveMember(context.Background(), f.removal(f.inviter), allowRemoval)
	require.NoError(t, err)
	return removed
}

func allowRemoval(map[string]models.OrganizationRole, int) error { return nil }

func (f *removalFixture) count(t *testing.T, query string, args ...any) int {
	t.Helper()
	var n int
	require.NoError(t, integrationDB.QueryRowContext(context.Background(), query, args...).Scan(&n))
	return n
}

// opensWorkspace reports whether the member gets into their workspace by every
// route: the team, its content, and a public share link.
func (f *removalFixture) opensWorkspace(t *testing.T) (team, content, shareLink bool) {
	t.Helper()
	ctx := context.Background()
	_, err := NewTeamRepository(integrationDB).ResolveByIdentifier(ctx, f.member, "", f.workspace)
	team = err == nil
	prompts := NewPromptRepository(integrationDB)
	_, err = prompts.GetByID(ctx, f.member, f.workspace, f.workspacePromptID)
	content = err == nil
	_, err = prompts.GetByID(ctx, "", "", f.workspacePromptID)
	return team, content, err == nil
}

func (f *removalFixture) requireWorkspaceOpen(t *testing.T, want bool) {
	t.Helper()
	team, content, shareLink := f.opensWorkspace(t)
	require.Equal(t, []bool{want, want, want}, []bool{team, content, shareLink}, "team, content, share link")
}

func TestIntegrationOrganizationRemoval_EndsAccessAndPassesTeamsOn(t *testing.T) {
	f := newRemovalFixture(t)
	ctx := context.Background()
	other := createOrgTestUser(t, "other").ID
	owned, joined := f.teamOf(t, f.member, "owned", false), f.team(t, "joined", false)
	project := insertTestProject(t, f.member, owned)
	written := insertTestPrompt(t, f.member, owned, project, "kept", "body", "published")
	addMember := func(teamID, userID string, role models.TeamMemberRole) {
		t.Helper()
		now := time.Now()
		require.NoError(t, NewTeamMemberRepository(integrationDB).Create(ctx, &models.TeamMember{
			TeamID: teamID, UserID: userID, Role: role, CreatedAt: now, UpdatedAt: now,
		}))
	}
	addMember(joined, f.member, models.TeamMemberRoleAdmin)
	addMember(owned, other, models.TeamMemberRoleMember)
	addMember(f.workspace, other, models.TeamMemberRoleMember)
	require.NoError(t, NewUserRepository(integrationDB).UpdateDefaultTeamID(ctx, f.member, owned))
	f.exec(t, `INSERT INTO api_keys (user_id, name, key_hash, key_prefix, organization_id) VALUES ($1, 'k', 'h', 'p', $2)`,
		f.member, f.orgID)
	f.requireWorkspaceOpen(t, true)

	removal := f.removal(other)
	var seen map[string]models.OrganizationRole
	removed, err := f.orgs.RemoveMember(ctx, removal, func(current map[string]models.OrganizationRole, owners int) error {
		seen = current
		assert.Equal(t, 1, owners)
		return nil
	})
	require.NoError(t, err)

	assert.Equal(t, map[string]models.OrganizationRole{
		f.inviter: models.OrganizationRoleOwner, f.member: models.OrganizationRoleMember, other: models.OrganizationRoleMember,
	}, seen)
	assert.Equal(t, models.OrganizationRoleMember, removed.Role)
	assert.Equal(t, "leaver@example.com", removed.Email)
	assert.Equal(t, []models.TransferredTeam{{ID: owned, Name: "owned"}}, removed.TransferredTeams)
	assert.True(t, removed.APIAccessRevoked)
	assert.WithinDuration(t, time.Now().AddDate(0, 0, 30), removed.PurgeAfter, 2*time.Hour)

	assert.Zero(t, f.count(t, `SELECT count(*) FROM team_members WHERE user_id = $1`, f.member))
	f.requireWorkspaceOpen(t, false)
	assert.Zero(t, f.count(t, `SELECT count(*) FROM team_members WHERE team_id = $1`, f.workspace), "nobody can open it")
	assert.Equal(t, 1, f.count(t, `SELECT count(*) FROM teams WHERE id = $1 AND owner_id = $2`, f.workspace, f.member))
	assert.Equal(t, 1, f.count(t, `SELECT count(*) FROM prompts WHERE id = $1`, f.workspacePromptID))

	team, err := NewTeamRepository(integrationDB).GetByID(ctx, owned)
	require.NoError(t, err)
	assert.Equal(t, other, team.OwnerID)
	owner, err := NewTeamMemberRepository(integrationDB).GetByTeamAndUser(ctx, owned, other)
	require.NoError(t, err)
	assert.Equal(t, models.TeamMemberRoleOwner, owner.Role, "an existing member is promoted")
	prompt, err := NewPromptRepository(integrationDB).GetByID(ctx, other, owned, written)
	require.NoError(t, err)
	assert.Equal(t, f.member, prompt.UserID, "content keeps its author")

	assert.Zero(t, f.count(t, `SELECT count(*) FROM api_keys WHERE user_id = $1`, f.member))
	assert.Equal(t, 1, f.count(t,
		`SELECT count(*) FROM users WHERE id = $1 AND api_tokens_valid_after IS NOT NULL AND default_team_id = $2`,
		f.member, f.workspace), "the default team is one they get back")
	_, err = f.orgs.GetMember(ctx, f.orgID, f.member)
	assert.ErrorIs(t, err, repositories.ErrOrganizationMemberNotFound)

	_, err = f.orgs.RemoveMember(ctx, removal, allowRemoval)
	assert.ErrorIs(t, err, repositories.ErrOrganizationMemberNotFound, "a second removal")
}

// Someone who stays in another organization loses only this one's keys and
// OAuth grants.
func TestIntegrationOrganizationRemoval_KeepsKeysOfOtherOrganizations(t *testing.T) {
	f := newRemovalFixture(t)
	second := secondOrganization(t, f.member)
	for hash, organizationID := range map[string]string{"here": f.orgID, "there": second} {
		f.exec(t, `INSERT INTO api_keys (user_id, name, key_hash, key_prefix, organization_id) VALUES ($1, 'k', $2, 'p', $3)`,
			f.member, hash, organizationID)
		for _, table := range oauthSubjectTables {
			f.exec(t, `INSERT INTO `+table+` (signature, request_id, client_id, subject, organization_id)
				VALUES ($2, 'r', 'c', $1, $3)`, f.member, hash+"-"+f.member, organizationID)
		}
	}

	removed := f.remove(t)

	assert.EqualValues(t, 1, removed.DeletedAPIKeys)
	assert.False(t, removed.APIAccessRevoked)
	keys, err := NewAPIKeyRepository(integrationDB).GetByUserID(context.Background(), f.member)
	require.NoError(t, err)
	require.Len(t, keys, 1)
	assert.Equal(t, second, keys[0].OrganizationID)
	for _, table := range oauthSubjectTables {
		assert.Zero(t, f.count(t, `SELECT count(*) FROM `+table+` WHERE subject = $1 AND organization_id = $2`,
			f.member, f.orgID), table)
		assert.Equal(t, 1, f.count(t, `SELECT count(*) FROM `+table+` WHERE subject = $1`, f.member), table)
	}
}

func TestIntegrationOrganizationRemoval_NewOwnerNeedNotBeInTheTeam(t *testing.T) {
	f := newRemovalFixture(t)
	owned := f.teamOf(t, f.member, "owned", false)
	f.remove(t)
	owner, err := NewTeamMemberRepository(integrationDB).GetByTeamAndUser(context.Background(), owned, f.inviter)
	require.NoError(t, err)
	assert.Equal(t, models.TeamMemberRoleOwner, owner.Role)
}

func TestIntegrationOrganizationRemoval_RefusalChangesNothing(t *testing.T) {
	f := newRemovalFixture(t)
	refused := errors.New("refused")
	_, err := f.orgs.RemoveMember(context.Background(), f.removal(f.inviter),
		func(map[string]models.OrganizationRole, int) error { return refused })
	require.ErrorIs(t, err, refused)
	f.requireWorkspaceOpen(t, true)

	removal := f.removal(f.inviter)
	removal.OrganizationID = uuid.NewString()
	_, err = f.orgs.RemoveMember(context.Background(), removal, allowRemoval)
	assert.ErrorIs(t, err, repositories.ErrOrganizationNotFound)
}

func TestIntegrationOrganizationRemoval_RevokesInvitations(t *testing.T) {
	f := newRemovalFixture(t)
	ctx := context.Background()
	joined := f.team(t, "joined", false)
	mine := f.create(t, f.invitation("leaver@example.com"))[0]
	other := f.create(t, f.invitation("someone@example.com"))[0]
	teamInvite := func(teamID, email string) *models.TeamInvitation {
		t.Helper()
		now := time.Now()
		inv := &models.TeamInvitation{
			TeamID: teamID, InviterID: f.inviter, InviteeEmail: email, Role: models.TeamMemberRoleMember,
			Token: uuid.NewString(), Status: models.InvitationStatusPending,
			ExpiresAt: now.Add(time.Hour), CreatedAt: now, UpdatedAt: now,
		}
		require.NoError(t, NewTeamInvitationRepository(integrationDB).Create(ctx, inv))
		return inv
	}
	toTeam, toWorkspace := teamInvite(joined, "leaver@example.com"), teamInvite(f.workspace, "guest@example.com")
	unrelated := teamInvite(joined, "guest@example.com")

	removed := f.remove(t)

	assert.ElementsMatch(t, []string{mine.ID, toTeam.ID, toWorkspace.ID}, removed.RevokedInvitationIDs)
	_, err := f.repo.Accept(ctx, mine, f.member, testWorkspace)
	assert.ErrorIs(t, err, repositories.ErrOrganizationInvitationNotPending)
	now := time.Now()
	err = NewTeamInvitationRepository(integrationDB).Accept(ctx, toTeam.ID, &models.TeamMember{
		TeamID: joined, UserID: f.member, Role: models.TeamMemberRoleMember, CreatedAt: now, UpdatedAt: now,
	})
	assert.ErrorIs(t, err, repositories.ErrTeamInvitationNotPending)
	assert.Equal(t, 1, f.count(t,
		`SELECT count(*) FROM organization_invitations WHERE id = $1 AND status = 'pending'`, other.ID))
	assert.Equal(t, 1, f.count(t,
		`SELECT count(*) FROM team_invitations WHERE id = $1 AND status = 'pending'`, unrelated.ID))
}

// Inviting someone again gives their private workspace back, whichever kind of
// invitation they accept.
func TestIntegrationOrganizationRemoval_InvitedAgain(t *testing.T) {
	accept := map[string]func(*testing.T, *removalFixture){
		"organization invitation": func(t *testing.T, f *removalFixture) {
			_, err := f.repo.Accept(context.Background(), f.offer(t, models.OrganizationRoleMember), f.member, testWorkspace)
			require.NoError(t, err)
		},
		"team invitation": func(t *testing.T, f *removalFixture) {
			team, now := f.team(t, "shared", false), time.Now()
			repo := NewTeamInvitationRepository(integrationDB)
			inv := &models.TeamInvitation{
				TeamID: team, InviterID: f.inviter, InviteeEmail: "leaver@example.com", Role: models.TeamMemberRoleMember,
				Token: uuid.NewString(), Status: models.InvitationStatusPending,
				ExpiresAt: now.Add(time.Hour), CreatedAt: now, UpdatedAt: now,
			}
			require.NoError(t, repo.Create(context.Background(), inv))
			require.NoError(t, repo.Accept(context.Background(), inv.ID, &models.TeamMember{
				TeamID: team, UserID: f.member, Role: models.TeamMemberRoleMember, CreatedAt: now, UpdatedAt: now,
			}))
		},
	}
	for name, acceptInvitation := range accept {
		t.Run(name, func(t *testing.T) {
			f := newRemovalFixture(t)
			owned := f.teamOf(t, f.member, "owned", false)
			f.remove(t)
			f.requireWorkspaceOpen(t, false)

			acceptInvitation(t, f)

			f.requireWorkspaceOpen(t, true)
			member, err := f.orgs.GetMember(context.Background(), f.orgID, f.member)
			require.NoError(t, err)
			assert.Nil(t, member.PurgeAfter)
			_, err = NewTeamMemberRepository(integrationDB).GetByTeamAndUser(context.Background(), owned, f.member)
			assert.ErrorIs(t, err, repositories.ErrTeamMemberNotFound, "a team that was passed on is not given back")
		})
	}
}

// whileRemoving starts a removal, runs meanwhile while it holds its locks, and
// waits for both.
func (f *removalFixture) whileRemoving(t *testing.T, meanwhile func() error) error {
	t.Helper()
	started := make(chan struct{})
	var wg sync.WaitGroup
	var removeErr, otherErr error
	wg.Go(func() {
		_, removeErr = f.orgs.RemoveMember(context.Background(), f.removal(f.inviter),
			func(map[string]models.OrganizationRole, int) error {
				close(started)
				time.Sleep(100 * time.Millisecond)
				return nil
			})
	})
	<-started
	wg.Go(func() { otherErr = meanwhile() })
	wg.Wait()
	require.NoError(t, removeErr)
	return otherErr
}

func TestIntegrationOrganizationRemoval_NothingSlipsInMeanwhile(t *testing.T) {
	ctx := context.Background()
	now := time.Now()
	tests := map[string]struct {
		meanwhile func(*testing.T, *removalFixture) func() error
		want      error
	}{
		"creating a team": {
			meanwhile: func(_ *testing.T, f *removalFixture) func() error {
				return func() error {
					return NewTeamRepository(integrationDB).Create(ctx, &models.Team{
						OrganizationID: f.orgID, OwnerID: f.member, Name: "late", Slug: "late", CreatedAt: now, UpdatedAt: now,
					})
				}
			},
			want: repositories.ErrOrganizationMemberNotFound,
		},
		"being added to a team": {
			meanwhile: func(t *testing.T, f *removalFixture) func() error {
				team := f.team(t, "shared", false)
				return func() error {
					return NewTeamMemberRepository(integrationDB).Create(ctx, &models.TeamMember{
						TeamID: team, UserID: f.member, Role: models.TeamMemberRoleMember, CreatedAt: now, UpdatedAt: now,
					})
				}
			},
			want: repositories.ErrOrganizationMemberNotFound,
		},
		"accepting a team invitation": {
			meanwhile: func(t *testing.T, f *removalFixture) func() error {
				team := f.team(t, "shared", false)
				repo := NewTeamInvitationRepository(integrationDB)
				inv := &models.TeamInvitation{
					TeamID: team, InviterID: f.inviter, InviteeEmail: "leaver@example.com", Role: models.TeamMemberRoleMember,
					Token: uuid.NewString(), Status: models.InvitationStatusPending,
					ExpiresAt: now.Add(time.Hour), CreatedAt: now, UpdatedAt: now,
				}
				require.NoError(t, repo.Create(ctx, inv))
				return func() error {
					return repo.Accept(ctx, inv.ID, &models.TeamMember{
						TeamID: team, UserID: f.member, Role: models.TeamMemberRoleMember, CreatedAt: now, UpdatedAt: now,
					})
				}
			},
			want: repositories.ErrTeamInvitationNotPending,
		},
		"accepting an organization invitation": {
			meanwhile: func(t *testing.T, f *removalFixture) func() error {
				inv := f.create(t, f.invitation("leaver@example.com"))[0]
				return func() error {
					_, err := f.repo.Accept(ctx, inv, f.member, testWorkspace)
					return err
				}
			},
			want: repositories.ErrOrganizationInvitationNotPending,
		},
	}
	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			f := newRemovalFixture(t)
			assert.ErrorIs(t, f.whileRemoving(t, tc.meanwhile(t, f)), tc.want)
			assert.Zero(t, f.count(t, `SELECT count(*) FROM team_members WHERE user_id = $1`, f.member))
		})
	}
}

// Transfers to and from the member while they are being removed never leave them
// owning a team, and never deadlock.
func TestIntegrationOrganizationRemoval_ConcurrentTransfers(t *testing.T) {
	ctx := context.Background()
	for range 10 {
		f := newRemovalFixture(t)
		now := time.Now()
		mine, theirs := f.teamOf(t, f.member, "mine", false), f.team(t, "theirs", false)
		for teamID, userID := range map[string]string{mine: f.inviter, theirs: f.member} {
			require.NoError(t, NewTeamMemberRepository(integrationDB).Create(ctx, &models.TeamMember{
				TeamID: teamID, UserID: userID, Role: models.TeamMemberRoleMember, CreatedAt: now, UpdatedAt: now,
			}))
		}
		teams := NewTeamRepository(integrationDB)
		errs := make([]error, 3)
		var wg sync.WaitGroup
		wg.Go(func() { errs[0] = teams.TransferOwnership(ctx, theirs, f.inviter, f.member) })
		wg.Go(func() { errs[1] = teams.TransferOwnership(ctx, mine, f.member, f.inviter) })
		wg.Go(func() { _, errs[2] = f.orgs.RemoveMember(ctx, f.removal(f.inviter), allowRemoval) })
		wg.Wait()
		require.NoError(t, errs[2])
		for _, err := range errs[:2] {
			var pqErr *pq.Error
			require.False(t, errors.As(err, &pqErr), "%v", err)
		}
		assert.Zero(t, f.count(t, `SELECT count(*) FROM teams WHERE owner_id = $1 AND NOT is_personal`, f.member))
		assert.Equal(t, 2, f.count(t,
			`SELECT count(*) FROM teams t JOIN team_members tm ON tm.team_id = t.id AND tm.user_id = t.owner_id
			 WHERE t.owner_id = $1 AND tm.role = 'owner'`, f.inviter))
	}
}

// Nobody else can end a link the member made, so their links to prompts of
// shared teams end with them. Their workspace's come back with it.
func TestIntegrationOrganizationRemoval_EndsPromptLinksToSharedTeams(t *testing.T) {
	f := newRemovalFixture(t)
	shared := f.teamOf(t, f.member, "shared", false)
	project := insertTestProject(t, f.member, shared)
	prompt := insertTestPrompt(t, f.member, shared, project, "p", "body", "published")
	otherPrompt := insertTestPrompt(t, f.inviter, shared, project, "q", "body", "published")
	link := func(promptID, createdBy string) string {
		t.Helper()
		id := uuid.NewString()
		f.exec(t, `INSERT INTO prompt_shares (id, prompt_id, share_token, share_type, created_by)
			VALUES ($1, $2, $3, 'public', $4)`, id, promptID, id, createdBy)
		return id
	}
	mine, others, private := link(prompt, f.member), link(otherPrompt, f.inviter), link(f.workspacePromptID, f.member)

	f.remove(t)

	for id, want := range map[string]int{mine: 0, others: 1, private: 1} {
		assert.Equal(t, want, f.count(t, `SELECT count(*) FROM prompt_shares WHERE id = $1`, id))
	}
}

// Deleting a team cascades to its members and prompt links in an order of its
// own, so a removal must hold the team before it touches either.
func TestIntegrationOrganizationRemoval_LocksEveryTeamOfTheMember(t *testing.T) {
	f := newRemovalFixture(t)
	ctx, now := context.Background(), time.Now()
	joined := f.team(t, "joined", false)
	require.NoError(t, NewTeamMemberRepository(integrationDB).Create(ctx, &models.TeamMember{
		TeamID: joined, UserID: f.member, Role: models.TeamMemberRoleMember, CreatedAt: now, UpdatedAt: now,
	}))
	unrelated := f.team(t, "unrelated", false)

	_, err := f.orgs.RemoveMember(ctx, f.removal(f.inviter), func(map[string]models.OrganizationRole, int) error {
		free := func(teamID string) int {
			return f.count(t, `SELECT count(*) FROM (
				SELECT id FROM teams WHERE id = $1 FOR UPDATE SKIP LOCKED) unlocked`, teamID)
		}
		assert.Zero(t, free(joined))
		assert.Zero(t, free(f.workspace))
		assert.Equal(t, 1, free(unrelated))
		return nil
	})
	require.NoError(t, err)
}

// Deleting a team clears it as its members' default team, so it needs the
// membership row a removal has locked.
func TestIntegrationOrganizationRemoval_ConcurrentDefaultTeamDeletion(t *testing.T) {
	ctx := context.Background()
	for range 10 {
		f := newRemovalFixture(t)
		team, now := f.team(t, "shared", false), time.Now()
		require.NoError(t, NewTeamMemberRepository(integrationDB).Create(ctx, &models.TeamMember{
			TeamID: team, UserID: f.member, Role: models.TeamMemberRoleMember, CreatedAt: now, UpdatedAt: now,
		}))
		require.NoError(t, NewUserRepository(integrationDB).UpdateDefaultTeamID(ctx, f.member, team))
		require.NoError(t, f.whileRemoving(t, func() error {
			return NewTeamRepository(integrationDB).Delete(ctx, f.inviter, team)
		}))
	}
}

func TestIntegrationAdminDeleteUser_OnlyOrganizationOwner(t *testing.T) {
	f := newRemovalFixture(t)
	ctx := context.Background()
	admin := NewAdminRepository(integrationDB)

	_, _, err := admin.DeleteUserIfUnblocked(ctx, f.inviter, nil)
	require.ErrorIs(t, err, repositories.ErrOnlyOrganizationOwner)
	assert.Equal(t, 1, f.count(t, `SELECT count(*) FROM users WHERE id = $1`, f.inviter))

	gone := createOrgTestUser(t, "gone").ID
	setOrgRole(t, gone, models.OrganizationRoleOwner)
	f.exec(t, `UPDATE organization_members SET removed_at = now() WHERE user_id = $1`, gone)
	_, _, err = admin.DeleteUserIfUnblocked(ctx, f.inviter, nil)
	require.ErrorIs(t, err, repositories.ErrOnlyOrganizationOwner, "a removed owner does not count")

	setOrgRole(t, f.member, models.OrganizationRoleOwner)
	_, found, err := admin.DeleteUserIfUnblocked(ctx, f.inviter, nil)
	require.NoError(t, err)
	assert.True(t, found)
}

// Deleting one of two owners while the other is demoted keeps an owner,
// whichever gets there first.
func TestIntegrationAdminDeleteUser_ConcurrentDemotion(t *testing.T) {
	ctx := context.Background()
	errLast := errors.New("last owner")
	for range 10 {
		f := newRemovalFixture(t)
		setOrgRole(t, f.member, models.OrganizationRoleOwner)
		var wg sync.WaitGroup
		wg.Go(func() { _, _, _ = NewAdminRepository(integrationDB).DeleteUserIfUnblocked(ctx, f.inviter, nil) })
		wg.Go(func() {
			_, _ = f.orgs.UpdateMemberRoles(ctx, f.orgID, []string{f.member},
				func(_ map[string]models.OrganizationRole, owners int) (map[string]models.OrganizationRole, error) {
					if owners <= 1 {
						return nil, errLast
					}
					return map[string]models.OrganizationRole{f.member: models.OrganizationRoleMember}, nil
				})
		})
		wg.Wait()
		require.Positive(t, f.count(t, `SELECT count(*) FROM organization_members WHERE role = 'owner' AND removed_at IS NULL`))
	}
}

// A refresh that has read its grant and stores the next one while the member is
// being removed must not leave them a grant.
func TestIntegrationOrganizationRemoval_NoOAuthGrantSlipsIn(t *testing.T) {
	f := newRemovalFixture(t)
	secondOrganization(t, f.member)
	ctx := context.Background()
	grant := func(signature string) *models.OAuthRequest {
		return &models.OAuthRequest{
			Signature: signature, RequestID: "r", ClientID: "c", Subject: f.member, OrganizationID: f.orgID,
			RequestedAt: time.Now(), FormData: []byte(`{}`), SessionData: []byte(`{}`), Active: true,
		}
	}
	refresh := NewOAuthRefreshTokenRepository(integrationDB)
	require.NoError(t, refresh.Create(ctx, grant("before-"+f.member)))

	// Hold the removal open after its deletes, and store a grant meanwhile.
	tx, err := integrationDB.BeginTx(ctx, nil)
	require.NoError(t, err)
	defer func() { _ = tx.Rollback() }()
	_, err = tx.ExecContext(ctx, `UPDATE organization_members SET removed_at = now(), purge_after = now()
		WHERE organization_id = $1 AND user_id = $2`, f.orgID, f.member)
	require.NoError(t, err)
	_, err = tx.ExecContext(ctx, `DELETE FROM oauth_refresh_tokens WHERE subject = $1`, f.member)
	require.NoError(t, err)
	stored := make(chan error, 1)
	go func() { stored <- refresh.Create(ctx, grant("during-"+f.member)) }()
	select {
	case err = <-stored:
		t.Fatalf("the grant did not wait for the removal: %v", err)
	case <-time.After(300 * time.Millisecond):
	}
	require.NoError(t, tx.Commit())

	require.ErrorIs(t, <-stored, repositories.ErrOrganizationMemberNotFound)
	assert.Zero(t, f.count(t, `SELECT count(*) FROM oauth_refresh_tokens WHERE subject = $1`, f.member))
}

// teamDeletedEvent is the audit event of a deleted team as the recorder
// prepares it.
func (f *removalFixture) teamDeletedEvent() *models.AuditEvent {
	return &models.AuditEvent{
		ActorType: models.AuditActorUser, ActorUserID: &f.inviter, Operation: models.AuditOpTeamDeleted,
		Source: models.AuditSourceWeb, Outcome: models.AuditOutcomeSuccess,
	}
}

// auditIn records op as done in the team and returns the event's id.
func (f *removalFixture) auditIn(t *testing.T, teamID string, op models.AuditOperation) string {
	t.Helper()
	return insertAudit(t, NewAuditEventRepository(integrationDB), &models.AuditEvent{
		ActorType: models.AuditActorUser, OrganizationID: &f.orgID, TeamID: &teamID,
		Operation: op, Source: models.AuditSourceWeb, Outcome: models.AuditOutcomeSuccess,
	})
}

// A user's deletion records the end of each shared team it takes along, which
// also keeps the team's history in the organization's log. The private
// workspace leaves nothing there (#1876).
func TestIntegrationAdminDeleteUser_RecordsTheDeletedTeams(t *testing.T) {
	f := newRemovalFixture(t)
	resetAuditEvents(t)
	ctx := context.Background()
	alpha, beta := f.teamOf(t, f.member, "alpha", false), f.teamOf(t, f.member, "beta", false)
	created := f.auditIn(t, alpha, models.AuditOpTeamCreated)
	history := f.auditIn(t, alpha, models.AuditOpPromptCreate)
	f.auditIn(t, f.workspace, models.AuditOpPromptCreate)

	_, found, err := NewAdminRepository(integrationDB).DeleteUserIfUnblocked(ctx, f.member, f.teamDeletedEvent())
	require.NoError(t, err)
	require.True(t, found)
	f.exec(t, `DELETE FROM audit_events WHERE id = $1`, created) // as retention does

	log, _, err := NewAuditEventRepository(integrationDB).List(ctx, models.AuditEventFilter{OrganizationID: &f.orgID})
	require.NoError(t, err)
	require.Len(t, log, 3)
	assert.Equal(t, history, log[2].ID, "what happened in the team stays")
	for i, want := range []struct{ id, name string }{{beta, "beta"}, {alpha, "alpha"}} { // newest first
		assert.Equal(t, models.AuditOpTeamDeleted, log[i].Operation)
		assert.Equal(t, want.id, *log[i].TeamID)
		assert.Equal(t, want.id, *log[i].ResourceID)
		assert.Equal(t, want.name, *log[i].TeamName)
		assert.Equal(t, want.name, *log[i].ResourceName)
		assert.Equal(t, f.inviter, *log[i].ActorUserID)
	}
	assert.Zero(t, f.count(t, `SELECT count(*) FROM audit_events WHERE team_id = $1 AND operation = 'team.deleted'`,
		f.workspace))
}

// The user stays when an event cannot be stored, and no event stays when the
// user does.
func TestIntegrationAdminDeleteUser_EventsAndDeletionGoTogether(t *testing.T) {
	invalid := func(f *removalFixture) *models.AuditEvent {
		event := f.teamDeletedEvent()
		event.Outcome = "unknown" // violates a CHECK
		return event
	}
	tests := map[string]struct {
		event   func(*removalFixture) *models.AuditEvent
		prepare func(*testing.T, *removalFixture)
		refused bool
	}{
		"the event is refused": {event: invalid},
		"there is no event":    {event: func(*removalFixture) *models.AuditEvent { return nil }},
		"the commit fails": {
			event: (*removalFixture).teamDeletedEvent,
			prepare: func(t *testing.T, f *removalFixture) {
				f.exec(t, `CREATE FUNCTION refuse_commit() RETURNS trigger LANGUAGE plpgsql AS
					$$ BEGIN RAISE EXCEPTION 'refused at commit'; END $$`)
				t.Cleanup(func() { f.exec(t, `DROP FUNCTION refuse_commit() CASCADE`) })
				f.exec(t, `CREATE CONSTRAINT TRIGGER refuse_commit AFTER DELETE ON users
					DEFERRABLE INITIALLY DEFERRED FOR EACH ROW EXECUTE FUNCTION refuse_commit()`)
			},
		},
		"the deletion is blocked": {
			event: (*removalFixture).teamDeletedEvent,
			prepare: func(t *testing.T, f *removalFixture) {
				busy := f.teamOf(t, f.member, "busy", false)
				insertLockTeamMember(t, busy, f.inviter, models.TeamMemberRoleMember)
			},
			refused: true,
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			f := newRemovalFixture(t)
			resetAuditEvents(t)
			f.teamOf(t, f.member, "alpha", false)
			if tt.prepare != nil {
				tt.prepare(t, f)
			}

			blockers, _, err := NewAdminRepository(integrationDB).
				DeleteUserIfUnblocked(context.Background(), f.member, tt.event(f))

			if tt.refused {
				require.NoError(t, err)
				assert.NotEmpty(t, blockers)
			} else {
				require.Error(t, err)
			}
			assert.Equal(t, 1, f.count(t, `SELECT count(*) FROM users WHERE id = $1`, f.member))
			assert.Zero(t, f.count(t, `SELECT count(*) FROM audit_events`))
		})
	}
}
