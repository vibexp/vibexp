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

	"github.com/google/uuid"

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
	orgInvitations repositories.OrganizationInvitationRepository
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
	// InvitationRepo serves the team invitations still in use by their token:
	// preview, accept and reject (#1775 removes them). Nothing new is written
	// to it (#1742).
	InvitationRepo repositories.TeamInvitationRepository
	// OrganizationInvitationRepo stores what the deprecated team invitation
	// endpoints send, list and revoke: organization invitations that assign the
	// team (#1742).
	OrganizationInvitationRepo repositories.OrganizationInvitationRepository
	TeamRepo                   repositories.TeamRepository
	TeamMemberRepo             repositories.TeamMemberRepository
	UserRepo                   repositories.UserRepository
	EmailService               EmailServiceInterface
	Authz                      AuthorizationServiceInterface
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
		orgInvitations: deps.OrganizationInvitationRepo,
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

	invitees := make([]string, 0, len(emails))
	duplicateEmails := make([]string, 0)
	for _, email := range emails {
		alreadyMember, skip := s.classifyInvitee(ctx, teamID, email)
		if alreadyMember {
			duplicateEmails = append(duplicateEmails, email)
			continue
		}
		if !skip {
			invitees = append(invitees, email)
		}
	}

	invitations, err := s.createAndSendInvitations(ctx, team, userID, inviterName, invitees, role)
	if err != nil {
		return nil, err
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

// teamInvitationLifetime is how long an invitation sent through the team
// endpoints can be accepted.
const teamInvitationLifetime = 7 * 24 * time.Hour

// createAndSendInvitations stores one organization invitation per address,
// with the organization role member and the team as its single assignment, and
// emails each one as the team (#1742). An address that already has a pending,
// unexpired invitation to this team is left out. An address of someone who
// already belongs to the organization is invited all the same: accepting never
// lowers their organization role and only adds the team. Token generation and
// persistence failures abort the whole batch; an email that cannot be sent is
// logged and does not.
func (s *TeamInvitationService) createAndSendInvitations(
	ctx context.Context, team *models.Team, inviterID, inviterName string,
	emails []string, role models.TeamMemberRole,
) ([]*models.TeamInvitation, error) {
	if len(emails) == 0 {
		return []*models.TeamInvitation{}, nil
	}
	expiresAt := time.Now().Add(teamInvitationLifetime)
	pending := make([]*models.OrganizationInvitation, 0, len(emails))
	for _, email := range emails {
		token, err := newInvitationToken()
		if err != nil {
			return nil, fmt.Errorf("failed to generate token: %w", err)
		}
		pending = append(pending, &models.OrganizationInvitation{
			InviterID: inviterID, InviteeEmail: email, Role: models.OrganizationRoleMember,
			TeamAssignments: []models.OrganizationTeamAssignment{{TeamID: team.ID, Role: role}},
			Token:           token, ExpiresAt: expiresAt,
		})
	}

	created, err := s.orgInvitations.CreateForTeam(ctx, team.OrganizationID, team.ID, pending)
	if err != nil {
		s.logger.With(
			"service", logServiceVibeXPAPI,
			"component", logComponentTeamInvitation,
			"team_id", team.ID,
			"error", fmt.Sprintf("%+v", err),
		).Error("Failed to create invitations")
		return nil, fmt.Errorf("failed to create invitation: %w", err)
	}

	invitations := make([]*models.TeamInvitation, 0, len(created))
	for _, orgInvitation := range created {
		invitation := teamInvitationView(orgInvitation, team.ID)
		// Sent as the inviting team, so the invitation arrives from the team's
		// own address when it has configured a provider.
		if err := s.emailService.SendTeamInvitation(
			ctx, team.ID, invitation, team.Name, inviterName); err != nil {
			s.logger.With(
				"service", logServiceVibeXPAPI,
				"component", logComponentTeamInvitation,
				"team_id", team.ID,
				"invitation_id", invitation.ID,
				"error", fmt.Sprintf("%+v", err),
			).Error("Failed to send invitation email")
		}
		s.recordOrganizationInvitationEvent(ctx, inviterID, orgInvitation, team, models.AuditOpOrganizationInviteSent)
		s.logger.With(
			"service", logServiceVibeXPAPI,
			"component", logComponentTeamInvitation,
			"team_id", team.ID,
			"invitation_id", invitation.ID,
		).Info("Team invitation created successfully")
		invitations = append(invitations, invitation)
	}
	return invitations, nil
}

// teamInvitationView presents an organization invitation that assigns teamID
// in the shape of a team invitation, which is what the deprecated team
// endpoints answer with.
func teamInvitationView(invitation *models.OrganizationInvitation, teamID string) *models.TeamInvitation {
	view := &models.TeamInvitation{
		ID: invitation.ID, TeamID: teamID, InviterID: invitation.InviterID,
		InviteeEmail: invitation.InviteeEmail, Role: models.TeamMemberRoleMember, Token: invitation.Token,
		Status: invitation.Status, ExpiresAt: invitation.ExpiresAt,
		CreatedAt: invitation.CreatedAt, UpdatedAt: invitation.UpdatedAt,
	}
	if assignment, ok := teamAssignment(invitation, teamID); ok {
		view.Role = assignment.Role
	}
	return view
}

// teamAssignment returns the invitation's assignment to teamID.
func teamAssignment(
	invitation *models.OrganizationInvitation, teamID string,
) (models.OrganizationTeamAssignment, bool) {
	for _, assignment := range invitation.TeamAssignments {
		if assignment.TeamID == teamID {
			return assignment, true
		}
	}
	return models.OrganizationTeamAssignment{}, false
}

// recordOrganizationInvitationEvent audits op on an invitation handled through
// the team endpoints: an organization invitation event, attributed to the team.
func (s *TeamInvitationService) recordOrganizationInvitationEvent(
	ctx context.Context, actorID string, invitation *models.OrganizationInvitation,
	team *models.Team, op models.AuditOperation,
) {
	event := organizationInvitationEvent(actorID, invitation, op, "")
	event.TeamID, event.TeamName = team.ID, team.Name
	audit.SafeRecord(ctx, s.audit, event)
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

// RevokeInvitation revokes a pending invitation to the team. It acts on an
// organization invitation whose only assignment is this team: one that also
// assigns other teams returns *TeamInvitationSpansTeamsError, so revoking it
// stays with the organization's own endpoint. An invitation that does not
// assign the team, or is no longer pending, is not found.
func (s *TeamInvitationService) RevokeInvitation(
	ctx context.Context,
	userID, teamID, invitationID string,
) error {
	if err := s.canManageInvitations(ctx, userID, teamID); err != nil {
		return err
	}
	team, err := s.teamRepo.GetByID(ctx, teamID)
	if err != nil {
		return fmt.Errorf("failed to get team: %w", err)
	}
	if _, parseErr := uuid.Parse(invitationID); parseErr != nil {
		return NewInvitationNotFoundError(invitationID)
	}

	invitation, err := s.orgInvitations.GetPending(ctx, team.OrganizationID, invitationID)
	if err != nil {
		return revokeLookupError(invitationID, err)
	}
	if _, ok := teamAssignment(invitation, teamID); !ok {
		return NewInvitationNotFoundError(invitationID)
	}
	if len(invitation.TeamAssignments) > 1 {
		return &TeamInvitationSpansTeamsError{OrganizationID: team.OrganizationID, InvitationID: invitationID}
	}

	revoked, err := s.orgInvitations.Revoke(ctx, team.OrganizationID, invitationID)
	if err != nil {
		return revokeLookupError(invitationID, err)
	}

	s.logger.With(
		"service", logServiceVibeXPAPI,
		"component", logComponentTeamInvitation,
		"team_id", teamID,
		"user_id", userID,
		"invitation_id", invitationID,
	).Info("Team invitation revoked")
	s.recordOrganizationInvitationEvent(ctx, userID, revoked, team, models.AuditOpOrganizationInviteRevoked)

	return nil
}

// revokeLookupError maps a repository answer about an invitation that cannot
// be revoked: one that is gone or no longer pending is not found.
func revokeLookupError(invitationID string, err error) error {
	if errors.Is(err, repositories.ErrOrganizationInvitationNotFound) ||
		errors.Is(err, repositories.ErrOrganizationInvitationNotPending) {
		return NewInvitationNotFoundError(invitationID)
	}
	return fmt.Errorf("failed to revoke invitation: %w", err)
}

// TeamInvitationSpansTeamsError is returned when the deprecated team endpoint
// is asked to revoke an organization invitation that also places the person in
// other teams. Revoking it would take that access away too, so it is left to
// the organization's endpoint.
type TeamInvitationSpansTeamsError struct {
	OrganizationID string
	InvitationID   string
}

// Error implements the error interface.
func (e *TeamInvitationSpansTeamsError) Error() string {
	return "the invitation also assigns other teams; revoke it through " + e.ReplacementPath()
}

// ReplacementPath is the organization endpoint that revokes the invitation.
func (e *TeamInvitationSpansTeamsError) ReplacementPath() string {
	return "/api/v1/organizations/" + e.OrganizationID + "/invitations/" + e.InvitationID
}

// GetTeamInvitations returns the pending invitations to the team: every
// pending organization invitation that assigns it, expired ones included,
// newest first (#1742).
func (s *TeamInvitationService) GetTeamInvitations(
	ctx context.Context,
	userID, teamID string,
) ([]models.TeamInvitation, error) {
	// Verify user has permission to view invitations
	if err := s.canManageInvitations(ctx, userID, teamID); err != nil {
		return nil, err
	}
	team, err := s.teamRepo.GetByID(ctx, teamID)
	if err != nil {
		return nil, fmt.Errorf("failed to get team: %w", err)
	}

	pending, err := s.orgInvitations.ListPendingForTeam(ctx, team.OrganizationID, teamID)
	if err != nil {
		return nil, fmt.Errorf("failed to get team invitations: %w", err)
	}
	invitations := make([]models.TeamInvitation, 0, len(pending))
	for i := range pending {
		invitations = append(invitations, *teamInvitationView(&pending[i], teamID))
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
