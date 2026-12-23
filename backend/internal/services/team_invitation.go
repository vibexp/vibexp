package services

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/vibexp/vibexp/internal/authz"
	"github.com/vibexp/vibexp/internal/config"
	"github.com/vibexp/vibexp/internal/logging"
	"github.com/vibexp/vibexp/internal/models"
	"github.com/vibexp/vibexp/internal/repositories"
	"github.com/vibexp/vibexp/internal/services/audit"
)

// fallbackInviterName is used in the invitation email when the inviter has no
// display name and no usable email address — never expose the raw user ID to
// recipients (it looks like spam/phishing).
const fallbackInviterName = "A teammate"

// logComponentTeamInvitation is the "component" structured-log field value for
// this service's log lines.
const logComponentTeamInvitation = "team-invitation-service"

// TeamInvitationService handles business logic for team invitations
type TeamInvitationService struct {
	invitationRepo repositories.TeamInvitationRepository
	teamRepo       repositories.TeamRepository
	teamMemberRepo repositories.TeamMemberRepository
	userRepo       repositories.UserRepository
	emailService   EmailServiceInterface
	authz          AuthorizationServiceInterface
	allowlist      AccessAllowlistResolver
	cfg            *config.Config
	logger         *slog.Logger
	audit          audit.Recorder
}

// TeamInvitationServiceDeps groups the dependencies injected into TeamInvitationService.
type TeamInvitationServiceDeps struct {
	InvitationRepo repositories.TeamInvitationRepository
	TeamRepo       repositories.TeamRepository
	TeamMemberRepo repositories.TeamMemberRepository
	UserRepo       repositories.UserRepository
	EmailService   EmailServiceInterface
	Authz          AuthorizationServiceInterface
	// Allowlist is the access allowlist an invited address must satisfy: an
	// invitation to an address it rejects could never be accepted (#1434).
	Allowlist AccessAllowlistResolver
	Cfg       *config.Config
	Logger    *slog.Logger
	// Audit records invitations sent, accepted, rejected and revoked (#1515);
	// nil records nothing.
	Audit audit.Recorder
}

// NewTeamInvitationService creates a new TeamInvitationService
func NewTeamInvitationService(deps TeamInvitationServiceDeps) *TeamInvitationService {
	logger := deps.Logger
	if logger == nil {
		logger = logging.New(logging.Config{})
	}
	return &TeamInvitationService{
		invitationRepo: deps.InvitationRepo,
		teamRepo:       deps.TeamRepo,
		teamMemberRepo: deps.TeamMemberRepo,
		userRepo:       deps.UserRepo,
		emailService:   deps.EmailService,
		authz:          deps.Authz,
		allowlist:      deps.Allowlist,
		cfg:            deps.Cfg,
		logger:         logger,
		audit:          deps.Audit,
	}
}

// InviteMembers invites multiple users to join a team
func (s *TeamInvitationService) InviteMembers(
	ctx context.Context,
	userID, teamID string,
	emails []string,
	role models.TeamMemberRole,
) ([]*models.TeamInvitation, error) {
	team, err := s.validateInvitingTeam(ctx, userID, teamID)
	if err != nil {
		return nil, err
	}

	// Normalized, de-duplicated, and all admitted by the access allowlist, or
	// the whole request is refused before anything is created or sent.
	if emails, err = s.admissibleInvitees(ctx, teamID, emails); err != nil {
		return nil, err
	}

	// Resolve the inviter's display name once — it's the same for every email
	// in this batch, and the invitation email must show a human-readable name
	// (never the raw user UUID). Lookup failures degrade to a fallback string
	// so a transient DB blip does not block onboarding.
	inviterName := inviterDisplayName(ctx, s.userRepo, s.logger, userID)

	// Create invitations
	invitations := make([]*models.TeamInvitation, 0, len(emails))
	duplicateEmails := make([]string, 0)
	now := time.Now()
	expiresAt := now.Add(7 * 24 * time.Hour) // 7 days

	for _, email := range emails {
		alreadyMember, skip := s.classifyInvitee(ctx, teamID, email)
		if alreadyMember {
			duplicateEmails = append(duplicateEmails, email)
			continue
		}
		if skip {
			continue
		}

		if s.hasPendingInvitationForTeam(ctx, teamID, email) {
			continue
		}

		invitation, err := s.createAndSendInvitation(ctx, invitationRequest{
			team: team, inviterID: userID, inviterName: inviterName,
			email: email, role: role, now: now, expiresAt: expiresAt,
		})
		if err != nil {
			return nil, err
		}

		invitations = append(invitations, invitation)

		s.logger.With(
			"service", logServiceVibeXPAPI,
			"component", logComponentTeamInvitation,
			"team_id", teamID,
			"email", email,
			"invitation_id", invitation.ID,
		).Info("Team invitation created successfully")
	}

	// If there are duplicate emails, return an error
	if len(duplicateEmails) > 0 {
		return invitations, NewDuplicateMembersError(duplicateEmails)
	}

	return invitations, nil
}

// admissibleInvitees returns the addresses to invite: normalized and
// de-duplicated (so one person typed twice in different casing is one
// invitation), after checking each against the access allowlist. The allowlist
// is the hard boundary: an address it rejects can never sign in, so inviting it
// would only create an invitation nobody can accept.
func (s *TeamInvitationService) admissibleInvitees(
	ctx context.Context, teamID string, emails []string,
) ([]string, error) {
	emails = normalizeInvitees(emails)
	if err := s.rejectInviteesOutsideAllowlist(ctx, teamID, emails); err != nil {
		return nil, err
	}
	return emails, nil
}

// normalizeInvitees returns the addresses in the form they are stored in
// (models.NormalizeEmail), without blanks and without repeats, in first-seen
// order.
func normalizeInvitees(emails []string) []string {
	seen := make(map[string]struct{}, len(emails))
	out := make([]string, 0, len(emails))
	for _, email := range emails {
		normalized := models.NormalizeEmail(email)
		if normalized == "" {
			continue
		}
		if _, dup := seen[normalized]; dup {
			continue
		}
		seen[normalized] = struct{}{}
		out = append(out, normalized)
	}
	return out
}

// rejectInviteesOutsideAllowlist returns an *InviteesNotAllowedError naming
// every address an ACTIVE access allowlist does not admit, and nil when all are
// admitted or no allowlist is active. Root instance admins are exempt, as they
// are at sign-in (the resolver applies that). An allowlist that cannot be
// evaluated fails the request: an invitation must not be created on a guess.
func (s *TeamInvitationService) rejectInviteesOutsideAllowlist(
	ctx context.Context, teamID string, emails []string,
) error {
	rejected, err := inviteesOutsideAllowlist(ctx, s.allowlist, emails)
	if err != nil {
		return err
	}
	if len(rejected) == 0 {
		return nil
	}
	s.logger.With(
		"service", logServiceVibeXPAPI,
		"component", logComponentTeamInvitation,
		"team_id", teamID,
		"rejected", len(rejected),
	).Info("Invitations refused: addresses not permitted by the access allowlist")
	return &InviteesNotAllowedError{Emails: rejected}
}

// inviteesOutsideAllowlist returns the addresses an active allowlist does not
// admit; a nil allowlist admits everyone.
func inviteesOutsideAllowlist(
	ctx context.Context, allowlist AccessAllowlistResolver, emails []string,
) ([]string, error) {
	if allowlist == nil {
		return nil, nil
	}
	var rejected []string
	for _, email := range emails {
		allowed, _, err := allowlist.IsEmailAllowed(ctx, email)
		if err != nil {
			return nil, fmt.Errorf("failed to evaluate the access allowlist: %w", err)
		}
		if !allowed {
			rejected = append(rejected, email)
		}
	}
	return rejected, nil
}

// validateInvitingTeam authorizes the inviter (owner/admin role) and loads the team,
// rejecting invitations to personal workspaces.
func (s *TeamInvitationService) validateInvitingTeam(
	ctx context.Context, userID, teamID string,
) (*models.Team, error) {
	// Verify user has permission to invite (owner/admin role)
	if err := s.canManageInvitations(ctx, userID, teamID); err != nil {
		return nil, err
	}

	// Get team details for email
	team, err := s.teamRepo.GetByID(ctx, teamID)
	if err != nil {
		return nil, fmt.Errorf("failed to get team: %w", err)
	}

	// Prevent invitations to personal workspaces
	if team.IsPersonal {
		s.logger.With(
			"service", logServiceVibeXPAPI,
			"component", logComponentTeamInvitation,
			"team_id", teamID,
			"user_id", userID,
		).Warn("Attempted to invite members to personal workspace")
		return nil, NewPersonalWorkspaceError(teamID)
	}

	return team, nil
}

// classifyInvitee checks whether the email belongs to an existing team member
// (alreadyMember) or must be skipped because the existence check failed (skip).
// A user that does not exist yet is invitable: both results are false.
func (s *TeamInvitationService) classifyInvitee(
	ctx context.Context, teamID, email string,
) (alreadyMember, skip bool) {
	// Check if user is already a member
	// First get the user by email
	user, err := s.userRepo.GetByEmail(ctx, email)
	if err == nil {
		// User exists, check if they're already a team member
		_, memberErr := s.teamMemberRepo.GetByTeamAndUser(ctx, teamID, user.ID)
		if memberErr == nil {
			s.logger.With(
				"service", logServiceVibeXPAPI,
				"component", logComponentTeamInvitation,
				"team_id", teamID,
				"email", email,
				"user_id", user.ID,
			).Warn("User already a member of team")
			return true, false
		}
		return false, false
	}
	if !errors.Is(err, repositories.ErrUserNotFound) {
		// Database error (not "user not found"), log and skip this email
		s.logger.With(
			"service", logServiceVibeXPAPI,
			"component", logComponentTeamInvitation,
			"team_id", teamID,
			"email", email,
			"error", fmt.Sprintf("%+v", err),
		).Error("Failed to check if user exists, skipping invitation for this email")
		return false, true
	}
	// If err contains "user not found", user doesn't exist yet, proceed with invitation
	return false, false
}

// hasPendingInvitationForTeam reports whether the email must be skipped because a
// pending invitation for this team already exists — or because the pending-invitation
// lookup itself failed (both cases are logged).
func (s *TeamInvitationService) hasPendingInvitationForTeam(ctx context.Context, teamID, email string) bool {
	// Check for existing pending invitation
	pendingInvitations, err := s.invitationRepo.GetPendingByEmail(ctx, email)
	if err != nil {
		// Database error when checking pending invitations
		s.logger.With(
			"service", logServiceVibeXPAPI,
			"component", logComponentTeamInvitation,
			"team_id", teamID,
			"email", email,
			"error", fmt.Sprintf("%+v", err),
		).Error("Failed to check pending invitations, skipping invitation for this email")
		return true
	}

	// Check if pending invitation already exists for this team
	for _, pending := range pendingInvitations {
		if pending.TeamID == teamID {
			s.logger.With(
				"service", logServiceVibeXPAPI,
				"component", logComponentTeamInvitation,
				"team_id", teamID,
				"email", email,
			).Warn("Pending invitation already exists for this email and team")
			return true
		}
	}
	return false
}

// invitationRequest carries the per-invitee parameters for one invitation in
// an InviteMembers batch.
type invitationRequest struct {
	team        *models.Team
	inviterID   string
	inviterName string
	email       string
	role        models.TeamMemberRole
	now         time.Time
	expiresAt   time.Time
}

// createAndSendInvitation mints a token, persists the invitation, and sends the
// invitation email (best-effort — a send failure is logged but does not fail the
// invitation). Token generation and persistence failures abort the whole batch.
func (s *TeamInvitationService) createAndSendInvitation(
	ctx context.Context, req invitationRequest,
) (*models.TeamInvitation, error) {
	team, inviterID, email, role := req.team, req.inviterID, req.email, req.role
	inviterName, now, expiresAt := req.inviterName, req.now, req.expiresAt
	// Generate secure token
	token, err := newInvitationToken()
	if err != nil {
		return nil, fmt.Errorf("failed to generate token: %w", err)
	}

	invitation := &models.TeamInvitation{
		TeamID:       team.ID,
		InviterID:    inviterID,
		InviteeEmail: email,
		Role:         role,
		Token:        token,
		Status:       models.InvitationStatusPending,
		ExpiresAt:    expiresAt,
		CreatedAt:    now,
		UpdatedAt:    now,
	}

	if err := s.invitationRepo.Create(ctx, invitation); err != nil {
		s.logger.With(
			"service", logServiceVibeXPAPI,
			"component", logComponentTeamInvitation,
			"team_id", team.ID,
			"email", email,
			"error", fmt.Sprintf("%+v", err),
		).Error("Failed to create invitation")
		return nil, fmt.Errorf("failed to create invitation: %w", err)
	}

	// Send invitation email as the inviting team: team.ID is already in scope here,
	// so the invitation arrives from the team's own address when it has configured
	// a provider.
	if err := s.emailService.SendTeamInvitation(
		ctx, team.ID, invitation, team.Name, inviterName); err != nil {
		s.logger.With(
			"service", logServiceVibeXPAPI,
			"component", logComponentTeamInvitation,
			"team_id", team.ID,
			"email", email,
			"error", fmt.Sprintf("%+v", err),
		).Error("Failed to send invitation email")

		// Continue with other invitations even if email fails
	}

	s.recordInvitationEvent(ctx, inviterID, invitation, team.Name, models.AuditOpTeamInviteSent)

	return invitation, nil
}

// InvitationDetails carries an invitation enriched with the team name and inviter info,
// suitable for rendering an invitee-facing landing page before acceptance.
type InvitationDetails struct {
	Invitation *models.TeamInvitation
	TeamName   string
	InvitedBy  *models.InviterInfo
}

// GetInvitationByToken loads a single invitation by its token and enriches it with the
// team name and inviter info for display.
//
// Effective state mapping:
//   - status == accepted/rejected/revoked  → *InvitationStateError
//   - status == pending and now > expires_at → *InvitationExpiredError
//   - repository GetByToken returns "not found" wrap → *InvitationNotFoundError
//
// Inviter lookup is best-effort: a failure does not abort the call (InvitedBy returns nil).
func (s *TeamInvitationService) GetInvitationByToken(
	ctx context.Context,
	token string,
) (*InvitationDetails, error) {
	invitation, err := s.invitationRepo.GetByToken(ctx, token)
	if err != nil {
		if errors.Is(err, repositories.ErrTeamInvitationNotFound) {
			return nil, NewInvitationNotFoundError(token)
		}
		return nil, fmt.Errorf("failed to get invitation by token: %w", err)
	}

	// Pre-flight: only invitations in pending+unexpired state are returnable.
	// Anything else maps to a typed error so the handler can pick the right
	// HTTP code without inspecting the raw status. Order: terminal states
	// (accepted/rejected/revoked) before expiry, so a fully-accepted
	// invitation never produces a misleading "expired" message.
	if invitation.Status != models.InvitationStatusPending {
		return nil, NewInvitationStateError(invitation.ID, invitation.Status)
	}
	if time.Now().After(invitation.ExpiresAt) {
		return nil, NewInvitationExpiredError(invitation.ID)
	}

	team, err := s.teamRepo.GetByID(ctx, invitation.TeamID)
	if err != nil {
		return nil, fmt.Errorf("failed to get team for invitation %s: %w", invitation.ID, err)
	}

	details := &InvitationDetails{
		Invitation: invitation,
		TeamName:   team.Name,
	}

	inviter, err := s.userRepo.GetByID(ctx, invitation.InviterID)
	if err != nil {
		s.logger.With(
			"service", logServiceVibeXPAPI,
			"component", logComponentTeamInvitation,
			"invitation_id", invitation.ID,
			"inviter_id", invitation.InviterID,
			"error", fmt.Sprintf("%+v", err),
		).Warn("Failed to load inviter for invitation, continuing without inviter info")
		return details, nil
	}

	details.InvitedBy = &models.InviterInfo{
		ID:    inviter.ID,
		Name:  inviter.Name,
		Email: inviter.Email,
	}

	return details, nil
}

// GetPendingInvitations retrieves the pending team invitations addressed to
// the user's email. An account whose address is not verified yet gets none:
// nothing has proven it owns that mailbox, so listing would hand it the
// invitation tokens sent there. This is the rule organization invitations
// follow (OrganizationInvitationService.ListForInvitee). Accepting by token
// is unaffected, since holding the emailed link proves the mailbox.
func (s *TeamInvitationService) GetPendingInvitations(
	ctx context.Context,
	user *models.User,
) ([]*models.TeamInvitation, error) {
	if user.EmailVerifiedAt == nil {
		return []*models.TeamInvitation{}, nil
	}
	invitations, err := s.invitationRepo.GetPendingByEmail(ctx, user.Email)
	if err != nil {
		return nil, fmt.Errorf("failed to get pending invitations: %w", err)
	}

	result := make([]*models.TeamInvitation, len(invitations))
	for i := range invitations {
		result[i] = &invitations[i]
	}

	return result, nil
}

// AcceptInvitation accepts a team invitation and returns the team ID
//
//nolint:funlen // Complex business logic with comprehensive security checks
func (s *TeamInvitationService) AcceptInvitation(
	ctx context.Context,
	token, userID string,
) (string, error) {
	// Get invitation by token
	invitation, err := s.invitationRepo.GetByToken(ctx, token)
	if err != nil {
		return "", fmt.Errorf("invalid invitation token: %w", err)
	}

	// Get the authenticated user's email to verify authorization
	user, err := s.userRepo.GetByID(ctx, userID)
	if err != nil {
		return "", fmt.Errorf("failed to get user: %w", err)
	}

	// Verify the user's email matches the invitation
	if !strings.EqualFold(user.Email, invitation.InviteeEmail) {
		s.logger.With(
			"service", logServiceVibeXPAPI,
			"component", logComponentTeamInvitation,
			"user_email", user.Email,
			"invitee_email", invitation.InviteeEmail,
			"invitation_id", invitation.ID,
		).Warn("User attempted to accept invitation for different email")
		return "", fmt.Errorf("this invitation was sent to a different email address")
	}

	// Verify invitation is pending and not expired
	if invitation.Status != models.InvitationStatusPending {
		return "", fmt.Errorf("invitation is not pending")
	}
	if time.Now().After(invitation.ExpiresAt) {
		return "", fmt.Errorf("invitation has expired")
	}

	// Check if user is already a member
	_, err = s.teamMemberRepo.GetByTeamAndUser(ctx, invitation.TeamID, userID)
	if err == nil {
		return "", fmt.Errorf("user is already a member of this team")
	}

	// Create team member
	now := time.Now()
	member := &models.TeamMember{
		TeamID:    invitation.TeamID,
		UserID:    userID,
		Role:      invitation.Role,
		CreatedAt: now,
		UpdatedAt: now,
	}

	// The member row and the status change are one transaction (#1435): a
	// failure leaves neither. The pre-checks above give the usual answers; the
	// repository's own conditions decide a race with another accept.
	err = s.invitationRepo.Accept(ctx, invitation.ID, member)
	switch {
	case errors.Is(err, repositories.ErrTeamMemberExists):
		return "", fmt.Errorf("user is already a member of this team")
	case errors.Is(err, repositories.ErrTeamInvitationNotPending):
		return "", fmt.Errorf("invitation is not pending")
	case err != nil:
		return "", fmt.Errorf("failed to accept invitation: %w", err)
	}

	s.logger.With(
		"service", logServiceVibeXPAPI,
		"component", logComponentTeamInvitation,
		"team_id", invitation.TeamID,
		"user_id", userID,
		"invitation_id", invitation.ID,
	).Info("Team invitation accepted successfully")
	s.recordInvitationEvent(ctx, userID, invitation, "", models.AuditOpTeamInviteAccepted)

	return invitation.TeamID, nil
}

// RejectInvitation rejects a team invitation
func (s *TeamInvitationService) RejectInvitation(ctx context.Context, token, userID string) error {
	// Get invitation by token
	invitation, err := s.invitationRepo.GetByToken(ctx, token)
	if err != nil {
		return fmt.Errorf("invalid invitation token: %w", err)
	}

	// Get the authenticated user's email to verify authorization
	user, err := s.userRepo.GetByID(ctx, userID)
	if err != nil {
		return fmt.Errorf("failed to get user: %w", err)
	}

	// Verify the user's email matches the invitation
	if !strings.EqualFold(user.Email, invitation.InviteeEmail) {
		s.logger.With(
			"service", logServiceVibeXPAPI,
			"component", logComponentTeamInvitation,
			"user_email", user.Email,
			"invitee_email", invitation.InviteeEmail,
			"invitation_id", invitation.ID,
		).Warn("User attempted to reject invitation for different email")
		return fmt.Errorf("user is not authorized to reject this invitation")
	}

	// Verify invitation is pending
	if invitation.Status != models.InvitationStatusPending {
		return fmt.Errorf("invitation is not pending")
	}

	// Update invitation status
	if err := s.invitationRepo.UpdateStatus(ctx, invitation.ID, models.InvitationStatusRejected); err != nil {
		return fmt.Errorf("failed to update invitation status: %w", err)
	}

	s.logger.With(
		"service", logServiceVibeXPAPI,
		"component", logComponentTeamInvitation,
		"invitation_id", invitation.ID,
	).
		Info("Team invitation rejected")
	s.recordInvitationEvent(ctx, userID, invitation, "", models.AuditOpTeamInviteRejected)

	return nil
}

// RevokeInvitation revokes a team invitation
func (s *TeamInvitationService) RevokeInvitation(
	ctx context.Context,
	userID, invitationID string,
) error {
	// Get invitation
	invitation, err := s.invitationRepo.GetByID(ctx, invitationID)
	if err != nil {
		return fmt.Errorf("invitation not found: %w", err)
	}

	// Verify user has permission to revoke
	if err := s.canManageInvitations(ctx, userID, invitation.TeamID); err != nil {
		return err
	}

	// Update invitation status
	if err := s.invitationRepo.UpdateStatus(ctx, invitationID, models.InvitationStatusRevoked); err != nil {
		return fmt.Errorf("failed to revoke invitation: %w", err)
	}

	s.logger.With(
		"service", logServiceVibeXPAPI,
		"component", logComponentTeamInvitation,
		"team_id", invitation.TeamID,
		"user_id", userID,
		"invitation_id", invitationID,
	).Info("Team invitation revoked")
	s.recordInvitationEvent(ctx, userID, invitation, "", models.AuditOpTeamInviteRevoked)

	return nil
}

// GetTeamInvitations retrieves all invitations for a team
func (s *TeamInvitationService) GetTeamInvitations(
	ctx context.Context,
	userID, teamID string,
) ([]models.TeamInvitation, error) {
	// Verify user has permission to view invitations
	if err := s.canManageInvitations(ctx, userID, teamID); err != nil {
		return nil, err
	}

	invitations, err := s.invitationRepo.GetByTeamID(ctx, teamID)
	if err != nil {
		return nil, fmt.Errorf("failed to get team invitations: %w", err)
	}

	return invitations, nil
}

// canManageInvitations authorizes invitation management (Owner/Admin) through
// the authz matrix.
//
// It replaces the former canManageTeam, which hand-compared roles AND folded a
// non-member into the error branch — surfacing "failed to check permissions"
// (a 500) where the answer is simply "denied". AuthorizationService maps a
// non-member to ErrPermissionDenied and reserves errors for real database
// failures, so that confusion goes away.
func (s *TeamInvitationService) canManageInvitations(ctx context.Context, userID, teamID string) error {
	return s.authz.Can(ctx, userID, teamID, authz.MemberInvite)
}

// inviterDisplayName looks up the inviter and returns a human-readable
// name suitable for the invitation email. It falls back through:
//  1. user.Name (trimmed) when set
//  2. the local-part of user.Email (the segment before "@")
//  3. fallbackInviterName ("A teammate")
//
// A failed lookup degrades to the constant fallback so a transient DB blip
// never blocks an invitation — and never lets the raw user UUID reach the
// recipient.
func inviterDisplayName(
	ctx context.Context, users repositories.UserRepository, logger *slog.Logger, userID string,
) string {
	user, err := users.GetByID(ctx, userID)
	if err != nil {
		logger.With(
			"service", logServiceVibeXPAPI,
			"user_id", userID,
			"error", fmt.Sprintf("%+v", err),
		).Warn("Failed to resolve inviter display name; using fallback")
		return fallbackInviterName
	}
	if user == nil {
		return fallbackInviterName
	}

	if name := strings.TrimSpace(user.Name); name != "" {
		return name
	}

	if local, _, ok := strings.Cut(strings.TrimSpace(user.Email), "@"); ok {
		if local = strings.TrimSpace(local); local != "" {
			return local
		}
	}

	return fallbackInviterName
}

// newInvitationToken generates a secure random token for invitations
func newInvitationToken() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", fmt.Errorf("failed to generate random token: %w", err)
	}
	// RawURLEncoding (unpadded) keeps the token free of reserved characters, so it
	// survives a URL path segment untouched. Padded URLEncoding emits a trailing
	// '=' that clients percent-encode to %3D (#251). Existing padded tokens still
	// resolve — the handlers decode the path parameter before lookup.
	return base64.RawURLEncoding.EncodeToString(b), nil
}

// recordInvitationEvent records op on an invitation. The invitee's address and
// role are recorded; the token never is. teamName may be empty, in which case
// the recorder looks it up.
func (s *TeamInvitationService) recordInvitationEvent(
	ctx context.Context, actorID string, invitation *models.TeamInvitation, teamName string, op models.AuditOperation,
) {
	audit.SafeRecord(ctx, s.audit, invitationEvent(actorID, invitation, teamName, op))
}

// invitationEvent builds the audit event of op on an invitation.
func invitationEvent(
	actorID string, invitation *models.TeamInvitation, teamName string, op models.AuditOperation,
) audit.Event {
	return audit.Event{
		Operation: op, Actor: auditActorID(actorID), TeamID: invitation.TeamID, TeamName: teamName,
		ResourceType: models.AuditResourceTypeInvitation, ResourceID: invitation.ID,
		ResourceName: invitation.InviteeEmail,
		Metadata:     map[string]any{auditMetaInviteeEmail: invitation.InviteeEmail, "role": string(invitation.Role)},
	}
}
