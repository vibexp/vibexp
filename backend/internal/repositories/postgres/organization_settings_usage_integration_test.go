//go:build integration

package postgres

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestIntegrationOrganizationSettingsUsage_GetSnapshot(t *testing.T) {
	resetIntegrationTables(t)

	ctx := context.Background()
	db := integrationDB
	repo := NewOrganizationSettingsUsageRepository(db)

	mustExec := func(query string, args ...any) {
		t.Helper()
		_, err := db.ExecContext(ctx, query, args...)
		require.NoError(t, err)
	}

	// Create two organizations so we also verify cross-org isolation at SQL level.
	var orgA, orgB string
	require.NoError(t, db.QueryRowContext(ctx,
		`INSERT INTO organizations (name, slug, is_default) VALUES ('Usage Org A', 'usage-org-a', false) RETURNING id`,
	).Scan(&orgA))
	require.NoError(t, db.QueryRowContext(ctx,
		`INSERT INTO organizations (name, slug, is_default) VALUES ('Usage Org B', 'usage-org-b', false) RETURNING id`,
	).Scan(&orgB))
	t.Cleanup(func() {
		cleanupCtx := context.Background()
		_, err := db.ExecContext(cleanupCtx, `DELETE FROM teams WHERE organization_id IN ($1, $2)`, orgA, orgB)
		require.NoError(t, err)
		_, err = db.ExecContext(cleanupCtx, `DELETE FROM organizations WHERE id IN ($1, $2)`, orgA, orgB)
		require.NoError(t, err)
	})

	var userA, userB string
	require.NoError(t, db.QueryRowContext(ctx,
		`INSERT INTO users (email, name) VALUES ('usage-a@example.com', 'User A') RETURNING id`,
	).Scan(&userA))
	require.NoError(t, db.QueryRowContext(ctx,
		`INSERT INTO users (email, name) VALUES ('usage-b@example.com', 'User B') RETURNING id`,
	).Scan(&userB))

	var sharedAlpha, sharedBeta, personalA, sharedOtherOrg string
	require.NoError(t, db.QueryRowContext(ctx,
		`INSERT INTO teams (name, slug, owner_id, organization_id, is_personal)
		 VALUES ('Alpha Team', 'usage-alpha', $1, $2, false) RETURNING id`, userA, orgA,
	).Scan(&sharedAlpha))
	require.NoError(t, db.QueryRowContext(ctx,
		`INSERT INTO teams (name, slug, owner_id, organization_id, is_personal)
		 VALUES ('Beta Team', 'usage-beta', $1, $2, false) RETURNING id`, userA, orgA,
	).Scan(&sharedBeta))
	require.NoError(t, db.QueryRowContext(ctx,
		`INSERT INTO teams (name, slug, owner_id, organization_id, is_personal)
		 VALUES ('Secret Personal Workspace', 'usage-personal-a', $1, $2, true) RETURNING id`, userA, orgA,
	).Scan(&personalA))
	require.NoError(t, db.QueryRowContext(ctx,
		`INSERT INTO teams (name, slug, owner_id, organization_id, is_personal)
		 VALUES ('Foreign Org Team', 'usage-foreign-b', $1, $2, false) RETURNING id`, userB, orgB,
	).Scan(&sharedOtherOrg))

	// Org A owns a default model provider, search settings, and an org status.
	mustExec(`INSERT INTO model_providers (user_id, organization_id, name, provider_type, model, is_default, configuration)
		VALUES ($1, $2, 'Org Default LLM', 'openai_compatible', 'gpt-4o', true, '{}')`, userA, orgA)
	mustExec(`INSERT INTO organization_search_settings (
		organization_id, recency_ranking_enabled, rank_weight_relevance,
		rank_weight_created, rank_weight_updated, rank_half_life_days)
		VALUES ($1, true, 1, 0.5, 0.25, 30)`, orgA)
	mustExec(`INSERT INTO team_statuses (organization_id, resource_type, slug, name)
		VALUES ($1, 'artifact', 'org-approved', 'Org Approved')`, orgA)

	// Shared Alpha: 2 model providers, search, AI summary, email, GitHub app, freshness settings + 1 rule,
	// legacy artifact status (used by 2 artifacts), legacy prompt status (used by 1 prompt),
	// legacy artifact type (used by 1 artifact).
	mustExec(`INSERT INTO model_providers (user_id, team_id, name, provider_type, model, is_default, api_key_encrypted, configuration)
		VALUES ($1, $2, 'Alpha LLM 1', 'openai_compatible', 'gpt-4o', true, 'SUPER-SECRET-KEY', '{}'),
		       ($1, $2, 'Alpha LLM 2', 'openai_compatible', 'gpt-4o-mini', false, 'ANOTHER-SECRET', '{}')`, userA, sharedAlpha)
	mustExec(`INSERT INTO team_search_settings (
		team_id, recency_ranking_enabled, rank_weight_relevance,
		rank_weight_created, rank_weight_updated, rank_half_life_days)
		VALUES ($1, true, 1, 0.5, 0.25, 14)`, sharedAlpha)
	mustExec(`INSERT INTO team_ai_summary_settings (team_id, enabled, top_n, style, max_output_tokens)
		VALUES ($1, true, 5, 'concise', 512)`, sharedAlpha)
	mustExec(`INSERT INTO team_email_providers (team_id, user_id, provider_type, settings, secret_encrypted, from_address)
		VALUES ($1, $2, 'sendgrid', '{}'::jsonb, 'EMAIL-SECRET-PASS', 'a@example.com')`, sharedAlpha, userA)
	mustExec(`INSERT INTO github_app_configs (
		team_id, user_id, app_id, app_slug, client_id,
		client_secret_encrypted, private_key_encrypted, webhook_secret_encrypted, webhook_token)
		VALUES ($1, $2, '900101', 'alpha-app', 'cid-alpha', 'CS', 'PK', 'WS', 'wt-alpha')`, sharedAlpha, userA)
	mustExec(`INSERT INTO team_freshness_settings (team_id, interval_seconds, reversibility_enabled)
		VALUES ($1, 7200, true)`, sharedAlpha)
	mustExec(`INSERT INTO freshness_rules (team_id, resource_types, mediums, threshold_days, enabled)
		VALUES ($1, ARRAY['artifact'], '{}', 30, true)`, sharedAlpha)

	var alphaProj string
	require.NoError(t, db.QueryRowContext(ctx,
		`INSERT INTO projects (user_id, team_id, name, slug)
		 VALUES ($1, $2, 'Alpha Proj', 'alpha-proj-usage') RETURNING id`, userA, sharedAlpha,
	).Scan(&alphaProj))

	mustExec(`INSERT INTO team_statuses (team_id, resource_type, slug, name)
		VALUES ($1, 'artifact', 'legacy-qa', 'Legacy QA'),
		       ($1, 'prompt', 'legacy-draft', 'Legacy Draft')`, sharedAlpha)
	mustExec(`INSERT INTO types (team_id, resource_type, slug, name, is_system)
		VALUES ($1, 'artifacts', 'legacy-rfc', 'Legacy RFC', false)`, sharedAlpha)

	mustExec(`INSERT INTO artifacts (user_id, team_id, project_id, title, slug, content, type, status)
		VALUES ($1, $2, $3, 'Art 1', 'art-1-usage', 'body', 'legacy-rfc', 'legacy-qa'),
		       ($1, $2, $3, 'Art 2', 'art-2-usage', 'body', 'general', 'legacy-qa')`, userA, sharedAlpha, alphaProj)
	mustExec(`INSERT INTO prompts (user_id, team_id, project_id, name, slug, body, status)
		VALUES ($1, $2, $3, 'Prompt 1', 'prompt-1-usage', 'body', 'legacy-draft')`, userA, sharedAlpha, alphaProj)

	// Shared Beta: freshness rules only (no freshness settings row).
	mustExec(`INSERT INTO freshness_rules (team_id, resource_types, mediums, threshold_days, enabled)
		VALUES ($1, ARRAY['prompt'], '{}', 14, true),
		       ($1, ARRAY['memory'], '{}', 60, true)`, sharedBeta)

	// Personal workspace in Org A: has model provider, search, email, GitHub, freshness, status, and type.
	// Must appear ONLY as counts (1), NEVER by name, ID, or owner.
	mustExec(`INSERT INTO model_providers (user_id, team_id, name, provider_type, model, is_default, configuration)
		VALUES ($1, $2, 'Personal LLM', 'openai_compatible', 'gpt-4o', true, '{}')`, userA, personalA)
	mustExec(`INSERT INTO team_search_settings (
		team_id, recency_ranking_enabled, rank_weight_relevance,
		rank_weight_created, rank_weight_updated, rank_half_life_days)
		VALUES ($1, true, 1, 0, 0, 30)`, personalA)
	mustExec(`INSERT INTO team_email_providers (team_id, user_id, provider_type, settings, secret_encrypted, from_address)
		VALUES ($1, $2, 'sendgrid', '{}'::jsonb, 'PERSONAL-SECRET', 'p@example.com')`, personalA, userA)
	mustExec(`INSERT INTO github_app_configs (
		team_id, user_id, app_id, app_slug, client_id,
		client_secret_encrypted, private_key_encrypted, webhook_secret_encrypted, webhook_token)
		VALUES ($1, $2, '900102', 'personal-app', 'cid-p', 'CS', 'PK', 'WS', 'wt-p')`, personalA, userA)
	mustExec(`INSERT INTO team_freshness_settings (team_id, interval_seconds, reversibility_enabled)
		VALUES ($1, 3600, false)`, personalA)
	mustExec(`INSERT INTO team_statuses (team_id, resource_type, slug, name)
		VALUES ($1, 'artifact', 'personal-status', 'Personal Status')`, personalA)
	mustExec(`INSERT INTO types (team_id, resource_type, slug, name, is_system)
		VALUES ($1, 'artifacts', 'personal-type', 'Personal Type', false)`, personalA)

	// Foreign org B team: must never appear in org A's snapshot.
	mustExec(`INSERT INTO model_providers (user_id, team_id, name, provider_type, model, is_default, configuration)
		VALUES ($1, $2, 'Foreign LLM', 'openai_compatible', 'gpt-4o', true, '{}')`, userB, sharedOtherOrg)

	snap, err := repo.GetSnapshot(ctx, orgA)
	require.NoError(t, err)

	// Org presence flags.
	assert.True(t, snap.OrgHasModelProviders)
	assert.True(t, snap.OrgHasDefaultModelProv)
	assert.True(t, snap.OrgHasSearch)
	assert.False(t, snap.OrgHasAISummary)
	assert.False(t, snap.OrgHasEmail)
	assert.False(t, snap.OrgHasGitHub)
	assert.False(t, snap.OrgHasFreshness)
	assert.True(t, snap.OrgHasStatuses)
	assert.False(t, snap.OrgHasArtifactTypes)

	// Shared team lists.
	require.Len(t, snap.ModelProviderTeams, 1)
	assert.Equal(t, sharedAlpha, snap.ModelProviderTeams[0].TeamID)
	assert.Equal(t, "Alpha Team", snap.ModelProviderTeams[0].TeamName)
	assert.Equal(t, 2, snap.ModelProviderTeams[0].ItemCount)

	require.Len(t, snap.SearchTeams, 1)
	require.Len(t, snap.AISummaryTeams, 1)
	require.Len(t, snap.EmailTeams, 1)
	require.Len(t, snap.GitHubTeams, 1)

	// Freshness distinguishes settings + rules vs rules-only.
	require.Len(t, snap.FreshnessTeams, 2)
	assert.Equal(t, sharedAlpha, snap.FreshnessTeams[0].TeamID)
	require.NotNil(t, snap.FreshnessTeams[0].HasSettings)
	assert.True(t, *snap.FreshnessTeams[0].HasSettings)
	assert.Equal(t, 1, snap.FreshnessTeams[0].ItemCount)
	assert.Equal(t, sharedBeta, snap.FreshnessTeams[1].TeamID)
	require.NotNil(t, snap.FreshnessTeams[1].HasSettings)
	assert.False(t, *snap.FreshnessTeams[1].HasSettings)
	assert.Equal(t, 2, snap.FreshnessTeams[1].ItemCount)

	// Legacy statuses + resource counts across artifact & prompt.
	require.Len(t, snap.StatusTeams, 1)
	assert.Equal(t, sharedAlpha, snap.StatusTeams[0].TeamID)
	assert.Equal(t, 2, snap.StatusTeams[0].DefinitionCount)
	assert.Equal(t, 3, snap.StatusTeams[0].ResourceCount)

	// Legacy artifact types + resource counts.
	require.Len(t, snap.ArtifactTypeTeams, 1)
	assert.Equal(t, sharedAlpha, snap.ArtifactTypeTeams[0].TeamID)
	assert.Equal(t, 1, snap.ArtifactTypeTeams[0].DefinitionCount)
	assert.Equal(t, 1, snap.ArtifactTypeTeams[0].ResourceCount)

	// Private workspaces appear ONLY as counts.
	assert.Equal(t, 1, snap.PrivateModelProviders)
	assert.Equal(t, 1, snap.PrivateSearch)
	assert.Equal(t, 0, snap.PrivateAISummary)
	assert.Equal(t, 1, snap.PrivateEmail)
	assert.Equal(t, 1, snap.PrivateGitHub)
	assert.Equal(t, 1, snap.PrivateFreshness)
	assert.Equal(t, 1, snap.PrivateStatuses)
	assert.Equal(t, 1, snap.PrivateArtifactTypes)

	// Verify serialized snapshot contains zero private workspace IDs/names, foreign org IDs, or secrets.
	raw, err := json.Marshal(snap)
	require.NoError(t, err)
	body := string(raw)
	for _, leaked := range []string{
		personalA, "Secret Personal Workspace", "personal-status", "personal-type",
		sharedOtherOrg, "Foreign Org Team",
		"SUPER-SECRET-KEY", "ANOTHER-SECRET", "EMAIL-SECRET-PASS", "PERSONAL-SECRET",
	} {
		assert.NotContains(t, body, leaked)
	}
}
