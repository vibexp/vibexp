package server

import (
	"context"
	"fmt"
	"net/http"
	"time"

	"github.com/vibexp/vibexp/internal/contextkeys"
	apierrors "github.com/vibexp/vibexp/internal/errors"
	"github.com/vibexp/vibexp/internal/models"
	"github.com/vibexp/vibexp/internal/services"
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

// refuseEmbeddedASToken refuses an access token of the embedded Authorization
// Server (#1892). Every connected MCP client holds one, and its access ends when
// the user disconnects the client. An API key it created would outlive that. A
// token of an external IdP is that provider's own sign-in and passes.
func (s *Server) refuseEmbeddedASToken(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		authType, _ := r.Context().Value(contextkeys.AuthType).(string)
		if authType == authTypeOAuth && apiIssuerIsEmbeddedAS(s.config, s.oauthAS) {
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

// refusesInvitationLink answers a caller whose credential is bound to an
// organization and reports whether it did. Such a caller is in that organization
// already, so an invitation they could open or answer leads to another one.
func refusesInvitationLink(w http.ResponseWriter, r *http.Request) bool {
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

// credentialOrganization returns the organization filter for queries that span a
// user's teams: the one the credential is bound to, or "" for an unbound one.
func credentialOrganization(ctx context.Context) (string, error) {
	organizationID, bound := contextkeys.GetCredentialOrganization(ctx)
	if bound && organizationID == "" {
		return "", services.ErrOrganizationNotFound
	}
	return organizationID, nil
}

// withDefaultTeam returns user with the default team they have in the organization
// the request is about: the one its credential is bound to, else the user's last
// one. It fills the deprecated default_team_id of the User schema.
func (s *Server) withDefaultTeam(ctx context.Context, user *models.User) *models.User {
	return userInOrganization(user, s.lastOrganization(ctx, user))
}

func userInOrganization(user *models.User, organization *models.UserOrganization) *models.User {
	filled := *user
	filled.DefaultTeamID = nil
	if organization != nil {
		filled.DefaultTeamID = organization.DefaultTeamID
	}
	return &filled
}

func (s *Server) lastOrganization(ctx context.Context, user *models.User) *models.UserOrganization {
	return models.LastOrganization(s.organizationsOfUser(ctx, user.ID), user.LastOrganizationID)
}

// authenticateToken is authenticateUser for a bearer token: it also binds the
// request to the token's organization (#1769). A token that names none belongs to
// the default organization, as grants from before tokens had one do. A token of
// someone who is no longer a member is revoked: access tokens are not looked up
// in the database, so deleting the grant does not end one already issued.
func (s *Server) authenticateToken(
	ctx context.Context, userID, organizationID string, issuedAt time.Time,
) (context.Context, error) {
	authenticated, err := s.authenticateUser(ctx, userID, authTypeOAuth, nil, nil, issuedAt)
	if err != nil {
		return nil, err
	}
	organizations, err := s.container.OrganizationService().ListForUser(ctx, userID)
	if err != nil {
		return nil, fmt.Errorf("failed to look up the organization of a token: %w", err)
	}
	for i := range organizations {
		if organizations[i].ID == organizationID || (organizationID == "" && organizations[i].IsDefault) {
			if organizations[i].Status == models.OrganizationStatusSuspended {
				return nil, services.ErrOrganizationSuspended
			}
			return contextkeys.WithCredentialOrganization(authenticated, organizations[i].ID), nil
		}
	}
	return nil, errTokenRevoked
}
