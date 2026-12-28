package services

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/google/uuid"

	"github.com/vibexp/vibexp/internal/authz"
	"github.com/vibexp/vibexp/internal/external"
	"github.com/vibexp/vibexp/internal/models"
	"github.com/vibexp/vibexp/internal/repositories"
	"github.com/vibexp/vibexp/internal/services/audit"
	"github.com/vibexp/vibexp/pkg/events"
)

// Compile-time assertion: GitHubAppService must implement GitHubAppServiceInterface.
var _ GitHubAppServiceInterface = (*GitHubAppService)(nil)

// ErrInstallationAlreadyConnected is returned when a GitHub installation is
// already connected to a different team or organization.
var ErrInstallationAlreadyConnected = errors.New(
	"this GitHub organization is already connected to another team or organization")

// ErrGitHubUnavailableForPrivateWorkspace is returned when a private workspace
// attempts to list, import, or sync from GitHub after its organization switched
// GitHub settings to organization-only (#1998).
var ErrGitHubUnavailableForPrivateWorkspace = errors.New(
	"GitHub integrations are managed at the organization level and are not available in private workspaces; " +
		"existing imported content remains available")

// GitHubAppService implements GitHubAppServiceInterface. Its unexported methods
// that take an owner check no permission; OrganizationGitHubAppService uses them
// for the installation of an organization's App (#1759).
type GitHubAppService struct {
	installationRepo repositories.GitHubInstallationRepository
	projectRepo      repositories.ProjectRepository
	blueprintRepo    repositories.BlueprintRepository
	// clients says whose App a team uses and selects the client at call time. It
	// replaces a process-wide singleton: every method on a client closes over one
	// App's credentials, so the App must be chosen per call (#480).
	clients       GitHubAppClientResolver
	encryptionSvc EncryptionServiceInterface
	// attachmentSvc stores Agent Skill companion files as blueprint-owned
	// attachments during multi-file skill import (#342). It is the authority on
	// per-file/per-owner size limits, the safe-type allowlist, and
	// storage-unconfigured degradation — the importer treats its errors as
	// per-companion skips.
	attachmentSvc     AttachmentServiceInterface
	contentVersionSvc ContentVersionServiceInterface
	eventManager      events.EventPublisher
	// authz gates the mutating integration operations (connect / disconnect).
	// Connecting a GitHub org hands the whole team read access to its private
	// source, so it is an owner/admin action rather than a member one (#463).
	authz AuthorizationServiceInterface
	// overrides says whether the organization lets the team connect its own App.
	overrides TeamOverrideChecker
	logger    *slog.Logger
	teamSettingsAuditor
}

// GitHubAppServiceDeps groups the dependencies injected into GitHubAppService.
// Wire fills it via wire.Struct (see the container ProviderSet).
type GitHubAppServiceDeps struct {
	InstallationRepo repositories.GitHubInstallationRepository
	ProjectRepo      repositories.ProjectRepository
	BlueprintRepo    repositories.BlueprintRepository
	Clients          GitHubAppClientResolver
	EncryptionSvc    EncryptionServiceInterface
	AttachmentSvc    AttachmentServiceInterface
	// ContentVersionSvc keeps the content of a blueprint an import replaces.
	ContentVersionSvc ContentVersionServiceInterface
	EventManager      events.EventPublisher
	Authz             AuthorizationServiceInterface
	Overrides         TeamOverrideChecker
	Logger            *slog.Logger
	// AuditRecorder, when set, records connects and disconnects in the
	// instance audit log (#1520).
	AuditRecorder audit.Recorder
}

// NewGitHubAppService creates a new GitHub App service
func NewGitHubAppService(deps GitHubAppServiceDeps) GitHubAppServiceInterface {
	return &GitHubAppService{
		installationRepo:    deps.InstallationRepo,
		projectRepo:         deps.ProjectRepo,
		blueprintRepo:       deps.BlueprintRepo,
		clients:             deps.Clients,
		encryptionSvc:       deps.EncryptionSvc,
		attachmentSvc:       deps.AttachmentSvc,
		contentVersionSvc:   deps.ContentVersionSvc,
		eventManager:        deps.EventManager,
		authz:               deps.Authz,
		overrides:           deps.Overrides,
		logger:              deps.Logger,
		teamSettingsAuditor: teamSettingsAuditor{recorder: deps.AuditRecorder},
	}
}

// GetInstallationStatus retrieves the status of the installation a team uses:
// its own or its organization's.
func (s *GitHubAppService) GetInstallationStatus(
	ctx context.Context,
	teamID string,
) (*models.TeamGitHubStatus, error) {
	app, err := s.clients.ForTeam(ctx, teamID)
	if err != nil {
		return nil, err
	}
	status := &models.TeamGitHubStatus{
		TeamOverrideAllowed:     app.TeamOverrideAllowed,
		InheritsOrganizationApp: app.InheritsOrganizationApp,
	}
	if app.Owner.IsZero() {
		return status, nil
	}
	source := app.Source()
	status.Source = &source
	installation, err := s.installationStatus(ctx, app.Owner)
	if err != nil {
		return nil, err
	}
	status.GitHubInstallationStatus = *installation
	return status, nil
}

// GetOwnInstallationStatus implements GitHubAppServiceInterface.
func (s *GitHubAppService) GetOwnInstallationStatus(
	ctx context.Context, teamID string,
) (*models.GitHubInstallationStatus, error) {
	return s.installationStatus(ctx, models.TeamGitHubAppOwner(teamID))
}

// installationOf reads the installation of owner's App. Having none is
// repositories.ErrGitHubInstallationNotFound.
func (s *GitHubAppService) installationOf(
	ctx context.Context, owner models.GitHubAppOwner,
) (*models.GitHubInstallation, error) {
	if owner.IsOrganization() {
		return s.installationRepo.GetByOrganizationID(ctx, owner.OrganizationID)
	}
	return s.installationRepo.GetByTeamID(ctx, owner.TeamID)
}

// installationForTeam reads the installation a team uses: the one of the App in
// effect, so that the App and the installation have the same owner. Without an
// App or an installation it is repositories.ErrGitHubInstallationNotFound.
func (s *GitHubAppService) installationForTeam(
	ctx context.Context, teamID string,
) (*models.GitHubInstallation, error) {
	app, err := s.clients.ForTeam(ctx, teamID)
	if err != nil {
		return nil, err
	}
	if app.Owner.IsZero() {
		if !app.TeamOverrideAllowed && !app.InheritsOrganizationApp {
			return nil, ErrGitHubUnavailableForPrivateWorkspace
		}
		return nil, repositories.ErrGitHubInstallationNotFound
	}
	return s.installationOf(ctx, app.Owner)
}

func (s *GitHubAppService) installationStatus(
	ctx context.Context, owner models.GitHubAppOwner,
) (*models.GitHubInstallationStatus, error) {
	installation, err := s.installationOf(ctx, owner)
	if err != nil {
		if errors.Is(err, repositories.ErrGitHubInstallationNotFound) {
			return &models.GitHubInstallationStatus{Installed: false}, nil
		}
		return nil, fmt.Errorf("failed to get installation: %w", err)
	}

	return &models.GitHubInstallationStatus{
		Installed:      true,
		AccountLogin:   installation.AccountLogin,
		InstallationID: installation.InstallationID,
		Suspended:      installation.SuspendedAt != nil,
		InstalledAt:    installation.CreatedAt,
	}, nil
}

// DisconnectInstallation removes the team's own installation, also while its
// organization's App is the one in effect.
func (s *GitHubAppService) DisconnectInstallation(ctx context.Context, userID, teamID string) error {
	// Disconnecting revokes the whole team's source access, so it is gated at
	// the same level as connecting (#463).
	if authzErr := s.authz.Can(ctx, userID, teamID, authz.TeamUpdate); authzErr != nil {
		return authzErr
	}
	return s.disconnect(ctx, models.TeamGitHubAppOwner(teamID), userID)
}

func (s *GitHubAppService) disconnect(ctx context.Context, owner models.GitHubAppOwner, userID string) error {
	installation, err := s.installationOf(ctx, owner)
	if err != nil {
		return fmt.Errorf("failed to get installation: %w", err)
	}

	if err := s.installationRepo.Delete(ctx, installation.ID, installation.InstallationID); err != nil {
		return fmt.Errorf("failed to delete installation: %w", err)
	}
	s.recordFor(ctx, owner, teamSettingsChange{
		ActorID: userID, Surface: teamSettingsSurfaceGitHubApp, Action: teamSettingsActionDisconnect,
		Before: gitHubInstallationAuditValues(installation.InstallationID, installation.AccountLogin),
	})

	// Evict the per-installation transport so stale credentials are not served
	// after the installation is removed. The App-level client stays cached: the
	// App itself is untouched by a disconnect, only this installation is gone.
	if resolved, resolveErr := s.clients.Resolve(ctx, owner); resolveErr == nil {
		resolved.Client.EvictCachedClient(installation.InstallationID)
	}

	// Emit event
	payload := installationEventPayload(owner, installation.InstallationID)
	event := events.NewBaseEvent("github.installation.deleted", payload, userID)
	if err := s.eventManager.Publish(ctx, event); err != nil {
		s.logger.With("error", err).Warn("Failed to publish installation deleted event")
	}

	return nil
}

// installationEventPayload names the owner of the installation: team_id or
// organization_id.
func installationEventPayload(owner models.GitHubAppOwner, installationID int64) map[string]interface{} {
	payload := map[string]interface{}{"installation_id": installationID}
	if owner.IsOrganization() {
		payload["organization_id"] = owner.OrganizationID
	} else {
		payload["team_id"] = owner.TeamID
	}
	return payload
}

// recordConnect records a connected installation in the instance audit log.
func (s *GitHubAppService) recordConnect(
	ctx context.Context, userID string, owner models.GitHubAppOwner,
	installationID int64, accountLogin string, reconnected bool,
) {
	s.recordFor(ctx, owner, teamSettingsChange{
		ActorID: userID, Surface: teamSettingsSurfaceGitHubApp, Action: teamSettingsActionConnect,
		After:   gitHubInstallationAuditValues(installationID, accountLogin),
		Details: map[string]any{"reconnected": reconnected},
	})
}

// gitHubInstallationAuditValues is the audited field allowlist of an
// installation: the GitHub ids only, never its token.
func gitHubInstallationAuditValues(installationID int64, accountLogin string) map[string]any {
	return map[string]any{"installation_id": installationID, "account_login": accountLogin}
}

// resolveClient returns the client of the App that owner registered. owner is
// the owner of the installation the client is used with: GitHub answers 404 for
// an installation of another App, which reads like an uninstall (#1759).
func (s *GitHubAppService) resolveClient(
	ctx context.Context, owner models.GitHubAppOwner,
) (external.GitHubAppClient, error) {
	resolved, err := s.clients.Resolve(ctx, owner)
	if err != nil {
		return nil, err
	}
	return resolved.Client, nil
}

// removeGoneInstallation deletes an installation record after GitHub reported
// it no longer exists (token refresh 404), mirroring the installation.deleted
// webhook path. This reconciles installations whose deletion webhook was never
// processed, so the integration stops polling a dead installation. Failures are
// logged, not returned: the caller's GitHub API error is the primary outcome.
func (s *GitHubAppService) removeGoneInstallation(ctx context.Context, installation *models.GitHubInstallation) {
	owner := installation.Owner()
	logger := s.logger.With(owner.LogAttrs()...).With("installation_id", installation.InstallationID)

	// A concurrent caller may have removed the record already — that is
	// success for our purposes, and the cache eviction below must still run.
	err := s.installationRepo.Delete(ctx, installation.ID, installation.InstallationID)
	if err != nil && !errors.Is(err, repositories.ErrGitHubInstallationNotFound) {
		logger.With("error", err).Error("Failed to remove gone GitHub installation")
		return
	}
	if resolved, resolveErr := s.clients.Resolve(ctx, owner); resolveErr == nil {
		resolved.Client.EvictCachedClient(installation.InstallationID)
	}
	logger.Warn("Removed GitHub installation that no longer exists on GitHub; the app must be installed again")
}

// RefreshInstallationToken refreshes the installation access token
// NOTE: This is a no-op since ghinstallation library manages tokens automatically.
// Kept for interface compatibility but does not perform actual token refresh.
func (s *GitHubAppService) RefreshInstallationToken(ctx context.Context, teamID string) error {
	installation, err := s.installationRepo.GetByTeamID(ctx, teamID)
	if err != nil {
		return fmt.Errorf("failed to get installation: %w", err)
	}

	// Store placeholder token to maintain database consistency
	placeholderToken := fmt.Sprintf("ghinstallation-managed-%d", installation.InstallationID)
	encryptedToken, err := s.encryptionSvc.Encrypt(placeholderToken)
	if err != nil {
		return fmt.Errorf("failed to encrypt placeholder token: %w", err)
	}

	// Update installation with far-future expiry since ghinstallation manages actual tokens
	installation.EncryptedAccessToken = encryptedToken
	installation.TokenExpiresAt = time.Now().Add(365 * 24 * time.Hour)

	if err := s.installationRepo.Update(ctx, installation); err != nil {
		return fmt.Errorf("failed to update installation: %w", err)
	}

	s.logger.With("team_id", teamID).Debug("Token refresh requested but tokens are managed by ghinstallation library")

	return nil
}

// HandleWebhookEvent processes a GitHub webhook delivery.
//
// appConfigID scopes the lookup to the App the delivery actually arrived for.
// installation_id is only unique PER APP since #477 — two teams may install
// their own Apps on the same GitHub org and get the same numeric id — so
// resolving by installation_id alone would let a delivery for one team mutate
// another team's installation.
func (s *GitHubAppService) HandleWebhookEvent(
	ctx context.Context,
	appConfigID, eventType string,
	installationID int64,
	action string,
) error {
	installation, err := s.installationRepo.GetByAppConfigAndInstallationID(ctx, appConfigID, installationID)
	if err != nil {
		if errors.Is(err, repositories.ErrGitHubInstallationNotFound) {
			s.logger.With(
				"installation_id", installationID,
				"app_config_id", appConfigID,
			).Warn("Installation not found for webhook event")
			return nil
		}
		return fmt.Errorf("failed to get installation: %w", err)
	}

	switch eventType {
	case "installation":
		return s.handleInstallationEvent(ctx, installation, action)
	case "installation_repositories":
		s.logger.With(
			"installation_id", installationID,
			"action", action,
		).Info("Installation repositories event received")
		return nil
	default:
		s.logger.With("event_type", eventType).Info("Unhandled webhook event type")
		return nil
	}
}

func (s *GitHubAppService) handleInstallationEvent(
	ctx context.Context,
	installation *models.GitHubInstallation,
	action string,
) error {
	// Every change names the row and the installation it was read with: the owner
	// may have connected another GitHub account in the meantime, which this event
	// is not about.
	var err error
	switch action {
	case "deleted":
		err = s.installationRepo.Delete(ctx, installation.ID, installation.InstallationID)
	case "suspend":
		now := time.Now()
		err = s.installationRepo.SetSuspended(ctx, installation.ID, installation.InstallationID, &now)
	case "unsuspend":
		err = s.installationRepo.SetSuspended(ctx, installation.ID, installation.InstallationID, nil)
	}
	if err != nil && !errors.Is(err, repositories.ErrGitHubInstallationNotFound) {
		return fmt.Errorf("failed to apply the installation event %q: %w", action, err)
	}
	return nil
}

// newInstallationRecord builds a GitHubInstallation model from GitHub API info.
// Shared by HandleInstallationCallback.
func newInstallationRecord(
	owner models.GitHubAppOwner,
	appConfigID string,
	installationID int64,
	installationInfo *external.GitHubInstallationInfo,
	encryptedToken string,
	expiresAt time.Time,
) *models.GitHubInstallation {
	permissions := make(map[string]interface{})
	for k, v := range installationInfo.Permissions {
		permissions[k] = v
	}

	return &models.GitHubInstallation{
		ID:                   uuid.New().String(),
		TeamID:               owner.TeamID,
		OrganizationID:       owner.OrganizationID,
		AppConfigID:          appConfigID,
		InstallationID:       installationID,
		AccountLogin:         installationInfo.AccountLogin,
		AccountType:          installationInfo.AccountType,
		TargetType:           installationInfo.TargetType,
		EncryptedAccessToken: encryptedToken,
		TokenExpiresAt:       expiresAt,
		Permissions:          permissions,
		Events:               installationInfo.Events,
		SuspendedAt:          installationInfo.SuspendedAt,
	}
}
