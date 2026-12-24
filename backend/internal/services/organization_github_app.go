package services

import (
	"context"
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
}

// OrganizationGitHubAppService implements OrganizationGitHubAppServiceInterface.
type OrganizationGitHubAppService struct {
	authz OrganizationAuthorizationServiceInterface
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
	return &OrganizationGitHubAppService{
		authz: deps.Authz,
		apps: NewGitHubAppConfigService(deps.AppRepo, deps.Enc, nil, nil, deps.Clients,
			deps.Config.Frontend.BaseURL, WithGitHubAppConfigAuditRecorder(deps.AuditRecorder)),
		installations: &GitHubAppService{
			installationRepo:    deps.InstallationRepo,
			clients:             deps.Clients,
			encryptionSvc:       deps.Enc,
			eventManager:        deps.EventManager,
			logger:              deps.Logger,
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
