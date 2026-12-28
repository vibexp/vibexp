//go:build integration

package postgres

import (
	"context"
	"log/slog"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/vibexp/vibexp/internal/models"
	"github.com/vibexp/vibexp/internal/services"
)

type staticInstanceSearchReader struct {
	services.InstanceSearchSettingsReader
}

func (staticInstanceSearchReader) Get(_ context.Context) (*models.InstanceSearchSettingsView, error) {
	return &models.InstanceSearchSettingsView{Values: models.InstanceSearchSettingsValues{
		RecencyRankingEnabled: true, RankWeightRelevance: 0.6, RankWeightCreated: 0.2,
		RankWeightUpdated: 0.2, RankHalfLifeDays: 90,
	}}, nil
}

type staticInstanceAISummaryReader struct {
	services.InstanceAISummarySettingsReader
}

func (staticInstanceAISummaryReader) Get(_ context.Context) (*models.InstanceAISummarySettingsView, error) {
	return &models.InstanceAISummarySettingsView{Values: models.InstanceAISummarySettingsValues{
		Enabled: true, TopN: 5, Style: "concise", MaxOutputTokens: 400,
	}}, nil
}

// TestIntegrationOrganizationCopyDefaults_SecondTeamInheritsCopiedValues proves
// #1996 acceptance criterion 1 end-to-end against real Postgres: copying search,
// AI summary, and freshness defaults from team A stores them on the organization
// so team B (which has none of its own) resolves them from source=organization.
func TestIntegrationOrganizationCopyDefaults_SecondTeamInheritsCopiedValues(t *testing.T) {
	resetIntegrationTables(t)
	ctx := context.Background()
	db := integrationDB
	logger := slog.New(slog.DiscardHandler)

	orgs := NewOrganizationRepository(db)
	org, err := orgs.GetDefault(ctx)
	require.NoError(t, err)

	owner := createOrgTestUser(t, "copy-defaults-owner")
	_, err = db.ExecContext(ctx,
		`UPDATE organization_members SET role = 'owner' WHERE organization_id = $1 AND user_id = $2`,
		org.ID, owner.ID,
	)
	require.NoError(t, err)

	var teamA, teamB string
	require.NoError(t, db.QueryRowContext(ctx,
		`INSERT INTO teams (name, slug, owner_id, organization_id, is_personal)
		 VALUES ('Copy Source A', 'copy-src-a', $1, $2, false) RETURNING id`, owner.ID, org.ID,
	).Scan(&teamA))
	require.NoError(t, db.QueryRowContext(ctx,
		`INSERT INTO teams (name, slug, owner_id, organization_id, is_personal)
		 VALUES ('Copy Inherit B', 'copy-inh-b', $1, $2, false) RETURNING id`, owner.ID, org.ID,
	).Scan(&teamB))
	t.Cleanup(func() {
		cctx := context.Background()
		_, _ = db.ExecContext(cctx, `DELETE FROM organization_search_settings WHERE organization_id = $1`, org.ID)
		_, _ = db.ExecContext(cctx, `DELETE FROM organization_ai_summary_settings WHERE organization_id = $1`, org.ID)
		_, _ = db.ExecContext(cctx, `DELETE FROM organization_freshness_settings WHERE organization_id = $1`, org.ID)
		_, _ = db.ExecContext(cctx, `DELETE FROM model_providers WHERE organization_id = $1`, org.ID)
	})

	// Seed Team A's stored search, AI summary (with team provider + matching org copy), and freshness settings.
	var teamProvID, orgProvID string
	require.NoError(t, db.QueryRowContext(ctx,
		`INSERT INTO model_providers (user_id, team_id, name, provider_type, model, base_url, is_default, configuration)
		 VALUES ($1, $2, 'Shared LLM', 'openai_compatible', 'gpt-4o', 'https://api.example.com/v1/', true, '{}')
		 RETURNING id`, owner.ID, teamA,
	).Scan(&teamProvID))
	require.NoError(t, db.QueryRowContext(ctx,
		`INSERT INTO model_providers (user_id, organization_id, name, provider_type, model, base_url, is_default, configuration)
		 VALUES ($1, $2, 'Shared LLM', 'openai_compatible', 'gpt-4o', 'https://api.example.com/v1', true, '{}')
		 RETURNING id`, owner.ID, org.ID,
	).Scan(&orgProvID))

	_, err = db.ExecContext(ctx,
		`INSERT INTO team_search_settings (
			team_id, recency_ranking_enabled, rank_weight_relevance,
			rank_weight_created, rank_weight_updated, rank_half_life_days)
		 VALUES ($1, true, 0.7, 0.2, 0.1, 21)`, teamA)
	require.NoError(t, err)
	_, err = db.ExecContext(ctx,
		`INSERT INTO team_ai_summary_settings (team_id, enabled, model_provider_id, top_n, style, max_output_tokens)
		 VALUES ($1, true, $2, 7, 'detailed', 950)`, teamA, teamProvID)
	require.NoError(t, err)
	_, err = db.ExecContext(ctx,
		`INSERT INTO team_freshness_settings (team_id, interval_seconds, reversibility_enabled)
		 VALUES ($1, 10800, false)`, teamA)
	require.NoError(t, err)

	orgAuthz := services.NewOrganizationAuthorizationService(orgs, nil)
	teamsRepo := NewTeamRepository(db)
	mpRepo := NewModelProviderRepository(db)
	orgSearchRepo := NewOrganizationSearchSettingsRepository(db)
	teamSearchRepo := NewTeamSearchSettingsRepository(db)
	orgAIRepo := NewOrganizationAISummarySettingsRepository(db)
	teamAIRepo := NewTeamAISummarySettingsRepository(db)
	orgFreshRepo := NewOrganizationFreshnessRepository(db)
	teamFreshRepo := NewTeamFreshnessSettingsRepository(db)
	overrides := services.NewTeamOverridePolicyService(orgs, orgAuthz, nil, logger)

	searchSvc := services.NewOrganizationSearchSettingsService(
		orgSearchRepo, teamSearchRepo, teamsRepo, staticInstanceSearchReader{}, orgAuthz, nil,
	)
	aiSvc := services.NewOrganizationAISummarySettingsService(
		orgAIRepo, teamAIRepo, teamsRepo, mpRepo, staticInstanceAISummaryReader{}, orgAuthz, nil,
	)
	freshSvc := services.NewOrganizationFreshnessService(
		orgFreshRepo, teamFreshRepo, NewFreshnessRuleRepository(db), teamsRepo, orgAuthz, nil,
	)

	// Copy all three from Team A to Organization.
	copiedSearch, err := searchSvc.CopyFromTeam(ctx, owner.ID, org.ID, services.OrganizationSettingsCopyInput{
		SourceTeamID: teamA,
	})
	require.NoError(t, err)
	assert.Equal(t, float64(21), copiedSearch.Values.RankHalfLifeDays)

	copiedAI, err := aiSvc.CopyFromTeam(ctx, owner.ID, org.ID, services.OrganizationSettingsCopyInput{
		SourceTeamID: teamA,
	})
	require.NoError(t, err)
	assert.Equal(t, models.AISummaryProviderMappingMapped, copiedAI.ProviderMapping)
	require.NotNil(t, copiedAI.Settings.Values.ModelProviderID)
	assert.Equal(t, orgProvID, *copiedAI.Settings.Values.ModelProviderID)

	copiedFresh, err := freshSvc.CopySettingsFromTeam(ctx, owner.ID, org.ID, services.OrganizationSettingsCopyInput{
		SourceTeamID: teamA,
	})
	require.NoError(t, err)
	assert.Equal(t, 10800, copiedFresh.Values.IntervalSeconds)
	assert.False(t, copiedFresh.Values.ReversibilityEnabled)

	// Verify Team B (no own settings) resolves all three from the organization.
	teamSearchSvc := services.NewTeamSearchSettingsService(
		teamSearchRepo, orgSearchRepo, overrides, nil, staticInstanceSearchReader{}, logger,
	)
	resolvedSearch, err := teamSearchSvc.Get(ctx, teamB)
	require.NoError(t, err)
	assert.Equal(t, string(models.SettingSourceOrganization), resolvedSearch.Source)
	assert.Equal(t, float64(21), resolvedSearch.Values.RankHalfLifeDays)
	assert.Equal(t, 0.7, resolvedSearch.Values.RankWeightRelevance)

	teamAISvc := services.NewTeamAISummarySettingsService(
		teamAIRepo, orgAIRepo, overrides, services.NewModelProviderResolver(mpRepo, overrides),
		nil, staticInstanceAISummaryReader{},
	)
	resolvedAI, err := teamAISvc.Get(ctx, teamB)
	require.NoError(t, err)
	assert.Equal(t, string(models.SettingSourceOrganization), resolvedAI.Source)
	require.NotNil(t, resolvedAI.Values.ModelProviderID)
	assert.Equal(t, orgProvID, *resolvedAI.Values.ModelProviderID)
	assert.Equal(t, 7, resolvedAI.Values.TopN)
	assert.Equal(t, models.AISummaryStyleDetailed, resolvedAI.Values.Style)
	assert.Equal(t, 950, resolvedAI.Values.MaxOutputTokens)
	assert.True(t, resolvedAI.Available)

	freshResolver := services.NewFreshnessResolver(teamFreshRepo, NewFreshnessRuleRepository(db), orgFreshRepo, overrides)
	resolvedFresh, err := freshResolver.Settings(ctx, teamB)
	require.NoError(t, err)
	assert.Equal(t, models.SettingSourceOrganization, resolvedFresh.Source)
	assert.Equal(t, 10800, resolvedFresh.Values.IntervalSeconds)
	assert.False(t, resolvedFresh.Values.ReversibilityEnabled)
}
