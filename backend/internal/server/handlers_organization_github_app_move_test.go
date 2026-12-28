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
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/vibexp/vibexp/internal/models"
	"github.com/vibexp/vibexp/internal/services"
	"github.com/vibexp/vibexp/internal/services/mocks"
)

func TestOrganizationGitHubMigrationHandlers(t *testing.T) {
	const (
		sourceTeamID = "44444444-4444-4444-8444-444444444444"
		otherTeamID  = "55555555-5555-4555-8555-555555555555"
		projectID    = "66666666-6666-4666-8666-666666666666"
		previewPath  = orgGitHubPath + "/migration-preview"
		movePath     = orgGitHubAppPath + "/move-from-team"
		moveBody     = `{"source_team_id":"` + sourceTeamID + `"}`
	)

	t.Run("GET migration-preview returns repos and affected projects and conforms to spec", func(t *testing.T) {
		svc := mocks.NewMockOrganizationGitHubAppServiceInterface(t)
		srv := newOrgGitHubServer(svc)
		svc.EXPECT().GetMigrationPreview(mock.Anything, orgTestUserID, orgTestID, sourceTeamID).
			Return(&models.OrganizationGitHubMigrationPreview{
				OrganizationHasApp: false,
				AppID:              "42",
				AppSlug:            "acme-app",
				Installed:          true,
				AccountLogin:       "acme",
				SharedTeamsCount:   3,
				Repositories: []models.GitHubMigrationRepository{{
					ID: 1, Name: "api", FullName: "acme/api", HTMLURL: "https://github.com/acme/api", Private: true,
				}},
				AffectedProjects: []models.GitHubMigrationAffectedProject{{
					ProjectID: projectID, ProjectName: "Docs", ProjectSlug: "docs",
					TeamID: otherTeamID, TeamName: "Design", GitURL: "https://github.com/design/docs",
				}},
			}, nil).Once()

		rec := serveOrgGitHub(t, srv, orgTestUserID, http.MethodGet, previewPath+"?source_team_id="+sourceTeamID, "")
		require.Equal(t, http.StatusOK, rec.Code, "body: %s", rec.Body.String())

		var decoded map[string]any
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &decoded))
		assert.Equal(t, float64(3), decoded["shared_teams_count"])
		assert.Len(t, decoded["repositories"], 1)
		assert.Len(t, decoded["affected_projects"], 1)
	})

	t.Run("GET migration-preview without source_team_id marshals empty arrays and maps errors", func(t *testing.T) {
		svc := mocks.NewMockOrganizationGitHubAppServiceInterface(t)
		srv := newOrgGitHubServer(svc)

		rec := serveOrgGitHub(t, srv, "", http.MethodGet, previewPath, "")
		require.Equal(t, http.StatusUnauthorized, rec.Code)

		svc.EXPECT().GetMigrationPreview(mock.Anything, orgTestUserID, orgTestID, "").
			Return(&models.OrganizationGitHubMigrationPreview{
				OrganizationHasApp: false,
				SharedTeamsCount:   2,
			}, nil).Once()
		rec = serveOrgGitHub(t, srv, orgTestUserID, http.MethodGet, previewPath, "")
		require.Equal(t, http.StatusOK, rec.Code)
		assert.Contains(t, rec.Body.String(), `"repositories":[]`)
		assert.Contains(t, rec.Body.String(), `"affected_projects":[]`)

		rec = serveOrgGitHub(t, srv, orgTestUserID, http.MethodGet, previewPath+"?source_team_id=not-a-uuid", "")
		require.Equal(t, http.StatusBadRequest, rec.Code)

		svc.EXPECT().GetMigrationPreview(mock.Anything, orgTestUserID, orgTestID, "").
			Return(nil, services.ErrPermissionDenied).Once()
		rec = serveOrgGitHub(t, srv, orgTestUserID, http.MethodGet, previewPath, "")
		require.Equal(t, http.StatusForbidden, rec.Code)

		svc.EXPECT().GetMigrationPreview(mock.Anything, orgTestUserID, orgTestID, sourceTeamID).
			Return(nil, services.ErrOrganizationCopySourceTeamNotFound).Once()
		rec = serveOrgGitHub(t, srv, orgTestUserID, http.MethodGet, previewPath+"?source_team_id="+sourceTeamID, "")
		require.Equal(t, http.StatusNotFound, rec.Code)

		svc.EXPECT().GetMigrationPreview(mock.Anything, orgTestUserID, orgTestID, sourceTeamID).
			Return(nil, &services.SourceTeamSettingNotFoundError{Setting: "GitHub App"}).Once()
		rec = serveOrgGitHub(t, srv, orgTestUserID, http.MethodGet, previewPath+"?source_team_id="+sourceTeamID, "")
		require.Equal(t, http.StatusNotFound, rec.Code)
		assert.Contains(t, rec.Body.String(), "SOURCE_TEAM_SETTING_NOT_FOUND")

		svc.EXPECT().GetMigrationPreview(mock.Anything, orgTestUserID, orgTestID, "").
			Return(nil, errors.New("pq: internal-preview-secret")).Once()
		rec = serveOrgGitHub(t, srv, orgTestUserID, http.MethodGet, previewPath, "")
		require.Equal(t, http.StatusInternalServerError, rec.Code)
		assert.NotContains(t, rec.Body.String(), "internal-preview-secret")
	})

	t.Run("POST move-from-team returns 200 with and without installation and conforms to spec", func(t *testing.T) {
		svc := mocks.NewMockOrganizationGitHubAppServiceInterface(t)
		srv := newOrgGitHubServer(svc)
		now := time.Now()
		svc.EXPECT().MoveFromTeam(mock.Anything, orgTestUserID, orgTestID, sourceTeamID).
			Return(&models.MoveOrganizationGitHubAppResult{
				App: &models.GitHubAppConfigResponse{
					GitHubAppConfig: models.GitHubAppConfig{
						ID: orgGitHubAppID, OrganizationID: orgTestID, AppID: "42", AppSlug: "acme-app",
						ClientID: "Iv1.a", CreatedAt: now, UpdatedAt: now, Version: 2,
					},
					HasPrivateKey: true, HasClientSecret: true, HasWebhookSecret: true,
					WebhookURL: "https://vibexp.test/api/v1/webhooks/github/tok",
				},
				Installation: &models.GitHubInstallationStatus{
					Installed: true, AccountLogin: "acme", InstallationID: 99, InstalledAt: now,
				},
			}, nil).Once()

		rec := serveOrgGitHub(t, srv, orgTestUserID, http.MethodPost, movePath, moveBody)
		require.Equal(t, http.StatusOK, rec.Code, "body: %s", rec.Body.String())
		assert.Contains(t, rec.Body.String(), `"app_slug":"acme-app"`)
		assert.Contains(t, rec.Body.String(), `"account_login":"acme"`)

		svc.EXPECT().MoveFromTeam(mock.Anything, orgTestUserID, orgTestID, sourceTeamID).
			Return(&models.MoveOrganizationGitHubAppResult{
				App: &models.GitHubAppConfigResponse{
					GitHubAppConfig: models.GitHubAppConfig{
						ID: orgGitHubAppID, OrganizationID: orgTestID, AppID: "42", AppSlug: "acme-app",
						ClientID: "Iv1.a", CreatedAt: now, UpdatedAt: now, Version: 2,
					},
					HasPrivateKey: true, HasClientSecret: true, HasWebhookSecret: true,
					WebhookURL: "https://vibexp.test/api/v1/webhooks/github/tok",
				},
				Installation: &models.GitHubInstallationStatus{Installed: false},
			}, nil).Once()
		rec = serveOrgGitHub(t, srv, orgTestUserID, http.MethodPost, movePath, moveBody)
		require.Equal(t, http.StatusOK, rec.Code, "body: %s", rec.Body.String())
		assert.Contains(t, rec.Body.String(), `"installed":false`)
	})

	t.Run("POST move-from-team maps 400, 401, 403, 404, 409, and 500 without leaking", func(t *testing.T) {
		svc := mocks.NewMockOrganizationGitHubAppServiceInterface(t)
		srv := newOrgGitHubServer(svc)

		rec := serveOrgGitHub(t, srv, "", http.MethodPost, movePath, moveBody)
		require.Equal(t, http.StatusUnauthorized, rec.Code)

		rec = serveOrgGitHub(t, srv, orgTestUserID, http.MethodPost, movePath, `{}`)
		require.Equal(t, http.StatusBadRequest, rec.Code)

		rec = serveOrgGitHub(t, srv, orgTestUserID, http.MethodPost, movePath,
			`{"source_team_id":"`+sourceTeamID+`","replace":true}`)
		require.Equal(t, http.StatusBadRequest, rec.Code)

		svc.EXPECT().MoveFromTeam(mock.Anything, orgTestUserID, orgTestID, sourceTeamID).
			Return(nil, services.ErrPermissionDenied).Once()
		rec = serveOrgGitHub(t, srv, orgTestUserID, http.MethodPost, movePath, moveBody)
		require.Equal(t, http.StatusForbidden, rec.Code)

		svc.EXPECT().MoveFromTeam(mock.Anything, orgTestUserID, orgTestID, sourceTeamID).
			Return(nil, services.ErrOrganizationCopySourceTeamNotFound).Once()
		rec = serveOrgGitHub(t, srv, orgTestUserID, http.MethodPost, movePath, moveBody)
		require.Equal(t, http.StatusNotFound, rec.Code)

		svc.EXPECT().MoveFromTeam(mock.Anything, orgTestUserID, orgTestID, sourceTeamID).
			Return(nil, &services.SourceTeamSettingNotFoundError{Setting: "GitHub App"}).Once()
		rec = serveOrgGitHub(t, srv, orgTestUserID, http.MethodPost, movePath, moveBody)
		require.Equal(t, http.StatusNotFound, rec.Code)
		assert.Contains(t, rec.Body.String(), "SOURCE_TEAM_SETTING_NOT_FOUND")

		svc.EXPECT().MoveFromTeam(mock.Anything, orgTestUserID, orgTestID, sourceTeamID).
			Return(nil, services.ErrGitHubAppConfigExists).Once()
		rec = serveOrgGitHub(t, srv, orgTestUserID, http.MethodPost, movePath, moveBody)
		require.Equal(t, http.StatusConflict, rec.Code)
		assert.Contains(t, rec.Body.String(), "GITHUB_APP_CONFIG_EXISTS")

		svc.EXPECT().MoveFromTeam(mock.Anything, orgTestUserID, orgTestID, sourceTeamID).
			Return(nil, errors.New("pq: move-internal-secret")).Once()
		rec = serveOrgGitHub(t, srv, orgTestUserID, http.MethodPost, movePath, moveBody)
		require.Equal(t, http.StatusInternalServerError, rec.Code)
		assert.NotContains(t, rec.Body.String(), "move-internal-secret")
	})
}

type teamGitHubPrivateWorkspaceContainer struct {
	BaseMockContainer
	gh services.GitHubAppServiceInterface
}

func (c *teamGitHubPrivateWorkspaceContainer) GitHubAppService() services.GitHubAppServiceInterface {
	return c.gh
}

func TestTeamGitHubHandlers_PrivateWorkspaceUnavailableReturns403WithClearMessage(t *testing.T) {
	const teamID = "44444444-4444-4444-8444-444444444444"
	gh := mocks.NewMockGitHubAppServiceInterface(t)
	srv := &Server{
		container: &teamGitHubPrivateWorkspaceContainer{gh: gh},
		logger:    slog.New(slog.DiscardHandler),
	}

	call := func(method, path, body string, handler http.HandlerFunc, params map[string]string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		rctx := chi.NewRouteContext()
		for k, v := range params {
			rctx.URLParams.Add(k, v)
		}
		ctx := context.WithValue(req.Context(), chi.RouteCtxKey, rctx)
		ctx = context.WithValue(ctx, contextKeyUserID, orgTestUserID)
		rec := httptest.NewRecorder()
		handler(rec, req.WithContext(ctx))
		return rec
	}

	gh.EXPECT().GetRepositories(mock.Anything, teamID, orgTestUserID, 1).
		Return(nil, services.ErrGitHubUnavailableForPrivateWorkspace).Once()
	rec := call(http.MethodGet, "/api/v1/"+teamID+"/integrations/github/repositories", "",
		srv.handleGitHubRepositories, map[string]string{"team_id": teamID})
	require.Equal(t, http.StatusForbidden, rec.Code)
	assert.Contains(t, rec.Body.String(), "github_unavailable_for_private_workspace")
	assert.Contains(t, rec.Body.String(), "private workspaces")

	gh.EXPECT().ImportProjectFromRepository(mock.Anything, orgTestUserID, teamID, int64(123)).
		Return(nil, false, services.ErrGitHubUnavailableForPrivateWorkspace).Once()
	rec = call(http.MethodPost, "/api/v1/"+teamID+"/integrations/github/repositories/123/import-project", "",
		srv.handleGitHubImportProject, map[string]string{"team_id": teamID, "repo_id": "123"})
	require.Equal(t, http.StatusForbidden, rec.Code)
	assert.Contains(t, rec.Body.String(), "github_unavailable_for_private_workspace")

	gh.EXPECT().ImportBlueprintsFromRepository(mock.Anything, orgTestUserID, teamID, mock.Anything).
		Return(nil, services.ErrGitHubUnavailableForPrivateWorkspace).Once()
	rec = call(http.MethodPost, "/api/v1/"+teamID+"/integrations/github/import-blueprints",
		`{"repository_id":123}`, srv.handleGitHubImportBlueprints, map[string]string{"team_id": teamID})
	require.Equal(t, http.StatusForbidden, rec.Code)
	assert.Contains(t, rec.Body.String(), "github_unavailable_for_private_workspace")
}
