package services

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/vibexp/vibexp/internal/authz"
	"github.com/vibexp/vibexp/internal/config"
	"github.com/vibexp/vibexp/internal/external"
	"github.com/vibexp/vibexp/internal/models"
	"github.com/vibexp/vibexp/internal/repositories"
	"github.com/vibexp/vibexp/internal/repositories/mocks"
	"github.com/vibexp/vibexp/pkg/events"
)

const orgGitHubUser = "user-1"

// privateWorkspaceOverrides is the policy of a private workspace.
type privateWorkspaceOverrides struct{ stubOverrides }

func (o privateWorkspaceOverrides) ForTeam(
	ctx context.Context, teamID string,
) (*models.OrganizationTeamOverridePolicy, error) {
	policy, err := o.stubOverrides.ForTeam(ctx, teamID)
	policy.PrivateWorkspace = true
	return policy, err
}

// denyingOrganizationAuthz refuses everybody.
type denyingOrganizationAuthz struct {
	OrganizationAuthorizationServiceInterface
}

func (denyingOrganizationAuthz) Can(context.Context, string, string, authz.OrganizationPermission) error {
	return ErrPermissionDenied
}

func TestGitHubAppClientResolver_ForTeam(t *testing.T) {
	ctx := context.Background()
	none := repositories.ErrGitHubAppConfigNotFound
	boom := errors.New("connection reset")
	teamOwner := models.TeamGitHubAppOwner("team-a")
	orgOwner := models.OrganizationGitHubAppOwner(testProviderOrgID)

	for _, tc := range []struct {
		name      string
		overrides TeamOverrideChecker
		// team and org are what the reads return; nil means that the row exists.
		team, org         error
		asksTeam, asksOrg bool
		want              models.GitHubAppOwner
		wantAllowed       bool
		wantInherits      bool
		wantErr           bool
	}{
		{name: "the team's own wins", overrides: stubOverrides(true), asksTeam: true, want: teamOwner,
			wantAllowed: true, wantInherits: true},
		{name: "a team without one inherits", overrides: stubOverrides(true), team: none, asksTeam: true,
			asksOrg: true, want: orgOwner, wantAllowed: true, wantInherits: true},
		{name: "overrides off never reads the team's", overrides: stubOverrides(false), asksOrg: true,
			want: orgOwner, wantInherits: true},
		{name: "nobody has one", overrides: stubOverrides(true), team: none, org: none, asksTeam: true,
			asksOrg: true, wantAllowed: true, wantInherits: true},
		{name: "a private workspace keeps its own", overrides: privateWorkspaceOverrides{true}, asksTeam: true,
			want: teamOwner, wantAllowed: true},
		{name: "a private workspace does not inherit", overrides: privateWorkspaceOverrides{true}, team: none,
			asksTeam: true, wantAllowed: true},
		{name: "a private workspace with overrides off has nothing", overrides: privateWorkspaceOverrides{false}},
		{name: "an unreadable team App never falls back", overrides: stubOverrides(true), team: boom,
			asksTeam: true, wantErr: true},
		{name: "an unreadable organization App is an error", overrides: stubOverrides(false), org: boom,
			asksOrg: true, wantErr: true},
		{name: "an unreadable policy is an error", overrides: unreadableOverrides{}, wantErr: true},
		{name: "a missing policy service is an error", wantErr: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// The mock fails the test on a read that is not expected.
			repo := mocks.NewMockGitHubAppConfigRepository(t)
			r, built := newResolverForTest(t, repo)
			r.overrides = tc.overrides
			row := func(err error) *models.GitHubAppConfig {
				if err != nil {
					return nil
				}
				return &models.GitHubAppConfig{ID: "cfg"}
			}
			if tc.asksTeam {
				repo.EXPECT().GetByTeamID(ctx, "team-a").Return(row(tc.team), tc.team)
			}
			if tc.asksOrg {
				repo.EXPECT().GetByOrganizationID(ctx, testProviderOrgID).Return(row(tc.org), tc.org)
			}

			got, err := r.ForTeam(ctx, "team-a")

			assert.Zero(t, *built)
			if tc.wantErr {
				require.Error(t, err)
				assert.NotErrorIs(t, err, ErrGitHubAppNotConfigured)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tc.want, got.Owner)
			assert.Equal(t, tc.wantAllowed, got.TeamOverrideAllowed)
			assert.Equal(t, tc.wantInherits, got.InheritsOrganizationApp)
		})
	}
}

func TestResolver_ResolvesAnOrganizationsApp(t *testing.T) {
	ctx := context.Background()
	repo := mocks.NewMockGitHubAppConfigRepository(t)
	r, _ := newResolverForTest(t, repo)
	stored := storedAppConfig(t, r, "cfg-org", "", "3003", 1)
	stored.OrganizationID = testProviderOrgID
	repo.EXPECT().GetByOrganizationID(ctx, testProviderOrgID).Return(stored, nil)

	resolved, err := r.Resolve(ctx, models.OrganizationGitHubAppOwner(testProviderOrgID))

	require.NoError(t, err)
	assert.Equal(t, "cfg-org", resolved.AppConfigID)
	client, _ := resolved.Client.(*fakeResolvedClient)
	assert.Equal(t, "3003", client.appID)
}

// ownerResolver is a GitHubAppClientResolver with one App in effect. It
// remembers whose client was asked for.
type ownerResolver struct {
	client   external.GitHubAppClient
	app      models.TeamGitHubApp
	forErr   error
	resolved []models.GitHubAppOwner
}

func (r *ownerResolver) ForTeam(context.Context, string) (*models.TeamGitHubApp, error) {
	if r.forErr != nil {
		return nil, r.forErr
	}
	return &r.app, nil
}

func (r *ownerResolver) Resolve(_ context.Context, owner models.GitHubAppOwner) (*ResolvedGitHubApp, error) {
	r.resolved = append(r.resolved, owner)
	return &ResolvedGitHubApp{Client: r.client, AppConfigID: "cfg-org"}, nil
}

func (r *ownerResolver) Evict(string) {}

type orgGitHubFixture struct {
	svc           *OrganizationGitHubAppService
	apps          *mocks.MockGitHubAppConfigRepository
	installations *MockGitHubInstallationRepository
	client        *MockGitHubAppClient
	publisher     *MockEventPublisher
	events        *auditEvents
}

func newOrgGitHubFixture(t *testing.T, orgAuthz OrganizationAuthorizationServiceInterface) *orgGitHubFixture {
	t.Helper()
	enc, err := NewEncryptionService(testEncryptionKey)
	require.NoError(t, err)
	f := &orgGitHubFixture{
		apps: mocks.NewMockGitHubAppConfigRepository(t), installations: new(MockGitHubInstallationRepository),
		client: new(MockGitHubAppClient), publisher: new(MockEventPublisher), events: &auditEvents{},
	}
	cfg := &config.Config{}
	cfg.Frontend.BaseURL = "https://vibexp.example"
	f.svc = NewOrganizationGitHubAppService(OrganizationGitHubAppServiceDeps{
		AppRepo: f.apps, InstallationRepo: f.installations, Clients: &ownerResolver{client: f.client}, Enc: enc,
		Authz: orgAuthz, EventManager: f.publisher, Config: cfg, AuditRecorder: f.events,
		Logger: slog.New(slog.DiscardHandler),
	})
	return f
}

// requireOrgGitHubEvent checks the one audit event: it names the organization
// and no team.
func requireOrgGitHubEvent(t *testing.T, f *orgGitHubFixture, action string) {
	t.Helper()
	e := f.events.only(t)
	assert.Equal(t, models.AuditOpOrganizationSettingsUpdated, e.Operation)
	assert.Equal(t, testProviderOrgID, e.OrganizationID)
	assert.Empty(t, e.TeamID)
	assert.Equal(t, action, e.Metadata[teamSettingsMetaAction])
	assert.Equal(t, teamSettingsSurfaceGitHubApp, e.Metadata[teamSettingsMetaSurface])
}

func TestOrganizationGitHubApp_CreateEncryptsAndAudits(t *testing.T) {
	f := newOrgGitHubFixture(t, permissiveOrganizationAuthz{})
	req := validCreateRequest(t)
	req.ClientSecret = "Tz7Rq2Lm9Vx4Kw" // gitleaks:allow - test fixture, not a credential
	var stored *models.GitHubAppConfig
	f.apps.EXPECT().Create(mock.Anything, mock.Anything).RunAndReturn(
		func(_ context.Context, c *models.GitHubAppConfig) error { stored = c; c.ID = "cfg-org"; return nil })

	created, err := f.svc.CreateApp(context.Background(), orgGitHubUser, testProviderOrgID, req)

	require.NoError(t, err)
	assert.Equal(t, testProviderOrgID, stored.OrganizationID)
	assert.Empty(t, stored.TeamID)
	assert.NotContains(t, stored.PrivateKeyEncrypted, pemBody(req.PrivateKey)[:20])
	assert.NotEqual(t, req.ClientSecret, stored.ClientSecretEncrypted)
	assert.NotEqual(t, created.WebhookSecret, stored.WebhookSecretEncrypted)
	assert.Equal(t, "https://vibexp.example/api/v1/webhooks/github/"+stored.WebhookToken, created.WebhookURL)
	body, err := json.Marshal(created)
	require.NoError(t, err)
	for _, secret := range []string{pemBody(req.PrivateKey)[:20], req.ClientSecret,
		stored.PrivateKeyEncrypted, stored.ClientSecretEncrypted, stored.WebhookSecretEncrypted} {
		assert.NotContains(t, string(body), secret)
	}
	requireOrgGitHubEvent(t, f, teamSettingsActionCreate)
	assertNoSecretLeak(t, f.events.only(t), req.ClientSecret, pemBody(req.PrivateKey), created.WebhookSecret,
		stored.WebhookToken)
}

func TestOrganizationGitHubApp_UpdateRotateAndDelete(t *testing.T) {
	ctx := context.Background()
	owner := models.OrganizationGitHubAppOwner(testProviderOrgID)
	setup := func(t *testing.T) (*orgGitHubFixture, *models.GitHubAppConfig) {
		f := newOrgGitHubFixture(t, permissiveOrganizationAuthz{})
		stored := storedConfig(t, f.svc.apps)
		stored.TeamID, stored.OrganizationID = "", testProviderOrgID
		f.apps.EXPECT().GetByOrganizationID(mock.Anything, testProviderOrgID).Return(stored, nil)
		return f, stored
	}

	t.Run("update", func(t *testing.T) {
		f, _ := setup(t)
		f.apps.EXPECT().Update(mock.Anything, mock.Anything).Return(nil)
		slug := "renamed"
		got, err := f.svc.UpdateApp(ctx, orgGitHubUser, testProviderOrgID,
			models.UpdateGitHubAppConfigRequest{AppSlug: &slug})
		require.NoError(t, err)
		assert.Equal(t, "renamed", got.AppSlug)
		requireOrgGitHubEvent(t, f, teamSettingsActionUpdate)
	})
	t.Run("rotate", func(t *testing.T) {
		f, stored := setup(t)
		before := stored.WebhookToken
		f.apps.EXPECT().Update(mock.Anything, mock.Anything).Return(nil)
		got, err := f.svc.RotateWebhookToken(ctx, orgGitHubUser, testProviderOrgID)
		require.NoError(t, err)
		assert.NotContains(t, got.WebhookURL, before)
		requireOrgGitHubEvent(t, f, teamSettingsActionRotate)
	})
	t.Run("delete", func(t *testing.T) {
		f, stored := setup(t)
		f.apps.EXPECT().Delete(mock.Anything, owner, stored.ID).Return(nil)
		require.NoError(t, f.svc.DeleteApp(ctx, orgGitHubUser, testProviderOrgID))
		requireOrgGitHubEvent(t, f, teamSettingsActionDelete)
	})
	t.Run("get", func(t *testing.T) {
		f, stored := setup(t)
		got, err := f.svc.GetApp(ctx, orgGitHubUser, testProviderOrgID)
		require.NoError(t, err)
		assert.Equal(t, stored.ID, got.ID)
		assert.Empty(t, f.events.got)
	})
}

func TestOrganizationGitHubApp_Connect(t *testing.T) {
	ctx := context.Background()
	const installationID = int64(12345)
	notFound := repositories.ErrGitHubInstallationNotFound

	t.Run("stores the installation for the organization", func(t *testing.T) {
		f := newOrgGitHubFixture(t, permissiveOrganizationAuthz{})
		expectAuthorizedInstaller(f.client)
		f.client.On("GetInstallation", mock.Anything, installationID).Return(sampleInstallationInfo(), nil)
		f.installations.On("GetByInstallationID", mock.Anything, installationID).Return(nil, notFound)
		f.installations.On("GetByOrganizationID", mock.Anything, testProviderOrgID).Return(nil, notFound)
		var stored *models.GitHubInstallation
		f.installations.On("Create", mock.Anything, mock.Anything).
			Run(func(args mock.Arguments) { stored = args.Get(1).(*models.GitHubInstallation) }).Return(nil)
		f.publisher.On("Publish", mock.Anything, mock.MatchedBy(func(e events.Event) bool {
			payload, _ := e.Payload().(map[string]interface{})
			_, hasTeam := payload["team_id"]
			return payload["organization_id"] == testProviderOrgID && !hasTeam
		})).Return(nil)

		reconnected, err := f.svc.HandleInstallationCallback(
			ctx, orgGitHubUser, testProviderOrgID, installationID, testInstallCode)

		require.NoError(t, err)
		assert.False(t, reconnected)
		assert.Equal(t, testProviderOrgID, stored.OrganizationID)
		assert.Empty(t, stored.TeamID)
		assert.Equal(t, "cfg-org", stored.AppConfigID)
		f.publisher.AssertExpectations(t)
		requireOrgGitHubEvent(t, f, teamSettingsActionConnect)
	})

	t.Run("a caller without access on GitHub connects nothing", func(t *testing.T) {
		f := newOrgGitHubFixture(t, permissiveOrganizationAuthz{})
		f.client.On("ExchangeUserCode", mock.Anything, testInstallCode).Return(testInstallerGrant, nil)
		f.client.On("UserCanAccessInstallation", mock.Anything, testInstallerGrant, installationID).Return(false, nil)
		_, err := f.svc.HandleInstallationCallback(
			ctx, orgGitHubUser, testProviderOrgID, installationID, testInstallCode)
		require.ErrorIs(t, err, ErrInstallationNotAuthorized)
		assert.Empty(t, f.events.got)
	})

	t.Run("an installation of a team is not taken over", func(t *testing.T) {
		f := newOrgGitHubFixture(t, permissiveOrganizationAuthz{})
		expectAuthorizedInstaller(f.client)
		f.client.On("GetInstallation", mock.Anything, installationID).Return(sampleInstallationInfo(), nil)
		f.installations.On("GetByInstallationID", mock.Anything, installationID).
			Return(&models.GitHubInstallation{ID: "inst", TeamID: "team-a", InstallationID: installationID}, nil)
		_, err := f.svc.HandleInstallationCallback(
			ctx, orgGitHubUser, testProviderOrgID, installationID, testInstallCode)
		require.ErrorIs(t, err, ErrInstallationAlreadyConnected)
		assert.Empty(t, f.events.got)
	})
}

func TestOrganizationGitHubApp_StatusAndDisconnect(t *testing.T) {
	ctx := context.Background()
	f := newOrgGitHubFixture(t, permissiveOrganizationAuthz{})
	f.installations.On("GetByOrganizationID", mock.Anything, testProviderOrgID).Return(&models.GitHubInstallation{
		ID: "inst-org", OrganizationID: testProviderOrgID, InstallationID: 7, AccountLogin: "acme"}, nil)

	status, err := f.svc.GetInstallationStatus(ctx, orgGitHubUser, testProviderOrgID)
	require.NoError(t, err)
	assert.True(t, status.Installed)
	assert.Equal(t, "acme", status.AccountLogin)

	f.installations.On("Delete", mock.Anything, "inst-org", int64(7)).Return(nil)
	f.client.On("EvictCachedClient", int64(7)).Return().Maybe()
	f.publisher.On("Publish", mock.Anything, mock.Anything).Return(nil)
	require.NoError(t, f.svc.Disconnect(ctx, orgGitHubUser, testProviderOrgID))
	f.installations.AssertCalled(t, "Delete", mock.Anything, "inst-org", int64(7))
	requireOrgGitHubEvent(t, f, teamSettingsActionDisconnect)
}

// Without org.settings.update nothing is read or written: the repositories have
// no expectation.
func TestOrganizationGitHubApp_RefusesEveryOperation(t *testing.T) {
	ctx := context.Background()
	f := newOrgGitHubFixture(t, denyingOrganizationAuthz{})
	one := func(_ any, err error) error { return err }
	for name, err := range map[string]error{
		"create":   one(f.svc.CreateApp(ctx, orgGitHubUser, testProviderOrgID, validCreateRequest(t))),
		"get":      one(f.svc.GetApp(ctx, orgGitHubUser, testProviderOrgID)),
		"update":   one(f.svc.UpdateApp(ctx, orgGitHubUser, testProviderOrgID, models.UpdateGitHubAppConfigRequest{})),
		"delete":   f.svc.DeleteApp(ctx, orgGitHubUser, testProviderOrgID),
		"validate": one(f.svc.ValidateApp(ctx, orgGitHubUser, testProviderOrgID)),
		"rotate":   one(f.svc.RotateWebhookToken(ctx, orgGitHubUser, testProviderOrgID)),
		"status":   one(f.svc.GetInstallationStatus(ctx, orgGitHubUser, testProviderOrgID)),
		"connect": one(f.svc.HandleInstallationCallback(
			ctx, orgGitHubUser, testProviderOrgID, 1, testInstallCode)),
		"disconnect": f.svc.Disconnect(ctx, orgGitHubUser, testProviderOrgID),
	} {
		assert.ErrorIs(t, err, ErrPermissionDenied, name)
	}
	assert.Empty(t, f.events.got)
}

// With overrides off a team cannot set up its own App, but can still remove what
// it has.
func TestTeamGitHubApp_OverridesOff(t *testing.T) {
	ctx := context.Background()
	enc, err := NewEncryptionService(testEncryptionKey)
	require.NoError(t, err)
	repo := mocks.NewMockGitHubAppConfigRepository(t)
	apps := NewGitHubAppConfigService(repo, enc, permissiveProviderAuthz{}, stubOverrides(false), nil, "")
	installations := new(MockGitHubInstallationRepository)
	publisher := new(MockEventPublisher)
	svc := newCallbackTestServiceWithAuthz(
		installations, new(MockGitHubAppClient), publisher, allowAllAuthz{}).(*GitHubAppService)
	svc.overrides = stubOverrides(false)

	one := func(_ any, err error) error { return err }
	for name, err := range map[string]error{
		"create":        one(apps.CreateAppConfig(ctx, "team-a", orgGitHubUser, validCreateRequest(t))),
		"update":        one(apps.UpdateAppConfig(ctx, "team-a", orgGitHubUser, models.UpdateGitHubAppConfigRequest{})),
		"validate":      one(apps.ValidateAppConfig(ctx, "team-a", orgGitHubUser)),
		"rotate token":  one(apps.RotateWebhookToken(ctx, "team-a", orgGitHubUser)),
		"rotate secret": one(apps.RotateWebhookSecret(ctx, "team-a", orgGitHubUser)),
		"connect":       one(svc.HandleInstallationCallback(ctx, orgGitHubUser, "team-a", 1, testInstallCode)),
	} {
		var refused *TeamOverrideRefusedError
		require.ErrorAs(t, err, &refused, name)
		assert.Equal(t, models.OrganizationSettingGroupGitHub, refused.Group)
	}

	repo.EXPECT().GetByTeamID(mock.Anything, "team-a").
		Return(&models.GitHubAppConfig{ID: "cfg-1", TeamID: "team-a"}, nil)
	repo.EXPECT().Delete(mock.Anything, models.TeamGitHubAppOwner("team-a"), "cfg-1").Return(nil)
	require.NoError(t, apps.DeleteAppConfig(ctx, "team-a", orgGitHubUser))

	installations.On("GetByTeamID", mock.Anything, "team-a").
		Return(&models.GitHubInstallation{ID: "inst", TeamID: "team-a", InstallationID: 5}, nil)
	installations.On("Delete", mock.Anything, "inst", int64(5)).Return(nil)
	publisher.On("Publish", mock.Anything, mock.Anything).Return(nil)
	require.NoError(t, svc.DisconnectInstallation(ctx, orgGitHubUser, "team-a"))
}

func newInheritingGitHubService(
	installations *MockGitHubInstallationRepository, resolver *ownerResolver,
) *GitHubAppService {
	projects := new(MockProjectRepository)
	projects.On("ListGitURLToSlugByTeam", mock.Anything, mock.Anything, mock.Anything).Return(map[string]string{}, nil).Maybe()
	return NewGitHubAppService(GitHubAppServiceDeps{
		InstallationRepo: installations, ProjectRepo: projects, BlueprintRepo: new(MockBlueprintRepository),
		Clients: resolver, Overrides: stubOverrides(true), EncryptionSvc: new(MockEncryptionService),
		EventManager: new(MockEventPublisher), Authz: allowAllAuthz{}, Logger: slog.New(slog.DiscardHandler),
	}).(*GitHubAppService)
}

// A team that inherits works with the organization's installation AND the
// organization's client: the two always have the same owner.
func TestInheritingTeam_UsesTheOrganizationsAppAndInstallation(t *testing.T) {
	ctx := context.Background()
	owner := models.OrganizationGitHubAppOwner(testProviderOrgID)
	client := new(MockGitHubAppClient)
	resolver := &ownerResolver{client: client, app: models.TeamGitHubApp{Owner: owner, InheritsOrganizationApp: true}}
	installations := new(MockGitHubInstallationRepository)
	installations.On("GetByOrganizationID", mock.Anything, testProviderOrgID).Return(&models.GitHubInstallation{
		ID: "inst-org", OrganizationID: testProviderOrgID, InstallationID: 7, AccountLogin: "acme"}, nil)
	svc := newInheritingGitHubService(installations, resolver)

	client.On("GetInstallationRepositories", mock.Anything, int64(7), 1).
		Return([]models.GitHubRepository{{ID: 1, FullName: "acme/one"}}, 1, nil).Once()
	repos, err := svc.GetRepositories(ctx, "team-a", orgGitHubUser, 1)
	require.NoError(t, err)
	assert.Len(t, repos.Repositories, 1)
	assert.Equal(t, []models.GitHubAppOwner{owner}, resolver.resolved)

	status, err := svc.GetInstallationStatus(ctx, "team-a")
	require.NoError(t, err)
	require.NotNil(t, status.Source)
	assert.Equal(t, models.SettingSourceOrganization, *status.Source)
	assert.True(t, status.Installed)
	assert.False(t, status.TeamOverrideAllowed)

	// An installation that is gone from GitHub removes the organization's row.
	client.On("GetInstallationRepositories", mock.Anything, int64(7), 1).
		Return([]models.GitHubRepository{}, 0, goneInstallationErr())
	client.On("EvictCachedClient", int64(7)).Return().Maybe()
	installations.On("Delete", mock.Anything, "inst-org", int64(7)).Return(nil)
	_, err = svc.GetRepositories(ctx, "team-a", orgGitHubUser, 1)
	require.ErrorIs(t, err, external.ErrGitHubInstallationGone)
	installations.AssertCalled(t, "Delete", mock.Anything, "inst-org", int64(7))
	installations.AssertNotCalled(t, "GetByTeamID", mock.Anything, mock.Anything)
}

func TestInheritingTeam_NothingOrUnreadable(t *testing.T) {
	ctx := context.Background()
	// The installation repository expects no call.
	resolver := &ownerResolver{app: models.TeamGitHubApp{TeamOverrideAllowed: true}}
	svc := newInheritingGitHubService(new(MockGitHubInstallationRepository), resolver)
	status, err := svc.GetInstallationStatus(ctx, "team-a")
	require.NoError(t, err)
	assert.Equal(t, &models.TeamGitHubStatus{TeamOverrideAllowed: true}, status)
	_, err = svc.GetRepositories(ctx, "team-a", orgGitHubUser, 1)
	require.ErrorIs(t, err, repositories.ErrGitHubInstallationNotFound)

	resolver.forErr = errors.New("policy unavailable")
	_, err = svc.GetInstallationStatus(ctx, "team-a")
	require.ErrorIs(t, err, resolver.forErr)
	_, err = svc.GetRepositories(ctx, "team-a", orgGitHubUser, 1)
	require.ErrorIs(t, err, resolver.forErr)
}

// The main case of #1759: a team without an App imports blueprints through its
// organization's App.
func TestInheritingTeam_ImportsBlueprints(t *testing.T) {
	owner := models.OrganizationGitHubAppOwner(testProviderOrgID)
	installations, projects := new(MockGitHubInstallationRepository), new(MockProjectRepository)
	blueprints, client := new(MockBlueprintRepository), new(MockGitHubAppClient)
	project := setupImportLoggingMocks(installations, projects, client)
	installations.ExpectedCalls = nil
	installations.On("GetByOrganizationID", mock.Anything, testProviderOrgID).Return(&models.GitHubInstallation{
		ID: "inst-org", OrganizationID: testProviderOrgID, InstallationID: 99999}, nil)
	client.ExpectedCalls = removeMockCall(client.ExpectedCalls, "GetFileContent", "CLAUDE.md")
	client.On("GetFileContent", mock.Anything, int64(99999), "owner", "log-repo", "CLAUDE.md").
		Return(&external.GitHubFile{Path: "CLAUDE.md", Content: "# Agent config"}, nil)
	notFound := errors.New("not found")
	blueprints.On("GetByProjectIDAndPath", mock.Anything, "user-log", "team-log", project.ID, mock.Anything).
		Return(nil, notFound)
	blueprints.On("GetByProjectIDAndSlug", mock.Anything, "user-log", "team-log", project.ID, mock.Anything).
		Return(nil, notFound)
	blueprints.On("Create", mock.Anything, mock.MatchedBy(func(b *models.Blueprint) bool {
		return b.TeamID == "team-log"
	})).Return(nil)
	resolver := &ownerResolver{client: client, app: models.TeamGitHubApp{Owner: owner, InheritsOrganizationApp: true}}
	svc := newInheritingGitHubService(installations, resolver)
	svc.projectRepo, svc.blueprintRepo = projects, blueprints

	report, err := svc.ImportBlueprintsFromRepository(context.Background(), "user-log", "team-log", models.BlueprintImportRequest{RepositoryID: 111})

	require.NoError(t, err)
	assert.Equal(t, 1, report.TotalSuccessful)
	assert.NotEmpty(t, resolver.resolved)
	for _, resolved := range resolver.resolved {
		assert.Equal(t, owner, resolved)
	}
	blueprints.AssertExpectations(t)
	installations.AssertNotCalled(t, "GetByTeamID", mock.Anything, mock.Anything)
}
