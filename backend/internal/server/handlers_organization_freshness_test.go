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
	"github.com/vibexp/vibexp/internal/repositories"
	"github.com/vibexp/vibexp/internal/services"
	"github.com/vibexp/vibexp/internal/services/mocks"
	"github.com/vibexp/vibexp/internal/specconformance"
)

const (
	orgFreshnessPath      = orgTestPath + "/" + orgTestID + "/settings/freshness"
	orgFreshnessRulesPath = orgFreshnessPath + "/rules"
	orgFreshnessRulePath  = orgFreshnessRulesPath + "/" + testFreshnessRuleID
	orgFreshnessBody      = `{"interval_seconds":7200,"reversibility_enabled":false}`
	orgFreshnessRuleBody  = `{"resource_types":["prompt"],"mediums":["web"],"threshold_days":30,"enabled":false}`
)

type organizationFreshnessContainer struct {
	BaseMockContainer
	svc *mocks.MockOrganizationFreshnessServiceInterface
}

func (c *organizationFreshnessContainer) OrganizationFreshnessService() services.OrganizationFreshnessServiceInterface {
	return c.svc
}

func serveOrganizationFreshness(
	t *testing.T, svc *mocks.MockOrganizationFreshnessServiceInterface, userID, method, path, body string,
) *httptest.ResponseRecorder {
	t.Helper()
	r := chi.NewRouter()
	srv := &Server{container: &organizationFreshnessContainer{svc: svc}, logger: slog.New(slog.DiscardHandler), router: r}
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

func TestOrganizationFreshness_SettingsHandlers(t *testing.T) {
	svc := mocks.NewMockOrganizationFreshnessServiceInterface(t)
	values := models.FreshnessSettingsValues{IntervalSeconds: 7200}
	view := &models.OrganizationFreshnessSettingsView{
		Source: models.SettingSourceOrganization, Values: values, Defaults: models.DefaultFreshnessSettingsValues(),
	}
	svc.EXPECT().GetSettings(mock.Anything, orgTestUserID, orgTestID).Return(view, nil)
	svc.EXPECT().UpdateSettings(mock.Anything, orgTestUserID, orgTestID, values).Return(view, nil)
	svc.EXPECT().ResetSettings(mock.Anything, orgTestUserID, orgTestID).Return(nil)
	for method, body := range map[string]string{http.MethodGet: "", http.MethodPut: orgFreshnessBody} {
		rec := serveOrganizationFreshness(t, svc, orgTestUserID, method, orgFreshnessPath, body)
		assert.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
		assert.JSONEq(t, `{"source":"organization","values":`+orgFreshnessBody+
			`,"instance_defaults":{"interval_seconds":86400,"reversibility_enabled":true}}`, rec.Body.String())
	}
	rec := serveOrganizationFreshness(t, svc, orgTestUserID, http.MethodDelete, orgFreshnessPath, "")
	assert.Equal(t, http.StatusNoContent, rec.Code)
}

func TestOrganizationFreshness_RuleHandlers(t *testing.T) {
	svc := mocks.NewMockOrganizationFreshnessServiceInterface(t)
	input := services.FreshnessRuleInput{ResourceTypes: []string{"prompt"}, Mediums: []string{"web"}, ThresholdDays: 30}
	rule := &models.OrganizationFreshnessRule{
		ID: testFreshnessRuleID, OrganizationID: orgTestID, ResourceTypes: input.ResourceTypes,
		Mediums: input.Mediums, ThresholdDays: 30,
	}
	want := `{"id":"` + testFreshnessRuleID + `","organization_id":"` + orgTestID + `","resource_types":["prompt"],
		"mediums":["web"],"threshold_days":30,"enabled":false,
		"created_at":"0001-01-01T00:00:00Z","updated_at":"0001-01-01T00:00:00Z"}`

	svc.EXPECT().ListRules(mock.Anything, orgTestUserID, orgTestID).Return(nil, nil).Once()
	rec := serveOrganizationFreshness(t, svc, orgTestUserID, http.MethodGet, orgFreshnessRulesPath, "")
	assert.JSONEq(t, `{"rules":[]}`, rec.Body.String())
	svc.EXPECT().ListRules(mock.Anything, orgTestUserID, orgTestID).
		Return([]*models.OrganizationFreshnessRule{rule}, nil).Once()
	rec = serveOrganizationFreshness(t, svc, orgTestUserID, http.MethodGet, orgFreshnessRulesPath, "")
	assert.JSONEq(t, `{"rules":[`+want+`]}`, rec.Body.String())

	svc.EXPECT().CreateRule(mock.Anything, orgTestUserID, orgTestID, input).Return(rule, nil)
	rec = serveOrganizationFreshness(t, svc, orgTestUserID, http.MethodPost, orgFreshnessRulesPath, orgFreshnessRuleBody)
	assert.Equal(t, http.StatusCreated, rec.Code, rec.Body.String())
	assert.JSONEq(t, want, rec.Body.String())

	// The two optional fields of a create: every medium, enabled.
	svc.EXPECT().CreateRule(mock.Anything, orgTestUserID, orgTestID,
		services.FreshnessRuleInput{ResourceTypes: []string{"memory"}, ThresholdDays: 5, Enabled: true}).Return(rule, nil)
	rec = serveOrganizationFreshness(t, svc, orgTestUserID, http.MethodPost, orgFreshnessRulesPath,
		`{"resource_types":["memory"],"threshold_days":5}`)
	assert.Equal(t, http.StatusCreated, rec.Code, rec.Body.String())

	svc.EXPECT().UpdateRule(mock.Anything, orgTestUserID, orgTestID, testFreshnessRuleID, input).Return(rule, nil)
	rec = serveOrganizationFreshness(t, svc, orgTestUserID, http.MethodPut, orgFreshnessRulePath, orgFreshnessRuleBody)
	assert.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	assert.JSONEq(t, want, rec.Body.String())

	svc.EXPECT().DeleteRule(mock.Anything, orgTestUserID, orgTestID, testFreshnessRuleID).Return(nil)
	rec = serveOrganizationFreshness(t, svc, orgTestUserID, http.MethodDelete, orgFreshnessRulePath, "")
	assert.Equal(t, http.StatusNoContent, rec.Code)
}

// An incomplete body never reaches the service: the mock expects no call.
func TestOrganizationFreshness_IncompleteBodies(t *testing.T) {
	for name, tt := range map[string]struct{ path, body, want string }{
		"settings, missing field": {orgFreshnessPath, `{"interval_seconds":7200}`, "reversibility_enabled"},
		"settings, null":          {orgFreshnessPath, `{"interval_seconds":null,"reversibility_enabled":true}`, "interval_seconds"},
		"rule, missing field":     {orgFreshnessRulePath, strings.Replace(orgFreshnessRuleBody, `,"enabled":false`, "", 1), "enabled"},
		"rule, a project":         {orgFreshnessRulePath, strings.Replace(orgFreshnessRuleBody, "{", `{"project_id":null,`, 1), "project_id"},
	} {
		t.Run(name, func(t *testing.T) {
			rec := serveOrganizationFreshness(t, mocks.NewMockOrganizationFreshnessServiceInterface(t),
				orgTestUserID, http.MethodPut, tt.path, tt.body)
			assert.Equal(t, http.StatusBadRequest, rec.Code, rec.Body.String())
			assert.Contains(t, rec.Body.String(), tt.want)
		})
	}
}

// An organization has no projects: a project_id that was ignored would store a
// rule for every project of every team.
func TestOrganizationFreshness_NewRuleBody(t *testing.T) {
	for name, tt := range map[string]struct{ body, want string }{
		"a project":        {`{"project_id":null,"resource_types":["memory"],"threshold_days":3}`, "project_id"},
		"no threshold":     {`{"resource_types":["memory"]}`, "threshold_days"},
		"null types":       {`{"resource_types":null,"threshold_days":3}`, "resource_types"},
		"no resource type": {`{"threshold_days":3}`, "resource_types"},
	} {
		t.Run(name, func(t *testing.T) {
			rec := serveOrganizationFreshness(t, mocks.NewMockOrganizationFreshnessServiceInterface(t),
				orgTestUserID, http.MethodPost, orgFreshnessRulesPath, tt.body)
			assert.Equal(t, http.StatusBadRequest, rec.Code, rec.Body.String())
			assert.Contains(t, rec.Body.String(), tt.want)
		})
	}
}

func TestOrganizationFreshness_Errors(t *testing.T) {
	requests := []struct{ method, path, body string }{
		{http.MethodGet, orgFreshnessPath, ""},
		{http.MethodPut, orgFreshnessPath, orgFreshnessBody},
		{http.MethodDelete, orgFreshnessPath, ""},
		{http.MethodGet, orgFreshnessRulesPath, ""},
		{http.MethodPost, orgFreshnessRulesPath, orgFreshnessRuleBody},
		{http.MethodPut, orgFreshnessRulePath, orgFreshnessRuleBody},
		{http.MethodDelete, orgFreshnessRulePath, ""},
	}
	for name, tt := range map[string]struct {
		err    error
		status int
	}{
		"member":        {services.ErrPermissionDenied, http.StatusForbidden},
		"outsider":      {fmt.Errorf("%w: %w", services.ErrOrganizationNotFound, services.ErrPermissionDenied), http.StatusNotFound},
		"no such rule":  {repositories.ErrFreshnessRuleNotFound, http.StatusNotFound},
		"bad rule":      {fmt.Errorf("%w: x", services.ErrInvalidFreshnessRule), http.StatusBadRequest},
		"bad settings":  {fmt.Errorf("%w: x", services.ErrInvalidFreshnessSettings), http.StatusBadRequest},
		"anything else": {errors.New("db host 10.1.2.3 is down"), http.StatusInternalServerError},
	} {
		t.Run(name, func(t *testing.T) {
			svc := mocks.NewMockOrganizationFreshnessServiceInterface(t)
			svc.EXPECT().GetSettings(mock.Anything, mock.Anything, mock.Anything).Return(nil, tt.err)
			svc.EXPECT().UpdateSettings(mock.Anything, mock.Anything, mock.Anything, mock.Anything).Return(nil, tt.err)
			svc.EXPECT().ResetSettings(mock.Anything, mock.Anything, mock.Anything).Return(tt.err)
			svc.EXPECT().ListRules(mock.Anything, mock.Anything, mock.Anything).Return(nil, tt.err)
			svc.EXPECT().CreateRule(mock.Anything, mock.Anything, mock.Anything, mock.Anything).Return(nil, tt.err)
			svc.EXPECT().UpdateRule(mock.Anything, mock.Anything, mock.Anything, mock.Anything, mock.Anything).Return(nil, tt.err)
			svc.EXPECT().DeleteRule(mock.Anything, mock.Anything, mock.Anything, mock.Anything).Return(tt.err)
			for _, req := range requests {
				rec := serveOrganizationFreshness(t, svc, orgTestUserID, req.method, req.path, req.body)
				assert.Equal(t, tt.status, rec.Code, req.method+" "+req.path)
				assert.NotContains(t, rec.Body.String(), "10.1.2.3")
			}
		})
	}
	for _, req := range requests {
		rec := serveOrganizationFreshness(t, mocks.NewMockOrganizationFreshnessServiceInterface(t), "",
			req.method, req.path, req.body)
		assert.Equal(t, http.StatusUnauthorized, rec.Code)
	}
}
