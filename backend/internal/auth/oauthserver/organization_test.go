package oauthserver

import (
	"context"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/vibexp/vibexp/internal/auth/authkit"
	"github.com/vibexp/vibexp/internal/models"
)

// organizationList is the IDs of the organizations every user is a member of.
type organizationList []string

func memberOf(ids ...string) *organizationList {
	list := organizationList(ids)
	return &list
}

func (l *organizationList) ListForUser(context.Context, string) ([]models.UserOrganization, error) {
	var result []models.UserOrganization
	for _, id := range *l {
		result = append(result, models.UserOrganization{Organization: models.Organization{ID: id, Name: "Name of " + id}})
	}
	return result, nil
}

func withOrganizations(l OrganizationLister) harnessOpt {
	return func(o *harnessOptions) { o.organizations = l }
}

func (h *testHarness) approveFor(t *testing.T, loginID, organizationID string) httpResult {
	t.Helper()
	return h.postConsentJSON(t, map[string]string{
		"login": loginID, "csrf": h.svc.signConsent(loginID), "action": consentApprove, "organization_id": organizationID,
	})
}

func (h *testHarness) tokenOrganization(t *testing.T, body map[string]any) any {
	t.Helper()
	token, _ := body["access_token"].(string)
	require.NotEmpty(t, token)
	return h.verifyJWTAgainstJWKS(t, token)[authkit.OrganizationClaim]
}

func TestConsent_OnlyOrganizationNeedsNoChoice(t *testing.T) {
	h := newTestHarness(t)
	defer h.close()
	code := h.runAuthorizeToCode(t, pkceChallenge())
	assert.Equal(t, "org-1", h.tokenOrganization(t, jsonBody(t, h.exchangeCode(t, code, testVerifier))))
}

func TestConsent_ChoiceBetweenOrganizations(t *testing.T) {
	rec := &auditCapture{}
	h := newTestHarness(t, withOrganizations(memberOf("org-1", "org-2")), withAudit(rec))
	defer h.close()
	loginID := h.authorizeToConsent(t, pkceChallenge())

	details := jsonBody(t, h.getConsentAs(t, testUserID, loginID))
	assert.Equal(t, []any{
		map[string]any{"id": "org-1", "name": "Name of org-1"},
		map[string]any{"id": "org-2", "name": "Name of org-2"},
	}, details["organizations"])

	assert.Equal(t, http.StatusBadRequest, h.approveFor(t, loginID, "").status, "a choice is needed")
	assert.Equal(t, http.StatusBadRequest, h.approveFor(t, loginID, "org-3").status, "not a member")
	assert.Empty(t, rec.events, "nothing was granted")

	// The login session survived the refusals.
	approved := h.approveFor(t, loginID, "org-2")
	require.Equal(t, http.StatusOK, approved.status)
	assert.Equal(t, "org-2", rec.only(t).OrganizationID)
	redirectTo, _ := jsonBody(t, approved)["redirect_to"].(string)
	first := jsonBody(t, h.exchangeCode(t, queryParam(t, redirectTo, "code"), testVerifier))
	assert.Equal(t, "org-2", h.tokenOrganization(t, first))

	refreshToken, _ := first["refresh_token"].(string)
	refreshed := h.refresh(t, refreshToken)
	require.Equal(t, http.StatusOK, refreshed.status)
	assert.Equal(t, "org-2", h.tokenOrganization(t, jsonBody(t, refreshed)), "a refresh keeps the organization")
}

func TestConsent_NoOrganizationIsRefused(t *testing.T) {
	h := newTestHarness(t, withOrganizations(memberOf()))
	defer h.close()
	loginID := h.authorizeToConsent(t, pkceChallenge())
	assert.Equal(t, http.StatusBadRequest, h.approveFor(t, loginID, "").status)
	assert.NotEmpty(t, h.decideConsent(t, loginID, consentDeny), "declining is always possible")
}

// The session stored by an older version names no organization; the migrated
// column does.
func TestRefresh_GrantFromBeforeOrganizations(t *testing.T) {
	h := newTestHarness(t)
	defer h.close()
	code := h.runAuthorizeToCode(t, pkceChallenge())
	first := jsonBody(t, h.exchangeCode(t, code, testVerifier))
	refreshRepo, ok := h.svc.store.refresh.(*memRequestRepo)
	require.True(t, ok)
	for _, row := range refreshRepo.rows {
		row.SessionData = []byte(`{"JWTClaims":{"Subject":"user-1"},"Subject":"user-1"}`)
		row.OrganizationID = "org-default"
	}
	refreshToken, _ := first["refresh_token"].(string)
	refreshed := h.refresh(t, refreshToken)
	require.Equal(t, http.StatusOK, refreshed.status, string(refreshed.body))
	assert.Equal(t, "org-default", h.tokenOrganization(t, jsonBody(t, refreshed)))
}

type suspendedOrganization struct{ *organizationList }

func (l suspendedOrganization) ListForUser(ctx context.Context, userID string) ([]models.UserOrganization, error) {
	organizations, err := l.organizationList.ListForUser(ctx, userID)
	organizations[0].Status = models.OrganizationStatusSuspended
	return organizations, err
}

func TestConsent_SuspendedOrganizationIsNoChoice(t *testing.T) {
	h := newTestHarness(t, withOrganizations(suspendedOrganization{memberOf("org-1", "org-2")}))
	defer h.close()
	code := h.runAuthorizeToCode(t, pkceChallenge())
	assert.Equal(t, "org-2", h.tokenOrganization(t, jsonBody(t, h.exchangeCode(t, code, testVerifier))),
		"the only one left needs no choice")
}

// TestEveryIssuedTokenNamesAnOrganization pins #2033: a token without the claim
// would reach whichever organization is the default at the time it is used
// (authenticateToken), so a change of the default would move it. The
// authorization code, its exchange and a refresh are every path that issues
// one; API keys keep their organization in a NOT NULL column.
func TestEveryIssuedTokenNamesAnOrganization(t *testing.T) {
	h := newTestHarness(t, withOrganizations(memberOf("org-only")))
	defer h.close()
	code := h.runAuthorizeToCode(t, pkceChallenge())
	first := jsonBody(t, h.exchangeCode(t, code, testVerifier))
	assert.Equal(t, "org-only", h.tokenOrganization(t, first), "exchange of a code issued without a choice")

	refreshToken, _ := first["refresh_token"].(string)
	refreshed := h.refresh(t, refreshToken)
	require.Equal(t, http.StatusOK, refreshed.status)
	assert.Equal(t, "org-only", h.tokenOrganization(t, jsonBody(t, refreshed)), "refresh")
}
