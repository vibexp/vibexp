package services

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/vibexp/vibexp/internal/authz"
	"github.com/vibexp/vibexp/internal/external"
	"github.com/vibexp/vibexp/internal/models"
	"github.com/vibexp/vibexp/internal/repositories"
	"github.com/vibexp/vibexp/pkg/events"
)

// ErrInstallationNotAuthorized is returned when the caller cannot be shown to
// have access to the GitHub App installation they are trying to bind to their
// team or organization.
var ErrInstallationNotAuthorized = errors.New("you are not authorized to connect this GitHub installation")

// ErrGitHubUserAuthUnavailable is returned when the GitHub App's OAuth
// credentials are not configured, so caller authority cannot be established.
// The callback fails closed rather than falling back to the app-JWT-only path.
var ErrGitHubUserAuthUnavailable = errors.New("github app user authorization is not configured")

// HandleInstallationCallback processes the installation callback from GitHub.
// Returns (reconnected, error) where reconnected=true means the same team reconnected an existing installation.
func (s *GitHubAppService) HandleInstallationCallback(
	ctx context.Context,
	userID, teamID string,
	installationID int64,
	code string,
) (bool, error) {
	// Connecting a GitHub org grants the whole team read access to its private
	// source — an owner/admin decision, not a member one (#463).
	if authzErr := s.authz.Can(ctx, userID, teamID, authz.TeamUpdate); authzErr != nil {
		return false, authzErr
	}
	if err := authorizeGitHubAppOverride(ctx, s.overrides, teamID); err != nil {
		return false, err
	}
	return s.connect(ctx, models.TeamGitHubAppOwner(teamID), userID, installationID, code)
}

// connect binds installationID to owner's own App once the caller has shown
// access to it. The caller's permission has been checked.
func (s *GitHubAppService) connect(
	ctx context.Context, owner models.GitHubAppOwner, userID string, installationID int64, code string,
) (bool, error) {
	// Establish that the caller is an insider of this installation BEFORE
	// touching it. The signed state only proves a VibeXP user started an install
	// flow for a team they can access — it says nothing about who owns
	// installationID, and GetInstallation below authenticates as the App, so it
	// resolves every installation regardless of who is asking. The check lives
	// here rather than in the handler so no future caller can reach the store
	// path without it (#463).
	// Resolve the owner's App once: the SAME resolution supplies both the
	// client that talks to GitHub and the app_config_id persisted on the
	// installation row, so an installation can never be recorded against a
	// different App than the one that produced it (#477 made that column NOT
	// NULL).
	resolved, err := s.clients.Resolve(ctx, owner)
	if err != nil {
		return false, err
	}

	if accessErr := s.verifyCallerCanAccessInstallation(
		ctx, resolved.Client, code, installationID,
	); accessErr != nil {
		return false, accessErr
	}

	// Get installation details from GitHub
	installationInfo, err := resolved.Client.GetInstallation(ctx, installationID)
	if err != nil {
		return false, fmt.Errorf("failed to get installation info: %w", err)
	}

	// Conflict detection: check if this installationID is already connected to a different owner
	reconnected, err := s.detectInstallationReconnection(ctx, installationID, owner)
	if err != nil {
		return false, err
	}

	encryptedToken, expiresAt, err := s.placeholderInstallationToken(installationID)
	if err != nil {
		return false, err
	}

	installation := newInstallationRecord(
		owner, resolved.AppConfigID, installationID, installationInfo, encryptedToken, expiresAt)

	updated, err := s.upsertInstallation(ctx, owner, installation)
	if err != nil {
		return false, err
	}
	if updated {
		reconnected = true
	}

	s.recordConnect(ctx, userID, owner, installationID, installationInfo.AccountLogin, reconnected)

	// NOTE: Token caching removed since ghinstallation manages tokens automatically

	// Emit event
	payload := installationEventPayload(owner, installationID)
	payload["account_login"] = installationInfo.AccountLogin
	event := events.NewBaseEvent("github.installation.created", payload, userID)
	if err := s.eventManager.Publish(ctx, event); err != nil {
		s.logger.Warn("Failed to publish installation created event", "error", err)
	}

	return reconnected, nil
}

// placeholderInstallationToken produces the token columns the schema still
// requires. ghinstallation mints and refreshes real installation tokens on
// demand, so nothing reads these — they exist only to satisfy NOT NULL, with an
// expiry far enough out that no refresh path trips on it.
func (s *GitHubAppService) placeholderInstallationToken(
	installationID int64,
) (string, time.Time, error) {
	encrypted, err := s.encryptionSvc.Encrypt(
		fmt.Sprintf("ghinstallation-managed-%d", installationID))
	if err != nil {
		return "", time.Time{}, fmt.Errorf("failed to encrypt placeholder token: %w", err)
	}
	return encrypted, time.Now().Add(365 * 24 * time.Hour), nil
}

// verifyCallerCanAccessInstallation exchanges GitHub's post-install code for a
// user access token and requires installationID to be one that user can reach.
// Any failure is a denial: an unusable code, an installation the user has no
// access to, and absent OAuth credentials all stop the bind.
func (s *GitHubAppService) verifyCallerCanAccessInstallation(
	ctx context.Context, client external.GitHubAppClient, code string, installationID int64,
) error {
	if code == "" {
		return ErrInstallationNotAuthorized
	}

	userToken, err := client.ExchangeUserCode(ctx, code)
	if err != nil {
		if errors.Is(err, external.ErrGitHubUserAuthNotConfigured) {
			return ErrGitHubUserAuthUnavailable
		}
		if errors.Is(err, external.ErrGitHubUserCodeInvalid) {
			return ErrInstallationNotAuthorized
		}
		return fmt.Errorf("failed to exchange installation authorization code: %w", err)
	}

	accessible, err := client.UserCanAccessInstallation(ctx, userToken, installationID)
	if err != nil {
		return fmt.Errorf("failed to verify installation access: %w", err)
	}
	if !accessible {
		s.logger.With("installation_id", installationID).
			Warn("Rejected install callback for an installation the caller cannot access")
		return ErrInstallationNotAuthorized
	}

	return nil
}

// detectInstallationReconnection checks whether installationID is already connected.
// It returns true when the same owner is reconnecting an existing installation, and
// ErrInstallationAlreadyConnected when the installation belongs to a different one.
func (s *GitHubAppService) detectInstallationReconnection(
	ctx context.Context, installationID int64, owner models.GitHubAppOwner,
) (bool, error) {
	existingByInstallID, err := s.installationRepo.GetByInstallationID(ctx, installationID)
	if err != nil && !errors.Is(err, repositories.ErrGitHubInstallationNotFound) {
		return false, fmt.Errorf("failed to check installation by installation ID: %w", err)
	}
	if existingByInstallID == nil {
		return false, nil
	}
	if existingByInstallID.Owner() != owner {
		// This GitHub org/account is already connected to a different owner
		return false, ErrInstallationAlreadyConnected
	}
	// Same owner reconnecting an existing installation
	return true, nil
}

// upsertInstallation stores the installation for its owner, updating the existing
// record when one exists (returning updated=true) and creating it otherwise.
func (s *GitHubAppService) upsertInstallation(
	ctx context.Context, owner models.GitHubAppOwner, installation *models.GitHubInstallation,
) (bool, error) {
	// Check if installation already exists for this owner (upsert logic)
	existing, err := s.installationOf(ctx, owner)
	if err != nil && !errors.Is(err, repositories.ErrGitHubInstallationNotFound) {
		return false, fmt.Errorf("failed to check existing installation: %w", err)
	}

	if existing != nil {
		// Update existing installation
		installation.ID = existing.ID
		if err := s.installationRepo.Update(ctx, installation); err != nil {
			return false, fmt.Errorf("failed to update installation: %w", err)
		}
		return true, nil
	}

	// Create new installation — also handle the race with another request that stored it first
	if err := s.installationRepo.Create(ctx, installation); err != nil {
		if errors.Is(err, repositories.ErrGitHubInstallationTaken) {
			return false, ErrInstallationAlreadyConnected
		}
		return false, fmt.Errorf("failed to create installation: %w", err)
	}
	return false, nil
}
