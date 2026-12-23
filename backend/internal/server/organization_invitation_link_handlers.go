package server

import (
	"errors"
	"net/http"
	"time"

	"github.com/vibexp/vibexp/internal/models"
	"github.com/vibexp/vibexp/internal/services"
)

// Organization invitations on the token endpoints they share with team
// invitations (#1741): both kinds are reached through the same link.

func invitationTeams(teams []models.OrganizationInvitationTeam) []models.InvitationTeam {
	result := make([]models.InvitationTeam, 0, len(teams))
	for _, team := range teams {
		result = append(result, models.InvitationTeam(team))
	}
	return result
}

// organizationInvitationResponse also fills the team fields, which clients that
// only know team invitations show.
func organizationInvitationResponse(details *services.OrganizationInvitationDetails) models.InvitationResponse {
	inv := details.Invitation
	response := models.InvitationResponse{
		ID: inv.ID, Token: inv.Token, TeamName: details.OrganizationName,
		InviteeEmail: inv.InviteeEmail, Role: string(inv.Role), Status: string(inv.Status),
		ExpiresAt: inv.ExpiresAt.Format(time.RFC3339), CreatedAt: inv.CreatedAt.Format(time.RFC3339),
		InvitedBy: details.InvitedBy, OrganizationID: inv.OrganizationID, OrganizationName: details.OrganizationName,
		Teams: invitationTeams(details.Teams),
	}
	if len(details.Teams) > 0 {
		response.TeamID, response.TeamName = details.Teams[0].ID, details.Teams[0].Name
	}
	return response
}

// acceptOrganizationInvitation answers the request when token is a usable
// organization invitation and reports whether it did.
func (s *Server) acceptOrganizationInvitation(w http.ResponseWriter, r *http.Request, userID, token string) bool {
	joined, err := s.container.OrganizationInvitationService().Accept(r.Context(), userID, token)
	if errors.Is(err, services.ErrInvitationUnusable) {
		return false
	}
	log := s.logger.With("service", serverLogServiceName, "handler", "handleAcceptInvitation",
		"user_id", userID, "token_digest", redactToken(token))
	switch {
	case errors.Is(err, services.ErrInvitationForOtherEmail):
		log.Warn("Account tried to accept an invitation for a different email")
		writeErrorResponse(
			w, nil, "forbidden", "This invitation was sent to a different email address", http.StatusForbidden)
	case err != nil:
		log.Error("Failed to accept organization invitation", "error", err)
		writeErrorResponse(w, nil, "internal_error", "Failed to accept invitation", http.StatusInternalServerError)
	case joined.LandingTeam.ID == "":
		log.Error("Accepted an organization invitation without a team to land on")
		writeErrorResponse(w, nil, "internal_error", "Invitation accepted but failed to fetch team details",
			http.StatusInternalServerError)
	default:
		writeOK(w, models.AcceptInvitationResponse{
			TeamID: joined.LandingTeam.ID, TeamName: joined.LandingTeam.Name,
			Message:        "Successfully joined " + joined.OrganizationName,
			OrganizationID: joined.OrganizationID, OrganizationName: joined.OrganizationName,
			Teams: invitationTeams(joined.Teams),
		}, s.logger)
	}
	return true
}

// rejectOrganizationInvitation is acceptOrganizationInvitation for declining.
func (s *Server) rejectOrganizationInvitation(w http.ResponseWriter, r *http.Request, userID, token string) bool {
	err := s.container.OrganizationInvitationService().Reject(r.Context(), userID, token)
	if errors.Is(err, services.ErrInvitationUnusable) {
		return false
	}
	log := s.logger.With("service", serverLogServiceName, "handler", "handleRejectInvitation",
		"user_id", userID, "token_digest", redactToken(token))
	switch {
	case errors.Is(err, services.ErrInvitationForOtherEmail):
		log.Warn("Account tried to reject an invitation for a different email")
		writeErrorResponse(
			w, nil, "forbidden", "You are not authorized to reject this invitation", http.StatusForbidden)
	case err != nil:
		log.Error("Failed to reject organization invitation", "error", err)
		writeErrorResponse(w, nil, "internal_error", "Failed to reject invitation", http.StatusInternalServerError)
	default:
		writeNoContent(w)
	}
	return true
}
