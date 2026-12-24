package oauthserver

import (
	"time"

	"github.com/ory/fosite"
	"github.com/ory/fosite/handler/oauth2"
	"github.com/ory/fosite/token/jwt"

	"github.com/vibexp/vibexp/internal/auth/authkit"
)

// newEmptySession returns an empty JWT session for fosite to hydrate from storage
// (used at the token endpoint).
func newEmptySession() *oauth2.JWTSession {
	return &oauth2.JWTSession{
		JWTClaims: &jwt.JWTClaims{},
		JWTHeader: &jwt.Headers{},
		ExpiresAt: map[fosite.TokenType]time.Time{},
	}
}

// newIssuingSession builds the session for a freshly-authorized user. The access
// token's `sub` comes from JWTClaims.Subject; its `aud` and `scope` are taken by
// fosite from the request's granted audience/scopes, and `iss` from the
// configured AccessTokenIssuer. organizationID becomes a claim of its own.
func newIssuingSession(userID, organizationID string) *oauth2.JWTSession {
	session := &oauth2.JWTSession{
		JWTClaims: &jwt.JWTClaims{Subject: userID},
		JWTHeader: &jwt.Headers{},
		Subject:   userID,
		ExpiresAt: map[fosite.TokenType]time.Time{},
	}
	setSessionOrganization(session, organizationID)
	return session
}

// setSessionOrganization binds every access token issued from session to
// organizationID.
func setSessionOrganization(session *oauth2.JWTSession, organizationID string) {
	if session.JWTClaims == nil {
		session.JWTClaims = &jwt.JWTClaims{}
	}
	session.JWTClaims.Add(authkit.OrganizationClaim, organizationID)
}

// sessionOrganization returns the organization session is bound to, or "".
func sessionOrganization(session fosite.Session) string {
	jwtSession, ok := session.(*oauth2.JWTSession)
	if !ok || jwtSession.JWTClaims == nil {
		return ""
	}
	organizationID, _ := jwtSession.JWTClaims.Get(authkit.OrganizationClaim).(string)
	return organizationID
}
