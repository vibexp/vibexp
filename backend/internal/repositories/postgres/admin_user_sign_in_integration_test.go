//go:build integration

package postgres

import (
	"context"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/vibexp/vibexp/internal/models"
)

// An account's sign-in state, as an instance admin reads it with the account
// (#1436).

func TestIntegrationAdminUsers_SignInState(t *testing.T) {
	ctx := context.Background()
	repo := NewAdminRepository(integrationDB)
	credentials := NewUserCredentialRepository(integrationDB)
	token := "si" + uuid.NewString()[:8]
	exec := func(query string, args ...any) {
		t.Helper()
		_, err := integrationDB.ExecContext(ctx, query, args...)
		require.NoError(t, err)
	}
	identity := func(userID, provider string) {
		exec(`INSERT INTO user_identities (user_id, provider, subject) VALUES ($1, $2, $3)`,
			userID, provider, provider+"-"+uuid.NewString())
	}

	pending := insertAdminListUser(t, token, "pending")
	passwordOnly := insertAdminListUser(t, token, "password")
	require.NoError(t, credentials.Upsert(ctx, passwordOnly, credentialTestHash))
	disabled := insertAdminListUser(t, token, "disabled")
	require.NoError(t, credentials.Upsert(ctx, disabled, credentialTestHash))
	exec(`UPDATE user_credentials SET disabled_at = now() WHERE user_id = $1`, disabled)
	providers := insertAdminListUser(t, token, "providers")
	identity(providers, "google")
	identity(providers, "github")
	both := insertAdminListUser(t, token, "both")
	require.NoError(t, credentials.Upsert(ctx, both, credentialTestHash))
	identity(both, "oidc")
	devOnly := insertAdminListUser(t, token, "devonly")
	identity(devOnly, models.DevIdentityProvider)
	// Retiring an account (#1748) removes its credentials and identities and
	// sets status deleted; it is not waiting to be set up (#1831).
	retired := insertAdminListUser(t, token, "retired")
	exec(`UPDATE users SET status = $2 WHERE id = $1`, retired, models.UserStatusDeleted)

	want := map[string]models.AdminUserSignIn{
		pending:      {Methods: []string{}, PendingSetup: true},
		passwordOnly: {Methods: []string{"password"}, HasPassword: true},
		disabled:     {Methods: []string{"password"}, HasPassword: true, PasswordDisabled: true},
		providers:    {Methods: []string{"github", "google"}},
		both:         {Methods: []string{"password", "oidc"}, HasPassword: true},
		// The dev login is not a method an admin manages, but somebody has
		// signed in, so the account is not pending.
		devOnly: {Methods: []string{}},
		retired: {Methods: []string{}},
	}

	t.Run("the detail", func(t *testing.T) {
		for id, signIn := range want {
			detail, err := repo.GetUserDetail(ctx, id)
			require.NoError(t, err)
			require.NotNil(t, detail)
			assert.Equal(t, signIn, detail.SignIn, id)
		}
	})
}
