package services

import (
	"context"
	"encoding/json"
	"log/slog"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/vibexp/vibexp/internal/models"
	"github.com/vibexp/vibexp/internal/repositories"
)

func (e emailTiers) teamService(overrides TeamOverrideChecker) *TeamEmailProviderService {
	return NewTeamEmailProviderService(TeamEmailProviderServiceDeps{
		Repo: e.teams, OrgRepo: e.orgs, InstanceRepo: e.instance, Overrides: overrides, Enc: e.enc,
		Config: localDevProviderConfig(), Authz: permissiveProviderAuthz{}, Logger: slog.New(slog.DiscardHandler),
	})
}

// With overrides off a team may only remove its provider.
func TestTeamEmailProvider_OverridesOff(t *testing.T) {
	tiers := newEmailTiers(t)
	svc := tiers.teamService(stubOverrides(false))

	_, err := svc.Upsert(t.Context(), testProviderUserID, testProviderTeamID, validSMTPRequest())
	require.ErrorIs(t, err, ErrTeamOverrideNotAllowed)
	_, err = svc.Test(t.Context(), testProviderUserID, testProviderTeamID,
		models.TestTeamEmailProviderRequest{UpsertTeamEmailProviderRequest: validSMTPRequest()})
	require.ErrorIs(t, err, ErrTeamOverrideNotAllowed)

	tiers.teams.EXPECT().Delete(mock.Anything, testProviderTeamID).Return(nil)
	require.NoError(t, svc.Delete(t.Context(), testProviderUserID, testProviderTeamID))
}

func TestTeamEmailProvider_NoPolicyFailsClosed(t *testing.T) {
	svc := newEmailTiers(t).teamService(nil)
	_, err := svc.Upsert(t.Context(), testProviderUserID, testProviderTeamID, validSMTPRequest())
	require.ErrorIs(t, err, errTeamOverridesNotConfigured)
}

func TestTeamEmailProvider_GetEffective_Inherited(t *testing.T) {
	tiers := newEmailTiers(t)
	tiers.teams.EXPECT().GetByTeamID(mock.Anything, testProviderTeamID).
		Return(nil, repositories.ErrTeamEmailProviderNotFound)
	tiers.orgs.EXPECT().Get(mock.Anything, testProviderOrgID).Return(storedOrganizationProvider(t, tiers.enc), nil)

	got, err := tiers.teamService(stubOverrides(true)).GetEffective(t.Context(), testProviderUserID, testProviderTeamID)

	require.NoError(t, err)
	assert.False(t, got.Configured)
	assert.Equal(t, "organization", got.Source)
	assert.Equal(t, "hello@org.test", got.EffectiveFromAddress)
	assert.True(t, got.TeamOverrideAllowed)

	// A team learns who the mail comes from and nothing else.
	encoded, err := json.Marshal(got)
	require.NoError(t, err)
	assert.JSONEq(t, `{"configured":false,"source":"organization","effective_from_address":"hello@org.test",
		"provider_type":null,"has_credential":false,"team_override_allowed":true,
		"organization_defaults":{"from_address":"hello@org.test","from_name":"Acme","reply_to":null}}`, string(encoded))
}

// A row that is not in effect stays visible, but source says what really sends.
func TestTeamEmailProvider_GetEffective_OwnRowNotInEffect(t *testing.T) {
	tiers := newEmailTiers(t)
	tiers.teams.EXPECT().GetByTeamID(mock.Anything, testProviderTeamID).Return(storedTeamProvider(t, tiers.enc), nil)
	tiers.orgs.EXPECT().Get(mock.Anything, testProviderOrgID).
		Return(nil, repositories.ErrOrganizationEmailProviderNotFound)
	tiers.instance.EXPECT().Get(mock.Anything).Return(storedInstanceSMTPRow("noreply@instance.test"), nil)

	got, err := tiers.teamService(stubOverrides(false)).GetEffective(t.Context(), testProviderUserID, testProviderTeamID)

	require.NoError(t, err)
	assert.True(t, got.Configured)
	assert.Equal(t, "hello@acme.test", *got.FromAddress)
	assert.Equal(t, "instance", got.Source)
	assert.Equal(t, "noreply@instance.test", got.EffectiveFromAddress)
	assert.False(t, got.TeamOverrideAllowed)
	assert.Nil(t, got.OrganizationDefaults)
}

func TestTeamEmailProvider_GetEffective_UnreadablePolicyIsAnError(t *testing.T) {
	tiers := newEmailTiers(t)
	tiers.teams.EXPECT().GetByTeamID(mock.Anything, testProviderTeamID).
		Return(nil, repositories.ErrTeamEmailProviderNotFound)
	_, err := tiers.teamService(unreadableOverrides{}).GetEffective(t.Context(), testProviderUserID, testProviderTeamID)
	require.Error(t, err)
}

func TestTeamEmailProvider_Upsert_StoredSecretStaysWithItsDestination(t *testing.T) {
	for name, change := range newDestinations {
		t.Run(name, func(t *testing.T) {
			tiers := newEmailTiers(t)
			tiers.teams.EXPECT().GetByTeamID(mock.Anything, testProviderTeamID).Return(&models.TeamEmailProvider{
				TeamID: testProviderTeamID, ProviderType: EmailProviderTypeSMTP, SecretEncrypted: "ciphertext",
				Settings: json.RawMessage(`{"host":"localhost","port":"587","username":"mailer@example.com"}`),
			}, nil)
			req := validSMTPRequest()
			change(&req)
			req.Secret = nil

			_, err := tiers.teamService(stubOverrides(true)).
				Upsert(t.Context(), testProviderUserID, testProviderTeamID, req)

			assertSecretFieldError(t, err)
		})
	}
}

func TestTeamEmailProvider_Upsert_ReportsTheOrganization(t *testing.T) {
	tiers := newEmailTiers(t)
	tiers.teams.EXPECT().GetByTeamID(mock.Anything, testProviderTeamID).
		Return(nil, repositories.ErrTeamEmailProviderNotFound)
	tiers.orgs.EXPECT().Get(mock.Anything, testProviderOrgID).Return(storedOrganizationProvider(t, tiers.enc), nil)
	tiers.teams.EXPECT().Upsert(mock.Anything, mock.Anything).Return(nil)

	got, err := tiers.teamService(stubOverrides(true)).
		Upsert(t.Context(), testProviderUserID, testProviderTeamID, validSMTPRequest())

	require.NoError(t, err)
	assert.Equal(t, "team", got.Source)
	assert.True(t, got.TeamOverrideAllowed)
	require.NotNil(t, got.OrganizationDefaults)
	assert.Equal(t, "hello@org.test", got.OrganizationDefaults.FromAddress)
}

// overridesTurnedOff passes the check and is off when the policy is read again.
type overridesTurnedOff struct{ stubOverrides }

func (overridesTurnedOff) AuthorizeTeamWrite(context.Context, string, models.OrganizationSettingGroup) error {
	return nil
}

func TestTeamEmailProvider_Upsert_PolicyChangesMeanwhile(t *testing.T) {
	tiers := newEmailTiers(t)
	tiers.teams.EXPECT().GetByTeamID(mock.Anything, testProviderTeamID).
		Return(nil, repositories.ErrTeamEmailProviderNotFound)
	tiers.orgs.EXPECT().Get(mock.Anything, testProviderOrgID).
		Return(nil, repositories.ErrOrganizationEmailProviderNotFound)

	_, err := tiers.teamService(overridesTurnedOff{}).
		Upsert(t.Context(), testProviderUserID, testProviderTeamID, validSMTPRequest())

	require.ErrorIs(t, err, ErrTeamOverrideNotAllowed)
}
