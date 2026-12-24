package server

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"

	"github.com/vibexp/vibexp/internal/models"
	"github.com/vibexp/vibexp/internal/services"
	"github.com/vibexp/vibexp/internal/services/mocks"
	"github.com/vibexp/vibexp/internal/specconformance"
)

const (
	orgSearchPath  = orgTestPath + "/" + orgTestID + "/settings/search"
	orgSummaryPath = orgTestPath + "/" + orgTestID + "/settings/ai-summary"
	orgSearchBody  = `{"recency_ranking_enabled":true,"rank_weight_relevance":0.5,"rank_weight_created":0.3,` +
		`"rank_weight_updated":0.2,"rank_half_life_days":30}`
	orgSummaryBody = `{"enabled":true,"model_provider_id":null,"top_n":5,"style":"balanced","max_output_tokens":800}`
)

type organizationProfilesContainer struct {
	BaseMockContainer
	search  *mocks.MockOrganizationSearchSettingsServiceInterface
	summary *mocks.MockOrganizationAISummarySettingsServiceInterface
}

func (c *organizationProfilesContainer) OrganizationSearchSettingsService() services.OrganizationSearchSettingsServiceInterface {
	return c.search
}

func (c *organizationProfilesContainer) OrganizationAISummarySettingsService() services.OrganizationAISummarySettingsServiceInterface {
	return c.summary
}

func newOrganizationProfiles(t *testing.T) *organizationProfilesContainer {
	return &organizationProfilesContainer{
		search:  mocks.NewMockOrganizationSearchSettingsServiceInterface(t),
		summary: mocks.NewMockOrganizationAISummarySettingsServiceInterface(t),
	}
}

func (c *organizationProfilesContainer) serve(
	t *testing.T, userID, method, path, body string,
) *httptest.ResponseRecorder {
	t.Helper()
	r := chi.NewRouter()
	srv := &Server{container: c, logger: slog.New(slog.DiscardHandler), router: r}
	srv.setupOrganizationsRoutes(r)
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	if userID != "" {
		req = req.WithContext(context.WithValue(req.Context(), contextKeyUserID, userID))
	}
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	specconformance.AssertConformsToSpec(t, req, rec)
	return rec
}

func TestOrganizationSearchSettings_Handlers(t *testing.T) {
	c := newOrganizationProfiles(t)
	want := models.TeamSearchSettingsValues{
		RecencyRankingEnabled: true, RankWeightRelevance: 0.5, RankWeightCreated: 0.3, RankWeightUpdated: 0.2,
		RankHalfLifeDays: 30,
	}
	view := &models.OrganizationSearchSettingsView{
		Source: models.SettingSourceOrganization, Values: want,
		InstanceDefaults: models.TeamSearchSettingsValues{RankWeightRelevance: 1, RankHalfLifeDays: 90},
	}
	c.search.EXPECT().Get(mock.Anything, orgTestUserID, orgTestID).Return(view, nil)
	c.search.EXPECT().Update(mock.Anything, orgTestUserID, orgTestID, want).Return(view, nil)
	c.search.EXPECT().Reset(mock.Anything, orgTestUserID, orgTestID).Return(nil)

	for method, body := range map[string]string{http.MethodGet: "", http.MethodPut: orgSearchBody} {
		rec := c.serve(t, orgTestUserID, method, orgSearchPath, body)
		assert.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
		assert.JSONEq(t, `{"source":"organization","values":`+orgSearchBody+`,"instance_defaults":{
			"recency_ranking_enabled":false,"rank_weight_relevance":1,"rank_weight_created":0,
			"rank_weight_updated":0,"rank_half_life_days":90}}`, rec.Body.String())
	}
	assert.Equal(t, http.StatusNoContent, c.serve(t, orgTestUserID, http.MethodDelete, orgSearchPath, "").Code)
}

func TestOrganizationAISummarySettings_Handlers(t *testing.T) {
	c := newOrganizationProfiles(t)
	providerID := orgTestProviderID
	values := models.TeamAISummarySettingsValues{
		Enabled: true, ModelProviderID: &providerID, TopN: 5, Style: "balanced", MaxOutputTokens: 800,
	}
	defaults := values
	defaults.ModelProviderID = nil
	view := &models.OrganizationAISummarySettingsView{
		Source: models.SettingSourceOrganization, Values: values, InstanceDefaults: defaults,
	}
	withProvider := strings.Replace(orgSummaryBody, "null", `"`+providerID+`"`, 1)
	c.summary.EXPECT().Get(mock.Anything, orgTestUserID, orgTestID).Return(view, nil)
	c.summary.EXPECT().Update(mock.Anything, orgTestUserID, orgTestID, values).Return(view, nil)
	c.summary.EXPECT().Update(mock.Anything, orgTestUserID, orgTestID, defaults).Return(view, nil)
	c.summary.EXPECT().Reset(mock.Anything, orgTestUserID, orgTestID).Return(nil)

	for _, tt := range []struct{ method, body string }{
		{http.MethodGet, ""}, {http.MethodPut, withProvider}, {http.MethodPut, orgSummaryBody},
	} {
		rec := c.serve(t, orgTestUserID, tt.method, orgSummaryPath, tt.body)
		assert.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
		assert.JSONEq(t, `{"source":"organization","values":`+withProvider+`,"instance_defaults":`+orgSummaryBody+`}`,
			rec.Body.String())
	}
	assert.Equal(t, http.StatusNoContent, c.serve(t, orgTestUserID, http.MethodDelete, orgSummaryPath, "").Code)
}

// An incomplete body never reaches the service: the mocks expect no call.
func TestOrganizationProfiles_IncompleteBodies(t *testing.T) {
	for name, tt := range map[string]struct{ path, body, want string }{
		"search, missing field":  {orgSearchPath, `{"rank_half_life_days":3}`, "missing required field(s)"},
		"search, unknown field":  {orgSearchPath, strings.Replace(orgSearchBody, "{", `{"rank_candidate_cap":9,`, 1), "rank_candidate_cap"},
		"search, null":           {orgSearchPath, strings.Replace(orgSearchBody, "0.5", "null", 1), "rank_weight_relevance"},
		"search, no body":        {orgSearchPath, ``, ""},
		"summary, no provider":   {orgSummaryPath, strings.Replace(orgSummaryBody, `"model_provider_id":null,`, "", 1), "model_provider_id"},
		"summary, unknown field": {orgSummaryPath, strings.Replace(orgSummaryBody, "{", `{"available":true,`, 1), "available"},
		"summary, null style":    {orgSummaryPath, strings.Replace(orgSummaryBody, `"balanced"`, "null", 1), "style"},
	} {
		t.Run(name, func(t *testing.T) {
			rec := newOrganizationProfiles(t).serve(t, orgTestUserID, http.MethodPut, tt.path, tt.body)
			assert.Equal(t, http.StatusBadRequest, rec.Code, rec.Body.String())
			assert.Contains(t, rec.Body.String(), tt.want)
		})
	}
}

func TestOrganizationProfiles_Errors(t *testing.T) {
	for name, tt := range map[string]struct {
		err    error
		status int
	}{
		"member":          {services.ErrPermissionDenied, http.StatusForbidden},
		"outsider":        {fmt.Errorf("%w: %w", services.ErrOrganizationNotFound, services.ErrPermissionDenied), http.StatusNotFound},
		"invalid search":  {fmt.Errorf("%w: x", services.ErrInvalidSearchSettings), http.StatusBadRequest},
		"invalid summary": {fmt.Errorf("%w: x", services.ErrInvalidAISummarySettings), http.StatusBadRequest},
		"anything else":   {errors.New("db host 10.1.2.3 is down"), http.StatusInternalServerError},
	} {
		t.Run(name, func(t *testing.T) {
			c := newOrganizationProfiles(t)
			c.search.EXPECT().Get(mock.Anything, mock.Anything, mock.Anything).Return(nil, tt.err).Maybe()
			c.search.EXPECT().Update(mock.Anything, mock.Anything, mock.Anything, mock.Anything).Return(nil, tt.err)
			c.search.EXPECT().Reset(mock.Anything, mock.Anything, mock.Anything).Return(tt.err).Maybe()
			c.summary.EXPECT().Get(mock.Anything, mock.Anything, mock.Anything).Return(nil, tt.err).Maybe()
			c.summary.EXPECT().Update(mock.Anything, mock.Anything, mock.Anything, mock.Anything).Return(nil, tt.err)
			c.summary.EXPECT().Reset(mock.Anything, mock.Anything, mock.Anything).Return(tt.err).Maybe()
			for path, body := range map[string]string{orgSearchPath: orgSearchBody, orgSummaryPath: orgSummaryBody} {
				methods := []string{http.MethodPut}
				if tt.status != http.StatusBadRequest {
					methods = append(methods, http.MethodGet, http.MethodDelete)
				}
				for _, method := range methods {
					rec := c.serve(t, orgTestUserID, method, path, body)
					assert.Equal(t, tt.status, rec.Code, method+" "+path)
					assert.NotContains(t, rec.Body.String(), "10.1.2.3")
				}
			}
		})
	}
	for path, body := range map[string]string{orgSearchPath: orgSearchBody, orgSummaryPath: orgSummaryBody} {
		for _, method := range []string{http.MethodGet, http.MethodPut, http.MethodDelete} {
			assert.Equal(t, http.StatusUnauthorized, newOrganizationProfiles(t).serve(t, "", method, path, body).Code)
		}
	}
}
