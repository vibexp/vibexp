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

// The deprecated team invitation endpoints write organization invitations
// (#1742): sending, sending again and accepting leave team_invitations alone.
func TestIntegrationTeamInvitations_WriteNoTeamInvitationRows(t *testing.T) {
	f := newManagedTeamFixture(t)
	ctx := context.Background()
	invitee := createOrgTestUser(t, "invitee")
	teamRows := func() int { return countRows(t, integrationDB.DB, "SELECT count(*) FROM team_invitations") }
	before := teamRows()

	sent, err := f.invitations.InviteMembers(ctx, f.owner.ID, f.team.ID, []string{invitee.Email}, models.TeamMemberRoleAdmin)
	require.NoError(t, err)
	require.Len(t, sent, 1)
	again, err := f.invitations.InviteMembers(ctx, f.owner.ID, f.team.ID, []string{invitee.Email}, models.TeamMemberRoleAdmin)
	require.NoError(t, err)
	assert.Empty(t, again, "a pending invitation to the team is not repeated")

	listed, err := f.invitations.GetTeamInvitations(ctx, f.owner.ID, f.team.ID)
	require.NoError(t, err)
	require.Len(t, listed, 1)
	assert.Equal(t, sent[0].ID, listed[0].ID)
	assert.Equal(t, models.TeamMemberRoleAdmin, listed[0].Role)

	_, err = f.orgInvitations.Accept(ctx, invitee.ID, sent[0].Token)
	require.NoError(t, err)
	member, err := f.members.GetByTeamAndUser(ctx, f.team.ID, invitee.ID)
	require.NoError(t, err)
	assert.Equal(t, models.TeamMemberRoleAdmin, member.Role)
	orgMember, err := f.orgs.GetMember(ctx, f.org.ID, invitee.ID)
	require.NoError(t, err)
	assert.Equal(t, models.OrganizationRoleMember, orgMember.Role)

	assert.Equal(t, before, teamRows())
}

// A link sent as a team invitation before the upgrade, converted by migration
// 030, is previewed and accepted through the organization path: the person
// joins the team with the invited role and stays an organization member.
func TestIntegrationTeamInvitations_ConvertedLinkStillWorks(t *testing.T) {
	f := newManagedTeamFixture(t)
	ctx := context.Background()
	invitee := createOrgTestUser(t, "converted")
	id, token := uuid.New().String(), "pre-upgrade-"+uuid.New().String()
	// The row 029_consolidated writes for a pending team invitation.
	_, err := integrationDB.Exec(`INSERT INTO organization_invitations
		(id, organization_id, inviter_id, invitee_email, role, team_assignments, token, status, expires_at)
		VALUES ($1, $2, $3, $4, 'member', jsonb_build_array(jsonb_build_object('team_id', $5::text, 'role', 'admin')),
			$6, 'pending', $7)`,
		id, f.org.ID, f.owner.ID, invitee.Email, f.team.ID, token, time.Now().Add(time.Hour))
	require.NoError(t, err)

	view, err := f.orgInvitations.View(ctx, token)
	require.NoError(t, err)
	assert.Equal(t, id, view.Invitation.ID)
	listed, err := f.invitations.GetTeamInvitations(ctx, f.owner.ID, f.team.ID)
	require.NoError(t, err)
	require.Len(t, listed, 1, "the deprecated list shows converted invitations")
	assert.Equal(t, id, listed[0].ID)

	_, err = f.orgInvitations.Accept(ctx, invitee.ID, token)
	require.NoError(t, err)
	member, err := f.members.GetByTeamAndUser(ctx, f.team.ID, invitee.ID)
	require.NoError(t, err)
	assert.Equal(t, models.TeamMemberRoleAdmin, member.Role)
	orgMember, err := f.orgs.GetMember(ctx, f.org.ID, invitee.ID)
	require.NoError(t, err)
	assert.Equal(t, models.OrganizationRoleMember, orgMember.Role)
}

func TestIntegrationOrganizationInvitation_CreateAndListForTeam(t *testing.T) {
	f := newOrgInvitationFixture(t)
	ctx := context.Background()
	owner := createOrgTestUser(t, "team-owner")
	teams := NewTeamRepository(integrationDB)
	team := &models.Team{OrganizationID: f.orgID, OwnerID: owner.ID, Name: "Acme", Slug: "acme"}
	require.NoError(t, teams.Create(ctx, team))
	other := uuid.New().String()

	assign := func(inv *models.OrganizationInvitation, teamIDs ...string) *models.OrganizationInvitation {
		for _, id := range teamIDs {
			inv.TeamAssignments = append(inv.TeamAssignments,
				models.OrganizationTeamAssignment{TeamID: id, Role: models.TeamMemberRoleMember})
		}
		return inv
	}
	// An invitation of the organization assigning another team does not stop a
	// team invitation of the same address; one assigning this team does.
	f.create(t, assign(f.invitation("elsewhere@example.com"), other))
	f.create(t, assign(f.invitation("both@example.com"), other, team.ID))

	created, err := f.repo.CreateForTeam(ctx, f.orgID, team.ID, []*models.OrganizationInvitation{
		assign(f.invitation("Elsewhere@Example.com"), team.ID),
		assign(f.invitation("both@example.com"), team.ID),
		assign(f.invitation("new@example.com"), team.ID),
		assign(f.invitation("new@example.com"), team.ID),
	})
	require.NoError(t, err)
	require.Len(t, created, 2)
	assert.Equal(t, "elsewhere@example.com", created[0].InviteeEmail)
	assert.Equal(t, "new@example.com", created[1].InviteeEmail)
	assert.NotEmpty(t, created[0].ID)

	listed, err := f.repo.ListPendingForTeam(ctx, f.orgID, team.ID)
	require.NoError(t, err)
	emails := make([]string, 0, len(listed))
	for _, inv := range listed {
		emails = append(emails, inv.InviteeEmail)
	}
	assert.ElementsMatch(t, []string{"both@example.com", "elsewhere@example.com", "new@example.com"}, emails)

	_, err = f.repo.Revoke(ctx, f.orgID, created[1].ID)
	require.NoError(t, err)
	listed, err = f.repo.ListPendingForTeam(ctx, f.orgID, team.ID)
	require.NoError(t, err)
	assert.Len(t, listed, 2, "a revoked invitation is not pending")

	empty, err := f.repo.ListPendingForTeam(ctx, f.orgID, uuid.New().String())
	require.NoError(t, err)
	assert.NotNil(t, empty)
	assert.Empty(t, empty)

	_, err = f.repo.CreateForTeam(ctx, uuid.New().String(), team.ID,
		[]*models.OrganizationInvitation{f.invitation("x@example.com")})
	require.ErrorIs(t, err, repositories.ErrOrganizationNotFound)
}

// A converted link can also be declined through the organization path.
func TestIntegrationTeamInvitations_ConvertedLinkCanBeRejected(t *testing.T) {
	f := newManagedTeamFixture(t)
	ctx := context.Background()
	invitee := createOrgTestUser(t, "decliner")
	id, token := uuid.New().String(), "pre-upgrade-"+uuid.New().String()
	_, err := integrationDB.Exec(`INSERT INTO organization_invitations
		(id, organization_id, inviter_id, invitee_email, role, team_assignments, token, status, expires_at)
		VALUES ($1, $2, $3, $4, 'member', jsonb_build_array(jsonb_build_object('team_id', $5::text, 'role', 'member')),
			$6, 'pending', $7)`,
		id, f.org.ID, f.owner.ID, invitee.Email, f.team.ID, token, time.Now().Add(time.Hour))
	require.NoError(t, err)

	require.NoError(t, f.orgInvitations.Reject(ctx, invitee.ID, token))

	assert.Equal(t, 1, countRows(t, integrationDB.DB,
		"SELECT count(*) FROM organization_invitations WHERE id = $1 AND status = 'rejected'", id))
	_, err = f.members.GetByTeamAndUser(ctx, f.team.ID, invitee.ID)
	require.ErrorIs(t, err, repositories.ErrTeamMemberNotFound)
}
