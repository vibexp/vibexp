package server

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/vibexp/vibexp/internal/config"
	apierrors "github.com/vibexp/vibexp/internal/errors"
	"github.com/vibexp/vibexp/internal/models"
	"github.com/vibexp/vibexp/internal/repositories"
	admingen "github.com/vibexp/vibexp/internal/server/gen/admin"
	"github.com/vibexp/vibexp/internal/services"
	"github.com/vibexp/vibexp/internal/services/activities"
	"github.com/vibexp/vibexp/internal/services/audit"
	servicesmocks "github.com/vibexp/vibexp/internal/services/mocks"
	"github.com/vibexp/vibexp/internal/specconformance"
)

// adminMockContainer exposes only the AuthService and AdminService mocks needed
// by the admin middleware + handler.
type adminMockContainer struct {
	BaseMockContainer
	authService     services.AuthServiceInterface
	adminService    services.AdminServiceInterface
	activityService activities.ActivityService
	prefsService    services.UserPreferencesServiceInterface
	// adminAccount is the admin account-setup service (#1436). Nil means a
	// stub that reports no link was made because password sign-in is off.
	adminAccount services.AdminAccountServiceInterface

	// Team configuration reads (#1140). Nil unless a suite installs them.
	teamRepo              repositories.TeamRepository
	userRepo              repositories.UserRepository
	settingsAuditRepo     repositories.TeamSettingsAuditRepository
	searchSettingsService services.TeamSearchSettingsServiceInterface
	aiSummaryService      services.TeamAISummarySettingsServiceInterface
	freshnessService      services.FreshnessServiceInterface
	typeService           services.TypeServiceInterface

	// Credential-bearing team configuration reads (#1141). Nil unless a suite
	// installs them.
	modelProviderService     services.ModelProviderServiceInterface
	embeddingProviderService services.EmbeddingProviderServiceInterface
	embeddingStatusService   services.EmbeddingCoverageGetter
	emailProviderService     services.TeamEmailProviderServiceInterface
	githubAppConfigService   services.GitHubAppConfigServiceInterface
	githubAppService         services.GitHubAppServiceInterface

	// Instance email settings (#1189). Nil unless a suite installs them.
	instanceEmailService services.InstanceEmailProviderServiceInterface
	instanceAuditRepo    repositories.InstanceSettingsAuditRepository
	// Instance search + AI summary settings (#1200). Nil unless a suite
	// installs them.
	instanceSearchService    services.InstanceSearchSettingsServiceInterface
	instanceAISummaryService services.InstanceAISummarySettingsServiceInterface
	instanceSiteInfoService  services.InstanceSiteInfoServiceInterface
	// Instance authentication settings (#1238). Nil unless a suite installs it.
	instanceAuthSettingsService services.InstanceAuthSettingsServiceInterface
	// Instance audit-log settings (#1512). Nil unless a suite installs it.
	instanceAuditSettingsService services.InstanceAuditSettingsServiceInterface
	// Instance audit log read side (#1516). Nil unless a suite installs it.
	adminAuditService services.AdminAuditServiceInterface
	// auditRecorder receives the audit.export events (#1516). Nil unless a
	// suite installs it.
	auditRecorder audit.Recorder
	// apiKeyService lets a full-router test authenticate a caller by API key.
	apiKeyService services.APIKeyServiceInterface
	// instanceAdminResolver gates the admin surface (#1233). newAdminTestServer
	// installs a root-only one built from the test config when unset.
	instanceAdminResolver services.InstanceAdminResolver
	// organizations manages organizations (#1779). Nil unless a suite installs it.
	organizations services.AdminOrganizationServiceInterface
}

func (c *adminMockContainer) AdminOrganizationService() services.AdminOrganizationServiceInterface {
	return c.organizations
}

// AdminAccountService returns the installed service, or a stub for suites that
// do not exercise account setup.
func (c *adminMockContainer) AdminAccountService() services.AdminAccountServiceInterface {
	if c.adminAccount != nil {
		return c.adminAccount
	}
	return noAccountSetup{}
}

// noAccountSetup is an AdminAccountServiceInterface for an instance with
// password sign-in off.
type noAccountSetup struct{}

func (noAccountSetup) SetUpNewUser(context.Context, string, string) services.AdminUserSetup {
	return services.AdminUserSetup{Delivery: "none", Reason: services.AdminSetupReasonLocalSignInOff}
}

func (noAccountSetup) IssueSetupLink(
	context.Context, string, string, services.AdminLinkDelivery,
) (*services.AdminSetupLink, error) {
	return nil, services.ErrAdminLocalSignInOff
}

func (noAccountSetup) IssueResetLink(
	context.Context, string, string, services.AdminResetLinkRequest,
) (*services.AdminResetLink, error) {
	return nil, services.ErrAdminLocalSignInOff
}

func (noAccountSetup) RemovePassword(context.Context, string, string, bool) (string, error) {
	return "", services.ErrAdminUserNotFound
}

func (c *adminMockContainer) InstanceAdminResolver() services.InstanceAdminResolver {
	return c.instanceAdminResolver
}

func (c *adminMockContainer) TeamRepository() repositories.TeamRepository { return c.teamRepo }

// UserRepository falls back to the base's always-active default, which every
// authenticated request's suspension check relies on.
func (c *adminMockContainer) UserRepository() repositories.UserRepository {
	if c.userRepo == nil {
		return c.BaseMockContainer.UserRepository()
	}
	return c.userRepo
}
func (c *adminMockContainer) TeamSettingsAuditRepository() repositories.TeamSettingsAuditRepository {
	return c.settingsAuditRepo
}
func (c *adminMockContainer) TeamSearchSettingsService() services.TeamSearchSettingsServiceInterface {
	return c.searchSettingsService
}
func (c *adminMockContainer) TeamAISummarySettingsService() services.TeamAISummarySettingsServiceInterface {
	return c.aiSummaryService
}
func (c *adminMockContainer) FreshnessService() services.FreshnessServiceInterface {
	return c.freshnessService
}
func (c *adminMockContainer) TypeService() services.TypeServiceInterface { return c.typeService }

func (c *adminMockContainer) StatusCatalogService() services.StatusCatalogServiceInterface {
	return nil
}

func (c *adminMockContainer) StatusManagementService() services.StatusManagementServiceInterface {
	return nil
}
func (c *adminMockContainer) ModelProviderService() services.ModelProviderServiceInterface {
	return c.modelProviderService
}
func (c *adminMockContainer) EmbeddingProviderService() services.EmbeddingProviderServiceInterface {
	return c.embeddingProviderService
}
func (c *adminMockContainer) EmbeddingStatusService() services.EmbeddingCoverageGetter {
	return c.embeddingStatusService
}
func (c *adminMockContainer) TeamEmailProviderService() services.TeamEmailProviderServiceInterface {
	return c.emailProviderService
}
func (c *adminMockContainer) GitHubAppConfigService() services.GitHubAppConfigServiceInterface {
	return c.githubAppConfigService
}
func (c *adminMockContainer) GitHubAppService() services.GitHubAppServiceInterface {
	return c.githubAppService
}
func (c *adminMockContainer) InstanceEmailProviderService() services.InstanceEmailProviderServiceInterface {
	return c.instanceEmailService
}
func (c *adminMockContainer) InstanceSettingsAuditRepository() repositories.InstanceSettingsAuditRepository {
	return c.instanceAuditRepo
}
func (c *adminMockContainer) InstanceSearchSettingsService() services.InstanceSearchSettingsServiceInterface {
	return c.instanceSearchService
}
func (c *adminMockContainer) InstanceAISummarySettingsService() services.InstanceAISummarySettingsServiceInterface {
	return c.instanceAISummaryService
}
func (c *adminMockContainer) InstanceSiteInfoService() services.InstanceSiteInfoServiceInterface {
	return c.instanceSiteInfoService
}

func (c *adminMockContainer) InstanceAuditSettingsService() services.InstanceAuditSettingsServiceInterface {
	return c.instanceAuditSettingsService
}

func (c *adminMockContainer) AdminAuditService() services.AdminAuditServiceInterface {
	return c.adminAuditService
}

func (c *adminMockContainer) AuditRecorder() audit.Recorder {
	return c.auditRecorder
}
func (c *adminMockContainer) InstanceAuthSettingsService() services.InstanceAuthSettingsServiceInterface {
	return c.instanceAuthSettingsService
}
func (c *adminMockContainer) APIKeyService() services.APIKeyServiceInterface { return c.apiKeyService }

func (c *adminMockContainer) AuthService() services.AuthServiceInterface   { return c.authService }
func (c *adminMockContainer) AdminService() services.AdminServiceInterface { return c.adminService }
func (c *adminMockContainer) UserPreferencesService() services.UserPreferencesServiceInterface {
	return c.prefsService
}

// ActivityService backs the audit rows the suspension handlers write (#454). A
// nil service is a supported no-op, so tests that do not care simply omit it.
func (c *adminMockContainer) ActivityService() activities.ActivityService {
	if c.activityService == nil {
		return nil
	}
	return c.activityService
}

func newAdminTestServer(cfg *config.Config, container *adminMockContainer) *Server {
	if container.instanceAdminResolver == nil {
		container.instanceAdminResolver = rootOnlyInstanceAdminResolver(cfg)
	}
	srv := New("8080", nil, "test-api-key", cfg, slog.New(slog.DiscardHandler))
	srv.container = container
	return srv
}

// rootOnlyInstanceAdminResolver is the real resolver over cfg's root admins
// with no DB grants.
func rootOnlyInstanceAdminResolver(cfg *config.Config) services.InstanceAdminResolver {
	return services.NewInstanceAdminService(cfg.Auth.InstanceAdmins, noInstanceAdminGrants{},
		alwaysActiveUserRepository{}, slog.New(slog.DiscardHandler))
}

// TestInstanceAdminMiddleware verifies the 404-not-403 non-advertisement gate:
// only an authenticated instance admin passes through; everyone else (non-admin,
// unauthenticated, lookup failure) gets 404.
func TestInstanceAdminMiddleware(t *testing.T) {
	verifiedAt := time.Now()
	adminUser := &models.User{ID: "user-1", Email: "Admin@Example.com", Name: "Admin", EmailVerifiedAt: &verifiedAt}
	nonAdminUser := &models.User{ID: "user-2", Email: "user@example.com", Name: "User"}
	// #1467: the root admin's address with no verified email holds no power.
	unverifiedRootUser := &models.User{ID: "user-3", Email: "admin@example.com", Name: "Squatter"}
	cfg := &config.Config{Auth: config.AuthConfig{InstanceAdmins: config.EnvStringSlice{"admin@example.com"}}}

	tests := []struct {
		name           string
		userID         string // "" => unauthenticated (no context user)
		setupAuth      func(m *servicesmocks.MockAuthServiceInterface)
		wantStatus     int
		wantNextCalled bool
	}{
		{
			name:   "admin passes through (case-insensitive)",
			userID: "user-1",
			setupAuth: func(m *servicesmocks.MockAuthServiceInterface) {
				m.On("GetUserByID", mock.Anything, "user-1").Return(adminUser, nil)
			},
			wantStatus:     http.StatusOK,
			wantNextCalled: true,
		},
		{
			name:   "unverified account at a root admin's address gets 404",
			userID: "user-3",
			setupAuth: func(m *servicesmocks.MockAuthServiceInterface) {
				m.On("GetUserByID", mock.Anything, "user-3").Return(unverifiedRootUser, nil)
			},
			wantStatus:     http.StatusNotFound,
			wantNextCalled: false,
		},
		{
			name:   "non-admin gets 404",
			userID: "user-2",
			setupAuth: func(m *servicesmocks.MockAuthServiceInterface) {
				m.On("GetUserByID", mock.Anything, "user-2").Return(nonAdminUser, nil)
			},
			wantStatus:     http.StatusNotFound,
			wantNextCalled: false,
		},
		{
			name:           "unauthenticated gets 404 without a user lookup",
			userID:         "",
			setupAuth:      func(m *servicesmocks.MockAuthServiceInterface) {},
			wantStatus:     http.StatusNotFound,
			wantNextCalled: false,
		},
		{
			name:   "user lookup failure gets 404",
			userID: "user-1",
			setupAuth: func(m *servicesmocks.MockAuthServiceInterface) {
				m.On("GetUserByID", mock.Anything, "user-1").Return(nil, assert.AnError)
			},
			wantStatus:     http.StatusNotFound,
			wantNextCalled: false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			mockAuth := servicesmocks.NewMockAuthServiceInterface(t)
			tc.setupAuth(mockAuth)
			srv := newAdminTestServer(cfg, &adminMockContainer{authService: mockAuth})

			nextCalled := false
			next := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				nextCalled = true
				w.WriteHeader(http.StatusOK)
			})

			req := httptest.NewRequest("GET", "/api/v1/admin/stats", nil)
			if tc.userID != "" {
				req = req.WithContext(context.WithValue(req.Context(), contextKeyUserID, tc.userID))
			}
			rr := httptest.NewRecorder()

			srv.instanceAdminMiddleware(next).ServeHTTP(rr, req)

			assert.Equal(t, tc.wantStatus, rr.Code)
			assert.Equal(t, tc.wantNextCalled, nextCalled)
		})
	}
}

// TestAdminRoutes_Unauthenticated_Returns404 exercises the FULL router wiring
// (setupAdminRoutes: optionalAuthMiddleware + instanceAdminMiddleware): an
// unauthenticated request to a mounted /api/v1/admin route must get 404, proving
// the surface is not advertised and the middleware is actually chained onto the
// route. This guards against a wiring regression the isolated middleware/handler
// tests would miss.
func TestAdminRoutes_Unauthenticated_Returns404(t *testing.T) {
	cfg := &config.Config{
		Frontend: config.FrontendConfig{BaseURL: "http://localhost:5173"},
		Auth:     config.AuthConfig{InstanceAdmins: config.EnvStringSlice{"admin@example.com"}},
	}
	srv := New("8080", nil, "test-api-key", cfg, slog.New(slog.DiscardHandler))

	// Every mounted admin route must be behind the middleware — not just /stats.
	// Each of these has a GET: a path that only takes another method answers 405
	// to everyone, before any middleware.
	paths := []string{
		"/api/v1/admin/stats",
		"/api/v1/admin/users/" + uuid.NewString(),
		"/api/v1/admin/organizations",
		"/api/v1/admin/dashboard/overview",
		"/api/v1/admin/audit-events",
	}
	for _, path := range paths {
		t.Run(path, func(t *testing.T) {
			req := httptest.NewRequest("GET", path, nil)
			rr := httptest.NewRecorder()
			srv.ServeHTTP(rr, req)
			assert.Equal(t, http.StatusNotFound, rr.Code)
		})
	}
}

// TestGetAdminStats_Success verifies the stats handler returns the repository
// counts plus the app version, and that the response conforms to the spec.
func TestGetAdminStats_Success(t *testing.T) {
	counts := models.InstanceCounts{Users: 42, Teams: 12, Prompts: 340, Artifacts: 128, Memories: 512}
	mockAdmin := servicesmocks.NewMockAdminServiceInterface(t)
	mockAdmin.On("GetInstanceCounts", mock.Anything).Return(counts, nil)

	cfg := &config.Config{Server: config.ServerConfig{ServiceVersion: "1.2.3"}}
	srv := newAdminTestServer(cfg, &adminMockContainer{adminService: mockAdmin})

	// Mount the generated admin handler directly (auth middleware exercised
	// separately in TestInstanceAdminMiddleware).
	strict := admingen.NewStrictHandlerWithOptions(
		&adminStrictServer{s: srv},
		nil,
		admingen.StrictHTTPServerOptions{
			RequestErrorHandlerFunc:  srv.adminBindErrorHandler,
			ResponseErrorHandlerFunc: srv.adminResponseErrorHandler,
		},
	)
	router := chi.NewRouter()
	admingen.HandlerWithOptions(strict, admingen.ChiServerOptions{
		BaseRouter:       router,
		ErrorHandlerFunc: srv.adminBindErrorHandler,
	})

	req := httptest.NewRequest("GET", "/api/v1/admin/stats", nil)
	rr := httptest.NewRecorder()
	router.ServeHTTP(rr, req)

	require.Equal(t, http.StatusOK, rr.Code)

	var resp admingen.AdminStatsResponse
	require.NoError(t, json.Unmarshal(rr.Body.Bytes(), &resp))
	assert.Equal(t, int64(42), resp.Counts.Users)
	assert.Equal(t, int64(12), resp.Counts.Teams)
	assert.Equal(t, int64(340), resp.Counts.Prompts)
	assert.Equal(t, int64(128), resp.Counts.Artifacts)
	assert.Equal(t, int64(512), resp.Counts.Memories)
	assert.Equal(t, "1.2.3", resp.Version)

	specconformance.AssertConformsToSpec(t, req, rr)
	mockAdmin.AssertExpectations(t)
}

// TestGetAdminStats_ServiceError verifies a repository/service failure maps to a
// 500-class *apierrors.APIError returned to the strict response-error handler.
func TestGetAdminStats_ServiceError(t *testing.T) {
	mockAdmin := servicesmocks.NewMockAdminServiceInterface(t)
	mockAdmin.On("GetInstanceCounts", mock.Anything).Return(models.InstanceCounts{}, errors.New("db down"))
	srv := newAdminTestServer(&config.Config{}, &adminMockContainer{adminService: mockAdmin})

	resp, err := (&adminStrictServer{s: srv}).GetAdminStats(context.Background(), admingen.GetAdminStatsRequestObject{})
	require.Error(t, err)
	assert.Nil(t, resp)
	var apiErr *apierrors.APIError
	require.True(t, errors.As(err, &apiErr))
}

// TestAdminResponseErrorHandler verifies APIErrors pass through with their status
// and other errors map to 500.
func TestAdminResponseErrorHandler(t *testing.T) {
	srv := newAdminTestServer(&config.Config{}, &adminMockContainer{})

	t.Run("api error keeps its status", func(t *testing.T) {
		rr := httptest.NewRecorder()
		req := httptest.NewRequest("GET", "/api/v1/admin/stats", nil)
		srv.adminResponseErrorHandler(rr, req, apierrors.NewBadRequestError("bad"))
		assert.Equal(t, http.StatusBadRequest, rr.Code)
	})

	t.Run("generic error maps to 500", func(t *testing.T) {
		rr := httptest.NewRecorder()
		req := httptest.NewRequest("GET", "/api/v1/admin/stats", nil)
		srv.adminResponseErrorHandler(rr, req, errors.New("boom"))
		assert.Equal(t, http.StatusInternalServerError, rr.Code)
	})
}

// TestAdminBindErrorHandler verifies binding failures map to 400.
func TestAdminBindErrorHandler(t *testing.T) {
	srv := newAdminTestServer(&config.Config{}, &adminMockContainer{})
	rr := httptest.NewRecorder()
	req := httptest.NewRequest("GET", "/api/v1/admin/stats", nil)
	srv.adminBindErrorHandler(rr, req, errors.New("bad param"))
	assert.Equal(t, http.StatusBadRequest, rr.Code)
}

// mountAdminStrictRouter builds the generated admin router around srv (without
// the auth middleware, which is exercised separately).
func mountAdminStrictRouter(srv *Server) *chi.Mux {
	strict := admingen.NewStrictHandlerWithOptions(
		&adminStrictServer{s: srv},
		nil,
		admingen.StrictHTTPServerOptions{
			RequestErrorHandlerFunc:  srv.adminBindErrorHandler,
			ResponseErrorHandlerFunc: srv.adminResponseErrorHandler,
		},
	)
	router := chi.NewRouter()
	// Mirror setupAdminRoutes' middleware chain (minus auth, which these tests
	// bypass deliberately) so the body guard is exercised here too — otherwise
	// the unknown-field rejection would be untested against the real routing.
	router.Use(stripAPITrailingSlash)
	router.Use(srv.rejectUnknownAdminBodyFields)
	admingen.HandlerWithOptions(strict, admingen.ChiServerOptions{
		BaseRouter:       router,
		ErrorHandlerFunc: srv.adminBindErrorHandler,
	})
	return router
}

// adminAccountKeyPaths is every key of an account as an instance admin reads it,
// with all optional fields set. It names no team, no project and no member: an
// organization appears by id and name only (#1783).
var adminAccountKeyPaths = []string{
	"id", "email", "name", "idp_provider", "status", "created_at",
	"sign_in_methods", "has_password", "password_disabled", "pending_setup",
	"organizations", "organizations[].id", "organizations[].name",
}

// adminAccountFixture is an account in one organization, with every optional
// field set.
func adminAccountFixture(id string) *models.AdminUserDetail {
	idp := "google"
	return &models.AdminUserDetail{
		ID: id, Email: "admin@example.com", Name: "Admin", IDPProvider: &idp,
		Status: models.UserStatusSuspended, CreatedAt: time.Now(),
		Organizations: []models.AdminUserOrganization{{ID: uuid.NewString(), Name: "Acme"}},
		SignIn:        models.AdminUserSignIn{Methods: []string{"password", "google"}, HasPassword: true},
	}
}

// TestGetAdminUser_Found verifies an account with its organizations conforms to
// the spec and carries nothing else.
func TestGetAdminUser_Found(t *testing.T) {
	id := uuid.NewString()
	detail := adminAccountFixture(id)
	mockAdmin := servicesmocks.NewMockAdminServiceInterface(t)
	mockAdmin.On("GetUserDetail", mock.Anything, id).Return(detail, nil)
	srv := newAdminTestServer(&config.Config{}, &adminMockContainer{adminService: mockAdmin})

	req := httptest.NewRequest("GET", "/api/v1/admin/users/"+id, nil)
	rr := httptest.NewRecorder()
	mountAdminStrictRouter(srv).ServeHTTP(rr, req)

	require.Equal(t, http.StatusOK, rr.Code)
	var resp admingen.AdminUserDetail
	require.NoError(t, json.Unmarshal(rr.Body.Bytes(), &resp))
	assert.Equal(t, id, resp.Id.String())
	assert.Equal(t, admingen.AdminUserDetailStatus("suspended"), resp.Status)
	require.Len(t, resp.Organizations, 1)
	assert.Equal(t, "Acme", resp.Organizations[0].Name)
	assertJSONKeyPaths(t, rr.Body.Bytes(), adminAccountKeyPaths...)

	specconformance.AssertConformsToSpec(t, req, rr)
}

// lookupAdminUser sends one lookup through the strict admin router.
func lookupAdminUser(
	t *testing.T, admin services.AdminServiceInterface, body string,
) (*http.Request, *httptest.ResponseRecorder) {
	t.Helper()
	srv := newAdminTestServer(&config.Config{}, &adminMockContainer{adminService: admin})
	req := httptest.NewRequest(http.MethodPost, "/api/v1/admin/users/lookup", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rr := httptest.NewRecorder()
	mountAdminStrictRouter(srv).ServeHTTP(rr, req)
	return req, rr
}

// The lookup hands the address to the service as it came and returns the
// account, with its organizations by name and nothing else.
func TestLookupAdminUser_Found(t *testing.T) {
	id := uuid.NewString()
	mockAdmin := servicesmocks.NewMockAdminServiceInterface(t)
	mockAdmin.On("LookupUser", mock.Anything, " Admin@Example.com ").Return(adminAccountFixture(id), nil)

	req, rr := lookupAdminUser(t, mockAdmin, `{"email":" Admin@Example.com "}`)

	require.Equal(t, http.StatusOK, rr.Code, rr.Body.String())
	var resp admingen.AdminUserDetail
	require.NoError(t, json.Unmarshal(rr.Body.Bytes(), &resp))
	assert.Equal(t, id, resp.Id.String())
	assert.Equal(t, admingen.AdminUserDetailStatus("suspended"), resp.Status)
	assertJSONKeyPaths(t, rr.Body.Bytes(), adminAccountKeyPaths...)
	specconformance.AssertConformsToSpec(t, req, rr)
}

// An address nobody has and a value that is no address get the same answer,
// byte for byte apart from what identifies the request.
func TestLookupAdminUser_NotFoundIsTheSameForEveryValue(t *testing.T) {
	bodies := map[string]string{}
	for _, email := range []string{"nobody@example.com", "not-an-address", "ada@", "%", "ada@example.com%"} {
		mockAdmin := servicesmocks.NewMockAdminServiceInterface(t)
		mockAdmin.On("LookupUser", mock.Anything, email).Return(nil, nil)
		raw, err := json.Marshal(map[string]string{"email": email})
		require.NoError(t, err)

		req, rr := lookupAdminUser(t, mockAdmin, string(raw))

		require.Equal(t, http.StatusNotFound, rr.Code, email)
		specconformance.AssertConformsToSpec(t, req, rr)
		var problem map[string]any
		require.NoError(t, json.Unmarshal(rr.Body.Bytes(), &problem))
		delete(problem, "request_id")
		delete(problem, "timestamp")
		normalized, err := json.Marshal(problem)
		require.NoError(t, err)
		assert.NotContains(t, string(normalized), email, "the answer does not repeat the address")
		bodies[string(normalized)] = email
	}
	assert.Len(t, bodies, 1, "every miss is the same problem: %v", bodies)
}

// A body without a usable address is a 400 and reaches no lookup.
func TestLookupAdminUser_BadBodyIs400(t *testing.T) {
	for name, body := range map[string]string{
		"no email":      `{}`,
		"empty email":   `{"email":""}`,
		"blank email":   `{"email":"  \t"}`,
		"oversized":     `{"email":"` + strings.Repeat("a", adminLookupEmailMaxLen+1) + `"}`,
		"unknown field": `{"email":"ada@example.com","search":"ada"}`,
		"not json":      `ada@example.com`,
		"wrong type":    `{"email":["ada@example.com"]}`,
	} {
		t.Run(name, func(t *testing.T) {
			// No expectation: the service must not be reached.
			req, rr := lookupAdminUser(t, servicesmocks.NewMockAdminServiceInterface(t), body)

			assert.Equal(t, http.StatusBadRequest, rr.Code, rr.Body.String())
			specconformance.AssertConformsToSpec(t, req, rr)
		})
	}
}

func TestLookupAdminUser_Failures(t *testing.T) {
	t.Run("service error", func(t *testing.T) {
		mockAdmin := servicesmocks.NewMockAdminServiceInterface(t)
		mockAdmin.On("LookupUser", mock.Anything, mock.Anything).Return(nil, errors.New("db down"))

		req, rr := lookupAdminUser(t, mockAdmin, `{"email":"ada@example.com"}`)

		assert.Equal(t, http.StatusInternalServerError, rr.Code)
		assert.NotContains(t, rr.Body.String(), "db down")
		specconformance.AssertConformsToSpec(t, req, rr)
	})

	t.Run("conversion error", func(t *testing.T) {
		mockAdmin := servicesmocks.NewMockAdminServiceInterface(t)
		mockAdmin.On("LookupUser", mock.Anything, mock.Anything).Return(&models.AdminUserDetail{ID: "not-a-uuid"}, nil)

		_, rr := lookupAdminUser(t, mockAdmin, `{"email":"ada@example.com"}`)

		assert.Equal(t, http.StatusInternalServerError, rr.Code)
	})
}

// TestGetAdminUser_ServiceError maps a service failure to 500.
func TestGetAdminUser_ServiceError(t *testing.T) {
	id := uuid.NewString()
	mockAdmin := servicesmocks.NewMockAdminServiceInterface(t)
	mockAdmin.On("GetUserDetail", mock.Anything, id).Return(nil, errors.New("db down"))
	srv := newAdminTestServer(&config.Config{}, &adminMockContainer{adminService: mockAdmin})

	req := httptest.NewRequest("GET", "/api/v1/admin/users/"+id, nil)
	rr := httptest.NewRecorder()
	mountAdminStrictRouter(srv).ServeHTTP(rr, req)
	assert.Equal(t, http.StatusInternalServerError, rr.Code)
}

// TestGetAdminUser_ConversionError maps a non-UUID stored id to 500.
func TestGetAdminUser_ConversionError(t *testing.T) {
	id := uuid.NewString()
	// Valid user id but a membership with a non-UUID team id → conversion fails.
	bad := &models.AdminUserDetail{
		ID: id, Email: "a@example.com", Name: "A",
		Organizations: []models.AdminUserOrganization{{ID: "not-a-uuid", Name: "X"}},
	}
	mockAdmin := servicesmocks.NewMockAdminServiceInterface(t)
	mockAdmin.On("GetUserDetail", mock.Anything, id).Return(bad, nil)
	srv := newAdminTestServer(&config.Config{}, &adminMockContainer{adminService: mockAdmin})

	req := httptest.NewRequest("GET", "/api/v1/admin/users/"+id, nil)
	rr := httptest.NewRecorder()
	mountAdminStrictRouter(srv).ServeHTTP(rr, req)
	assert.Equal(t, http.StatusInternalServerError, rr.Code)
}

// TestGetAdminUser_NotFound verifies an unknown id 404s (service returns nil).
func TestGetAdminUser_NotFound(t *testing.T) {
	id := uuid.NewString()
	mockAdmin := servicesmocks.NewMockAdminServiceInterface(t)
	mockAdmin.On("GetUserDetail", mock.Anything, id).Return(nil, nil)
	srv := newAdminTestServer(&config.Config{}, &adminMockContainer{adminService: mockAdmin})

	req := httptest.NewRequest("GET", "/api/v1/admin/users/"+id, nil)
	rr := httptest.NewRecorder()
	mountAdminStrictRouter(srv).ServeHTTP(rr, req)

	assert.Equal(t, http.StatusNotFound, rr.Code)
}

// TestGetAdminUser_InvalidUUID verifies a non-UUID id is rejected (400) by the
// generated binding layer before reaching the service.
func TestGetAdminUser_InvalidUUID(t *testing.T) {
	srv := newAdminTestServer(&config.Config{}, &adminMockContainer{
		adminService: servicesmocks.NewMockAdminServiceInterface(t),
	})

	req := httptest.NewRequest("GET", "/api/v1/admin/users/not-a-uuid", nil)
	rr := httptest.NewRecorder()
	mountAdminStrictRouter(srv).ServeHTTP(rr, req)

	assert.Equal(t, http.StatusBadRequest, rr.Code)
}

// TestGetAdminStats_VersionFallback verifies the "dev" fallback when the
// configured service version is empty.
func TestGetAdminStats_VersionFallback(t *testing.T) {
	mockAdmin := servicesmocks.NewMockAdminServiceInterface(t)
	mockAdmin.On("GetInstanceCounts", mock.Anything).Return(models.InstanceCounts{}, nil)

	srv := newAdminTestServer(&config.Config{}, &adminMockContainer{adminService: mockAdmin})

	resp, err := (&adminStrictServer{s: srv}).GetAdminStats(context.Background(), admingen.GetAdminStatsRequestObject{})
	require.NoError(t, err)
	stats, ok := resp.(admingen.GetAdminStats200JSONResponse)
	require.True(t, ok)
	assert.Equal(t, "dev", stats.Version)
}
