//go:build integration

package postgres

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/pem"
	"log/slog"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/vibexp/vibexp/internal/config"
	"github.com/vibexp/vibexp/internal/models"
	"github.com/vibexp/vibexp/internal/repositories"
	"github.com/vibexp/vibexp/internal/services"
)

// TestIntegrationOrganizationGitHubApp_MoveEndToEnd proves all 6 #1998
// acceptance criteria against real Postgres: transactional move of registration
// + installation, unchanged webhook delivery acceptance, preview listing other
// teams' affected projects (excluding private workspaces), Team A sync + Team B
// access, private workspace refusal before and after switch, cache eviction,
// and refusing a second move while the organization already has an App.
func TestIntegrationOrganizationGitHubApp_MoveEndToEnd(t *testing.T) {
	resetIntegrationTables(t)
	ctx := context.Background()
	db := integrationDB
	logger := slog.New(slog.DiscardHandler)

	orgs := NewOrganizationRepository(db)
	org, err := orgs.GetDefault(ctx)
	require.NoError(t, err)

	owner := createOrgTestUser(t, "gh-move-owner")
	_, err = db.ExecContext(ctx,
		`UPDATE organization_members SET role = 'owner' WHERE organization_id = $1 AND user_id = $2`,
		org.ID, owner.ID,
	)
	require.NoError(t, err)

	var teamA, teamB, teamC, privWS string
	require.NoError(t, db.QueryRowContext(ctx,
		`INSERT INTO teams (name, slug, owner_id, organization_id, is_personal)
		 VALUES ('GH Source A', 'gh-src-a', $1, $2, false) RETURNING id`, owner.ID, org.ID,
	).Scan(&teamA))
	require.NoError(t, db.QueryRowContext(ctx,
		`INSERT INTO teams (name, slug, owner_id, organization_id, is_personal)
		 VALUES ('GH Shared B', 'gh-sh-b', $1, $2, false) RETURNING id`, owner.ID, org.ID,
	).Scan(&teamB))
	require.NoError(t, db.QueryRowContext(ctx,
		`INSERT INTO teams (name, slug, owner_id, organization_id, is_personal)
		 VALUES ('GH Other C', 'gh-oth-c', $1, $2, false) RETURNING id`, owner.ID, org.ID,
	).Scan(&teamC))
	require.NoError(t, db.QueryRowContext(ctx,
		`INSERT INTO teams (name, slug, owner_id, organization_id, is_personal)
		 VALUES ('Private WS', 'gh-priv-ws', $1, $2, true) RETURNING id`, owner.ID, org.ID,
	).Scan(&privWS))
	var origOverrides string
	require.NoError(t, db.QueryRowContext(ctx,
		`SELECT allow_team_overrides::text FROM organizations WHERE id = $1`, org.ID,
	).Scan(&origOverrides))

	t.Cleanup(func() {
		cctx := context.Background()
		_, _ = db.ExecContext(cctx, `DELETE FROM github_app_configs WHERE organization_id = $1`, org.ID)
		_, _ = db.ExecContext(cctx, `UPDATE organizations SET allow_team_overrides = $2::jsonb WHERE id = $1`,
			org.ID, origOverrides)
	})

	// Allow overrides before switch so team Apps are initially active.
	_, err = db.ExecContext(ctx,
		`UPDATE organizations SET allow_team_overrides = '{"github": true}' WHERE id = $1`, org.ID,
	)
	require.NoError(t, err)

	enc, err := services.NewEncryptionService("0123456789abcdef0123456789abcdef")
	require.NoError(t, err)
	rsaKey, err := rsa.GenerateKey(rand.Reader, 2048)
	require.NoError(t, err)
	pemStr := string(pem.EncodeToMemory(&pem.Block{
		Type:  "RSA PRIVATE KEY",
		Bytes: x509.MarshalPKCS1PrivateKey(rsaKey),
	}))
	encPEM, err := enc.Encrypt(pemStr)
	require.NoError(t, err)
	encSecret, err := enc.Encrypt("gh-secret")
	require.NoError(t, err)
	encWebhookSecret, err := enc.Encrypt("wh-secret-move")
	require.NoError(t, err)
	encToken, err := enc.Encrypt("inst-token")
	require.NoError(t, err)

	// Seed Team A, Team C, and Private Workspace Apps + Team A installation + linked projects.
	var appA, appC string
	require.NoError(t, db.QueryRowContext(ctx,
		`INSERT INTO github_app_configs (
			team_id, user_id, app_id, app_slug, client_id,
			private_key_encrypted, client_secret_encrypted, webhook_secret_encrypted, webhook_token)
		 VALUES ($1, $2, '1001', 'team-a-app', 'Iv1.a', $3, $4, $5, 'tok-team-a-move') RETURNING id`,
		teamA, owner.ID, encPEM, encSecret, encWebhookSecret,
	).Scan(&appA))
	_, err = db.ExecContext(ctx,
		`INSERT INTO github_installations (
			team_id, app_config_id, installation_id, account_login, account_type,
			target_type, encrypted_access_token, token_expires_at, permissions, events)
		 VALUES ($1, $2, 55001, 'acme-a', 'Organization', 'Organization', $3, NOW() + interval '1 day', '{}', '{}')`,
		teamA, appA, encToken,
	)
	require.NoError(t, err)

	require.NoError(t, db.QueryRowContext(ctx,
		`INSERT INTO github_app_configs (
			team_id, user_id, app_id, app_slug, client_id,
			private_key_encrypted, client_secret_encrypted, webhook_secret_encrypted, webhook_token)
		 VALUES ($1, $2, '1003', 'team-c-app', 'Iv1.c', $3, $4, $5, 'tok-team-c-move') RETURNING id`,
		teamC, owner.ID, encPEM, encSecret, encWebhookSecret,
	).Scan(&appC))
	_, err = db.ExecContext(ctx,
		`INSERT INTO github_app_configs (
			team_id, user_id, app_id, app_slug, client_id,
			private_key_encrypted, client_secret_encrypted, webhook_secret_encrypted, webhook_token)
		 VALUES ($1, $2, '1004', 'priv-app', 'Iv1.p', $3, $4, $5, 'tok-priv-move')`,
		privWS, owner.ID, encPEM, encSecret, encWebhookSecret,
	)
	require.NoError(t, err)

	_, err = db.ExecContext(ctx,
		`INSERT INTO projects (team_id, user_id, name, slug, git_url)
		 VALUES ($1, $2, 'Proj A', 'proj-a', 'https://github.com/acme-a/repo-a'),
		        ($3, $2, 'Proj C', 'proj-c', 'https://github.com/acme-c/repo-c'),
		        ($4, $2, 'Proj Priv', 'proj-priv', 'https://github.com/priv/repo-p')`,
		teamA, owner.ID, teamC, privWS,
	)
	require.NoError(t, err)

	appRepo := NewGitHubAppConfigRepository(db)
	instRepo := NewGitHubInstallationRepository(db.DB, logger)
	teamsRepo := NewTeamRepository(db)
	orgAuthz := services.NewOrganizationAuthorizationService(orgs, nil)
	overrides := services.NewTeamOverridePolicyService(orgs, orgAuthz, nil, logger)
	clients := services.NewGitHubAppClientResolver(appRepo, overrides, enc, logger)

	cfg := &config.Config{Frontend: config.FrontendConfig{BaseURL: "https://vibexp.test"}}
	orgGHSvc := services.NewOrganizationGitHubAppService(services.OrganizationGitHubAppServiceDeps{
		AppRepo: appRepo, InstallationRepo: instRepo, Teams: teamsRepo, Clients: clients,
		Enc: enc, Authz: orgAuthz, Config: cfg, Logger: logger,
	})
	cfgSvc := services.NewGitHubAppConfigService(appRepo, enc, nil, overrides, clients, cfg.Frontend.BaseURL)
	teamGHSvc := services.NewGitHubAppService(services.GitHubAppServiceDeps{
		InstallationRepo: instRepo, ProjectRepo: NewProjectRepository(db),
		Clients: clients, EncryptionSvc: enc, Overrides: overrides, Logger: logger,
	})

	// 1. Preview before move lists Team C's affected project and excludes Private WS (AC3).
	preview, err := orgGHSvc.GetMigrationPreview(ctx, owner.ID, org.ID, teamA)
	require.NoError(t, err)
	assert.False(t, preview.OrganizationHasApp)
	assert.True(t, preview.Installed)
	assert.Equal(t, "acme-a", preview.AccountLogin)
	assert.GreaterOrEqual(t, preview.SharedTeamsCount, 3)
	require.Len(t, preview.AffectedProjects, 1)
	assert.Equal(t, "Proj C", preview.AffectedProjects[0].ProjectName)
	assert.Equal(t, teamC, preview.AffectedProjects[0].TeamID)

	// 2. Warm client cache for Team A before move (AC5).
	oldResolved, err := clients.Resolve(ctx, models.TeamGitHubAppOwner(teamA))
	require.NoError(t, err)
	assert.Equal(t, appA, oldResolved.AppConfigID)

	// 3. Move Team A's App + installation to the organization in one transaction.
	moved, err := orgGHSvc.MoveFromTeam(ctx, owner.ID, org.ID, teamA)
	require.NoError(t, err)
	assert.Equal(t, appA, moved.App.ID)
	assert.Equal(t, org.ID, moved.App.OrganizationID)
	assert.Equal(t, "https://vibexp.test/api/v1/webhooks/github/tok-team-a-move", moved.App.WebhookURL)
	assert.True(t, moved.Installation.Installed)
	assert.Equal(t, int64(55001), moved.Installation.InstallationID)

	// 4. Old owner has no App/installation; cached client is not reused (AC5).
	_, err = clients.Resolve(ctx, models.TeamGitHubAppOwner(teamA))
	require.ErrorIs(t, err, services.ErrGitHubAppNotConfigured)
	newResolved, err := clients.Resolve(ctx, models.OrganizationGitHubAppOwner(org.ID))
	require.NoError(t, err)
	assert.Equal(t, appA, newResolved.AppConfigID)
	assert.NotSame(t, oldResolved.Client, newResolved.Client)

	// 5. Team A and Team B both resolve to the moved Organization App (AC1).
	for _, tid := range []string{teamA, teamB} {
		status, statusErr := teamGHSvc.GetInstallationStatus(ctx, tid)
		require.NoError(t, statusErr)
		assert.True(t, status.Installed)
		assert.Equal(t, int64(55001), status.InstallationID)
		require.NotNil(t, status.Source)
		assert.Equal(t, models.SettingSourceOrganization, *status.Source)
	}

	// 6. Webhook delivery right after move is resolved and accepted (AC2).
	target, err := cfgSvc.ResolveWebhookToken(ctx, "tok-team-a-move")
	require.NoError(t, err)
	assert.Equal(t, appA, target.AppConfigID)
	assert.Equal(t, org.ID, target.Owner.OrganizationID)
	assert.Equal(t, "wh-secret-move", target.WebhookSecret)
	require.NoError(t, teamGHSvc.HandleWebhookEvent(ctx, target.AppConfigID, "installation", 55001, "suspend"))
	orgInst, err := instRepo.GetByOrganizationID(ctx, org.ID)
	require.NoError(t, err)
	assert.NotNil(t, orgInst.SuspendedAt, "webhook mutated the moved organization installation")

	// 7. Second move while org already has an App is refused; Team C stays untouched.
	_, err = orgGHSvc.MoveFromTeam(ctx, owner.ID, org.ID, teamC)
	require.ErrorIs(t, err, services.ErrGitHubAppConfigExists)
	stillTeamC, err := appRepo.GetByTeamID(ctx, teamC)
	require.NoError(t, err)
	assert.Equal(t, appC, stillTeamC.ID)

	// 8. Private workspace cannot use org App before OR after switching github=false (AC4).
	_, err = appRepo.GetByTeamID(ctx, privWS)
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, `DELETE FROM github_app_configs WHERE team_id = $1`, privWS)
	require.NoError(t, err)
	privBefore, err := teamGHSvc.GetInstallationStatus(ctx, privWS)
	require.NoError(t, err)
	assert.False(t, privBefore.Installed)
	assert.False(t, privBefore.InheritsOrganizationApp)

	_, err = db.ExecContext(ctx,
		`UPDATE organizations SET allow_team_overrides = '{"github": false}' WHERE id = $1`, org.ID,
	)
	require.NoError(t, err)
	privAfter, err := teamGHSvc.GetInstallationStatus(ctx, privWS)
	require.NoError(t, err)
	assert.False(t, privAfter.Installed)
	assert.False(t, privAfter.TeamOverrideAllowed)
	_, err = teamGHSvc.GetRepositories(ctx, privWS, owner.ID, 1)
	require.ErrorIs(t, err, services.ErrGitHubUnavailableForPrivateWorkspace)
	_, err = instRepo.GetByTeamID(ctx, teamA)
	require.ErrorIs(t, err, repositories.ErrGitHubInstallationNotFound)

	// 9. Deleting the org App and moving Team C (which has NO installation) succeeds cleanly,
	// and repo-level tenancy check rejects a private workspace directly.
	require.NoError(t, orgGHSvc.DeleteApp(ctx, owner.ID, org.ID))
	_, _, err = appRepo.MoveTeamAppToOrganization(ctx, privWS, org.ID)
	require.ErrorIs(t, err, repositories.ErrTeamNotFound)

	movedC, err := orgGHSvc.MoveFromTeam(ctx, owner.ID, org.ID, teamC)
	require.NoError(t, err)
	assert.Equal(t, appC, movedC.App.ID)
	assert.False(t, movedC.Installation.Installed)
}
