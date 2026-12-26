package services

import (
	"context"
	"errors"
	"fmt"

	"github.com/vibexp/vibexp/internal/models"
)

// invitationLink is a usable organization invitation, as registration needs it.
type invitationLink struct {
	id             string
	inviterID      string
	email          string
	organizationID string
	// teamID is the team the person joins first. accept sets it, and leaves it
	// empty when no team was joined.
	teamID string
	// preview fills in what the invitation itself says.
	preview func(ctx context.Context) (*InvitationPreview, error)
	// accept joins the user and audits it with the user as the actor.
	accept func(ctx context.Context, userID string) error
}

// open finds the invitation behind token, or returns ErrInvitationUnusable.
func (s *InvitationRegistrationService) open(ctx context.Context, token string) (*invitationLink, error) {
	organization, err := usableOrganizationInvitation(ctx, s.deps.OrganizationInvitations, token)
	if errors.Is(err, ErrInvitationUnusable) {
		return nil, err
	}
	if err != nil {
		return nil, fmt.Errorf("failed to load the organization invitation: %w", err)
	}
	return s.organizationLink(organization), nil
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
		if err != nil {
			return err
		}
		switch {
		case len(acceptance.Teams) > 0:
			link.teamID = acceptance.Teams[0].ID
		case acceptance.Workspace != nil:
			link.teamID = acceptance.Workspace.ID
		}
		return nil
	}
	return link
}
