package services

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"errors"
	"log/slog"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/vibexp/vibexp/internal/config"
	"github.com/vibexp/vibexp/internal/external"
	extmocks "github.com/vibexp/vibexp/internal/external/mocks"
	"github.com/vibexp/vibexp/internal/models"
	"github.com/vibexp/vibexp/internal/repositories"
	repomocks "github.com/vibexp/vibexp/internal/repositories/mocks"
)

const (
	moveGHSourceTeamID = "44444444-4444-4444-8444-444444444444"
	moveGHAppConfigID  = "55555555-5555-4555-8555-555555555555"
)

type stubGitHubClientResolver struct {
	GitHubAppClientResolver
	forTeamFn func(ctx context.Context, teamID string) (*models.TeamGitHubApp, error)
	resolveFn func(ctx context.Context, owner models.GitHubAppOwner) (*ResolvedGitHubApp, error)
	evicted   []string
}

func (s *stubGitHubClientResolver) ForTeam(ctx context.Context, teamID string) (*models.TeamGitHubApp, error) {
	if s.forTeamFn != nil {
		return s.forTeamFn(ctx, teamID)
	}
	return &models.TeamGitHubApp{}, nil
}

func (s *stubGitHubClientResolver) Resolve(
	ctx context.Context, owner models.GitHubAppOwner,
) (*ResolvedGitHubApp, error) {
	if s.resolveFn != nil {
		return s.resolveFn(ctx, owner)
	}
	return nil, ErrGitHubAppNotConfigured
}

func (s *stubGitHubClientResolver) Evict(appConfigID string) {
	s.evicted = append(s.evicted, appConfigID)
}

type moveGHFixture struct {
	svc     *OrganizationGitHubAppService
	apps    *repomocks.MockGitHubAppConfigRepository
	insts   *repomocks.MockGitHubInstallationRepository
	teams   *repomocks.MockTeamRepository
	clients *stubGitHubClientResolver
	events  *auditEvents
}

func newMoveGHFixture(t *testing.T, role models.OrganizationRole) *moveGHFixture {
	t.Helper()
	orgs := repomocks.NewMockOrganizationRepository(t)
	orgs.EXPECT().GetMember(mock.Anything, testAuthzOrgID, testAuthzUserID).
		Return(&models.OrganizationMember{OrganizationID: testAuthzOrgID, UserID: testAuthzUserID, Role: role}, nil).Maybe()
	enc, err := NewEncryptionService(testEncryptionKey)
	require.NoError(t, err)
	apps := repomocks.NewMockGitHubAppConfigRepository(t)
	insts := repomocks.NewMockGitHubInstallationRepository(t)
	teams := repomocks.NewMockTeamRepository(t)
	clients := &stubGitHubClientResolver{}
	events := &auditEvents{}
	svc := NewOrganizationGitHubAppService(OrganizationGitHubAppServiceDeps{
		AppRepo:          apps,
		InstallationRepo: insts,
		Teams:            teams,
		Clients:          clients,
		Enc:              enc,
		Authz:            NewOrganizationAuthorizationService(orgs, &auditEvents{}),
		Config:           &config.Config{Frontend: config.FrontendConfig{BaseURL: "https://vibexp.test"}},
		AuditRecorder:    events,
		Logger:           slog.New(slog.DiscardHandler),
	})
	return &moveGHFixture{svc: svc, apps: apps, insts: insts, teams: teams, clients: clients, events: events}
}

func TestOrganizationGitHubApp_MoveFromTeam(t *testing.T) {
	ctx := context.Background()
	now := time.Now()

	t.Run("moves App and installation, evicts cache, audits without secrets", func(t *testing.T) {
		f := newMoveGHFixture(t, models.OrganizationRoleOwner)
		f.teams.EXPECT().GetByID(mock.Anything, moveGHSourceTeamID).Return(&models.Team{
			ID: moveGHSourceTeamID, Name: "Core", OrganizationID: testAuthzOrgID,
		}, nil).Once()
		f.apps.EXPECT().GetByOrganizationID(mock.Anything, testAuthzOrgID).
			Return(nil, repositories.ErrGitHubAppConfigNotFound).Once()
		f.apps.EXPECT().MoveTeamAppToOrganization(mock.Anything, moveGHSourceTeamID, testAuthzOrgID).
			Return(&models.GitHubAppConfig{
				ID:                     moveGHAppConfigID,
				OrganizationID:         testAuthzOrgID,
				AppID:                  "12345",
				AppSlug:                "acme-app",
				ClientID:               "Iv1.abc",
				PrivateKeyEncrypted:    "ENC_PRIVATE_KEY_SECRET",
				ClientSecretEncrypted:  "ENC_CLIENT_SECRET",
				WebhookSecretEncrypted: "ENC_WEBHOOK_SECRET",
				WebhookToken:           "tok-keep-same",
				CreatedAt:              now,
				UpdatedAt:              now,
				Version:                2,
			}, &models.GitHubInstallation{
				ID:                   "inst-1",
				OrganizationID:       testAuthzOrgID,
				AppConfigID:          moveGHAppConfigID,
				InstallationID:       98765,
				AccountLogin:         "acme-org",
				EncryptedAccessToken: "ENC_INSTALL_TOKEN",
				CreatedAt:            now,
			}, nil).Once()

		res, err := f.svc.MoveFromTeam(ctx, testAuthzUserID, testAuthzOrgID, moveGHSourceTeamID)
		require.NoError(t, err)
		assert.Equal(t, moveGHAppConfigID, res.App.ID)
		assert.Equal(t, testAuthzOrgID, res.App.OrganizationID)
		assert.Equal(t, "https://vibexp.test/api/v1/webhooks/github/tok-keep-same", res.App.WebhookURL)
		assert.True(t, res.Installation.Installed)
		assert.Equal(t, int64(98765), res.Installation.InstallationID)
		assert.Equal(t, "acme-org", res.Installation.AccountLogin)
		assert.Equal(t, []string{moveGHAppConfigID}, f.clients.evicted)

		require.Len(t, f.events.got, 1)
		ev := f.events.got[0]
		assert.Equal(t, models.AuditOpOrganizationSettingsUpdated, ev.Operation)
		assert.Equal(t, testAuthzOrgID, ev.OrganizationID)
		assert.Empty(t, ev.TeamID)
		meta := ev.Metadata
		assert.Equal(t, "move", meta["action"])
		assert.Equal(t, moveGHAppConfigID, meta["app_config_id"])
		assert.Equal(t, moveGHSourceTeamID, meta["source_team_id"])
		assert.Equal(t, "Core", meta["source_team_name"])
		assert.Equal(t, true, meta["installation_moved"])

		respJSON, err := json.Marshal(res)
		require.NoError(t, err)
		auditJSON, err := json.Marshal(f.events.got)
		require.NoError(t, err)
		for _, secret := range []string{
			"ENC_PRIVATE_KEY_SECRET", "ENC_CLIENT_SECRET", "ENC_WEBHOOK_SECRET", "ENC_INSTALL_TOKEN",
		} {
			assert.NotContains(t, string(respJSON), secret)
			assert.NotContains(t, string(auditJSON), secret)
		}
		assert.NotContains(t, string(auditJSON), "tok-keep-same", "webhook token must not appear in audit log")
	})

	t.Run("moves App without an installation cleanly", func(t *testing.T) {
		f := newMoveGHFixture(t, models.OrganizationRoleOwner)
		f.teams.EXPECT().GetByID(mock.Anything, moveGHSourceTeamID).Return(&models.Team{
			ID: moveGHSourceTeamID, Name: "Core", OrganizationID: testAuthzOrgID,
		}, nil).Once()
		f.apps.EXPECT().GetByOrganizationID(mock.Anything, testAuthzOrgID).
			Return(nil, repositories.ErrGitHubAppConfigNotFound).Once()
		f.apps.EXPECT().MoveTeamAppToOrganization(mock.Anything, moveGHSourceTeamID, testAuthzOrgID).
			Return(&models.GitHubAppConfig{
				ID: moveGHAppConfigID, OrganizationID: testAuthzOrgID, AppID: "12345", AppSlug: "acme-app",
				ClientID: "Iv1.abc", WebhookToken: "tok-no-inst", CreatedAt: now, UpdatedAt: now, Version: 2,
			}, nil, nil).Once()

		res, err := f.svc.MoveFromTeam(ctx, testAuthzUserID, testAuthzOrgID, moveGHSourceTeamID)
		require.NoError(t, err)
		assert.Equal(t, moveGHAppConfigID, res.App.ID)
		assert.False(t, res.Installation.Installed)
		assert.Empty(t, res.Installation.AccountLogin)
		assert.Zero(t, res.Installation.InstallationID)
		require.Len(t, f.events.got, 1)
		assert.Equal(t, false, f.events.got[0].Metadata["installation_moved"])
	})

	t.Run("refuses when organization already has an App", func(t *testing.T) {
		f := newMoveGHFixture(t, models.OrganizationRoleAdmin)
		f.teams.EXPECT().GetByID(mock.Anything, moveGHSourceTeamID).Return(&models.Team{
			ID: moveGHSourceTeamID, Name: "Core", OrganizationID: testAuthzOrgID,
		}, nil).Once()
		f.apps.EXPECT().GetByOrganizationID(mock.Anything, testAuthzOrgID).
			Return(&models.GitHubAppConfig{ID: "existing-org-app", OrganizationID: testAuthzOrgID}, nil).Once()

		_, err := f.svc.MoveFromTeam(ctx, testAuthzUserID, testAuthzOrgID, moveGHSourceTeamID)
		require.ErrorIs(t, err, ErrGitHubAppConfigExists)
		assert.Empty(t, f.clients.evicted)
		assert.Empty(t, f.events.got)
	})

	t.Run("refuses private workspace, foreign org, missing team App, and plain member", func(t *testing.T) {
		memberF := newMoveGHFixture(t, models.OrganizationRoleMember)
		_, err := memberF.svc.MoveFromTeam(ctx, testAuthzUserID, testAuthzOrgID, moveGHSourceTeamID)
		require.ErrorIs(t, err, ErrPermissionDenied)

		f := newMoveGHFixture(t, models.OrganizationRoleOwner)
		f.teams.EXPECT().GetByID(mock.Anything, moveGHSourceTeamID).Return(&models.Team{
			ID: moveGHSourceTeamID, OrganizationID: testAuthzOrgID, IsPersonal: true,
		}, nil).Once()
		_, err = f.svc.MoveFromTeam(ctx, testAuthzUserID, testAuthzOrgID, moveGHSourceTeamID)
		require.ErrorIs(t, err, ErrOrganizationCopySourceTeamNotFound)

		f.teams.EXPECT().GetByID(mock.Anything, moveGHSourceTeamID).Return(&models.Team{
			ID: moveGHSourceTeamID, OrganizationID: "99999999-9999-4999-8999-999999999999", IsPersonal: false,
		}, nil).Once()
		_, err = f.svc.MoveFromTeam(ctx, testAuthzUserID, testAuthzOrgID, moveGHSourceTeamID)
		require.ErrorIs(t, err, ErrOrganizationCopySourceTeamNotFound)

		f.teams.EXPECT().GetByID(mock.Anything, moveGHSourceTeamID).Return(&models.Team{
			ID: moveGHSourceTeamID, Name: "Empty", OrganizationID: testAuthzOrgID,
		}, nil).Once()
		f.apps.EXPECT().GetByOrganizationID(mock.Anything, testAuthzOrgID).
			Return(nil, repositories.ErrGitHubAppConfigNotFound).Once()
		f.apps.EXPECT().MoveTeamAppToOrganization(mock.Anything, moveGHSourceTeamID, testAuthzOrgID).
			Return(nil, nil, repositories.ErrGitHubAppConfigNotFound).Once()
		_, err = f.svc.MoveFromTeam(ctx, testAuthzUserID, testAuthzOrgID, moveGHSourceTeamID)
		require.ErrorIs(t, err, ErrSourceTeamSettingNotFound)
	})
}

func TestOrganizationGitHubApp_GetMigrationPreview(t *testing.T) {
	ctx := context.Background()

	t.Run("lists repositories exposed to shared teams and other teams' affected projects", func(t *testing.T) {
		f := newMoveGHFixture(t, models.OrganizationRoleOwner)
		ghClient := extmocks.NewMockGitHubAppClient(t)
		ghClient.EXPECT().GetInstallationRepositories(mock.Anything, int64(777), 1).Return([]models.GitHubRepository{
			{ID: 10, Name: "api", FullName: "acme/api", HTMLURL: "https://github.com/acme/api", Private: true},
		}, 1, nil).Once()
		f.clients.resolveFn = func(_ context.Context, owner models.GitHubAppOwner) (*ResolvedGitHubApp, error) {
			assert.Equal(t, moveGHSourceTeamID, owner.TeamID)
			return &ResolvedGitHubApp{Client: ghClient, AppConfigID: moveGHAppConfigID}, nil
		}

		f.teams.EXPECT().GetByID(mock.Anything, moveGHSourceTeamID).Return(&models.Team{
			ID: moveGHSourceTeamID, Name: "Core", OrganizationID: testAuthzOrgID,
		}, nil).Once()
		f.apps.EXPECT().GetByOrganizationID(mock.Anything, testAuthzOrgID).
			Return(nil, repositories.ErrGitHubAppConfigNotFound).Once()
		f.apps.EXPECT().GetByTeamID(mock.Anything, moveGHSourceTeamID).Return(&models.GitHubAppConfig{
			ID: moveGHAppConfigID, TeamID: moveGHSourceTeamID, AppID: "42", AppSlug: "acme-app",
		}, nil).Once()
		f.insts.EXPECT().GetByTeamID(mock.Anything, moveGHSourceTeamID).Return(&models.GitHubInstallation{
			ID: "inst-1", TeamID: moveGHSourceTeamID, InstallationID: 777, AccountLogin: "acme",
		}, nil).Once()
		f.apps.EXPECT().ListMigrationAffectedProjects(mock.Anything, testAuthzOrgID, moveGHSourceTeamID).
			Return([]models.GitHubMigrationAffectedProject{{
				ProjectID: "p-1", ProjectName: "Other Repo", ProjectSlug: "other-repo",
				TeamID: "t-other", TeamName: "Design", GitURL: "https://github.com/design/site",
			}}, 3, nil).Once()

		preview, err := f.svc.GetMigrationPreview(ctx, testAuthzUserID, testAuthzOrgID, moveGHSourceTeamID)
		require.NoError(t, err)
		assert.False(t, preview.OrganizationHasApp)
		assert.True(t, preview.Installed)
		assert.Equal(t, "acme", preview.AccountLogin)
		assert.Equal(t, 3, preview.SharedTeamsCount)
		assert.False(t, preview.RepositoriesUnavailable)
		require.Len(t, preview.Repositories, 1)
		assert.Equal(t, "acme/api", preview.Repositories[0].FullName)
		require.Len(t, preview.AffectedProjects, 1)
		assert.Equal(t, "Design", preview.AffectedProjects[0].TeamName)
	})

	t.Run("degrades gracefully when GitHub API is unreachable during preview", func(t *testing.T) {
		f := newMoveGHFixture(t, models.OrganizationRoleOwner)
		f.clients.resolveFn = func(_ context.Context, _ models.GitHubAppOwner) (*ResolvedGitHubApp, error) {
			return nil, errors.New("bad pem")
		}
		f.apps.EXPECT().GetByOrganizationID(mock.Anything, testAuthzOrgID).Return(&models.GitHubAppConfig{
			ID: moveGHAppConfigID, OrganizationID: testAuthzOrgID, AppID: "42", AppSlug: "acme-app",
		}, nil).Once()
		f.insts.EXPECT().GetByOrganizationID(mock.Anything, testAuthzOrgID).Return(&models.GitHubInstallation{
			ID: "inst-1", OrganizationID: testAuthzOrgID, InstallationID: 777, AccountLogin: "acme",
		}, nil).Once()
		f.apps.EXPECT().ListMigrationAffectedProjects(mock.Anything, testAuthzOrgID, "").
			Return(nil, 2, nil).Once()

		preview, err := f.svc.GetMigrationPreview(ctx, testAuthzUserID, testAuthzOrgID, "")
		require.NoError(t, err)
		assert.True(t, preview.OrganizationHasApp)
		assert.True(t, preview.Installed)
		assert.True(t, preview.RepositoriesUnavailable)
		assert.Empty(t, preview.Repositories)
	})

	t.Run("marks repositories unavailable when installation is suspended", func(t *testing.T) {
		f := newMoveGHFixture(t, models.OrganizationRoleOwner)
		suspendedAt := time.Now()
		f.apps.EXPECT().GetByOrganizationID(mock.Anything, testAuthzOrgID).Return(&models.GitHubAppConfig{
			ID: moveGHAppConfigID, OrganizationID: testAuthzOrgID, AppID: "42", AppSlug: "acme-app",
		}, nil).Once()
		f.insts.EXPECT().GetByOrganizationID(mock.Anything, testAuthzOrgID).Return(&models.GitHubInstallation{
			ID: "inst-1", OrganizationID: testAuthzOrgID, InstallationID: 777,
			AccountLogin: "acme", SuspendedAt: &suspendedAt,
		}, nil).Once()
		f.apps.EXPECT().ListMigrationAffectedProjects(mock.Anything, testAuthzOrgID, "").
			Return(nil, 2, nil).Once()

		preview, err := f.svc.GetMigrationPreview(ctx, testAuthzUserID, testAuthzOrgID, "")
		require.NoError(t, err)
		assert.True(t, preview.Installed)
		assert.True(t, preview.RepositoriesUnavailable)
		assert.Empty(t, preview.Repositories)
	})

	t.Run("refuses private workspace, foreign org team, App-less team, and plain member", func(t *testing.T) {
		memberF := newMoveGHFixture(t, models.OrganizationRoleMember)
		_, err := memberF.svc.GetMigrationPreview(ctx, testAuthzUserID, testAuthzOrgID, "")
		require.ErrorIs(t, err, ErrPermissionDenied)

		f := newMoveGHFixture(t, models.OrganizationRoleOwner)
		f.teams.EXPECT().GetByID(mock.Anything, moveGHSourceTeamID).Return(&models.Team{
			ID: moveGHSourceTeamID, OrganizationID: testAuthzOrgID, IsPersonal: true,
		}, nil).Once()
		_, err = f.svc.GetMigrationPreview(ctx, testAuthzUserID, testAuthzOrgID, moveGHSourceTeamID)
		require.ErrorIs(t, err, ErrOrganizationCopySourceTeamNotFound)

		f.teams.EXPECT().GetByID(mock.Anything, moveGHSourceTeamID).Return(&models.Team{
			ID: moveGHSourceTeamID, OrganizationID: "99999999-9999-4999-8999-999999999999", IsPersonal: false,
		}, nil).Once()
		_, err = f.svc.GetMigrationPreview(ctx, testAuthzUserID, testAuthzOrgID, moveGHSourceTeamID)
		require.ErrorIs(t, err, ErrOrganizationCopySourceTeamNotFound)

		f.teams.EXPECT().GetByID(mock.Anything, moveGHSourceTeamID).Return(&models.Team{
			ID: moveGHSourceTeamID, Name: "NoApp", OrganizationID: testAuthzOrgID, IsPersonal: false,
		}, nil).Once()
		f.apps.EXPECT().GetByOrganizationID(mock.Anything, testAuthzOrgID).
			Return(nil, repositories.ErrGitHubAppConfigNotFound).Once()
		f.apps.EXPECT().GetByTeamID(mock.Anything, moveGHSourceTeamID).
			Return(nil, repositories.ErrGitHubAppConfigNotFound).Once()
		_, err = f.svc.GetMigrationPreview(ctx, testAuthzUserID, testAuthzOrgID, moveGHSourceTeamID)
		require.ErrorIs(t, err, ErrSourceTeamSettingNotFound)
	})
}

func TestGitHubApp_PrivateWorkspaceAfterSwitchStopsWithClearError(t *testing.T) {
	ctx := context.Background()
	clients := &stubGitHubClientResolver{
		forTeamFn: func(_ context.Context, _ string) (*models.TeamGitHubApp, error) {
			return &models.TeamGitHubApp{
				TeamOverrideAllowed:     false,
				InheritsOrganizationApp: false,
			}, nil
		},
	}
	svc := &GitHubAppService{
		clients: clients,
		logger:  slog.New(slog.DiscardHandler),
	}

	// Status reports uninstalled cleanly without error.
	status, err := svc.GetInstallationStatus(ctx, "priv-ws")
	require.NoError(t, err)
	assert.False(t, status.Installed)
	assert.False(t, status.TeamOverrideAllowed)
	assert.False(t, status.InheritsOrganizationApp)

	// Listing repos, importing projects, and syncing blueprints all stop with clear error.
	_, err = svc.GetRepositories(ctx, "priv-ws", testAuthzUserID, 1)
	require.ErrorIs(t, err, ErrGitHubUnavailableForPrivateWorkspace)
	_, _, err = svc.ImportProjectFromRepository(ctx, testAuthzUserID, "priv-ws", 10)
	require.ErrorIs(t, err, ErrGitHubUnavailableForPrivateWorkspace)
	_, err = svc.ImportBlueprintsFromRepository(ctx, testAuthzUserID, "priv-ws", models.BlueprintImportRequest{
		RepositoryID: 10,
	})
	require.ErrorIs(t, err, ErrGitHubUnavailableForPrivateWorkspace)

	// Accessible repo URLs returns empty map so existing imported content remains viewable.
	urls, err := svc.GetAccessibleRepoURLs(ctx, "priv-ws")
	require.NoError(t, err)
	assert.Empty(t, urls)
}

func TestGitHubAppClientResolver_EvictAndVersionBumpDropsOldOwnerClient(t *testing.T) {
	ctx := context.Background()
	privKey, err := rsa.GenerateKey(rand.Reader, 2048)
	require.NoError(t, err)
	pemBytes := pem.EncodeToMemory(&pem.Block{
		Type:  "RSA PRIVATE KEY",
		Bytes: x509.MarshalPKCS1PrivateKey(privKey),
	})
	enc, err := NewEncryptionService(testEncryptionKey)
	require.NoError(t, err)
	encKey, err := enc.Encrypt(string(pemBytes))
	require.NoError(t, err)
	encSecret, err := enc.Encrypt("secret")
	require.NoError(t, err)

	repo := repomocks.NewMockGitHubAppConfigRepository(t)
	buildCount := 0
	resolver := NewGitHubAppClientResolver(repo, nil, enc, slog.New(slog.DiscardHandler)).(*githubAppClientResolver)
	resolver.build = func(_ *config.GitHubAppConfig, _ *slog.Logger) external.GitHubAppClient {
		buildCount++
		return extmocks.NewMockGitHubAppClient(t)
	}

	teamCfg := &models.GitHubAppConfig{
		ID: moveGHAppConfigID, TeamID: moveGHSourceTeamID, AppID: "42", ClientID: "Iv1.a",
		PrivateKeyEncrypted: encKey, ClientSecretEncrypted: encSecret, WebhookSecretEncrypted: encSecret, Version: 1,
	}
	orgCfg := &models.GitHubAppConfig{
		ID: moveGHAppConfigID, OrganizationID: testAuthzOrgID, AppID: "42", ClientID: "Iv1.a",
		PrivateKeyEncrypted: encKey, ClientSecretEncrypted: encSecret, WebhookSecretEncrypted: encSecret, Version: 2,
	}

	repo.EXPECT().GetByTeamID(mock.Anything, moveGHSourceTeamID).Return(teamCfg, nil).Once()
	first, err := resolver.Resolve(ctx, models.TeamGitHubAppOwner(moveGHSourceTeamID))
	require.NoError(t, err)
	assert.Equal(t, 1, buildCount)

	// Move evicts cache and bumps version; old owner no longer has an App, new owner builds fresh client.
	resolver.Evict(moveGHAppConfigID)
	repo.EXPECT().GetByTeamID(mock.Anything, moveGHSourceTeamID).
		Return(nil, repositories.ErrGitHubAppConfigNotFound).Once()
	_, err = resolver.Resolve(ctx, models.TeamGitHubAppOwner(moveGHSourceTeamID))
	require.ErrorIs(t, err, ErrGitHubAppNotConfigured)

	repo.EXPECT().GetByOrganizationID(mock.Anything, testAuthzOrgID).Return(orgCfg, nil).Once()
	second, err := resolver.Resolve(ctx, models.OrganizationGitHubAppOwner(testAuthzOrgID))
	require.NoError(t, err)
	assert.Equal(t, 2, buildCount)
	assert.NotSame(t, first.Client, second.Client)
}
