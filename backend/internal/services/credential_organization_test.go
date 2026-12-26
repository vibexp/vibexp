package services

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/vibexp/vibexp/internal/authz"
	"github.com/vibexp/vibexp/internal/contextkeys"
	"github.com/vibexp/vibexp/internal/models"
	"github.com/vibexp/vibexp/internal/repositories"
	"github.com/vibexp/vibexp/internal/repositories/mocks"
)

const (
	boundOrgID = "org-bound"
	otherOrgID = "org-other"
)

func boundContext() context.Context {
	return contextkeys.WithCredentialOrganization(context.Background(), boundOrgID)
}

// The user is a member of both organizations throughout: only the credential
// keeps them apart.
func TestCredentialOrganization_TeamAccess(t *testing.T) {
	for name, tc := range map[string]struct {
		ctx            context.Context
		organizationID string
		want           TeamAccessLevel
	}{
		"session reaches any organization": {context.Background(), otherOrgID, TeamAccessMember},
		"key reaches its own":              {boundContext(), boundOrgID, TeamAccessMember},
		"key does not reach another":       {boundContext(), otherOrgID, TeamAccessNone},
		"key without an organization reaches nothing": {
			contextkeys.WithCredentialOrganization(context.Background(), ""), "", TeamAccessNone,
		},
	} {
		t.Run(name, func(t *testing.T) {
			members := mocks.NewMockTeamMemberRepository(t)
			members.EXPECT().GetByTeamAndUser(mock.Anything, "team", "user").Return(&models.TeamMember{
				OrganizationID: tc.organizationID, OrganizationStatus: models.OrganizationStatusActive,
				Role: models.TeamMemberRoleOwner,
			}, nil)
			access, err := NewTeamAccessResolver(members).ResolveTeamAccess(tc.ctx, "user", "team")
			require.NoError(t, err)
			assert.Equal(t, tc.want, access.Level)
		})
	}

	t.Run("nor does it manage a team of another", func(t *testing.T) {
		members, teams := mocks.NewMockTeamMemberRepository(t), mocks.NewMockTeamRepository(t)
		members.EXPECT().GetByTeamAndUser(mock.Anything, "team", "user").Return(nil, repositories.ErrTeamMemberNotFound)
		teams.EXPECT().GetByID(mock.Anything, "team").Return(&models.Team{ID: "team", OrganizationID: otherOrgID}, nil)
		resolver := NewTeamAccessResolver(members, WithTeamManagers(teams, mocks.NewMockOrganizationRepository(t)))
		access, err := resolver.ResolveTeamAccess(boundContext(), "user", "team")
		require.NoError(t, err)
		assert.Equal(t, TeamAccessNone, access.Level)
	})
}

func TestCredentialOrganization_OrganizationAccess(t *testing.T) {
	orgs := mocks.NewMockOrganizationRepository(t)
	orgs.EXPECT().ListForUser(mock.Anything, "user").RunAndReturn(
		func(context.Context, string) ([]models.UserOrganization, error) {
			return []models.UserOrganization{
				{Organization: models.Organization{ID: otherOrgID}}, {Organization: models.Organization{ID: boundOrgID}},
			}, nil
		})

	// No GetMember is expected: the refusal does not depend on membership.
	_, err := NewOrganizationAuthorizationService(orgs, nil).
		Authorize(boundContext(), "user", otherOrgID, authz.OrganizationUpdate)
	require.ErrorIs(t, err, ErrOrganizationNotFound)
	require.ErrorIs(t, err, ErrPermissionDenied)

	service := NewOrganizationService(orgs)
	_, err = service.GetForUser(boundContext(), "user", otherOrgID)
	require.ErrorIs(t, err, ErrOrganizationNotFound)

	listed, err := service.ListForUser(boundContext(), "user")
	require.NoError(t, err)
	require.Len(t, listed, 1)
	assert.Equal(t, boundOrgID, listed[0].ID)
	listed, err = service.ListForUser(context.Background(), "user")
	require.NoError(t, err)
	assert.Len(t, listed, 2)
}

func TestCredentialOrganization_CreateIn(t *testing.T) {
	member := func(ids ...string) *mocks.MockOrganizationRepository {
		orgs := mocks.NewMockOrganizationRepository(t)
		var of []models.UserOrganization
		for _, id := range ids {
			of = append(of, models.UserOrganization{Organization: models.Organization{ID: id}})
		}
		orgs.EXPECT().ListForUser(mock.Anything, "user").Return(of, nil).Maybe()
		return orgs
	}
	for name, tc := range map[string]struct {
		ctx       context.Context
		orgs      *mocks.MockOrganizationRepository
		requested string
		want      string
		wantErr   error
	}{
		"the only organization":           {context.Background(), member(otherOrgID), "", otherOrgID, nil},
		"several, none named":             {context.Background(), member(boundOrgID, otherOrgID), "", "", ErrOrganizationRequired},
		"none at all":                     {context.Background(), member(), "", "", ErrOrganizationNotFound},
		"several, one named":              {context.Background(), member(boundOrgID, otherOrgID), otherOrgID, otherOrgID, nil},
		"a key defaults to its own":       {boundContext(), member(boundOrgID, otherOrgID), "", boundOrgID, nil},
		"a key cannot name another":       {boundContext(), member(boundOrgID, otherOrgID), otherOrgID, "", ErrOrganizationNotFound},
		"a key may name its organization": {boundContext(), member(boundOrgID, otherOrgID), boundOrgID, boundOrgID, nil},
	} {
		t.Run(name, func(t *testing.T) {
			got, err := organizationToCreateIn(tc.ctx, tc.orgs, "user", tc.requested)
			require.ErrorIs(t, err, tc.wantErr)
			assert.Equal(t, tc.want, got)
		})
	}
}

func TestCredentialOrganization_APIKeys(t *testing.T) {
	keys := mocks.NewMockAPIKeyRepository(t)
	keys.EXPECT().GetByUserID(mock.Anything, "user").RunAndReturn(
		func(context.Context, string) ([]models.APIKey, error) {
			return []models.APIKey{{ID: "mine", OrganizationID: boundOrgID}, {ID: "other", OrganizationID: otherOrgID}}, nil
		})
	service := NewAPIKeyService(keys, nil, nil)

	listed, err := service.GetAPIKeysByUserID(boundContext(), "user")
	require.NoError(t, err)
	require.Len(t, listed, 1)
	assert.Equal(t, "mine", listed[0].ID)

	// No Delete is expected for the other organization's key.
	require.ErrorIs(t, service.DeleteAPIKey(boundContext(), "user", "other"), repositories.ErrAPIKeyNotFound)

	keys.EXPECT().Delete(mock.Anything, "user", "mine").Return(nil).Once()
	require.NoError(t, service.DeleteAPIKey(boundContext(), "user", "mine"))
	keys.EXPECT().Delete(mock.Anything, "user", "other").Return(nil).Once()
	require.NoError(t, service.DeleteAPIKey(context.Background(), "user", "other"), "a session manages every key")
}

func TestGenerateAPIKey_NotAMemberOfTheOrganization(t *testing.T) {
	keys := mocks.NewMockAPIKeyRepository(t)
	keys.EXPECT().GetValidIntegrationCodes(mock.Anything).Return([]string{"cli"}, nil)
	keys.EXPECT().Create(mock.Anything, mock.MatchedBy(func(k *models.APIKey) bool { return k.OrganizationID == otherOrgID })).
		Return(repositories.ErrOrganizationMemberNotFound)
	_, _, err := NewAPIKeyService(keys, nil, nil).
		GenerateAPIKey(context.Background(), "user", otherOrgID, "k", []string{"cli"})
	require.ErrorIs(t, err, ErrOrganizationNotFound)
}

func TestCredentialOrganization_Teams(t *testing.T) {
	teams, members := mocks.NewMockTeamRepository(t), mocks.NewMockTeamMemberRepository(t)
	teams.EXPECT().GetByID(mock.Anything, "team").Return(&models.Team{ID: "team", OrganizationID: otherOrgID}, nil)
	teams.EXPECT().ListByUserID(mock.Anything, "user", boundOrgID, 20, 0).Return(nil, 0, nil).Once()
	service := &TeamService{teamRepo: teams, teamMemberRepo: members}

	// No membership lookup is expected: the refusal does not depend on it.
	_, err := service.GetTeam(boundContext(), "user", "team")
	require.EqualError(t, err, "team not found")

	_, err = service.ListTeams(boundContext(), "user", 1, 20)
	require.NoError(t, err)

	teams.EXPECT().ListByUserID(mock.Anything, "user", boundOrgID, 20, 0).
		Return([]models.Team{}, 7, nil).Once()
	list, err := service.ListTeamsInOrganization(boundContext(), "user", boundOrgID, 1, 20)
	require.NoError(t, err)
	assert.Equal(t, 7, list.TotalCount)

	// Another organization: empty, and the strict mock fails on any query.
	list, err = service.ListTeamsInOrganization(boundContext(), "user", otherOrgID, 2, 10)
	require.NoError(t, err)
	assert.Equal(t, &models.TeamListResponse{Page: 2, PageSize: 10}, list)

	// A browser session is not bound.
	teams.EXPECT().ListByUserID(mock.Anything, "user", otherOrgID, 20, 0).Return(nil, 0, nil).Once()
	_, err = service.ListTeamsInOrganization(context.Background(), "user", otherOrgID, 1, 20)
	require.NoError(t, err)

	_, err = service.ListTeamsInOrganization(context.Background(), "user", "", 1, 20)
	require.ErrorIs(t, err, ErrOrganizationNotFound)
}

// The member list needs no permission, so it checks the credential itself.
func TestCredentialOrganization_MemberList(t *testing.T) {
	// No repository call is expected: the refusal comes first.
	service := &OrganizationMemberService{organizations: mocks.NewMockOrganizationRepository(t)}
	_, _, err := service.ListMembers(boundContext(), "user", otherOrgID, repositories.OrganizationMemberFilter{})
	require.ErrorIs(t, err, ErrOrganizationNotFound)
}

// Someone without access to a team cannot tell it from one that does not exist.
// A member without the needed role is told that the role is the reason.
func TestTeamWrites_WithoutAccess(t *testing.T) {
	name := "New name"
	for operation, call := range map[string]func(*TeamService, context.Context, string) error{
		"update": func(s *TeamService, ctx context.Context, team string) error {
			_, err := s.UpdateTeam(ctx, "user", team, &models.UpdateTeamRequest{Name: &name})
			return err
		},
		"delete": func(s *TeamService, ctx context.Context, team string) error { return s.DeleteTeam(ctx, "user", team) },
		"add members": func(s *TeamService, ctx context.Context, team string) error {
			_, err := s.AddTeamMembers(ctx, "user", team, []string{"other"}, models.TeamMemberRoleMember)
			return err
		},
		"remove member": func(s *TeamService, ctx context.Context, team string) error {
			return s.RemoveTeamMember(ctx, "user", team, "other")
		},
		"change role": func(s *TeamService, ctx context.Context, team string) error {
			_, err := s.UpdateMemberRole(ctx, "user", team, "other", models.TeamMemberRoleAdmin)
			return err
		},
		"transfer": func(s *TeamService, ctx context.Context, team string) error {
			_, err := s.TransferOwnership(ctx, "user", team, "other")
			return err
		},
	} {
		t.Run(operation, func(t *testing.T) {
			teams, members := mocks.NewMockTeamRepository(t), mocks.NewMockTeamMemberRepository(t)
			teams.EXPECT().GetByID(mock.Anything, "unknown").Return(nil, repositories.ErrTeamNotFound)
			teams.EXPECT().GetByID(mock.Anything, "team").Return(&models.Team{ID: "team", OrganizationID: otherOrgID}, nil)
			members.EXPECT().GetByTeamAndUser(mock.Anything, "team", "user").Return(&models.TeamMember{
				OrganizationID: otherOrgID, OrganizationStatus: models.OrganizationStatusActive,
				Role: models.TeamMemberRoleMember,
			}, nil)
			service := &TeamService{
				teamRepo: teams, teamMemberRepo: members,
				authz: NewAuthorizationService(NewTeamAccessResolver(members), nil),
			}

			unknown := call(service, boundContext(), "unknown")
			require.ErrorIs(t, unknown, ErrTeamNotFound)
			assert.Equal(t, unknown, call(service, boundContext(), "team"))
			assert.ErrorIs(t, call(service, context.Background(), "team"), ErrPermissionDenied)
		})
	}
}
