package services

import (
	"context"
	"errors"
	"fmt"
	"log/slog"

	"github.com/vibexp/vibexp/internal/authz"
	"github.com/vibexp/vibexp/internal/config"
	"github.com/vibexp/vibexp/internal/models"
	"github.com/vibexp/vibexp/internal/repositories"
	"github.com/vibexp/vibexp/internal/services/audit"
	"github.com/vibexp/vibexp/pkg/events"
)

// OrganizationGitHubAppServiceInterface manages the GitHub App of an
// organization and its installation, which the organization's teams use when
// they have no App of their own (#1759).
//
// Every method needs org.settings.update and returns the errors of
// OrganizationAuthorizationServiceInterface.Authorize. An organization without
// an App is ErrGitHubAppNotConfigured, except that GetInstallationStatus reports
// nothing installed and Disconnect returns
// repositories.ErrGitHubInstallationNotFound. No method returns a stored
// credential.
type OrganizationGitHubAppServiceInterface interface {
	// CreateApp registers the App. The webhook secret is generated and is in the
	// returned payload only.
	CreateApp(ctx context.Context, userID, organizationID string,
		req models.CreateGitHubAppConfigRequest) (*models.GitHubAppConfigCreated, error)
	GetApp(ctx context.Context, userID, organizationID string) (*models.GitHubAppConfigResponse, error)
	UpdateApp(ctx context.Context, userID, organizationID string,
		req models.UpdateGitHubAppConfigRequest) (*models.GitHubAppConfigResponse, error)
	// DeleteApp removes the App and its installation.
	DeleteApp(ctx context.Context, userID, organizationID string) error
	// ValidateApp asks GitHub about the stored credentials. A failed check is a
	// result, not an error.
	ValidateApp(ctx context.Context, userID, organizationID string) (*models.ValidateGitHubAppResponse, error)
	RotateWebhookToken(ctx context.Context, userID, organizationID string) (*models.GitHubAppConfigResponse, error)

	GetInstallationStatus(ctx context.Context, userID, organizationID string,
	) (*models.GitHubInstallationStatus, error)
	// HandleInstallationCallback connects installationID once code shows that the
	// caller has access to it on GitHub (#463). It returns whether the
	// installation was connected before.
	HandleInstallationCallback(ctx context.Context, userID, organizationID string, installationID int64, code string,
	) (bool, error)
	// Disconnect removes the installation and keeps the App.
	Disconnect(ctx context.Context, userID, organizationID string) error
	// GetMigrationPreview lists the repositories exposed to shared teams and
	// the projects on other shared teams linked through team-level Apps (#1998).
	GetMigrationPreview(ctx context.Context, userID, organizationID, sourceTeamID string,
	) (*models.OrganizationGitHubMigrationPreview, error)
	// MoveFromTeam atomically moves a shared team's GitHub App and connected
	// installation to the organization, evicts cached clients, and audits (#1998).
	MoveFromTeam(ctx context.Context, userID, organizationID, sourceTeamID string,
	) (*models.MoveOrganizationGitHubAppResult, error)
}

// OrganizationGitHubAppService implements OrganizationGitHubAppServiceInterface.
type OrganizationGitHubAppService struct {
	authz   OrganizationAuthorizationServiceInterface
	appRepo repositories.GitHubAppConfigRepository
	teams   repositories.TeamRepository
	clients GitHubAppClientResolver
	audit   audit.Recorder
	logger  *slog.Logger
	// apps and installations lend the parts that do not depend on the kind of
	// owner. Their team operations are never called, so they have no team
	// authorization service and refuse if one is.
	apps          *GitHubAppConfigService
	installations *GitHubAppService
}

var _ OrganizationGitHubAppServiceInterface = (*OrganizationGitHubAppService)(nil)

// OrganizationGitHubAppServiceDeps groups the dependencies of the service. Wire
// fills it via wire.Struct. A nil AuditRecorder audits nothing.
type OrganizationGitHubAppServiceDeps struct {
	AppRepo          repositories.GitHubAppConfigRepository
	InstallationRepo repositories.GitHubInstallationRepository
	Teams            repositories.TeamRepository
	Clients          GitHubAppClientResolver
	Enc              EncryptionServiceInterface
	Authz            OrganizationAuthorizationServiceInterface
	EventManager     events.EventPublisher
	Config           *config.Config
	AuditRecorder    audit.Recorder
	Logger           *slog.Logger
}

// NewOrganizationGitHubAppService creates the service.
func NewOrganizationGitHubAppService(deps OrganizationGitHubAppServiceDeps) *OrganizationGitHubAppService {
	logger := deps.Logger
	if logger == nil {
		logger = slog.New(slog.DiscardHandler)
	}
	return &OrganizationGitHubAppService{
		authz:   deps.Authz,
		appRepo: deps.AppRepo,
		teams:   deps.Teams,
		clients: deps.Clients,
		audit:   deps.AuditRecorder,
		logger:  logger,
		apps: NewGitHubAppConfigService(deps.AppRepo, deps.Enc, nil, nil, deps.Clients,
			deps.Config.Frontend.BaseURL, WithGitHubAppConfigAuditRecorder(deps.AuditRecorder)),
		installations: &GitHubAppService{
			installationRepo:    deps.InstallationRepo,
			clients:             deps.Clients,
			encryptionSvc:       deps.Enc,
			eventManager:        deps.EventManager,
			logger:              logger,
			teamSettingsAuditor: teamSettingsAuditor{recorder: deps.AuditRecorder},
		},
	}
}

// authorized returns the organization as an owner once the caller may change
// its settings.
func (s *OrganizationGitHubAppService) authorized(
	ctx context.Context, userID, organizationID string,
) (models.GitHubAppOwner, error) {
	if err := s.authz.Can(ctx, userID, organizationID, authz.OrganizationSettingsUpdate); err != nil {
		return models.GitHubAppOwner{}, err
	}
	return models.OrganizationGitHubAppOwner(organizationID), nil
}

// CreateApp implements OrganizationGitHubAppServiceInterface.
func (s *OrganizationGitHubAppService) CreateApp(
	ctx context.Context, userID, organizationID string, req models.CreateGitHubAppConfigRequest,
) (*models.GitHubAppConfigCreated, error) {
	owner, err := s.authorized(ctx, userID, organizationID)
	if err != nil {
		return nil, err
	}
	return s.apps.createApp(ctx, owner, userID, req)
}

// GetApp implements OrganizationGitHubAppServiceInterface.
func (s *OrganizationGitHubAppService) GetApp(
	ctx context.Context, userID, organizationID string,
) (*models.GitHubAppConfigResponse, error) {
	owner, err := s.authorized(ctx, userID, organizationID)
	if err != nil {
		return nil, err
	}
	return s.apps.getApp(ctx, owner)
}

// UpdateApp implements OrganizationGitHubAppServiceInterface.
func (s *OrganizationGitHubAppService) UpdateApp(
	ctx context.Context, userID, organizationID string, req models.UpdateGitHubAppConfigRequest,
) (*models.GitHubAppConfigResponse, error) {
	owner, err := s.authorized(ctx, userID, organizationID)
	if err != nil {
		return nil, err
	}
	return s.apps.updateApp(ctx, owner, userID, req)
}

// DeleteApp implements OrganizationGitHubAppServiceInterface.
func (s *OrganizationGitHubAppService) DeleteApp(ctx context.Context, userID, organizationID string) error {
	owner, err := s.authorized(ctx, userID, organizationID)
	if err != nil {
		return err
	}
	return s.apps.deleteApp(ctx, owner, userID)
}

// ValidateApp implements OrganizationGitHubAppServiceInterface.
func (s *OrganizationGitHubAppService) ValidateApp(
	ctx context.Context, userID, organizationID string,
) (*models.ValidateGitHubAppResponse, error) {
	owner, err := s.authorized(ctx, userID, organizationID)
	if err != nil {
		return nil, err
	}
	return s.apps.validateApp(ctx, owner)
}

// RotateWebhookToken implements OrganizationGitHubAppServiceInterface.
func (s *OrganizationGitHubAppService) RotateWebhookToken(
	ctx context.Context, userID, organizationID string,
) (*models.GitHubAppConfigResponse, error) {
	owner, err := s.authorized(ctx, userID, organizationID)
	if err != nil {
		return nil, err
	}
	return s.apps.rotateToken(ctx, owner, userID)
}

// GetInstallationStatus implements OrganizationGitHubAppServiceInterface.
func (s *OrganizationGitHubAppService) GetInstallationStatus(
	ctx context.Context, userID, organizationID string,
) (*models.GitHubInstallationStatus, error) {
	owner, err := s.authorized(ctx, userID, organizationID)
	if err != nil {
		return nil, err
	}
	return s.installations.installationStatus(ctx, owner)
}

// HandleInstallationCallback implements OrganizationGitHubAppServiceInterface.
func (s *OrganizationGitHubAppService) HandleInstallationCallback(
	ctx context.Context, userID, organizationID string, installationID int64, code string,
) (bool, error) {
	owner, err := s.authorized(ctx, userID, organizationID)
	if err != nil {
		return false, err
	}
	return s.installations.connect(ctx, owner, userID, installationID, code)
}

// Disconnect implements OrganizationGitHubAppServiceInterface.
func (s *OrganizationGitHubAppService) Disconnect(ctx context.Context, userID, organizationID string) error {
	owner, err := s.authorized(ctx, userID, organizationID)
	if err != nil {
		return err
	}
	return s.installations.disconnect(ctx, owner, userID)
}

// GetMigrationPreview implements OrganizationGitHubAppServiceInterface (#1998).
func (s *OrganizationGitHubAppService) GetMigrationPreview(
	ctx context.Context, userID, organizationID, sourceTeamID string,
) (*models.OrganizationGitHubMigrationPreview, error) {
	previewOwner, excludeTeamID, orgHasApp, appCfg, err := s.resolveMigrationPreviewTarget(
		ctx, userID, organizationID, sourceTeamID,
	)
	if err != nil {
		return nil, err
	}

	affected, sharedTeamsCount, err := s.appRepo.ListMigrationAffectedProjects(ctx, organizationID, excludeTeamID)
	if err != nil {
		return nil, fmt.Errorf("list affected projects for GitHub migration preview: %w", err)
	}
	if affected == nil {
		affected = []models.GitHubMigrationAffectedProject{}
	}

	preview := &models.OrganizationGitHubMigrationPreview{
		OrganizationHasApp: orgHasApp,
		SharedTeamsCount:   sharedTeamsCount,
		Repositories:       []models.GitHubMigrationRepository{},
		AffectedProjects:   affected,
	}
	if appCfg == nil {
		return preview, nil
	}
	preview.AppID = appCfg.AppID
	preview.AppSlug = appCfg.AppSlug

	inst, err := s.installations.installationOf(ctx, previewOwner)
	if errors.Is(err, repositories.ErrGitHubInstallationNotFound) {
		return preview, nil
	}
	if err != nil {
		return nil, fmt.Errorf("load GitHub installation for migration preview: %w", err)
	}
	preview.Installed = true
	preview.AccountLogin = inst.AccountLogin
	if inst.SuspendedAt != nil {
		preview.RepositoriesUnavailable = true
		return preview, nil
	}

	repos, unavailable := s.fetchPreviewRepositories(ctx, previewOwner, inst.InstallationID)
	preview.Repositories = repos
	preview.RepositoriesUnavailable = unavailable
	return preview, nil
}

func (s *OrganizationGitHubAppService) resolveMigrationPreviewTarget(
	ctx context.Context, userID, organizationID, sourceTeamID string,
) (models.GitHubAppOwner, string, bool, *models.GitHubAppConfig, error) {
	if sourceTeamID == "" {
		owner, authErr := s.authorized(ctx, userID, organizationID)
		if authErr != nil {
			return models.GitHubAppOwner{}, "", false, nil, authErr
		}
		orgApp, err := s.optionalOrgApp(ctx, organizationID)
		if err != nil {
			return models.GitHubAppOwner{}, "", false, nil, err
		}
		return owner, "", orgApp != nil, orgApp, nil
	}

	sourceTeam, err := resolveCopySourceTeam(ctx, s.authz, s.teams, userID, organizationID, sourceTeamID)
	if err != nil {
		return models.GitHubAppOwner{}, "", false, nil, err
	}
	orgApp, err := s.optionalOrgApp(ctx, organizationID)
	if err != nil {
		return models.GitHubAppOwner{}, "", false, nil, err
	}
	teamApp, err := s.appRepo.GetByTeamID(ctx, sourceTeam.ID)
	if errors.Is(err, repositories.ErrGitHubAppConfigNotFound) {
		return models.GitHubAppOwner{}, "", false, nil, &SourceTeamSettingNotFoundError{
			Setting: teamSettingsSurfaceLabels[teamSettingsSurfaceGitHubApp],
		}
	}
	if err != nil {
		return models.GitHubAppOwner{}, "", false, nil, fmt.Errorf("load source team GitHub App: %w", err)
	}
	return models.TeamGitHubAppOwner(sourceTeam.ID), sourceTeam.ID, orgApp != nil, teamApp, nil
}

func (s *OrganizationGitHubAppService) optionalOrgApp(
	ctx context.Context, organizationID string,
) (*models.GitHubAppConfig, error) {
	orgApp, err := s.appRepo.GetByOrganizationID(ctx, organizationID)
	if errors.Is(err, repositories.ErrGitHubAppConfigNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("load organization GitHub App: %w", err)
	}
	return orgApp, nil
}

func (s *OrganizationGitHubAppService) fetchPreviewRepositories(
	ctx context.Context, owner models.GitHubAppOwner, installationID int64,
) ([]models.GitHubMigrationRepository, bool) {
	if s.clients == nil {
		return []models.GitHubMigrationRepository{}, true
	}
	resolved, err := s.clients.Resolve(ctx, owner)
	if err != nil {
		s.logger.WarnContext(ctx, "GitHub migration preview could not resolve App client",
			"installation_id", installationID, "error", err)
		return []models.GitHubMigrationRepository{}, true
	}
	out := make([]models.GitHubMigrationRepository, 0)
	for page := 1; page <= maxRepoPages; page++ {
		batch, totalCount, err := resolved.Client.GetInstallationRepositories(ctx, installationID, page)
		if err != nil {
			s.logger.WarnContext(ctx, "GitHub migration preview could not fetch repositories",
				"installation_id", installationID, "page", page, "error", err)
			return []models.GitHubMigrationRepository{}, true
		}
		if len(batch) == 0 {
			break
		}
		for _, repo := range batch {
			out = append(out, models.GitHubMigrationRepository{
				ID:       repo.ID,
				Name:     repo.Name,
				FullName: repo.FullName,
				HTMLURL:  repo.HTMLURL,
				Private:  repo.Private,
			})
		}
		if totalCount > 0 && len(out) >= totalCount {
			break
		}
	}
	return out, false
}

// MoveFromTeam implements OrganizationGitHubAppServiceInterface (#1998).
func (s *OrganizationGitHubAppService) MoveFromTeam(
	ctx context.Context, userID, organizationID, sourceTeamID string,
) (*models.MoveOrganizationGitHubAppResult, error) {
	sourceTeam, err := resolveCopySourceTeam(ctx, s.authz, s.teams, userID, organizationID, sourceTeamID)
	if err != nil {
		return nil, err
	}
	existingOrgApp, err := s.optionalOrgApp(ctx, organizationID)
	if err != nil {
		return nil, err
	}
	if existingOrgApp != nil {
		return nil, ErrGitHubAppConfigExists
	}

	movedConfig, movedInst, err := s.appRepo.MoveTeamAppToOrganization(ctx, sourceTeam.ID, organizationID)
	if errors.Is(err, repositories.ErrTeamNotFound) {
		return nil, ErrOrganizationCopySourceTeamNotFound
	}
	if errors.Is(err, repositories.ErrGitHubAppConfigNotFound) {
		return nil, &SourceTeamSettingNotFoundError{
			Setting: teamSettingsSurfaceLabels[teamSettingsSurfaceGitHubApp],
		}
	}
	if errors.Is(err, repositories.ErrGitHubAppConfigOwnerTaken) {
		return nil, ErrGitHubAppConfigExists
	}
	if err != nil {
		return nil, fmt.Errorf("move team GitHub App to organization: %w", err)
	}

	// Evict any client cached under the old team owner so the next call builds
	// a fresh client for the new organization-owned registration (#1998 AC5).
	if s.clients != nil {
		s.clients.Evict(movedConfig.ID)
	}

	s.recordMoveAudit(ctx, userID, organizationID, sourceTeam, movedConfig, movedInst)

	status := &models.GitHubInstallationStatus{Installed: false}
	if movedInst != nil {
		status = &models.GitHubInstallationStatus{
			Installed:      true,
			AccountLogin:   movedInst.AccountLogin,
			InstallationID: movedInst.InstallationID,
			Suspended:      movedInst.SuspendedAt != nil,
			InstalledAt:    movedInst.CreatedAt,
		}
	}
	appResp := s.apps.toResponse(movedConfig)
	return &models.MoveOrganizationGitHubAppResult{
		App:          &appResp,
		Installation: status,
	}, nil
}

func (s *OrganizationGitHubAppService) recordMoveAudit(
	ctx context.Context, userID, organizationID string, sourceTeam *models.Team,
	movedConfig *models.GitHubAppConfig, movedInst *models.GitHubInstallation,
) {
	details := map[string]any{
		"app_config_id":                   movedConfig.ID,
		orgSettingsCopyMetaSourceTeamID:   sourceTeam.ID,
		orgSettingsCopyMetaSourceTeamName: sourceTeam.Name,
		"installation_moved":              movedInst != nil,
	}
	if movedInst != nil {
		details["installation_id"] = movedInst.InstallationID
		details["account_login"] = movedInst.AccountLogin
	}
	recordOrganizationSettingsChange(
		ctx, s.audit, organizationID, teamSettingsSurfaceLabels[teamSettingsSurfaceGitHubApp],
		teamSettingsChange{
			ActorID: userID,
			Surface: teamSettingsSurfaceGitHubApp,
			Action:  teamSettingsActionMove,
			After:   gitHubAppConfigAuditValues(movedConfig),
			Details: details,
		},
	)
}
