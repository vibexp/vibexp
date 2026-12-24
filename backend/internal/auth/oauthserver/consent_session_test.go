package oauthserver

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Knowing the login id must not be enough to see or decide a request that a user
// is attached to: whoever started the request knows it too.
func TestConsent_BelongsToTheAttachedUsersSession(t *testing.T) {
	for name, caller := range map[string]string{"no session": "", "another user": "user-2"} {
		t.Run(name, func(t *testing.T) {
			h := newTestHarness(t)
			defer h.close()
			loginID := h.authorizeToConsent(t, pkceChallenge())

			details := h.getConsentAs(t, caller, loginID)
			require.Equal(t, http.StatusOK, details.status)
			body := jsonBody(t, details)
			assert.Equal(t, false, body["authenticated"])
			assert.NotContains(t, body, "client_name")

			for _, action := range []string{consentApprove, consentDeny} {
				res := h.postConsentAs(t, caller, map[string]string{
					"login": loginID, "csrf": h.svc.signConsent(loginID), "action": action,
				})
				assert.Equal(t, http.StatusForbidden, res.status, action)
				assert.NotContains(t, jsonBody(t, res), "redirect_to", action)
			}

			assert.NotEmpty(t, h.decideConsent(t, loginID, consentApprove),
				"the user's own session can still decide")
		})
	}
}
