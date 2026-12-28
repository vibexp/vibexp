package server

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/vibexp/vibexp/internal/authz"
	"github.com/vibexp/vibexp/internal/config"
	"github.com/vibexp/vibexp/internal/models"
	repomocks "github.com/vibexp/vibexp/internal/repositories/mocks"
	"github.com/vibexp/vibexp/internal/server/openapispec"
	"github.com/vibexp/vibexp/internal/services"
	svcmocks "github.com/vibexp/vibexp/internal/services/mocks"
	"github.com/vibexp/vibexp/internal/specconformance"
)

// lockedSettingsContainer wires the real team-settings services over the real
// TeamOverridePolicyService so TestTeamSettingsLocked_EveryOperationRefused
// exercises the full handler -> service -> TeamOverridePolicyService path
// across every locked team-level setting (#1994).
type lockedSettingsContainer struct {
	BaseMockContainer
	teamAccess     services.TeamAccessResolver
	authz          services.AuthorizationServiceInterface
	overrides      services.TeamOverridePolicyServiceInterface
	modelProviders services.ModelProviderServiceInterface
	emailProvider  services.TeamEmailProviderServiceInterface
	githubAppCfg   services.GitHubAppConfigServiceInterface
	githubApp      services.GitHubAppServiceInterface
	searchSettings services.TeamSearchSettingsServiceInterface
	aiSummary      services.TeamAISummarySettingsServiceInterface
	freshness      services.FreshnessServiceInterface
	statuses       services.StatusManagementServiceInterface
	types          services.TypeServiceInterface
}

func (c *lockedSettingsContainer) TeamAccessResolver() services.TeamAccessResolver {
	return c.teamAccess
}

func (c *lockedSettingsContainer) AuthorizationService() services.AuthorizationServiceInterface {
	return c.authz
}

func (c *lockedSettingsContainer) TeamOverridePolicyService() services.TeamOverridePolicyServiceInterface {
	return c.overrides
}

func (c *lockedSettingsContainer) ModelProviderService() services.ModelProviderServiceInterface {
	return c.modelProviders
}

func (c *lockedSettingsContainer) TeamEmailProviderService() services.TeamEmailProviderServiceInterface {
	return c.emailProvider
}

func (c *lockedSettingsContainer) GitHubAppConfigService() services.GitHubAppConfigServiceInterface {
	return c.githubAppCfg
}

func (c *lockedSettingsContainer) GitHubAppService() services.GitHubAppServiceInterface {
	return c.githubApp
}

func (c *lockedSettingsContainer) TeamSearchSettingsService() services.TeamSearchSettingsServiceInterface {
	return c.searchSettings
}

func (c *lockedSettingsContainer) TeamAISummarySettingsService() services.TeamAISummarySettingsServiceInterface {
	return c.aiSummary
}

func (c *lockedSettingsContainer) FreshnessService() services.FreshnessServiceInterface {
	return c.freshness
}

func (c *lockedSettingsContainer) StatusManagementService() services.StatusManagementServiceInterface {
	return c.statuses
}

func (c *lockedSettingsContainer) TypeService() services.TypeServiceInterface {
	return c.types
}

// permissiveTeamAuthz grants every team permission so the test reaches the
// team-override lock for team owners, org owners and private workspace owners.
type permissiveTeamAuthz struct {
	role models.TeamMemberRole
}

func (a permissiveTeamAuthz) Can(context.Context, string, string, authz.Permission) error { return nil }
func (a permissiveTeamAuthz) Authorize(context.Context, string, string, authz.Permission) (models.TeamMemberRole, error) {
	return a.role, nil
}
func (a permissiveTeamAuthz) CanActOnResource(
	context.Context, string, string, string, authz.Permission, authz.Permission,
) error {
	return nil
}
func (a permissiveTeamAuthz) IsMember(context.Context, string, string) error { return nil }
func (a permissiveTeamAuthz) Allows(context.Context, string, string, authz.Permission) (bool, error) {
	return true, nil
}

type staticTeamAccess struct {
	access services.TeamAccess
}

func (s staticTeamAccess) ResolveTeamAccess(context.Context, string, string) (services.TeamAccess, error) {
	return s.access, nil
}

func mountLockedTeamSettingsRoutes(srv *Server, r chi.Router) {
	srv.setupModelProvidersRoutes(r)
	srv.mountTeamEmailProviderRoutes(r)
	srv.mountGitHubAppConfigRoutes(r)
	srv.setupGitHubIntegrationRoutes(r)
	srv.setupTeamSettingsRoutes(r)
	srv.setupFreshnessRoutes(r)
	srv.setupStatusesRoutes(r)
	srv.setupTypesRoutes(r)
}

func newLockedTeamSettingsServer(
	t *testing.T, orgID, teamID string, privateWorkspace bool, role models.TeamMemberRole,
) *Server {
	t.Helper()
	logger := slog.New(slog.DiscardHandler)
	allOn := models.TeamOverridePolicy{}
	for _, g := range models.AllOrganizationSettingGroups() {
		allOn[g] = true
	}

	orgRepo := repomocks.NewMockOrganizationRepository(t)
	orgRepo.EXPECT().GetTeamOverridePolicyForTeam(mock.Anything, teamID).Return(&models.OrganizationTeamOverridePolicy{
		OrganizationID:   orgID,
		PrivateWorkspace: privateWorkspace,
		Policy:           allOn,
	}, nil).Maybe()

	orgAuthz := services.NewOrganizationAuthorizationService(orgRepo, nil)
	overrides := services.NewTeamOverridePolicyService(orgRepo, orgAuthz, nil, logger)
	teamAuthz := permissiveTeamAuthz{role: role}
	access := services.TeamAccess{Level: services.TeamAccessMember, Role: role}
	if role == authz.RoleManager {
		// An organization owner who is also a member of the team has owner
		// access; test with member level so every operation reaches the
		// service-level override lock (a non-member manager is already refused
		// on content surfaces by teamValidationMiddleware).
		access = services.TeamAccess{Level: services.TeamAccessMember, Role: models.TeamMemberRoleOwner}
	}

	modelRepo := repomocks.NewMockModelProviderRepository(t)
	enc, err := services.NewEncryptionService("12345678901234567890123456789012")
	require.NoError(t, err)
	cfg := &config.Config{
		Security: config.SecurityConfig{EncryptionKey: "12345678901234567890123456789012"},
	}

	mpSvc := services.NewModelProviderService(modelRepo, enc, cfg, teamAuthz, overrides)
	emailSvc := services.NewTeamEmailProviderService(services.TeamEmailProviderServiceDeps{
		Repo:      repomocks.NewMockTeamEmailProviderRepository(t),
		Overrides: overrides,
		Authz:     teamAuthz,
		Config:    cfg,
		Logger:    logger,
	})
	ghCfgSvc := services.NewGitHubAppConfigService(
		repomocks.NewMockGitHubAppConfigRepository(t), enc, teamAuthz, overrides, nil, "https://example.com",
	)
	ghSvc := services.NewGitHubAppService(services.GitHubAppServiceDeps{
		Authz:     teamAuthz,
		Overrides: overrides,
		Logger:    logger,
	})
	searchSvc := services.NewTeamSearchSettingsService(
		repomocks.NewMockTeamSearchSettingsRepository(t),
		repomocks.NewMockOrganizationSearchSettingsRepository(t),
		overrides, teamAuthz, nil, logger,
	)
	aiSvc := services.NewTeamAISummarySettingsService(
		repomocks.NewMockTeamAISummarySettingsRepository(t),
		repomocks.NewMockOrganizationAISummarySettingsRepository(t),
		overrides, services.NewModelProviderResolver(modelRepo, overrides), teamAuthz, nil,
	)
	freshnessResolver := services.NewFreshnessResolver(
		repomocks.NewMockTeamFreshnessSettingsRepository(t),
		repomocks.NewMockFreshnessRuleRepository(t),
		repomocks.NewMockOrganizationFreshnessRepository(t),
		overrides,
	)
	freshnessSvc := services.NewFreshnessService(services.FreshnessServiceDeps{
		Resolver: freshnessResolver,
		Authz:    teamAuthz,
		Logger:   logger,
	})
	statusRepo := repomocks.NewMockTeamStatusRepository(t)
	statusSvc := services.NewStatusManagementService(
		statusRepo, services.NewStatusCatalogService(statusRepo), teamAuthz, overrides, nil, logger,
	)
	typeSvc := services.NewTypeService(
		repomocks.NewMockTypeRepository(t),
		repomocks.NewMockTeamRepository(t),
		teamAuthz, overrides, nil, logger,
	)

	c := &lockedSettingsContainer{
		teamAccess:     staticTeamAccess{access: access},
		authz:          teamAuthz,
		overrides:      overrides,
		modelProviders: mpSvc,
		emailProvider:  emailSvc,
		githubAppCfg:   ghCfgSvc,
		githubApp:      ghSvc,
		searchSettings: searchSvc,
		aiSummary:      aiSvc,
		freshness:      freshnessSvc,
		statuses:       statusSvc,
		types:          typeSvc,
	}

	r := chi.NewRouter()
	srv := &Server{container: c, logger: logger, config: cfg, router: r}
	mountLockedTeamSettingsRoutes(srv, r)
	return srv
}

// TestTeamSettingsLocked_EveryOperationRefused verifies #1994 acceptance
// criterion 1: every team-level create/update/probe/copy/connect operation is
// refused with 403 TEAM_OVERRIDE_NOT_ALLOWED naming the organization's
// settings — even while all override policy flags are still true — for team
// owners, organization owners, and private workspaces.
func TestTeamSettingsLocked_EveryOperationRefused(t *testing.T) {
	const (
		orgID    = "11111111-1111-4111-8111-111111111111"
		teamID   = "22222222-2222-4222-8222-222222222222"
		userID   = "33333333-3333-4333-8333-333333333333"
		itemID   = "44444444-4444-4444-8444-444444444444"
		sourceID = "55555555-5555-4555-8555-555555555555"
	)

	createModelProviderBody := `{"name":"Main","provider_type":"openai_compatible","model":"gpt-4o"}`
	updateModelProviderBody := `{"name":"Renamed"}`
	validateModelProviderBody := `{"provider_type":"openai_compatible","base_url":"https://api.example.com/v1","model":"gpt-4o"}`
	listModelsBody := `{"provider_type":"openai_compatible","base_url":"https://api.example.com/v1"}`
	emailBody := `{"provider_type":"sendgrid","secret":"sg-key","from_address":"noreply@example.com"}`
	createGHAppBody := `{"app_id":"123","app_slug":"my-app","client_id":"cid","private_key":"pk","client_secret":"cs"}`
	updateGHAppBody := `{"app_slug":"new-slug"}`
	ghCallbackBody := `{"installation_id":42,"state":"s","code":"c"}`
	searchBody := `{"recency_ranking_enabled":true,"rank_weight_relevance":1,"rank_weight_created":0,"rank_weight_updated":0,"rank_half_life_days":30}`
	aiSummaryBody := `{"enabled":true,"model_provider_id":null,"top_n":5,"style":"concise","max_output_tokens":512}`
	createRuleBody := `{"resource_types":["artifact"],"threshold_days":30,"enabled":true}`
	updateRuleBody := `{"project_id":null,"resource_types":["artifact"],"mediums":[],"threshold_days":30,"enabled":true}`
	freshnessSettingsBody := `{"interval_seconds":7200,"reversibility_enabled":true}`
	createStatusBody := `{"resource_type":"artifact","slug":"in-review","name":"In review"}`
	renameStatusBody := `{"name":"Under review"}`
	createTypeBody := `{"resource_type":"artifacts","slug":"rfc","name":"RFC"}`
	copyTypesBody := fmt.Sprintf(`{"source_team_id":%q}`, sourceID)

	operations := []struct {
		name  string
		meth  string
		path  string
		body  string
		group models.OrganizationSettingGroup
	}{
		{"create model provider", http.MethodPost, "/model-providers", createModelProviderBody, models.OrganizationSettingGroupModelProviders},
		{"create model provider (settings)", http.MethodPost, "/settings/model-providers", createModelProviderBody, models.OrganizationSettingGroupModelProviders},
		{"update model provider", http.MethodPut, "/model-providers/" + itemID, updateModelProviderBody, models.OrganizationSettingGroupModelProviders},
		{"update model provider (settings)", http.MethodPut, "/settings/model-providers/" + itemID, updateModelProviderBody, models.OrganizationSettingGroupModelProviders},
		{"validate model provider", http.MethodPost, "/model-providers/validate", validateModelProviderBody, models.OrganizationSettingGroupModelProviders},
		{"validate model provider (settings)", http.MethodPost, "/settings/model-providers/validate", validateModelProviderBody, models.OrganizationSettingGroupModelProviders},
		{"list provider models", http.MethodPost, "/model-providers/models", listModelsBody, models.OrganizationSettingGroupModelProviders},
		{"list provider models (settings)", http.MethodPost, "/settings/model-providers/models", listModelsBody, models.OrganizationSettingGroupModelProviders},
		{"upsert email provider", http.MethodPut, "/email-provider", emailBody, models.OrganizationSettingGroupEmail},
		{"upsert email provider (settings)", http.MethodPut, "/settings/email-provider", emailBody, models.OrganizationSettingGroupEmail},
		{"test email provider", http.MethodPost, "/email-provider/test", emailBody, models.OrganizationSettingGroupEmail},
		{"test email provider (settings)", http.MethodPost, "/settings/email-provider/test", emailBody, models.OrganizationSettingGroupEmail},
		{"create GitHub App", http.MethodPost, "/integrations/github/app", createGHAppBody, models.OrganizationSettingGroupGitHub},
		{"create GitHub App (settings)", http.MethodPost, "/settings/github-app", createGHAppBody, models.OrganizationSettingGroupGitHub},
		{"update GitHub App", http.MethodPut, "/integrations/github/app", updateGHAppBody, models.OrganizationSettingGroupGitHub},
		{"update GitHub App (settings)", http.MethodPut, "/settings/github-app", updateGHAppBody, models.OrganizationSettingGroupGitHub},
		{"validate GitHub App", http.MethodPost, "/integrations/github/app/validate", "", models.OrganizationSettingGroupGitHub},
		{"validate GitHub App (settings)", http.MethodPost, "/settings/github-app/validate", "", models.OrganizationSettingGroupGitHub},
		{"rotate GitHub webhook token", http.MethodPost, "/integrations/github/app/rotate-webhook-token", "", models.OrganizationSettingGroupGitHub},
		{"rotate GitHub webhook token (settings)", http.MethodPost, "/settings/github-app/rotate-webhook-token", "", models.OrganizationSettingGroupGitHub},
		{"GitHub install URL", http.MethodGet, "/integrations/github/install-url", "", models.OrganizationSettingGroupGitHub},
		{"GitHub callback", http.MethodPost, "/integrations/github/callback", ghCallbackBody, models.OrganizationSettingGroupGitHub},
		{"update search settings", http.MethodPut, "/settings/search", searchBody, models.OrganizationSettingGroupSearch},
		{"update AI summary settings", http.MethodPut, "/settings/ai-summary", aiSummaryBody, models.OrganizationSettingGroupAISummary},
		{"create freshness rule", http.MethodPost, "/freshness/rules", createRuleBody, models.OrganizationSettingGroupFreshness},
		{"update freshness rule", http.MethodPut, "/freshness/rules/" + itemID, updateRuleBody, models.OrganizationSettingGroupFreshness},
		{"update freshness settings", http.MethodPut, "/settings/freshness", freshnessSettingsBody, models.OrganizationSettingGroupFreshness},
		{"create custom status", http.MethodPost, "/statuses", createStatusBody, models.OrganizationSettingGroupStatuses},
		{"rename custom status", http.MethodPatch, "/statuses/" + itemID, renameStatusBody, models.OrganizationSettingGroupStatuses},
		{"create custom artifact type", http.MethodPost, "/types", createTypeBody, models.OrganizationSettingGroupArtifactTypes},
		{"copy artifact types from team", http.MethodPost, "/settings/types/copy", copyTypesBody, models.OrganizationSettingGroupArtifactTypes},
	}

	callers := []struct {
		name             string
		privateWorkspace bool
		role             models.TeamMemberRole
	}{
		{"team owner", false, models.TeamMemberRoleOwner},
		{"organization owner", false, authz.RoleManager},
		{"private workspace", true, models.TeamMemberRoleOwner},
	}

	for _, caller := range callers {
		t.Run(caller.name, func(t *testing.T) {
			srv := newLockedTeamSettingsServer(t, orgID, teamID, caller.privateWorkspace, caller.role)
			for _, op := range operations {
				t.Run(op.name, func(t *testing.T) {
					req := httptest.NewRequest(op.meth, "/api/v1/"+teamID+op.path, strings.NewReader(op.body))
					req.Header.Set("Content-Type", "application/json")
					req = req.WithContext(context.WithValue(req.Context(), contextKeyUserID, userID))
					rec := httptest.NewRecorder()

					srv.ServeHTTP(rec, req)

					require.Equal(t, http.StatusForbidden, rec.Code, "body: %s", rec.Body.String())
					specconformance.AssertConformsToSpec(t, req, rec)

					var problem struct {
						Code     string         `json:"code"`
						Detail   string         `json:"detail"`
						Metadata map[string]any `json:"metadata"`
					}
					require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &problem))
					assert.Equal(t, "TEAM_OVERRIDE_NOT_ALLOWED", problem.Code)
					assert.Contains(t, problem.Detail, "organization's settings")
					assert.Equal(t, string(op.group), problem.Metadata["setting_group"])
					assert.Equal(t, orgID, problem.Metadata["organization_id"])
				})
			}
		})
	}
}

// TestTeamSettingsLocked_DeletesStillWorkBeforeAndAfterSwitch verifies #1994
// acceptance criterion 3: deleting stored team settings (including statuses,
// artifact types, and disconnecting GitHub) succeeds both while the override
// policy is on and after it is switched off.
func TestTeamSettingsLocked_DeletesStillWorkBeforeAndAfterSwitch(t *testing.T) {
	const (
		orgID  = "11111111-1111-4111-8111-111111111111"
		teamID = "22222222-2222-4222-8222-222222222222"
		userID = "33333333-3333-4333-8333-333333333333"
		itemID = "44444444-4444-4444-8444-444444444444"
	)

	for _, policyOn := range []bool{true, false} {
		label := "before switch (overrides on)"
		if !policyOn {
			label = "after switch (overrides off)"
		}
		t.Run(label, func(t *testing.T) {
			logger := slog.New(slog.DiscardHandler)
			policy := models.TeamOverridePolicy{}
			for _, g := range models.AllOrganizationSettingGroups() {
				policy[g] = policyOn
			}
			orgRepo := repomocks.NewMockOrganizationRepository(t)
			orgRepo.EXPECT().GetTeamOverridePolicyForTeam(mock.Anything, teamID).Return(&models.OrganizationTeamOverridePolicy{
				OrganizationID: orgID, Policy: policy,
			}, nil).Maybe()
			overrides := services.NewTeamOverridePolicyService(
				orgRepo, services.NewOrganizationAuthorizationService(orgRepo, nil), nil, logger)
			teamAuthz := permissiveTeamAuthz{role: models.TeamMemberRoleOwner}
			cfg := &config.Config{Security: config.SecurityConfig{EncryptionKey: "12345678901234567890123456789012"}}
			enc, err := services.NewEncryptionService(cfg.Security.EncryptionKey)
			require.NoError(t, err)

			// 1. Model provider delete (even last provider).
			mpRepo := repomocks.NewMockModelProviderRepository(t)
			mpRepo.EXPECT().GetByID(mock.Anything, teamID, itemID).Return(&models.ModelProvider{ID: itemID}, nil).Once()
			mpRepo.EXPECT().Delete(mock.Anything, teamID, itemID).Return(nil).Once()
			mpSvc := services.NewModelProviderService(mpRepo, enc, cfg, teamAuthz, overrides)

			// 2. Email provider delete.
			emailRepo := repomocks.NewMockTeamEmailProviderRepository(t)
			emailRepo.EXPECT().Delete(mock.Anything, teamID).Return(nil).Once()
			emailSvc := services.NewTeamEmailProviderService(services.TeamEmailProviderServiceDeps{
				Repo: emailRepo, Overrides: overrides, Authz: teamAuthz, Config: cfg, Logger: logger,
			})

			// 3. GitHub App config delete.
			ghCfgRepo := repomocks.NewMockGitHubAppConfigRepository(t)
			ghCfgRepo.EXPECT().GetByTeamID(mock.Anything, teamID).Return(&models.GitHubAppConfig{ID: itemID, TeamID: teamID}, nil).Once()
			ghCfgRepo.EXPECT().Delete(mock.Anything, models.TeamGitHubAppOwner(teamID), itemID).Return(nil).Once()
			ghCfgSvc := services.NewGitHubAppConfigService(ghCfgRepo, enc, teamAuthz, overrides, nil, "https://example.com")

			// 4. GitHub disconnect.
			ghSvc := svcmocks.NewMockGitHubAppServiceInterface(t)
			ghSvc.EXPECT().DisconnectInstallation(mock.Anything, userID, teamID).Return(nil).Once()

			// 5. Search & AI summary resets.
			searchRepo := repomocks.NewMockTeamSearchSettingsRepository(t)
			searchRepo.EXPECT().Delete(mock.Anything, teamID).Return(nil).Once()
			searchSvc := services.NewTeamSearchSettingsService(
				searchRepo, repomocks.NewMockOrganizationSearchSettingsRepository(t),
				overrides, teamAuthz, nil, logger)

			aiRepo := repomocks.NewMockTeamAISummarySettingsRepository(t)
			aiRepo.EXPECT().Delete(mock.Anything, teamID).Return(nil).Once()
			aiSvc := services.NewTeamAISummarySettingsService(
				aiRepo, repomocks.NewMockOrganizationAISummarySettingsRepository(t),
				overrides, services.NewModelProviderResolver(mpRepo, overrides), teamAuthz, nil)

			// 6. Freshness rule delete & settings reset.
			ruleRepo := repomocks.NewMockFreshnessRuleRepository(t)
			ruleRepo.EXPECT().GetByID(mock.Anything, teamID, itemID).Return(&models.FreshnessRule{ID: itemID, TeamID: teamID}, nil).Once()
			ruleRepo.EXPECT().Delete(mock.Anything, teamID, itemID).Return(true, nil).Once()
			resFreshRepo := repomocks.NewMockResourceFreshnessRepository(t)
			resFreshRepo.EXPECT().RemoveRule(mock.Anything, itemID).Return(int64(0), nil).Once()
			freshSettingsRepo := repomocks.NewMockTeamFreshnessSettingsRepository(t)
			freshSettingsRepo.EXPECT().Delete(mock.Anything, teamID).Return(nil).Once()
			schedRepo := repomocks.NewMockFreshnessScheduleRepository(t)
			schedRepo.EXPECT().SyncTeam(mock.Anything, teamID).Return(nil).Times(2)
			freshnessSvc := services.NewFreshnessService(services.FreshnessServiceDeps{
				Rules: ruleRepo, Freshness: resFreshRepo, Settings: freshSettingsRepo,
				Schedules: schedRepo,
				Resolver: services.NewFreshnessResolver(
					freshSettingsRepo, ruleRepo, repomocks.NewMockOrganizationFreshnessRepository(t), overrides),
				Authz: teamAuthz, Logger: logger,
			})

			// 7. Status delete.
			statusRepo := repomocks.NewMockTeamStatusRepository(t)
			statusRepo.EXPECT().GetByID(mock.Anything, teamID, itemID).
				Return(&models.TeamStatus{ID: itemID, TeamID: teamID, ResourceType: models.StatusResourceTypeArtifact, Slug: "old", Name: "Old"}, nil).Once()
			statusRepo.EXPECT().DeleteAndReassign(mock.Anything, teamID, itemID, models.StatusActive, mock.Anything).
				Return(&models.TeamStatus{ID: itemID, TeamID: teamID, ResourceType: models.StatusResourceTypeArtifact, Slug: "old", Name: "Old"}, 2, nil).Once()
			statusAudit := services.NewTeamSettingsAuditService(
				repomocks.NewMockTeamSettingsAuditRepository(t), teamAuthz,
				repomocks.NewMockUserRepository(t), repomocks.NewMockTeamRepository(t), logger)
			statusSvc := services.NewStatusManagementService(
				statusRepo, services.NewStatusCatalogService(statusRepo), teamAuthz, overrides, statusAudit, logger)

			// 8. Artifact type delete.
			typeRepo := repomocks.NewMockTypeRepository(t)
			typeRepo.EXPECT().DeleteCustom(mock.Anything, teamID, itemID, "general").Return(nil).Once()
			typeSvc := services.NewTypeService(typeRepo, repomocks.NewMockTeamRepository(t), teamAuthz, overrides, nil, logger)

			c := &lockedSettingsContainer{
				teamAccess: staticTeamAccess{access: services.TeamAccess{
					Level: services.TeamAccessMember, Role: models.TeamMemberRoleOwner,
				}},
				authz: teamAuthz, overrides: overrides, modelProviders: mpSvc, emailProvider: emailSvc,
				githubAppCfg: ghCfgSvc, githubApp: ghSvc, searchSettings: searchSvc, aiSummary: aiSvc,
				freshness: freshnessSvc, statuses: statusSvc, types: typeSvc,
			}
			r := chi.NewRouter()
			srv := &Server{container: c, logger: logger, config: cfg, router: r}
			mountLockedTeamSettingsRoutes(srv, r)

			deletes := []struct {
				path       string
				wantStatus int
			}{
				{"/model-providers/" + itemID, http.StatusNoContent},
				{"/settings/email-provider", http.StatusNoContent},
				{"/settings/github-app", http.StatusNoContent},
				{"/integrations/github/disconnect", http.StatusNoContent},
				{"/settings/search", http.StatusNoContent},
				{"/settings/ai-summary", http.StatusNoContent},
				{"/freshness/rules/" + itemID, http.StatusNoContent},
				{"/settings/freshness", http.StatusNoContent},
				{"/statuses/" + itemID, http.StatusOK},
				{"/types/" + itemID, http.StatusNoContent},
			}
			for _, d := range deletes {
				req := httptest.NewRequest(http.MethodDelete, "/api/v1/"+teamID+d.path, nil)
				req = req.WithContext(context.WithValue(req.Context(), contextKeyUserID, userID))
				rec := httptest.NewRecorder()
				srv.ServeHTTP(rec, req)
				assert.Equal(t, d.wantStatus, rec.Code, "%s: %s", d.path, rec.Body.String())
			}
		})
	}
}

// TestTeamSettingsLocked_DeprecatedInOpenAPISpec ensures every locked team
// setting operation is marked deprecated in the OpenAPI spec while delete and
// read/usage operations remain non-deprecated (#1994).
func TestTeamSettingsLocked_DeprecatedInOpenAPISpec(t *testing.T) {
	var spec struct {
		Paths map[string]map[string]json.RawMessage `json:"paths"`
	}
	require.NoError(t, json.Unmarshal(openapispec.JSON, &spec))

	isDeprecated := func(t *testing.T, path, method string) bool {
		t.Helper()
		pathItem, ok := spec.Paths[path]
		require.True(t, ok, "path %s missing from spec", path)
		raw, exists := pathItem[method]
		require.True(t, exists, "%s %s missing from spec", method, path)
		var op struct {
			Deprecated bool `json:"deprecated"`
		}
		require.NoError(t, json.Unmarshal(raw, &op))
		return op.Deprecated
	}

	wantDeprecated := map[string][]string{
		"/api/v1/{team_id}/model-providers":                              {"post"},
		"/api/v1/{team_id}/model-providers/{id}":                         {"put"},
		"/api/v1/{team_id}/model-providers/validate":                     {"post"},
		"/api/v1/{team_id}/model-providers/models":                       {"post"},
		"/api/v1/{team_id}/settings/model-providers":                     {"post"},
		"/api/v1/{team_id}/settings/model-providers/{id}":                {"put"},
		"/api/v1/{team_id}/settings/model-providers/validate":            {"post"},
		"/api/v1/{team_id}/settings/model-providers/models":              {"post"},
		"/api/v1/{team_id}/email-provider":                               {"put"},
		"/api/v1/{team_id}/email-provider/test":                          {"post"},
		"/api/v1/{team_id}/settings/email-provider":                      {"put"},
		"/api/v1/{team_id}/settings/email-provider/test":                 {"post"},
		"/api/v1/{team_id}/integrations/github/app":                      {"post", "put"},
		"/api/v1/{team_id}/integrations/github/app/validate":             {"post"},
		"/api/v1/{team_id}/integrations/github/app/rotate-webhook-token": {"post"},
		"/api/v1/{team_id}/settings/github-app":                          {"post", "put"},
		"/api/v1/{team_id}/settings/github-app/validate":                 {"post"},
		"/api/v1/{team_id}/settings/github-app/rotate-webhook-token":     {"post"},
		"/api/v1/{team_id}/integrations/github/install-url":              {"get"},
		"/api/v1/{team_id}/integrations/github/callback":                 {"post"},
		"/api/v1/{team_id}/settings/search":                              {"put"},
		"/api/v1/{team_id}/settings/ai-summary":                          {"put"},
		"/api/v1/{team_id}/freshness/rules":                              {"post"},
		"/api/v1/{team_id}/freshness/rules/{rule_id}":                    {"put"},
		"/api/v1/{team_id}/settings/freshness":                           {"put"},
		"/api/v1/{team_id}/statuses":                                     {"post"},
		"/api/v1/{team_id}/statuses/{id}":                                {"patch"},
		"/api/v1/{team_id}/types":                                        {"post"},
		"/api/v1/{team_id}/settings/types/copy":                          {"post"},
	}

	wantActive := map[string][]string{
		"/api/v1/{team_id}/model-providers/{id}":                                      {"delete"},
		"/api/v1/{team_id}/settings/email-provider":                                   {"delete"},
		"/api/v1/{team_id}/settings/github-app":                                       {"delete"},
		"/api/v1/{team_id}/integrations/github/disconnect":                            {"delete"},
		"/api/v1/{team_id}/integrations/github/status":                                {"get"},
		"/api/v1/{team_id}/integrations/github/repositories":                          {"get"},
		"/api/v1/{team_id}/integrations/github/repositories/{repo_id}/import-project": {"post"},
		"/api/v1/{team_id}/integrations/github/import-blueprints":                     {"post"},
		"/api/v1/{team_id}/settings/search":                                           {"delete"},
		"/api/v1/{team_id}/settings/ai-summary":                                       {"delete"},
		"/api/v1/{team_id}/freshness/rules/{rule_id}":                                 {"delete"},
		"/api/v1/{team_id}/settings/freshness":                                        {"delete"},
		"/api/v1/{team_id}/statuses/{id}":                                             {"delete"},
		"/api/v1/{team_id}/types/{id}":                                                {"delete"},
	}

	for path, methods := range wantDeprecated {
		for _, method := range methods {
			assert.True(t, isDeprecated(t, path, method), "%s %s must be marked deprecated", method, path)
		}
	}
	for path, methods := range wantActive {
		for _, method := range methods {
			assert.False(t, isDeprecated(t, path, method), "%s %s must not be marked deprecated", method, path)
		}
	}
}
