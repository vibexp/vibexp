package server

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/vibexp/vibexp/internal/models"
	organizationsgen "github.com/vibexp/vibexp/internal/server/gen/organizations"
	"github.com/vibexp/vibexp/internal/services"
	"github.com/vibexp/vibexp/internal/services/mocks"
	"github.com/vibexp/vibexp/internal/specconformance"
)

const (
	orgOverridesPath = orgTestPath + "/" + orgTestID + "/settings/overrides"
	// Three groups on and three off, so a swapped pair of fields cannot pass.
	orgOverridesJSON = `{"model_providers":true,"search":false,"ai_summary":true,
		"email":false,"github":true,"freshness":false}`
)

func testTeamOverridePolicy() models.TeamOverridePolicy {
	return models.TeamOverridePolicy{
		models.OrganizationSettingGroupModelProviders: true,
		models.OrganizationSettingGroupSearch:         false,
		models.OrganizationSettingGroupAISummary:      true,
		models.OrganizationSettingGroupEmail:          false,
		models.OrganizationSettingGroupGitHub:         true,
		models.OrganizationSettingGroupFreshness:      false,
	}
}

type organizationSettingsContainer struct {
	BaseMockContainer
	overrides services.TeamOverridePolicyServiceInterface
	embedding services.OrganizationEmbeddingProviderServiceInterface
	usage     services.OrganizationSettingsUsageServiceInterface
}

func (c *organizationSettingsContainer) OrganizationSettingsUsageService() services.OrganizationSettingsUsageServiceInterface { //nolint:lll // interface name
	return c.usage
}

func (c *organizationSettingsContainer) OrganizationEmbeddingProviderService() services.OrganizationEmbeddingProviderServiceInterface { //nolint:lll // the interface name alone nearly fills the line
	return c.embedding
}

func (c *organizationSettingsContainer) TeamOverridePolicyService() services.TeamOverridePolicyServiceInterface {
	return c.overrides
}

func serveOrgSettings(
	t *testing.T, svc services.TeamOverridePolicyServiceInterface, userID, method, path, body string,
) *httptest.ResponseRecorder {
	t.Helper()
	return serveOrgSettingsContainer(
		t, &organizationSettingsContainer{overrides: svc}, userID, method, path, body)
}

// serveOrgSettingsContainer sends one request and checks the response against
// the spec, unless the path ends with a slash. An empty userID sends it
// unauthenticated.
func serveOrgSettingsContainer(
	t *testing.T, container *organizationSettingsContainer, userID, method, path, body string,
) *httptest.ResponseRecorder {
	t.Helper()
	r := chi.NewRouter()
	srv := &Server{
		container: container, logger: slog.New(slog.DiscardHandler), router: r,
	}
	// As server.go mounts it: a trailing slash resolves to the same route.
	r.Use(stripAPITrailingSlash)
	srv.setupOrganizationsRoutes(r)
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	if userID != "" {
		req = req.WithContext(context.WithValue(req.Context(), contextKeyUserID, userID))
	}
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	// The spec documents the path without the trailing slash only.
	if !strings.HasSuffix(path, "/") {
		specconformance.AssertConformsToSpec(t, req, rec)
	}
	return rec
}

func TestGetOrganizationTeamOverridePolicy(t *testing.T) {
	svc := mocks.NewMockTeamOverridePolicyServiceInterface(t)
	svc.EXPECT().Get(mock.Anything, orgTestUserID, orgTestID).Return(testTeamOverridePolicy(), nil)

	rec := serveOrgSettings(t, svc, orgTestUserID, http.MethodGet, orgOverridesPath, "")

	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	assert.JSONEq(t, orgOverridesJSON, rec.Body.String())
}

func TestUpdateOrganizationTeamOverridePolicy(t *testing.T) {
	svc := mocks.NewMockTeamOverridePolicyServiceInterface(t)
	svc.EXPECT().Update(mock.Anything, orgTestUserID, orgTestID, testTeamOverridePolicy()).
		Return(testTeamOverridePolicy(), nil)

	rec := serveOrgSettings(t, svc, orgTestUserID, http.MethodPut, orgOverridesPath, orgOverridesJSON)

	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	assert.JSONEq(t, orgOverridesJSON, rec.Body.String())
}

// A complete replacement: a body that is not exactly the six groups is
// rejected before the service is reached, so nothing is stored.
func TestUpdateOrganizationTeamOverridePolicy_RejectsAnIncompleteBody(t *testing.T) {
	tests := []struct {
		name, body, want string
	}{
		{
			"a missing group", `{"model_providers":true,"search":false,"ai_summary":true,"email":false,"github":true}`,
			"missing required field(s): freshness",
		},
		{"an empty object", `{}`, "missing required field(s): model_providers, search, ai_summary, email, github, freshness"},
		{
			"an unknown field",
			`{"model_providers":true,"search":false,"ai_summary":true,"email":false,"github":true,"freshness":false,
				"embedding":true}`,
			"unknown field(s): embedding",
		},
		{
			// The binder would store false for it, as for a missing group.
			"null is not a value", strings.Replace(orgOverridesJSON, "true", "null", 1),
			"missing required field(s): model_providers",
		},
		{"a value that is not a boolean", strings.Replace(orgOverridesJSON, "true", `"yes"`, 1), msgInvalidRequestBody},
		{"malformed JSON", `{"model_providers":`, msgInvalidRequestBody},
		{"no body", ``, msgInvalidRequestBody},
	}
	for _, tt := range tests {
		// The router serves the trailing-slash form as the same operation
		// (#800), so the guard has to cover it as well.
		for _, path := range []string{orgOverridesPath, orgOverridesPath + "/"} {
			t.Run(tt.name+" "+strings.TrimPrefix(path, orgOverridesPath), func(t *testing.T) {
				// A strict mock: any call to the service fails the test.
				svc := mocks.NewMockTeamOverridePolicyServiceInterface(t)

				rec := serveOrgSettings(t, svc, orgTestUserID, http.MethodPut, path, tt.body)

				require.Equal(t, http.StatusBadRequest, rec.Code, rec.Body.String())
				assert.Contains(t, rec.Body.String(), tt.want)
			})
		}
	}
}

func TestUpdateOrganizationTeamOverridePolicy_TrailingSlashIsTheSameOperation(t *testing.T) {
	svc := mocks.NewMockTeamOverridePolicyServiceInterface(t)
	svc.EXPECT().Update(mock.Anything, orgTestUserID, orgTestID, testTeamOverridePolicy()).
		Return(testTeamOverridePolicy(), nil)

	rec := serveOrgSettings(t, svc, orgTestUserID, http.MethodPut, orgOverridesPath+"/", orgOverridesJSON)

	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	assert.JSONEq(t, orgOverridesJSON, rec.Body.String())
}

func TestUpdateOrganizationTeamOverridePolicy_RefusesTurningAGroupBackOn(t *testing.T) {
	svc := mocks.NewMockTeamOverridePolicyServiceInterface(t)
	svc.EXPECT().Update(mock.Anything, orgTestUserID, orgTestID, testTeamOverridePolicy()).
		Return(nil, &services.TeamOverrideReenableError{
			Groups: []models.OrganizationSettingGroup{
				models.OrganizationSettingGroupModelProviders,
				models.OrganizationSettingGroupAISummary,
			},
		})

	rec := serveOrgSettings(t, svc, orgTestUserID, http.MethodPut, orgOverridesPath, orgOverridesJSON)

	require.Equal(t, http.StatusConflict, rec.Code, rec.Body.String())
	assert.Contains(t, rec.Body.String(), "TEAM_OVERRIDE_SWITCH_IRREVERSIBLE")
	assert.Contains(t, rec.Body.String(), "model_providers, ai_summary")
}

func TestOrganizationTeamOverridePolicy_ErrorMapping(t *testing.T) {
	tests := []struct {
		name     string
		err      error
		want     int
		wantBody string
	}{
		{
			// What OrganizationAuthorizationService returns for a non-member.
			"non-member", fmt.Errorf("%w: %w", services.ErrPermissionDenied, services.ErrOrganizationNotFound),
			http.StatusNotFound, "Organization not found",
		},
		{"a member without the permission", services.ErrPermissionDenied, http.StatusForbidden, "FORBIDDEN"},
		{"failure", errors.New("db down"), http.StatusInternalServerError, "Internal server error"},
	}
	for _, tt := range tests {
		t.Run("get: "+tt.name, func(t *testing.T) {
			svc := mocks.NewMockTeamOverridePolicyServiceInterface(t)
			svc.EXPECT().Get(mock.Anything, orgTestUserID, orgTestID).Return(nil, tt.err)

			rec := serveOrgSettings(t, svc, orgTestUserID, http.MethodGet, orgOverridesPath, "")

			require.Equal(t, tt.want, rec.Code, rec.Body.String())
			assert.Contains(t, rec.Body.String(), tt.wantBody)
			assert.NotContains(t, rec.Body.String(), "db down")
		})
		t.Run("update: "+tt.name, func(t *testing.T) {
			svc := mocks.NewMockTeamOverridePolicyServiceInterface(t)
			svc.EXPECT().Update(mock.Anything, orgTestUserID, orgTestID, mock.Anything).Return(nil, tt.err)

			rec := serveOrgSettings(t, svc, orgTestUserID, http.MethodPut, orgOverridesPath, orgOverridesJSON)

			require.Equal(t, tt.want, rec.Code, rec.Body.String())
			assert.Contains(t, rec.Body.String(), tt.wantBody)
			assert.NotContains(t, rec.Body.String(), "db down")
		})
	}
}

func TestOrganizationTeamOverridePolicy_BadRequests(t *testing.T) {
	const malformedID = orgTestPath + "/not-a-uuid/settings/overrides"
	for _, method := range []string{http.MethodGet, http.MethodPut} {
		t.Run(method+" with a malformed organization id", func(t *testing.T) {
			svc := mocks.NewMockTeamOverridePolicyServiceInterface(t)

			rec := serveOrgSettings(t, svc, orgTestUserID, method, malformedID, orgOverridesJSON)

			require.Equal(t, http.StatusBadRequest, rec.Code, rec.Body.String())
			assert.Contains(t, rec.Body.String(), "organization_id must be a valid UUID")
		})
		t.Run(method+" unauthenticated", func(t *testing.T) {
			svc := mocks.NewMockTeamOverridePolicyServiceInterface(t)

			rec := serveOrgSettings(t, svc, "", method, orgOverridesPath, orgOverridesJSON)

			assert.Equal(t, http.StatusUnauthorized, rec.Code, rec.Body.String())
		})
	}
}

// The body guard claims the PUTs that replace a whole setting only, with or
// without a trailing slash: the other operations of the domain keep their own body rules.
func TestOrganizationSettingsBody(t *testing.T) {
	claimed := func(method, path string) bool {
		_, ok := organizationSettingsBody(httptest.NewRequest(method, path, nil))
		return ok
	}
	assert.True(t, claimed(http.MethodPut, orgOverridesPath))
	assert.True(t, claimed(http.MethodPut, orgOverridesPath+"/"))
	assert.False(t, claimed(http.MethodGet, orgOverridesPath))
	assert.False(t, claimed(http.MethodPatch, orgMemberRolePath))
	assert.False(t, claimed(http.MethodPost, orgTransferPath))
	assert.True(t, claimed(http.MethodPut, orgEmbeddingPath))
	assert.True(t, claimed(http.MethodPut, orgEmbeddingPath+"/"))
	assert.False(t, claimed(http.MethodDelete, orgEmbeddingPath))
	assert.False(t, claimed(http.MethodPost, orgEmbeddingPath+"/validate"))

	body, _ := organizationSettingsBody(httptest.NewRequest(http.MethodPut, orgOverridesPath, nil))
	assert.Equal(t, []string{"model_providers", "search", "ai_summary", "email", "github", "freshness"}, body.required)
	assert.Empty(t, body.nullable, "no group may be null")
}

// The spec's policy schema and the server's setting groups are two lists of the
// same thing. A group added to one and not the other fails here, and so does a
// field the two converters do not carry.
func TestTeamOverridePolicySchemaMatchesTheSettingGroups(t *testing.T) {
	schema := reflect.TypeFor[organizationsgen.OrganizationTeamOverridePolicy]()
	fields := make([]string, 0, schema.NumField())
	for i := range schema.NumField() {
		assert.Equal(t, reflect.Bool, schema.Field(i).Type.Kind(), schema.Field(i).Name)
		fields = append(fields, schema.Field(i).Tag.Get("json"))
	}
	assert.ElementsMatch(t, teamOverrideBodyFields, fields)

	for _, on := range models.AllOrganizationSettingGroups() {
		policy := models.TeamOverridePolicy{on: true}.Normalized()
		assert.Equal(t, policy, teamOverridePolicyFromGen(toGenTeamOverridePolicy(policy)).Normalized(),
			"%s survives the round trip on its own", on)
	}
}

// What a team settings surface answers when the organization does not let
// teams override its group.
func TestTeamOverrideRefusedError(t *testing.T) {
	refused := &services.TeamOverrideRefusedError{
		Group: models.OrganizationSettingGroupModelProviders, OrganizationID: orgTestID,
	}

	apiErr, ok := teamOverrideRefusedError(fmt.Errorf("create provider: %w", refused))

	require.True(t, ok)
	assert.Equal(t, http.StatusForbidden, apiErr.Status)
	assert.Equal(t, "TEAM_OVERRIDE_NOT_ALLOWED", apiErr.Code)
	assert.Contains(t, apiErr.Detail, `"model_providers"`)
	assert.Equal(t, map[string]any{"setting_group": "model_providers", "organization_id": orgTestID}, apiErr.Metadata)

	for _, other := range []error{nil, services.ErrPermissionDenied, errors.New("boom")} {
		apiErr, ok := teamOverrideRefusedError(other)
		assert.False(t, ok)
		assert.Nil(t, apiErr)
	}
}
