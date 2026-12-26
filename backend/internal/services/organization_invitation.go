package services

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/vibexp/vibexp/internal/authz"
	"github.com/vibexp/vibexp/internal/models"
	"github.com/vibexp/vibexp/internal/repositories"
	"github.com/vibexp/vibexp/internal/services/audit"
)

// organizationInvitationLifetime is how long an invitation can be accepted, from
// when it was sent or last resent.
const organizationInvitationLifetime = 7 * 24 * time.Hour

// organizationInviteTriggerResend marks an organization.invite.sent event that
// repeats an existing invitation.
const organizationInviteTriggerResend = "resend"

// organizationInviteTriggerReplaced marks an organization.invite.revoked event
// of an expired invitation whose address was invited again.
const organizationInviteTriggerReplaced = "replaced"

// ErrOwnerInvitationNotResendable is returned for resending an owner invitation
// from within the organization: an instance admin appoints the owner again.
var ErrOwnerInvitationNotResendable = errors.New("only an instance admin can resend an owner invitation")

// auditMetaInviteeEmail is the audit metadata key of an invited address.
const auditMetaInviteeEmail = "invitee_email"

// auditMetaTeamIDs is the audit metadata key of the teams an invitation assigns.
const auditMetaTeamIDs = "team_ids"

// OrganizationMembersExistError names invited addresses that already belong to
// members of the organization. Nothing was created.
type OrganizationMembersExistError struct {
	Emails []string
}

// Error implements the error interface.
func (e *OrganizationMembersExistError) Error() string {
	return "already members of the organization: " + strings.Join(e.Emails, ", ")
}

// InvalidTeamAssignmentsError names assigned teams that cannot be used: unknown,
// of another organization, or a private workspace. The three are not told
// apart, so the answer does not reveal what exists elsewhere.
type InvalidTeamAssignmentsError struct {
	TeamIDs []string
}

// Error implements the error interface.
func (e *InvalidTeamAssignmentsError) Error() string {
	return "not a team of this organization: " + strings.Join(e.TeamIDs, ", ")
}

// OrganizationInviteRequest is what one batch of invitations offers.
type OrganizationInviteRequest struct {
	Emails          []string
	Role            models.OrganizationRole
	TeamAssignments []models.OrganizationTeamAssignment
}

// OrganizationInviteResult is the outcome of a batch.
type OrganizationInviteResult struct {
	Invitations []*models.OrganizationInvitation
	// AlreadyInvited are addresses left alone because they have a pending
	// invitation, which can be resent or revoked.
	AlreadyInvited []string
}

// OrganizationInvitationServiceInterface manages invitations to an organization
// (#1740) and lets the invited person use them (#1741).
type OrganizationInvitationServiceInterface interface {
	OrganizationInvitationLinks
	// The methods below need org.member.invite and return
	// ErrOrganizationNotFound for a caller who is not a member.

	// Invite creates one invitation per address and emails it. Either the whole
	// batch is admissible or nothing is created: it returns
	// *InviteesNotAllowedError, *OrganizationMembersExistError or
	// *InvalidTeamAssignmentsError.
	Invite(
		ctx context.Context, userID, organizationID string, req OrganizationInviteRequest,
	) (*OrganizationInviteResult, error)
	// ListPending returns a page of the pending invitations, newest first,
	// expired ones included, and how many there are. An owner invitation has no
	// token: whoever holds it could pass it on, and only instance admins may.
	ListPending(
		ctx context.Context, userID, organizationID string, limit, offset int,
	) ([]models.OrganizationInvitation, int, error)
	// Revoke makes the invitation's link unusable. Only an owner can revoke an
	// owner invitation; it returns ErrOrganizationOwnerOnly for anyone else.
	Revoke(ctx context.Context, userID, organizationID, invitationID string) error
	// Resend emails a pending invitation again, with the same link and a new
	// expiry date. The address is checked as when inviting. An owner invitation
	// comes from an instance admin: it returns ErrOwnerInvitationNotResendable.
	Resend(ctx context.Context, userID, organizationID, invitationID string) (*models.OrganizationInvitation, error)
}

// OrganizationInvitationServiceDeps groups the service's dependencies.
type OrganizationInvitationServiceDeps struct {
	Invitations   repositories.OrganizationInvitationRepository
	Organizations repositories.OrganizationRepository
	Teams         repositories.TeamRepository
	Users         repositories.UserRepository
	// Workspaces gives an invitee who has no default team yet a team to land on.
	Workspaces TeamServiceInterface
	Email      EmailServiceInterface
	Authz      OrganizationAuthorizationServiceInterface
	// Allowlist is the access allowlist an invited address must satisfy.
	Allowlist AccessAllowlistResolver
	Audit     audit.Recorder
	Logger    *slog.Logger
}

// OrganizationInvitationService implements OrganizationInvitationServiceInterface.
type OrganizationInvitationService struct {
	deps OrganizationInvitationServiceDeps
}

var _ OrganizationInvitationServiceInterface = (*OrganizationInvitationService)(nil)

// NewOrganizationInvitationService creates the service.
func NewOrganizationInvitationService(deps OrganizationInvitationServiceDeps) *OrganizationInvitationService {
	return &OrganizationInvitationService{deps: deps}
}

func (s *OrganizationInvitationService) authorize(ctx context.Context, userID, organizationID string) error {
	return s.deps.Authz.Can(ctx, userID, organizationID, authz.OrganizationMemberInvite)
}

// Invite implements OrganizationInvitationServiceInterface.
func (s *OrganizationInvitationService) Invite(
	ctx context.Context, userID, organizationID string, req OrganizationInviteRequest,
) (*OrganizationInviteResult, error) {
	if err := s.authorize(ctx, userID, organizationID); err != nil {
		return nil, err
	}
	organization, err := s.deps.Organizations.GetByID(ctx, organizationID)
	if err != nil {
		return nil, err
	}
	emails := normalizeInvitees(req.Emails)
	teamNames, err := s.validate(ctx, organizationID, emails, req.TeamAssignments)
	if err != nil {
		return nil, err
	}

	invitations := make([]*models.OrganizationInvitation, 0, len(emails))
	expiresAt := time.Now().Add(organizationInvitationLifetime)
	for _, email := range emails {
		token, tokenErr := newInvitationToken()
		if tokenErr != nil {
			return nil, tokenErr
		}
		invitations = append(invitations, &models.OrganizationInvitation{
			InviterID: userID, InviteeEmail: email, Role: req.Role, TeamAssignments: req.TeamAssignments,
			Token: token, ExpiresAt: expiresAt,
		})
	}
	created, replaced, err := s.deps.Invitations.CreateBatch(ctx, organizationID, invitations)
	if err != nil {
		return nil, err
	}
	for _, invitation := range replaced {
		s.record(ctx, userID, invitation, models.AuditOpOrganizationInviteRevoked, organizationInviteTriggerReplaced)
	}
	inviterName := inviterDisplayName(ctx, s.deps.Users, s.deps.Logger, userID)
	for _, invitation := range created {
		s.record(ctx, userID, invitation, models.AuditOpOrganizationInviteSent, "")
		s.send(ctx, invitation, organization.Name, inviterName, teamNames)
	}
	return &OrganizationInviteResult{Invitations: created, AlreadyInvited: notCreated(emails, created)}, nil
}

// validate checks the whole batch before anything is created and returns the
// names of the assigned teams.
func (s *OrganizationInvitationService) validate(
	ctx context.Context, organizationID string, emails []string, assignments []models.OrganizationTeamAssignment,
) ([]string, error) {
	if err := s.checkInvitees(ctx, organizationID, emails); err != nil {
		return nil, err
	}
	teams, invalid, err := assignedTeams(ctx, s.deps.Teams, organizationID, assignments)
	if err != nil {
		return nil, err
	}
	if len(invalid) > 0 {
		return nil, &InvalidTeamAssignmentsError{TeamIDs: invalid}
	}
	return invitationTeamNames(teams), nil
}

// checkInvitees returns *InviteesNotAllowedError or *OrganizationMembersExistError
// when some of the addresses could not use an invitation.
func (s *OrganizationInvitationService) checkInvitees(
	ctx context.Context, organizationID string, emails []string,
) error {
	rejected, err := inviteesOutsideAllowlist(ctx, s.deps.Allowlist, emails)
	if err != nil {
		return err
	}
	if len(rejected) > 0 {
		return &InviteesNotAllowedError{Emails: rejected}
	}
	var members []string
	for _, email := range emails {
		isMember, memberErr := s.isMember(ctx, organizationID, email)
		if memberErr != nil {
			return memberErr
		}
		if isMember {
			members = append(members, email)
		}
	}
	if len(members) > 0 {
		return &OrganizationMembersExistError{Emails: members}
	}
	return nil
}

func (s *OrganizationInvitationService) isMember(ctx context.Context, organizationID, email string) (bool, error) {
	user, err := s.deps.Users.GetByEmail(ctx, email)
	if errors.Is(err, repositories.ErrUserNotFound) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("failed to look up an invited address: %w", err)
	}
	_, err = s.deps.Organizations.GetMember(ctx, organizationID, user.ID)
	if errors.Is(err, repositories.ErrOrganizationMemberNotFound) {
		return false, nil
	}
	return err == nil, err
}

// assignedTeams returns the usable teams, in order, and the ids of the others.
func assignedTeams(
	ctx context.Context, repo repositories.TeamRepository, organizationID string,
	assignments []models.OrganizationTeamAssignment,
) (teams []models.OrganizationInvitationTeam, invalid []string, err error) {
	for _, assignment := range assignments {
		team, err := repo.GetByID(ctx, assignment.TeamID)
		switch {
		case errors.Is(err, repositories.ErrTeamNotFound):
			invalid = append(invalid, assignment.TeamID)
		case err != nil:
			return nil, nil, fmt.Errorf("failed to look up an assigned team: %w", err)
		case team.OrganizationID != organizationID || team.IsPersonal:
			invalid = append(invalid, assignment.TeamID)
		default:
			teams = append(teams, models.OrganizationInvitationTeam{ID: team.ID, Name: team.Name})
		}
	}
	return teams, invalid, nil
}

func invitationTeamNames(teams []models.OrganizationInvitationTeam) []string {
	if len(teams) == 0 {
		return nil
	}
	names := make([]string, 0, len(teams))
	for _, team := range teams {
		names = append(names, team.Name)
	}
	return names
}

// ListPending implements OrganizationInvitationServiceInterface.
func (s *OrganizationInvitationService) ListPending(
	ctx context.Context, userID, organizationID string, limit, offset int,
) ([]models.OrganizationInvitation, int, error) {
	if err := s.authorize(ctx, userID, organizationID); err != nil {
		return nil, 0, err
	}
	invitations, total, err := s.deps.Invitations.ListPending(ctx, organizationID, limit, offset)
	for i := range invitations {
		if invitations[i].Role == models.OrganizationRoleOwner {
			invitations[i].Token = ""
		}
	}
	return invitations, total, err
}

// Revoke implements OrganizationInvitationServiceInterface.
func (s *OrganizationInvitationService) Revoke(
	ctx context.Context, userID, organizationID, invitationID string,
) error {
	role, err := s.deps.Authz.Authorize(ctx, userID, organizationID, authz.OrganizationMemberInvite)
	if err != nil {
		return err
	}
	if role != models.OrganizationRoleOwner {
		pending, getErr := s.deps.Invitations.GetPending(ctx, organizationID, invitationID)
		if getErr != nil {
			return getErr
		}
		if pending.Role == models.OrganizationRoleOwner {
			return ErrOrganizationOwnerOnly
		}
	}
	invitation, err := s.deps.Invitations.Revoke(ctx, organizationID, invitationID)
	if err != nil {
		return err
	}
	s.record(ctx, userID, invitation, models.AuditOpOrganizationInviteRevoked, "")
	return nil
}

// Resend implements OrganizationInvitationServiceInterface.
func (s *OrganizationInvitationService) Resend(
	ctx context.Context, userID, organizationID, invitationID string,
) (*models.OrganizationInvitation, error) {
	if err := s.authorize(ctx, userID, organizationID); err != nil {
		return nil, err
	}
	organization, err := s.deps.Organizations.GetByID(ctx, organizationID)
	if err != nil {
		return nil, err
	}
	// The allowlist may have changed, or the person joined another way.
	pending, err := s.deps.Invitations.GetPending(ctx, organizationID, invitationID)
	if err != nil {
		return nil, err
	}
	if pending.Role == models.OrganizationRoleOwner {
		return nil, ErrOwnerInvitationNotResendable
	}
	if err = s.checkInvitees(ctx, organizationID, []string{pending.InviteeEmail}); err != nil {
		return nil, err
	}
	invitation, err := s.deps.Invitations.Extend(
		ctx, organizationID, invitationID, time.Now().Add(organizationInvitationLifetime))
	if err != nil {
		return nil, err
	}
	s.record(ctx, userID, invitation, models.AuditOpOrganizationInviteSent, organizationInviteTriggerResend)
	// A team deleted since the invitation was made is left out of the email.
	teams, _, err := assignedTeams(ctx, s.deps.Teams, organizationID, invitation.TeamAssignments)
	if err != nil {
		s.deps.Logger.Warn("Resending an invitation without its team names", "invitation_id", invitation.ID, "error", err)
	}
	s.send(ctx, invitation, organization.Name, inviterDisplayName(ctx, s.deps.Users, s.deps.Logger, userID),
		invitationTeamNames(teams))
	return invitation, nil
}

// send emails the invitation. A failure is logged and does not fail the
// request: the invitation exists, and its link can be shared or resent.
func (s *OrganizationInvitationService) send(
	ctx context.Context, invitation *models.OrganizationInvitation,
	organizationName, inviterName string, teamNames []string,
) {
	err := s.deps.Email.SendOrganizationInvitation(ctx, invitation, organizationName, inviterName, teamNames)
	if err != nil {
		s.deps.Logger.Error("Failed to send organization invitation email",
			"organization_id", invitation.OrganizationID, "invitation_id", invitation.ID, "error", err)
	}
}

// record audits op on the invitation. The token is never recorded.
func (s *OrganizationInvitationService) record(
	ctx context.Context, actorID string, invitation *models.OrganizationInvitation,
	op models.AuditOperation, trigger string,
) {
	audit.SafeRecord(ctx, s.deps.Audit, organizationInvitationEvent(actorID, invitation, op, trigger))
}

func organizationInvitationEvent(
	actorID string, invitation *models.OrganizationInvitation, op models.AuditOperation, trigger string,
) audit.Event {
	teamIDs := make([]string, 0, len(invitation.TeamAssignments))
	for _, assignment := range invitation.TeamAssignments {
		teamIDs = append(teamIDs, assignment.TeamID)
	}
	metadata := map[string]any{
		auditMetaInviteeEmail: invitation.InviteeEmail, "role": string(invitation.Role), auditMetaTeamIDs: teamIDs,
	}
	if trigger != "" {
		metadata[auditMetaTrigger] = trigger
	}
	return audit.Event{
		Operation: op, Actor: auditActorID(actorID), OrganizationID: invitation.OrganizationID,
		ResourceType: models.AuditResourceTypeOrganizationInvitation,
		ResourceID:   invitation.ID, ResourceName: invitation.InviteeEmail, Metadata: metadata,
	}
}

func notCreated(emails []string, created []*models.OrganizationInvitation) []string {
	done := make(map[string]bool, len(created))
	for _, invitation := range created {
		done[invitation.InviteeEmail] = true
	}
	var left []string
	for _, email := range emails {
		if !done[email] {
			left = append(left, email)
		}
	}
	return left
}
