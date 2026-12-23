package services

import (
	"context"
	"errors"
	"fmt"

	"github.com/vibexp/vibexp/internal/models"
	"github.com/vibexp/vibexp/internal/services/audit"
)

// invitationLink is a usable invitation of either kind, as registration needs
// it: to a team, or to an organization (#1741).
type invitationLink struct {
	id        string
	inviterID string
	email     string
	// organizationID is set for an organization invitation.
	organizationID string
	// teamID is the team the person joins first; accept sets it for an
	// organization invitation, and leaves it empty when no team was joined.
	teamID string
	// preview fills in what the invitation itself says.
	preview func(ctx context.Context) (*InvitationPreview, error)
	// accept joins the user and audits it with the user as the actor.
	accept func(ctx context.Context, userID string) error
}

// open finds the invitation behind token, or returns ErrInvitationUnusable.
func (s *InvitationRegistrationService) open(ctx context.Context, token string) (*invitationLink, error) {
	organization, err := usableOrganizationInvitation(ctx, s.deps.OrganizationInvitations, token)
	if err == nil {
		return s.organizationLink(organization), nil
	}
	if !errors.Is(err, ErrInvitationUnusable) {
		return nil, fmt.Errorf("failed to load the organization invitation: %w", err)
	}
	team, err := s.usable(ctx, token)
	if err != nil {
		return nil, err
	}
	return s.teamLink(team), nil
}

func (s *InvitationRegistrationService) teamLink(invitation *models.TeamInvitation) *invitationLink {
	return &invitationLink{
		id: invitation.ID, inviterID: invitation.InviterID, email: invitation.InviteeEmail, teamID: invitation.TeamID,
		preview: func(ctx context.Context) (*InvitationPreview, error) {
			team, err := s.deps.Teams.GetByID(ctx, invitation.TeamID)
			if err != nil {
				return nil, fmt.Errorf("failed to load the invitation's team: %w", err)
			}
			return &InvitationPreview{
				TeamName: team.Name, TeamNames: []string{team.Name}, Email: invitation.InviteeEmail,
				Role: string(invitation.Role), ExpiresAt: invitation.ExpiresAt,
			}, nil
		},
		accept: func(ctx context.Context, userID string) error {
			now := s.now()
			err := s.deps.Invitations.Accept(ctx, invitation.ID, &models.TeamMember{
				TeamID: invitation.TeamID, UserID: userID, Role: invitation.Role, CreatedAt: now, UpdatedAt: now,
			})
			if err == nil {
				audit.SafeRecord(ctx, s.deps.Audit, invitationEvent(userID, invitation, "", models.AuditOpTeamInviteAccepted))
			}
			return err
		},
	}
}

func (s *InvitationRegistrationService) organizationLink(invitation *models.OrganizationInvitation) *invitationLink {
	link := &invitationLink{
		id: invitation.ID, inviterID: invitation.InviterID, email: invitation.InviteeEmail,
		organizationID: invitation.OrganizationID,
		preview: func(ctx context.Context) (*InvitationPreview, error) {
			organization, err := s.deps.Organizations.GetByID(ctx, invitation.OrganizationID)
			if err != nil {
				return nil, fmt.Errorf("failed to load the invitation's organization: %w", err)
			}
			teams, _, err := assignedTeams(ctx, s.deps.Teams, invitation.OrganizationID, invitation.TeamAssignments)
			if err != nil {
				return nil, err
			}
			preview := &InvitationPreview{
				TeamName: organization.Name, OrganizationName: organization.Name, TeamNames: invitationTeamNames(teams),
				Email: invitation.InviteeEmail, Role: string(invitation.Role), ExpiresAt: invitation.ExpiresAt,
			}
			if len(teams) > 0 {
				preview.TeamName = teams[0].Name
			}
			return preview, nil
		},
	}
	link.accept = func(ctx context.Context, userID string) error {
		acceptance, err := acceptOrganizationInvitation(
			ctx, s.deps.OrganizationInvitations, s.deps.Audit, s.deps.Logger, invitation, userID)
		if err == nil && len(acceptance.Teams) > 0 {
			link.teamID = acceptance.Teams[0].ID
		}
		return err
	}
	return link
}
