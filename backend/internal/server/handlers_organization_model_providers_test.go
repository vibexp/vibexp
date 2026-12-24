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
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/vibexp/vibexp/internal/models"
	"github.com/vibexp/vibexp/internal/services"
	"github.com/vibexp/vibexp/internal/services/mocks"
	"github.com/vibexp/vibexp/internal/specconformance"
)

const (
	orgProvidersPath  = orgTestPath + "/" + orgTestID + "/settings/model-providers"
	orgTestProviderID = "5f0c7a52-3a0e-4f0a-9f55-1f2f3a4b5c6d"
	orgProviderPath   = orgProvidersPath + "/" + orgTestProviderID
	orgProviderBody   = `{"name":"Main","provider_type":"openai_compatible","model":"m","is_default":true}`
	orgProbeBody      = `{"provider_type":"openai_compatible","model":"m","base_url":"https://api.example.com/v1"}`
)

type organizationModelProvidersContainer struct {
	BaseMockContainer
	providers services.OrganizationModelProviderServiceInterface
}

func (c *organizationModelProvidersContainer) OrganizationModelProviderService() services.OrganizationModelProviderServiceInterface {
	return c.providers
}

// serveOrgProviders sends one request and checks the response against the spec.
func serveOrgProviders(
	t *testing.T, svc services.OrganizationModelProviderServiceInterface, userID, method, path, body string,
) *httptest.ResponseRecorder {
	t.Helper()
	r := chi.NewRouter()
	srv := &Server{
		container: &organizationModelProvidersContainer{providers: svc},
		logger:    slog.New(slog.DiscardHandler), router: r,
	}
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

func testOrgProvider() models.ModelProviderResponse {
	orgID, baseURL := orgTestID, "https://api.example.com/v1"
	return models.ModelProviderResponse{
		ModelProvider: models.ModelProvider{
			ID: orgTestProviderID, UserID: orgTestUserID, OrganizationID: &orgID, Name: "Main",
			ProviderType: "openai_compatible", Model: "m", IsDefault: true, BaseURL: &baseURL, Configuration: "{}",
			CreatedAt: time.Now(), UpdatedAt: time.Now(), Version: 1,
		},
		HasAPIKey: true,
	}
}

func TestOrganizationModelProviders_List(t *testing.T) {
	svc := mocks.NewMockOrganizationModelProviderServiceInterface(t)
	svc.EXPECT().List(mock.Anything, orgTestUserID, orgTestID).
		Return([]models.ModelProviderResponse{testOrgProvider()}, nil).Once()
	rec := serveOrgProviders(t, svc, orgTestUserID, http.MethodGet, orgProvidersPath, "")
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	assert.Contains(t, rec.Body.String(), `"organization_id":"`+orgTestID+`"`)
	assert.Contains(t, rec.Body.String(), `"has_api_key":true`)
	assert.Contains(t, rec.Body.String(), `"inherited":false`)

	svc.EXPECT().List(mock.Anything, orgTestUserID, orgTestID).Return(nil, nil).Once()
	rec = serveOrgProviders(t, svc, orgTestUserID, http.MethodGet, orgProvidersPath, "")
	assert.JSONEq(t, `[]`, rec.Body.String())
}

func TestOrganizationModelProviders_Writes(t *testing.T) {
	svc := mocks.NewMockOrganizationModelProviderServiceInterface(t)
	provider := testOrgProvider()
	svc.EXPECT().Create(mock.Anything, orgTestUserID, orgTestID,
		mock.MatchedBy(func(r models.CreateModelProviderRequest) bool { return r.Name == "Main" && *r.IsDefault })).
		Return(&provider, nil)
	rec := serveOrgProviders(t, svc, orgTestUserID, http.MethodPost, orgProvidersPath, orgProviderBody)
	assert.Equal(t, http.StatusCreated, rec.Code, rec.Body.String())

	svc.EXPECT().Update(mock.Anything, orgTestUserID, orgTestID, orgTestProviderID,
		mock.MatchedBy(func(r models.UpdateModelProviderRequest) bool {
			return *r.Name == "Renamed" && r.APIKey == nil && r.Model == nil
		})).Return(&provider, nil)
	rec = serveOrgProviders(t, svc, orgTestUserID, http.MethodPatch, orgProviderPath, `{"name":"Renamed"}`)
	assert.Equal(t, http.StatusOK, rec.Code, rec.Body.String())

	svc.EXPECT().Delete(mock.Anything, orgTestUserID, orgTestID, orgTestProviderID).Return(nil)
	rec = serveOrgProviders(t, svc, orgTestUserID, http.MethodDelete, orgProviderPath, "")
	assert.Equal(t, http.StatusNoContent, rec.Code, rec.Body.String())
}

func TestOrganizationModelProviders_Probes(t *testing.T) {
	svc := mocks.NewMockOrganizationModelProviderServiceInterface(t)
	svc.EXPECT().Validate(mock.Anything, orgTestUserID, orgTestID, mock.Anything).
		Return(&models.ValidateModelProviderResponse{IsValid: true, Message: "ok"}, nil)
	rec := serveOrgProviders(t, svc, orgTestUserID, http.MethodPost, orgProvidersPath+"/validate", orgProbeBody)
	assert.Equal(t, http.StatusOK, rec.Code, rec.Body.String())

	svc.EXPECT().ListModels(mock.Anything, orgTestUserID, orgTestID, mock.Anything).
		Return(&models.ProviderModelList{Supported: true, Models: []models.ProviderModel{{ID: "m1"}}}, nil).Once()
	rec = serveOrgProviders(t, svc, orgTestUserID, http.MethodPost, orgProvidersPath+"/models", orgProbeBody)
	assert.JSONEq(t, `{"supported":true,"models":[{"id":"m1"}]}`, rec.Body.String())

	svc.EXPECT().ListModels(mock.Anything, orgTestUserID, orgTestID, mock.Anything).
		Return(&models.ProviderModelList{Message: "unauthorized"}, nil).Once()
	rec = serveOrgProviders(t, svc, orgTestUserID, http.MethodPost, orgProvidersPath+"/models", orgProbeBody)
	assert.JSONEq(t, `{"supported":false,"models":[],"message":"unauthorized"}`, rec.Body.String())
}

// Every request is rejected before the service, which has no expectations.
func TestOrganizationModelProviders_InvalidRequests(t *testing.T) {
	long := strings.Repeat("x", 256)
	for name, tt := range map[string]struct{ method, path, body, want string }{
		"not a provider id":     {http.MethodPatch, orgProvidersPath + "/nope", `{}`, "provider_id must be a valid UUID"},
		"no body":               {http.MethodPost, orgProvidersPath, ``, ""},
		"missing fields":        {http.MethodPost, orgProvidersPath, `{"name":"Main"}`, "provider_type"},
		"name too long":         {http.MethodPost, orgProvidersPath, strings.Replace(orgProviderBody, "Main", long, 1), "name"},
		"empty name on update":  {http.MethodPatch, orgProviderPath, `{"name":""}`, "name"},
		"base_url too long":     {http.MethodPatch, orgProviderPath, `{"base_url":"https://` + long + long + `"}`, "base_url"},
		"validate without url":  {http.MethodPost, orgProvidersPath + "/validate", orgProviderBody, "base_url"},
		"models without a type": {http.MethodPost, orgProvidersPath + "/models", `{"base_url":"https://a.example"}`, "provider_type"},
	} {
		t.Run(name, func(t *testing.T) {
			svc := mocks.NewMockOrganizationModelProviderServiceInterface(t)
			rec := serveOrgProviders(t, svc, orgTestUserID, tt.method, tt.path, tt.body)
			assert.Equal(t, http.StatusBadRequest, rec.Code, rec.Body.String())
			assert.Contains(t, rec.Body.String(), tt.want)
		})
	}
}

func TestOrganizationModelProviders_Errors(t *testing.T) {
	for name, tt := range map[string]struct {
		err    error
		status int
		code   string
	}{
		"member":         {services.ErrPermissionDenied, http.StatusForbidden, "FORBIDDEN"},
		"outsider":       {fmt.Errorf("%w: %w", services.ErrOrganizationNotFound, services.ErrPermissionDenied), http.StatusNotFound, "RESOURCE_NOT_FOUND"},
		"no provider":    {services.ErrModelProviderNotFound, http.StatusNotFound, "MODEL_PROVIDER_NOT_FOUND"},
		"name taken":     {services.ErrModelProviderAlreadyExists, http.StatusConflict, "MODEL_PROVIDER_ALREADY_EXISTS"},
		"concurrent":     {services.ErrModelProviderConflict, http.StatusConflict, "RESOURCE_CONFLICT"},
		"key is missing": {services.ErrModelProviderKeyRequired, http.StatusBadRequest, "MODEL_PROVIDER_VALIDATION_FAILED"},
		"anything else":  {errors.New("db host 10.1.2.3 is down"), http.StatusInternalServerError, "INTERNAL_ERROR"},
	} {
		t.Run(name, func(t *testing.T) {
			svc := mocks.NewMockOrganizationModelProviderServiceInterface(t)
			svc.EXPECT().Update(mock.Anything, orgTestUserID, orgTestID, orgTestProviderID, mock.Anything).Return(nil, tt.err)
			rec := serveOrgProviders(t, svc, orgTestUserID, http.MethodPatch, orgProviderPath, `{}`)
			assert.Equal(t, tt.status, rec.Code, rec.Body.String())
			assert.Contains(t, rec.Body.String(), tt.code)
			assert.NotContains(t, rec.Body.String(), "10.1.2.3")
		})
	}
}

// Each operation passes a denial on, and needs a signed-in caller.
func TestOrganizationModelProviders_DeniedAndUnauthenticated(t *testing.T) {
	denied := services.ErrPermissionDenied
	svc := mocks.NewMockOrganizationModelProviderServiceInterface(t)
	svc.EXPECT().List(mock.Anything, mock.Anything, mock.Anything).Return(nil, denied)
	svc.EXPECT().Create(mock.Anything, mock.Anything, mock.Anything, mock.Anything).Return(nil, denied)
	svc.EXPECT().Delete(mock.Anything, mock.Anything, mock.Anything, mock.Anything).Return(denied)
	svc.EXPECT().Update(mock.Anything, mock.Anything, mock.Anything, mock.Anything, mock.Anything).Return(nil, denied)
	svc.EXPECT().Validate(mock.Anything, mock.Anything, mock.Anything, mock.Anything).Return(nil, denied)
	svc.EXPECT().ListModels(mock.Anything, mock.Anything, mock.Anything, mock.Anything).Return(nil, denied)
	for _, tt := range []struct{ method, path, body string }{
		{http.MethodGet, orgProvidersPath, ""},
		{http.MethodPost, orgProvidersPath, orgProviderBody},
		{http.MethodPatch, orgProviderPath, `{}`},
		{http.MethodDelete, orgProviderPath, ""},
		{http.MethodPost, orgProvidersPath + "/validate", orgProbeBody},
		{http.MethodPost, orgProvidersPath + "/models", orgProbeBody},
	} {
		t.Run(tt.method+" "+tt.path, func(t *testing.T) {
			assert.Equal(t, http.StatusForbidden,
				serveOrgProviders(t, svc, orgTestUserID, tt.method, tt.path, tt.body).Code)
			assert.Equal(t, http.StatusUnauthorized, serveOrgProviders(t, svc, "", tt.method, tt.path, tt.body).Code)
		})
	}
}

// The team's writes answer the shared refusal when overrides are off.
func TestTeamModelProviderWrites_OverrideRefused(t *testing.T) {
	refused := fmt.Errorf("wrapped: %w", &services.TeamOverrideRefusedError{
		Group: models.OrganizationSettingGroupModelProviders, OrganizationID: orgTestID,
	})
	base := "/api/v1/" + testModelProviderTeamID + "/settings/model-providers"
	container := newMockModelProviderContainer(t)
	svc := container.modelProviderService
	svc.EXPECT().CreateModelProvider(mock.Anything, mock.Anything, mock.Anything, mock.Anything).Return(nil, refused)
	svc.EXPECT().UpdateModelProvider(mock.Anything, mock.Anything, mock.Anything, mock.Anything, mock.Anything).
		Return(nil, refused)
	svc.EXPECT().CopyFromTeam(mock.Anything, mock.Anything).Return(nil, refused)
	srv := createTestModelProviderServer(container)
	for _, tt := range []struct {
		method, path string
		body         map[string]any
	}{
		{http.MethodPost, base, map[string]any{"name": "n", "provider_type": "openai_compatible", "model": "m"}},
		{http.MethodPut, base + "/" + orgTestProviderID, map[string]any{"name": "n"}},
		{http.MethodPost, base + "/copy", map[string]any{
			"source_team_id": orgTestID, "source_provider_id": orgTestProviderID,
		}},
	} {
		t.Run(tt.method+" "+tt.path, func(t *testing.T) {
			req := makeAuthenticatedModelProviderRequest(tt.method, tt.path, tt.body, orgTestUserID)
			rec := httptest.NewRecorder()
			srv.ServeHTTP(rec, req)
			assert.Equal(t, http.StatusForbidden, rec.Code, rec.Body.String())
			assert.Contains(t, rec.Body.String(), "TEAM_OVERRIDE_NOT_ALLOWED")
			specconformance.AssertConformsToSpec(t, req, rec)
		})
	}
}
