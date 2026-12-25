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

	_, err = f.orgInvitations.Accept(ctx, invitee.ID, token)
	require.NoError(t, err)
	member, err := f.members.GetByTeamAndUser(ctx, f.team.ID, invitee.ID)
	require.NoError(t, err)
	assert.Equal(t, models.TeamMemberRoleAdmin, member.Role)
	orgMember, err := f.orgs.GetMember(ctx, f.org.ID, invitee.ID)
	require.NoError(t, err)
	assert.Equal(t, models.OrganizationRoleMember, orgMember.Role)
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
