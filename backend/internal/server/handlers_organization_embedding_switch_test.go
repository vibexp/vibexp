package server

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/vibexp/vibexp/internal/models"
	"github.com/vibexp/vibexp/internal/repositories"
	"github.com/vibexp/vibexp/internal/services"
	"github.com/vibexp/vibexp/internal/services/mocks"
	"github.com/vibexp/vibexp/internal/specconformance"
)

const (
	orgSwitchPath   = orgTestPath + "/" + orgTestID + organizationEmbeddingSwitchPathSuffix
	orgSwitchTeamID = "11111111-1111-4111-8111-111111111111"
)

func orgSwitchOver() *models.EmbeddingSwitchOver {
	old, failed, reason := "embed-0", models.EmbeddingSwitchFailed, models.EmbeddingSwitchProviderRejected
	return &models.EmbeddingSwitchOver{
		ProviderID: "7c9e6679-7425-40de-944b-e07fc1f90ae7", ModelID: "embed-1",
		Teams: []models.EmbeddingSwitchTeam{
			{
				TeamID: orgSwitchTeamID, Name: "Core", LegacyModel: &old, Status: &failed, FailureReason: &reason,
				Counts: models.EmbeddingSwitchCounts{Embedded: 2, Skipped: 1}, Documents: 9, Missing: 7,
			},
			{TeamID: "22222222-2222-4222-8222-222222222222", Name: "New", Switched: true},
		},
		PrivateWorkspaces: models.EmbeddingSwitchWorkspaces{
			Total: 6, Switched: 1, InProgress: 2, Failed: 3, Startable: 4, Documents: 50, Missing: 40,
		},
	}
}

const orgSwitchOverJSON = `{"provider_id":"7c9e6679-7425-40de-944b-e07fc1f90ae7","model":"embed-1","teams":[
	{"team_id":"11111111-1111-4111-8111-111111111111","name":"Core","is_switched":false,"previous_model":"embed-0",
	 "status":"failed","failure_reason":"provider_rejected","can_start":true,"document_count":9,"missing_count":7,
	 "embedded_count":2,"skipped_count":1},
	{"team_id":"22222222-2222-4222-8222-222222222222","name":"New","is_switched":true,"previous_model":null,
	 "status":"not_started","failure_reason":null,"can_start":false,"document_count":0,"missing_count":0,
	 "embedded_count":0,"skipped_count":0}],
	"private_workspaces":{"total_count":6,"switched_count":1,"in_progress_count":2,"failed_count":3,
	 "can_start_count":4,"document_count":50,"missing_count":40}}`

func TestOrganizationEmbeddingSwitchOver_GetAndStart(t *testing.T) {
	svc := mocks.NewMockOrganizationEmbeddingProviderServiceInterface(t)
	svc.EXPECT().GetSwitchOver(mock.Anything, orgTestUserID, orgTestID).Return(orgSwitchOver(), nil)
	svc.EXPECT().StartSwitchOver(mock.Anything, orgTestUserID, orgTestID, []string(nil)).Return(orgSwitchOver(), nil).Once()
	svc.EXPECT().StartSwitchOver(mock.Anything, orgTestUserID, orgTestID, []string{orgSwitchTeamID}).
		Return(orgSwitchOver(), nil).Once()

	for _, tt := range []struct {
		method, body string
		want         int
	}{
		{http.MethodGet, "", http.StatusOK},
		{http.MethodPost, `{"team_ids":null}`, http.StatusAccepted},
		{http.MethodPost, `{"team_ids":["` + orgSwitchTeamID + `"]}`, http.StatusAccepted},
	} {
		rec := serveOrgEmbedding(t, svc, orgTestUserID, tt.method, orgSwitchPath, tt.body)
		require.Equal(t, tt.want, rec.Code, rec.Body.String())
		assert.JSONEq(t, orgSwitchOverJSON, rec.Body.String())
		specconformance.AssertConformsToSpec(t, httptest.NewRequest(tt.method, orgSwitchPath, http.NoBody), rec)
	}
}

// Null means every team, so nothing but an explicit null may mean it.
func TestOrganizationEmbeddingSwitchOver_RefusesAnUnclearStart(t *testing.T) {
	for name, body := range map[string]string{
		"an empty object":     `{}`,
		"no body":             ``,
		"null":                `null`,
		"a misspelled field":  `{"team_id":["` + orgSwitchTeamID + `"]}`,
		"an additional field": `{"team_ids":null,"dry_run":true}`,
		"an empty list":       `{"team_ids":[]}`,
		"an invalid id":       `{"team_ids":["core"]}`,
	} {
		t.Run(name, func(t *testing.T) {
			svc := mocks.NewMockOrganizationEmbeddingProviderServiceInterface(t)
			for _, path := range []string{orgSwitchPath, orgSwitchPath + "/"} {
				rec := serveOrgEmbedding(t, svc, orgTestUserID, http.MethodPost, path, body)
				assert.Equal(t, http.StatusBadRequest, rec.Code, rec.Body.String())
			}
		})
	}
}

func TestOrganizationEmbeddingSwitchOver_Errors(t *testing.T) {
	for name, tt := range map[string]struct {
		err  error
		want int
	}{
		"no provider":     {services.ErrProviderNotFound, http.StatusNotFound},
		"no organization": {services.ErrOrganizationNotFound, http.StatusNotFound},
		"unknown team":    {repositories.ErrTeamNotFound, http.StatusNotFound},
		"not allowed":     {services.ErrPermissionDenied, http.StatusForbidden},
		"anything else":   {errors.New("connection reset"), http.StatusInternalServerError},
	} {
		t.Run(name, func(t *testing.T) {
			svc := mocks.NewMockOrganizationEmbeddingProviderServiceInterface(t)
			svc.EXPECT().StartSwitchOver(mock.Anything, orgTestUserID, orgTestID, []string(nil)).Return(nil, tt.err)
			rec := serveOrgEmbedding(t, svc, orgTestUserID, http.MethodPost, orgSwitchPath, `{"team_ids":null}`)
			assert.Equal(t, tt.want, rec.Code, rec.Body.String())
			assert.NotContains(t, rec.Body.String(), "connection reset")
		})
	}
	rec := serveOrgEmbedding(t, mocks.NewMockOrganizationEmbeddingProviderServiceInterface(t), "",
		http.MethodGet, orgSwitchPath, "")
	assert.Equal(t, http.StatusUnauthorized, rec.Code)
}
