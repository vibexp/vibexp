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

func createOrgTestUser(t *testing.T, name string) *models.User {
	t.Helper()
	now := time.Now()
	user := &models.User{Email: name + "@example.com", Name: name, CreatedAt: now, UpdatedAt: now}
	require.NoError(t, NewUserRepository(integrationDB).Create(context.Background(), user))
	return user
}

func TestIntegrationOrganization_UserCreationJoinsTheDefaultOrganization(t *testing.T) {
	resetIntegrationTables(t)
	ctx := context.Background()
	orgs := NewOrganizationRepository(integrationDB)
	org, err := orgs.GetDefault(ctx)
	require.NoError(t, err)

	plain := createOrgTestUser(t, "plain")
	now := time.Now()
	withPassword := &models.User{Email: "password@example.com", Name: "P", CreatedAt: now, UpdatedAt: now}
	require.NoError(t, NewUserRepository(integrationDB).CreateWithCredential(ctx, withPassword, "hash"))

	for _, user := range []*models.User{plain, withPassword} {
		member, err := orgs.GetMember(ctx, org.ID, user.ID)
		require.NoError(t, err)
		assert.Equal(t, models.OrganizationRoleMember, member.Role)
		assert.Nil(t, member.DefaultTeamID)

		list, err := orgs.ListForUser(ctx, user.ID)
		require.NoError(t, err)
		require.Len(t, list, 1)
		assert.Equal(t, *org, list[0].Organization)
		assert.Equal(t, models.OrganizationRoleMember, list[0].Role)
	}
	members, err := orgs.ListMembers(ctx, org.ID)
	require.NoError(t, err)
	assert.Len(t, members, 2)

	got, err := orgs.GetByID(ctx, org.ID)
	require.NoError(t, err)
	assert.Equal(t, org, got)
	_, err = orgs.GetByID(ctx, uuid.New().String())
	assert.ErrorIs(t, err, repositories.ErrOrganizationNotFound)
	_, err = orgs.GetMember(ctx, org.ID, uuid.New().String())
	assert.ErrorIs(t, err, repositories.ErrOrganizationMemberNotFound)
	none, err := orgs.ListForUser(ctx, uuid.New().String())
	require.NoError(t, err)
	assert.Equal(t, []models.UserOrganization{}, none)
}

func TestIntegrationOrganization_TeamCreationWritesOwnerAndDefaultTeam(t *testing.T) {
	resetIntegrationTables(t)
	ctx := context.Background()
	orgs, teams := NewOrganizationRepository(integrationDB), NewTeamRepository(integrationDB)
	org, err := orgs.GetDefault(ctx)
	require.NoError(t, err)
	user := createOrgTestUser(t, "owner")

	now := time.Now()
	team := &models.Team{
		OrganizationID: org.ID, OwnerID: user.ID, Name: "T", Slug: "t", CreatedAt: now, UpdatedAt: now,
	}
	require.NoError(t, teams.Create(ctx, team))
	owner, err := NewTeamMemberRepository(integrationDB).GetByTeamAndUser(ctx, team.ID, user.ID)
	require.NoError(t, err)
	assert.Equal(t, models.TeamMemberRoleOwner, owner.Role)
	assert.Equal(t, org.ID, owner.OrganizationID)

	require.NoError(t, NewUserRepository(integrationDB).UpdateDefaultTeamID(ctx, user.ID, team.ID))
	member, err := orgs.GetMember(ctx, org.ID, user.ID)
	require.NoError(t, err)
	require.NotNil(t, member.DefaultTeamID)
	assert.Equal(t, team.ID, *member.DefaultTeamID)
}

func TestIntegrationOrganization_OutsiderCannotJoinOrOwnATeam(t *testing.T) {
	resetIntegrationTables(t)
	ctx := context.Background()
	org, err := NewOrganizationRepository(integrationDB).GetDefault(ctx)
	require.NoError(t, err)
	owner, outsider := createOrgTestUser(t, "owner"), createOrgTestUser(t, "outsider")
	teams := NewTeamRepository(integrationDB)
	now := time.Now()
	newTeam := func(ownerID, slug string) *models.Team {
		return &models.Team{
			OrganizationID: org.ID, OwnerID: ownerID, Name: slug, Slug: slug, CreatedAt: now, UpdatedAt: now,
		}
	}
	team := newTeam(owner.ID, "t")
	require.NoError(t, teams.Create(ctx, team))
	_, err = integrationDB.ExecContext(ctx, "DELETE FROM organization_members WHERE user_id = $1", outsider.ID)
	require.NoError(t, err)

	members := NewTeamMemberRepository(integrationDB)
	join := &models.TeamMember{
		TeamID: team.ID, UserID: outsider.ID, Role: models.TeamMemberRoleMember, CreatedAt: now, UpdatedAt: now,
	}
	assert.ErrorIs(t, members.Create(ctx, join), repositories.ErrOrganizationMemberNotFound)
	assert.ErrorIs(t, teams.Create(ctx, newTeam(outsider.ID, "x")), repositories.ErrOrganizationMemberNotFound)
	assert.Equal(t, 0, countRows(t, integrationDB.DB, "SELECT count(*) FROM teams WHERE slug = 'x'"),
		"the team is rolled back with its owner row")
	assert.Error(t, teams.Create(ctx, &models.Team{OwnerID: owner.ID, Name: "n", Slug: "n"}))

	// A removed membership does not count either.
	_, err = integrationDB.ExecContext(ctx,
		"INSERT INTO organization_members (organization_id, user_id, removed_at) VALUES ($1, $2, now())", org.ID, outsider.ID)
	require.NoError(t, err)
	assert.ErrorIs(t, members.Create(ctx, join), repositories.ErrOrganizationMemberNotFound)
	assert.ErrorIs(t, teams.Create(ctx, newTeam(outsider.ID, "y")), repositories.ErrOrganizationMemberNotFound)
}

// Accepting an invitation puts the user into the team's organization first,
// restoring a removed membership, and leaves an existing role alone.
func TestIntegrationOrganization_AcceptingAnInvitationJoinsTheOrganization(t *testing.T) {
	for _, tc := range []struct {
		name, prepare string
		wantRole      models.OrganizationRole
	}{
		{"not a member", "DELETE FROM organization_members WHERE user_id = $1", models.OrganizationRoleMember},
		{
			"removed member",
			"UPDATE organization_members SET role = 'admin', removed_at = now(), purge_after = now() WHERE user_id = $1",
			models.OrganizationRoleMember,
		},
		{"existing admin", "UPDATE organization_members SET role = 'admin' WHERE user_id = $1", models.OrganizationRoleAdmin},
	} {
		t.Run(tc.name, func(t *testing.T) {
			resetIntegrationTables(t)
			ctx := context.Background()
			orgs := NewOrganizationRepository(integrationDB)
			org, err := orgs.GetDefault(ctx)
			require.NoError(t, err)
			owner, invitee := createOrgTestUser(t, "owner"), createOrgTestUser(t, "invitee")
			now := time.Now()
			team := &models.Team{
				OrganizationID: org.ID, OwnerID: owner.ID, Name: "T", Slug: "t", CreatedAt: now, UpdatedAt: now,
			}
			require.NoError(t, NewTeamRepository(integrationDB).Create(ctx, team))
			_, err = integrationDB.ExecContext(ctx, tc.prepare, invitee.ID)
			require.NoError(t, err)
			var invitationID string
			require.NoError(t, integrationDB.QueryRowContext(ctx, `
				INSERT INTO team_invitations (team_id, inviter_id, invitee_email, role, token, status, expires_at)
				VALUES ($1, $2, 'invitee@example.com', 'member', $3, 'pending', now() + interval '1 day') RETURNING id`,
				team.ID, owner.ID, uuid.New().String()).Scan(&invitationID))

			member := &models.TeamMember{
				TeamID: team.ID, UserID: invitee.ID, Role: models.TeamMemberRoleMember, CreatedAt: now, UpdatedAt: now,
			}
			require.NoError(t, NewTeamInvitationRepository(integrationDB).Accept(ctx, invitationID, member))

			assert.Equal(t, org.ID, member.OrganizationID)
			joined, err := orgs.GetMember(ctx, org.ID, invitee.ID)
			require.NoError(t, err)
			assert.Equal(t, tc.wantRole, joined.Role)
			assert.Nil(t, joined.PurgeAfter)
		})
	}
}

// orgRole reads a user's role in the default organization.
func orgRole(t *testing.T, userID string) models.OrganizationRole {
	t.Helper()
	var role models.OrganizationRole
	require.NoError(t, integrationDB.QueryRowContext(context.Background(),
		"SELECT role FROM organization_members WHERE user_id = $1", userID).Scan(&role))
	return role
}

func TestIntegrationOrganization_AssignOwnersOnce(t *testing.T) {
	resetIntegrationTables(t)
	ctx := context.Background()
	orgs := NewOrganizationRepository(integrationDB)
	org, err := orgs.GetDefault(ctx)
	require.NoError(t, err)
	first, second := createOrgTestUser(t, "first"), createOrgTestUser(t, "second")
	bystander, removed := createOrgTestUser(t, "bystander"), createOrgTestUser(t, "removed")
	_, err = integrationDB.ExecContext(ctx,
		"UPDATE organization_members SET removed_at = now() WHERE user_id = $1", removed.ID)
	require.NoError(t, err)

	// Several servers booting at once: every member is reported exactly once.
	ids := []string{first.ID, second.ID, removed.ID}
	results := make(chan []models.OrganizationRoleChange, 4)
	errs := make(chan error, 4)
	for range 4 {
		go func() {
			changes, assignErr := orgs.AssignOwnersOnce(ctx, org.ID, ids)
			results <- changes
			errs <- assignErr
		}()
	}
	var all []models.OrganizationRoleChange
	for range 4 {
		all = append(all, <-results...)
		require.NoError(t, <-errs)
	}
	assert.ElementsMatch(t, []models.OrganizationRoleChange{
		{OrganizationID: org.ID, UserID: first.ID, Email: first.Email, OldRole: "member", NewRole: "owner"},
		{OrganizationID: org.ID, UserID: second.ID, Email: second.Email, OldRole: "member", NewRole: "owner"},
	}, all)
	assert.Equal(t, models.OrganizationRoleMember, orgRole(t, bystander.ID))
	assert.Equal(t, models.OrganizationRoleMember, orgRole(t, removed.ID))

	// A demoted owner stays demoted.
	_, err = integrationDB.ExecContext(ctx,
		"UPDATE organization_members SET role = 'member' WHERE user_id = $1", first.ID)
	require.NoError(t, err)
	changes, err := orgs.AssignOwnersOnce(ctx, org.ID, ids)
	require.NoError(t, err)
	assert.Empty(t, changes)
	assert.Equal(t, models.OrganizationRoleMember, orgRole(t, first.ID))
}

func TestIntegrationOrganization_PromoteMemberToAdmin(t *testing.T) {
	resetIntegrationTables(t)
	ctx := context.Background()
	orgs := NewOrganizationRepository(integrationDB)
	org, err := orgs.GetDefault(ctx)
	require.NoError(t, err)
	count, err := orgs.Count(ctx)
	require.NoError(t, err)
	assert.Equal(t, 1, count)

	user := createOrgTestUser(t, "user")
	for _, tc := range []struct{ before, after models.OrganizationRole }{
		{models.OrganizationRoleMember, models.OrganizationRoleAdmin},
		{models.OrganizationRoleAdmin, models.OrganizationRoleAdmin},
		{models.OrganizationRoleOwner, models.OrganizationRoleOwner},
	} {
		_, err = integrationDB.ExecContext(ctx,
			"UPDATE organization_members SET role = $2 WHERE user_id = $1", user.ID, tc.before)
		require.NoError(t, err)
		change, promoteErr := orgs.PromoteMemberToAdmin(ctx, org.ID, user.ID)
		require.NoError(t, promoteErr)
		assert.Equal(t, &models.OrganizationRoleChange{
			OrganizationID: org.ID, UserID: user.ID, Email: user.Email, OldRole: tc.before, NewRole: tc.after,
		}, change)
		assert.Equal(t, tc.after, orgRole(t, user.ID))
	}

	_, err = integrationDB.ExecContext(ctx,
		"UPDATE organization_members SET removed_at = now() WHERE user_id = $1", user.ID)
	require.NoError(t, err)
	_, err = orgs.PromoteMemberToAdmin(ctx, org.ID, user.ID)
	assert.ErrorIs(t, err, repositories.ErrOrganizationMemberNotFound)
}
