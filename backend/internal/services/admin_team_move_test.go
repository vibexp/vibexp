package services

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/vibexp/vibexp/internal/models"
)

func moveMember(id string, role models.TeamMemberRole, stays bool) models.TeamMoveMember {
	return models.TeamMoveMember{UserID: id, Role: role, Stays: stays}
}

func TestOwnerOfMovedTeam(t *testing.T) {
	const owner, admin, member = models.TeamMemberRoleOwner, models.TeamMemberRoleAdmin, models.TeamMemberRoleMember
	left := moveMember("ann", owner, false)
	for name, tt := range map[string]struct {
		members   []models.TeamMoveMember
		requested string
		want      string
		wantErr   error
	}{
		"the owner stays":              {members: []models.TeamMoveMember{moveMember("ann", owner, true)}, want: "ann"},
		"the owner stays, named":       {members: []models.TeamMoveMember{moveMember("ann", owner, true)}, requested: "ann", want: "ann"},
		"an owner who stays is kept":   {members: []models.TeamMoveMember{moveMember("ann", owner, true), moveMember("ben", admin, true)}, requested: "ben", wantErr: ErrTeamMoveOwnerStays},
		"the first admin who stays":    {members: []models.TeamMoveMember{left, moveMember("al", admin, false), moveMember("ben", admin, true), moveMember("cy", admin, true)}, want: "ben"},
		"a member who stays, named":    {members: []models.TeamMoveMember{left, moveMember("ben", admin, true), moveMember("cy", member, true)}, requested: "cy", want: "cy"},
		"named but leaves":             {members: []models.TeamMoveMember{left, moveMember("ben", admin, true)}, requested: "ann", wantErr: ErrTeamMoveOwnerNotStaying},
		"named but never in the team":  {members: []models.TeamMoveMember{left, moveMember("ben", admin, true)}, requested: "root", wantErr: ErrTeamMoveOwnerNotStaying},
		"only members stay":            {members: []models.TeamMoveMember{left, moveMember("cy", member, true)}, wantErr: ErrTeamMoveOwnerNeeded},
		"nobody stays":                 {members: []models.TeamMoveMember{left}, wantErr: ErrTeamMoveNobodyStays},
		"nobody stays, somebody named": {members: []models.TeamMoveMember{left}, requested: "root", wantErr: ErrTeamMoveNobodyStays},
	} {
		t.Run(name, func(t *testing.T) {
			got, err := ownerOfMovedTeam(tt.members, tt.requested)
			require.ErrorIs(t, err, tt.wantErr)
			assert.Equal(t, tt.want, got)
		})
	}
}

func TestAdminOrganizationService_MoveTeam(t *testing.T) {
	ctx := context.Background()
	move := AdminTeamMove{TeamID: "team", FromOrganizationID: "a", ToOrganizationID: "b", Slug: "s", NewOwnerID: "ben"}
	members := []models.TeamMoveMember{
		moveMember("ann", models.TeamMemberRoleOwner, false), moveMember("ben", models.TeamMemberRoleMember, true),
	}
	moved := &models.TeamMove{
		TeamName: "Platform", FromOrganizationName: "A", ToOrganizationName: "B",
		PreviousOwnerID: "ann", OwnerID: "ben", Members: members,
	}
	for name, dryRun := range map[string]bool{"a move": false, "a dry run": true} {
		t.Run(name, func(t *testing.T) {
			f := newAdminOrgs(t, nil)
			f.repo.EXPECT().MoveTeam(mock.Anything, models.TeamMoveRequest{
				TeamID: "team", FromOrganizationID: "a", ToOrganizationID: "b", Slug: "s", RequestedBy: "root", DryRun: dryRun,
			}, mock.Anything).RunAndReturn(func(
				_ context.Context, _ models.TeamMoveRequest, choose func([]models.TeamMoveMember) (string, error),
			) (*models.TeamMove, error) {
				owner, err := choose(members)
				assert.Equal(t, "ben", owner)
				return moved, err
			})
			move := move
			move.DryRun = dryRun
			got, err := f.svc.MoveTeam(ctx, "root", move)
			require.NoError(t, err)
			assert.Equal(t, moved, got)
			if dryRun {
				assert.Empty(t, f.audit.got)
				return
			}
			require.Len(t, f.audit.got, 3)
			for i, want := range []struct {
				operation    models.AuditOperation
				organization string
			}{{models.AuditOpAdminTeamMoved, ""}, {models.AuditOpTeamMovedOut, "a"}, {models.AuditOpTeamMovedIn, "b"}} {
				event := f.audit.got[i]
				assert.Equal(t, want.operation, event.Operation)
				assert.Equal(t, want.organization, event.OrganizationID)
				assert.Equal(t, 1, event.Metadata["members_without_access"])
				_, namesOrganizations := event.Metadata["to_organization"]
				assert.Equal(t, want.organization == "", namesOrganizations, "only the instance log names the other organization")
			}
		})
	}

	t.Run("refused", func(t *testing.T) {
		f := newAdminOrgs(t, nil)
		_, err := f.svc.MoveTeam(ctx, "root", AdminTeamMove{TeamID: "team", FromOrganizationID: "a", ToOrganizationID: "a"})
		require.ErrorIs(t, err, ErrTeamMoveSameOrganization)
		boom := errors.New("boom")
		f.repo.EXPECT().MoveTeam(mock.Anything, mock.Anything, mock.Anything).Return(nil, boom)
		_, err = f.svc.MoveTeam(ctx, "root", move)
		require.ErrorIs(t, err, boom)
		assert.Empty(t, f.audit.got)
	})
}
