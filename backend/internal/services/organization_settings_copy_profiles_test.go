package services

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/vibexp/vibexp/internal/models"
	"github.com/vibexp/vibexp/internal/repositories"
	repomocks "github.com/vibexp/vibexp/internal/repositories/mocks"
)

func TestOrganizationSearchSettings_CopyFromTeam(t *testing.T) {
	const (
		sourceTeamID = "44444444-4444-4444-8444-444444444444"
		otherOrgID   = "99999999-9999-4999-8999-999999999999"
	)
	ctx := context.Background()
	teamRow := &models.TeamSearchSettings{
		TeamID:                sourceTeamID,
		RecencyRankingEnabled: true,
		RankWeightRelevance:   0.6,
		RankWeightCreated:     0.2,
		RankWeightUpdated:     0.2,
		RankHalfLifeDays:      14,
	}

	t.Run("copies team search settings and records audit with source team", func(t *testing.T) {
		orgRepo := repomocks.NewMockOrganizationSearchSettingsRepository(t)
		teamRepo := repomocks.NewMockTeamSearchSettingsRepository(t)
		teams := repomocks.NewMockTeamRepository(t)
		events := &auditEvents{}

		teams.EXPECT().GetByID(mock.Anything, sourceTeamID).Return(&models.Team{
			ID: sourceTeamID, Name: "Alpha", OrganizationID: testAuthzOrgID, IsPersonal: false,
		}, nil).Once()
		teamRepo.EXPECT().Get(mock.Anything, sourceTeamID).Return(teamRow, nil).Once()
		orgRepo.EXPECT().Get(mock.Anything, testAuthzOrgID).Return(nil, nil).Once()
		orgRepo.EXPECT().Upsert(mock.Anything, mock.MatchedBy(func(s *models.OrganizationSearchSettings) bool {
			return s.OrganizationID == testAuthzOrgID && s.Values.RankHalfLifeDays == 14 && s.Values.RankWeightRelevance == 0.6
		})).Return(nil).Once()

		svc := NewOrganizationSearchSettingsService(
			orgRepo, teamRepo, teams, instanceSearchDefaults{},
			organizationAuthorizer(t, models.OrganizationRoleAdmin), events,
		)
		got, err := svc.CopyFromTeam(ctx, testAuthzUserID, testAuthzOrgID, OrganizationSettingsCopyInput{
			SourceTeamID: sourceTeamID,
		})
		require.NoError(t, err)
		assert.Equal(t, models.SettingSourceOrganization, got.Source)
		assert.Equal(t, float64(14), got.Values.RankHalfLifeDays)
		require.Len(t, events.got, 1)
		assert.Equal(t, teamSettingsActionCopy, events.got[0].Metadata[teamSettingsMetaAction])
		assert.Equal(t, sourceTeamID, events.got[0].Metadata[orgSettingsCopyMetaSourceTeamID])
		assert.Equal(t, "Alpha", events.got[0].Metadata[orgSettingsCopyMetaSourceTeamName])
		assert.Equal(t, false, events.got[0].Metadata[orgSettingsCopyMetaReplaced])
	})

	t.Run("refuses overwrite without replace and overwrites with replace=true", func(t *testing.T) {
		orgRepo := repomocks.NewMockOrganizationSearchSettingsRepository(t)
		teamRepo := repomocks.NewMockTeamSearchSettingsRepository(t)
		teams := repomocks.NewMockTeamRepository(t)
		events := &auditEvents{}

		existing := &models.OrganizationSearchSettings{
			OrganizationID: testAuthzOrgID,
			Values:         searchAuditProfile(),
		}
		teams.EXPECT().GetByID(mock.Anything, sourceTeamID).Return(&models.Team{
			ID: sourceTeamID, Name: "Alpha", OrganizationID: testAuthzOrgID,
		}, nil).Twice()
		teamRepo.EXPECT().Get(mock.Anything, sourceTeamID).Return(teamRow, nil).Twice()
		orgRepo.EXPECT().Get(mock.Anything, testAuthzOrgID).Return(existing, nil).Twice()

		svc := NewOrganizationSearchSettingsService(
			orgRepo, teamRepo, teams, instanceSearchDefaults{},
			organizationAuthorizer(t, models.OrganizationRoleOwner), events,
		)
		_, err := svc.CopyFromTeam(ctx, testAuthzUserID, testAuthzOrgID, OrganizationSettingsCopyInput{
			SourceTeamID: sourceTeamID, Replace: false,
		})
		require.ErrorIs(t, err, ErrOrganizationSettingAlreadyExists)
		assert.Empty(t, events.got)

		orgRepo.EXPECT().Upsert(mock.Anything, mock.Anything).Return(nil).Once()
		got, err := svc.CopyFromTeam(ctx, testAuthzUserID, testAuthzOrgID, OrganizationSettingsCopyInput{
			SourceTeamID: sourceTeamID, Replace: true,
		})
		require.NoError(t, err)
		assert.Equal(t, float64(14), got.Values.RankHalfLifeDays)
		require.Len(t, events.got, 1)
		assert.Equal(t, true, events.got[0].Metadata[orgSettingsCopyMetaReplaced])
	})

	t.Run("refuses missing team settings, private workspace, and foreign org team", func(t *testing.T) {
		orgRepo := repomocks.NewMockOrganizationSearchSettingsRepository(t)
		teamRepo := repomocks.NewMockTeamSearchSettingsRepository(t)
		teams := repomocks.NewMockTeamRepository(t)
		events := &auditEvents{}
		svc := NewOrganizationSearchSettingsService(
			orgRepo, teamRepo, teams, instanceSearchDefaults{},
			organizationAuthorizer(t, models.OrganizationRoleOwner), events,
		)

		// Team without stored values.
		teams.EXPECT().GetByID(mock.Anything, sourceTeamID).Return(&models.Team{
			ID: sourceTeamID, Name: "Empty", OrganizationID: testAuthzOrgID,
		}, nil).Once()
		teamRepo.EXPECT().Get(mock.Anything, sourceTeamID).Return(nil, nil).Once()
		_, err := svc.CopyFromTeam(ctx, testAuthzUserID, testAuthzOrgID, OrganizationSettingsCopyInput{
			SourceTeamID: sourceTeamID,
		})
		require.ErrorIs(t, err, ErrSourceTeamSettingNotFound)

		// Private workspace.
		teams.EXPECT().GetByID(mock.Anything, sourceTeamID).Return(&models.Team{
			ID: sourceTeamID, Name: "Private", OrganizationID: testAuthzOrgID, IsPersonal: true,
		}, nil).Once()
		_, err = svc.CopyFromTeam(ctx, testAuthzUserID, testAuthzOrgID, OrganizationSettingsCopyInput{
			SourceTeamID: sourceTeamID,
		})
		require.ErrorIs(t, err, ErrOrganizationCopySourceTeamNotFound)

		// Team of another organization.
		teams.EXPECT().GetByID(mock.Anything, sourceTeamID).Return(&models.Team{
			ID: sourceTeamID, Name: "Foreign", OrganizationID: otherOrgID,
		}, nil).Once()
		_, err = svc.CopyFromTeam(ctx, testAuthzUserID, testAuthzOrgID, OrganizationSettingsCopyInput{
			SourceTeamID: sourceTeamID,
		})
		require.ErrorIs(t, err, ErrOrganizationCopySourceTeamNotFound)
		assert.Empty(t, events.got)
	})
}

func TestOrganizationAISummarySettings_CopyFromTeam_ProviderMapping(t *testing.T) {
	const (
		sourceTeamID   = "44444444-4444-4444-8444-444444444444"
		teamProviderID = "55555555-5555-4555-8555-555555555555"
		orgProviderID  = "66666666-6666-4666-8666-666666666666"
	)
	ctx := context.Background()
	teamURL := "https://api.example.com/v1/"
	orgURL := "https://api.example.com/v1"
	tpID := teamProviderID

	t.Run("maps team provider to matching organization copy", func(t *testing.T) {
		orgRepo := repomocks.NewMockOrganizationAISummarySettingsRepository(t)
		teamRepo := repomocks.NewMockTeamAISummarySettingsRepository(t)
		teams := repomocks.NewMockTeamRepository(t)
		providers := repomocks.NewMockModelProviderRepository(t)
		events := &auditEvents{}

		teams.EXPECT().GetByID(mock.Anything, sourceTeamID).Return(&models.Team{
			ID: sourceTeamID, Name: "Alpha", OrganizationID: testAuthzOrgID,
		}, nil).Once()
		teamRepo.EXPECT().Get(mock.Anything, sourceTeamID).Return(&models.TeamAISummarySettings{
			TeamID: sourceTeamID, Enabled: true, ModelProviderID: &tpID,
			TopN: 6, Style: models.AISummaryStyleDetailed, MaxOutputTokens: 900,
		}, nil).Once()
		orgRepo.EXPECT().Get(mock.Anything, testAuthzOrgID).Return(nil, nil).Once()
		providers.EXPECT().GetByIDForOrganization(mock.Anything, testAuthzOrgID, teamProviderID).
			Return(nil, repositories.ErrModelProviderNotFound).Once()
		providers.EXPECT().GetByID(mock.Anything, sourceTeamID, teamProviderID).Return(&models.ModelProvider{
			ID: teamProviderID, Name: "Primary LLM", ProviderType: "openai_compatible", BaseURL: &teamURL,
		}, nil).Once()
		providers.EXPECT().ListForOrganization(mock.Anything, testAuthzOrgID).Return([]models.ModelProvider{
			{ID: orgProviderID, Name: "Primary LLM", ProviderType: "OPENAI_COMPATIBLE", BaseURL: &orgURL},
		}, nil).Once()
		orgRepo.EXPECT().Upsert(mock.Anything, mock.MatchedBy(func(s *models.OrganizationAISummarySettings) bool {
			return s.Values.ModelProviderID != nil && *s.Values.ModelProviderID == orgProviderID && s.Values.TopN == 6
		})).Return(nil).Once()

		svc := NewOrganizationAISummarySettingsService(
			orgRepo, teamRepo, teams, providers, instanceAISummaryDefaults{},
			organizationAuthorizer(t, models.OrganizationRoleOwner), events,
		)
		res, err := svc.CopyFromTeam(ctx, testAuthzUserID, testAuthzOrgID, OrganizationSettingsCopyInput{
			SourceTeamID: sourceTeamID,
		})
		require.NoError(t, err)
		assert.Equal(t, models.AISummaryProviderMappingMapped, res.ProviderMapping)
		require.NotNil(t, res.MappedProviderID)
		assert.Equal(t, orgProviderID, *res.MappedProviderID)
		require.NotNil(t, res.SourceProviderName)
		assert.Equal(t, "Primary LLM", *res.SourceProviderName)
		require.NotNil(t, res.Settings.Values.ModelProviderID)
		assert.Equal(t, orgProviderID, *res.Settings.Values.ModelProviderID)
		require.Len(t, events.got, 1)
		assert.Equal(t, "mapped", events.got[0].Metadata["provider_mapping"])
	})

	t.Run("falls back to organization default when org has no matching provider", func(t *testing.T) {
		orgRepo := repomocks.NewMockOrganizationAISummarySettingsRepository(t)
		teamRepo := repomocks.NewMockTeamAISummarySettingsRepository(t)
		teams := repomocks.NewMockTeamRepository(t)
		providers := repomocks.NewMockModelProviderRepository(t)
		events := &auditEvents{}

		teams.EXPECT().GetByID(mock.Anything, sourceTeamID).Return(&models.Team{
			ID: sourceTeamID, Name: "Alpha", OrganizationID: testAuthzOrgID,
		}, nil).Once()
		teamRepo.EXPECT().Get(mock.Anything, sourceTeamID).Return(&models.TeamAISummarySettings{
			TeamID: sourceTeamID, Enabled: true, ModelProviderID: &tpID,
			TopN: 4, Style: models.AISummaryStyleConcise, MaxOutputTokens: 512,
		}, nil).Once()
		orgRepo.EXPECT().Get(mock.Anything, testAuthzOrgID).Return(nil, nil).Once()
		providers.EXPECT().GetByIDForOrganization(mock.Anything, testAuthzOrgID, teamProviderID).
			Return(nil, repositories.ErrModelProviderNotFound).Once()
		providers.EXPECT().GetByID(mock.Anything, sourceTeamID, teamProviderID).Return(&models.ModelProvider{
			ID: teamProviderID, Name: "Team Only LLM", ProviderType: "openai_compatible", BaseURL: &teamURL,
		}, nil).Once()
		providers.EXPECT().ListForOrganization(mock.Anything, testAuthzOrgID).Return([]models.ModelProvider{}, nil).Once()
		orgRepo.EXPECT().Upsert(mock.Anything, mock.MatchedBy(func(s *models.OrganizationAISummarySettings) bool {
			return s.Values.ModelProviderID == nil && s.Values.TopN == 4
		})).Return(nil).Once()

		svc := NewOrganizationAISummarySettingsService(
			orgRepo, teamRepo, teams, providers, instanceAISummaryDefaults{},
			organizationAuthorizer(t, models.OrganizationRoleAdmin), events,
		)
		res, err := svc.CopyFromTeam(ctx, testAuthzUserID, testAuthzOrgID, OrganizationSettingsCopyInput{
			SourceTeamID: sourceTeamID,
		})
		require.NoError(t, err)
		assert.Equal(t, models.AISummaryProviderMappingFellBackToDefault, res.ProviderMapping)
		assert.Nil(t, res.MappedProviderID)
		require.NotNil(t, res.SourceProviderName)
		assert.Equal(t, "Team Only LLM", *res.SourceProviderName)
		assert.Nil(t, res.Settings.Values.ModelProviderID)
		require.Len(t, events.got, 1)
		assert.Equal(t, "fell_back_to_default", events.got[0].Metadata["provider_mapping"])
	})

	t.Run("keeps nil provider unchanged", func(t *testing.T) {
		orgRepo := repomocks.NewMockOrganizationAISummarySettingsRepository(t)
		teamRepo := repomocks.NewMockTeamAISummarySettingsRepository(t)
		teams := repomocks.NewMockTeamRepository(t)
		providers := repomocks.NewMockModelProviderRepository(t)
		events := &auditEvents{}

		teams.EXPECT().GetByID(mock.Anything, sourceTeamID).Return(&models.Team{
			ID: sourceTeamID, Name: "Alpha", OrganizationID: testAuthzOrgID,
		}, nil).Once()
		teamRepo.EXPECT().Get(mock.Anything, sourceTeamID).Return(&models.TeamAISummarySettings{
			TeamID: sourceTeamID, Enabled: true, ModelProviderID: nil,
			TopN: 5, Style: models.AISummaryStyleConcise, MaxOutputTokens: 512,
		}, nil).Once()
		orgRepo.EXPECT().Get(mock.Anything, testAuthzOrgID).Return(nil, nil).Once()
		orgRepo.EXPECT().Upsert(mock.Anything, mock.MatchedBy(func(s *models.OrganizationAISummarySettings) bool {
			return s.Values.ModelProviderID == nil && s.Values.TopN == 5
		})).Return(nil).Once()

		svc := NewOrganizationAISummarySettingsService(
			orgRepo, teamRepo, teams, providers, instanceAISummaryDefaults{},
			organizationAuthorizer(t, models.OrganizationRoleOwner), events,
		)
		res, err := svc.CopyFromTeam(ctx, testAuthzUserID, testAuthzOrgID, OrganizationSettingsCopyInput{
			SourceTeamID: sourceTeamID,
		})
		require.NoError(t, err)
		assert.Equal(t, models.AISummaryProviderMappingUnchanged, res.ProviderMapping)
		assert.Nil(t, res.MappedProviderID)
		assert.Nil(t, res.SourceProviderName)
		assert.Nil(t, res.Settings.Values.ModelProviderID)
		require.Len(t, events.got, 1)
		assert.Equal(t, "unchanged", events.got[0].Metadata["provider_mapping"])
	})

	t.Run("keeps provider already owned by organization unchanged", func(t *testing.T) {
		orgRepo := repomocks.NewMockOrganizationAISummarySettingsRepository(t)
		teamRepo := repomocks.NewMockTeamAISummarySettingsRepository(t)
		teams := repomocks.NewMockTeamRepository(t)
		providers := repomocks.NewMockModelProviderRepository(t)
		events := &auditEvents{}
		existingOrgProvID := orgProviderID

		teams.EXPECT().GetByID(mock.Anything, sourceTeamID).Return(&models.Team{
			ID: sourceTeamID, Name: "Alpha", OrganizationID: testAuthzOrgID,
		}, nil).Once()
		teamRepo.EXPECT().Get(mock.Anything, sourceTeamID).Return(&models.TeamAISummarySettings{
			TeamID: sourceTeamID, Enabled: true, ModelProviderID: &existingOrgProvID,
			TopN: 5, Style: models.AISummaryStyleConcise, MaxOutputTokens: 512,
		}, nil).Once()
		orgRepo.EXPECT().Get(mock.Anything, testAuthzOrgID).Return(nil, nil).Once()
		providers.EXPECT().GetByIDForOrganization(mock.Anything, testAuthzOrgID, orgProviderID).
			Return(&models.ModelProvider{ID: orgProviderID, Name: "Org LLM"}, nil).Once()
		orgRepo.EXPECT().Upsert(mock.Anything, mock.MatchedBy(func(s *models.OrganizationAISummarySettings) bool {
			return s.Values.ModelProviderID != nil && *s.Values.ModelProviderID == orgProviderID
		})).Return(nil).Once()

		svc := NewOrganizationAISummarySettingsService(
			orgRepo, teamRepo, teams, providers, instanceAISummaryDefaults{},
			organizationAuthorizer(t, models.OrganizationRoleOwner), events,
		)
		res, err := svc.CopyFromTeam(ctx, testAuthzUserID, testAuthzOrgID, OrganizationSettingsCopyInput{
			SourceTeamID: sourceTeamID,
		})
		require.NoError(t, err)
		assert.Equal(t, models.AISummaryProviderMappingUnchanged, res.ProviderMapping)
		assert.Nil(t, res.MappedProviderID)
		require.NotNil(t, res.SourceProviderName)
		assert.Equal(t, "Org LLM", *res.SourceProviderName)
		require.NotNil(t, res.Settings.Values.ModelProviderID)
		assert.Equal(t, orgProviderID, *res.Settings.Values.ModelProviderID)
		require.Len(t, events.got, 1)
		assert.Equal(t, "unchanged", events.got[0].Metadata["provider_mapping"])
	})

	t.Run("falls back to default when referenced provider is missing or unowned", func(t *testing.T) {
		orgRepo := repomocks.NewMockOrganizationAISummarySettingsRepository(t)
		teamRepo := repomocks.NewMockTeamAISummarySettingsRepository(t)
		teams := repomocks.NewMockTeamRepository(t)
		providers := repomocks.NewMockModelProviderRepository(t)
		events := &auditEvents{}

		teams.EXPECT().GetByID(mock.Anything, sourceTeamID).Return(&models.Team{
			ID: sourceTeamID, Name: "Alpha", OrganizationID: testAuthzOrgID,
		}, nil).Once()
		teamRepo.EXPECT().Get(mock.Anything, sourceTeamID).Return(&models.TeamAISummarySettings{
			TeamID: sourceTeamID, Enabled: true, ModelProviderID: &tpID,
			TopN: 5, Style: models.AISummaryStyleConcise, MaxOutputTokens: 512,
		}, nil).Once()
		orgRepo.EXPECT().Get(mock.Anything, testAuthzOrgID).Return(nil, nil).Once()
		providers.EXPECT().GetByIDForOrganization(mock.Anything, testAuthzOrgID, teamProviderID).
			Return(nil, repositories.ErrModelProviderNotFound).Once()
		providers.EXPECT().GetByID(mock.Anything, sourceTeamID, teamProviderID).
			Return(nil, repositories.ErrModelProviderNotFound).Once()
		orgRepo.EXPECT().Upsert(mock.Anything, mock.MatchedBy(func(s *models.OrganizationAISummarySettings) bool {
			return s.Values.ModelProviderID == nil
		})).Return(nil).Once()

		svc := NewOrganizationAISummarySettingsService(
			orgRepo, teamRepo, teams, providers, instanceAISummaryDefaults{},
			organizationAuthorizer(t, models.OrganizationRoleOwner), events,
		)
		res, err := svc.CopyFromTeam(ctx, testAuthzUserID, testAuthzOrgID, OrganizationSettingsCopyInput{
			SourceTeamID: sourceTeamID,
		})
		require.NoError(t, err)
		assert.Equal(t, models.AISummaryProviderMappingFellBackToDefault, res.ProviderMapping)
		assert.Nil(t, res.MappedProviderID)
		assert.Nil(t, res.SourceProviderName)
		assert.Nil(t, res.Settings.Values.ModelProviderID)
		require.Len(t, events.got, 1)
		assert.Equal(t, "fell_back_to_default", events.got[0].Metadata["provider_mapping"])
	})
}

func TestSameModelProviderIdentity(t *testing.T) {
	strPtr := func(s string) *string { return &s }
	base := func(name, pType string, url *string) *models.ModelProvider {
		return &models.ModelProvider{Name: name, ProviderType: pType, BaseURL: url}
	}

	cases := []struct {
		name string
		a, b *models.ModelProvider
		want bool
	}{
		{
			name: "matching normalized url and case-folded type",
			a:    base("Primary", "openai_compatible", strPtr("https://api.example.com/v1/")),
			b:    base("Primary", "OPENAI_COMPATIBLE", strPtr(" https://api.example.com/v1 ")),
			want: true,
		},
		{
			name: "nil base url matches empty base url",
			a:    base("Anthropic", "anthropic", nil),
			b:    base("Anthropic", "anthropic", strPtr("  ")),
			want: true,
		},
		{
			name: "mismatched provider type",
			a:    base("Primary", "openai", strPtr("https://api.example.com/v1")),
			b:    base("Primary", "anthropic", strPtr("https://api.example.com/v1")),
			want: false,
		},
		{
			name: "mismatched base url",
			a:    base("Primary", "openai_compatible", strPtr("https://api.a.example/v1")),
			b:    base("Primary", "openai_compatible", strPtr("https://api.b.example/v1")),
			want: false,
		},
		{
			name: "mismatched name",
			a:    base("Primary", "openai_compatible", strPtr("https://api.example.com/v1")),
			b:    base("Secondary", "openai_compatible", strPtr("https://api.example.com/v1")),
			want: false,
		},
		{name: "nil left pointer", a: nil, b: base("A", "openai", nil), want: false},
		{name: "nil right pointer", a: base("A", "openai", nil), b: nil, want: false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.want, sameModelProviderIdentity(tc.a, tc.b))
		})
	}
}

func TestOrganizationFreshnessSettings_CopyFromTeam(t *testing.T) {
	const sourceTeamID = "44444444-4444-4444-8444-444444444444"
	ctx := context.Background()

	orgRepo := repomocks.NewMockOrganizationFreshnessRepository(t)
	teamRepo := repomocks.NewMockTeamFreshnessSettingsRepository(t)
	teams := repomocks.NewMockTeamRepository(t)
	events := &auditEvents{}

	teams.EXPECT().GetByID(mock.Anything, sourceTeamID).Return(&models.Team{
		ID: sourceTeamID, Name: "Alpha", OrganizationID: testAuthzOrgID,
	}, nil).Once()
	teamRepo.EXPECT().Get(mock.Anything, sourceTeamID).Return(&models.TeamFreshnessSettings{
		TeamID: sourceTeamID, IntervalSeconds: 7200, ReversibilityEnabled: false,
	}, nil).Once()
	orgRepo.EXPECT().GetSettings(mock.Anything, testAuthzOrgID).Return(nil, nil).Once()
	orgRepo.EXPECT().SaveSettings(mock.Anything, testAuthzOrgID, models.FreshnessSettingsValues{
		IntervalSeconds: 7200, ReversibilityEnabled: false,
	}).Return(nil).Once()

	svc := NewOrganizationFreshnessService(
		orgRepo, teamRepo, repomocks.NewMockFreshnessRuleRepository(t),
		teams, organizationAuthorizer(t, models.OrganizationRoleOwner), events,
	)
	got, err := svc.CopySettingsFromTeam(ctx, testAuthzUserID, testAuthzOrgID, OrganizationSettingsCopyInput{
		SourceTeamID: sourceTeamID,
	})
	require.NoError(t, err)
	assert.Equal(t, models.SettingSourceOrganization, got.Source)
	assert.Equal(t, 7200, got.Values.IntervalSeconds)
	assert.False(t, got.Values.ReversibilityEnabled)
	require.Len(t, events.got, 1)
	assert.Equal(t, teamSettingsActionCopy, events.got[0].Metadata[teamSettingsMetaAction])
	assert.Equal(t, sourceTeamID, events.got[0].Metadata[orgSettingsCopyMetaSourceTeamID])
}
