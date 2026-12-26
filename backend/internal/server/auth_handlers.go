package server

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	stderrors "errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"golang.org/x/oauth2"

	"github.com/vibexp/vibexp/internal/auth/idp"
	sesslib "github.com/vibexp/vibexp/internal/auth/session"
	"github.com/vibexp/vibexp/internal/errors"
	"github.com/vibexp/vibexp/internal/models"
	"github.com/vibexp/vibexp/internal/services"
	"github.com/vibexp/vibexp/internal/services/activities"
	"github.com/vibexp/vibexp/internal/services/audit"
)

const (
	// serverLogServiceName is the service log-field value for the auth handlers.

	// stateCookieName is the short-lived HMAC-signed cookie used to carry
	// the CSRF state value between the login redirect and the callback.
	stateCookieName = "vx_state"

	// msgIdentityProvidersUnavailable is the 503 message when the enabled
	// identity providers could not be read.
	msgIdentityProvidersUnavailable = "Sign-in providers are temporarily unavailable"

	// logIdentityProvidersResolveFailed is the operator-facing log message for
	// a provider-resolver failure, shared by every handler that resolves them.
	logIdentityProvidersResolveFailed = "Failed to resolve identity providers"

	// callbackErrorProviderUnavailable is the SPA callback error code for a
	// provider disabled (or removed) between login and callback.
	callbackErrorProviderUnavailable = "provider_unavailable"

	// callbackErrorEmailNotVerified is the SPA callback error code for a
	// sign-in that matched an existing account by an email the provider did
	// not verify (#1430). Mirrored by EMAIL_NOT_VERIFIED_CODE in the frontend.
	callbackErrorEmailNotVerified = "email_not_verified"

	// callbackErrorExistingSignInRequired is the SPA callback error code for a
	// sign-in that matched, by email, a never-verified account that already has
	// a sign-in method of its own (#1430). Mirrored by
	// EXISTING_SIGN_IN_REQUIRED_CODE in the frontend.
	callbackErrorExistingSignInRequired = "existing_sign_in_required"

	// callbackErrorIdentityDisconnected is the SPA callback error code for a
	// sign-in through a provider account the owner disconnected from the
	// account it would link to (#1460). Mirrored by IDENTITY_DISCONNECTED_CODE
	// in the frontend.
	callbackErrorIdentityDisconnected = "identity_disconnected"

	// callbackErrorRegistrationClosed is the SPA callback error code for a
	// sign-in that would have created an account while the registration mode
	// is invite_only and the person was not invited (#1434), or, in any mode,
	// with an unverified claim to a root instance admin's address (#1467).
	// Mirrored by REGISTRATION_CLOSED_CODE in the frontend.
	callbackErrorRegistrationClosed = "registration_closed"

	// callbackFailureIDPAuthFailed is the audit/metric reason of a callback
	// the identity provider exchange failed for.
	callbackFailureIDPAuthFailed = "idp_auth_failed"

	// callbackFailureNonceMismatch is the audit/metric reason of a callback
	// whose ID token carried a missing or different nonce than the one sent
	// in the authorization request (#1641).
	callbackFailureNonceMismatch = "nonce_mismatch"

	// callbackErrorProviderAccessDenied is the SPA callback error code for a
	// sign-in the identity provider itself refused with error=access_denied
	// (RFC 6749 section 4.1.2.1), typically an organisation SSO account not
	// assigned to the application (#1642). Mirrored by
	// PROVIDER_ACCESS_DENIED_CODE in the frontend.
	callbackErrorProviderAccessDenied = "provider_access_denied"

	// callbackErrorProviderSignInFailed is the SPA callback error code for any
	// other error the identity provider redirected back with (#1642). Mirrored
	// by PROVIDER_SIGN_IN_FAILED_CODE in the frontend.
	callbackErrorProviderSignInFailed = "provider_sign_in_failed"

	// providerErrorAccessDenied is the RFC 6749 error code a provider sends
	// when the resource owner or the authorization server denied the request.
	providerErrorAccessDenied = "access_denied"

	// providerErrorMaxLen and providerErrorDescriptionMaxLen cap the provider's
	// error and error_description before they reach a log line or the audit log.
	providerErrorMaxLen            = 64
	providerErrorDescriptionMaxLen = 256

	// stateCookieMaxAge is 10 minutes — enough for a human to complete the
	// identity-provider login flow and be redirected back to the callback.
	stateCookieMaxAge = 10 * 60 // 10 minutes in seconds
)

// LoginResponse is the JSON body returned by GET /api/v1/auth/login.
type LoginResponse struct {
	URL string `json:"url"`
}

// LogoutResponse is the JSON body returned by POST /api/v1/auth/logout.
type LogoutResponse struct {
	Message string `json:"message"`
}

// handleLogin selects the requested identity provider, generates a CSRF
// state, stores the (state, provider) pair in a signed cookie, and returns
// the provider's authorization URL.
//
// GET /api/v1/auth/login[?provider=<slug>]
func (s *Server) handleLogin(w http.ResponseWriter, r *http.Request) {
	s.logger.With(
		"service", serverLogServiceName,
		"handler", "handleLogin",
		"user_agent", r.Header.Get("User-Agent"),
		"remote_ip", clientIP(r),
	).Info("Login request received")

	requested := r.URL.Query().Get("provider")
	provider, apiErr := s.resolveLoginProvider(r, requested)
	if apiErr != nil {
		s.logger.With(
			"service", serverLogServiceName,
			"handler", "handleLogin",
			"requested_provider", requested,
		).Warn("Login provider rejected")
		errors.WriteJSONError(w, r, apiErr)
		return
	}

	state, flow, err := newLoginFlow()
	if err != nil {
		s.logger.With(
			"service", serverLogServiceName,
			"handler", "handleLogin",
			"error", fmt.Sprintf("%+v", err),
		).
			Error("Failed to generate state")
		apiErr := errors.NewInternalError("Failed to generate authentication state")
		errors.WriteJSONError(w, r, apiErr)
		return
	}

	authURL, urlErr := s.loginURL(r, state, provider, flow)
	if urlErr != nil {
		errors.WriteJSONError(w, r, urlErr)
		return
	}

	// Sign (state, provider, verifier, nonce) into a tamper-evident cookie
	// value. Binding the provider stops a caller from completing the callback
	// under a different provider than it started with; the PKCE verifier and
	// nonce ride along so the callback can prove the code and ID token belong
	// to this browser's flow.
	s.writeStateCookie(w, s.signState(state, provider, flow))

	s.logger.With(
		"service", serverLogServiceName,
		"handler", "handleLogin",
		"state", state,
		"provider", provider,
	).Info("Generated login URL")

	writeOK(w, LoginResponse{URL: authURL}, s.logger)
}

// loginURL returns the authorization URL of provider for state, or the APIError
// to answer with: 503 when the providers cannot be read or the provider is
// (no longer) enabled.
func (s *Server) loginURL(
	r *http.Request, state, provider string, flow idp.FlowParams,
) (string, *errors.APIError) {
	authURL, err := s.container.AuthService().GetLoginURL(r.Context(), state, provider, flow)
	if err != nil {
		s.logAuthError("handleLogin", logIdentityProvidersResolveFailed, err)
		return "", errors.NewServiceUnavailableError(msgIdentityProvidersUnavailable)
	}
	if authURL == "" {
		s.logger.With(
			"service", serverLogServiceName,
			"handler", "handleLogin",
			"provider", provider,
		).
			Warn("Identity provider not configured; login unavailable")
		return "", errors.NewServiceUnavailableError(
			"Authentication provider not configured. Use /auth/dev/login in local development.",
		)
	}
	return authURL, nil
}

// setStateCookie is the single writer for the CSRF state cookie. Both the set
// and the expiry path go through it so their attributes cannot drift: a browser
// only replaces a cookie whose name, path and flags all match, so a divergence
// would silently turn the clear into a no-op.
func (s *Server) setStateCookie(w http.ResponseWriter, value string, maxAge int) {
	// #nosec G124 -- HttpOnly and SameSite are set below; Secure is derived from
	// IsDevelopment() so it is true everywhere except local HTTP development.
	// G124 only accepts a literal `Secure: true` and cannot see through the
	// expression. Asserted in TestWriteStateCookie_Attributes and
	// TestClearStateCookie_Attributes.
	http.SetCookie(w, &http.Cookie{
		Name:     stateCookieName,
		Value:    value,
		Path:     "/",
		MaxAge:   maxAge,
		HttpOnly: true,
		Secure:   !s.container.EnvironmentService().IsDevelopment(),
		SameSite: http.SameSiteLaxMode,
	})
}

// writeStateCookie sets the short-lived, signed CSRF state cookie.
func (s *Server) writeStateCookie(w http.ResponseWriter, value string) {
	s.setStateCookie(w, value, stateCookieMaxAge)
}

// clearStateCookie expires the CSRF state cookie.
func (s *Server) clearStateCookie(w http.ResponseWriter) {
	s.setStateCookie(w, "", -1)
}

// resolveLoginProvider validates the requested provider against the enabled
// set and returns the provider to use, or an APIError to return to the client.
//
//   - No providers enabled  → 503 (web login unavailable).
//   - Empty request, exactly one enabled provider → that provider.
//   - Empty request, multiple enabled providers → 400 (must choose; no
//     silent default).
//   - Unknown/disabled provider → 400 (rejected, not silently defaulted).
//   - The providers could not be read → 503.
func (s *Server) resolveLoginProvider(r *http.Request, requested string) (string, *errors.APIError) {
	enabled, err := s.container.AuthService().EnabledProviders(r.Context())
	if err != nil {
		s.logAuthError("handleLogin", logIdentityProvidersResolveFailed, err)
		return "", errors.NewServiceUnavailableError(msgIdentityProvidersUnavailable)
	}
	if len(enabled) == 0 {
		return "", errors.NewServiceUnavailableError(
			"Authentication provider not configured. Use /auth/dev/login in local development.",
		)
	}
	if requested == "" {
		if len(enabled) == 1 {
			return enabled[0].Slug, nil
		}
		return "", errors.NewBadRequestError("provider query parameter is required")
	}
	for _, p := range enabled {
		if p.Slug == requested {
			return requested, nil
		}
	}
	return "", errors.NewBadRequestError(fmt.Sprintf("unknown or disabled provider %q", requested))
}

// handleCallback validates the CSRF state cookie, recovers the provider bound
// to it, exchanges the authorization code via that provider, looks up or
// creates the user, writes the session cookie, and redirects the browser to
// the frontend home page. When the provider redirects back with error instead
// (RFC 6749 section 4.1.2.1), the state is still validated and cleared, no code
// is exchanged, and the browser is sent to the SPA with a provider_* code (see
// handleProviderError).
//
// GET /api/v1/auth/callback
func (s *Server) handleCallback(w http.ResponseWriter, r *http.Request) {
	s.logAuthRequest("handleCallback", "OAuth callback", r)

	query := r.URL.Query()
	code := query.Get("code")
	stateParam := query.Get("state")
	// A provider that refuses the sign-in redirects back with error instead of
	// code (RFC 6749 section 4.1.2.1). It wins when both are present.
	providerErr := query.Get("error")

	if code == "" && providerErr == "" {
		s.logAuthError("handleCallback", "Authorization code is required", nil)
		apiErr := errors.NewBadRequestError("Authorization code is required")
		errors.WriteJSONError(w, r, apiErr)
		return
	}

	// Validate CSRF state cookie and recover the provider and flow bound to it.
	bound, err := s.validateStateCookie(r, stateParam)
	if err != nil {
		s.logAuthError("handleCallback", "State validation failed", err)
		apiErr := errors.NewAuthInvalidError("Invalid or expired state parameter")
		errors.WriteJSONError(w, r, apiErr)
		return
	}

	// Clear state cookie
	s.clearStateCookie(w)

	provider := bound.provider
	if providerErr != "" {
		s.handleProviderError(w, r, provider, providerErr, query.Get("error_description"))
		return
	}

	user, idpTokens, isNewUser, err := s.container.AuthService().HandleCallback(r.Context(), code, provider, bound.flow)
	if err != nil {
		s.handleCallbackFailure(w, r, stateParam, provider, err)
		return
	}

	s.handleCallbackSuccess(w, r, user, idpTokens, stateParam, provider, isNewUser)
}

func (s *Server) handleCallbackFailure(w http.ResponseWriter, r *http.Request, state, provider string, err error) {
	// A deliberate access-allowlist denial is a policy outcome, not an IdP
	// failure. The browser was redirected here by the provider, so JSON is
	// user-hostile: redirect to the SPA with a stable error code it can render.
	// The service already logged the denial at INFO with the email + provider.
	if stderrors.Is(err, services.ErrAccessRestricted) {
		s.redirectCallbackError(w, r, provider, "access_restricted")
		return
	}
	// The sign-in matched an existing account by email, but the provider did
	// not verify that email, so it was not linked (#1430). Also a policy
	// outcome the SPA explains; the service logged it with the account.
	if stderrors.Is(err, services.ErrEmailNotVerified) {
		s.redirectCallbackError(w, r, provider, callbackErrorEmailNotVerified)
		return
	}
	// Same family: the matching account was never verified and already has a
	// sign-in method, so it must be signed in to that way first.
	if stderrors.Is(err, services.ErrExistingSignInRequired) {
		s.redirectCallbackError(w, r, provider, callbackErrorExistingSignInRequired)
		return
	}
	// The provider account was disconnected by the account's owner (#1460).
	if stderrors.Is(err, services.ErrIdentityDisconnected) {
		s.redirectCallbackError(w, r, provider, callbackErrorIdentityDisconnected)
		return
	}
	// The sign-in would have created an account the registration gate refuses:
	// not invited on an invite_only instance (#1434), or an unverified claim to
	// a root admin's address (#1467). The service logged the reason.
	if stderrors.Is(err, services.ErrRegistrationClosed) {
		s.redirectCallbackError(w, r, provider, callbackErrorRegistrationClosed)
		return
	}
	// The provider the flow started with was disabled or removed before the
	// callback: also a clean redirect, never a JSON 500.
	if stderrors.Is(err, services.ErrIdentityProviderUnavailable) {
		s.logAuthError("handleCallback", "Identity provider no longer enabled", err)
		s.redirectCallbackError(w, r, provider, callbackErrorProviderUnavailable)
		return
	}
	if stderrors.Is(err, services.ErrIdentityProvidersUnresolvable) {
		s.logAuthError("handleCallback", logIdentityProvidersResolveFailed, err)
		errors.WriteJSONError(w, r, errors.NewServiceUnavailableError(msgIdentityProvidersUnavailable))
		return
	}

	s.logger.With(
		"service", serverLogServiceName,
		"handler", "handleCallback",
		"error", fmt.Sprintf("%+v", err),
		"state", state,
	).Error("Failed to handle OAuth callback")

	// An ID token not bound to this flow's nonce (replayed or injected) gets
	// the same response as any other IdP failure, but its own audit reason.
	reason := callbackFailureIDPAuthFailed
	if stderrors.Is(err, idp.ErrNonceMismatch) {
		reason = callbackFailureNonceMismatch
	}
	if s.metrics != nil {
		s.metrics.RecordUserLoginFailed(r.Context(), reason)
	}
	s.auditLoginFailed(r.Context(), auditLoginFailure{
		method: auditAuthMethodOIDC, provider: provider, reason: reason,
	})

	apiErr := errors.NewIDPAuthError("Identity provider authentication failed")
	errors.WriteJSONError(w, r, apiErr)
}

// redirectCallbackError records a failed login under code and sends the browser
// to the SPA's callback page with ?error=<code>.
func (s *Server) redirectCallbackError(w http.ResponseWriter, r *http.Request, provider, code string) {
	s.redirectCallbackFailure(w, r, auditLoginFailure{method: auditAuthMethodOIDC, provider: provider, reason: code})
}

// redirectCallbackFailure records the failed login f under its reason and
// sends the browser to the SPA's callback page with ?error=<reason>. The
// reason is always one of the callbackError* constants, never provider text.
func (s *Server) redirectCallbackFailure(w http.ResponseWriter, r *http.Request, f auditLoginFailure) {
	if s.metrics != nil {
		s.metrics.RecordUserLoginFailed(r.Context(), f.reason)
	}
	s.auditLoginFailed(r.Context(), f)
	http.Redirect(w, r, s.config.Frontend.BaseURL+"/auth/callback?error="+f.reason, http.StatusFound)
}

// handleProviderError answers a callback on which the identity provider
// refused the sign-in (#1642): access_denied gets its own SPA code, any other
// provider error the generic one. The provider's error and description are
// sanitised before they reach the log and the audit event, and never reach the
// redirect URL or the metric label.
func (s *Server) handleProviderError(
	w http.ResponseWriter, r *http.Request, provider, providerErr, description string,
) {
	failure := auditLoginFailure{
		method:                   auditAuthMethodOIDC,
		provider:                 provider,
		reason:                   callbackErrorProviderSignInFailed,
		providerError:            sanitizeProviderError(providerErr, providerErrorMaxLen),
		providerErrorDescription: sanitizeProviderError(description, providerErrorDescriptionMaxLen),
	}
	logger := s.logger.With(
		"service", serverLogServiceName,
		"handler", "handleCallback",
		"provider", provider,
		"provider_error", failure.providerError,
		"provider_error_description", failure.providerErrorDescription,
	)
	if providerErr == providerErrorAccessDenied {
		failure.reason = callbackErrorProviderAccessDenied
		logger.Info("Identity provider denied the sign-in")
	} else {
		logger.Warn("Identity provider returned an error to the callback")
	}
	s.redirectCallbackFailure(w, r, failure)
}

// sanitizeProviderError keeps only the characters RFC 6749 allows in an error
// or error_description (%x20-21 / %x23-5B / %x5D-7E: printable ASCII without
// '"' and '\'), trims surrounding spaces and caps the result at maxLen bytes.
// Every kept character is one byte, so the cap never splits a rune.
func sanitizeProviderError(value string, maxLen int) string {
	value = strings.TrimSpace(value)
	var b strings.Builder
	for i := 0; i < len(value) && b.Len() < maxLen; i++ {
		c := value[i]
		if c >= 0x20 && c <= 0x7E && c != '"' && c != '\\' {
			b.WriteByte(c)
		}
	}
	return strings.TrimSpace(b.String())
}

func (s *Server) handleCallbackSuccess(
	w http.ResponseWriter,
	r *http.Request,
	user *models.User,
	tokens *idp.Tokens,
	state, provider string,
	isNewUser bool,
) {
	if s.rejectSuspendedSignIn(w, r, user, provider) {
		return
	}

	s.logger.With(
		"service", serverLogServiceName,
		"handler", "handleCallback",
		"user_id", user.ID,
		"email", user.Email,
		"provider", provider,
		"is_new_user", isNewUser,
	).Info("OAuth authentication successful")

	if s.metrics != nil {
		if isNewUser {
			s.metrics.RecordUserCreated(r.Context())
		}
		s.metrics.RecordUserLoginSuccessful(r.Context())
	}

	// Store the session and write the cookie that names it
	if s.sessionManager != nil {
		cookie, err := s.newSessionCookie(r.Context(), newProviderSession(user, tokens, provider))
		if err != nil {
			s.logger.With("error", err).Error("Failed to create provider session")
			apiErr := errors.NewInternalError(createSessionFailedDetail)
			errors.WriteJSONError(w, r, apiErr)
			return
		}
		http.SetCookie(w, cookie)
	}

	// A root admin signing in through a provider proves sign-in works: it ends
	// first-run setup (#1236). Dev login never reaches this path.
	s.consumeSetupOnRootLogin(r.Context(), user)
	s.assignRootAdminOwner(r.Context(), user)

	ar := NewActivityRecorder(s.container.ActivityService())
	sessionID := state
	metadata := map[string]interface{}{
		"provider": provider,
		"email":    user.Email,
	}
	ar.RecordAuthActivity(r.Context(), user.ID, activities.ActivityTypeAuthLogin, &sessionID, metadata, r)
	s.auditLoginSucceeded(r.Context(), user, auditLogin{
		method: auditAuthMethodOIDC, provider: provider, newUser: isNewUser,
	})

	// Redirect to frontend home after successful authentication
	http.Redirect(w, r, s.config.Frontend.BaseURL+"/", http.StatusFound)
}

// createSessionFailedDetail is the client-facing message when a sign-in
// cannot store its session.
const createSessionFailedDetail = "Failed to create session"

// newProviderSession builds the session of a user who just signed in through
// the identity provider with slug provider.
//
// A provider that issues no refresh token (GitHub never does) cannot keep the
// session alive, and its access-token expiry says nothing about the session:
// GitHub reports none at all, which reads as already expired. Such a session
// gets the sliding lifetime instead of the token's expiry.
func newProviderSession(user *models.User, tokens *idp.Tokens, provider string) *sesslib.Session {
	idpSubject := ""
	if user.IDPSubject != nil {
		idpSubject = *user.IDPSubject
	}
	now := time.Now()
	sess := &sesslib.Session{
		AccessToken:     tokens.AccessToken,
		RefreshToken:    tokens.RefreshToken,
		ExpiresAt:       tokens.ExpiresAt,
		IDPSubject:      idpSubject,
		UserID:          user.ID,
		Provider:        provider,
		AuthMethod:      sesslib.AuthMethodOAuth,
		AuthenticatedAt: now,
		Epoch:           user.SessionEpoch,
	}
	sess.StartSliding(now)
	return sess
}

// rejectSuspendedSignIn stops a suspended account from receiving a fresh
// session (#454), reporting true when the request was handled.
//
// The per-request check in authenticateUser would refuse every later call
// anyway, but stopping at the callback means no cookie is ever minted and the
// user sees a clear reason instead of an app that signs in and then fails
// everything. models.User already carries status, so this costs no extra query.
// Mirrors the access-allowlist denial in handleCallbackFailure: a browser
// redirect with a stable error code, not JSON.
func (s *Server) rejectSuspendedSignIn(
	w http.ResponseWriter, r *http.Request, user *models.User, provider string,
) bool {
	if !user.IsSuspended() {
		return false
	}

	s.logger.With(
		"service", serverLogServiceName,
		"handler", "handleCallback",
		"user_id", user.ID,
		"provider", provider,
	).Info("Rejected sign-in for suspended account")
	if s.metrics != nil {
		s.metrics.RecordUserLoginFailed(r.Context(), "account_suspended")
	}
	s.auditLoginFailed(r.Context(), auditLoginFailure{
		method: auditAuthMethodOIDC, provider: provider, reason: "account_suspended", email: user.Email, userID: user.ID,
	})
	http.Redirect(w, r, s.config.Frontend.BaseURL+"/auth/callback?error=account_suspended", http.StatusFound)
	return true
}

// handleLogout ends the cookie's session, deleting its server-side row so no
// copy of the cookie authenticates again (#1646), revokes the session's
// identity-provider refresh token at the issuer, best effort (#1649), clears
// the session cookie and returns a JSON confirmation.
//
// The refresh token revoked is the one the row held when it was deleted (a
// refresh may have rotated it since the row was read), and it is revoked only
// after the row is gone: an issuer that is slow or failing can delay sign-out
// by at most providerRevocationTimeout, and can never leave the session alive.
//
// POST /api/v1/auth/logout
func (s *Server) handleLogout(w http.ResponseWriter, r *http.Request) {
	s.logger.With(
		"service", serverLogServiceName,
		"handler", "handleLogout",
	).Info("Logout request received")

	if s.sessionManager != nil {
		if sess, err := s.sessionManager.Read(r); err == nil {
			s.recordLogout(r, sess, s.sessionStillStored(r.Context(), sess))
			s.revokeProviderTokens(r.Context(), s.removeSession(r.Context(), sess))
		}
		s.sessionManager.Clear(w)
	}
	// If sessionManager is nil there is no encrypted cookie that could
	// have been issued (Server.New returns early on Manager construction
	// failure in production paths), so there is nothing to clear here.

	writeOK(w, LogoutResponse{Message: "logged out"}, s.logger)
}

// recordLogout records the auth_logout activity for the session being ended
// (#1428). The logout route is public, so the user is taken from the cookie
// itself, and only a cookie that would still authenticate counts: its row
// exists (stored; #1646, a legacy cookie has none), the account may sign in, the
// cookie's epoch is the user's current one, and a session with no refresh token
// has not expired. Anything else signs nobody out and records
// nothing. That keeps a revoked or expired copy of a cookie from writing
// activity rows in its user's name, however often it is replayed.
//
// An expired session that has a refresh token is recorded: whether it would
// still authenticate depends on a provider round trip that logout does not make.
func (s *Server) recordLogout(r *http.Request, sess *sesslib.Session, stored bool) {
	if sess.UserID == "" || !stored {
		return
	}
	if sess.IsSliding() && sess.IsExpired() {
		return
	}
	user, err := s.rejectIfSuspended(r.Context(), sess.UserID)
	if err != nil || sess.Epoch != user.SessionEpoch {
		return
	}
	metadata := map[string]interface{}{}
	if sess.AuthMethod != "" {
		metadata["auth_method"] = sess.AuthMethod
	}
	if sess.Provider != "" {
		metadata["provider"] = sess.Provider
	}
	NewActivityRecorder(s.container.ActivityService()).
		RecordAuthActivity(r.Context(), sess.UserID, activities.ActivityTypeAuthLogout, nil, metadata, r)
	s.auditLogout(r.Context(), user, sess)
}

// auditLogout records the sign-out with the same metadata keys a sign-in
// uses. It builds its own map: the activity recorder adds the request's HTTP
// method and path to the one it is given.
func (s *Server) auditLogout(ctx context.Context, user *models.User, sess *sesslib.Session) {
	metadata := map[string]any{auditMetaMethod: sess.AuthMethod}
	if sess.Provider != "" {
		metadata[auditMetaProvider] = sess.Provider
	}
	s.recordAudit(ctx, audit.Event{Operation: models.AuditOpAuthLogout, Actor: auditUserActor(user), Metadata: metadata})
}

// revokeOtherSessions ends every cookie session of userID except the one this
// request was authenticated by (#1428). It bumps the user's session epoch,
// which the authentication chokepoint checks on every cookie request, and then
// re-issues the caller's cookie under the new epoch when the caller is that
// same user signed in by cookie. Otherwise (an administrator acting on someone
// else, an API key) every cookie session of the user ends. API keys and
// MCP/OAuth tokens are not affected.
//
// The cookie is re-issued from the session the middleware authenticated, not
// from the request's cookie. The two differ when the middleware refreshed the
// provider tokens on this very request: the request cookie then holds a spent
// refresh token, and writing it back would sign the caller out on their next
// refresh. It also means a request authenticated by an API key never revives
// a cookie it happens to carry.
//
// The epoch is bumped before the cookie is written. If the write then fails the
// caller is signed out along with everyone else, which is the safe direction:
// the other order could leave a revoked session alive.
//
// After the bump the ended sessions' rows are deleted and their
// identity-provider refresh tokens revoked, best effort (#1649): the epoch bump
// is what the caller is promised, so a failure there is logged, not returned.
func (s *Server) revokeOtherSessions(w http.ResponseWriter, r *http.Request, userID string) error {
	epoch, err := s.container.AuthService().RevokeUserSessions(r.Context(), userID)
	if err != nil {
		return err
	}
	sess := authenticatedSession(r.Context())
	own := sess != nil && sess.UserID == userID
	keepSID := ""
	if own {
		keepSID = sess.ID
	}
	s.deleteOtherSessions(r.Context(), userID, keepSID)
	if !own || s.sessionManager == nil {
		return nil
	}
	sess.Epoch = epoch
	if err := s.sessionManager.Write(w, sess); err != nil {
		return fmt.Errorf("failed to re-issue the session after revoking the others: %w", err)
	}
	return nil
}

// deleteOtherSessions deletes every session row of userID except keepSID's (an
// empty keepSID keeps none) and revokes the deleted sessions' refresh tokens,
// best effort: a failure is logged, and the rows then expire and are swept.
func (s *Server) deleteOtherSessions(ctx context.Context, userID, keepSID string) {
	store := s.sessionStore()
	if store == nil {
		return
	}
	removed, err := store.DeleteOthers(ctx, userID, keepSID)
	if err != nil {
		s.logger.With("user_id", userID, "error", err.Error()).Warn("Failed to delete the user's other session rows")
		return
	}
	s.revokeProviderTokens(ctx, removed...)
}

func (s *Server) handleGetMe(w http.ResponseWriter, r *http.Request) {
	userID := r.Context().Value(contextKeyUserID).(string)

	s.logger.With(
		"service", serverLogServiceName,
		"handler", "handleGetMe",
		"user_id", userID,
	).Info("Get user profile request")

	user, err := s.container.AuthService().GetUserByID(r.Context(), userID)
	if err != nil {
		s.logger.With(
			"service", serverLogServiceName,
			"handler", "handleGetMe",
			"user_id", userID,
			"error", fmt.Sprintf("%+v", err),
		).Error("Failed to get user")
		apiErr := errors.NewResourceNotFoundError("user", "User not found")
		errors.WriteJSONError(w, r, apiErr)
		return
	}

	resolver := s.container.InstanceAdminResolver()
	isAdmin, err := resolver.IsInstanceAdmin(r.Context(), user)
	if err != nil {
		// The flag is UI convenience only (every admin call is authorized
		// server-side), so a grant lookup failure degrades it rather than /me.
		s.logger.With(
			"service", serverLogServiceName,
			"handler", "handleGetMe",
			"user_id", userID,
			"error", err,
		).Warn("Failed to resolve instance admin; reporting is_instance_admin=false")
	}

	organizations := s.organizationsOfUser(r.Context(), userID)
	last := models.LastOrganization(organizations, user.LastOrganizationID)
	var lastID *string
	if last != nil {
		lastID = &last.ID
	}
	writeOK(w, &models.CurrentUserResponse{
		User:                userInOrganization(user, last),
		IsInstanceAdmin:     isAdmin,
		IsRootInstanceAdmin: resolver.IsVerifiedRootAdmin(user),
		KnowledgeLoop:       s.knowledgeLoop(r.Context(), userID),
		LastOrganizationID:  lastID,
		Organizations:       currentUserOrganizations(organizations),
	}, s.logger)
}

// knowledgeLoop reads when the user's AI tools first read from and wrote back
// to VibeXP. Like the admin flag it is UI convenience (it retires the SPA's
// setup prompts), so a failed lookup reports "not yet" rather than failing
// /me, as does a container without the repository (unit tests).
func (s *Server) knowledgeLoop(ctx context.Context, userID string) models.KnowledgeLoop {
	repo := s.container.ResourceAccessRepository()
	if repo == nil {
		return models.KnowledgeLoop{}
	}
	loop, err := repo.GetUserKnowledgeLoop(ctx, userID)
	if err != nil {
		s.logger.With(
			"service", serverLogServiceName,
			"handler", "handleGetMe",
			"user_id", userID,
			"error", err,
		).Warn("Failed to read the knowledge loop; reporting it as not started")
		return models.KnowledgeLoop{}
	}
	return loop
}

// DevLoginRequest is the expected body for POST /api/v1/auth/dev/login.
type DevLoginRequest struct {
	Email string `json:"email"`
	Name  string `json:"name"`
}

func (s *Server) handleDevLogin(w http.ResponseWriter, r *http.Request) {
	if !s.container.EnvironmentService().IsDevLoginEnabled() {
		s.logger.With(
			"service", serverLogServiceName,
			"handler", "handleDevLogin",
		).
			Warn("Dev login attempted in non-development environment")
		apiErr := errors.NewResourceNotFoundError("endpoint", "Endpoint not found")
		errors.WriteJSONError(w, r, apiErr)
		return
	}

	s.logAuthRequest("handleDevLogin", "Dev login", r)

	var req DevLoginRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		s.logAuthError("handleDevLogin", "Failed to decode request body", err)
		apiErr := errors.NewBadRequestError("Invalid request body")
		errors.WriteJSONError(w, r, apiErr)
		return
	}

	if req.Email == "" {
		s.logAuthError("handleDevLogin", "Email is required", nil)
		validationErrs := []errors.ValidationError{
			errors.NewRequiredFieldError("email"),
		}
		apiErr := errors.NewValidationError("Request validation failed", validationErrs)
		errors.WriteJSONError(w, r, apiErr)
		return
	}

	if req.Name == "" {
		req.Name = "Dev User"
	}

	user, err := s.container.AuthService().HandleDevLogin(r.Context(), req.Email, req.Name)
	if err != nil {
		s.handleDevLoginFailure(w, r, req.Email, err)
		return
	}

	s.handleDevLoginSuccess(w, r, user)
}

func (s *Server) handleDevLoginFailure(w http.ResponseWriter, r *http.Request, email string, err error) {
	// Access-allowlist denial → 403 with the stable access_restricted code (the
	// XHR client surfaces it). The service already logged the denial at INFO.
	if stderrors.Is(err, services.ErrAccessRestricted) {
		s.auditLoginFailed(r.Context(), auditLoginFailure{
			method: auditAuthMethodDev, reason: "access_restricted", email: email,
		})
		apiErr := errors.NewAccessRestrictedError("Your account is not permitted to sign in")
		errors.WriteJSONError(w, r, apiErr)
		return
	}
	s.auditLoginFailed(r.Context(),
		auditLoginFailure{method: auditAuthMethodDev, reason: "dev_login_failed", email: email})

	s.logger.With(
		"service", serverLogServiceName,
		"handler", "handleDevLogin",
		"email", email,
		"error", fmt.Sprintf("%+v", err),
	).Error("Failed to handle dev login")

	apiErr := errors.NewInternalError("Authentication failed")
	errors.WriteJSONError(w, r, apiErr)
}

func (s *Server) handleDevLoginSuccess(w http.ResponseWriter, r *http.Request, user *models.User) {
	s.logger.With(
		"service", serverLogServiceName,
		"handler", "handleDevLogin",
		"user_id", user.ID,
		"email", user.Email,
	).
		Info("Dev authentication successful")

	ar := NewActivityRecorder(s.container.ActivityService())
	metadata := map[string]interface{}{
		"provider": "dev",
		"email":    user.Email,
	}
	ar.RecordAuthActivity(r.Context(), user.ID, activities.ActivityTypeAuthLogin, nil, metadata, r)
	s.auditLoginSucceeded(r.Context(), user, auditLogin{method: auditAuthMethodDev})
	s.assignRootAdminOwner(r.Context(), user)

	// Build and write session cookie for dev login. The access token is
	// a non-validating marker — middleware never sends it to an identity
	// provider, and RefreshToken is empty, which makes this a sliding session:
	// it lasts SlidingLifetime from its last use, and the refresh path
	// short-circuits on the "no refresh token available" branch once it expires.
	if s.sessionManager != nil {
		devSubject := fmt.Sprintf("dev_%s", user.Email)
		now := time.Now()
		sess := &sesslib.Session{
			AccessToken:     fmt.Sprintf("dev:%s", user.Email),
			RefreshToken:    "",
			IDPSubject:      devSubject,
			UserID:          user.ID,
			AuthMethod:      sesslib.AuthMethodDev,
			AuthenticatedAt: now,
			Epoch:           user.SessionEpoch,
		}
		sess.StartSliding(now)
		cookie, err := s.newSessionCookie(r.Context(), sess)
		if err != nil {
			s.logger.With("error", err).Error("Failed to create dev session")
			apiErr := errors.NewInternalError(createSessionFailedDetail)
			errors.WriteJSONError(w, r, apiErr)
			return
		}
		http.SetCookie(w, cookie)
	}

	writeOK(w, s.withDefaultTeam(r.Context(), user), s.logger)
}

func generateRandomState() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

// newLoginFlow generates the per-sign-in secrets: the CSRF state, a PKCE code
// verifier (RFC 7636, 32 random bytes) and an OIDC nonce (32 random bytes,
// unpadded base64url). None of them contains ':' or '.', the separators of
// the signed state cookie.
func newLoginFlow() (string, idp.FlowParams, error) {
	state, err := generateRandomState()
	if err != nil {
		return "", idp.FlowParams{}, err
	}
	nonce := make([]byte, 32)
	if _, err := rand.Read(nonce); err != nil {
		return "", idp.FlowParams{}, err
	}
	return state, idp.FlowParams{
		CodeVerifier: oauth2.GenerateVerifier(),
		Nonce:        base64.RawURLEncoding.EncodeToString(nonce),
	}, nil
}

// boundFlow is what a valid state cookie carries back to the callback: the
// provider the flow started with and its PKCE verifier and nonce.
type boundFlow struct {
	provider string
	flow     idp.FlowParams
}

// stateCookieFields is the number of ':'-separated fields in the signed
// payload: state, provider, code verifier, nonce.
const stateCookieFields = 4

// signState binds the CSRF state, the chosen provider and the flow's PKCE
// verifier and nonce into a single tamper-evident cookie value of the form
// "<state>:<provider>:<verifier>:<nonce>.<signature>". The signature is an
// HMAC-SHA256 over that payload, so none of the fields can be altered without
// detection. The signing key is derived from the session manager's master key
// with a domain-separation tag, ensuring it is independent of the AES-GCM
// session-encryption key (per NIST SP 800-108 key-separation guidance).
func (s *Server) signState(state, provider string, flow idp.FlowParams) string {
	payload := strings.Join([]string{state, provider, flow.CodeVerifier, flow.Nonce}, ":")
	mac := hmac.New(sha256.New, s.stateMACKey())
	// hmac.Hash.Write never returns an error.
	_, _ = mac.Write([]byte(payload))
	sig := hex.EncodeToString(mac.Sum(nil))
	return payload + "." + sig
}

// stateMACKey returns the per-session-manager derived HMAC key. Falls back
// to the raw password bytes when no session manager is configured (test
// builds and the no-session-manager fallback path).
func (s *Server) stateMACKey() []byte {
	if s.sessionManager != nil {
		return s.sessionManager.DeriveStateMACKey()
	}
	return []byte(s.config.Auth.SessionEncryptionKey)
}

// validateStateCookie verifies the vx_state cookie: the HMAC signature must
// be valid and the embedded state must equal the state echoed back by the
// identity provider. On success it returns the provider name, PKCE verifier
// and nonce bound to the cookie at login time. A payload that does not have
// exactly four fields (e.g. a cookie minted before PKCE) is rejected.
func (s *Server) validateStateCookie(r *http.Request, state string) (boundFlow, error) {
	cookie, err := r.Cookie(stateCookieName)
	if err != nil {
		return boundFlow{}, fmt.Errorf("state cookie missing: %w", err)
	}

	dot := strings.LastIndex(cookie.Value, ".")
	if dot < 0 {
		return boundFlow{}, fmt.Errorf("state cookie malformed")
	}
	payload, gotSig := cookie.Value[:dot], cookie.Value[dot+1:]

	mac := hmac.New(sha256.New, s.stateMACKey())
	// hmac.Hash.Write never returns an error.
	_, _ = mac.Write([]byte(payload))
	expectedSig := hex.EncodeToString(mac.Sum(nil))
	if !hmac.Equal([]byte(gotSig), []byte(expectedSig)) {
		return boundFlow{}, fmt.Errorf("state cookie signature mismatch")
	}

	fields := strings.Split(payload, ":")
	if len(fields) != stateCookieFields {
		return boundFlow{}, fmt.Errorf("state cookie malformed")
	}
	if fields[0] != state {
		return boundFlow{}, fmt.Errorf("state cookie mismatch")
	}
	return boundFlow{
		provider: fields[1],
		flow:     idp.FlowParams{CodeVerifier: fields[2], Nonce: fields[3]},
	}, nil
}

func (s *Server) logAuthRequest(handler, description string, r *http.Request) {
	s.logger.With(
		"service", serverLogServiceName,
		"handler", handler,
		"user_agent", r.Header.Get("User-Agent"),
		"remote_ip", clientIP(r),
	).Info(description + " request received")
}

func (s *Server) logAuthError(handler, message string, err error) {
	fields := []any{"service", serverLogServiceName, "handler", handler}
	if err != nil {
		fields = append(fields, "error", err)
	}
	s.logger.With(fields...).Error(message)
}

func (s *Server) handleMarkOnboardingCompleted(w http.ResponseWriter, r *http.Request) {
	userID := r.Context().Value(contextKeyUserID).(string)

	s.logger.With(
		"service", serverLogServiceName,
		"handler", "handleMarkOnboardingCompleted",
		"user_id", userID,
	).
		Info("Mark onboarding completed request")

	err := s.container.UserRepository().MarkOnboardingCompleted(r.Context(), userID)
	if err != nil {
		s.logger.With(
			"service", serverLogServiceName,
			"handler", "handleMarkOnboardingCompleted",
			"user_id", userID,
			"error", fmt.Sprintf("%+v", err),
		).Error("Failed to mark onboarding completed")
		apiErr := errors.NewInternalError("Failed to mark onboarding completed")
		errors.WriteJSONError(w, r, apiErr)
		return
	}

	// Fetch updated user to return
	user, err := s.container.UserRepository().GetByID(r.Context(), userID)
	if err != nil {
		s.logger.With(
			"service", serverLogServiceName,
			"handler", "handleMarkOnboardingCompleted",
			"user_id", userID,
			"error", fmt.Sprintf("%+v", err),
		).Error("Failed to fetch user after marking onboarding completed")
		apiErr := errors.NewInternalError("Failed to fetch user")
		errors.WriteJSONError(w, r, apiErr)
		return
	}

	s.logger.With(
		"service", serverLogServiceName,
		"handler", "handleMarkOnboardingCompleted",
		"user_id", userID,
	).
		Info("Onboarding marked as completed successfully")

	writeOK(w, s.withDefaultTeam(r.Context(), user), s.logger)
}
