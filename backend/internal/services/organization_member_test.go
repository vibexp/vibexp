package services

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/vibexp/vibexp/internal/logging/logtest"
	"github.com/vibexp/vibexp/internal/models"
	"github.com/vibexp/vibexp/internal/repositories"
	"github.com/vibexp/vibexp/internal/repositories/mocks"
	"github.com/vibexp/vibexp/internal/services/audit"
)

const (
	roleOwner  = models.OrganizationRoleOwner
	roleAdmin  = models.OrganizationRoleAdmin
	roleMember = models.OrganizationRoleMember
)

// orgMembers is an organization's members and roles behind a repository mock
// whose UpdateMemberRoles runs the plan and writes its result, as the real one
// does.
type orgMembers struct {
	repo  *mocks.MockOrganizationRepository
	teams *mocks.MockTeamRepository
	roles map[string]models.OrganizationRole
	audit *auditEvents
	svc   *OrganizationMemberService
}

func newOrgMembers(t *testing.T, roles map[string]models.OrganizationRole) *orgMembers {
	t.Helper()
	f := &orgMembers{
		repo: mocks.NewMockOrganizationRepository(t), teams: mocks.NewMockTeamRepository(t),
		roles: roles, audit: &auditEvents{},
	}
	f.repo.EXPECT().GetMember(mock.Anything, "org", mock.Anything).RunAndReturn(
		func(_ context.Context, _, userID string) (*models.OrganizationMember, error) {
			role, ok := f.roles[userID]
			if !ok {
				return nil, repositories.ErrOrganizationMemberNotFound
			}
			return &models.OrganizationMember{UserID: userID, Role: role}, nil
		}).Maybe()
	f.repo.EXPECT().GetMemberDetail(mock.Anything, "org", mock.Anything).RunAndReturn(
		func(_ context.Context, _, userID string) (*models.OrganizationMemberDetail, error) {
			role, ok := f.roles[userID]
			if !ok {
				return nil, repositories.ErrOrganizationMemberNotFound
			}
			return &models.OrganizationMemberDetail{UserID: userID, Role: role, TeamCount: 2}, nil
		}).Maybe()
	f.repo.EXPECT().GetByID(mock.Anything, "org").
		Return(&models.Organization{ID: "org", Name: "Acme"}, nil).Maybe()
	f.repo.EXPECT().UpdateMemberRoles(mock.Anything, "org", mock.Anything, mock.Anything).RunAndReturn(f.update).Maybe()
	logger, _ := logtest.New()
	f.svc = NewOrganizationMemberService(f.repo, f.teams, NewOrganizationAuthorizationService(f.repo, f.audit),
		f.audit, logger)
	return f
}

func (f *orgMembers) update(
	_ context.Context, _ string, userIDs []string, plan repositories.OrganizationRolePlan,
) ([]models.OrganizationRoleChange, error) {
	current, owners := map[string]models.OrganizationRole{}, 0
	for id, role := range f.roles {
		if role == roleOwner {
			owners++
		}
		for _, want := range userIDs {
			if id == want {
				current[id] = role
			}
		}
	}
	planned, err := plan(current, owners)
	if err != nil {
		return nil, err
	}
	var changes []models.OrganizationRoleChange
	for id, role := range planned {
		if f.roles[id] != role {
			changes = append(changes, models.OrganizationRoleChange{
				OrganizationID: "org", UserID: id, Email: id + "@example.com", OldRole: f.roles[id], NewRole: role,
			})
			f.roles[id] = role
		}
	}
	return changes, nil
}

func TestOrganizationMember_UpdateRole(t *testing.T) {
	tests := []struct {
		name          string
		actor, target string
		role          models.OrganizationRole
		wantErr       error
	}{
		{name: "an admin promotes a member to admin", actor: "admin", target: "member", role: roleAdmin},
		{name: "an admin demotes another admin", actor: "admin", target: "admin2", role: roleMember},
		{name: "an admin cannot demote an owner", actor: "admin", target: "owner", role: roleMember, wantErr: ErrOrganizationOwnerOnly},
		{name: "an admin cannot make an owner", actor: "admin", target: "member", role: roleOwner, wantErr: ErrOrganizationOwnerOnly},
		{name: "an admin cannot make themselves an owner", actor: "admin", target: "admin", role: roleOwner, wantErr: ErrOrganizationOwnerOnly},
		{name: "an owner makes another owner", actor: "owner", target: "member", role: roleOwner},
		{name: "an owner demotes another owner", actor: "owner", target: "owner2", role: roleMember},
		{name: "an owner steps down while another remains", actor: "owner", target: "owner", role: roleAdmin},
		{name: "a member changes nothing", actor: "member", target: "admin", role: roleMember, wantErr: ErrPermissionDenied},
		{name: "a non-member gets not found", actor: "stranger", target: "member", role: roleAdmin, wantErr: ErrOrganizationNotFound},
		{name: "a target who is not a member", actor: "owner", target: "stranger", role: roleAdmin, wantErr: repositories.ErrOrganizationMemberNotFound},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newOrgMembers(t, map[string]models.OrganizationRole{
				"owner": roleOwner, "owner2": roleOwner, "admin": roleAdmin, "admin2": roleAdmin, "member": roleMember,
			})
			old := f.roles[tt.target]

			got, err := f.svc.UpdateRole(context.Background(), tt.actor, "org", tt.target, tt.role)

			if tt.wantErr != nil {
				require.ErrorIs(t, err, tt.wantErr)
				assert.Nil(t, got)
				assert.Equal(t, old, f.roles[tt.target], "the role is unchanged")
				for _, e := range f.audit.got {
					assert.Equal(t, models.AuditOpAuthzDenied, e.Operation, "no role change is recorded")
				}
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.role, got.Role)
			assert.Equal(t, 2, got.TeamCount)
			assert.Equal(t, tt.role, f.roles[tt.target])
			assertRoleEvent(t, f.audit.only(t), tt.actor, tt.target, map[string]any{
				"old_role": string(old), "new_role": string(tt.role),
			})
		})
	}
}

func assertRoleEvent(t *testing.T, e audit.Event, actor, target string, roles map[string]any) {
	t.Helper()
	assert.Equal(t, models.AuditOpOrganizationMemberRoleChanged, e.Operation)
	assert.Equal(t, "org", e.OrganizationID)
	require.NotNil(t, e.Actor)
	assert.Equal(t, actor, *e.Actor.UserID)
	want := map[string]any{"target_user_id": target, "target_email": target + "@example.com"}
	for k, v := range roles {
		want[k] = v
	}
	assert.Equal(t, want, e.Metadata)
}

func TestOrganizationMember_LastOwnerCannotBeDemoted(t *testing.T) {
	f := newOrgMembers(t, map[string]models.OrganizationRole{"owner": roleOwner, "admin": roleAdmin})

	_, err := f.svc.UpdateRole(context.Background(), "owner", "org", "owner", roleAdmin)

	require.ErrorIs(t, err, ErrLastOrganizationOwner)
	assert.Equal(t, roleOwner, f.roles["owner"])
	assert.Empty(t, f.audit.got)
}

func TestOrganizationMember_SameRoleIsNotAChange(t *testing.T) {
	f := newOrgMembers(t, map[string]models.OrganizationRole{"owner": roleOwner})

	got, err := f.svc.UpdateRole(context.Background(), "owner", "org", "owner", roleOwner)

	require.NoError(t, err)
	assert.Equal(t, roleOwner, got.Role)
	assert.Empty(t, f.audit.got)
}

// An admin demoted or removed between the permission check and the lock must not
// give themselves the role back.
func TestOrganizationMember_PermissionIsCheckedUnderTheLock(t *testing.T) {
	plan := planRoleUpdate("actor", "actor", roleAdmin)
	for name, current := range map[string]map[string]models.OrganizationRole{
		"demoted": {"actor": roleMember},
		"removed": {},
	} {
		t.Run(name, func(t *testing.T) {
			planned, err := plan(current, 1)
			require.ErrorIs(t, err, ErrPermissionDenied)
			assert.Nil(t, planned)
		})
	}
}

// An owner demoted between the permission check and the lock must not act as one.
func TestOrganizationMember_OwnerRulesUseTheLockedRole(t *testing.T) {
	current := map[string]models.OrganizationRole{"actor": roleAdmin, "target": roleOwner}

	_, err := planRoleUpdate("actor", "target", roleMember)(current, 2)
	require.ErrorIs(t, err, ErrOrganizationOwnerOnly)
	_, err = planTransfer("actor", "target")(current, 2)
	require.ErrorIs(t, err, ErrOrganizationOwnerOnly)
	_, err = planRoleUpdate("actor", "gone", roleMember)(current, 2)
	require.ErrorIs(t, err, repositories.ErrOrganizationMemberNotFound)
}

func TestOrganizationMember_TransferOwnership(t *testing.T) {
	f := newOrgMembers(t, map[string]models.OrganizationRole{"owner": roleOwner, "member": roleMember})

	got, err := f.svc.TransferOwnership(context.Background(), "owner", "org", "member")

	require.NoError(t, err)
	assert.Equal(t, "Acme", got.Name)
	assert.Equal(t, roleAdmin, got.Role, "the caller's new role")
	assert.Equal(t, map[string]models.OrganizationRole{"owner": roleAdmin, "member": roleOwner}, f.roles)

	require.Len(t, f.audit.got, 2, "one event per changed role")
	byTarget := map[string]audit.Event{}
	for _, e := range f.audit.got {
		byTarget[e.ResourceID] = e
	}
	assertRoleEvent(t, byTarget["member"], "owner", "member", map[string]any{
		"old_role": "member", "new_role": "owner", "trigger": organizationRoleTriggerTransfer,
	})
	assertRoleEvent(t, byTarget["owner"], "owner", "owner", map[string]any{
		"old_role": "owner", "new_role": "admin", "trigger": organizationRoleTriggerTransfer,
	})
}

func TestOrganizationMember_TransferOwnershipRefused(t *testing.T) {
	for name, tc := range map[string]struct {
		actor, target string
		wantErr       error
	}{
		"an admin":                  {"admin", "member", ErrPermissionDenied},
		"a non-member":              {"stranger", "member", ErrOrganizationNotFound},
		"to themselves":             {"owner", "owner", ErrOrganizationTransferToSelf},
		"to someone not in the org": {"owner", "stranger", repositories.ErrOrganizationMemberNotFound},
	} {
		t.Run(name, func(t *testing.T) {
			f := newOrgMembers(t, map[string]models.OrganizationRole{
				"owner": roleOwner, "admin": roleAdmin, "member": roleMember,
			})
			got, err := f.svc.TransferOwnership(context.Background(), tc.actor, "org", tc.target)
			require.ErrorIs(t, err, tc.wantErr)
			assert.Nil(t, got)
			assert.Equal(t, roleOwner, f.roles["owner"])
		})
	}
}

func TestOrganizationMember_ListMembers(t *testing.T) {
	f := newOrgMembers(t, map[string]models.OrganizationRole{"member": roleMember})
	filter := repositories.OrganizationMemberFilter{Search: "x", Limit: 5}
	page := []models.OrganizationMemberDetail{{UserID: "member"}}
	f.repo.EXPECT().ListMemberDetails(mock.Anything, "org", filter).Return(page, 7, nil).Once()

	got, total, err := f.svc.ListMembers(context.Background(), "member", "org", filter)
	require.NoError(t, err)
	assert.Equal(t, page, got)
	assert.Equal(t, 7, total)

	_, _, err = f.svc.ListMembers(context.Background(), "stranger", "org", filter)
	require.ErrorIs(t, err, ErrOrganizationNotFound)
}

func TestOrganizationMember_RepositoryFailuresAreReturned(t *testing.T) {
	errDB := errors.New("db down")
	repo := mocks.NewMockOrganizationRepository(t)
	repo.EXPECT().GetMember(mock.Anything, "org", "owner").Return(nil, errDB).Once()
	repo.EXPECT().GetMember(mock.Anything, "org", "owner").
		Return(&models.OrganizationMember{Role: roleOwner}, nil).Twice()
	repo.EXPECT().GetByID(mock.Anything, "org").Return(nil, repositories.ErrOrganizationNotFound).Once()
	repo.EXPECT().GetByID(mock.Anything, "org").Return(nil, errDB).Once()
	logger, _ := logtest.New()
	svc := NewOrganizationMemberService(repo, nil, NewOrganizationAuthorizationService(repo, nil), nil, logger)

	_, _, err := svc.ListMembers(context.Background(), "owner", "org", repositories.OrganizationMemberFilter{})
	require.ErrorIs(t, err, errDB)
	_, err = svc.TransferOwnership(context.Background(), "owner", "org", "member")
	require.ErrorIs(t, err, ErrOrganizationNotFound)
	_, err = svc.TransferOwnership(context.Background(), "owner", "org", "member")
	require.ErrorIs(t, err, errDB)
}

func TestOrganizationMember_RemoveMember(t *testing.T) {
	tests := []struct {
		name                     string
		actor, target, teamOwner string
		wantErr                  error
	}{
		{name: "an admin removes a member", actor: "admin", target: "member"},
		{name: "an admin removes another admin", actor: "admin", target: "admin2"},
		{name: "teams pass to a named member", actor: "admin", target: "admin2", teamOwner: "member"},
		{name: "an owner removes another owner", actor: "owner", target: "owner2"},
		{name: "an admin cannot remove an owner", actor: "admin", target: "owner", wantErr: ErrOrganizationOwnerOnly},
		{name: "nobody removes themselves", actor: "admin", target: "admin", teamOwner: "member", wantErr: ErrOrganizationRemoveSelf},
		{name: "a member removes nobody", actor: "member", target: "admin", wantErr: ErrPermissionDenied},
		{name: "a non-member gets not found", actor: "stranger", target: "member", wantErr: ErrOrganizationNotFound},
		{name: "a target who is not a member", actor: "owner", target: "stranger", wantErr: repositories.ErrOrganizationMemberNotFound},
		{name: "teams cannot pass to the removed person", actor: "admin", target: "member", teamOwner: "member", wantErr: ErrInvalidTeamOwner},
		{name: "teams cannot pass to a non-member", actor: "admin", target: "member", teamOwner: "stranger", wantErr: ErrInvalidTeamOwner},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newOrgMembers(t, map[string]models.OrganizationRole{
				"owner": roleOwner, "owner2": roleOwner, "admin": roleAdmin, "admin2": roleAdmin, "member": roleMember,
			})
			wantOwner := tt.teamOwner
			if wantOwner == "" {
				wantOwner = tt.actor
			}
			f.repo.EXPECT().RemoveMember(mock.Anything, repositories.OrganizationMemberRemoval{
				OrganizationID: "org", ActorID: tt.actor, UserID: tt.target, TeamOwnerID: wantOwner, RetentionDays: 30,
			}, mock.Anything).RunAndReturn(f.remove).Maybe()

			err := f.svc.RemoveMember(context.Background(), tt.actor, "org", tt.target, tt.teamOwner)

			if tt.wantErr != nil {
				require.ErrorIs(t, err, tt.wantErr)
				assert.Empty(t, removalEvents(f.audit))
				return
			}
			require.NoError(t, err)
			assert.NotContains(t, f.roles, tt.target)
			events := removalEvents(f.audit)
			require.Len(t, events, 1)
			assert.Equal(t, tt.actor, *events[0].Actor.UserID)
			assert.Equal(t, "org", events[0].OrganizationID)
			assert.Equal(t, tt.target, events[0].ResourceID)
			assert.Equal(t, []models.TransferredTeam{{ID: "t1", Name: "Core"}}, events[0].Metadata["transferred_teams"])
			assert.Equal(t, wantOwner, events[0].Metadata["new_team_owner_id"])
			assert.Equal(t, []string{"inv"}, events[0].Metadata["revoked_invitation_ids"])
			assert.Equal(t, true, events[0].Metadata["api_access_revoked"])
		})
	}
}

func (f *orgMembers) remove(
	_ context.Context, removal repositories.OrganizationMemberRemoval, check repositories.OrganizationRemovalCheck,
) (*models.RemovedOrganizationMember, error) {
	owners := 0
	for _, role := range f.roles {
		if role == roleOwner {
			owners++
		}
	}
	if err := check(f.roles, owners); err != nil {
		return nil, err
	}
	role := f.roles[removal.UserID]
	delete(f.roles, removal.UserID)
	return &models.RemovedOrganizationMember{
		OrganizationID: removal.OrganizationID, UserID: removal.UserID, Email: "x@example.com", Role: role,
		TransferredTeams:     []models.TransferredTeam{{ID: "t1", Name: "Core"}},
		RevokedInvitationIDs: []string{"inv"}, APIAccessRevoked: true,
	}, nil
}

// What the check reads under the lock can differ from what the first permission
// check saw.
func TestCheckRemoval_UnderTheLock(t *testing.T) {
	check := checkRemoval(repositories.OrganizationMemberRemoval{ActorID: "a", UserID: "b", TeamOwnerID: "a"})
	assert.ErrorIs(t, check(map[string]models.OrganizationRole{"a": roleMember, "b": roleMember}, 1), ErrPermissionDenied)
	assert.ErrorIs(t, check(map[string]models.OrganizationRole{"b": roleMember}, 1), ErrPermissionDenied)
	assert.NoError(t, check(map[string]models.OrganizationRole{"a": roleAdmin, "b": roleMember}, 1))

	last := checkRemoval(repositories.OrganizationMemberRemoval{ActorID: "a", UserID: "a", TeamOwnerID: "a"})
	assert.ErrorIs(t, last(map[string]models.OrganizationRole{"a": roleOwner}, 1), ErrLastOrganizationOwner)
}

func removalEvents(recorded *auditEvents) []audit.Event {
	var events []audit.Event
	for _, event := range recorded.got {
		if event.Operation == models.AuditOpOrganizationMemberRemoved {
			events = append(events, event)
		}
	}
	return events
}
