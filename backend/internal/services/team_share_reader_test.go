package services

import (
	"context"
	stderrors "errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/vibexp/vibexp/internal/authz"
	"github.com/vibexp/vibexp/internal/contextkeys"
	"github.com/vibexp/vibexp/internal/logging/logtest"
	"github.com/vibexp/vibexp/internal/models"
	"github.com/vibexp/vibexp/internal/repositories"
	"github.com/vibexp/vibexp/internal/repositories/mocks"
)

// Share readers and manager+share-reader overlap (#1706).

type shareReaderFixture struct {
	members  *mocks.MockTeamMemberRepository
	teams    *mocks.MockTeamRepository
	orgs     *mocks.MockOrganizationRepository
	shares   *mocks.MockTeamShareRepository
	users    *mocks.MockUserRepository
	events   *auditEvents
	resolver TeamAccessResolver
	authz    *AuthorizationService
	service  *TeamService
}

func newShareReaderFixture(t *testing.T) *shareReaderFixture {
	t.Helper()
	f := &shareReaderFixture{
		members: mocks.NewMockTeamMemberRepository(t),
		teams:   mocks.NewMockTeamRepository(t),
		orgs:    mocks.NewMockOrganizationRepository(t),
		shares:  mocks.NewMockTeamShareRepository(t),
		users:   mocks.NewMockUserRepository(t),
		events:  &auditEvents{},
	}
	logger, _ := logtest.New()
	f.resolver = NewTeamAccessResolver(
		f.members,
		WithTeamManagers(f.teams, f.orgs),
		WithTeamShares(f.shares),
	)
	f.authz = NewAuthorizationService(f.resolver, logger, WithAuthorizationAuditRecorder(f.events))
	f.service = NewTeamService(
		f.orgs, f.teams, f.members, f.users, f.authz, logger,
		WithTeamAccessResolver(f.resolver),
		WithTeamShareRepository(f.shares),
		WithTeamAuditRecorder(f.events),
	)
	return f
}

func (f *shareReaderFixture) nonMember() {
	f.members.EXPECT().GetByTeamAndUser(mock.Anything, testAuthzTeamID, testAuthzUserID).
		Return(nil, repositories.ErrTeamMemberNotFound).Maybe()
}

func (f *shareReaderFixture) team(personal bool) {
	f.teams.EXPECT().GetByID(mock.Anything, testAuthzTeamID).
		RunAndReturn(func(context.Context, string) (*models.Team, error) {
			return &models.Team{
				ID: testAuthzTeamID, OrganizationID: testAuthzOrgID, OwnerID: testTeamOwnerID,
				Name: "Platform", Slug: "platform", IsPersonal: personal,
			}, nil
		}).Maybe()
}

func (f *shareReaderFixture) orgMember(role models.OrganizationRole, status models.OrganizationStatus) {
	f.orgs.EXPECT().GetMember(mock.Anything, testAuthzOrgID, testAuthzUserID).
		Return(&models.OrganizationMember{Role: role, OrganizationStatus: status}, nil).Maybe()
}

func TestTeamAccessResolver_ShareReaders(t *testing.T) {
	tests := []struct {
		name           string
		orgRole        models.OrganizationRole
		orgStatus      models.OrganizationStatus
		personal       bool
		credOrg        string
		hasShare       bool
		wantLevel      TeamAccessLevel
		wantRole       models.TeamMemberRole
		wantManager    bool
		wantReader     bool
		wantCanRead    bool
		expectShareHit bool
	}{
		{
			name:           "pure share reader",
			orgRole:        models.OrganizationRoleMember,
			orgStatus:      models.OrganizationStatusActive,
			hasShare:       true,
			wantLevel:      TeamAccessShared,
			wantRole:       "",
			wantManager:    false,
			wantReader:     true,
			wantCanRead:    true,
			expectShareHit: true,
		},
		{
			name:           "org owner + share reader overlap",
			orgRole:        models.OrganizationRoleOwner,
			orgStatus:      models.OrganizationStatusActive,
			hasShare:       true,
			wantLevel:      TeamAccessManagerShared,
			wantRole:       authz.RoleManager,
			wantManager:    true,
			wantReader:     true,
			wantCanRead:    true,
			expectShareHit: true,
		},
		{
			name:           "org admin + share reader overlap",
			orgRole:        models.OrganizationRoleAdmin,
			orgStatus:      models.OrganizationStatusActive,
			hasShare:       true,
			wantLevel:      TeamAccessManagerShared,
			wantRole:       authz.RoleManager,
			wantManager:    true,
			wantReader:     true,
			wantCanRead:    true,
			expectShareHit: true,
		},
		{
			name:           "org owner on unshared team keeps privacy wall",
			orgRole:        models.OrganizationRoleOwner,
			orgStatus:      models.OrganizationStatusActive,
			hasShare:       false,
			wantLevel:      TeamAccessManager,
			wantRole:       authz.RoleManager,
			wantManager:    true,
			wantReader:     false,
			wantCanRead:    false,
			expectShareHit: true,
		},
		{
			name:           "plain org member on unshared team gets none",
			orgRole:        models.OrganizationRoleMember,
			orgStatus:      models.OrganizationStatusActive,
			hasShare:       false,
			wantLevel:      TeamAccessNone,
			wantRole:       "",
			wantManager:    false,
			wantReader:     false,
			wantCanRead:    false,
			expectShareHit: true,
		},
		{
			name:           "personal workspace never grants share reader or manager",
			orgRole:        models.OrganizationRoleOwner,
			orgStatus:      models.OrganizationStatusActive,
			personal:       true,
			hasShare:       true,
			wantLevel:      TeamAccessNone,
			expectShareHit: false,
		},
		{
			name:           "suspended organization denies share reader and manager",
			orgRole:        models.OrganizationRoleOwner,
			orgStatus:      models.OrganizationStatusSuspended,
			hasShare:       true,
			wantLevel:      TeamAccessNone,
			expectShareHit: false,
		},
		{
			name:           "credential bound to another organization denies share reader",
			orgRole:        models.OrganizationRoleMember,
			orgStatus:      models.OrganizationStatusActive,
			credOrg:        "other-org-id",
			hasShare:       true,
			wantLevel:      TeamAccessNone,
			expectShareHit: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newShareReaderFixture(t)
			f.nonMember()
			f.team(tt.personal)
			if !tt.personal && tt.credOrg == "" {
				f.orgMember(tt.orgRole, tt.orgStatus)
			}
			if tt.expectShareHit {
				f.shares.EXPECT().HasReadAccess(mock.Anything, testAuthzOrgID, testAuthzTeamID, testAuthzUserID).
					Return(tt.hasShare, nil).Once()
			}

			ctx := context.Background()
			if tt.credOrg != "" {
				ctx = contextkeys.WithCredentialOrganization(ctx, tt.credOrg)
			}

			access, err := f.resolver.ResolveTeamAccess(ctx, testAuthzUserID, testAuthzTeamID)

			require.NoError(t, err)
			assert.Equal(t, tt.wantLevel, access.Level)
			assert.Equal(t, tt.wantRole, access.Role)
			assert.False(t, access.IsMember())
			assert.Equal(t, tt.wantManager, access.IsManager())
			assert.Equal(t, tt.wantReader, access.IsShareReader())
			assert.Equal(t, tt.wantCanRead, access.CanReadContent())
		})
	}
}

func TestTeamAccessResolver_ShareRemovalTakesEffectNextRequest(t *testing.T) {
	f := newShareReaderFixture(t)
	f.nonMember()
	f.team(false)
	f.orgMember(models.OrganizationRoleMember, models.OrganizationStatusActive)

	// Request 1: share active -> TeamAccessShared.
	f.shares.EXPECT().HasReadAccess(mock.Anything, testAuthzOrgID, testAuthzTeamID, testAuthzUserID).
		Return(true, nil).Once()
	first, err := f.resolver.ResolveTeamAccess(context.Background(), testAuthzUserID, testAuthzTeamID)
	require.NoError(t, err)
	assert.Equal(t, TeamAccessShared, first.Level)

	// Request 2 (new context): share removed -> TeamAccessNone immediately.
	f.shares.EXPECT().HasReadAccess(mock.Anything, testAuthzOrgID, testAuthzTeamID, testAuthzUserID).
		Return(false, nil).Once()
	second, err := f.resolver.ResolveTeamAccess(context.Background(), testAuthzUserID, testAuthzTeamID)
	require.NoError(t, err)
	assert.Equal(t, TeamAccessNone, second.Level)
}

func TestTeamAccessResolver_ShareLookupErrorPropagates(t *testing.T) {
	f := newShareReaderFixture(t)
	f.nonMember()
	f.team(false)
	f.orgMember(models.OrganizationRoleMember, models.OrganizationStatusActive)
	errDB := stderrors.New("db down")
	f.shares.EXPECT().HasReadAccess(mock.Anything, testAuthzOrgID, testAuthzTeamID, testAuthzUserID).
		Return(false, errDB).Once()

	access, err := f.resolver.ResolveTeamAccess(context.Background(), testAuthzUserID, testAuthzTeamID)

	require.ErrorIs(t, err, errDB)
	assert.Equal(t, TeamAccessNone, access.Level)
}

func TestAuthorization_ShareReaderDeniedAll16Permissions(t *testing.T) {
	allPerms := authz.All()
	require.Len(t, allPerms, 16, "published permission count must stay 16")

	t.Run("pure share reader denied every permission", func(t *testing.T) {
		f := newShareReaderFixture(t)
		f.nonMember()
		f.team(false)
		f.orgMember(models.OrganizationRoleMember, models.OrganizationStatusActive)
		f.shares.EXPECT().HasReadAccess(mock.Anything, testAuthzOrgID, testAuthzTeamID, testAuthzUserID).
			Return(true, nil).Maybe()

		ctx := context.Background()
		for _, perm := range allPerms {
			allowed, err := f.authz.Allows(ctx, testAuthzUserID, testAuthzTeamID, perm)
			require.NoError(t, err)
			assert.False(t, allowed, "pure share reader must be denied %s", perm)

			err = f.authz.Can(ctx, testAuthzUserID, testAuthzTeamID, perm)
			require.ErrorIs(t, err, ErrPermissionDenied, perm.String())
			assert.NotErrorIs(t, err, errNotTeamMember, "share reader denial maps to 403, not 404")
		}
		require.ErrorIs(t, f.authz.IsMember(ctx, testAuthzUserID, testAuthzTeamID), ErrPermissionDenied)
		require.ErrorIs(t, f.authz.CanActOnResource(ctx, testAuthzUserID, testAuthzTeamID, testAuthzUserID,
			authz.ResourceDeleteOwn, authz.ResourceDeleteAny), ErrPermissionDenied)
	})

	t.Run("manager_shared keeps only management permissions", func(t *testing.T) {
		f := newShareReaderFixture(t)
		f.nonMember()
		f.team(false)
		f.orgMember(models.OrganizationRoleAdmin, models.OrganizationStatusActive)
		f.shares.EXPECT().HasReadAccess(mock.Anything, testAuthzOrgID, testAuthzTeamID, testAuthzUserID).
			Return(true, nil).Maybe()

		ctx := context.Background()
		for _, perm := range allPerms {
			allowed, err := f.authz.Allows(ctx, testAuthzUserID, testAuthzTeamID, perm)
			require.NoError(t, err)
			assert.Equal(t, authz.Allowed(authz.RoleManager, perm), allowed, perm.String())
		}
		require.ErrorIs(t, f.authz.IsMember(ctx, testAuthzUserID, testAuthzTeamID), ErrPermissionDenied)
	})
}

func TestTeamService_GetTeam_AccessAndSharingSummary(t *testing.T) {
	t.Run("pure share reader gets access=shared, empty role, [] permissions, no sharing summary", func(t *testing.T) {
		f := newShareReaderFixture(t)
		f.nonMember()
		f.team(false)
		f.orgMember(models.OrganizationRoleMember, models.OrganizationStatusActive)
		f.shares.EXPECT().HasReadAccess(mock.Anything, testAuthzOrgID, testAuthzTeamID, testAuthzUserID).
			Return(true, nil).Once()

		team, err := f.service.GetTeam(context.Background(), testAuthzUserID, testAuthzTeamID)
		require.NoError(t, err)
		assert.Equal(t, "shared", team.Access)
		assert.Empty(t, team.Role)
		assert.NotNil(t, team.Permissions)
		assert.Empty(t, team.Permissions)
		assert.Nil(t, team.Sharing, "sharing summary is only exposed to members and managers")
	})

	t.Run("member gets access=member and sharing summary", func(t *testing.T) {
		f := newShareReaderFixture(t)
		f.team(false)
		f.members.EXPECT().GetByTeamAndUser(mock.Anything, testAuthzTeamID, testAuthzUserID).
			Return(&models.TeamMember{
				OrganizationID:     testAuthzOrgID,
				OrganizationStatus: models.OrganizationStatusActive,
				Role:               models.TeamMemberRoleMember,
			}, nil).Once()
		f.shares.EXPECT().GetForTeam(mock.Anything, testAuthzOrgID, testAuthzTeamID).
			Return(&models.TeamSharing{
				TeamID:        testAuthzTeamID,
				Mode:          models.TeamSharingModeSelected,
				TargetTeamIDs: models.JSONArray[string]{"t-1", "t-2"},
			}, nil).Once()

		team, err := f.service.GetTeam(context.Background(), testAuthzUserID, testAuthzTeamID)
		require.NoError(t, err)
		assert.Equal(t, "member", team.Access)
		assert.Equal(t, "member", team.Role)
		require.NotNil(t, team.Sharing)
		assert.Equal(t, models.TeamSharingModeSelected, team.Sharing.Mode)
		assert.Equal(t, 2, team.Sharing.TargetCount)
	})

	t.Run("member on personal workspace gets access=member and nil sharing", func(t *testing.T) {
		f := newShareReaderFixture(t)
		f.team(true)
		f.members.EXPECT().GetByTeamAndUser(mock.Anything, testAuthzTeamID, testAuthzUserID).
			Return(&models.TeamMember{
				OrganizationID:     testAuthzOrgID,
				OrganizationStatus: models.OrganizationStatusActive,
				Role:               models.TeamMemberRoleOwner,
			}, nil).Once()

		team, err := f.service.GetTeam(context.Background(), testAuthzUserID, testAuthzTeamID)
		require.NoError(t, err)
		assert.Equal(t, "member", team.Access)
		assert.Nil(t, team.Sharing)
	})

	t.Run("manager_shared gets access=manager_shared, manager permissions, and sharing summary", func(t *testing.T) {
		f := newShareReaderFixture(t)
		f.nonMember()
		f.team(false)
		f.orgMember(models.OrganizationRoleAdmin, models.OrganizationStatusActive)
		f.shares.EXPECT().HasReadAccess(mock.Anything, testAuthzOrgID, testAuthzTeamID, testAuthzUserID).
			Return(true, nil).Once()
		f.shares.EXPECT().GetForTeam(mock.Anything, testAuthzOrgID, testAuthzTeamID).
			Return(&models.TeamSharing{
				TeamID: testAuthzTeamID,
				Mode:   models.TeamSharingModeAll,
			}, nil).Once()

		team, err := f.service.GetTeam(context.Background(), testAuthzUserID, testAuthzTeamID)
		require.NoError(t, err)
		assert.Equal(t, "manager_shared", team.Access)
		assert.Equal(t, "manager", team.Role)
		assert.Equal(t, []string(authz.RolePermissionStrings(authz.RoleManager)), []string(team.Permissions))
		require.NotNil(t, team.Sharing)
		assert.Equal(t, models.TeamSharingModeAll, team.Sharing.Mode)
		assert.Equal(t, 0, team.Sharing.TargetCount)
	})

	t.Run("pure share reader can list team members without invitation status", func(t *testing.T) {
		f := newShareReaderFixture(t)
		f.nonMember()
		f.team(false)
		f.orgMember(models.OrganizationRoleMember, models.OrganizationStatusActive)
		f.shares.EXPECT().HasReadAccess(mock.Anything, testAuthzOrgID, testAuthzTeamID, testAuthzUserID).
			Return(true, nil).Once()
		f.members.EXPECT().GetByTeamID(mock.Anything, testAuthzTeamID).
			Return([]models.TeamMember{
				{UserID: testTeamOwnerID, Role: models.TeamMemberRoleOwner, CreatedAt: time.Now()},
			}, nil).Once()
		f.users.EXPECT().GetByID(mock.Anything, testTeamOwnerID).
			Return(&models.User{ID: testTeamOwnerID, Name: "Owner", Email: "owner@example.com"}, nil).Once()

		resp, err := f.service.GetTeamMembers(context.Background(), testAuthzUserID, testAuthzTeamID, 1, 100)
		require.NoError(t, err)
		require.Len(t, resp.Members, 1)
		assert.Equal(t, testTeamOwnerID, resp.Members[0].UserID)
		assert.Nil(t, resp.Members[0].InvitationStatus)
	})

	t.Run("pure share reader is forbidden from UpdateTeam (403, not 404)", func(t *testing.T) {
		f := newShareReaderFixture(t)
		f.nonMember()
		f.team(false)
		f.orgMember(models.OrganizationRoleMember, models.OrganizationStatusActive)
		f.shares.EXPECT().HasReadAccess(mock.Anything, testAuthzOrgID, testAuthzTeamID, testAuthzUserID).
			Return(true, nil).Once()

		name := "Renamed"
		_, err := f.service.UpdateTeam(context.Background(), testAuthzUserID, testAuthzTeamID,
			&models.UpdateTeamRequest{Name: &name})
		require.ErrorIs(t, err, ErrPermissionDenied)
		assert.NotErrorIs(t, err, ErrTeamNotFound)
	})

	t.Run("manager_shared updating team resolves access once and preserves access=manager_shared", func(t *testing.T) {
		f := newShareReaderFixture(t)
		f.nonMember()
		f.team(false)
		f.orgMember(models.OrganizationRoleAdmin, models.OrganizationStatusActive)
		f.shares.EXPECT().HasReadAccess(mock.Anything, testAuthzOrgID, testAuthzTeamID, testAuthzUserID).
			Return(true, nil).Once()
		f.teams.EXPECT().IsSlugTaken(mock.Anything, testAuthzOrgID, "new-name", testAuthzTeamID).
			Return(false, nil).Once()
		f.teams.EXPECT().Update(mock.Anything, mock.Anything).Return(nil).Once()

		name := "New Name"
		team, err := f.service.UpdateTeam(context.Background(), testAuthzUserID, testAuthzTeamID,
			&models.UpdateTeamRequest{Name: &name})
		require.NoError(t, err)
		assert.Equal(t, "manager_shared", team.Access)
		assert.Equal(t, "manager", team.Role)
	})

	t.Run("GetTeam propagates DB lookup error instead of returning team not found", func(t *testing.T) {
		f := newShareReaderFixture(t)
		f.nonMember()
		f.team(false)
		f.orgMember(models.OrganizationRoleMember, models.OrganizationStatusActive)
		errDB := stderrors.New("db down")
		f.shares.EXPECT().HasReadAccess(mock.Anything, testAuthzOrgID, testAuthzTeamID, testAuthzUserID).
			Return(false, errDB).Once()

		_, err := f.service.GetTeam(context.Background(), testAuthzUserID, testAuthzTeamID)
		require.ErrorIs(t, err, errDB)
		assert.NotContains(t, err.Error(), "not found")
	})

	t.Run("UpdateTeam propagates DB lookup error instead of downgrading access", func(t *testing.T) {
		f := newShareReaderFixture(t)
		f.nonMember()
		f.team(false)
		f.orgMember(models.OrganizationRoleAdmin, models.OrganizationStatusActive)
		errDB := stderrors.New("db down")
		f.shares.EXPECT().HasReadAccess(mock.Anything, testAuthzOrgID, testAuthzTeamID, testAuthzUserID).
			Return(false, errDB).Once()

		name := "New Name"
		_, err := f.service.UpdateTeam(context.Background(), testAuthzUserID, testAuthzTeamID,
			&models.UpdateTeamRequest{Name: &name})
		require.ErrorIs(t, err, errDB)
	})
}

func TestRelationService_ListByResource_ShareReader(t *testing.T) {
	tests := []struct {
		name      string
		access    TeamAccess
		wantAllow bool
	}{
		{"member", TeamAccess{UserID: relCaller, TeamID: relTeamID, Level: TeamAccessMember, Role: models.TeamMemberRoleMember}, true},
		{"pure share reader", TeamAccess{UserID: relCaller, TeamID: relTeamID, Level: TeamAccessShared}, true},
		{"manager + share reader", TeamAccess{UserID: relCaller, TeamID: relTeamID, Level: TeamAccessManagerShared, Role: authz.RoleManager}, true},
		{"pure manager (unshared)", TeamAccess{UserID: relCaller, TeamID: relTeamID, Level: TeamAccessManager, Role: authz.RoleManager}, false},
		{"stranger", TeamAccess{UserID: relCaller, TeamID: relTeamID, Level: TeamAccessNone}, false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo := mocks.NewMockRelationRepository(t)
			if tt.wantAllow {
				repo.EXPECT().ListByResource(mock.Anything, relTeamID, models.RelationResourceTypeArtifact, relFromID, 1, 20).
					Return([]models.RelatedResource{}, 0, nil).Once()
			}
			logger, _ := logtest.New()
			resolver := staticTeamAccessResolver{access: tt.access}
			svc := NewRelationService(repo, nil, NewAuthorizationService(resolver, logger), logger,
				WithRelationTeamAccess(resolver))

			resp, err := svc.ListByResource(context.Background(), relCaller, relTeamID,
				models.RelationResourceTypeArtifact, relFromID, 1, 20)
			if tt.wantAllow {
				require.NoError(t, err)
				require.NotNil(t, resp)
			} else {
				require.Error(t, err)
				assert.Contains(t, err.Error(), "user is not a member")
			}
		})
	}
}

type staticTeamAccessResolver struct {
	access TeamAccess
}

func (r staticTeamAccessResolver) ResolveTeamAccess(context.Context, string, string) (TeamAccess, error) {
	return r.access, nil
}

// ListTeams and ListTeamsInOrganization include shared teams (#1708).
func TestTeamService_ListTeams_IncludesSharedTeams(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)
	memberTeam := models.Team{
		ID: "team-member", OrganizationID: testAuthzOrgID, OwnerID: testTeamOwnerID,
		Name: "Product", Slug: "product", CreatedAt: now, UpdatedAt: now,
	}
	sharedTeam := models.Team{
		ID: "team-shared", OrganizationID: testAuthzOrgID, OwnerID: testTeamOwnerID,
		Name: "Platform Brain", Slug: "platform-brain", CreatedAt: now, UpdatedAt: now,
		Sharing: &models.TeamSharingSummary{Mode: models.TeamSharingModeAll}, // must be stripped
	}

	t.Run("ListTeams merges member and shared teams with distinct access and empty reader permissions", func(t *testing.T) {
		f := newShareReaderFixture(t)
		f.teams.EXPECT().ListByUserID(mock.Anything, testAuthzUserID, "", 20, 0).
			Return([]models.Team{memberTeam}, 1, nil).Once()
		f.members.EXPECT().GetByTeamAndUser(mock.Anything, "team-member", testAuthzUserID).
			Return(&models.TeamMember{TeamID: "team-member", UserID: testAuthzUserID, Role: models.TeamMemberRoleAdmin}, nil).Once()
		f.members.EXPECT().GetByTeamID(mock.Anything, "team-member").
			Return([]models.TeamMember{{UserID: testAuthzUserID}, {UserID: testTeamOwnerID}}, nil).Once()
		f.shares.EXPECT().ListSharedWithUser(mock.Anything, testAuthzUserID, "", 19, 0).
			Return([]models.Team{sharedTeam}, 1, nil).Once()
		f.members.EXPECT().GetByTeamID(mock.Anything, "team-shared").
			Return([]models.TeamMember{{UserID: testTeamOwnerID}}, nil).Once()

		resp, err := f.service.ListTeams(context.Background(), testAuthzUserID, 1, 20)
		require.NoError(t, err)
		assert.Equal(t, 2, resp.TotalCount)
		require.Len(t, resp.Teams, 2)

		assert.Equal(t, "team-member", resp.Teams[0].ID)
		assert.Equal(t, "member", resp.Teams[0].Access)
		assert.Equal(t, "admin", resp.Teams[0].Role)
		assert.Equal(t, []string(authz.RolePermissionStrings(models.TeamMemberRoleAdmin)), []string(resp.Teams[0].Permissions))
		assert.Equal(t, 2, resp.Teams[0].MemberCount)

		assert.Equal(t, "team-shared", resp.Teams[1].ID)
		assert.Equal(t, "shared", resp.Teams[1].Access)
		assert.Empty(t, resp.Teams[1].Role)
		assert.NotNil(t, resp.Teams[1].Permissions)
		assert.Empty(t, resp.Teams[1].Permissions)
		assert.Nil(t, resp.Teams[1].Sharing)
		assert.Equal(t, 1, resp.Teams[1].MemberCount)
	})

	t.Run("ListTeamsInOrganization scopes both queries and deduplicates member teams", func(t *testing.T) {
		f := newShareReaderFixture(t)
		f.teams.EXPECT().ListByUserID(mock.Anything, testAuthzUserID, testAuthzOrgID, 20, 0).
			Return([]models.Team{memberTeam}, 1, nil).Once()
		f.members.EXPECT().GetByTeamAndUser(mock.Anything, "team-member", testAuthzUserID).
			Return(&models.TeamMember{TeamID: "team-member", UserID: testAuthzUserID, Role: models.TeamMemberRoleOwner}, nil).Once()
		f.members.EXPECT().GetByTeamID(mock.Anything, "team-member").
			Return([]models.TeamMember{{UserID: testAuthzUserID}}, nil).Once()
		// Defense-in-depth: even if the share repo returned a team the user already belongs to,
		// ListTeamsInOrganization never duplicates it.
		f.shares.EXPECT().ListSharedWithUser(mock.Anything, testAuthzUserID, testAuthzOrgID, 19, 0).
			Return([]models.Team{memberTeam, sharedTeam}, 2, nil).Once()
		f.members.EXPECT().GetByTeamID(mock.Anything, "team-shared").
			Return([]models.TeamMember{{UserID: testTeamOwnerID}}, nil).Once()

		resp, err := f.service.ListTeamsInOrganization(context.Background(), testAuthzUserID, testAuthzOrgID, 1, 20)
		require.NoError(t, err)
		assert.Equal(t, 2, resp.TotalCount)
		require.Len(t, resp.Teams, 2)
		assert.Equal(t, "team-member", resp.Teams[0].ID)
		assert.Equal(t, "member", resp.Teams[0].Access)
		assert.Equal(t, "team-shared", resp.Teams[1].ID)
		assert.Equal(t, "shared", resp.Teams[1].Access)
	})

	t.Run("pagination across member and shared boundary", func(t *testing.T) {
		f := newShareReaderFixture(t)
		m1 := models.Team{ID: "m1", OrganizationID: testAuthzOrgID, Name: "M1"}
		m2 := models.Team{ID: "m2", OrganizationID: testAuthzOrgID, Name: "M2"}
		s1 := models.Team{ID: "s1", OrganizationID: testAuthzOrgID, Name: "S1"}
		s2 := models.Team{ID: "s2", OrganizationID: testAuthzOrgID, Name: "S2"}
		s3 := models.Team{ID: "s3", OrganizationID: testAuthzOrgID, Name: "S3"}

		// Page 1 (size 3): 2 member + 1 shared.
		f.teams.EXPECT().ListByUserID(mock.Anything, testAuthzUserID, "", 3, 0).
			Return([]models.Team{m1, m2}, 2, nil).Once()
		for _, id := range []string{"m1", "m2"} {
			f.members.EXPECT().GetByTeamAndUser(mock.Anything, id, testAuthzUserID).
				Return(&models.TeamMember{TeamID: id, UserID: testAuthzUserID, Role: models.TeamMemberRoleMember}, nil).Once()
			f.members.EXPECT().GetByTeamID(mock.Anything, id).Return([]models.TeamMember{{UserID: testAuthzUserID}}, nil).Once()
		}
		f.shares.EXPECT().ListSharedWithUser(mock.Anything, testAuthzUserID, "", 1, 0).
			Return([]models.Team{s1}, 3, nil).Once()
		f.members.EXPECT().GetByTeamID(mock.Anything, "s1").Return([]models.TeamMember{{UserID: testTeamOwnerID}}, nil).Once()

		page1, err := f.service.ListTeams(context.Background(), testAuthzUserID, 1, 3)
		require.NoError(t, err)
		assert.Equal(t, 5, page1.TotalCount)
		require.Len(t, page1.Teams, 3)
		assert.Equal(t, []string{"m1", "m2", "s1"}, []string{page1.Teams[0].ID, page1.Teams[1].ID, page1.Teams[2].ID})
		assert.Equal(t, "shared", page1.Teams[2].Access)

		// Page 2 (size 3, offset 3): 0 member, shared offset = 3 - 2 = 1 -> s2, s3.
		f.teams.EXPECT().ListByUserID(mock.Anything, testAuthzUserID, "", 3, 3).
			Return(nil, 2, nil).Once()
		f.shares.EXPECT().ListSharedWithUser(mock.Anything, testAuthzUserID, "", 3, 1).
			Return([]models.Team{s2, s3}, 3, nil).Once()
		f.members.EXPECT().GetByTeamID(mock.Anything, "s2").Return([]models.TeamMember{{UserID: testTeamOwnerID}}, nil).Once()
		f.members.EXPECT().GetByTeamID(mock.Anything, "s3").Return([]models.TeamMember{{UserID: testTeamOwnerID}}, nil).Once()

		page2, err := f.service.ListTeams(context.Background(), testAuthzUserID, 2, 3)
		require.NoError(t, err)
		assert.Equal(t, 5, page2.TotalCount)
		require.Len(t, page2.Teams, 2)
		assert.Equal(t, []string{"s2", "s3"}, []string{page2.Teams[0].ID, page2.Teams[1].ID})
		assert.Equal(t, "shared", page2.Teams[0].Access)
		assert.Equal(t, "shared", page2.Teams[1].Access)
	})

	t.Run("page full of member teams still counts shared teams without fetching shared rows", func(t *testing.T) {
		f := newShareReaderFixture(t)
		f.teams.EXPECT().ListByUserID(mock.Anything, testAuthzUserID, "", 1, 0).
			Return([]models.Team{memberTeam}, 2, nil).Once()
		f.members.EXPECT().GetByTeamAndUser(mock.Anything, "team-member", testAuthzUserID).
			Return(&models.TeamMember{TeamID: "team-member", UserID: testAuthzUserID, Role: models.TeamMemberRoleMember}, nil).Once()
		f.members.EXPECT().GetByTeamID(mock.Anything, "team-member").
			Return([]models.TeamMember{{UserID: testAuthzUserID}}, nil).Once()
		f.shares.EXPECT().ListSharedWithUser(mock.Anything, testAuthzUserID, "", 0, 0).
			Return([]models.Team{}, 4, nil).Once()

		resp, err := f.service.ListTeams(context.Background(), testAuthzUserID, 1, 1)
		require.NoError(t, err)
		assert.Equal(t, 6, resp.TotalCount)
		require.Len(t, resp.Teams, 1)
		assert.Equal(t, "team-member", resp.Teams[0].ID)
	})

	t.Run("credential bound to org A scopes shared lookup to org A and refuses org B without querying", func(t *testing.T) {
		f := newShareReaderFixture(t)
		boundCtx := contextkeys.WithCredentialOrganization(context.Background(), testAuthzOrgID)

		// Unqualified ListTeams passes bound org to both repos.
		f.teams.EXPECT().ListByUserID(mock.Anything, testAuthzUserID, testAuthzOrgID, 20, 0).
			Return(nil, 0, nil).Once()
		f.shares.EXPECT().ListSharedWithUser(mock.Anything, testAuthzUserID, testAuthzOrgID, 20, 0).
			Return([]models.Team{sharedTeam}, 1, nil).Once()
		f.members.EXPECT().GetByTeamID(mock.Anything, "team-shared").
			Return([]models.TeamMember{{UserID: testTeamOwnerID}}, nil).Once()

		resp, err := f.service.ListTeams(boundCtx, testAuthzUserID, 1, 20)
		require.NoError(t, err)
		require.Len(t, resp.Teams, 1)
		assert.Equal(t, "shared", resp.Teams[0].Access)

		// Requesting another organization returns empty without hitting either repo.
		otherResp, err := f.service.ListTeamsInOrganization(boundCtx, testAuthzUserID, "other-org-id", 1, 20)
		require.NoError(t, err)
		assert.Empty(t, otherResp.Teams)
		assert.Zero(t, otherResp.TotalCount)
	})

	t.Run("shared repository error propagates", func(t *testing.T) {
		f := newShareReaderFixture(t)
		errDB := stderrors.New("shares db down")
		f.teams.EXPECT().ListByUserID(mock.Anything, testAuthzUserID, "", 20, 0).
			Return(nil, 0, nil).Once()
		f.shares.EXPECT().ListSharedWithUser(mock.Anything, testAuthzUserID, "", 20, 0).
			Return(nil, 0, errDB).Once()

		_, err := f.service.ListTeams(context.Background(), testAuthzUserID, 1, 20)
		require.ErrorIs(t, err, errDB)
	})
}
