//go:build integration

package postgres

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/vibexp/vibexp/internal/models"
	"github.com/vibexp/vibexp/internal/repositories"
)

// testWorkspace drafts the private workspace an acceptance gives someone back
// whose own was transferred.
var testWorkspace = models.Team{Name: "Private Workspace", Slug: models.PersonalTeamSlug, Description: "fresh"}

// team creates a team of the organization owned by the inviter.
func (f *orgInvitationFixture) team(t *testing.T, name string, personal bool) string {
	t.Helper()
	now := time.Now()
	team := &models.Team{
		OrganizationID: f.orgID, OwnerID: f.inviter, Name: name, Slug: name, IsPersonal: personal,
		CreatedAt: now, UpdatedAt: now,
	}
	require.NoError(t, NewTeamRepository(integrationDB).Create(context.Background(), team))
	return team.ID
}

// offer stores an invitation with the role and a member place in each team.
func (f *orgInvitationFixture) offer(
	t *testing.T, role models.OrganizationRole, teamIDs ...string,
) *models.OrganizationInvitation {
	t.Helper()
	inv := f.invitation(uuid.NewString() + "@example.com")
	inv.Role = role
	for _, id := range teamIDs {
		inv.TeamAssignments = append(inv.TeamAssignments,
			models.OrganizationTeamAssignment{TeamID: id, Role: models.TeamMemberRoleMember})
	}
	return f.create(t, inv)[0]
}

func (f *orgInvitationFixture) role(t *testing.T, userID string) models.OrganizationRole {
	t.Helper()
	member, err := NewOrganizationRepository(integrationDB).GetMember(context.Background(), f.orgID, userID)
	require.NoError(t, err)
	return member.Role
}

func (f *orgInvitationFixture) exec(t *testing.T, query string, args ...any) {
	t.Helper()
	_, err := integrationDB.ExecContext(context.Background(), query, args...)
	require.NoError(t, err)
}

func TestIntegrationOrganizationInvitationAccept_JoinsOrganizationAndTeams(t *testing.T) {
	f := newOrgInvitationFixture(t)
	ctx := context.Background()
	first, second := f.team(t, "first", false), f.team(t, "second", false)
	user := createOrgTestUser(t, "joiner").ID
	f.exec(t, `DELETE FROM organization_members WHERE user_id = $1`, user)
	inv := f.offer(t, models.OrganizationRoleAdmin, first, second)

	got, err := f.repo.Accept(ctx, inv, user, testWorkspace)

	require.NoError(t, err)
	assert.Equal(t, []models.OrganizationInvitationTeam{{ID: first, Name: "first"}, {ID: second, Name: "second"}}, got.Teams)
	assert.Nil(t, got.RoleChange, "a new member has no earlier role")
	assert.Equal(t, models.OrganizationRoleAdmin, f.role(t, user))
	for _, id := range []string{first, second} {
		member, err := NewTeamMemberRepository(integrationDB).GetByTeamAndUser(ctx, id, user)
		require.NoError(t, err)
		assert.Equal(t, models.TeamMemberRoleMember, member.Role)
	}

	_, err = f.repo.Accept(ctx, inv, user, testWorkspace)
	require.ErrorIs(t, err, repositories.ErrOrganizationInvitationNotPending, "a link works once")
	require.ErrorIs(t, f.repo.Reject(ctx, inv.ID), repositories.ErrOrganizationInvitationNotPending)
}

func TestIntegrationOrganizationInvitationAccept_ExistingMembership(t *testing.T) {
	for name, tc := range map[string]struct {
		current, offered, want models.OrganizationRole
		raised                 bool
	}{
		"a member is raised to admin": {models.OrganizationRoleMember, models.OrganizationRoleAdmin, models.OrganizationRoleAdmin, true},
		"a member stays a member":     {models.OrganizationRoleMember, models.OrganizationRoleMember, models.OrganizationRoleMember, false},
		"an admin is not lowered":     {models.OrganizationRoleAdmin, models.OrganizationRoleMember, models.OrganizationRoleAdmin, false},
		"an owner is not lowered":     {models.OrganizationRoleOwner, models.OrganizationRoleAdmin, models.OrganizationRoleOwner, false},
	} {
		t.Run(name, func(t *testing.T) {
			f := newOrgInvitationFixture(t)
			user := createOrgTestUser(t, "existing").ID
			f.exec(t, `UPDATE organization_members SET role = $2 WHERE user_id = $1`, user, tc.current)

			got, err := f.repo.Accept(context.Background(), f.offer(t, tc.offered), user, testWorkspace)

			require.NoError(t, err)
			assert.Equal(t, tc.want, f.role(t, user))
			assert.Equal(t, tc.raised, got.RoleChange != nil)
			assert.Empty(t, got.Teams)
		})
	}

	t.Run("a removed member is restored with the invited role", func(t *testing.T) {
		f := newOrgInvitationFixture(t)
		user := createOrgTestUser(t, "removed").ID
		f.exec(t, `UPDATE organization_members SET role = 'admin', removed_at = now(), purge_after = now()
			WHERE user_id = $1`, user)

		_, err := f.repo.Accept(context.Background(), f.offer(t, models.OrganizationRoleMember), user, testWorkspace)

		require.NoError(t, err)
		assert.Equal(t, models.OrganizationRoleMember, f.role(t, user), "the earlier admin role does not come back")
		var purge *time.Time
		require.NoError(t, integrationDB.QueryRowContext(context.Background(),
			`SELECT purge_after FROM organization_members WHERE user_id = $1`, user).Scan(&purge))
		assert.Nil(t, purge)
	})
}

func TestIntegrationOrganizationInvitationAccept_SkipsUnusableTeams(t *testing.T) {
	f := newOrgInvitationFixture(t)
	ctx := context.Background()
	kept, deleted, private := f.team(t, "kept", false), f.team(t, "deleted", false), f.team(t, "private", true)
	user := createOrgTestUser(t, "joiner").ID
	inv := f.offer(t, models.OrganizationRoleMember, deleted, private, kept)
	f.exec(t, `DELETE FROM teams WHERE id = $1`, deleted)
	f.exec(t, `INSERT INTO team_members (team_id, organization_id, user_id, role) VALUES ($1, $2, $3, 'admin')`,
		kept, f.orgID, user)

	got, err := f.repo.Accept(ctx, inv, user, testWorkspace)

	require.NoError(t, err)
	assert.Equal(t, []models.OrganizationInvitationTeam{{ID: kept, Name: "kept"}}, got.Teams)
	member, err := NewTeamMemberRepository(integrationDB).GetByTeamAndUser(ctx, kept, user)
	require.NoError(t, err)
	assert.Equal(t, models.TeamMemberRoleAdmin, member.Role, "an existing team role is kept")
}

// The last team insert fails, after the invitation, the membership and the
// first team were written: none of them may remain.
func TestIntegrationOrganizationInvitationAccept_FailureLeavesNothing(t *testing.T) {
	f := newOrgInvitationFixture(t)
	ctx := context.Background()
	first, second := f.team(t, "first", false), f.team(t, "second", false)
	user := createOrgTestUser(t, "joiner").ID
	f.exec(t, `DELETE FROM organization_members WHERE user_id = $1`, user)
	inv := f.offer(t, models.OrganizationRoleMember, first, second)
	broken := *inv
	broken.TeamAssignments = []models.OrganizationTeamAssignment{
		{TeamID: first, Role: models.TeamMemberRoleMember}, {TeamID: second, Role: "not-a-role"},
	}

	_, err := f.repo.Accept(ctx, &broken, user, testWorkspace)

	require.Error(t, err)
	_, err = NewOrganizationRepository(integrationDB).GetMember(ctx, f.orgID, user)
	require.ErrorIs(t, err, repositories.ErrOrganizationMemberNotFound)
	_, err = NewTeamMemberRepository(integrationDB).GetByTeamAndUser(ctx, first, user)
	require.Error(t, err)
	_, err = f.repo.GetUsableByToken(ctx, inv.Token)
	require.NoError(t, err, "the invitation can still be accepted")
}

func TestIntegrationOrganizationInvitationAccept_ConcurrentAcceptsJoinOnce(t *testing.T) {
	f := newOrgInvitationFixture(t)
	user := createOrgTestUser(t, "joiner").ID
	inv := f.offer(t, models.OrganizationRoleAdmin, f.team(t, "team", false))
	errs := make([]error, 5)
	var wg sync.WaitGroup
	for i := range errs {
		wg.Go(func() { _, errs[i] = f.repo.Accept(context.Background(), inv, user, testWorkspace) })
	}
	wg.Wait()

	accepted := 0
	for _, err := range errs {
		if err == nil {
			accepted++
			continue
		}
		require.ErrorIs(t, err, repositories.ErrOrganizationInvitationNotPending)
	}
	assert.Equal(t, 1, accepted)
}

func TestIntegrationOrganizationInvitation_UsableLookups(t *testing.T) {
	f := newOrgInvitationFixture(t)
	ctx := context.Background()
	email := "person@example.com"
	usable := f.create(t, f.invitation(email))[0]

	got, err := f.repo.GetUsableByToken(ctx, usable.Token)
	require.NoError(t, err)
	assert.Equal(t, usable.ID, got.ID)
	list, err := f.repo.ListUsableByEmail(ctx, " Person@Example.com ")
	require.NoError(t, err)
	require.Len(t, list, 1)

	unusable := map[string]func(){
		"expired":  func() { f.exec(t, `UPDATE organization_invitations SET expires_at = now() WHERE id = $1`, usable.ID) },
		"rejected": func() { require.NoError(t, f.repo.Reject(ctx, usable.ID)) },
		"revoked": func() {
			_, err := f.repo.Revoke(ctx, f.orgID, usable.ID)
			require.NoError(t, err)
		},
	}
	for name, end := range unusable {
		t.Run(name, func(t *testing.T) {
			f.exec(t, `UPDATE organization_invitations SET status = 'pending', expires_at = now() + interval '1 hour'
				WHERE id = $1`, usable.ID)
			end()
			_, err := f.repo.GetUsableByToken(ctx, usable.Token)
			require.ErrorIs(t, err, repositories.ErrOrganizationInvitationNotFound)
			list, err := f.repo.ListUsableByEmail(ctx, email)
			require.NoError(t, err)
			assert.Empty(t, list)
			_, err = f.repo.Accept(ctx, usable, f.inviter, testWorkspace)
			require.ErrorIs(t, err, repositories.ErrOrganizationInvitationNotPending)
		})
	}
	_, err = f.repo.GetUsableByToken(ctx, "unknown")
	require.ErrorIs(t, err, repositories.ErrOrganizationInvitationNotFound)
}
