package services

import (
	"context"
	"errors"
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

const orgTeamsCaller = "caller"

// newOrgTeamsService has orgTeamsCaller in testOrganizationID as role; an empty
// role is no membership.
func newOrgTeamsService(t *testing.T, role models.OrganizationRole) (*TeamService, *mocks.MockTeamRepository) {
	t.Helper()
	orgs := mocks.NewMockOrganizationRepository(t)
	member, err := &models.OrganizationMember{Role: role}, error(nil)
	organizations := []models.UserOrganization{{Organization: models.Organization{ID: testOrganizationID}, Role: role}}
	if role == "" {
		member, err = nil, repositories.ErrOrganizationMemberNotFound
		organizations = []models.UserOrganization{}
	}
	orgs.EXPECT().GetMember(mock.Anything, testOrganizationID, orgTeamsCaller).Return(member, err).Maybe()
	orgs.EXPECT().ListForUser(mock.Anything, orgTeamsCaller).Return(organizations, nil).Maybe()
	teams := mocks.NewMockTeamRepository(t)
	teams.EXPECT().IsSlugTaken(mock.Anything, testOrganizationID, mock.Anything, "").Return(false, nil).Maybe()
	logger, _ := logtest.New()
	return NewTeamService(orgs, teams, nil, nil, nil, logger,
		WithOrganizationAuthorizer(NewOrganizationAuthorizationService(orgs, nil))), teams
}

func TestCreateTeam_AdminNamesAnotherOwner(t *testing.T) {
	for _, organizationID := range []string{"", testOrganizationID} {
		service, teams := newOrgTeamsService(t, models.OrganizationRoleAdmin)
		teams.EXPECT().Create(mock.Anything, mock.MatchedBy(func(team *models.Team) bool {
			return team.OwnerID == "someone" && team.OrganizationID == testOrganizationID
		})).Return(nil).Once()

		team, err := service.CreateTeam(context.Background(), orgTeamsCaller, &models.CreateTeamRequest{
			Name: "Platform", OwnerID: "someone", OrganizationID: organizationID,
		})
		require.NoError(t, err)
		assert.Equal(t, "someone", team.OwnerID)
		assert.Equal(t, string(authz.RoleManager), team.Role, "the creator is not in the team")
		assert.Equal(t, authz.RolePermissionStrings(authz.RoleManager), []string(team.Permissions))
	}
}

func TestCreateTeam_NamingYourselfIsOwning(t *testing.T) {
	service, teams := newOrgTeamsService(t, models.OrganizationRoleOwner)
	teams.EXPECT().Create(mock.Anything, mock.Anything).Return(nil).Once()
	team, err := service.CreateTeam(context.Background(), orgTeamsCaller,
		&models.CreateTeamRequest{Name: "Platform", OwnerID: orgTeamsCaller})
	require.NoError(t, err)
	assert.Equal(t, string(models.TeamMemberRoleOwner), team.Role)
}

// The strict team mock fails if any of these writes a team.
func TestCreateTeam_Refusals(t *testing.T) {
	create := func(service *TeamService, organizationID string) error {
		_, err := service.CreateTeam(context.Background(), orgTeamsCaller,
			&models.CreateTeamRequest{Name: "Platform", OrganizationID: organizationID})
		return err
	}

	for _, organizationID := range []string{"", testOrganizationID} {
		service, _ := newOrgTeamsService(t, models.OrganizationRoleMember)
		err := create(service, organizationID)
		require.ErrorIs(t, err, ErrPermissionDenied)
		require.NotErrorIs(t, err, ErrOrganizationNotFound)

		service, _ = newOrgTeamsService(t, "")
		require.ErrorIs(t, create(service, organizationID), ErrOrganizationNotFound)
	}

	service, teams := newOrgTeamsService(t, models.OrganizationRoleAdmin)
	teams.EXPECT().Create(mock.Anything, mock.Anything).Return(repositories.ErrOrganizationMemberNotFound).Once()
	require.ErrorIs(t, create(service, ""), repositories.ErrOrganizationMemberNotFound, "the owner is not a member")

	service.orgAuthz = nil
	require.ErrorIs(t, create(service, ""), ErrPermissionDenied, "without an authorizer")
}

func TestCreateTeam_SeveralOrganizationsNeedAChoice(t *testing.T) {
	orgs := mocks.NewMockOrganizationRepository(t)
	orgs.EXPECT().ListForUser(mock.Anything, orgTeamsCaller).Return(make([]models.UserOrganization, 2), nil).Once()
	logger, _ := logtest.New()
	service := NewTeamService(orgs, nil, nil, nil, nil, logger)
	_, err := service.CreateTeam(context.Background(), orgTeamsCaller, &models.CreateTeamRequest{Name: "Platform"})
	require.ErrorIs(t, err, ErrOrganizationRequired)
}

func TestListOrganizationTeams(t *testing.T) {
	filter := repositories.OrganizationTeamFilter{Limit: 20}
	for role, want := range map[models.OrganizationRole]error{
		models.OrganizationRoleOwner: nil, models.OrganizationRoleAdmin: nil,
		models.OrganizationRoleMember: ErrPermissionDenied, "": ErrOrganizationNotFound,
	} {
		t.Run("role "+string(role), func(t *testing.T) {
			service, teams := newOrgTeamsService(t, role)
			if want == nil {
				teams.EXPECT().ListByOrganization(mock.Anything, testOrganizationID, orgTeamsCaller, filter).
					Return([]models.OrganizationTeam{{Name: "Platform"}}, 1, nil).Once()
			}
			got, total, err := service.ListOrganizationTeams(
				context.Background(), orgTeamsCaller, testOrganizationID, filter)
			require.ErrorIs(t, err, want)
			if want == nil {
				assert.Len(t, got, 1)
				assert.Equal(t, 1, total)
			}
		})
	}
}

func TestListOrganizationTeams_PermissionsFollowTheCallersRole(t *testing.T) {
	filter := repositories.OrganizationTeamFilter{Limit: 20}
	service, teams := newOrgTeamsService(t, models.OrganizationRoleAdmin)
	teams.EXPECT().ListByOrganization(mock.Anything, testOrganizationID, orgTeamsCaller, filter).
		Return([]models.OrganizationTeam{
			{Name: "owned", CallerRole: models.TeamMemberRoleOwner},
			{Name: "admin", CallerRole: models.TeamMemberRoleAdmin},
			{Name: "member", CallerRole: models.TeamMemberRoleMember},
			{Name: "not in it"},
		}, 4, nil).Once()

	got, _, err := service.ListOrganizationTeams(context.Background(), orgTeamsCaller, testOrganizationID, filter)
	require.NoError(t, err)
	require.Len(t, got, 4)

	owned, admin, member, outside := got[0].Permissions, got[1].Permissions, got[2].Permissions, got[3].Permissions
	assert.Equal(t, authz.RolePermissionStrings(models.TeamMemberRoleOwner), owned)
	assert.Contains(t, owned, authz.TeamUpdate.String())
	assert.Contains(t, owned, authz.TeamDelete.String())
	assert.Equal(t, authz.RolePermissionStrings(models.TeamMemberRoleAdmin), admin)
	assert.Contains(t, admin, authz.TeamUpdate.String())
	assert.NotContains(t, admin, authz.TeamDelete.String())
	assert.Equal(t, authz.RolePermissionStrings(models.TeamMemberRoleMember), member)
	assert.NotContains(t, member, authz.TeamUpdate.String())
	assert.NotContains(t, member, authz.TeamDelete.String())
	assert.Equal(t, authz.RolePermissionStrings(authz.RoleManager), outside, "a caller not in the team manages it")
}

func TestListOrganizationTeams_RepositoryError(t *testing.T) {
	filter := repositories.OrganizationTeamFilter{Limit: 20}
	service, teams := newOrgTeamsService(t, models.OrganizationRoleOwner)
	boom := errors.New("boom")
	teams.EXPECT().ListByOrganization(mock.Anything, testOrganizationID, orgTeamsCaller, filter).
		Return(nil, 0, boom).Once()
	_, _, err := service.ListOrganizationTeams(context.Background(), orgTeamsCaller, testOrganizationID, filter)
	require.ErrorIs(t, err, boom)
}

func TestOrganizationToCreateIn_LeavesOutSuspendedOnes(t *testing.T) {
	suspended := models.UserOrganization{Organization: models.Organization{
		ID: "closed", Status: models.OrganizationStatusSuspended,
	}}
	open := models.UserOrganization{Organization: models.Organization{ID: "open", Status: models.OrganizationStatusActive}}
	orgs := mocks.NewMockOrganizationRepository(t)
	orgs.EXPECT().ListForUser(mock.Anything, orgTeamsCaller).
		Return([]models.UserOrganization{suspended, open}, nil).Once()
	got, err := organizationToCreateIn(context.Background(), orgs, orgTeamsCaller, "")
	require.NoError(t, err)
	assert.Equal(t, "open", got)
}
