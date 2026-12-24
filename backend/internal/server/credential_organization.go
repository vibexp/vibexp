package server

import (
	"context"
	"net/http"

	"github.com/vibexp/vibexp/internal/contextkeys"
	apierrors "github.com/vibexp/vibexp/internal/errors"
	"github.com/vibexp/vibexp/internal/models"
)

// An API key reaches one organization (#1768). TeamAccessResolver and the
// organization services enforce that; this file covers what they do not see.

// requireCookieSession refuses a caller who is not signed in with a browser. It
// guards what would let a credential reach further than it does itself. It runs
// after flexibleAuthMiddleware.
func requireCookieSession(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if authType, _ := r.Context().Value(contextkeys.AuthType).(string); authType != authTypeCookie {
			writeCookieSessionRequired(w, r)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func writeCookieSessionRequired(w http.ResponseWriter, r *http.Request) {
	apierrors.WriteJSONError(w, r, apierrors.NewAPIError(apierrors.CodeCookieSessionRequired,
		apierrors.GetErrorTitle(apierrors.CodeCookieSessionRequired),
		"Sign in to the web app to do this; an API key or token cannot", http.StatusForbidden))
}

// refusesInvitationAnswer answers a caller whose credential is bound to an
// organization and reports whether it did. Such a caller is in that organization
// already, so an invitation they could accept or decline leads to another one.
func refusesInvitationAnswer(w http.ResponseWriter, r *http.Request) bool {
	if _, bound := contextkeys.GetCredentialOrganization(r.Context()); !bound {
		return false
	}
	writeCookieSessionRequired(w, r)
	return true
}

// credentialAllowsTeam reports whether the request's credential may reach the
// organization of a team, whatever the caller is to that team.
func (s *Server) credentialAllowsTeam(ctx context.Context, teamID string) bool {
	if _, bound := contextkeys.GetCredentialOrganization(ctx); !bound {
		return true
	}
	team, err := s.container.TeamRepository().GetByID(ctx, teamID)
	return err == nil && contextkeys.CredentialAllowsOrganization(ctx, team.OrganizationID)
}

// withReachableDefaultTeam returns user without a default team that the
// request's credential cannot reach.
func (s *Server) withReachableDefaultTeam(ctx context.Context, user *models.User) *models.User {
	if user.DefaultTeamID == nil || s.credentialAllowsTeam(ctx, *user.DefaultTeamID) {
		return user
	}
	limited := *user
	limited.DefaultTeamID = nil
	return &limited
}
