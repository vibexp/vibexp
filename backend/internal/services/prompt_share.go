package services

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"fmt"
	"log/slog"
	"time"

	"github.com/vibexp/vibexp/internal/models"
	"github.com/vibexp/vibexp/internal/repositories"
)

type PromptShareService struct {
	shareRepo     repositories.PromptShareRepository
	promptRepo    repositories.PromptRepository
	promptService *PromptService
	logger        *slog.Logger
}

func NewPromptShareService(
	shareRepo repositories.PromptShareRepository,
	promptRepo repositories.PromptRepository,
	promptService *PromptService,
	logger *slog.Logger,
) *PromptShareService {
	return &PromptShareService{
		shareRepo:     shareRepo,
		promptRepo:    promptRepo,
		promptService: promptService,
		logger:        logger,
	}
}

// generateShareToken generates a cryptographically secure share token
func (s *PromptShareService) generateShareToken() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", fmt.Errorf("failed to generate random token: %w", err)
	}
	// RawURLEncoding is unpadded by construction: 32 bytes (256 bits) encode to
	// exactly 43 URL-safe characters ([A-Za-z0-9_-]) with no '=' padding. That
	// matters because the token is a path parameter — chi routes on the encoded
	// RawPath, so any '=' a client percent-encodes to %3D would arrive still
	// encoded and miss the exact-match lookup (the #251 failure mode). The old
	// scheme padded (base64.URLEncoding) then truncated to 43 chars, which was
	// URL-safe only by the accident of chopping the '=' padding. Truncating the
	// padding loses no entropy (it is not data), and RawURLEncoding produces the
	// identical 43 characters, so already-issued tokens keep resolving — this
	// just makes the URL-safety intentional instead of incidental.
	token := base64.RawURLEncoding.EncodeToString(b)
	return token, nil
}

// getOwnedPrompt loads a prompt by slug within teamID (membership-checked) and
// requires userID to be its author: sharing stays author-only, and the team
// disambiguates a slug the user also has in another team (#1100).
func (s *PromptShareService) getOwnedPrompt(
	ctx context.Context, userID, teamID, promptSlug string,
) (*models.Prompt, error) {
	prompt, err := s.promptRepo.GetBySlug(ctx, userID, teamID, promptSlug)
	if err != nil {
		return nil, err
	}
	if prompt.UserID != userID {
		return nil, repositories.ErrPromptNotFound
	}
	return prompt, nil
}

// CreateShare creates or updates a share for a prompt
func (s *PromptShareService) CreateShare(
	userID, teamID, promptSlug string,
	req *models.CreateShareRequest,
) (*models.ShareResponse, error) {
	ctx := context.Background()

	// Verify prompt exists in the URL's team and the user authored it
	prompt, err := s.getOwnedPrompt(ctx, userID, teamID, promptSlug)
	if err != nil {
		return nil, fmt.Errorf("prompt not found")
	}

	// Validate restricted share has emails
	if req.ShareType == "restricted" && len(req.Emails) == 0 {
		return nil, fmt.Errorf("restricted shares must specify at least one email")
	}

	// Prompts that reference a shared team's prompt (directly or through a local
	// prompt reference chain) cannot have a share link (#1712).
	if refErr := s.rejectSharedPromptReferences(ctx, prompt); refErr != nil {
		return nil, refErr
	}

	// Check if share already exists
	existingShare, err := s.shareRepo.GetByPromptID(ctx, prompt.ID)
	if err == nil {
		return s.updateExistingShare(ctx, existingShare, req)
	}

	return s.createNewShare(ctx, userID, prompt.ID, req)
}

// updateExistingShare applies the requested share type (and access emails) to an
// already-existing share and returns the refreshed share response.
func (s *PromptShareService) updateExistingShare(
	ctx context.Context,
	existingShare *models.PromptShare,
	req *models.CreateShareRequest,
) (*models.ShareResponse, error) {
	// Share exists, update it
	existingShare.ShareType = req.ShareType
	if updateErr := s.shareRepo.Update(ctx, existingShare); updateErr != nil {
		s.logger.With("error", updateErr).Error("Failed to update prompt share")
		return nil, fmt.Errorf("failed to update share: %w", updateErr)
	}

	// Update access emails if restricted
	if req.ShareType == "restricted" {
		if emailErr := s.shareRepo.AddAccessEmails(ctx, existingShare.ID, req.Emails); emailErr != nil {
			s.logger.With("error", emailErr).Error("Failed to update access emails")
			return nil, fmt.Errorf("failed to update access emails: %w", emailErr)
		}
	} else {
		// Clear access emails for public shares
		if clearErr := s.shareRepo.AddAccessEmails(ctx, existingShare.ID, []string{}); clearErr != nil {
			s.logger.With("error", clearErr).Error("Failed to clear access emails")
		}
	}

	// Get emails for response
	var emails []string
	if req.ShareType == "restricted" {
		if fetchedEmails, fetchErr := s.shareRepo.GetAccessEmails(ctx, existingShare.ID); fetchErr == nil {
			emails = fetchedEmails
		}
	}

	return &models.ShareResponse{
		ShareToken: existingShare.ShareToken,
		ShareURL:   fmt.Sprintf("/shared/prompts/%s", existingShare.ShareToken),
		ShareType:  existingShare.ShareType,
		Emails:     emails,
		CreatedAt:  existingShare.CreatedAt,
	}, nil
}

// createNewShare mints a share token, persists the new share (with access emails for
// restricted shares), and returns the share response.
func (s *PromptShareService) createNewShare(
	ctx context.Context,
	userID, promptID string,
	req *models.CreateShareRequest,
) (*models.ShareResponse, error) {
	token, err := s.generateShareToken()
	if err != nil {
		s.logger.With("error", err).Error("Failed to generate share token")
		return nil, fmt.Errorf("failed to generate share token: %w", err)
	}

	share := &models.PromptShare{
		PromptID:    promptID,
		ShareToken:  token,
		ShareType:   req.ShareType,
		CreatedBy:   userID,
		CreatedAt:   time.Now(),
		IsActive:    true,
		AccessCount: 0,
	}

	if err := s.shareRepo.Create(ctx, share); err != nil {
		s.logger.With("error", err).Error("Failed to create prompt share")
		return nil, fmt.Errorf("failed to create share: %w", err)
	}

	// Add access emails for restricted shares
	if req.ShareType == "restricted" {
		if err := s.shareRepo.AddAccessEmails(ctx, share.ID, req.Emails); err != nil {
			s.logger.With("error", err).Error("Failed to add access emails")
			return nil, fmt.Errorf("failed to add access emails: %w", err)
		}
	}

	return &models.ShareResponse{
		ShareToken: share.ShareToken,
		ShareURL:   fmt.Sprintf("/shared/prompts/%s", share.ShareToken),
		ShareType:  share.ShareType,
		Emails:     req.Emails,
		CreatedAt:  share.CreatedAt,
	}, nil
}

// GetShare retrieves share details for a prompt
func (s *PromptShareService) GetShare(userID, teamID, promptSlug string) (*models.ShareResponse, error) {
	ctx := context.Background()

	// Verify prompt exists in the URL's team and the user authored it
	prompt, err := s.getOwnedPrompt(ctx, userID, teamID, promptSlug)
	if err != nil {
		return nil, fmt.Errorf("prompt not found")
	}

	// Get share
	share, err := s.shareRepo.GetByPromptID(ctx, prompt.ID)
	if err != nil {
		return nil, fmt.Errorf("share not found")
	}

	// Get emails for restricted shares
	var emails []string
	if share.ShareType == "restricted" {
		if fetchedEmails, err := s.shareRepo.GetAccessEmails(ctx, share.ID); err == nil {
			emails = fetchedEmails
		}
	}

	return &models.ShareResponse{
		ShareToken: share.ShareToken,
		ShareURL:   fmt.Sprintf("/shared/prompts/%s", share.ShareToken),
		ShareType:  share.ShareType,
		Emails:     emails,
		CreatedAt:  share.CreatedAt,
	}, nil
}

// DeleteShare deletes a share for a prompt
func (s *PromptShareService) DeleteShare(userID, teamID, promptSlug string) error {
	ctx := context.Background()

	// Verify prompt exists in the URL's team and the user authored it
	prompt, err := s.getOwnedPrompt(ctx, userID, teamID, promptSlug)
	if err != nil {
		return fmt.Errorf("prompt not found")
	}

	// Get share
	share, err := s.shareRepo.GetByPromptID(ctx, prompt.ID)
	if err != nil {
		return fmt.Errorf("share not found")
	}

	// Delete share
	if err := s.shareRepo.Delete(ctx, share.ID); err != nil {
		s.logger.With("error", err).Error("Failed to delete prompt share")
		return fmt.Errorf("failed to delete share: %w", err)
	}

	return nil
}

// GetSharedPrompt retrieves a shared prompt by token with access control
func (s *PromptShareService) GetSharedPrompt(
	token string,
	userEmail *string,
	allowsTeam func(teamID string) bool,
) (*models.SharedPromptResponse, error) {
	ctx := context.Background()

	// Get share by token
	share, err := s.shareRepo.GetByToken(ctx, token)
	if err != nil {
		return nil, fmt.Errorf("shared prompt not found")
	}

	if accessErr := s.validateShareAccess(ctx, share, userEmail); accessErr != nil {
		return nil, accessErr
	}

	// Get prompt (for shared prompts, we need to bypass user/team checks)
	// Using empty userID triggers the shared prompt logic in GetByID
	prompt, err := s.promptRepo.GetByID(ctx, "", "", share.PromptID)
	if err != nil {
		return nil, fmt.Errorf("prompt not found")
	}

	if share.ShareType == "restricted" && !allowsTeam(prompt.TeamID) {
		return nil, fmt.Errorf("access denied")
	}

	// Counted only now, so that a refused request changes nothing, and in the
	// background, so that the reader does not wait for it.
	go func() {
		if incErr := s.shareRepo.IncrementAccessCount(context.Background(), share.ID); incErr != nil {
			s.logger.With("error", incErr).Warn("Failed to increment access count")
		}
	}()

	// Lock state is team-internal (#1288): the locker's identity and the lock
	// comment must not reach a share-link viewer, who may be anonymous. The
	// shared read above selects the lock like every other prompt read, so it is
	// dropped here; `lock` still serializes, as null, which the Prompt schema
	// requires.
	prompt.Lock = nil
	// The channel a team writes through, and the name of the assistant it uses,
	// are team-internal for the same reason (#1418).
	prompt.LastWrite = models.LastWrite{}

	return &models.SharedPromptResponse{
		Prompt:       *prompt,
		ShareType:    share.ShareType,
		RenderedBody: s.renderSharedPromptBody(prompt),
	}, nil
}

// validateShareAccess checks that the share is active, unexpired, and — for
// restricted shares — that the caller's email is on the access list.
func (s *PromptShareService) validateShareAccess(
	ctx context.Context, share *models.PromptShare, userEmail *string,
) error {
	// Check if share is active
	if !share.IsActive {
		return fmt.Errorf("share has been disabled")
	}

	// Check expiration
	if share.ExpiresAt != nil && time.Now().After(*share.ExpiresAt) {
		return fmt.Errorf("share has expired")
	}

	// Access control for restricted shares
	if share.ShareType == "restricted" {
		if userEmail == nil || *userEmail == "" {
			return fmt.Errorf("authentication required")
		}

		hasAccess, accessErr := s.shareRepo.HasAccess(ctx, share.ID, *userEmail)
		if accessErr != nil || !hasAccess {
			return fmt.Errorf("access denied")
		}
	}

	return nil
}

// rejectSharedPromptReferences refuses a prompt share link whenever the prompt
// directly or transitively references a shared team's prompt (#1712).
func (s *PromptShareService) rejectSharedPromptReferences(ctx context.Context, prompt *models.Prompt) error {
	if hasCrossTeamPromptReference(prompt.Body) {
		return fmt.Errorf("%w: remove shared-team prompt references before creating a share link",
			ErrPromptShareCrossTeamReference)
	}
	if s.promptService == nil {
		return nil
	}
	hasSharedRef, err := s.promptService.referencesSharedPrompt(ctx, prompt.TeamID, prompt.Slug, prompt.Body)
	if err != nil {
		return fmt.Errorf("failed to inspect prompt references: %w", err)
	}
	if hasSharedRef {
		return fmt.Errorf("%w: remove shared-team prompt references before creating a share link",
			ErrPromptShareCrossTeamReference)
	}
	return nil
}

// renderSharedPromptBody renders the prompt body for a shared prompt (resolving
// same-team @references but leaving {{placeholders}} — the client handles
// placeholder substitution), falling back to the raw body when rendering is
// unavailable or fails. Cross-team references are never expanded here as
// defense-in-depth (#1712).
func (s *PromptShareService) renderSharedPromptBody(prompt *models.Prompt) string {
	if s.promptService == nil {
		return prompt.Body
	}

	// Resolve same-team @references within the prompt's own team only.
	rendered, renderErr := s.promptService.renderPromptBodyLocalOnly(prompt.TeamID, prompt.Body)
	if renderErr != nil {
		s.logger.With("error", renderErr).Warn("Failed to render prompt, using raw body")
		return prompt.Body
	}
	return rendered
}
