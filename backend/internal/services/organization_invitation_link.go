package services

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"unicode/utf8"

	"github.com/vibexp/vibexp/internal/contextkeys"
	"github.com/vibexp/vibexp/internal/models"
	"github.com/vibexp/vibexp/internal/repositories"
	"github.com/vibexp/vibexp/internal/services/audit"
)

// What the invited person does with an organization invitation (#1741).

// organizationRoleTriggerInvitation marks a role raised by accepting an
// invitation.
const organizationRoleTriggerInvitation = "invitation_accepted"

// ErrInvitationForOtherEmail is returned when the signed-in account does not
// have the invited email.
var ErrInvitationForOtherEmail = errors.New("the invitation was sent to a different email address")

// OrganizationInvitationLinks is the invited person's side of organization
// invitations. A link that cannot be used is ErrInvitationUnusable, whatever
// the reason.
type OrganizationInvitationLinks interface {
	// View describes the invitation behind a link.
	View(ctx context.Context, token string) (*OrganizationInvitationDetails, error)
	// ListForInvitee describes the usable invitations of the account's address,
	// tokens included. An account whose email is unverified gets none:
	// whoever holds a copied invitation link can register one for its address,
	// and could then accept an organization role meant for the address's owner.
	// The link in the invitation email works for such an account.
	// A credential bound to an organization lists only that one's invitations.
	ListForInvitee(ctx context.Context, user *models.User) ([]OrganizationInvitationDetails, error)
	// Accept joins the organization and the assigned teams, or changes nothing.
	// Returns ErrInvitationForOtherEmail for an account with another address.
	Accept(ctx context.Context, userID, token string) (*OrganizationInvitationJoin, error)
	// Reject declines the invitation, with the same errors as Accept.
	Reject(ctx context.Context, userID, token string) error
}

// OrganizationInvitationDetails is an invitation as its invitee sees it.
type OrganizationInvitationDetails struct {
	Invitation       *models.OrganizationInvitation
	OrganizationName string
	// Teams are the assigned teams that still exist.
	Teams []models.OrganizationInvitationTeam
	// InvitedBy is nil when the inviter's account could not be read.
	InvitedBy *models.InviterInfo
}

// OrganizationInvitationJoin is the outcome of accepting.
type OrganizationInvitationJoin struct {
	OrganizationID   string
	OrganizationName string
	Teams            []models.OrganizationInvitationTeam
	// LandingTeam is where to take the person: the first assigned team, or
	// their default team in the organization when none was assigned. Its ID is empty when
	// neither exists.
	LandingTeam models.OrganizationInvitationTeam
}

// isLookupToken reports whether PostgreSQL can compare token at all. One it
// cannot (invalid UTF-8, a NUL byte) is an unknown token, not a server fault.
func isLookupToken(token string) bool {
	return token != "" && utf8.ValidString(token) && !strings.ContainsRune(token, 0)
}

// usableOrganizationInvitation returns ErrInvitationUnusable for every link
// that cannot be used.
func usableOrganizationInvitation(
	ctx context.Context, invitations repositories.OrganizationInvitationRepository, token string,
) (*models.OrganizationInvitation, error) {
	if !isLookupToken(token) {
		return nil, ErrInvitationUnusable
	}
	invitation, err := invitations.GetUsableByToken(ctx, token)
	if errors.Is(err, repositories.ErrOrganizationInvitationNotFound) {
		return nil, ErrInvitationUnusable
	}
	return invitation, err
}

// acceptOrganizationInvitation accepts for the user and audits it. The caller
// has checked that the invitation is theirs.
func acceptOrganizationInvitation(
	ctx context.Context, invitations repositories.OrganizationInvitationRepository,
	recorder audit.Recorder, logger *slog.Logger, invitation *models.OrganizationInvitation, userID string,
) (*models.OrganizationInvitationAcceptance, error) {
	acceptance, err := invitations.Accept(ctx, invitation, userID, privateWorkspaceDraft())
	if errors.Is(err, repositories.ErrOrganizationInvitationNotPending) {
		return nil, ErrInvitationUnusable
	}
	if err != nil {
		return nil, err
	}
	event := organizationInvitationEvent(userID, invitation, models.AuditOpOrganizationInviteAccepted, "")
	if acceptance.Workspace != nil {
		event.Metadata["workspace_id"] = acceptance.Workspace.ID
		event.Metadata["workspace_created"] = acceptance.WorkspaceCreated
	}
	audit.SafeRecord(ctx, recorder, event)
	if acceptance.RoleChange != nil {
		recordOrganizationRoleChange(
			ctx, recorder, logger, *acceptance.RoleChange, auditActorID(userID), organizationRoleTriggerInvitation)
	}
	return acceptance, nil
}

// View implements OrganizationInvitationLinks.
func (s *OrganizationInvitationService) View(
	ctx context.Context, token string,
) (*OrganizationInvitationDetails, error) {
	invitation, err := usableOrganizationInvitation(ctx, s.deps.Invitations, token)
	if err != nil {
		return nil, err
	}
	return s.describe(ctx, invitation)
}

// ListForInvitee implements OrganizationInvitationLinks.
func (s *OrganizationInvitationService) ListForInvitee(
	ctx context.Context, user *models.User,
) ([]OrganizationInvitationDetails, error) {
	if user.EmailVerifiedAt == nil {
		return nil, nil
	}
	invitations, err := s.deps.Invitations.ListUsableByEmail(ctx, user.Email)
	if err != nil {
		return nil, err
	}
	details := make([]OrganizationInvitationDetails, 0, len(invitations))
	for i := range invitations {
		if !contextkeys.CredentialAllowsOrganization(ctx, invitations[i].OrganizationID) {
			continue
		}
		described, err := s.describe(ctx, &invitations[i])
		if err != nil {
			return nil, err
		}
		details = append(details, *described)
	}
	return details, nil
}

func (s *OrganizationInvitationService) describe(
	ctx context.Context, invitation *models.OrganizationInvitation,
) (*OrganizationInvitationDetails, error) {
	organization, err := s.deps.Organizations.GetByID(ctx, invitation.OrganizationID)
	if err != nil {
		return nil, fmt.Errorf("failed to load the invitation's organization: %w", err)
	}
	teams, _, err := assignedTeams(ctx, s.deps.Teams, invitation.OrganizationID, invitation.TeamAssignments)
	if err != nil {
		return nil, err
	}
	details := &OrganizationInvitationDetails{
		Invitation: invitation, OrganizationName: organization.Name, Teams: teams,
	}
	inviter, err := s.deps.Users.GetByID(ctx, invitation.InviterID)
	if err != nil {
		s.deps.Logger.Warn("Showing an invitation without its inviter", "invitation_id", invitation.ID, "error", err)
		return details, nil
	}
	details.InvitedBy = &models.InviterInfo{ID: inviter.ID, Name: inviter.Name, Email: inviter.Email}
	return details, nil
}

// forInvitee returns the usable invitation behind token. The account must have
// the invited address.
func (s *OrganizationInvitationService) forInvitee(
	ctx context.Context, userID, token string,
) (*models.OrganizationInvitation, error) {
	invitation, err := usableOrganizationInvitation(ctx, s.deps.Invitations, token)
	if err != nil {
		return nil, err
	}
	user, err := s.deps.Users.GetByID(ctx, userID)
	if err != nil {
		return nil, fmt.Errorf("failed to load the invitee's account: %w", err)
	}
	if models.NormalizeEmail(user.Email) != invitation.InviteeEmail {
		return nil, ErrInvitationForOtherEmail
	}
	return invitation, nil
}

// Accept implements OrganizationInvitationLinks.
func (s *OrganizationInvitationService) Accept(
	ctx context.Context, userID, token string,
) (*OrganizationInvitationJoin, error) {
	invitation, err := s.forInvitee(ctx, userID, token)
	if err != nil {
		return nil, err
	}
	// Read before accepting, so that nothing can fail afterwards.
	organization, err := s.deps.Organizations.GetByID(ctx, invitation.OrganizationID)
	if err != nil {
		return nil, fmt.Errorf("failed to load the invitation's organization: %w", err)
	}
	acceptance, err := acceptOrganizationInvitation(
		ctx, s.deps.Invitations, s.deps.Audit, s.deps.Logger, invitation, userID)
	if err != nil {
		return nil, err
	}
	return &OrganizationInvitationJoin{
		OrganizationID: organization.ID, OrganizationName: organization.Name, Teams: acceptance.Teams,
		LandingTeam: s.landingTeam(ctx, acceptance, organization.ID, userID),
	}, nil
}

// landingTeam is the first joined team, else the private workspace the person got
// by joining, else the default team they already had in the organization. A new
// account may not have one yet (#1925), so that creates it. The person has joined
// by now, so a failed lookup is only logged.
func (s *OrganizationInvitationService) landingTeam(
	ctx context.Context, acceptance *models.OrganizationInvitationAcceptance, organizationID, userID string,
) models.OrganizationInvitationTeam {
	if len(acceptance.Teams) > 0 {
		return acceptance.Teams[0]
	}
	if acceptance.Workspace != nil {
		return *acceptance.Workspace
	}
	team, err := s.memberDefaultTeam(ctx, organizationID, userID)
	if err != nil {
		s.deps.Logger.Error("Joined an organization, but the default team could not be read",
			"user_id", userID, "error", err)
		return models.OrganizationInvitationTeam{}
	}
	return models.OrganizationInvitationTeam{ID: team.ID, Name: team.Name}
}

func (s *OrganizationInvitationService) memberDefaultTeam(
	ctx context.Context, organizationID, userID string,
) (*models.Team, error) {
	membership, err := s.deps.Organizations.GetMember(ctx, organizationID, userID)
	if err != nil {
		return nil, err
	}
	if membership.DefaultTeamID == nil {
		return s.deps.Workspaces.EnsurePrivateWorkspace(ctx, organizationID, userID)
	}
	return s.deps.Teams.GetByID(ctx, *membership.DefaultTeamID)
}

// Reject implements OrganizationInvitationLinks.
func (s *OrganizationInvitationService) Reject(ctx context.Context, userID, token string) error {
	invitation, err := s.forInvitee(ctx, userID, token)
	if err != nil {
		return err
	}
	err = s.deps.Invitations.Reject(ctx, invitation.ID)
	if errors.Is(err, repositories.ErrOrganizationInvitationNotPending) {
		return ErrInvitationUnusable
	}
	if err != nil {
		return err
	}
	s.record(ctx, userID, invitation, models.AuditOpOrganizationInviteRejected, "")
	return nil
}
