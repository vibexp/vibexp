package services

import (
	"context"
	stderrors "errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/vibexp/vibexp/internal/authz"
	"github.com/vibexp/vibexp/internal/logging/logtest"
	"github.com/vibexp/vibexp/internal/models"
	"github.com/vibexp/vibexp/internal/repositories"
	"github.com/vibexp/vibexp/internal/repositories/mocks"
)

// Managers: organization owners and admins on a team they are not in (#1744).

const testTeamOwnerID = "user-team-owner"

type managerFixture struct {
	members  *mocks.MockTeamMemberRepository
	teams    *mocks.MockTeamRepository
	orgs     *mocks.MockOrganizationRepository
	users    *mocks.MockUserRepository
	events   *auditEvents
	resolver TeamAccessResolver
	authz    *AuthorizationService
	service  *TeamService
}

// newManagerFixture has a shared team testAuthzTeamID that testAuthzUserID is
// not in. Their organization role is up to the test.
func newManagerFixture(t *testing.T) *managerFixture {
	t.Helper()
	f := &managerFixture{
		members: mocks.NewMockTeamMemberRepository(t), teams: mocks.NewMockTeamRepository(t),
		orgs: mocks.NewMockOrganizationRepository(t), users: mocks.NewMockUserRepository(t),
		events: &auditEvents{},
	}
	f.members.EXPECT().GetByTeamAndUser(mock.Anything, testAuthzTeamID, testAuthzUserID).
		Return(nil, repositories.ErrTeamMemberNotFound).Maybe()
	logger, _ := logtest.New()
	f.resolver = NewTeamAccessResolver(f.members, WithTeamManagers(f.teams, f.orgs))
	f.authz = NewAuthorizationService(f.resolver, logger, WithAuthorizationAuditRecorder(f.events))
	f.service = NewTeamService(f.orgs, f.teams, f.members, f.users, f.authz, logger, nil,
		WithTeamAuditRecorder(f.events))
	return f
}

func (f *managerFixture) team(personal bool) {
	f.teams.EXPECT().GetByID(mock.Anything, testAuthzTeamID).
		RunAndReturn(func(context.Context, string) (*models.Team, error) {
			return &models.Team{
				ID: testAuthzTeamID, OrganizationID: testAuthzOrgID, OwnerID: testTeamOwnerID,
				Name: "Acme", Slug: "acme", IsPersonal: personal,
			}, nil
		}).Maybe()
}

func (f *managerFixture) organizationRole(role models.OrganizationRole) {
	f.orgs.EXPECT().GetMember(mock.Anything, testAuthzOrgID, testAuthzUserID).
		Return(&models.OrganizationMember{Role: role}, nil).Maybe()
}

func (f *managerFixture) organizationStatus(status models.OrganizationStatus) {
	f.orgs.EXPECT().GetByID(mock.Anything, testAuthzOrgID).
		Return(&models.Organization{ID: testAuthzOrgID, Status: status}, nil).Maybe()
}

// newManagedTeam is the usual case: testAuthzUserID manages testAuthzTeamID.
func newManagedTeam(t *testing.T) *managerFixture {
	t.Helper()
	f := newManagerFixture(t)
	f.team(false)
	f.organizationRole(models.OrganizationRoleAdmin)
	f.organizationStatus(models.OrganizationStatusActive)
	return f
}

func TestTeamAccessResolver_Managers(t *testing.T) {
	tests := []struct {
		name     string
		role     models.OrganizationRole
		status   models.OrganizationStatus
		personal bool
		want     TeamAccessLevel
	}{
		{"organization owner", models.OrganizationRoleOwner, models.OrganizationStatusActive, false, TeamAccessManager},
		{"organization admin", models.OrganizationRoleAdmin, models.OrganizationStatusActive, false, TeamAccessManager},
		{"plain member", models.OrganizationRoleMember, models.OrganizationStatusActive, false, TeamAccessNone},
		{"private workspace", models.OrganizationRoleOwner, models.OrganizationStatusActive, true, TeamAccessNone},
		{"suspended", models.OrganizationRoleOwner, models.OrganizationStatusSuspended, false, TeamAccessNone},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newManagerFixture(t)
			f.team(tt.personal)
			f.organizationRole(tt.role)
			f.organizationStatus(tt.status)

			access, err := f.resolver.ResolveTeamAccess(context.Background(), testAuthzUserID, testAuthzTeamID)

			require.NoError(t, err)
			assert.Equal(t, tt.want, access.Level)
			assert.False(t, access.IsMember())
			assert.Equal(t, tt.want == TeamAccessManager, access.IsManager())
			if access.IsManager() {
				assert.Equal(t, authz.RoleManager, access.Role)
			} else {
				assert.Empty(t, access.Role)
			}
		})
	}
}

func TestTeamAccessResolver_NoManagerWithoutTeamOrOrganizationMembership(t *testing.T) {
	t.Run("no such team", func(t *testing.T) {
		f := newManagerFixture(t)
		f.teams.EXPECT().GetByID(mock.Anything, testAuthzTeamID).Return(nil, repositories.ErrTeamNotFound).Once()
		access, err := f.resolver.ResolveTeamAccess(context.Background(), testAuthzUserID, testAuthzTeamID)
		require.NoError(t, err)
		assert.Equal(t, TeamAccessNone, access.Level)
	})
	t.Run("not in the team's organization", func(t *testing.T) {
		f := newManagerFixture(t)
		f.team(false)
		f.orgs.EXPECT().GetMember(mock.Anything, testAuthzOrgID, testAuthzUserID).
			Return(nil, repositories.ErrOrganizationMemberNotFound).Once()
		access, err := f.resolver.ResolveTeamAccess(context.Background(), testAuthzUserID, testAuthzTeamID)
		require.NoError(t, err)
		assert.Equal(t, TeamAccessNone, access.Level)
	})
}

func TestTeamAccessResolver_ManagerLookupFailuresGiveNoAccess(t *testing.T) {
	errDB := stderrors.New("db down")
	for name, arrange := range map[string]func(*managerFixture){
		"team": func(f *managerFixture) {
			f.teams.EXPECT().GetByID(mock.Anything, testAuthzTeamID).Return(nil, errDB).Once()
		},
		"organization member": func(f *managerFixture) {
			f.team(false)
			f.orgs.EXPECT().GetMember(mock.Anything, testAuthzOrgID, testAuthzUserID).Return(nil, errDB).Once()
		},
		"organization": func(f *managerFixture) {
			f.team(false)
			f.organizationRole(models.OrganizationRoleOwner)
			f.orgs.EXPECT().GetByID(mock.Anything, testAuthzOrgID).Return(nil, errDB).Once()
		},
	} {
		t.Run(name, func(t *testing.T) {
			f := newManagerFixture(t)
			arrange(f)
			access, err := f.resolver.ResolveTeamAccess(context.Background(), testAuthzUserID, testAuthzTeamID)
			require.ErrorIs(t, err, errDB)
			assert.Equal(t, TeamAccessNone, access.Level)
		})
	}
}

func TestAuthorization_ManagerHoldsOnlyManagementPermissions(t *testing.T) {
	f := newManagedTeam(t)
	ctx := context.Background()

	for _, perm := range authz.All() {
		allowed, err := f.authz.Allows(ctx, testAuthzUserID, testAuthzTeamID, perm)
		require.NoError(t, err)
		assert.Equal(t, authz.Allowed(authz.RoleManager, perm), allowed, perm.String())
	}
	require.ErrorIs(t, f.authz.IsMember(ctx, testAuthzUserID, testAuthzTeamID), ErrPermissionDenied,
		"services guard content with IsMember")
	require.ErrorIs(t, f.authz.CanActOnResource(ctx, testAuthzUserID, testAuthzTeamID, testAuthzUserID,
		authz.ResourceDeleteOwn, authz.ResourceDeleteAny), ErrPermissionDenied, "not even what they once wrote")

	assert.Equal(t, string(authz.RoleManager), f.events.only(t).Metadata["role"])
}

func TestTeamService_ManagerSeesTheTeamWithTheirPermissions(t *testing.T) {
	f := newManagedTeam(t)

	team, err := f.service.GetTeam(context.Background(), testAuthzUserID, testAuthzTeamID)

	require.NoError(t, err)
	assert.Equal(t, "manager", team.Role)
	assert.Equal(t, []string{
		"team.update", "team.delete", "team.settings.update",
		"member.add", "member.invite", "member.remove", "member.role.update",
	}, []string(team.Permissions))
}

func TestTeamService_GetTeamHidesATeamNobodyMayManage(t *testing.T) {
	for name, arrange := range map[string]func(*managerFixture){
		"private workspace": func(f *managerFixture) {
			f.team(true)
			f.organizationRole(models.OrganizationRoleOwner)
		},
		"plain organization member": func(f *managerFixture) {
			f.team(false)
			f.organizationRole(models.OrganizationRoleMember)
		},
		"failed lookup": func(f *managerFixture) {
			f.team(false)
			f.orgs.EXPECT().GetMember(mock.Anything, testAuthzOrgID, testAuthzUserID).
				Return(nil, stderrors.New("db down")).Once()
		},
	} {
		t.Run(name, func(t *testing.T) {
			f := newManagerFixture(t)
			arrange(f)
			_, err := f.service.GetTeam(context.Background(), testAuthzUserID, testAuthzTeamID)
			require.EqualError(t, err, "team not found")
			assert.Empty(t, f.events.got, "looking is not a recorded denial")
		})
	}
}

func TestTeamService_ManagerRenamesTheTeam(t *testing.T) {
	f := newManagedTeam(t)
	f.teams.EXPECT().IsSlugTaken(mock.Anything, testAuthzOrgID, "new-name", testAuthzTeamID).Return(false, nil).Once()
	f.teams.EXPECT().Update(mock.Anything, mock.MatchedBy(func(team *models.Team) bool {
		return team.Name == "New Name" && team.OwnerID == testTeamOwnerID
	})).Return(nil).Once()
	name := "New Name"

	team, err := f.service.UpdateTeam(
		context.Background(), testAuthzUserID, testAuthzTeamID, &models.UpdateTeamRequest{Name: &name})

	require.NoError(t, err)
	assert.Equal(t, "manager", team.Role)
	assert.Equal(t, models.AuditOpTeamUpdated, f.events.only(t).Operation)
}

// TestTeamService_ManagerDeletesATeamWithMembers relies on the strict mocks:
// neither the members nor the manager's own default team are looked at.
func TestTeamService_ManagerDeletesATeamWithMembers(t *testing.T) {
	f := newManagedTeam(t)
	f.teams.EXPECT().Delete(mock.Anything, testTeamOwnerID, testAuthzTeamID).Return(nil).Once()

	require.NoError(t, f.service.DeleteTeam(context.Background(), testAuthzUserID, testAuthzTeamID))

	e := f.events.only(t)
	assert.Equal(t, models.AuditOpTeamDeleted, e.Operation)
	assert.Equal(t, testAuthzUserID, *e.Actor.UserID)
}

func TestTeamService_ManagerCannotTransferOrTouchAPrivateWorkspace(t *testing.T) {
	t.Run("transfer ownership", func(t *testing.T) {
		f := newManagedTeam(t)
		_, err := f.service.TransferOwnership(context.Background(), testAuthzUserID, testAuthzTeamID, testAuthzUserID)
		require.ErrorIs(t, err, ErrPermissionDenied)
	})
	t.Run("delete a private workspace", func(t *testing.T) {
		f := newManagerFixture(t)
		f.team(true)
		f.organizationRole(models.OrganizationRoleOwner)
		require.ErrorIs(t, f.service.DeleteTeam(context.Background(), testAuthzUserID, testAuthzTeamID),
			ErrPermissionDenied)
	})
}

// TestTeamInvitations_ManagerNeverReachesAPrivateWorkspace covers the routes
// gated on member.invite, which a manager holds on every other team.
func TestTeamInvitations_ManagerNeverReachesAPrivateWorkspace(t *testing.T) {
	newService := func(t *testing.T, personal bool) (*TeamInvitationService, *mocks.MockTeamInvitationRepository) {
		t.Helper()
		f := newManagerFixture(t)
		f.team(personal)
		f.organizationRole(models.OrganizationRoleOwner)
		f.organizationStatus(models.OrganizationStatusActive)
		invitations := mocks.NewMockTeamInvitationRepository(t)
		return NewTeamInvitationService(TeamInvitationServiceDeps{
			InvitationRepo: invitations, TeamRepo: f.teams, TeamMemberRepo: f.members, UserRepo: f.users, Authz: f.authz,
		}), invitations
	}
	ctx := context.Background()

	t.Run("private workspace", func(t *testing.T) {
		service, invitations := newService(t, true)
		invitations.EXPECT().GetByID(mock.Anything, "invitation-1").
			Return(&models.TeamInvitation{ID: "invitation-1", TeamID: testAuthzTeamID}, nil).Once()

		_, err := service.InviteMembers(
			ctx, testAuthzUserID, testAuthzTeamID, []string{"a@example.com"}, models.TeamMemberRoleMember)
		require.ErrorIs(t, err, ErrPermissionDenied)
		_, err = service.GetTeamInvitations(ctx, testAuthzUserID, testAuthzTeamID)
		require.ErrorIs(t, err, ErrPermissionDenied)
		require.ErrorIs(t, service.RevokeInvitation(ctx, testAuthzUserID, "invitation-1"), ErrPermissionDenied)
	})
	t.Run("shared team", func(t *testing.T) {
		service, invitations := newService(t, false)
		invitations.EXPECT().GetByTeamID(mock.Anything, testAuthzTeamID).Return(nil, nil).Once()
		_, err := service.GetTeamInvitations(ctx, testAuthzUserID, testAuthzTeamID)
		require.NoError(t, err)
	})
}

// membershipAuthz answers IsMember and Allows separately, as they differ for a
// manager.
type membershipAuthz struct {
	allowAllAuthz
	isMember  error
	allows    bool
	allowsErr error
}

func (a membershipAuthz) IsMember(context.Context, string, string) error { return a.isMember }

func (a membershipAuthz) Allows(context.Context, string, string, authz.Permission) (bool, error) {
	return a.allows, a.allowsErr
}

func TestAuthorizeCrossTeamCopy_MembershipOnly(t *testing.T) {
	errDB := stderrors.New("db down")
	for name, tt := range map[string]struct {
		authz membershipAuthz
		want  error
	}{
		"member":                  {membershipAuthz{}, nil},
		"manager":                 {membershipAuthz{isMember: ErrPermissionDenied, allows: true}, nil},
		"neither":                 {membershipAuthz{isMember: ErrPermissionDenied}, ErrPermissionDenied},
		"membership lookup fails": {membershipAuthz{isMember: errDB, allows: true}, errDB},
		"manager lookup fails":    {membershipAuthz{isMember: ErrPermissionDenied, allowsErr: errDB}, errDB},
	} {
		t.Run(name, func(t *testing.T) {
			err := AuthorizeCrossTeamCopy(
				context.Background(), tt.authz, testAuthzUserID, "team-a", "team-b", CrossTeamCopyMembershipOnly)
			if tt.want == nil {
				require.NoError(t, err)
				return
			}
			require.ErrorIs(t, err, tt.want)
		})
	}
}
