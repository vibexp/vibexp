package server

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/vibexp/vibexp/internal/models"
	"github.com/vibexp/vibexp/internal/services"
	"github.com/vibexp/vibexp/internal/services/mocks"
	"github.com/vibexp/vibexp/internal/specconformance"
)

const teamSearchSettingsPath = "/api/v1/" + testTeamSettingsTeamID + "/settings/search"

func serveTeamSettings(
	t *testing.T, srv *Server, method, path, body string,
) (status int, response map[string]any) {
	t.Helper()
	req := makeTeamSettingsRequest(method, path, body)
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	specconformance.AssertConformsToSpec(t, req, rec)
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &response), rec.Body.String())
	return rec.Code, response
}

func TestTeamSettingsWrites_OverrideRefused(t *testing.T) {
	refused := func(group models.OrganizationSettingGroup) error {
		return fmt.Errorf("wrapped: %w", &services.TeamOverrideRefusedError{Group: group, OrganizationID: orgTestID})
	}
	search := mocks.NewMockTeamSearchSettingsServiceInterface(t)
	search.EXPECT().Update(mock.Anything, mock.Anything, mock.Anything, mock.Anything).
		Return(nil, refused(models.OrganizationSettingGroupSearch))
	summary := mocks.NewMockTeamAISummarySettingsServiceInterface(t)
	summary.EXPECT().Update(mock.Anything, mock.Anything, mock.Anything, mock.Anything).
		Return(nil, refused(models.OrganizationSettingGroupAISummary))

	status, body := serveTeamSettings(
		t, createTestTeamSettingsServer(search), http.MethodPut, teamSearchSettingsPath, validUpdateBody)
	assert.Equal(t, http.StatusForbidden, status)
	assert.Equal(t, "TEAM_OVERRIDE_NOT_ALLOWED", body["code"])
	status, body = serveTeamSettings(t, createTestTeamAISummarySettingsServer(summary),
		http.MethodPut, teamAISummarySettingsPath, validAISummaryUpdateBodyNullProvider)
	assert.Equal(t, http.StatusForbidden, status)
	assert.Equal(t, "TEAM_OVERRIDE_NOT_ALLOWED", body["code"])
}

func TestGetTeamSettings_ReportsTheOrganizationTier(t *testing.T) {
	searchView := sampleTeamView()
	searchView.Source = models.TeamSearchSettingsSourceOrganization
	searchView.TeamOverrideAllowed = true
	searchView.OrganizationDefaults = &models.TeamSearchSettingsValues{RankWeightRelevance: 1, RankHalfLifeDays: 11}
	search := mocks.NewMockTeamSearchSettingsServiceInterface(t)
	search.EXPECT().Get(mock.Anything, testTeamSettingsTeamID).Return(searchView, nil)

	status, body := serveTeamSettings(
		t, createTestTeamSettingsServer(search), http.MethodGet, teamSearchSettingsPath, "")
	assert.Equal(t, http.StatusOK, status)
	assert.Equal(t, "organization", body["source"])
	assert.Equal(t, true, body["team_override_allowed"])
	assert.Equal(t, map[string]any{
		"recency_ranking_enabled": false, "rank_weight_relevance": 1.0, "rank_weight_created": 0.0,
		"rank_weight_updated": 0.0, "rank_half_life_days": 11.0,
	}, body["organization_defaults"])

	providerID := orgTestProviderID
	summaryView := sampleAISummaryTeamView()
	summaryView.Source = models.TeamAISummarySettingsSourceOrganization
	summaryView.TeamOverrideAllowed = true
	summaryView.OrganizationDefaults = &models.TeamAISummarySettingsValues{
		Enabled: true, ModelProviderID: &providerID, TopN: 2, Style: models.AISummaryStyleConcise, MaxOutputTokens: 111,
	}
	summary := mocks.NewMockTeamAISummarySettingsServiceInterface(t)
	summary.EXPECT().Get(mock.Anything, testTeamSettingsTeamID).Return(summaryView, nil)

	status, body = serveTeamSettings(
		t, createTestTeamAISummarySettingsServer(summary), http.MethodGet, teamAISummarySettingsPath, "")
	assert.Equal(t, http.StatusOK, status)
	assert.Equal(t, "organization", body["source"])
	assert.Equal(t, true, body["team_override_allowed"])
	assert.Equal(t, map[string]any{
		"enabled": true, "model_provider_id": providerID, "top_n": 2.0, "style": "concise", "max_output_tokens": 111.0,
	}, body["organization_defaults"])
}
