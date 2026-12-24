package server

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	mcpauth "github.com/modelcontextprotocol/go-sdk/auth"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/vibexp/vibexp/internal/container"
	"github.com/vibexp/vibexp/internal/contextkeys"
	"github.com/vibexp/vibexp/internal/models"
	"github.com/vibexp/vibexp/internal/repositories"
	"github.com/vibexp/vibexp/internal/services"
	"github.com/vibexp/vibexp/internal/services/mocks"
)

func TestResolveTeam_AsksOnlyForTheConnectionsOrganization(t *testing.T) {
	srv, m := newWorkspaceTestServer(t)
	ctx := contextkeys.WithCredentialOrganization(context.Background(), secondTestOrgID)

	_, errResult := srv.resolveTeam(ctx, testMemberUserID, testTeamSlug)

	require.Nil(t, errResult)
	m.teams.AssertCalled(t, "ResolveByIdentifier", mock.Anything, testMemberUserID, secondTestOrgID, testTeamSlug)

	_, errResult = srv.resolveTeam(
		contextkeys.WithCredentialOrganization(context.Background(), ""), testMemberUserID, testTeamSlug)
	require.NotNil(t, errResult, "a credential without an organization reaches nothing")
	assertGenericAccessDenied(t, errResult)
	m.teams.AssertNumberOfCalls(t, "ResolveByIdentifier", 1)
}

func TestWorkspace_StaysInTheConnectionsOrganization(t *testing.T) {
	ctx := contextkeys.WithCredentialOrganization(context.Background(), secondTestOrgID)
	srv, m := newWorkspaceTestServer(t)
	m.projects.On("CountsByTeamIDs", mock.Anything, mock.Anything).Return(map[string]int{}, nil).Maybe()
	m.teams.On("ListByUserID", mock.Anything, testMemberUserID, secondTestOrgID, 10, 0).
		Return([]models.Team{}, 0, nil).Once()
	m.teams.On("SearchTeams", mock.Anything, testMemberUserID, secondTestOrgID, "acme", 10).
		Return([]models.TeamSearchResult{}, nil).Once()
	m.projects.On("SearchProjects", mock.Anything, testMemberUserID,
		repositories.ProjectSearchFilters{Query: "acme", OrganizationID: secondTestOrgID, Limit: 10}).
		Return([]models.ProjectSearchResult{{Project: models.Project{ID: "p", TeamID: testTeamUUID}}}, nil).Once()
	m.teams.On("ListByUserID", mock.Anything, testMemberUserID, secondTestOrgID, workspaceTeamLookupLimit, 0).
		Return([]models.Team{memberTeam()}, 1, nil).Once()

	for _, params := range []*ListTeamsAndProjectsParams{{}, {Query: "acme"}} {
		result, _, err := srv.listTeamsAndProjects(ctx, nil, params, testMemberUserID)
		require.NoError(t, err)
		assert.False(t, result.IsError)
	}

	result, _, err := srv.listTeamsAndProjects(contextkeys.WithCredentialOrganization(context.Background(), ""),
		nil, &ListTeamsAndProjectsParams{}, testMemberUserID)
	require.NoError(t, err)
	assert.True(t, result.IsError)
}

type getUserContainer struct {
	*TestContainer
	organizations services.OrganizationServiceInterface
}

func (c getUserContainer) OrganizationService() services.OrganizationServiceInterface {
	return c.organizations
}

func TestGetUserWithUser_NamesTheOrganization(t *testing.T) {
	ctx := contextkeys.WithCredentialOrganization(context.Background(), secondTestOrgID)
	user := buildFixtureUser()
	for name, tc := range map[string]struct {
		teamOrganization string
		lookupErr        error
		wantDefaultTeam  bool
	}{
		"default team inside":  {teamOrganization: secondTestOrgID, wantDefaultTeam: true},
		"default team outside": {teamOrganization: defaultTestOrgID},
		"lookup fails":         {teamOrganization: secondTestOrgID, lookupErr: assert.AnError},
	} {
		t.Run(name, func(t *testing.T) {
			srv, m := newWorkspaceTestServer(t)
			auth := mocks.NewMockAuthServiceInterface(t)
			auth.On("GetUserByID", mock.Anything, user.ID).Return(user, nil)
			m.teams.On("GetByID", mock.Anything, *user.DefaultTeamID).
				Return(&models.Team{ID: *user.DefaultTeamID, OrganizationID: tc.teamOrganization}, nil)
			organizations := mocks.NewMockOrganizationServiceInterface(t)
			organizations.On("GetForUser", mock.Anything, user.ID, secondTestOrgID).Return(&models.UserOrganization{
				Organization: models.Organization{ID: secondTestOrgID, Name: "Second", Slug: "second"},
			}, tc.lookupErr)
			srv.container = getUserContainer{
				&TestContainer{AuthServiceMock: auth, TeamRepositoryMock: m.teams}, organizations,
			}

			result, structured, err := srv.getUserWithUser(ctx, nil, &GetUserParams{}, user.ID)

			require.NoError(t, err)
			require.Equal(t, tc.lookupErr != nil, result.IsError)
			if tc.lookupErr != nil {
				return
			}
			info, ok := structured.(*models.UserBasicInfo)
			require.True(t, ok)
			assert.Equal(t, &models.UserBasicOrganization{ID: secondTestOrgID, Name: "Second", Slug: "second"}, info.Organization)
			assert.Equal(t, tc.wantDefaultTeam, info.DefaultTeamID != nil)
		})
	}
}

type mcpSessionContainer struct {
	container.Container
	teams services.TeamServiceInterface
}

func (c mcpSessionContainer) TeamService() services.TeamServiceInterface { return c.teams }

// The tools of a session keep the organization of the request that opened it, so a
// token for another organization must not be able to continue it.
func TestMCPSession_BelongsToOneOrganization(t *testing.T) {
	srv := newMCPOAuthTestServer(t, "")
	teams := mocks.NewMockTeamServiceInterface(t)
	teams.On("ListTeams", mock.Anything, mock.Anything, mock.Anything, mock.Anything).
		Return(&models.TeamListResponse{}, nil)
	srv.container = mcpSessionContainer{mcpContainerWithUser(t, models.UserStatusActive), teams}
	// The bearer token is the organization it is bound to.
	verify := func(ctx context.Context, token string, r *http.Request) (*mcpauth.TokenInfo, error) {
		info, err := mcpFixedTokenVerifier(ctx, token, r)
		if err == nil {
			info.Extra = map[string]any{"organization_id": token}
		}
		return info, err
	}
	ts := httptest.NewServer(mcpauth.RequireBearerToken(verify, nil)(
		srv.mcpTokenContextMiddleware(srv.createMCPHandlerCommon())))
	t.Cleanup(ts.Close)
	client := func(organizationID string) *mcpSessionTestClient {
		return &mcpSessionTestClient{t: t, url: ts.URL, client: &http.Client{Transport: bearerTransport(organizationID)}}
	}
	first, second := client(defaultTestOrgID), client(secondTestOrgID)
	session := first.openSession()
	t.Cleanup(first.deleteSessions)

	status, _ := second.post(session, mcpToolsListBody)
	assert.Equal(t, http.StatusForbidden, status)
	status, _ = first.post(session, mcpToolsListBody)
	assert.Equal(t, http.StatusOK, status)
}

type bearerTransport string

func (b bearerTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.Header.Set("Authorization", "Bearer "+string(b))
	return http.DefaultTransport.RoundTrip(r)
}
