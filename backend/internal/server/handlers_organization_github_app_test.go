package server

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/vibexp/vibexp/internal/config"
	"github.com/vibexp/vibexp/internal/models"
	"github.com/vibexp/vibexp/internal/repositories"
	"github.com/vibexp/vibexp/internal/services"
	"github.com/vibexp/vibexp/internal/services/mocks"
	"github.com/vibexp/vibexp/internal/specconformance"
)

const (
	orgGitHubPath    = orgTestPath + "/" + orgTestID + "/settings/integrations/github"
	orgGitHubAppPath = orgGitHubPath + "/app"
	orgGitHubAppID   = "7d9f6d8e-1111-4222-8333-444455556666"
	orgGitHubAppBody = `{"app_id":"42","app_slug":"acme","client_id":"Iv1.a","private_key":"PEM","client_secret":"SHH"}`
)

type organizationGitHubContainer struct {
	BaseMockContainer
	github services.OrganizationGitHubAppServiceInterface
}

func (c *organizationGitHubContainer) OrganizationGitHubAppService() services.OrganizationGitHubAppServiceInterface {
	return c.github
}

func newOrgGitHubServer(svc services.OrganizationGitHubAppServiceInterface) *Server {
	r := chi.NewRouter()
	srv := &Server{
		container: &organizationGitHubContainer{github: svc}, logger: slog.New(slog.DiscardHandler), router: r,
		config: &config.Config{Security: config.SecurityConfig{EncryptionKey: "test-key"}},
	}
	srv.setupOrganizationsRoutes(r)
	return srv
}

// serveOrgGitHub sends one request and checks the response against the spec.
func serveOrgGitHub(t *testing.T, srv *Server, userID, method, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	if userID != "" {
		req = req.WithContext(context.WithValue(req.Context(), contextKeyUserID, userID))
	}
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	specconformance.AssertConformsToSpec(t, req, rec)
	return rec
}

func testOrgGitHubApp() models.GitHubAppConfigResponse {
	return models.GitHubAppConfigResponse{
		GitHubAppConfig: models.GitHubAppConfig{
			ID: orgGitHubAppID, OrganizationID: orgTestID, AppID: "42", AppSlug: "acme", ClientID: "Iv1.a",
			PrivateKeyEncrypted: "CIPHER-PK", ClientSecretEncrypted: "CIPHER-CS", WebhookSecretEncrypted: "CIPHER-WS",
			CreatedAt: time.Now(), UpdatedAt: time.Now(), Version: 3,
		},
		HasPrivateKey: true, HasClientSecret: true, HasWebhookSecret: true,
		WebhookURL: "https://vibexp.example/api/v1/webhooks/github/tok",
	}
}

func TestOrganizationGitHubApp_ResponsesHaveNoSecret(t *testing.T) {
	app := testOrgGitHubApp()
	slug := "acme"
	svc := mocks.NewMockOrganizationGitHubAppServiceInterface(t)
	svc.EXPECT().GetApp(mock.Anything, orgTestUserID, orgTestID).Return(&app, nil)
	svc.EXPECT().UpdateApp(mock.Anything, orgTestUserID, orgTestID, models.UpdateGitHubAppConfigRequest{AppSlug: &slug}).
		Return(&app, nil)
	svc.EXPECT().RotateWebhookToken(mock.Anything, orgTestUserID, orgTestID).Return(&app, nil)
	svc.EXPECT().CreateApp(mock.Anything, orgTestUserID, orgTestID, models.CreateGitHubAppConfigRequest{
		AppID: "42", AppSlug: "acme", ClientID: "Iv1.a", PrivateKey: "PEM", ClientSecret: "SHH",
	}).Return(&models.GitHubAppConfigCreated{GitHubAppConfigResponse: app, WebhookSecret: "once"}, nil)
	srv := newOrgGitHubServer(svc)

	for _, call := range []struct{ method, path, body string }{
		{http.MethodGet, orgGitHubAppPath, ""},
		{http.MethodPut, orgGitHubAppPath, `{"app_slug":"acme"}`},
		{http.MethodPost, orgGitHubAppPath + "/rotate-webhook-token", ""},
		{http.MethodPost, orgGitHubAppPath, orgGitHubAppBody},
	} {
		rec := serveOrgGitHub(t, srv, orgTestUserID, call.method, call.path, call.body)
		require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
		var got map[string]any
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &got))
		assert.Equal(t, orgTestID, got["organization_id"])
		assert.Equal(t, app.WebhookURL, got["webhook_url"])
		assert.NotContains(t, rec.Body.String(), "CIPHER")
		assert.NotContains(t, rec.Body.String(), "SHH")
		_, hasSecret := got["webhook_secret"]
		assert.Equal(t, call.body == orgGitHubAppBody, hasSecret, "%s %s", call.method, call.path)
	}
}

func TestOrganizationGitHubApp_OtherOperations(t *testing.T) {
	svc := mocks.NewMockOrganizationGitHubAppServiceInterface(t)
	srv := newOrgGitHubServer(svc)

	svc.EXPECT().DeleteApp(mock.Anything, orgTestUserID, orgTestID).Return(nil)
	assert.Equal(t, http.StatusNoContent,
		serveOrgGitHub(t, srv, orgTestUserID, http.MethodDelete, orgGitHubAppPath, "").Code)

	svc.EXPECT().Disconnect(mock.Anything, orgTestUserID, orgTestID).Return(nil).Once()
	svc.EXPECT().Disconnect(mock.Anything, orgTestUserID, orgTestID).
		Return(fmt.Errorf("x: %w", repositories.ErrGitHubInstallationNotFound)).Once()
	for range 2 {
		assert.Equal(t, http.StatusNoContent,
			serveOrgGitHub(t, srv, orgTestUserID, http.MethodDelete, orgGitHubPath+"/disconnect", "").Code)
	}

	svc.EXPECT().ValidateApp(mock.Anything, orgTestUserID, orgTestID).Return(&models.ValidateGitHubAppResponse{
		Message: "no", AppSlug: "other", Permissions: map[string]string{"contents": "read"},
		Details: models.ValidateGitHubAppDetails{ErrorDetails: "slug_mismatch", StatusCode: 200, ResponseTime: 3},
	}, nil)
	rec := serveOrgGitHub(t, srv, orgTestUserID, http.MethodPost, orgGitHubAppPath+"/validate", "")
	assert.JSONEq(t, `{"is_valid":false,"message":"no","app_slug":"other","permissions":{"contents":"read"},
		"details":{"error_details":"slug_mismatch","status_code":200,"response_time_ms":3}}`, rec.Body.String())
}

func TestOrganizationGitHubStatus(t *testing.T) {
	svc := mocks.NewMockOrganizationGitHubAppServiceInterface(t)
	srv := newOrgGitHubServer(svc)
	svc.EXPECT().GetInstallationStatus(mock.Anything, orgTestUserID, orgTestID).
		Return(&models.GitHubInstallationStatus{}, nil).Once()
	rec := serveOrgGitHub(t, srv, orgTestUserID, http.MethodGet, orgGitHubPath+"/status", "")
	assert.JSONEq(t, `{"installed":false}`, rec.Body.String())

	svc.EXPECT().GetInstallationStatus(mock.Anything, orgTestUserID, orgTestID).Return(&models.GitHubInstallationStatus{
		Installed: true, AccountLogin: "acme", InstallationID: 9, InstalledAt: time.Unix(0, 0).UTC(),
	}, nil).Once()
	rec = serveOrgGitHub(t, srv, orgTestUserID, http.MethodGet, orgGitHubPath+"/status", "")
	assert.JSONEq(t, `{"installed":true,"account_login":"acme","installation_id":9,"suspended":false,
		"installed_at":"1970-01-01T00:00:00Z"}`, rec.Body.String())
}

// orgInstallState reads the state out of the organization's install URL.
func orgInstallState(t *testing.T, srv *Server) string {
	t.Helper()
	rec := serveOrgGitHub(t, srv, orgTestUserID, http.MethodGet, orgGitHubPath+"/install-url", "")
	require.Equal(t, http.StatusOK, rec.Code)
	var got struct {
		InstallURL string `json:"install_url"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &got))
	assert.True(t, strings.HasPrefix(got.InstallURL, "https://github.com/apps/acme/installations/new?state="))
	parsed, err := url.Parse(got.InstallURL)
	require.NoError(t, err)
	return parsed.Query().Get("state")
}

func orgCallbackBody(state, code string) string {
	return fmt.Sprintf(`{"installation_id":9,"state":%q,"code":%q}`, state, code)
}

func TestOrganizationGitHubCallback(t *testing.T) {
	app := testOrgGitHubApp()
	svc := mocks.NewMockOrganizationGitHubAppServiceInterface(t)
	svc.EXPECT().GetApp(mock.Anything, orgTestUserID, orgTestID).Return(&app, nil)
	srv := newOrgGitHubServer(svc)
	state := orgInstallState(t, srv)

	svc.EXPECT().HandleInstallationCallback(mock.Anything, orgTestUserID, orgTestID, int64(9), "code").
		Return(true, nil).Once()
	rec := serveOrgGitHub(t, srv, orgTestUserID, http.MethodPost, orgGitHubPath+"/callback", orgCallbackBody(state, "code"))
	assert.Equal(t, http.StatusCreated, rec.Code)
	assert.JSONEq(t, `{"reconnected":true}`, rec.Body.String())

	// None of these reaches the service: it expects no further callback.
	for name, tc := range map[string]struct {
		state, code string
		want        int
	}{
		"no code":                             {state, "", http.StatusBadRequest},
		"forged state":                        {state + "x", "code", http.StatusBadRequest},
		"state of another App":                {srv.signGitHubState("organization."+orgTestID, "old-app", 0), "code", 400},
		"state of a team with the same id":    {srv.signGitHubState(orgTestID, app.ID, 0), "code", http.StatusForbidden},
		"state bound to another installation": {srv.signGitHubState("organization."+orgTestID, app.ID, 8), "code", 400},
	} {
		t.Run(name, func(t *testing.T) {
			rec := serveOrgGitHub(t, srv, orgTestUserID, http.MethodPost, orgGitHubPath+"/callback",
				orgCallbackBody(tc.state, tc.code))
			assert.Equal(t, tc.want, rec.Code, rec.Body.String())
		})
	}

	for wantCode, tc := range map[string]struct {
		err    error
		status int
	}{
		"installation_already_connected":  {services.ErrInstallationAlreadyConnected, http.StatusConflict},
		"installation_not_authorized":     {services.ErrInstallationNotAuthorized, http.StatusForbidden},
		"github_user_auth_not_configured": {services.ErrGitHubUserAuthUnavailable, http.StatusServiceUnavailable},
	} {
		svc.EXPECT().HandleInstallationCallback(mock.Anything, orgTestUserID, orgTestID, int64(9), "code").
			Return(false, tc.err).Once()
		rec := serveOrgGitHub(t, srv, orgTestUserID, http.MethodPost, orgGitHubPath+"/callback",
			orgCallbackBody(state, "code"))
		assert.Equal(t, tc.status, rec.Code)
		assert.Contains(t, rec.Body.String(), wantCode)
	}
}

// An organization's install state must not connect a team, even one whose id
// were the same.
func TestTeamGitHubCallback_RefusesAnOrganizationState(t *testing.T) {
	srv := newOrgGitHubServer(nil)
	state := srv.signGitHubState(githubStateOwner(models.OrganizationGitHubAppOwner(orgTestID)), orgGitHubAppID, 0)

	_, apiErr := srv.checkGitHubCallbackRequest(models.GitHubInstallCallbackRequest{
		InstallationID: 9, State: state, Code: "code",
	}, models.TeamGitHubAppOwner(orgTestID))

	require.NotNil(t, apiErr)
	assert.Equal(t, http.StatusForbidden, apiErr.Status)
}

func TestOrganizationGitHubApp_Errors(t *testing.T) {
	for name, tc := range map[string]struct {
		err      error
		status   int
		contains string
	}{
		"not a member":  {services.ErrOrganizationNotFound, http.StatusNotFound, "RESOURCE_NOT_FOUND"},
		"no permission": {services.ErrPermissionDenied, http.StatusForbidden, "FORBIDDEN"},
		"no app":        {services.ErrGitHubAppNotConfigured, http.StatusConflict, "This organization has no GitHub App"},
		"has an app":    {services.ErrGitHubAppConfigExists, http.StatusConflict, "This organization already has"},
		"app is taken":  {services.ErrGitHubAppAlreadyRegistered, http.StatusConflict, "GITHUB_APP_ALREADY_REGISTERED"},
		"conflict":      {services.ErrGitHubAppConfigConflict, http.StatusConflict, "GITHUB_APP_CONFIG_CONFLICT"},
		"unexpected":    {assert.AnError, http.StatusInternalServerError, "INTERNAL"},
	} {
		t.Run(name, func(t *testing.T) {
			svc := mocks.NewMockOrganizationGitHubAppServiceInterface(t)
			svc.EXPECT().CreateApp(mock.Anything, orgTestUserID, orgTestID, mock.Anything).Return(nil, tc.err)
			rec := serveOrgGitHub(t, newOrgGitHubServer(svc), orgTestUserID, http.MethodPost, orgGitHubAppPath, orgGitHubAppBody)
			assert.Equal(t, tc.status, rec.Code)
			assert.Contains(t, rec.Body.String(), tc.contains)
		})
	}
}

// Every operation reports a refusal, and none works without a user.
func TestOrganizationGitHubApp_EveryOperationIsGuarded(t *testing.T) {
	denied := services.ErrPermissionDenied
	svc := mocks.NewMockOrganizationGitHubAppServiceInterface(t)
	svc.EXPECT().GetApp(mock.Anything, orgTestUserID, orgTestID).Return(nil, denied)
	svc.EXPECT().CreateApp(mock.Anything, orgTestUserID, orgTestID, mock.Anything).Return(nil, denied)
	svc.EXPECT().UpdateApp(mock.Anything, orgTestUserID, orgTestID, mock.Anything).Return(nil, denied)
	svc.EXPECT().DeleteApp(mock.Anything, orgTestUserID, orgTestID).Return(denied)
	svc.EXPECT().ValidateApp(mock.Anything, orgTestUserID, orgTestID).Return(nil, denied)
	svc.EXPECT().RotateWebhookToken(mock.Anything, orgTestUserID, orgTestID).Return(nil, denied)
	svc.EXPECT().GetInstallationStatus(mock.Anything, orgTestUserID, orgTestID).Return(nil, denied)
	svc.EXPECT().Disconnect(mock.Anything, orgTestUserID, orgTestID).Return(denied)
	srv := newOrgGitHubServer(svc)

	for _, call := range []struct{ method, path, body string }{
		{http.MethodGet, orgGitHubPath + "/status", ""},
		{http.MethodGet, orgGitHubPath + "/install-url", ""},
		{http.MethodPost, orgGitHubPath + "/callback", orgCallbackBody("s", "c")},
		{http.MethodDelete, orgGitHubPath + "/disconnect", ""},
		{http.MethodGet, orgGitHubAppPath, ""},
		{http.MethodPost, orgGitHubAppPath, orgGitHubAppBody},
		{http.MethodPut, orgGitHubAppPath, `{}`},
		{http.MethodDelete, orgGitHubAppPath, ""},
		{http.MethodPost, orgGitHubAppPath + "/validate", ""},
		{http.MethodPost, orgGitHubAppPath + "/rotate-webhook-token", ""},
	} {
		assert.Equal(t, http.StatusForbidden,
			serveOrgGitHub(t, srv, orgTestUserID, call.method, call.path, call.body).Code, call.method+" "+call.path)
		assert.Equal(t, http.StatusUnauthorized,
			serveOrgGitHub(t, srv, "", call.method, call.path, call.body).Code, call.method+" "+call.path)
	}
}
