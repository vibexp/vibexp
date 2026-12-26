package server

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	mcpauth "github.com/modelcontextprotocol/go-sdk/auth"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/vibexp/vibexp/internal/auth/authkit"
	"github.com/vibexp/vibexp/internal/auth/oauthserver"
	"github.com/vibexp/vibexp/internal/authz"
	"github.com/vibexp/vibexp/internal/config"
	"github.com/vibexp/vibexp/internal/contextkeys"
	apierrors "github.com/vibexp/vibexp/internal/errors"
	"github.com/vibexp/vibexp/internal/models"
	"github.com/vibexp/vibexp/internal/repositories"
	repomocks "github.com/vibexp/vibexp/internal/repositories/mocks"
	"github.com/vibexp/vibexp/internal/services"
	"github.com/vibexp/vibexp/internal/services/mocks"
)

const foreignOrgID = "550e8400-e29b-41d4-a716-446655440bbb"

// ownerAccess resolves testMemberUserID as an owner of every team in
// managedOrgID, and outsiderAccess as a member of none.
func ownerAccess(t *testing.T) services.TeamAccessResolver {
	t.Helper()
	members := repomocks.NewMockTeamMemberRepository(t)
	members.EXPECT().GetByTeamAndUser(mock.Anything, mock.Anything, testMemberUserID).Return(&models.TeamMember{
		OrganizationID: managedOrgID, OrganizationStatus: models.OrganizationStatusActive, Role: models.TeamMemberRoleOwner,
	}, nil).Maybe()
	return services.NewTeamAccessResolver(members)
}

func outsiderAccess(t *testing.T) services.TeamAccessResolver {
	t.Helper()
	members := repomocks.NewMockTeamMemberRepository(t)
	members.EXPECT().GetByTeamAndUser(mock.Anything, mock.Anything, testMemberUserID).
		Return(nil, repositories.ErrTeamMemberNotFound).Maybe()
	return services.NewTeamAccessResolver(members)
}

// A key bound to another organization gets what a non-member gets on every
// /{team_id} route, although its owner owns the team (#1768).
func TestAPIKeyOfAnotherOrganization_IsANonMemberOnEveryTeamRoute(t *testing.T) {
	foreign := newServerWithKeyOf(t, foreignOrgID, ownerAccess(t))
	own := newServerWithKeyOf(t, managedOrgID, ownerAccess(t))
	outsider := newServerWithKeyOf(t, managedOrgID, outsiderAccess(t))

	checked := 0
	for _, op := range authz.RegisteredOperations() {
		if !strings.Contains(op, "/api/v1/{team_id}/") {
			continue // authorized inside services this harness does not have
		}
		checked++
		t.Run(op, func(t *testing.T) {
			got := requestTeamOperation(t, foreign, op)
			assert.True(t, got.refused(), "%+v", got)
			assert.Equal(t, requestTeamOperation(t, outsider, op), got)
			assert.False(t, requestTeamOperation(t, own, op).refused(), "the organization's own key")
		})
	}
	require.NotZero(t, checked)
}

func TestCreateAPIKey_Organization(t *testing.T) {
	const body = `{"name":"k","integration_codes":["cli"],"organization_id":"` + foreignOrgID + `"}`
	create := func(t *testing.T, body string, key *models.APIKey, err error) *httptest.ResponseRecorder {
		t.Helper()
		keys := mocks.NewMockAPIKeyServiceInterface(t)
		keys.EXPECT().GenerateAPIKey(mock.Anything, "u-1", foreignOrgID, "k", []string{"cli"}).
			Return(key, "vxk_full", err).Maybe()
		srv := newServerWithNullLogger(t)
		srv.container = &TestContainer{APIKeyServiceMock: keys}
		rec := httptest.NewRecorder()
		srv.handleCreateAPIKey(rec, apiKeyRequest(http.MethodPost, body))
		return rec
	}

	rec := create(t, body, &models.APIKey{ID: "key-1", OrganizationID: foreignOrgID, OrganizationName: "Acme"}, nil)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	assert.Contains(t, rec.Body.String(), `"organization_id":"`+foreignOrgID+`"`)
	assert.Contains(t, rec.Body.String(), `"organization_name":"Acme"`)

	assert.Equal(t, http.StatusNotFound, create(t, body, nil, services.ErrOrganizationNotFound).Code)
	assert.Equal(t, http.StatusBadRequest, create(t, body, nil, services.ErrOrganizationRequired).Code)
	upper := strings.Replace(body, foreignOrgID, strings.ToUpper(foreignOrgID), 1)
	assert.Equal(t, http.StatusOK, create(t, upper, &models.APIKey{}, nil).Code)
	malformed := `{"name":"k","integration_codes":["cli"],"organization_id":"nope"}`
	assert.Equal(t, http.StatusBadRequest, create(t, malformed, nil, assert.AnError).Code)
}

// reachContainer has one team, in managedOrgID, and a share of its prompt.
type reachContainer struct {
	TestContainer
	teams  repositories.TeamRepository
	users  repositories.UserRepository
	orgs   services.OrganizationServiceInterface
	shares services.PromptShareServiceInterface
}

func (c *reachContainer) TeamRepository() repositories.TeamRepository { return c.teams }
func (c *reachContainer) UserRepository() repositories.UserRepository { return c.users }
func (c *reachContainer) OrganizationService() services.OrganizationServiceInterface {
	return c.orgs
}
func (c *reachContainer) PromptShareService() services.PromptShareServiceInterface { return c.shares }

func newReachServer(t *testing.T, shareType string) *Server {
	t.Helper()
	teams := repomocks.NewMockTeamRepository(t)
	teams.EXPECT().GetByID(mock.Anything, testTeamUUID).
		Return(&models.Team{ID: testTeamUUID, OrganizationID: managedOrgID}, nil).Maybe()
	users := repomocks.NewMockUserRepository(t)
	users.EXPECT().GetByID(mock.Anything, "u-1").Return(&models.User{ID: "u-1", Email: "a@example.com"}, nil).Maybe()
	shares := mocks.NewMockPromptShareServiceInterface(t)
	shares.EXPECT().GetSharedPrompt("tok", mock.Anything, mock.Anything).RunAndReturn(
		func(_ string, _ *string, allowsTeam func(string) bool) (*models.SharedPromptResponse, error) {
			if shareType == "restricted" && !allowsTeam(testTeamUUID) {
				return nil, errors.New("access denied")
			}
			return &models.SharedPromptResponse{
				ShareType: shareType, Prompt: models.Prompt{TeamID: testTeamUUID, Body: "the body"},
			}, nil
		}).Maybe()
	srv := newServerWithNullLogger(t)
	srv.container = &reachContainer{teams: teams, users: users, shares: shares}
	return srv
}

// boundTo is req authenticated by a key of organizationID, or by a browser
// session when that is empty.
func boundTo(req *http.Request, organizationID string) *http.Request {
	if organizationID == "" {
		return req.WithContext(context.WithValue(req.Context(), contextkeys.AuthType, authTypeCookie))
	}
	ctx := context.WithValue(req.Context(), contextkeys.AuthType, "api_key")
	return req.WithContext(contextkeys.WithCredentialOrganization(ctx, organizationID))
}

func TestAPIKey_RestrictedSharedPrompt(t *testing.T) {
	get := func(t *testing.T, shareType, organizationID string) *httptest.ResponseRecorder {
		t.Helper()
		req := withChiURLParams(apiKeyRequest(http.MethodGet, ""), map[string]string{"token": "tok"})
		rec := httptest.NewRecorder()
		newReachServer(t, shareType).handleGetSharedPrompt(rec, boundTo(req, organizationID))
		return rec
	}
	refused := get(t, "restricted", foreignOrgID)
	assert.Equal(t, http.StatusForbidden, refused.Code)
	assert.NotContains(t, refused.Body.String(), "the body")
	assert.Equal(t, http.StatusOK, get(t, "restricted", managedOrgID).Code)
	assert.Equal(t, http.StatusOK, get(t, "restricted", "").Code)
	assert.Equal(t, http.StatusOK, get(t, "public", foreignOrgID).Code, "anyone may read it")
}

// The deprecated default_team_id of a user is the one in the organization of the
// key, or in the one the browser was last in.
func TestCompletingOnboardingNamesTheDefaultTeamOfOneOrganization(t *testing.T) {
	first, second := "team-of-first", "team-of-second"
	last, gone := foreignOrgID, "left-since"
	complete := func(t *testing.T, organizationID string, lastID *string) string {
		t.Helper()
		srv := newReachServer(t, "public")
		users := repomocks.NewMockUserRepository(t)
		users.EXPECT().MarkOnboardingCompleted(mock.Anything, "u-1").Return(nil)
		users.EXPECT().GetByID(mock.Anything, "u-1").Return(&models.User{ID: "u-1", LastOrganizationID: lastID}, nil)
		organizations := repomocks.NewMockOrganizationRepository(t)
		organizations.EXPECT().ListForUser(mock.Anything, "u-1").Return([]models.UserOrganization{
			{Organization: models.Organization{ID: managedOrgID}, DefaultTeamID: &first},
			{Organization: models.Organization{ID: foreignOrgID}, DefaultTeamID: &second},
		}, nil)
		c := srv.container.(*reachContainer)
		c.users, c.orgs = users, services.NewOrganizationService(organizations)
		rec := httptest.NewRecorder()
		srv.handleMarkOnboardingCompleted(rec, boundTo(apiKeyRequest(http.MethodPost, ""), organizationID))
		require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
		return rec.Body.String()
	}
	for name, tc := range map[string]struct {
		credential string
		last       *string
		want, not  string
	}{
		"key of the first":           {managedOrgID, &last, first, second},
		"key of the second":          {foreignOrgID, nil, second, first},
		"browser":                    {"", &last, second, first},
		"browser, never recorded":    {"", nil, first, second},
		"browser, left the last one": {"", &gone, first, second},
	} {
		t.Run(name, func(t *testing.T) {
			body := complete(t, tc.credential, tc.last)
			assert.Contains(t, body, tc.want)
			assert.NotContains(t, body, tc.not)
		})
	}
}

// No invitation service is configured: getting past the refusal would panic.
func TestAPIKey_CannotOpenOrAnswerInvitations(t *testing.T) {
	srv := newServerWithNullLogger(t)
	for name, handle := range map[string]http.HandlerFunc{
		"open": srv.handleGetInvitationByToken, "accept": srv.handleAcceptInvitation, "reject": srv.handleRejectInvitation,
	} {
		t.Run(name, func(t *testing.T) {
			req := withChiURLParams(apiKeyRequest(http.MethodPost, ""), map[string]string{"token": "tok"})
			rec := httptest.NewRecorder()
			handle(rec, boundTo(req, managedOrgID))
			assert.Equal(t, http.StatusForbidden, rec.Code)
			assert.Contains(t, rec.Body.String(), apierrors.CodeCookieSessionRequired)
		})
	}
}

// A key must not obtain an OAuth token, which would reach further than the key.
func TestAPIKey_CannotConsentToAnOAuthConnection(t *testing.T) {
	srv := newServerWithKeyOf(t, managedOrgID, ownerAccess(t))
	srv.oauthAS = &oauthserver.Service{}
	srv.router = chi.NewRouter()
	srv.setupOAuthASRoutes()

	req := httptest.NewRequest(http.MethodPost, oauthserver.ConsentAttachPath, strings.NewReader("{}"))
	req.Header.Set("Authorization", "Bearer "+models.PrefixVibeXPKey+"test")
	req.Header.Set("X-Forwarded-Proto", "https")
	rec := httptest.NewRecorder()
	srv.router.ServeHTTP(rec, req)

	assert.Equal(t, http.StatusForbidden, rec.Code, rec.Body.String())
	assert.Contains(t, rec.Body.String(), apierrors.CodeCookieSessionRequired)
}

func TestRequireCookieSession_AdmitsABrowserSession(t *testing.T) {
	next := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) })
	rec := httptest.NewRecorder()
	requireCookieSession(next).ServeHTTP(rec, boundTo(apiKeyRequest(http.MethodPost, ""), ""))
	assert.Equal(t, http.StatusNoContent, rec.Code)
}

func TestAuthenticateToken_BindsTheRequestToTheTokensOrganization(t *testing.T) {
	srv := newOAuthJWTTestServer(t, "")
	bound := func(organizationID string) (string, error) {
		ctx, err := srv.authenticateToken(context.Background(), oauthTestInternalID, organizationID, time.Now())
		if err != nil {
			return "", err
		}
		got, ok := contextkeys.GetCredentialOrganization(ctx)
		require.True(t, ok)
		return got, nil
	}
	got, err := bound(secondTestOrgID)
	require.NoError(t, err)
	assert.Equal(t, secondTestOrgID, got)

	got, err = bound("")
	require.NoError(t, err)
	assert.Equal(t, defaultTestOrgID, got, "a token that names none belongs to the default organization")

	_, err = bound("org-left")
	require.ErrorIs(t, err, errTokenRevoked, "no longer a member")
}

// Both bearer paths of the API and the MCP endpoint must bind the organization.
func TestBearerToken_EveryPathBindsTheOrganization(t *testing.T) {
	j := newOAuthJWKSServer(t)
	srv := newOAuthJWTTestServer(t, "")
	attachVerifier(t, srv, j, oauthStubResolver{id: oauthTestInternalID})
	mcpVerifier := func(context.Context, string, *http.Request) (*mcpauth.TokenInfo, error) {
		return &mcpauth.TokenInfo{
			UserID: oauthTestInternalID, Expiration: time.Now().Add(time.Hour),
			Extra: map[string]any{"organization_id": secondTestOrgID},
		}, nil
	}
	for name, middleware := range map[string]func(http.Handler) http.Handler{
		"required": srv.flexibleAuthMiddleware,
		"optional": srv.optionalAuthMiddleware,
		"mcp": func(next http.Handler) http.Handler {
			return mcpauth.RequireBearerToken(mcpVerifier, nil)(srv.mcpTokenContextMiddleware(next))
		},
	} {
		t.Run(name, func(t *testing.T) {
			claims := validOAuthClaims(j.issuer())
			claims[authkit.OrganizationClaim] = secondTestOrgID
			req := httptest.NewRequest(http.MethodGet, "/", nil)
			req.Header.Set("Authorization", "Bearer "+j.sign(t, claims))
			var got string
			next := http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
				got, _ = contextkeys.GetCredentialOrganization(r.Context())
			})
			middleware(next).ServeHTTP(httptest.NewRecorder(), req)
			assert.Equal(t, secondTestOrgID, got)
		})
	}
}

// A failed lookup must not read as a bad token, which would send every MCP client
// into signing in again.
func TestBearerToken_FailedOrganizationLookup(t *testing.T) {
	j := newOAuthJWKSServer(t)
	srv := newOAuthJWTTestServer(t, "")
	attachVerifier(t, srv, j, oauthStubResolver{id: oauthTestInternalID})
	c, ok := srv.container.(containerWithUsers)
	require.True(t, ok)
	c.organizationsErr = assert.AnError
	srv.container = c
	serve := func(middleware func(http.Handler) http.Handler) (int, any) {
		req := httptest.NewRequest(http.MethodGet, "/", nil)
		req.Header.Set("Authorization", "Bearer "+j.sign(t, validOAuthClaims(j.issuer())))
		rec := httptest.NewRecorder()
		var userID any
		middleware(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
			userID = r.Context().Value(contextkeys.UserID)
		})).ServeHTTP(rec, req)
		return rec.Code, userID
	}
	status, _ := serve(srv.flexibleAuthMiddleware)
	assert.Equal(t, http.StatusInternalServerError, status)
	status, userID := serve(srv.optionalAuthMiddleware)
	assert.Equal(t, http.StatusOK, status)
	assert.Nil(t, userID, "anonymous")
}

// TestRefuseEmbeddedASToken: a connected MCP client must not be able to create
// an API key that outlives its connection (#1892).
func TestRefuseEmbeddedASToken(t *testing.T) {
	const asIssuer = "http://localhost:8081"
	for name, tt := range map[string]struct {
		authType, issuer string
		want             int
	}{
		"embedded AS token": {authTypeOAuth, asIssuer, http.StatusForbidden},
		"external IdP":      {authTypeOAuth, "https://idp.example.com", http.StatusNoContent},
		"cookie session":    {authTypeCookie, asIssuer, http.StatusNoContent},
		"API key":           {"api_key", asIssuer, http.StatusNoContent},
	} {
		t.Run(name, func(t *testing.T) {
			s := &Server{oauthAS: &oauthserver.Service{}, config: &config.Config{Auth: config.AuthConfig{
				OAuthAS: config.OAuthASConfig{IssuerURL: asIssuer},
				APIAuth: config.APIOAuthConfig{Issuer: tt.issuer},
			}}}
			next := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) })
			req := httptest.NewRequest(http.MethodPost, "/api/v1/api-keys", nil)
			req = req.WithContext(context.WithValue(req.Context(), contextkeys.AuthType, tt.authType))
			rec := httptest.NewRecorder()

			s.refuseEmbeddedASToken(next).ServeHTTP(rec, req)

			assert.Equal(t, tt.want, rec.Code)
		})
	}
}

// A token or key of a suspended organization gets the 403 of any refused
// request, on every path, and an anonymous page where signing in is optional.
func TestSuspendedOrganization_RefusesTokensAndKeys(t *testing.T) {
	j := newOAuthJWKSServer(t)
	srv := newOAuthJWTTestServer(t, "")
	attachVerifier(t, srv, j, oauthStubResolver{id: oauthTestInternalID})
	keys := mocks.NewMockAPIKeyServiceInterface(t)
	keys.EXPECT().ValidateAPIKey(mock.Anything, mock.Anything).Return(nil, services.ErrOrganizationSuspended)
	keyServer := newServerWithNullLogger(t)
	keyServer.container = &TestContainer{APIKeyServiceMock: keys}
	mcpVerifier := func(context.Context, string, *http.Request) (*mcpauth.TokenInfo, error) {
		return &mcpauth.TokenInfo{
			UserID: oauthTestInternalID, Expiration: time.Now().Add(time.Hour),
			Extra: map[string]any{"organization_id": suspendedTestOrgID},
		}, nil
	}
	claims := validOAuthClaims(j.issuer())
	claims[authkit.OrganizationClaim] = suspendedTestOrgID
	token, key := j.sign(t, claims), models.PrefixVibeXPKey+"test"

	for name, tt := range map[string]struct {
		bearer     string
		middleware func(http.Handler) http.Handler
		optional   bool
	}{
		"token":           {token, srv.flexibleAuthMiddleware, false},
		"token, optional": {token, srv.optionalAuthMiddleware, true},
		"token, MCP": {token, func(next http.Handler) http.Handler {
			return mcpauth.RequireBearerToken(mcpVerifier, nil)(srv.mcpTokenContextMiddleware(next))
		}, false},
		"key":           {key, keyServer.flexibleAuthMiddleware, false},
		"key, optional": {key, keyServer.optionalAuthMiddleware, true},
	} {
		t.Run(name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, "/", nil)
			req.Header.Set("Authorization", "Bearer "+tt.bearer)
			rec := httptest.NewRecorder()
			reached := false
			tt.middleware(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
				reached = true
				_, bound := contextkeys.GetCredentialOrganization(r.Context())
				assert.False(t, bound, "anonymous")
			})).ServeHTTP(rec, req)
			assert.Equal(t, tt.optional, reached)
			if !tt.optional {
				assert.Equal(t, http.StatusForbidden, rec.Code)
				assert.Contains(t, rec.Body.String(), "Access denied")
				assert.NotContains(t, rec.Body.String(), "suspended")
			}
		})
	}
}
