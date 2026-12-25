package server

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"log/slog"
	"net/http"
	"net/url"
	"time"

	"github.com/go-chi/chi/v5"

	apierrors "github.com/vibexp/vibexp/internal/errors"
	"github.com/vibexp/vibexp/internal/models"
	"github.com/vibexp/vibexp/internal/services"
)

// The invitee's side of organization invitations: listing them, and reading or
// answering one by the token of its emailed link (#1741).

const (
	invitationMsgDecodeTokenFailed    = "Failed to decode invitation token"
	invitationMsgInvalidTokenEncoding = "Invalid invitation token encoding"
)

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

// redactToken produces a short, irreversible fingerprint of an invitation token
// suitable for log correlation without exposing the credential.
//
// Format: "<sha256[:8]>" (16 hex chars). Empty inputs render as "(empty)" so we
// never emit a misleading partial token for absent values.
func redactToken(token string) string {
	if token == "" {
		return "(empty)"
	}
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:8])
}

// invitationTokenParam returns the percent-decoded {token} path parameter.
//
// chi routes on r.URL.RawPath whenever the request path contains percent-encoding,
// so chi.URLParam hands back the still-encoded segment. Invitation tokens are
// base64 and may carry '=' padding, which clients percent-encode to %3D; leaving
// it encoded makes the exact-match token lookup miss every time (#251).
//
// PathUnescape — not QueryUnescape — is the correct primitive for a path segment:
// it leaves '+' intact instead of decoding it to a space.
func invitationTokenParam(r *http.Request) (string, error) {
	return url.PathUnescape(chi.URLParam(r, "token"))
}

// invitationTokenDigest returns a redacted fingerprint of the request's token for
// logging, falling back to the raw parameter when it cannot be decoded so an
// undecodable token still correlates across log lines.
func invitationTokenDigest(r *http.Request) string {
	token, err := invitationTokenParam(r)
	if err != nil {
		token = chi.URLParam(r, "token")
	}
	return redactToken(token)
}

// invitationLog is the logger of a handler that works on the request's token.
// The token is the credential for the invitation, so only its digest is logged.
func (s *Server) invitationLog(r *http.Request, handler string) *slog.Logger {
	return s.logger.With("service", serverLogServiceName, "handler", handler,
		"user_id", r.Context().Value(contextKeyUserID), "token_digest", invitationTokenDigest(r))
}

// handleGetPendingInvitations lists the invitations the current user can answer.
// GET /api/v1/invitations/pending
func (s *Server) handleGetPendingInvitations(w http.ResponseWriter, r *http.Request) {
	userID := r.Context().Value(contextKeyUserID).(string)
	log := s.logger.With("service", serverLogServiceName, "handler", "handleGetPendingInvitations", "user_id", userID)

	user, err := s.container.UserRepository().GetByID(r.Context(), userID)
	if err != nil {
		log.Error("Failed to get user", "error", err)
		writeErrorResponse(w, nil, "internal_error", "Failed to get user information", http.StatusInternalServerError)
		return
	}
	invitations, err := s.container.OrganizationInvitationService().ListForInvitee(r.Context(), user)
	if err != nil {
		log.Error("Failed to get pending invitations", "error", err)
		writeErrorResponse(w, nil, "internal_error", "Failed to get pending invitations", http.StatusInternalServerError)
		return
	}

	responses := make([]models.InvitationResponse, 0, len(invitations))
	for i := range invitations {
		responses = append(responses, organizationInvitationResponse(&invitations[i]))
	}
	writeOK(w, models.PendingInvitationsListResponse{
		Invitations: responses, TotalCount: len(responses), Page: 1, PageSize: 20,
	}, s.logger)
}

// handleGetInvitationByToken returns the invitation behind an emailed link, so
// that its page can show it before the user answers. A link that cannot be used
// is not found, whatever the reason.
// GET /api/v1/invitations/{token}
func (s *Server) handleGetInvitationByToken(w http.ResponseWriter, r *http.Request) {
	if refusesInvitationLink(w, r) {
		return
	}
	log := s.invitationLog(r, "handleGetInvitationByToken")
	token, err := invitationTokenParam(r)
	if err != nil {
		log.Warn(invitationMsgDecodeTokenFailed, "error", err)
		apierrors.WriteJSONError(w, r, apierrors.NewBadRequestError(invitationMsgInvalidTokenEncoding))
		return
	}

	invitation, err := s.container.OrganizationInvitationService().View(r.Context(), token)
	switch {
	case errors.Is(err, services.ErrInvitationUnusable):
		apierrors.WriteJSONError(w, r, apierrors.NewResourceNotFoundError("invitation", "Invitation not found"))
	case err != nil:
		log.Error("Failed to load invitation by token", "error", err)
		apierrors.WriteJSONError(w, r, apierrors.NewInternalError("Failed to load invitation"))
	default:
		writeOK(w, models.InvitationDetailsResponse{Invitation: organizationInvitationResponse(invitation)}, s.logger)
	}
}

// handleAcceptInvitation joins the organization, and the teams the invitation
// assigns.
// POST /api/v1/invitations/{token}/accept
func (s *Server) handleAcceptInvitation(w http.ResponseWriter, r *http.Request) {
	if refusesInvitationLink(w, r) {
		return
	}
	userID := r.Context().Value(contextKeyUserID).(string)
	log := s.invitationLog(r, "handleAcceptInvitation")
	token, err := invitationTokenParam(r)
	if err != nil {
		log.Warn(invitationMsgDecodeTokenFailed, "error", err)
		writeErrorResponse(w, nil, "bad_request", invitationMsgInvalidTokenEncoding, http.StatusBadRequest)
		return
	}

	joined, err := s.container.OrganizationInvitationService().Accept(r.Context(), userID, token)
	switch {
	case errors.Is(err, services.ErrInvitationUnusable):
		writeErrorResponse(w, nil, "not_found", "Invalid invitation token", http.StatusNotFound)
	case errors.Is(err, services.ErrInvitationForOtherEmail):
		log.Warn("Account tried to accept an invitation for a different email")
		writeErrorResponse(
			w, nil, "forbidden", "This invitation was sent to a different email address", http.StatusForbidden)
	case err != nil:
		log.Error("Failed to accept invitation", "error", err)
		writeErrorResponse(w, nil, "internal_error", "Failed to accept invitation", http.StatusInternalServerError)
	case joined.LandingTeam.ID == "":
		log.Error("Accepted an invitation without a team to land on")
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
}

// handleRejectInvitation declines an invitation.
// POST /api/v1/invitations/{token}/reject
func (s *Server) handleRejectInvitation(w http.ResponseWriter, r *http.Request) {
	if refusesInvitationLink(w, r) {
		return
	}
	userID := r.Context().Value(contextKeyUserID).(string)
	log := s.invitationLog(r, "handleRejectInvitation")
	token, err := invitationTokenParam(r)
	if err != nil {
		log.Warn(invitationMsgDecodeTokenFailed, "error", err)
		writeErrorResponse(w, nil, "bad_request", invitationMsgInvalidTokenEncoding, http.StatusBadRequest)
		return
	}

	err = s.container.OrganizationInvitationService().Reject(r.Context(), userID, token)
	switch {
	case errors.Is(err, services.ErrInvitationUnusable):
		writeErrorResponse(w, nil, "not_found", "Invalid invitation token", http.StatusNotFound)
	case errors.Is(err, services.ErrInvitationForOtherEmail):
		log.Warn("Account tried to reject an invitation for a different email")
		writeErrorResponse(
			w, nil, "forbidden", "You are not authorized to reject this invitation", http.StatusForbidden)
	case err != nil:
		log.Error("Failed to reject invitation", "error", err)
		writeErrorResponse(w, nil, "internal_error", "Failed to reject invitation", http.StatusInternalServerError)
	default:
		writeNoContent(w)
	}
}
