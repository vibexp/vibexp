package server

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	mcpauth "github.com/modelcontextprotocol/go-sdk/auth"
	"github.com/modelcontextprotocol/go-sdk/oauthex"

	"github.com/vibexp/vibexp/internal/auth/oauthserver"
	"github.com/vibexp/vibexp/internal/config"
	"github.com/vibexp/vibexp/internal/container"
	"github.com/vibexp/vibexp/internal/contextkeys"
	"github.com/vibexp/vibexp/internal/models"
	"github.com/vibexp/vibexp/internal/repositories"
	repomocks "github.com/vibexp/vibexp/internal/repositories/mocks"
	"github.com/vibexp/vibexp/internal/services"
)

func newMCPOAuthTestServer(t *testing.T, issuer string) *Server {
	t.Helper()
	return newMCPOAuthTestServerWithResource(t, issuer, "https://connect.vibexp.io/mcp/v1/common")
}

func newMCPOAuthTestServerWithResource(t *testing.T, issuer, resourceURI string) *Server {
	t.Helper()
	cfg := &config.Config{
		MCP: config.MCPConfig{
			OAuthIssuer: issuer,
			ResourceURI: resourceURI,
		},
	}
	logger := slog.New(slog.DiscardHandler)
	return New("8080", nil, "test-api-key", cfg, logger)
}

// TestProtectedResourceMetadata_Public verifies the RFC 9728 metadata document
// is publicly reachable (no auth), returns the expected JSON, and carries the
// CORS header the SDK handler sets.
func TestProtectedResourceMetadata_Public(t *testing.T) {
	srv := newMCPOAuthTestServer(t, "https://issuer.example")

	req := httptest.NewRequest(http.MethodGet, "/.well-known/oauth-protected-resource/mcp/v1/common", nil)
	rr := httptest.NewRecorder()
	srv.ServeHTTP(rr, req)

	require.Equal(t, http.StatusOK, rr.Code)
	assert.Equal(t, "*", rr.Header().Get("Access-Control-Allow-Origin"))

	var meta oauthex.ProtectedResourceMetadata
	require.NoError(t, json.Unmarshal(rr.Body.Bytes(), &meta))
	assert.Equal(t, "https://connect.vibexp.io/mcp/v1/common", meta.Resource)
	assert.Equal(t, []string{"https://issuer.example"}, meta.AuthorizationServers)
	assert.Equal(t, []string{"header"}, meta.BearerMethodsSupported)
	assert.Equal(t, []string{oauthserver.ScopeMCP}, meta.ScopesSupported)
}

// TestProtectedResourceMetadata_CORSPreflight verifies the SDK handler answers
// the CORS preflight without auth.
func TestProtectedResourceMetadata_CORSPreflight(t *testing.T) {
	srv := newMCPOAuthTestServer(t, "https://issuer.example")

	req := httptest.NewRequest(http.MethodOptions, "/.well-known/oauth-protected-resource/mcp/v1/common", nil)
	rr := httptest.NewRecorder()
	srv.ServeHTTP(rr, req)

	assert.Equal(t, http.StatusNoContent, rr.Code)
	assert.Equal(t, "*", rr.Header().Get("Access-Control-Allow-Origin"))
}

// TestAuthorizationServerMetadata_Redirect verifies the legacy AS-metadata probe
// redirects to the configured AuthKit issuer.
func TestAuthorizationServerMetadata_Redirect(t *testing.T) {
	srv := newMCPOAuthTestServer(t, "https://issuer.example")

	req := httptest.NewRequest(http.MethodGet, "/.well-known/oauth-authorization-server", nil)
	rr := httptest.NewRecorder()
	srv.ServeHTTP(rr, req)

	require.Equal(t, http.StatusFound, rr.Code)
	assert.Equal(t,
		"https://issuer.example/.well-known/oauth-authorization-server",
		rr.Header().Get("Location"))
}

// TestAuthorizationServerMetadata_NotConfigured verifies the redirect endpoint
// 404s when no issuer is configured.
func TestAuthorizationServerMetadata_NotConfigured(t *testing.T) {
	srv := newMCPOAuthTestServer(t, "")

	req := httptest.NewRequest(http.MethodGet, "/.well-known/oauth-authorization-server", nil)
	rr := httptest.NewRecorder()
	srv.ServeHTTP(rr, req)

	assert.Equal(t, http.StatusNotFound, rr.Code)
}

// TestMCPEndpoint_MissingTokenChallenge verifies that an unauthenticated request
// to the MCP endpoint returns 401 with a WWW-Authenticate header that points at
// the protected-resource metadata document (RFC 9728 discovery).
func TestMCPEndpoint_MissingTokenChallenge(t *testing.T) {
	srv := newMCPOAuthTestServer(t, "https://issuer.example")

	req := httptest.NewRequest(http.MethodGet, "/mcp/v1/common", nil)
	rr := httptest.NewRecorder()
	srv.ServeHTTP(rr, req)

	require.Equal(t, http.StatusUnauthorized, rr.Code)
	challenge := rr.Header().Get("WWW-Authenticate")
	assert.Contains(t, challenge, "Bearer")
	assert.Contains(t, challenge,
		`resource_metadata="https://connect.vibexp.io/.well-known/oauth-protected-resource/mcp/v1/common"`)
	assert.Contains(t, challenge, `scope="`+oauthserver.ScopeMCP+`"`,
		"the challenge must advertise the MCP scope so clients know what to request")
}

// TestMCPEndpoint_InvalidTokenChallenge verifies that an invalid bearer token
// also returns 401 with the discovery challenge.
func TestMCPEndpoint_InvalidTokenChallenge(t *testing.T) {
	srv := newMCPOAuthTestServer(t, "https://issuer.example")

	req := httptest.NewRequest(http.MethodGet, "/mcp/v1/common", nil)
	req.Header.Set("Authorization", "Bearer not-a-real-token")
	rr := httptest.NewRecorder()
	srv.ServeHTTP(rr, req)

	require.Equal(t, http.StatusUnauthorized, rr.Code)
	challenge := rr.Header().Get("WWW-Authenticate")
	assert.Contains(t, challenge, "resource_metadata=")
	assert.Contains(t, challenge, `scope="`+oauthserver.ScopeMCP+`"`)
}

// TestDeriveMCPMetadata covers the path/URL derivation and the neutral fallback
// (bare well-known prefix, empty URL) for empty or unparseable input.
func TestDeriveMCPMetadata(t *testing.T) {
	tests := []struct {
		name        string
		resourceURI string
		wantPath    string
		wantURL     string
	}{
		{
			"prod",
			"https://connect.vibexp.io/mcp/v1/common",
			"/.well-known/oauth-protected-resource/mcp/v1/common",
			"https://connect.vibexp.io/.well-known/oauth-protected-resource/mcp/v1/common",
		},
		{
			"staging",
			"https://connect-staging.vibexp.io/mcp/v1/common",
			"/.well-known/oauth-protected-resource/mcp/v1/common",
			"https://connect-staging.vibexp.io/.well-known/oauth-protected-resource/mcp/v1/common",
		},
		{
			"empty falls back to neutral prefix",
			"",
			"/.well-known/oauth-protected-resource",
			"",
		},
		{
			"missing scheme falls back to neutral prefix",
			"connect.example.com/mcp/v1/common",
			"/.well-known/oauth-protected-resource",
			"",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			gotPath, gotURL := deriveMCPMetadata(tt.resourceURI)
			assert.Equal(t, tt.wantPath, gotPath)
			assert.Equal(t, tt.wantURL, gotURL)
		})
	}
}

// TestMCPMetadata_DerivedFromResourceURI verifies the protected-resource
// metadata route path and the WWW-Authenticate resource_metadata URL are both
// derived from MCP_RESOURCE_URI (host and path), so a non-prod environment
// advertises its own host rather than the hardcoded production one.
func TestMCPMetadata_DerivedFromResourceURI(t *testing.T) {
	tests := []struct {
		name         string
		resourceURI  string
		wantRoute    string
		wantMetadata string
	}{
		{
			name:         "production default",
			resourceURI:  "https://connect.vibexp.io/mcp/v1/common",
			wantRoute:    "/.well-known/oauth-protected-resource/mcp/v1/common",
			wantMetadata: "https://connect.vibexp.io/.well-known/oauth-protected-resource/mcp/v1/common",
		},
		{
			name:         "staging host",
			resourceURI:  "https://connect-staging.vibexp.io/mcp/v1/common",
			wantRoute:    "/.well-known/oauth-protected-resource/mcp/v1/common",
			wantMetadata: "https://connect-staging.vibexp.io/.well-known/oauth-protected-resource/mcp/v1/common",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv := newMCPOAuthTestServerWithResource(t, "https://issuer.example", tt.resourceURI)

			// (a) The metadata document is served at the derived route path.
			metaReq := httptest.NewRequest(http.MethodGet, tt.wantRoute, nil)
			metaRR := httptest.NewRecorder()
			srv.ServeHTTP(metaRR, metaReq)
			require.Equal(t, http.StatusOK, metaRR.Code, "metadata must be served at the derived path")

			// (b) The 401 challenge advertises the derived absolute metadata URL.
			mcpReq := httptest.NewRequest(http.MethodGet, "/mcp/v1/common", nil)
			mcpRR := httptest.NewRecorder()
			srv.ServeHTTP(mcpRR, mcpReq)
			require.Equal(t, http.StatusUnauthorized, mcpRR.Code)
			assert.Contains(t, mcpRR.Header().Get("WWW-Authenticate"),
				`resource_metadata="`+tt.wantMetadata+`"`)
		})
	}
}

// TestMCPTokenContextBridge_SetsUserID verifies that the full middleware chain
// (RequireBearerToken → mcpTokenContextMiddleware) copies the resolved internal
// user ID from the OAuth TokenInfo into contextkeys.UserID, so the unchanged MCP
// tool layer (getUserFromContext) keeps working. The SDK stores TokenInfo under
// an unexported key, so we drive the real RequireBearerToken middleware to set
// it rather than constructing the context value directly.
func TestMCPTokenContextBridge_SetsUserID(t *testing.T) {
	srv := newMCPOAuthTestServer(t, "")
	// Since #454 the bridge authenticates through s.authenticateUser, which reads
	// the account's status, so the container must supply a user repository.
	srv.container = mcpContainerWithUser(t, models.UserStatusActive)

	var gotUserID, gotAuthType string
	next := http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		gotUserID, _ = r.Context().Value(contextkeys.UserID).(string)
		gotAuthType, _ = r.Context().Value(contextkeys.AuthType).(string)
	})

	handler := mcpauth.RequireBearerToken(mcpFixedTokenVerifier, nil)(srv.mcpTokenContextMiddleware(next))

	req := httptest.NewRequest(http.MethodGet, "/mcp/v1/common", nil)
	req.Header.Set("Authorization", "Bearer valid-token")
	rr := httptest.NewRecorder()
	handler.ServeHTTP(rr, req)

	assert.Equal(t, "internal-user-7", gotUserID)
	assert.Equal(t, "oauth", gotAuthType)
}

// mcpFixedTokenVerifier resolves any bearer token to the same internal user.
func mcpFixedTokenVerifier(_ context.Context, _ string, _ *http.Request) (*mcpauth.TokenInfo, error) {
	return &mcpauth.TokenInfo{UserID: "internal-user-7", Expiration: time.Now().Add(time.Hour)}, nil
}

// mcpContainerWithUser builds a container whose user repository reports
// internal-user-7 with the given status.
func mcpContainerWithUser(t *testing.T, status string) container.Container {
	t.Helper()
	users := repomocks.NewMockUserRepository(t)
	users.On("GetByID", mock.Anything, "internal-user-7").
		Return(&models.User{ID: "internal-user-7", Status: status}, nil).Maybe()
	return containerWithUsers{BaseMockContainer: &BaseMockContainer{}, users: users}
}

// TestMCPTokenContextBridge_RejectsSuspendedUser is the MCP leg of #454's
// "one test per auth entry point". The MCP path is the one that hand-rolled its
// context keys instead of calling authenticatedContext, so it was a suspension
// bypass until it was routed through authenticateUser: an unexpired MCP bearer
// token belonging to a suspended account must be refused on the very next
// request, not at token expiry.
// A retired (deleted, #1748) account is refused the same way.
func TestMCPTokenContextBridge_RejectsSuspendedUser(t *testing.T) {
	for _, status := range []string{models.UserStatusSuspended, models.UserStatusDeleted} {
		t.Run(status, func(t *testing.T) {
			srv := newMCPOAuthTestServer(t, "")
			srv.container = mcpContainerWithUser(t, status)

			reached := false
			next := http.HandlerFunc(func(_ http.ResponseWriter, _ *http.Request) { reached = true })

			handler := mcpauth.RequireBearerToken(mcpFixedTokenVerifier, nil)(srv.mcpTokenContextMiddleware(next))

			req := httptest.NewRequest(http.MethodGet, "/mcp/v1/common", nil)
			req.Header.Set("Authorization", "Bearer valid-token")
			rr := httptest.NewRecorder()
			handler.ServeHTTP(rr, req)

			assert.False(t, reached, "the MCP tool layer must never run for a blocked account")
			assert.Equal(t, http.StatusUnauthorized, rr.Code)
		})
	}
}

// TestUserResolverAdapter resolves a token subject to the internal user ID and
// surfaces both the not-found and error paths.
func TestUserResolverAdapter(t *testing.T) {
	ctx := context.Background()

	t.Run("resolves internal id", func(t *testing.T) {
		repo := repomocks.NewMockUserRepository(t)
		repo.EXPECT().GetByIDPSubject(ctx, "oidc", "sub-1").
			Return(&models.User{ID: "internal-9"}, nil)

		id, err := userResolverAdapter{users: repo}.ResolveUserID(ctx, "oidc", "sub-1")
		require.NoError(t, err)
		assert.Equal(t, "internal-9", id)
	})

	t.Run("nil user yields empty id", func(t *testing.T) {
		repo := repomocks.NewMockUserRepository(t)
		repo.EXPECT().GetByIDPSubject(ctx, "oidc", "sub-2").Return(nil, nil)

		id, err := userResolverAdapter{users: repo}.ResolveUserID(ctx, "oidc", "sub-2")
		require.NoError(t, err)
		assert.Empty(t, id)
	})

	t.Run("propagates repository error", func(t *testing.T) {
		repo := repomocks.NewMockUserRepository(t)
		repo.EXPECT().GetByIDPSubject(ctx, "oidc", "sub-3").
			Return(nil, assert.AnError)

		_, err := userResolverAdapter{users: repo}.ResolveUserID(ctx, "oidc", "sub-3")
		require.Error(t, err)
	})
}

// containerWithUsers is a Container that supplies only the user repository the
// consent access policy needs; every other dependency keeps the base nil default.
type containerWithUsers struct {
	*BaseMockContainer
	users repositories.UserRepository
	// organizationsErr fails the organization lookup.
	organizationsErr error
}

func (c containerWithUsers) UserRepository() repositories.UserRepository { return c.users }

// OrganizationService reports every user as a member of the default
// organization, defaultTestOrgID, of secondTestOrgID and of suspendedTestOrgID.
func (c containerWithUsers) OrganizationService() services.OrganizationServiceInterface {
	return tokenOrganizations{err: c.organizationsErr}
}

const (
	defaultTestOrgID   = "org-default"
	secondTestOrgID    = "org-second"
	suspendedTestOrgID = "org-suspended"
)

type tokenOrganizations struct {
	services.OrganizationServiceInterface
	err error
}

func (o tokenOrganizations) ListForUser(context.Context, string) ([]models.UserOrganization, error) {
	if o.err != nil {
		return nil, o.err
	}
	return []models.UserOrganization{
		{Organization: models.Organization{ID: defaultTestOrgID, IsDefault: true}},
		{Organization: models.Organization{ID: secondTestOrgID}},
		{Organization: models.Organization{ID: suspendedTestOrgID, Status: models.OrganizationStatusSuspended}},
	}, nil
}

// containerWithAllowlist adds the access allowlist resolver the consent policy
// reads off the container.
type containerWithAllowlist struct {
	containerWithUsers
	allowlist services.AccessAllowlistResolver
}

func (c containerWithAllowlist) AccessAllowlistResolver() services.AccessAllowlistResolver {
	return c.allowlist
}

// TestNewConsentAccessChecker pins the container-to-policy wiring (#217, #1235):
// the consent re-check decides with the container's allowlist resolver, the one
// sign-in and the per-request check use. Without this, transposing
// domains/emails or wiring a different resolver would leave every other test
// green while the MCP gate silently allows (or denies) the wrong people.
func TestNewConsentAccessChecker(t *testing.T) {
	ctx := context.Background()

	newPolicy := func(repo repositories.UserRepository, allowlist config.AccessAllowlistConfig) oauthserver.ConsentAccessChecker {
		return newConsentAccessChecker(containerWithAllowlist{
			containerWithUsers: containerWithUsers{BaseMockContainer: &BaseMockContainer{}, users: repo},
			allowlist:          staticAllowlistResolver(allowlist.Domains, allowlist.Emails),
		})
	}

	userWithEmail := func(t *testing.T, id, email string) repositories.UserRepository {
		t.Helper()
		repo := repomocks.NewMockUserRepository(t)
		repo.EXPECT().GetByID(ctx, id).Return(&models.User{ID: id, Email: email}, nil)
		return repo
	}

	t.Run("configured domains reach the evaluator", func(t *testing.T) {
		policy := newPolicy(
			userWithEmail(t, "u1", "dev@example.com"),
			config.AccessAllowlistConfig{Domains: []string{"example.com"}},
		)

		allowed, err := policy.AllowUser(ctx, "u1")
		require.NoError(t, err)
		assert.True(t, allowed, "an email on a configured domain must be allowed")
	})

	t.Run("configured emails reach the evaluator", func(t *testing.T) {
		// Also the transposition guard: were Emails passed as Domains, this exact
		// address would not match and the user would be wrongly denied.
		policy := newPolicy(
			userWithEmail(t, "u2", "dev@example.com"),
			config.AccessAllowlistConfig{Emails: []string{"dev@example.com"}},
		)

		allowed, err := policy.AllowUser(ctx, "u2")
		require.NoError(t, err)
		assert.True(t, allowed, "an exactly-allowlisted email must be allowed")
	})

	t.Run("an active allowlist denies everyone else", func(t *testing.T) {
		policy := newPolicy(
			userWithEmail(t, "u3", "outsider@elsewhere.test"),
			config.AccessAllowlistConfig{Domains: []string{"example.com"}, Emails: []string{"dev@example.com"}},
		)

		allowed, err := policy.AllowUser(ctx, "u3")
		require.NoError(t, err)
		assert.False(t, allowed)
	})

	t.Run("an unconfigured allowlist is open access", func(t *testing.T) {
		policy := newPolicy(
			userWithEmail(t, "u4", "anyone@anywhere.test"),
			config.AccessAllowlistConfig{},
		)

		allowed, err := policy.AllowUser(ctx, "u4")
		require.NoError(t, err)
		assert.True(t, allowed, "a self-hosted instance with no allowlist must stay open")
	})
}

// TestConsentAccessCheckerAdapter covers the attach-time allowlist re-check (#217):
// the adapter resolves the consenting user's email and applies the same evaluator
// the login path uses, and fails closed on anything it cannot vouch for.
func TestConsentAccessCheckerAdapter(t *testing.T) {
	ctx := context.Background()

	newAdapter := func(repo repositories.UserRepository, domains, emails []string) consentAccessPolicyAdapter {
		return consentAccessPolicyAdapter{users: repo, allowlist: staticAllowlistResolver(domains, emails)}
	}

	t.Run("allows an email on the allowlist", func(t *testing.T) {
		repo := repomocks.NewMockUserRepository(t)
		repo.EXPECT().GetByID(ctx, "user-1").
			Return(&models.User{ID: "user-1", Email: "dev@example.com"}, nil)

		allowed, err := newAdapter(repo, []string{"example.com"}, nil).AllowUser(ctx, "user-1")
		require.NoError(t, err)
		assert.True(t, allowed)
	})

	t.Run("denies an email removed from the allowlist", func(t *testing.T) {
		repo := repomocks.NewMockUserRepository(t)
		repo.EXPECT().GetByID(ctx, "user-2").
			Return(&models.User{ID: "user-2", Email: "gone@evil.example"}, nil)

		allowed, err := newAdapter(repo, []string{"example.com"}, nil).AllowUser(ctx, "user-2")
		require.NoError(t, err)
		assert.False(t, allowed, "a user no longer on the allowlist must not mint MCP tokens")
	})

	t.Run("allows everyone when no allowlist is configured", func(t *testing.T) {
		repo := repomocks.NewMockUserRepository(t)
		repo.EXPECT().GetByID(ctx, "user-3").
			Return(&models.User{ID: "user-3", Email: "anyone@anywhere.test"}, nil)

		allowed, err := newAdapter(repo, nil, nil).AllowUser(ctx, "user-3")
		require.NoError(t, err)
		assert.True(t, allowed, "an unconfigured allowlist is open access")
	})

	t.Run("denies a user that no longer exists", func(t *testing.T) {
		repo := repomocks.NewMockUserRepository(t)
		repo.EXPECT().GetByID(ctx, "ghost").
			Return(nil, repositories.ErrUserNotFound)

		allowed, err := newAdapter(repo, []string{"example.com"}, nil).AllowUser(ctx, "ghost")
		require.NoError(t, err, "a deleted user is a denial, not an internal error")
		assert.False(t, allowed)
	})

	t.Run("propagates an unexpected lookup error", func(t *testing.T) {
		repo := repomocks.NewMockUserRepository(t)
		repo.EXPECT().GetByID(ctx, "user-4").Return(nil, assert.AnError)

		allowed, err := newAdapter(repo, []string{"example.com"}, nil).AllowUser(ctx, "user-4")
		require.Error(t, err, "an undecidable policy must surface, so the caller fails closed")
		assert.False(t, allowed)
	})

	t.Run("an allowlist change applies to the next consent, with no restart", func(t *testing.T) {
		repo := repomocks.NewMockUserRepository(t)
		repo.EXPECT().GetByID(ctx, "user-5").
			Return(&models.User{ID: "user-5", Email: "guest@other.com"}, nil)
		store := &memAccessAllowlist{}
		adapter := consentAccessPolicyAdapter{
			users: repo, allowlist: newMemAllowlistResolver(slog.New(slog.DiscardHandler), store),
		}

		allowed, err := adapter.AllowUser(ctx, "user-5")
		require.NoError(t, err)
		assert.True(t, allowed, "no allowlist stored is open access")

		store.set([]string{"example.com"}, nil)
		allowed, err = adapter.AllowUser(ctx, "user-5")
		require.NoError(t, err)
		assert.False(t, allowed)
	})

	t.Run("an active allowlist that cannot be read surfaces as an error", func(t *testing.T) {
		repo := repomocks.NewMockUserRepository(t)
		repo.EXPECT().GetByID(ctx, "user-6").
			Return(&models.User{ID: "user-6", Email: "dev@example.com"}, nil)
		store := &memAccessAllowlist{}
		store.set([]string{"example.com"}, nil)
		adapter := consentAccessPolicyAdapter{
			users: repo, allowlist: newMemAllowlistResolver(slog.New(slog.DiscardHandler), store),
		}
		allowed, err := adapter.AllowUser(ctx, "user-6")
		require.NoError(t, err)
		require.True(t, allowed)

		store.fail(assert.AnError)
		allowed, err = adapter.AllowUser(ctx, "user-6")
		require.ErrorIs(t, err, assert.AnError)
		assert.False(t, allowed)
	})
}

// TestMCPUserResolverAdapter verifies the MCP resolver treats the token subject
// as an internal user ID (the embedded AS mints sub = user ID) and resolves it
// via GetByID — distinct from the IdP-subject adapter the web/API path uses.
func TestMCPUserResolverAdapter(t *testing.T) {
	ctx := context.Background()

	t.Run("resolves internal id by user id", func(t *testing.T) {
		repo := repomocks.NewMockUserRepository(t)
		repo.EXPECT().GetByID(ctx, "internal-9").Return(&models.User{ID: "internal-9"}, nil)

		id, err := embeddedASUserResolverAdapter{users: repo}.ResolveUserID(ctx, "", "internal-9")
		require.NoError(t, err)
		assert.Equal(t, "internal-9", id)
	})

	t.Run("propagates not-found (authkit maps it to an auth failure)", func(t *testing.T) {
		repo := repomocks.NewMockUserRepository(t)
		repo.EXPECT().GetByID(ctx, "ghost").Return(nil, repositories.ErrUserNotFound)

		_, err := embeddedASUserResolverAdapter{users: repo}.ResolveUserID(ctx, "", "ghost")
		require.ErrorIs(t, err, repositories.ErrUserNotFound)
	})

	t.Run("nil user yields empty id", func(t *testing.T) {
		repo := repomocks.NewMockUserRepository(t)
		repo.EXPECT().GetByID(ctx, "x").Return(nil, nil)

		id, err := embeddedASUserResolverAdapter{users: repo}.ResolveUserID(ctx, "", "x")
		require.NoError(t, err)
		assert.Empty(t, id)
	})
}

// TestAdvertiseChallengeScope verifies the challenge-scope wrapper annotates the
// WWW-Authenticate Bearer challenge on 401/403 without enforcing the scope (it
// never blocks a request or touches success responses), and leaves non-Bearer
// challenges alone.
func TestAdvertiseChallengeScope(t *testing.T) {
	chain := func(next http.Handler) http.Handler { return advertiseChallengeScope("mcp")(next) }
	req := func() *http.Request { return httptest.NewRequest(http.MethodGet, "/mcp/v1/common", nil) }

	t.Run("appends scope to a 401 Bearer challenge", func(t *testing.T) {
		next := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("WWW-Authenticate", `Bearer resource_metadata="https://x/.well-known"`)
			w.WriteHeader(http.StatusUnauthorized)
		})
		rr := httptest.NewRecorder()
		chain(next).ServeHTTP(rr, req())

		assert.Equal(t, http.StatusUnauthorized, rr.Code)
		assert.Equal(t, `Bearer resource_metadata="https://x/.well-known", scope="mcp"`,
			rr.Header().Get("WWW-Authenticate"))
	})

	t.Run("annotates a 403 Bearer challenge", func(t *testing.T) {
		next := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("WWW-Authenticate", "Bearer")
			w.WriteHeader(http.StatusForbidden)
		})
		rr := httptest.NewRecorder()
		chain(next).ServeHTTP(rr, req())
		assert.Equal(t, `Bearer, scope="mcp"`, rr.Header().Get("WWW-Authenticate"))
	})

	t.Run("does not block or annotate a 200 response", func(t *testing.T) {
		next := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusOK)
			_, err := w.Write([]byte("ok"))
			require.NoError(t, err)
		})
		rr := httptest.NewRecorder()
		chain(next).ServeHTTP(rr, req())

		assert.Equal(t, http.StatusOK, rr.Code)
		assert.Equal(t, "ok", rr.Body.String())
		assert.Empty(t, rr.Header().Get("WWW-Authenticate"))
	})

	t.Run("preserves Flush for the streaming success path", func(t *testing.T) {
		// The MCP streamable handler flushes via http.NewResponseController(w); the
		// wrapper must Unwrap to the underlying writer or SSE silently stops working.
		var flushErr error
		next := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusOK)
			flushErr = http.NewResponseController(w).Flush()
		})
		rr := httptest.NewRecorder()
		chain(next).ServeHTTP(rr, req())
		require.NoError(t, flushErr, "Flush must reach the underlying writer through the wrapper")
		assert.True(t, rr.Flushed)
	})

	t.Run("leaves a non-Bearer challenge untouched", func(t *testing.T) {
		next := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("WWW-Authenticate", `Basic realm="x"`)
			w.WriteHeader(http.StatusUnauthorized)
		})
		rr := httptest.NewRecorder()
		chain(next).ServeHTTP(rr, req())
		assert.Equal(t, `Basic realm="x"`, rr.Header().Get("WWW-Authenticate"))
	})
}

// TestMCPVerifierKeySetOptions pins the key-anchor wiring: the MCP verifier uses
// the embedded AS's in-process keys when the AS is enabled, and the default HTTP
// JWKS path when it is not. Without this, deleting the WithKeySet wiring would
// leave every other test green while #791 silently returns for self-hosters whose
// published port differs from the container's internal one. (That the in-process
// key set actually avoids an HTTP fetch is proven by
// authkit.TestVerify_WithInProcessKeySet.)
func TestMCPVerifierKeySetOptions(t *testing.T) {
	assert.Empty(t, mcpVerifierKeySetOptions(nil),
		"AS disabled → external IdP: keep the default HTTP JWKS path")
	assert.Len(t, mcpVerifierKeySetOptions(&oauthserver.Service{}), 1,
		"AS enabled → pin the verifier to its in-process keys")
}

// TestUnconfiguredMCPVerifier verifies the fallback verifier rejects every token
// with an error that unwraps to ErrInvalidToken (so the middleware emits 401).
func TestUnconfiguredMCPVerifier(t *testing.T) {
	_, err := unconfiguredMCPVerifier(context.Background(), "any-token",
		httptest.NewRequest(http.MethodGet, "/", nil))
	require.Error(t, err)
	assert.ErrorIs(t, err, mcpauth.ErrInvalidToken)
}

// TestMCPTokenContextMiddleware_RejectsMissingTokenInfo verifies the bridge
// middleware returns 401 when no TokenInfo is present (defense in depth).
func TestMCPTokenContextMiddleware_RejectsMissingTokenInfo(t *testing.T) {
	srv := newMCPOAuthTestServer(t, "")

	called := false
	next := http.HandlerFunc(func(_ http.ResponseWriter, _ *http.Request) { called = true })
	handler := srv.mcpTokenContextMiddleware(next)

	req := httptest.NewRequest(http.MethodGet, "/mcp/v1/common", nil)
	rr := httptest.NewRecorder()
	handler.ServeHTTP(rr, req)

	assert.Equal(t, http.StatusUnauthorized, rr.Code)
	assert.False(t, called, "next handler must not run without TokenInfo")
}
