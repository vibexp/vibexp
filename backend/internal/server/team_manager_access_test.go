package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/vibexp/vibexp/internal/authz"
	"github.com/vibexp/vibexp/internal/models"
	"github.com/vibexp/vibexp/internal/repositories"
	repomocks "github.com/vibexp/vibexp/internal/repositories/mocks"
	"github.com/vibexp/vibexp/internal/services"
	"github.com/vibexp/vibexp/internal/services/mocks"
)

// An organization owner or admin manages teams they are not in, without seeing
// what those teams wrote (#1744). These tests run the real routes and the real
// TeamAccessResolver for every classified operation and tool.

const managedOrgID = "550e8400-e29b-41d4-a716-446655440aaa"

// managedTeamAccess resolves testMemberUserID's access to testTeamUUID, a team
// they are not a member of, from their role in its organization.
func managedTeamAccess(t *testing.T, role models.OrganizationRole, team models.Team) services.TeamAccessResolver {
	t.Helper()
	members := repomocks.NewMockTeamMemberRepository(t)
	members.EXPECT().GetByTeamAndUser(mock.Anything, mock.Anything, testMemberUserID).
		Return(nil, repositories.ErrTeamMemberNotFound).Maybe()
	teams := repomocks.NewMockTeamRepository(t)
	teams.EXPECT().GetByID(mock.Anything, testTeamUUID).Return(&team, nil).Maybe()
	organizations := repomocks.NewMockOrganizationRepository(t)
	organizations.EXPECT().GetMember(mock.Anything, managedOrgID, testMemberUserID).
		Return(&models.OrganizationMember{Role: role}, nil).Maybe()
	organizations.EXPECT().GetByID(mock.Anything, managedOrgID).
		Return(&models.Organization{ID: managedOrgID, Status: models.OrganizationStatusActive}, nil).Maybe()
	return services.NewTeamAccessResolver(members, services.WithTeamManagers(teams, organizations))
}

func sharedTeam() models.Team {
	return models.Team{ID: testTeamUUID, OrganizationID: managedOrgID, Name: "Acme Team", Slug: testTeamSlug}
}

func personalTeam() models.Team {
	team := sharedTeam()
	team.IsPersonal = true
	return team
}

// managerContainer authenticates any API key as testMemberUserID and has no
// domain service, so a request that gets past the access check is a 500.
type managerContainer struct {
	TestContainer
	users repositories.UserRepository
}

func (c *managerContainer) UserRepository() repositories.UserRepository { return c.users }

func newManagedTeamServer(t *testing.T, access services.TeamAccessResolver) *Server {
	t.Helper()
	return newServerWithKeyOf(t, managedOrgID, access)
}

// newServerWithKeyOf is newManagedTeamServer with the API key bound to
// organizationID.
func newServerWithKeyOf(t *testing.T, organizationID string, access services.TeamAccessResolver) *Server {
	t.Helper()
	keys := mocks.NewMockAPIKeyServiceInterface(t)
	keys.EXPECT().ValidateAPIKey(mock.Anything, mock.Anything).
		Return(&models.APIKey{ID: "key-1", UserID: testMemberUserID, OrganizationID: organizationID}, nil).Maybe()
	users := repomocks.NewMockUserRepository(t)
	users.EXPECT().GetByID(mock.Anything, testMemberUserID).
		Return(&models.User{ID: testMemberUserID, Status: models.UserStatusActive}, nil).Maybe()

	srv := newServerWithNullLogger(t)
	srv.container = &managerContainer{
		TestContainer: TestContainer{APIKeyServiceMock: keys, TeamAccessMock: access}, users: users,
	}
	return srv
}

var pathParam = regexp.MustCompile(`\{([^}]+)\}`)

// teamOperationPath fills in an OpenAPI path template: testTeamUUID for the team and
// a valid value for the rest.
func teamOperationPath(template string) string {
	template = strings.Replace(template, "/api/v1/teams/{id}", "/api/v1/teams/"+testTeamUUID, 1)
	return pathParam.ReplaceAllStringFunc(template, func(param string) string {
		switch param {
		case "{team_id}":
			return testTeamUUID
		case "{version_number}", "{repo_id}":
			return "1"
		default:
			return testOtherTeamUUID
		}
	})
}

// teamAnswer is what the server says to a request, without what differs between
// two identical ones.
type teamAnswer struct {
	status int
	body   map[string]any
}

func (a teamAnswer) refused() bool {
	return a.status == http.StatusForbidden && a.body["detail"] == "Access denied"
}

func requestTeamOperation(t *testing.T, srv *Server, op string) teamAnswer {
	t.Helper()
	method, template, _ := strings.Cut(op, " ")
	return requestTeamPath(t, srv, method, teamOperationPath(template))
}

func requestTeamPath(t *testing.T, srv *Server, method, path string) teamAnswer {
	t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader("{}"))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+models.PrefixVibeXPKey+"test")
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)

	answer := teamAnswer{status: rec.Code}
	// The 500 of a recovered panic is not JSON.
	if err := json.Unmarshal(rec.Body.Bytes(), &answer.body); err != nil {
		answer.body = map[string]any{"raw": rec.Body.String()}
	}
	delete(answer.body, "timestamp")
	delete(answer.body, "request_id")
	return answer
}

func operationsOn(surface authz.Surface) []string {
	var ops []string
	for _, op := range authz.RegisteredOperations() {
		method, path, _ := strings.Cut(op, " ")
		if got, _ := authz.OperationSurface(method, path); got == surface {
			ops = append(ops, op)
		}
	}
	return ops
}

// TestManager_IsRefusedOnEveryContentOperation is the promise that an
// organization admin cannot read a team they are not in. The answer has to be
// the one a stranger gets, so it does not tell them apart either.
func TestManager_IsRefusedOnEveryContentOperation(t *testing.T) {
	manager := newManagedTeamServer(t, managedTeamAccess(t, models.OrganizationRoleOwner, sharedTeam()))
	stranger := newManagedTeamServer(t, managedTeamAccess(t, models.OrganizationRoleMember, sharedTeam()))

	ops := operationsOn(authz.SurfaceContent)
	require.NotEmpty(t, ops)
	for _, op := range ops {
		t.Run(op, func(t *testing.T) {
			got := requestTeamOperation(t, manager, op)
			assert.True(t, got.refused(), "got %+v", got)
			assert.Equal(t, requestTeamOperation(t, stranger, op), got)
		})
	}
}

// managementRoutesBehindTheMiddleware leaves out /teams/{id}, whose handlers ask
// the services, not teamValidationMiddleware.
func managementRoutesBehindTheMiddleware(t *testing.T) []string {
	t.Helper()
	var ops []string
	for _, op := range operationsOn(authz.SurfaceManagement) {
		if strings.Contains(op, "/{team_id}/") {
			ops = append(ops, op)
		}
	}
	require.NotEmpty(t, ops)
	return ops
}

func TestManager_IsAdmittedOnEveryManagementRoute(t *testing.T) {
	admin := newManagedTeamServer(t, managedTeamAccess(t, models.OrganizationRoleAdmin, sharedTeam()))
	for _, op := range managementRoutesBehindTheMiddleware(t) {
		t.Run(op, func(t *testing.T) {
			got := requestTeamOperation(t, admin, op)
			assert.False(t, got.refused(), "got %+v", got)
		})
	}
}

// TestManager_ManagementRoutesStayClosed covers who must not be taken for a
// manager.
func TestManager_ManagementRoutesStayClosed(t *testing.T) {
	servers := map[string]*Server{
		"plain organization member": newManagedTeamServer(t,
			managedTeamAccess(t, models.OrganizationRoleMember, sharedTeam())),
		"organization owner on someone's private workspace": newManagedTeamServer(t,
			managedTeamAccess(t, models.OrganizationRoleOwner, personalTeam())),
	}
	for name, srv := range servers {
		t.Run(name, func(t *testing.T) {
			for _, op := range managementRoutesBehindTheMiddleware(t) {
				got := requestTeamOperation(t, srv, op)
				assert.True(t, got.refused(), "%s: got %+v", op, got)
			}
		})
	}
}

// TestManager_CannotDisguiseAContentRoute sends URLs whose encoded form looks
// like a management route while the router serves a content route: with a
// trailing slash it routes on the decoded path (stripAPITrailingSlash).
func TestManager_CannotDisguiseAContentRoute(t *testing.T) {
	manager := newManagedTeamServer(t, managedTeamAccess(t, models.OrganizationRoleOwner, sharedTeam()))
	stranger := newManagedTeamServer(t, managedTeamAccess(t, models.OrganizationRoleMember, sharedTeam()))
	const team, project = "/api/v1/" + testTeamUUID, testOtherTeamUUID

	for _, request := range []string{
		"GET " + team + "%2Fartifacts%2F" + project + "/email-provider/",
		"GET " + team + "%2Fblueprints%2F" + project + "/email-provider/",
		"GET " + team + "%2Fprompts/email-provider/",
		"PUT " + team + "%2Fprompts/email-provider/",
		"DELETE " + team + "%2Fprompts/email-provider/",
		"GET " + team + "%2Fprojects/email-provider/",
		"GET " + team + "%2Fprompts/embedding-providers/versions%2F",
		"GET " + team + "/prompts/a%2F..%2Fsettings",
		"GET " + team + "/prompts/",
	} {
		t.Run(request, func(t *testing.T) {
			method, path, _ := strings.Cut(request, " ")
			got := requestTeamPath(t, manager, method, path)
			assert.True(t, got.refused(), "got %+v", got)
			assert.Equal(t, requestTeamPath(t, stranger, method, path), got)
		})
	}
}

func TestManager_IsAdmittedWithATrailingSlash(t *testing.T) {
	manager := newManagedTeamServer(t, managedTeamAccess(t, models.OrganizationRoleOwner, sharedTeam()))
	for _, path := range []string{"/settings/search/", "/statuses/", "/email-provider/"} {
		got := requestTeamPath(t, manager, http.MethodGet, "/api/v1/"+testTeamUUID+path)
		assert.False(t, got.refused(), "%s: got %+v", path, got)
	}
}

// TestRouteSurface_UnknownRequestsHaveNone covers what must be refused rather
// than guessed.
func TestRouteSurface_UnknownRequestsHaveNone(t *testing.T) {
	const settings = "/api/v1/" + testTeamUUID + "/settings/search"
	srv := newServerWithNullLogger(t)
	surfaceOf := func(served, method, path string) authz.Surface {
		current := chi.NewRouteContext()
		current.Routes = srv.router
		current.RoutePatterns = []string{served}
		ctx := context.WithValue(context.Background(), chi.RouteCtxKey, current)
		ctx = context.WithValue(ctx, routedPathContextKey{}, path)
		return routeSurface(httptest.NewRequest(method, "/", http.NoBody).WithContext(ctx))
	}

	const served = "/api/v1/{team_id}/settings/search"
	assert.Equal(t, authz.SurfaceManagement, surfaceOf(served, http.MethodGet, settings))
	assert.Empty(t, surfaceOf(served, http.MethodPatch, settings), "a method the route does not have")
	assert.Empty(t, surfaceOf(served, http.MethodGet, settings+"/nope"), "no such route")
	assert.Empty(t, surfaceOf("/api/v1/{team_id}/prompts/{slug}", http.MethodGet, settings), "serving another route")
	assert.Empty(t, surfaceOf(served, http.MethodGet, ""), "no recorded path")
	assert.Empty(t, routeSurface(httptest.NewRequest(http.MethodGet, settings, http.NoBody)), "outside a router")
}

// TestManager_IsRefusedByEveryMCPTool calls every team-scoped tool as a manager.
// The identifier lookup is made to find the team, so that the refusal is the
// access check's own.
func TestManager_IsRefusedByEveryMCPTool(t *testing.T) {
	srv := newServerWithNullLogger(t)
	srv.container = &TestContainer{
		TeamRepositoryMock: stubTeamResolution(t, []models.Team{sharedTeam()}),
		TeamAccessMock:     managedTeamAccess(t, models.OrganizationRoleOwner, sharedTeam()),
	}
	session := connectMCPTools(t, srv)

	registered := authz.RegisteredMCPTools()
	called := 0
	for tool, err := range session.Tools(context.Background(), nil) {
		require.NoError(t, err)
		if !takesTeamID(t, tool) {
			continue
		}
		called++
		assert.Contains(t, registered, tool.Name)
		t.Run(tool.Name, func(t *testing.T) {
			result, err := session.CallTool(context.Background(), &mcp.CallToolParams{
				Name: tool.Name, Arguments: minimalToolArguments(t, tool),
			})
			require.NoError(t, err)
			assert.True(t, result.IsError)
			assertGenericAccessDenied(t, result)
		})
	}
	assert.Equal(t, len(registered), called)
}

// connectMCPTools returns a client session offering srv's tools to
// testMemberUserID.
func connectMCPTools(t *testing.T, srv *Server) *mcp.ClientSession {
	t.Helper()
	ctx := context.Background()
	mcpServer := mcp.NewServer(&mcp.Implementation{Name: "test-server", Version: "1.0.0"}, nil)
	NewMCPToolsManager(srv).AddAllTools(mcpServer, testMemberUserID)

	serverTransport, clientTransport := mcp.NewInMemoryTransports()
	serverSession, err := mcpServer.Connect(ctx, serverTransport, nil)
	require.NoError(t, err)
	t.Cleanup(func() { assert.NoError(t, serverSession.Close()) })
	client := mcp.NewClient(&mcp.Implementation{Name: "test-client", Version: "1.0.0"}, nil)
	session, err := client.Connect(ctx, clientTransport, nil)
	require.NoError(t, err)
	t.Cleanup(func() { assert.NoError(t, session.Close()) })
	return session
}

// minimalToolArguments names testTeamUUID and gives every other required input a
// value its schema accepts, so that the call reaches the tool.
func minimalToolArguments(t *testing.T, tool *mcp.Tool) map[string]any {
	t.Helper()
	raw, err := json.Marshal(tool.InputSchema)
	require.NoError(t, err)
	var schema struct {
		Required   []string `json:"required"`
		Properties map[string]struct {
			Type any   `json:"type"`
			Enum []any `json:"enum"`
		} `json:"properties"`
	}
	require.NoError(t, json.Unmarshal(raw, &schema))

	args := map[string]any{}
	for _, name := range schema.Required {
		property := schema.Properties[name]
		switch {
		case len(property.Enum) > 0:
			args[name] = property.Enum[0]
		case property.Type == "integer", property.Type == "number":
			args[name] = 1
		case property.Type == "boolean":
			args[name] = true
		case property.Type == "object":
			args[name] = map[string]any{}
		case property.Type == "string":
			args[name] = "x"
		default:
			args[name] = []any{}
		}
	}
	args["team_id"] = testTeamUUID
	return args
}

// TestTeamMembersPath_ServesBothRouters covers one path split over two routers:
// GET is in setupTeamsRoutes and POST in setupTeamRolesRoutes.
func TestTeamMembersPath_ServesBothRouters(t *testing.T) {
	srv := newManagedTeamServer(t, managedTeamAccess(t, models.OrganizationRoleOwner, sharedTeam()))
	for _, method := range []string{http.MethodGet, http.MethodPost} {
		got := requestTeamPath(t, srv, method, "/api/v1/teams/"+testTeamUUID+"/members")
		assert.NotContains(t, []int{http.StatusNotFound, http.StatusMethodNotAllowed}, got.status, method)
	}
}
