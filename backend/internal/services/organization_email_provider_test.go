package services

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/vibexp/vibexp/internal/authz"
	"github.com/vibexp/vibexp/internal/models"
	"github.com/vibexp/vibexp/internal/repositories"
	repomocks "github.com/vibexp/vibexp/internal/repositories/mocks"
)

// organizationEmailAuthz answers every permission check with err.
type organizationEmailAuthz struct {
	OrganizationAuthorizationServiceInterface
	err error
}

func (a organizationEmailAuthz) Can(_ context.Context, _, _ string, permission authz.OrganizationPermission) error {
	if permission != authz.OrganizationSettingsUpdate {
		return errors.New("unexpected permission")
	}
	return a.err
}

type organizationEmailFixture struct {
	emailTiers
	users  *repomocks.MockUserRepository
	events *auditEvents
	svc    *OrganizationEmailProviderService
}

func newOrganizationEmailFixture(t *testing.T, authzErr error) *organizationEmailFixture {
	t.Helper()
	f := &organizationEmailFixture{
		emailTiers: newEmailTiers(t), users: repomocks.NewMockUserRepository(t), events: &auditEvents{},
	}
	f.svc = NewOrganizationEmailProviderService(OrganizationEmailProviderServiceDeps{
		Repo: f.orgs, InstanceRepo: f.instance, UserRepo: f.users, Enc: f.enc, Config: localDevProviderConfig(),
		Authz: organizationEmailAuthz{err: authzErr}, AuditRecorder: f.events, Logger: slog.New(slog.DiscardHandler),
	})
	return f
}

// storedSMTP stores what validSMTPRequest sends, with its own secret.
func (f *organizationEmailFixture) storedSMTP(t *testing.T) *models.OrganizationEmailProvider {
	t.Helper()
	secret, err := f.enc.Encrypt("stored-password")
	require.NoError(t, err)
	row := &models.OrganizationEmailProvider{
		OrganizationID: testProviderOrgID, ProviderType: EmailProviderTypeSMTP,
		Settings:        json.RawMessage(`{"host":"localhost","port":"587","username":"mailer@example.com"}`),
		SecretEncrypted: secret, FromAddress: "team@example.com",
	}
	f.orgs.EXPECT().Get(mock.Anything, testProviderOrgID).Return(row, nil)
	return row
}

func (f *organizationEmailFixture) nothingStored() {
	f.orgs.EXPECT().Get(mock.Anything, testProviderOrgID).Return(nil, repositories.ErrOrganizationEmailProviderNotFound)
}

func TestOrganizationEmailProvider_DeniedWithoutThePermission(t *testing.T) {
	ctx, req := t.Context(), validSMTPRequest()
	f := newOrganizationEmailFixture(t, ErrPermissionDenied)

	_, err := f.svc.Get(ctx, testProviderUserID, testProviderOrgID)
	require.ErrorIs(t, err, ErrPermissionDenied)
	_, err = f.svc.Upsert(ctx, testProviderUserID, testProviderOrgID, req)
	require.ErrorIs(t, err, ErrPermissionDenied)
	require.ErrorIs(t, f.svc.Delete(ctx, testProviderUserID, testProviderOrgID), ErrPermissionDenied)
	_, err = f.svc.Test(ctx, testProviderUserID, testProviderOrgID, req)
	require.ErrorIs(t, err, ErrPermissionDenied)
}

func TestOrganizationEmailProvider_Get(t *testing.T) {
	t.Run("its own", func(t *testing.T) {
		f := newOrganizationEmailFixture(t, nil)
		f.storedSMTP(t)
		view, err := f.svc.Get(t.Context(), testProviderUserID, testProviderOrgID)
		require.NoError(t, err)
		require.NotNil(t, view.Provider)
		assert.Equal(t, "team@example.com", view.EffectiveFromAddress)
		assert.Equal(t, "localhost", view.Settings.SMTP.Host)
	})
	t.Run("the instance's", func(t *testing.T) {
		f := newOrganizationEmailFixture(t, nil)
		f.nothingStored()
		f.instance.EXPECT().Get(mock.Anything).Return(storedInstanceSMTPRow("noreply@instance.test"), nil)
		view, err := f.svc.Get(t.Context(), testProviderUserID, testProviderOrgID)
		require.NoError(t, err)
		assert.Nil(t, view.Provider)
		assert.Equal(t, "noreply@instance.test", view.EffectiveFromAddress)
	})
	t.Run("a failed read is an error", func(t *testing.T) {
		f := newOrganizationEmailFixture(t, nil)
		f.nothingStored()
		f.instance.EXPECT().Get(mock.Anything).Return(nil, errors.New("db down"))
		_, err := f.svc.Get(t.Context(), testProviderUserID, testProviderOrgID)
		require.Error(t, err)
	})
}

func TestOrganizationEmailProvider_Create(t *testing.T) {
	f := newOrganizationEmailFixture(t, nil)
	f.nothingStored()
	var stored *models.OrganizationEmailProvider
	f.orgs.EXPECT().Upsert(mock.Anything, mock.Anything).
		Run(func(_ context.Context, p *models.OrganizationEmailProvider) { stored = p }).Return(nil).Once()

	view, err := f.svc.Upsert(t.Context(), testProviderUserID, testProviderOrgID, validSMTPRequest())

	require.NoError(t, err)
	assert.Equal(t, "team@example.com", view.EffectiveFromAddress)
	assert.NotContains(t, stored.SecretEncrypted, "smtp-password")
	plain, err := f.enc.Decrypt(stored.SecretEncrypted)
	require.NoError(t, err)
	assert.Equal(t, "smtp-password", plain)

	event := f.events.only(t)
	assert.Equal(t, models.AuditOpOrganizationSettingsUpdated, event.Operation)
	assert.Equal(t, testProviderOrgID, event.OrganizationID)
	encoded, err := json.Marshal(event)
	require.NoError(t, err)
	assert.Contains(t, string(encoded), "team@example.com")
	assert.NotContains(t, string(encoded), "smtp-password")
	assert.NotContains(t, string(encoded), stored.SecretEncrypted)
}

func TestOrganizationEmailProvider_CreateNeedsASecret(t *testing.T) {
	f := newOrganizationEmailFixture(t, nil)
	f.nothingStored()
	req := validSMTPRequest()
	req.Secret = nil
	_, err := f.svc.Upsert(t.Context(), testProviderUserID, testProviderOrgID, req)
	assertSecretFieldError(t, err)
}

func assertSecretFieldError(t *testing.T, err error) {
	t.Helper()
	var verr *TeamEmailProviderValidationError
	require.ErrorAs(t, err, &verr)
	require.Len(t, verr.Fields, 1)
	assert.Equal(t, "secret", verr.Fields[0].Field)
}

// newDestinations changes where validSMTPRequest sends its password.
var newDestinations = map[string]func(r *models.UpsertTeamEmailProviderRequest){
	"host":     func(r *models.UpsertTeamEmailProviderRequest) { r.Settings.SMTP.Host = "127.0.0.1" },
	"port":     func(r *models.UpsertTeamEmailProviderRequest) { r.Settings.SMTP.Port = "2525" },
	"username": func(r *models.UpsertTeamEmailProviderRequest) { r.Settings.SMTP.Username = "other@example.com" },
	"provider type": func(r *models.UpsertTeamEmailProviderRequest) {
		*r = validMailgunRequest()
	},
}

// Neither a save nor a test may use the stored secret for another destination.
func TestOrganizationEmailProvider_StoredSecretStaysWithItsDestination(t *testing.T) {
	for name, change := range newDestinations {
		t.Run(name, func(t *testing.T) {
			f := newOrganizationEmailFixture(t, nil)
			f.storedSMTP(t)
			req := validSMTPRequest()
			change(&req)
			req.Secret = nil

			_, err := f.svc.Upsert(t.Context(), testProviderUserID, testProviderOrgID, req)
			assertSecretFieldError(t, err)
			_, err = f.svc.Test(t.Context(), testProviderUserID, testProviderOrgID, req)
			assertSecretFieldError(t, err)
			assert.Empty(t, f.events.got)
		})
	}
}

func TestOrganizationEmailProvider_UpdateKeepsTheStoredSecret(t *testing.T) {
	f := newOrganizationEmailFixture(t, nil)
	row := f.storedSMTP(t)
	f.orgs.EXPECT().Upsert(mock.Anything, mock.MatchedBy(func(p *models.OrganizationEmailProvider) bool {
		return p.SecretEncrypted == row.SecretEncrypted && p.FromAddress == "new@example.com"
	})).Return(nil).Once()
	req := validSMTPRequest()
	req.Secret = nil
	req.FromAddress = "new@example.com"
	// How the connection is secured is not where the secret goes.
	req.Settings.SMTP.TLSMode = "starttls"

	_, err := f.svc.Upsert(t.Context(), testProviderUserID, testProviderOrgID, req)

	require.NoError(t, err)
	assert.Len(t, f.events.got, 1)
}

func TestOrganizationEmailProvider_FailedWriteIsNotAudited(t *testing.T) {
	f := newOrganizationEmailFixture(t, nil)
	f.nothingStored()
	f.orgs.EXPECT().Upsert(mock.Anything, mock.Anything).Return(errors.New("db down"))
	_, err := f.svc.Upsert(t.Context(), testProviderUserID, testProviderOrgID, validSMTPRequest())
	require.Error(t, err)
	assert.Empty(t, f.events.got)
}

func TestOrganizationEmailProvider_Delete(t *testing.T) {
	t.Run("removes and audits", func(t *testing.T) {
		f := newOrganizationEmailFixture(t, nil)
		f.storedSMTP(t)
		f.orgs.EXPECT().Delete(mock.Anything, testProviderOrgID).Return(nil)
		require.NoError(t, f.svc.Delete(t.Context(), testProviderUserID, testProviderOrgID))
		assert.Len(t, f.events.got, 1)
	})
	t.Run("nothing to remove", func(t *testing.T) {
		f := newOrganizationEmailFixture(t, nil)
		f.nothingStored()
		f.orgs.EXPECT().Delete(mock.Anything, testProviderOrgID).Return(repositories.ErrOrganizationEmailProviderNotFound)
		require.NoError(t, f.svc.Delete(t.Context(), testProviderUserID, testProviderOrgID))
		assert.Empty(t, f.events.got)
	})
	t.Run("an unreadable row can still be removed", func(t *testing.T) {
		f := newOrganizationEmailFixture(t, nil)
		f.orgs.EXPECT().Get(mock.Anything, testProviderOrgID).Return(nil, errors.New("db down"))
		f.orgs.EXPECT().Delete(mock.Anything, testProviderOrgID).Return(nil)
		require.NoError(t, f.svc.Delete(t.Context(), testProviderUserID, testProviderOrgID))
	})
}

func TestOrganizationEmailProvider_TestSendsToTheActingUser(t *testing.T) {
	f := newOrganizationEmailFixture(t, nil)
	row := f.storedSMTP(t)
	// Port 1 refuses the connection, so nothing leaves the machine.
	row.Settings = json.RawMessage(`{"host":"localhost","port":"1","username":"mailer@example.com"}`)
	f.users.EXPECT().GetByID(mock.Anything, testProviderUserID).
		Return(&models.User{ID: testProviderUserID, Email: "admin@example.com"}, nil)
	req := validSMTPRequest()
	req.Settings.SMTP.Port = "1"
	req.Secret = nil

	result, err := f.svc.Test(t.Context(), testProviderUserID, testProviderOrgID, req)

	require.NoError(t, err)
	assert.False(t, result.Success)
	assert.Equal(t, "admin@example.com", result.Recipient)
	assert.Equal(t, models.TeamEmailProviderErrSendFailed, result.ErrorDetails)

	// The stored secret is what the test uses: one that cannot be decrypted fails.
	row.SecretEncrypted = "not ciphertext"
	_, err = f.svc.Test(t.Context(), testProviderUserID, testProviderOrgID, req)
	require.ErrorContains(t, err, "decrypt")
}

// Neither a save nor a test may reach the deployment's internal network.
func TestOrganizationEmailProvider_RejectsReservedDestinations(t *testing.T) {
	smtp, mailgun := validSMTPRequest(), validMailgunRequest()
	smtp.Settings.SMTP.Host = "169.254.169.254"
	mailgun.Settings.Mailgun.BaseURL = "http://127.0.0.1:8080/v3"
	for field, req := range map[string]models.UpsertTeamEmailProviderRequest{
		"settings.smtp.host": smtp, "settings.mailgun.base_url": mailgun,
	} {
		t.Run(field, func(t *testing.T) {
			f := newOrganizationEmailFixture(t, nil)
			f.svc.core.guard = defaultSSRFGuard
			f.nothingStored()

			_, err := f.svc.Upsert(t.Context(), testProviderUserID, testProviderOrgID, req)
			require.ErrorIs(t, err, ErrTeamEmailProviderValidation)
			assert.ErrorContains(t, err, field)
			_, err = f.svc.Test(t.Context(), testProviderUserID, testProviderOrgID, req)
			require.ErrorIs(t, err, ErrTeamEmailProviderValidation)
			assert.ErrorContains(t, err, field)
		})
	}
}
