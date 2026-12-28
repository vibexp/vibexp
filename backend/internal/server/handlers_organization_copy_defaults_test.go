package server

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/vibexp/vibexp/internal/models"
	"github.com/vibexp/vibexp/internal/services"
	"github.com/vibexp/vibexp/internal/services/mocks"
)

func TestOrganizationCopyDefaultsHandlers(t *testing.T) {
	const (
		sourceTeamID   = "44444444-4444-4444-8444-444444444444"
		mappedProvID   = "55555555-5555-4555-8555-555555555555"
		copyBody       = `{"source_team_id":"` + sourceTeamID + `","replace":true}`
		copyBodyNoRepl = `{"source_team_id":"` + sourceTeamID + `"}`
	)

	t.Run("search copy returns 200 and conforms to spec", func(t *testing.T) {
		c := newOrganizationProfiles(t)
		vals := models.TeamSearchSettingsValues{
			RecencyRankingEnabled: true, RankWeightRelevance: 0.6, RankWeightCreated: 0.2,
			RankWeightUpdated: 0.2, RankHalfLifeDays: 14,
		}
		c.search.EXPECT().CopyFromTeam(mock.Anything, orgTestUserID, orgTestID, services.OrganizationSettingsCopyInput{
			SourceTeamID: sourceTeamID, Replace: true,
		}).Return(&models.OrganizationSearchSettingsView{
			Source: models.SettingSourceOrganization, Values: vals, InstanceDefaults: vals,
		}, nil).Once()

		rec := c.serve(t, orgTestUserID, http.MethodPost, orgSearchPath+"/copy-from-team", copyBody)
		require.Equal(t, http.StatusOK, rec.Code, "body: %s", rec.Body.String())
		assert.Contains(t, rec.Body.String(), `"rank_half_life_days":14`)
	})

	t.Run("ai-summary copy returns provider mapping and conforms to spec", func(t *testing.T) {
		c := newOrganizationProfiles(t)
		mpID := mappedProvID
		srcName := "Primary LLM"
		vals := models.TeamAISummarySettingsValues{
			Enabled: true, ModelProviderID: &mpID, TopN: 5, Style: models.AISummaryStyleConcise, MaxOutputTokens: 512,
		}
		c.summary.EXPECT().CopyFromTeam(mock.Anything, orgTestUserID, orgTestID, services.OrganizationSettingsCopyInput{
			SourceTeamID: sourceTeamID, Replace: false,
		}).Return(&models.CopyOrganizationAISummarySettingsResult{
			Settings: &models.OrganizationAISummarySettingsView{
				Source: models.SettingSourceOrganization, Values: vals, InstanceDefaults: vals,
			},
			ProviderMapping:    models.AISummaryProviderMappingMapped,
			SourceProviderName: &srcName,
			MappedProviderID:   &mpID,
		}, nil).Once()

		rec := c.serve(t, orgTestUserID, http.MethodPost, orgSummaryPath+"/copy-from-team", copyBodyNoRepl)
		require.Equal(t, http.StatusOK, rec.Code, "body: %s", rec.Body.String())

		var decoded map[string]any
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &decoded))
		assert.Equal(t, "mapped", decoded["provider_mapping"])
		assert.Equal(t, mappedProvID, decoded["mapped_provider_id"])
		assert.Equal(t, "Primary LLM", decoded["source_provider_name"])
	})

	t.Run("freshness copy returns 200 and conforms to spec", func(t *testing.T) {
		svc := mocks.NewMockOrganizationFreshnessServiceInterface(t)
		vals := models.FreshnessSettingsValues{IntervalSeconds: 7200, ReversibilityEnabled: false}
		svc.EXPECT().CopySettingsFromTeam(mock.Anything, orgTestUserID, orgTestID, services.OrganizationSettingsCopyInput{
			SourceTeamID: sourceTeamID, Replace: false,
		}).Return(&models.OrganizationFreshnessSettingsView{
			Source: models.SettingSourceOrganization, Values: vals, Defaults: models.DefaultFreshnessSettingsValues(),
		}, nil).Once()

		rec := serveOrganizationFreshness(t, svc, orgTestUserID, http.MethodPost, orgFreshnessPath+"/copy-from-team", copyBodyNoRepl)
		require.Equal(t, http.StatusOK, rec.Code, "body: %s", rec.Body.String())
		assert.Contains(t, rec.Body.String(), `"interval_seconds":7200`)
	})

	t.Run("errors map to 400, 403, 404, 409", func(t *testing.T) {
		c := newOrganizationProfiles(t)
		// Missing source_team_id -> 400
		rec := c.serve(t, orgTestUserID, http.MethodPost, orgSearchPath+"/copy-from-team", `{"replace":true}`)
		require.Equal(t, http.StatusBadRequest, rec.Code)

		// Unknown field -> 400
		rec = c.serve(t, orgTestUserID, http.MethodPost, orgSearchPath+"/copy-from-team",
			`{"source_team_id":"`+sourceTeamID+`","extra":1}`)
		require.Equal(t, http.StatusBadRequest, rec.Code)

		// Existing org value without replace -> 409
		c.search.EXPECT().CopyFromTeam(mock.Anything, orgTestUserID, orgTestID, mock.Anything).
			Return(nil, &services.OrganizationSettingAlreadyExistsError{Setting: "search settings"}).Once()
		rec = c.serve(t, orgTestUserID, http.MethodPost, orgSearchPath+"/copy-from-team", copyBodyNoRepl)
		require.Equal(t, http.StatusConflict, rec.Code)
		assert.Contains(t, rec.Body.String(), "ORGANIZATION_SETTING_ALREADY_EXISTS")

		// Source team missing settings -> 404
		c.summary.EXPECT().CopyFromTeam(mock.Anything, orgTestUserID, orgTestID, mock.Anything).
			Return(nil, &services.SourceTeamSettingNotFoundError{Setting: "AI summary settings"}).Once()
		rec = c.serve(t, orgTestUserID, http.MethodPost, orgSummaryPath+"/copy-from-team", copyBodyNoRepl)
		require.Equal(t, http.StatusNotFound, rec.Code)
		assert.Contains(t, rec.Body.String(), "SOURCE_TEAM_SETTING_NOT_FOUND")

		// Private workspace / foreign org -> 404
		svc := mocks.NewMockOrganizationFreshnessServiceInterface(t)
		svc.EXPECT().CopySettingsFromTeam(mock.Anything, orgTestUserID, orgTestID, mock.Anything).
			Return(nil, services.ErrOrganizationCopySourceTeamNotFound).Once()
		rec = serveOrganizationFreshness(t, svc, orgTestUserID, http.MethodPost, orgFreshnessPath+"/copy-from-team", copyBodyNoRepl)
		require.Equal(t, http.StatusNotFound, rec.Code)

		// Plain member -> 403
		c.search.EXPECT().CopyFromTeam(mock.Anything, orgTestUserID, orgTestID, mock.Anything).
			Return(nil, services.ErrPermissionDenied).Once()
		rec = c.serve(t, orgTestUserID, http.MethodPost, orgSearchPath+"/copy-from-team", copyBodyNoRepl)
		require.Equal(t, http.StatusForbidden, rec.Code)
	})
}
