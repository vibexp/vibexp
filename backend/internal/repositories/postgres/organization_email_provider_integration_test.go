//go:build integration

package postgres

import (
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/vibexp/vibexp/internal/models"
	"github.com/vibexp/vibexp/internal/repositories"
)

// insertEmailTestOrganization creates an organization and removes it again:
// other tests count the organizations.
func insertEmailTestOrganization(t *testing.T) string {
	t.Helper()
	var id string
	require.NoError(t, integrationDB.QueryRowContext(t.Context(),
		`INSERT INTO organizations (name, slug) VALUES ('Email', $1) RETURNING id`, uuid.NewString()).Scan(&id))
	t.Cleanup(func() {
		_, err := integrationDB.Exec(`DELETE FROM organizations WHERE id = $1`, id)
		assert.NoError(t, err)
	})
	return id
}

func TestIntegrationOrganizationEmailProvider(t *testing.T) {
	ctx := t.Context()
	repo := NewOrganizationEmailProviderRepository(integrationDB)
	orgID := insertEmailTestOrganization(t)

	_, err := repo.Get(ctx, orgID)
	require.ErrorIs(t, err, repositories.ErrOrganizationEmailProviderNotFound)
	require.ErrorIs(t, repo.Delete(ctx, orgID), repositories.ErrOrganizationEmailProviderNotFound)
	require.NoError(t, repo.RecordSendResult(ctx, orgID, nil, time.Now()), "a removed provider is not an error")

	name := "Acme"
	row := &models.OrganizationEmailProvider{
		OrganizationID: orgID, ProviderType: "mailgun", Settings: json.RawMessage(`{"domain":"mg.acme.test"}`),
		SecretEncrypted: "ciphertext", FromAddress: "hello@acme.test", FromName: &name,
	}
	require.NoError(t, repo.Upsert(ctx, row))
	assert.Equal(t, int64(1), row.Version)

	at := time.Now().UTC().Truncate(time.Millisecond)
	require.NoError(t, repo.RecordSendResult(ctx, orgID, errors.New("rejected"), at))
	got, err := repo.Get(ctx, orgID)
	require.NoError(t, err)
	assert.JSONEq(t, `{"domain":"mg.acme.test"}`, string(got.Settings))
	assert.Equal(t, "ciphertext", got.SecretEncrypted)
	assert.Equal(t, "Acme", *got.FromName)
	assert.Nil(t, got.ReplyTo)
	assert.False(t, got.IsHealthy())
	assert.Equal(t, int64(1), got.Version, "a send is not an edit")

	// A replacement keeps the health and reports it. SendGrid has no settings.
	replacement := &models.OrganizationEmailProvider{
		OrganizationID: orgID, ProviderType: "sendgrid", SecretEncrypted: "other", FromAddress: "new@acme.test",
	}
	require.NoError(t, repo.Upsert(ctx, replacement))
	assert.Equal(t, int64(2), replacement.Version)
	require.NotNil(t, replacement.LastError)
	assert.Equal(t, "rejected", *replacement.LastError)
	require.NoError(t, repo.RecordSendResult(ctx, orgID, nil, at.Add(time.Second)))
	got, err = repo.Get(ctx, orgID)
	require.NoError(t, err)
	assert.JSONEq(t, `{}`, string(got.Settings))
	assert.Nil(t, got.FromName)
	assert.True(t, got.IsHealthy())

	require.NoError(t, repo.Delete(ctx, orgID))
	_, err = repo.Get(ctx, orgID)
	require.ErrorIs(t, err, repositories.ErrOrganizationEmailProviderNotFound)
}

func TestIntegrationOrganizationEmailProvider_GoesWithItsOrganization(t *testing.T) {
	ctx := t.Context()
	repo := NewOrganizationEmailProviderRepository(integrationDB)
	orgID := insertEmailTestOrganization(t)
	row := &models.OrganizationEmailProvider{
		OrganizationID: orgID, ProviderType: "sendgrid", SecretEncrypted: "x", FromAddress: "a@acme.test",
	}
	require.NoError(t, repo.Upsert(ctx, row))

	_, err := integrationDB.ExecContext(ctx, `DELETE FROM organizations WHERE id = $1`, orgID)
	require.NoError(t, err)
	_, err = repo.Get(ctx, orgID)
	require.ErrorIs(t, err, repositories.ErrOrganizationEmailProviderNotFound)

	row.OrganizationID = uuid.NewString()
	require.Error(t, repo.Upsert(ctx, row), "an organization that does not exist")
}
