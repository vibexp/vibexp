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

	"github.com/vibexp/vibexp/internal/external/implementations"
	"github.com/vibexp/vibexp/internal/models"
	"github.com/vibexp/vibexp/internal/repositories"
	repomocks "github.com/vibexp/vibexp/internal/repositories/mocks"
)

func storedOrganizationProvider(t *testing.T, enc EncryptionServiceInterface) *models.OrganizationEmailProvider {
	t.Helper()
	ciphertext, err := enc.Encrypt("organization-key")
	require.NoError(t, err)
	name := "Acme"
	return &models.OrganizationEmailProvider{
		OrganizationID: testProviderOrgID, ProviderType: EmailProviderTypeMailgun,
		Settings: json.RawMessage(`{"domain":"mg.org.test"}`), SecretEncrypted: ciphertext,
		FromAddress: "hello@org.test", FromName: &name,
	}
}

type emailTiers struct {
	teams    *repomocks.MockTeamEmailProviderRepository
	orgs     *repomocks.MockOrganizationEmailProviderRepository
	instance *repomocks.MockInstanceEmailProviderRepository
	enc      EncryptionServiceInterface
}

func newEmailTiers(t *testing.T) emailTiers {
	t.Helper()
	enc, err := NewEncryptionService(testEncryptionKey)
	require.NoError(t, err)
	return emailTiers{
		teams:    repomocks.NewMockTeamEmailProviderRepository(t),
		orgs:     repomocks.NewMockOrganizationEmailProviderRepository(t),
		instance: repomocks.NewMockInstanceEmailProviderRepository(t),
		enc:      enc,
	}
}

func (e emailTiers) resolver(overrides TeamOverrideChecker) EmailSenderResolver {
	return NewEmailSenderResolver(EmailSenderResolverDeps{
		Teams: e.teams, Organizations: e.orgs, Instance: e.instance, Overrides: overrides,
		Enc: e.enc, Logger: slog.New(slog.DiscardHandler),
	})
}

// emailTierCase is one row of TestEmailSenderResolver_TeamTiers: which tiers
// hold a provider, whether team overrides are allowed, and the sender expected.
type emailTierCase struct {
	name            string
	allowed         stubOverrides
	team, org       bool
	wantSource      string
	wantFromAddress string
}

// expectReads arms exactly the tier reads tt's resolution should make. A tier
// left unarmed has no expectation, so reading it fails the test.
func (e emailTiers) expectReads(t *testing.T, tt emailTierCase) {
	t.Helper()
	if bool(tt.allowed) {
		call := e.teams.EXPECT().GetByTeamID(mock.Anything, testProviderTeamID)
		if tt.team {
			call.Return(storedTeamProvider(t, e.enc), nil)
		} else {
			call.Return(nil, repositories.ErrTeamEmailProviderNotFound)
		}
	}
	if tt.wantSource != EmailSenderSourceTeam {
		call := e.orgs.EXPECT().Get(mock.Anything, testProviderOrgID)
		if tt.org {
			call.Return(storedOrganizationProvider(t, e.enc), nil)
		} else {
			call.Return(nil, repositories.ErrOrganizationEmailProviderNotFound)
		}
	}
	if tt.wantSource == EmailSenderSourceInstance {
		e.instance.EXPECT().Get(mock.Anything).Return(storedInstanceSMTPRow("noreply@instance.test"), nil)
	}
}

// The mocks have no expectation for a tier that must not be read, so reading it
// fails the test.
func TestEmailSenderResolver_TeamTiers(t *testing.T) {
	tests := []emailTierCase{
		{"the team's own when allowed", true, true, false, EmailSenderSourceTeam, "hello@acme.test"},
		{"the organization's for a team without one", true, false, true, EmailSenderSourceOrganization, "hello@org.test"},
		{"the organization's while overrides are off", false, true, true, EmailSenderSourceOrganization, "hello@org.test"},
		{"the instance's when nobody has one", true, false, false, EmailSenderSourceInstance, "noreply@instance.test"},
		{"the instance's while overrides are off", false, true, false, EmailSenderSourceInstance, "noreply@instance.test"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tiers := newEmailTiers(t)
			tiers.expectReads(t, tt)

			sender, err := tiers.resolver(tt.allowed).Resolve(t.Context(), testProviderTeamID)

			require.NoError(t, err)
			assert.Equal(t, tt.wantSource, sender.Source)
			assert.Equal(t, tt.wantFromAddress, sender.FromAddress)
			assert.Equal(t, tt.wantSource == EmailSenderSourceOrganization, sender.OrganizationID == testProviderOrgID)
		})
	}
}

// deletedTeam is the policy of a team that does not exist any more.
type deletedTeam struct{ stubOverrides }

func (deletedTeam) ForTeam(context.Context, string) (*models.OrganizationTeamOverridePolicy, error) {
	return nil, repositories.ErrTeamNotFound
}

func TestEmailSenderResolver_DeletedTeamUsesTheInstance(t *testing.T) {
	tiers := newEmailTiers(t)
	tiers.instance.EXPECT().Get(mock.Anything).Return(storedInstanceSMTPRow("noreply@instance.test"), nil)

	sender, err := tiers.resolver(deletedTeam{}).Resolve(t.Context(), testProviderTeamID)

	require.NoError(t, err)
	assert.Equal(t, EmailSenderSourceInstance, sender.Source)
}

// Mail is never sent from another tier's address because one could not be read.
func TestEmailSenderResolver_FailsRatherThanFallBack(t *testing.T) {
	broken := errors.New("db down")
	t.Run("policy", func(t *testing.T) {
		_, err := newEmailTiers(t).resolver(unreadableOverrides{}).Resolve(t.Context(), testProviderTeamID)
		require.Error(t, err)
	})
	t.Run("no policy wired", func(t *testing.T) {
		_, err := newEmailTiers(t).resolver(nil).Resolve(t.Context(), testProviderTeamID)
		require.ErrorIs(t, err, errTeamOverridesNotConfigured)
	})
	t.Run("team row", func(t *testing.T) {
		tiers := newEmailTiers(t)
		tiers.teams.EXPECT().GetByTeamID(mock.Anything, testProviderTeamID).Return(nil, broken)
		_, err := tiers.resolver(stubOverrides(true)).Resolve(t.Context(), testProviderTeamID)
		require.ErrorIs(t, err, broken)
	})
	t.Run("organization row", func(t *testing.T) {
		tiers := newEmailTiers(t)
		tiers.orgs.EXPECT().Get(mock.Anything, testProviderOrgID).Return(nil, broken)
		_, err := tiers.resolver(stubOverrides(false)).Resolve(t.Context(), testProviderTeamID)
		require.ErrorIs(t, err, broken)
	})
	t.Run("organization secret", func(t *testing.T) {
		tiers := newEmailTiers(t)
		row := storedOrganizationProvider(t, tiers.enc)
		row.SecretEncrypted = "not ciphertext"
		tiers.orgs.EXPECT().Get(mock.Anything, testProviderOrgID).Return(row, nil)
		_, err := tiers.resolver(nil).ResolveForOrganization(t.Context(), testProviderOrgID)
		require.ErrorContains(t, err, "decrypt")
	})
	t.Run("organization settings", func(t *testing.T) {
		tiers := newEmailTiers(t)
		row := storedOrganizationProvider(t, tiers.enc)
		row.ProviderType = "pigeon"
		tiers.orgs.EXPECT().Get(mock.Anything, testProviderOrgID).Return(row, nil)
		_, err := tiers.resolver(nil).ResolveForOrganization(t.Context(), testProviderOrgID)
		require.ErrorContains(t, err, "unsupported email provider type")
	})
}

func TestEmailSenderResolver_ResolveForOrganization(t *testing.T) {
	tiers := newEmailTiers(t)
	tiers.orgs.EXPECT().Get(mock.Anything, testProviderOrgID).Return(storedOrganizationProvider(t, tiers.enc), nil).Once()
	resolver := tiers.resolver(nil)

	sender, err := resolver.ResolveForOrganization(t.Context(), testProviderOrgID)

	require.NoError(t, err)
	assert.Equal(t, "Acme", sender.FromName)
	assert.Empty(t, sender.TeamID)
	assert.Equal(t, "mailgun", implementations.ProviderLabel(sender.Provider))

	// The outcome lands on the organization's row.
	failure := errors.New("rejected")
	tiers.orgs.EXPECT().RecordSendResult(mock.Anything, testProviderOrgID, failure, mock.Anything).Return(nil).Once()
	require.NoError(t, resolver.RecordSendOutcome(t.Context(), sender, failure))

	tiers.orgs.EXPECT().Get(mock.Anything, testProviderOrgID).
		Return(nil, repositories.ErrOrganizationEmailProviderNotFound).Once()
	tiers.instance.EXPECT().Get(mock.Anything).Return(nil, repositories.ErrInstanceEmailProviderNotFound)
	sender, err = resolver.ResolveForOrganization(t.Context(), testProviderOrgID)
	require.NoError(t, err)
	assert.Equal(t, EmailSenderSourceInstance, sender.Source)
}
