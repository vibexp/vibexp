//go:build integration

package postgres

import (
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/vibexp/vibexp/internal/config"
	"github.com/vibexp/vibexp/internal/models"
	"github.com/vibexp/vibexp/internal/services"
)

// TestIntegrationOrganizationCopyProviders_EndToEnd verifies #1997 against real
// Postgres: copying Team A's model providers and SMTP email provider (with
// encrypted keys and SMTP TLS mode) stores them on the organization, leaves
// Team A's rows intact, reports duplicates on repeat copy, answers a live model
// listing without re-entering the API key, and resolves them for Team B.
func TestIntegrationOrganizationCopyProviders_EndToEnd(t *testing.T) {
	resetIntegrationTables(t)
	ctx := context.Background()
	db := integrationDB
	logger := slog.New(slog.DiscardHandler)

	orgs := NewOrganizationRepository(db)
	org, err := orgs.GetDefault(ctx)
	require.NoError(t, err)

	owner := createOrgTestUser(t, "copy-providers-owner")
	_, err = db.ExecContext(ctx,
		`UPDATE organization_members SET role = 'owner' WHERE organization_id = $1 AND user_id = $2`,
		org.ID, owner.ID,
	)
	require.NoError(t, err)

	var teamA, teamB string
	require.NoError(t, db.QueryRowContext(ctx,
		`INSERT INTO teams (name, slug, owner_id, organization_id, is_personal)
		 VALUES ('Copy Prov A', 'copy-prov-a', $1, $2, false) RETURNING id`, owner.ID, org.ID,
	).Scan(&teamA))
	require.NoError(t, db.QueryRowContext(ctx,
		`INSERT INTO teams (name, slug, owner_id, organization_id, is_personal)
		 VALUES ('Copy Prov B', 'copy-prov-b', $1, $2, false) RETURNING id`, owner.ID, org.ID,
	).Scan(&teamB))
	t.Cleanup(func() {
		cctx := context.Background()
		_, _ = db.ExecContext(cctx, `DELETE FROM model_providers WHERE organization_id = $1`, org.ID)
		_, _ = db.ExecContext(cctx, `DELETE FROM organization_email_providers WHERE organization_id = $1`, org.ID)
	})

	enc, err := services.NewEncryptionService("0123456789abcdef0123456789abcdef")
	require.NoError(t, err)
	const modelSecret = "sk-integration-model-secret"
	const emailSecret = "smtp-integration-password"
	sealedModelKey, err := enc.Encrypt(modelSecret)
	require.NoError(t, err)
	sealedEmailKey, err := enc.Encrypt(emailSecret)
	require.NoError(t, err)

	var gotAuth string
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		w.Header().Set("Content-Type", "application/json")
		if _, writeErr := w.Write([]byte(`{"data":[{"id":"gpt-4o","owned_by":"org"}]}`)); writeErr != nil {
			t.Errorf("write upstream mock response: %v", writeErr)
		}
	}))
	defer upstream.Close()

	_, err = db.ExecContext(ctx,
		`INSERT INTO model_providers (
			user_id, team_id, name, provider_type, model, base_url, api_key_encrypted, is_default, configuration)
		 VALUES ($1, $2, 'Team Default LLM', 'openai_compatible', 'gpt-4o', $3, $4, true, '{}')`,
		owner.ID, teamA, upstream.URL, sealedModelKey,
	)
	require.NoError(t, err)
	_, err = db.ExecContext(ctx,
		`INSERT INTO team_email_providers (
			team_id, provider_type, settings, secret_encrypted, from_address)
		 VALUES ($1, 'smtp', $2, $3, 'team@acme.test')`,
		teamA, `{"host":"127.0.0.1","port":"2525","username":"relay","tls_mode":"starttls"}`,
		sealedEmailKey,
	)
	require.NoError(t, err)

	cfg := &config.Config{Frontend: config.FrontendConfig{BaseURL: "http://localhost:5173"}}
	orgAuthz := services.NewOrganizationAuthorizationService(orgs, nil)
	teamsRepo := NewTeamRepository(db)
	mpRepo := NewModelProviderRepository(db)
	orgEmailRepo := NewOrganizationEmailProviderRepository(db)
	teamEmailRepo := NewTeamEmailProviderRepository(db)
	instanceEmailRepo := NewInstanceEmailProviderRepository(db)
	overrides := services.NewTeamOverridePolicyService(orgs, orgAuthz, nil, logger)

	mpSvc := services.NewOrganizationModelProviderService(mpRepo, teamsRepo, enc, cfg, orgAuthz, nil)
	emailSvc := services.NewOrganizationEmailProviderService(services.OrganizationEmailProviderServiceDeps{
		Repo: orgEmailRepo, TeamRepo: teamEmailRepo, Teams: teamsRepo,
		InstanceRepo: instanceEmailRepo, UserRepo: NewUserRepository(db),
		Enc: enc, Config: cfg, Authz: orgAuthz, Logger: logger,
	})

	// 1. Copy model providers from Team A -> Org.
	copyMP, err := mpSvc.CopyFromTeam(ctx, owner.ID, org.ID, services.CopyOrganizationModelProvidersInput{
		OrganizationSettingsCopyInput: services.OrganizationSettingsCopyInput{SourceTeamID: teamA},
	})
	require.NoError(t, err)
	require.Len(t, copyMP.Copied, 1)
	assert.True(t, copyMP.Copied[0].IsDefault)
	assert.True(t, copyMP.Copied[0].HasAPIKey)

	// Repeat copy reports already_exists instead of duplicating.
	repeatMP, err := mpSvc.CopyFromTeam(ctx, owner.ID, org.ID, services.CopyOrganizationModelProvidersInput{
		OrganizationSettingsCopyInput: services.OrganizationSettingsCopyInput{SourceTeamID: teamA},
	})
	require.NoError(t, err)
	assert.Empty(t, repeatMP.Copied)
	require.Len(t, repeatMP.Skipped, 1)
	assert.Equal(t, models.SkippedModelProviderReasonAlreadyExists, repeatMP.Skipped[0].Reason)

	// Copied org provider answers ListModels without re-entering the API key.
	listed, err := mpSvc.ListModels(ctx, owner.ID, org.ID, models.ListProviderModelsRequest{
		ProviderID:   copyMP.Copied[0].ID,
		ProviderType: services.ProviderTypeOpenAICompatible,
		BaseURL:      upstream.URL,
	})
	require.NoError(t, err)
	assert.True(t, listed.Supported)
	assert.Equal(t, "Bearer "+modelSecret, gotAuth)

	// Team A's own row remains untouched, and Team B resolves the copied org default.
	teamACount, err := mpRepo.Count(ctx, teamA)
	require.NoError(t, err)
	assert.Equal(t, 1, teamACount)
	resolver := services.NewModelProviderResolver(mpRepo, overrides)
	teamBDefault, err := resolver.Resolve(ctx, teamB, "")
	require.NoError(t, err)
	assert.Equal(t, copyMP.Copied[0].ID, teamBDefault.ID)
	require.NotNil(t, teamBDefault.OrganizationID)
	assert.Equal(t, org.ID, *teamBDefault.OrganizationID)

	// 2. Copy email provider from Team A -> Org (preserving tls_mode=starttls and encrypted secret).
	copyEmail, err := emailSvc.CopyFromTeam(ctx, owner.ID, org.ID, services.OrganizationSettingsCopyInput{
		SourceTeamID: teamA,
	})
	require.NoError(t, err)
	require.NotNil(t, copyEmail.Settings)
	require.NotNil(t, copyEmail.Settings.SMTP)
	assert.Equal(t, "starttls", copyEmail.Settings.SMTP.TLSMode)
	assert.Equal(t, "team@acme.test", copyEmail.EffectiveFromAddress)

	// Team A's row remains untouched, and Team B inherits the copied org email provider.
	teamARow, err := teamEmailRepo.GetByTeamID(ctx, teamA)
	require.NoError(t, err)
	assert.Equal(t, "team@acme.test", teamARow.FromAddress)

	orgRow, err := orgEmailRepo.Get(ctx, org.ID)
	require.NoError(t, err)
	decryptedEmailSecret, err := enc.Decrypt(orgRow.SecretEncrypted)
	require.NoError(t, err)
	assert.Equal(t, emailSecret, decryptedEmailSecret)

	// Team B resolves the organization's copied email provider via TeamEmailProviderService.GetEffective.
	teamEmailSvc := services.NewTeamEmailProviderService(services.TeamEmailProviderServiceDeps{
		Repo: teamEmailRepo, InstanceRepo: instanceEmailRepo, OrgRepo: orgEmailRepo,
		Overrides: overrides, UserRepo: NewUserRepository(db), Enc: enc, Config: cfg, Logger: logger,
	})
	effB, err := teamEmailSvc.GetEffective(ctx, owner.ID, teamB)
	require.NoError(t, err)
	assert.Equal(t, string(models.SettingSourceOrganization), effB.Source)
	assert.Equal(t, "team@acme.test", effB.EffectiveFromAddress)

	// Repeat without replace fails 409; with replace succeeds.
	_, err = emailSvc.CopyFromTeam(ctx, owner.ID, org.ID, services.OrganizationSettingsCopyInput{
		SourceTeamID: teamA, Replace: false,
	})
	require.ErrorIs(t, err, services.ErrOrganizationSettingAlreadyExists)
	_, err = emailSvc.CopyFromTeam(ctx, owner.ID, org.ID, services.OrganizationSettingsCopyInput{
		SourceTeamID: teamA, Replace: true,
	})
	require.NoError(t, err)
}
