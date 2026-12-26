//go:build integration

package isolation

import (
	"context"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/vibexp/vibexp/internal/auth/idp"
	"github.com/vibexp/vibexp/internal/config"
	"github.com/vibexp/vibexp/internal/services"
)

// freshDatabase starts the test, and whichever runs after it, from the
// migrations alone.
func freshDatabase(t *testing.T) {
	t.Helper()
	reset := func() {
		require.NoError(t, emptyIntegrationDatabase(integrationDB.DB))
		require.NoError(t, runIntegrationMigrations(integrationDB.DB))
	}
	reset()
	t.Cleanup(reset)
}

// organizationsOf returns the organizations the account with the address is in.
func organizationsOf(t *testing.T, email string) []string {
	t.Helper()
	return queryStrings(t, `SELECT om.organization_id::text FROM organization_members om
		JOIN users u ON u.id = om.user_id WHERE u.email = $1`, email)
}

// TestSignUpWithSeveralOrganizations creates an account in every way there is on
// an instance with two organizations. Nobody may end up in one that did not
// invite them, or see its members (#1782).
func TestSignUpWithSeveralOrganizations(t *testing.T) {
	freshDatabase(t)
	ctx := context.Background()
	w := &world{baseURL: "http://localhost:" + freePort(t)}
	cfg := loadConfig(t, w.baseURL)
	cfg.Auth.InstanceAdmins = config.EnvStringSlice{"root@example.com", "root.two@example.com"}
	exec(t, `INSERT INTO instance_auth_policy (password_login_enabled, registration_mode) VALUES (true, 'open')`)
	w.start(t, cfg)
	auth := w.srv.Container().AuthService()
	fromProvider := func(email string) error {
		_, err := auth.ProvisionFromClaims(ctx, "github",
			&idp.Claims{Subject: "subject of " + email, Email: email, EmailVerified: true, Name: "Somebody"})
		return err
	}

	root := w.signIn(t, "root")
	require.NoError(t, fromProvider("resident@example.com"), "one organization: registration is open")
	first := organizationsOf(t, "resident@example.com")
	require.Len(t, first, 1, "and everybody joins it")

	var created struct {
		Organization struct {
			ID string `json:"id"`
		} `json:"organization"`
		OwnerInvitation struct {
			Token string `json:"token"`
		} `json:"owner_invitation"`
	}
	w.post(t, root.session("instance admin"), "/api/v1/admin/organizations",
		object{"name": "Acme", "slug": "acme", "owner_email": "owner@example.com"}, &created)
	second := created.Organization.ID

	t.Run("a provider sign-in without an invitation creates no account", func(t *testing.T) {
		require.ErrorIs(t, fromProvider("stranger@example.com"), services.ErrRegistrationClosed)
		assert.Empty(t, queryStrings(t, `SELECT id::text FROM users WHERE email = 'stranger@example.com'`))
	})

	t.Run("a root admin gets in, and into no organization", func(t *testing.T) {
		require.NoError(t, fromProvider("root.two@example.com"))
		assert.Empty(t, organizationsOf(t, "root.two@example.com"))
	})

	t.Run("an account made by an instance admin is in no organization", func(t *testing.T) {
		w.post(t, root.session("instance admin"), "/api/v1/admin/users",
			object{"email": "created@example.com", "name": "Created"}, nil)
		assert.Empty(t, organizationsOf(t, "created@example.com"))
	})

	t.Run("registering through an invitation joins the inviting organization only", func(t *testing.T) {
		body := []byte(`{"password": "a long invited passphrase", "name": "Owner"}`)
		target := "/api/v1/invitations/" + created.OwnerInvitation.Token + "/register"
		res := w.do(t, credential{}, request{method: http.MethodPost, target: target, body: body})
		require.Equal(t, http.StatusOK, res.status, res.body)
		require.Equal(t, []string{second}, organizationsOf(t, "owner@example.com"))
		assert.Equal(t, []string{second}, queryStrings(t, `SELECT t.organization_id::text FROM teams t
			JOIN users u ON u.id = t.owner_id WHERE u.email = 'owner@example.com' AND t.is_personal`))

		owner := credential{name: "owner", cookies: (&http.Response{Header: res.header}).Cookies()}
		members := func(organizationID string) response {
			return w.do(t, owner, request{
				method: http.MethodGet, target: "/api/v1/organizations/" + organizationID + "/members",
			})
		}
		own := members(second)
		assert.Equal(t, http.StatusOK, own.status, own.body)
		assert.Contains(t, own.body, "owner@example.com")
		assert.NotContains(t, own.body, "resident@example.com")
		other := members(first[0])
		assert.GreaterOrEqual(t, other.status, http.StatusBadRequest, other.body)
		assert.NotContains(t, other.body, "resident@example.com")
	})

	t.Run("an invited person who signs in through a provider still has to accept", func(t *testing.T) {
		exec(t, `INSERT INTO organization_invitations (organization_id, inviter_id, invitee_email, role, token, expires_at)
			VALUES ($1, $2, 'invited@example.com', 'member', 'to-invited', now() + interval '1 hour')`, second, root.id)
		require.NoError(t, fromProvider("invited@example.com"))
		assert.Empty(t, organizationsOf(t, "invited@example.com"))
	})
}
