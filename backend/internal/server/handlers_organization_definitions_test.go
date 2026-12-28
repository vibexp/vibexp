package server

import (
	"context"
	"encoding/json"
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
	"github.com/vibexp/vibexp/internal/repositories"
	"github.com/vibexp/vibexp/internal/services"
	"github.com/vibexp/vibexp/internal/services/mocks"
	"github.com/vibexp/vibexp/internal/specconformance"
)

const (
	orgDefinitionID   = "7b7f3f0e-3f0e-4d57-9d3f-0d6a0b1c2d3e"
	orgStatusesURL    = orgTestPath + "/" + orgTestID + "/settings/statuses"
	orgStatusURL      = orgStatusesURL + "/" + orgDefinitionID
	orgTypesURL       = orgTestPath + "/" + orgTestID + "/settings/types"
	orgTypeURL        = orgTypesURL + "/" + orgDefinitionID
	orgStatusJSON     = `{"resource_type":"artifact","slug":"in-review","name":"In review"}`
	orgTypeJSON       = `{"resource_type":"artifacts","slug":"runbook","name":"Runbook"}`
	orgStatusNameJSON = `{"name":"In review"}`
)

var orgDefinitionNow = time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)

type orgDefinitionsContainer struct {
	BaseMockContainer
	statuses *mocks.MockOrganizationStatusServiceInterface
	types    *mocks.MockOrganizationTypeServiceInterface
}

func (c *orgDefinitionsContainer) OrganizationStatusService() services.OrganizationStatusServiceInterface {
	return c.statuses
}

func (c *orgDefinitionsContainer) OrganizationTypeService() services.OrganizationTypeServiceInterface {
	return c.types
}

func newOrgDefinitionsContainer(t *testing.T) *orgDefinitionsContainer {
	t.Helper()
	return &orgDefinitionsContainer{
		statuses: mocks.NewMockOrganizationStatusServiceInterface(t),
		types:    mocks.NewMockOrganizationTypeServiceInterface(t),
	}
}

// serveOrgDefinition sends one request and checks the response against the spec.
// An empty userID sends it unauthenticated.
func serveOrgDefinition(
	t *testing.T, c *orgDefinitionsContainer, userID, method, path, body string,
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

func orgManagedStatus() *services.ManagedStatus {
	id := orgDefinitionID
	return &services.ManagedStatus{
		CatalogStatus: services.CatalogStatus{
			ID: &id, Slug: "in-review", Name: "In review", Source: models.DefinitionSourceOrganization, IsLive: true,
			CreatedAt: &orgDefinitionNow, UpdatedAt: &orgDefinitionNow,
		},
		ResourceType: "artifact", UsageCount: 3,
	}
}

func orgTypeModel() *models.Type {
	return &models.Type{
		ID: orgDefinitionID, OrganizationID: orgTestID, ResourceType: "artifacts", Slug: "runbook", Name: "Runbook",
		CreatedAt: orgDefinitionNow, UpdatedAt: orgDefinitionNow,
	}
}

// orgDefinitionOps is every operation with a valid request, and how its service
// call is made to answer err.
var orgDefinitionOps = map[string]struct {
	method, path, body string
	fail               func(c *orgDefinitionsContainer, err error)
}{
	"list statuses": {http.MethodGet, orgStatusesURL + "?resource_type=artifact", "", func(c *orgDefinitionsContainer, err error) {
		c.statuses.EXPECT().List(mock.Anything, orgTestUserID, orgTestID, "artifact").Return(nil, err)
	}},
	"create status": {http.MethodPost, orgStatusesURL, orgStatusJSON, func(c *orgDefinitionsContainer, err error) {
		c.statuses.EXPECT().Create(mock.Anything, mock.Anything).Return(nil, err)
	}},
	"rename status": {http.MethodPatch, orgStatusURL, orgStatusNameJSON, func(c *orgDefinitionsContainer, err error) {
		c.statuses.EXPECT().Rename(mock.Anything, orgTestUserID, orgTestID, orgDefinitionID, "In review").Return(nil, err)
	}},
	"delete status": {http.MethodDelete, orgStatusURL, "", func(c *orgDefinitionsContainer, err error) {
		c.statuses.EXPECT().Delete(mock.Anything, orgTestUserID, orgTestID, orgDefinitionID).Return(nil, err)
	}},
	"list types": {http.MethodGet, orgTypesURL + "?resource_type=artifacts", "", func(c *orgDefinitionsContainer, err error) {
		c.types.EXPECT().List(mock.Anything, orgTestUserID, orgTestID, "artifacts").Return(nil, err)
	}},
	"create type": {http.MethodPost, orgTypesURL, orgTypeJSON, func(c *orgDefinitionsContainer, err error) {
		c.types.EXPECT().Create(mock.Anything, mock.Anything).Return(nil, err)
	}},
	"delete type": {http.MethodDelete, orgTypeURL, "", func(c *orgDefinitionsContainer, err error) {
		c.types.EXPECT().Delete(mock.Anything, orgTestUserID, orgTestID, orgDefinitionID).Return(err)
	}},
	"preview promote status": {
		http.MethodGet, orgStatusesURL + "/promote-preview?resource_type=artifact&slug=in-review", "",
		func(c *orgDefinitionsContainer, err error) {
			c.statuses.EXPECT().PreviewPromote(
				mock.Anything, orgTestUserID, orgTestID, "artifact", "in-review",
			).Return(nil, err)
		},
	},
	"promote status": {
		http.MethodPost, orgStatusesURL + "/promote", `{"resource_type":"artifact","slug":"in-review"}`,
		func(c *orgDefinitionsContainer, err error) {
			c.statuses.EXPECT().Promote(mock.Anything, mock.Anything).Return(nil, err)
		},
	},
	"preview promote type": {
		http.MethodGet, orgTypesURL + "/promote-preview?resource_type=artifacts&slug=runbook", "",
		func(c *orgDefinitionsContainer, err error) {
			c.types.EXPECT().PreviewPromote(
				mock.Anything, orgTestUserID, orgTestID, "artifacts", "runbook",
			).Return(nil, err)
		},
	},
	"promote type": {
		http.MethodPost, orgTypesURL + "/promote", `{"resource_type":"artifacts","slug":"runbook"}`,
		func(c *orgDefinitionsContainer, err error) {
			c.types.EXPECT().Promote(mock.Anything, mock.Anything).Return(nil, err)
		},
	},
}

func TestOrganizationStatuses_Success(t *testing.T) {
	c := newOrgDefinitionsContainer(t)
	c.statuses.EXPECT().List(mock.Anything, orgTestUserID, orgTestID, "artifact").Return([]services.ManagedStatus{
		{
			CatalogStatus: services.CatalogStatus{
				Slug: "active", Name: "Active", IsSystem: true, Source: models.DefinitionSourceSystem, IsLive: true,
			},
			ResourceType: "artifact", UsageCount: 9,
		},
		*orgManagedStatus(),
	}, nil)
	rec := serveOrgDefinition(t, c, orgTestUserID, http.MethodGet, orgStatusesURL+"?resource_type=artifact", "")
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	const custom = `{"id":"` + orgDefinitionID + `","resource_type":"artifact","slug":"in-review","name":"In review",
		"is_system":false,"source":"organization","is_live":true,"usage_count":3,
		"created_at":"2026-12-01T10:00:00Z","updated_at":"2026-12-01T10:00:00Z"}`
	assert.JSONEq(t, `{"statuses":[{"resource_type":"artifact","slug":"active","name":"Active","is_system":true,
		"source":"system","is_live":true,"usage_count":9},`+custom+`]}`, rec.Body.String())

	c.statuses.EXPECT().Create(mock.Anything, services.CreateOrganizationStatusParams{
		OrganizationID: orgTestID, UserID: orgTestUserID, ResourceType: "artifact", Slug: "in-review", Name: "In review",
	}).Return(orgManagedStatus(), nil)
	rec = serveOrgDefinition(t, c, orgTestUserID, http.MethodPost, orgStatusesURL, orgStatusJSON)
	require.Equal(t, http.StatusCreated, rec.Code, rec.Body.String())
	assert.JSONEq(t, custom, rec.Body.String())

	c.statuses.EXPECT().Rename(mock.Anything, orgTestUserID, orgTestID, orgDefinitionID, "In review").
		Return(orgManagedStatus(), nil)
	rec = serveOrgDefinition(t, c, orgTestUserID, http.MethodPatch, orgStatusURL, orgStatusNameJSON)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	assert.JSONEq(t, custom, rec.Body.String())

	c.statuses.EXPECT().Delete(mock.Anything, orgTestUserID, orgTestID, orgDefinitionID).
		Return(&services.StatusDeletion{ReassignedCount: 3, ReassignedTo: "active"}, nil)
	rec = serveOrgDefinition(t, c, orgTestUserID, http.MethodDelete, orgStatusURL, "")
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	assert.JSONEq(t, `{"reassigned_count":3,"reassigned_to":"active"}`, rec.Body.String())
}

func TestOrganizationTypes_Success(t *testing.T) {
	c := newOrgDefinitionsContainer(t)
	c.types.EXPECT().List(mock.Anything, orgTestUserID, orgTestID, "artifacts").Return([]models.Type{*orgTypeModel()}, nil)
	rec := serveOrgDefinition(t, c, orgTestUserID, http.MethodGet, orgTypesURL+"?resource_type=artifacts", "")
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	var list struct {
		Types      []map[string]any `json:"types"`
		TotalCount int              `json:"total_count"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &list))
	assert.Equal(t, 1, list.TotalCount)
	require.Len(t, list.Types, 1)
	assert.Equal(t, "organization", list.Types[0]["source"])
	assert.Equal(t, orgDefinitionID, list.Types[0]["id"])

	c.types.EXPECT().Create(mock.Anything, services.CreateOrganizationTypeParams{
		OrganizationID: orgTestID, UserID: orgTestUserID, ResourceType: "artifacts", Slug: "runbook", Name: "Runbook",
	}).Return(orgTypeModel(), nil)
	rec = serveOrgDefinition(t, c, orgTestUserID, http.MethodPost, orgTypesURL, orgTypeJSON)
	require.Equal(t, http.StatusCreated, rec.Code, rec.Body.String())

	c.types.EXPECT().Delete(mock.Anything, orgTestUserID, orgTestID, orgDefinitionID).Return(nil)
	rec = serveOrgDefinition(t, c, orgTestUserID, http.MethodDelete, orgTypeURL, "")
	require.Equal(t, http.StatusNoContent, rec.Code, rec.Body.String())
}

func TestOrganizationDefinitions_EmptyListsAreArrays(t *testing.T) {
	c := newOrgDefinitionsContainer(t)
	c.statuses.EXPECT().List(mock.Anything, orgTestUserID, orgTestID, "artifact").Return(nil, nil)
	c.types.EXPECT().List(mock.Anything, orgTestUserID, orgTestID, "artifacts").Return(nil, nil)
	rec := serveOrgDefinition(t, c, orgTestUserID, http.MethodGet, orgStatusesURL+"?resource_type=artifact", "")
	assert.JSONEq(t, `{"statuses":[]}`, rec.Body.String())
	rec = serveOrgDefinition(t, c, orgTestUserID, http.MethodGet, orgTypesURL+"?resource_type=artifacts", "")
	assert.JSONEq(t, `{"types":[],"total_count":0}`, rec.Body.String())
}

func TestOrganizationDefinitions_CommonErrors(t *testing.T) {
	for name, op := range orgDefinitionOps {
		for _, tt := range []struct {
			err        error
			want       int
			wantInBody string
		}{
			{
				fmt.Errorf("%w: %w", services.ErrPermissionDenied, services.ErrOrganizationNotFound),
				http.StatusNotFound, "Organization not found",
			},
			{services.ErrPermissionDenied, http.StatusForbidden, "FORBIDDEN"},
			{errors.New("db down"), http.StatusInternalServerError, "Internal server error"},
		} {
			t.Run(fmt.Sprintf("%s: %d", name, tt.want), func(t *testing.T) {
				c := newOrgDefinitionsContainer(t)
				op.fail(c, tt.err)
				rec := serveOrgDefinition(t, c, orgTestUserID, op.method, op.path, op.body)
				require.Equal(t, tt.want, rec.Code, rec.Body.String())
				assert.Contains(t, rec.Body.String(), tt.wantInBody)
				assert.NotContains(t, rec.Body.String(), "db down")
			})
		}
		// Strict mocks: neither request may reach a service.
		t.Run(name+": unauthenticated", func(t *testing.T) {
			rec := serveOrgDefinition(t, newOrgDefinitionsContainer(t), "", op.method, op.path, op.body)
			assert.Equal(t, http.StatusUnauthorized, rec.Code, rec.Body.String())
		})
		t.Run(name+": malformed ids", func(t *testing.T) {
			for _, id := range []string{orgTestID, orgDefinitionID} {
				if !strings.Contains(op.path, id) {
					continue
				}
				path := strings.Replace(op.path, id, "not-a-uuid", 1)
				rec := serveOrgDefinition(t, newOrgDefinitionsContainer(t), orgTestUserID, op.method, path, op.body)
				assert.Equal(t, http.StatusBadRequest, rec.Code, rec.Body.String())
			}
		})
	}
}

func TestOrganizationDefinitions_ServiceErrors(t *testing.T) {
	teams := &repositories.SlugUsedByTeamsError{TeamNames: []string{"Alpha", "Beta"}, TeamCount: 2}
	manyTeams := &repositories.SlugUsedByTeamsError{TeamNames: []string{"A", "B", "C", "D", "E"}, TeamCount: 8}
	for _, tt := range []struct {
		op   string
		err  error
		want int
		body string
	}{
		{"create status", teams, http.StatusConflict, "Alpha, Beta. Promote it to the organization instead"},
		{"create status", manyTeams, http.StatusConflict, "A, B, C, D, E and 3 more"},
		{"create status", repositories.ErrTeamStatusExists, http.StatusConflict, "RESOURCE_EXISTS"},
		{"create status", services.ErrStatusReserved, http.StatusConflict, "RESOURCE_EXISTS"},
		{"create status", services.ErrStatusSlugInvalid, http.StatusBadRequest, "BAD_REQUEST"},
		{"create status", services.ErrOrganizationStatusLimitReached, http.StatusBadRequest, "BAD_REQUEST"},
		{"list statuses", services.ErrStatusResourceTypeUnsupported, http.StatusBadRequest, "BAD_REQUEST"},
		{"rename status", services.ErrStatusNameRequired, http.StatusBadRequest, "BAD_REQUEST"},
		{"rename status", repositories.ErrTeamStatusNotFound, http.StatusNotFound, "RESOURCE_NOT_FOUND"},
		{"delete status", repositories.ErrTeamStatusNotFound, http.StatusNotFound, "RESOURCE_NOT_FOUND"},
		{"list types", services.ErrTypeResourceTypeUnsupported, http.StatusBadRequest, "BAD_REQUEST"},
		{"create type", teams, http.StatusConflict, "Alpha, Beta"},
		{"create type", repositories.ErrTypeAlreadyExists, http.StatusConflict, "RESOURCE_EXISTS"},
		{"create type", services.ErrTypeSlugInvalid, http.StatusBadRequest, "BAD_REQUEST"},
		{"delete type", repositories.ErrTypeNotFound, http.StatusNotFound, "RESOURCE_NOT_FOUND"},
	} {
		t.Run(fmt.Sprintf("%s: %v", tt.op, tt.err), func(t *testing.T) {
			op, c := orgDefinitionOps[tt.op], newOrgDefinitionsContainer(t)
			op.fail(c, tt.err)
			rec := serveOrgDefinition(t, c, orgTestUserID, op.method, op.path, op.body)
			require.Equal(t, tt.want, rec.Code, rec.Body.String())
			assert.Contains(t, rec.Body.String(), tt.body)
		})
	}
}

// Settings access is not content access: the refusal says how many resources are
// in the way, never which.
func TestOrganizationDefinitions_LockedResourcesAreCountedNotNamed(t *testing.T) {
	for name, reason := range map[string]error{
		"delete status": repositories.ErrTeamStatusUsedByLockedResource,
		"delete type":   repositories.ErrTypeUsedByLockedResource,
	} {
		op, c := orgDefinitionOps[name], newOrgDefinitionsContainer(t)
		op.fail(c, &repositories.LockedResourcesCountError{Reason: reason, Count: 4})
		rec := serveOrgDefinition(t, c, orgTestUserID, op.method, op.path, "")
		require.Equal(t, http.StatusLocked, rec.Code, rec.Body.String())
		var problem struct {
			Detail   string         `json:"detail"`
			Metadata map[string]any `json:"metadata"`
		}
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &problem))
		assert.Equal(t, map[string]any{"locked_count": float64(4)}, problem.Metadata)
		assert.Contains(t, problem.Detail, "use this "+strings.TrimPrefix(name, "delete "))
	}
}

func TestOrganizationDefinitions_BodiesAreExact(t *testing.T) {
	for _, tt := range []struct{ op, body, want string }{
		{"create status", `{"resource_type":"artifact","slug":"in-review"}`, "missing required field(s): name"},
		{"create status", strings.Replace(orgStatusJSON, "{", `{"team_id":"x",`, 1), "unknown field(s): team_id"},
		{"create type", `{"slug":"runbook","name":"Runbook"}`, "missing required field(s): resource_type"},
		{"rename status", `{"name":"X","slug":"other"}`, "unknown field(s): slug"},
		{"rename status", `{}`, "missing required field(s): name"},
		{"rename status", ``, msgInvalidRequestBody},
	} {
		op := orgDefinitionOps[tt.op]
		rec := serveOrgDefinition(t, newOrgDefinitionsContainer(t), orgTestUserID, op.method, op.path, tt.body)
		require.Equal(t, http.StatusBadRequest, rec.Code, rec.Body.String())
		assert.Contains(t, rec.Body.String(), tt.want)
	}
	for _, path := range []string{orgStatusesURL, orgTypesURL} {
		rec := serveOrgDefinition(t, newOrgDefinitionsContainer(t), orgTestUserID, http.MethodGet, path, "")
		assert.Equal(t, http.StatusBadRequest, rec.Code, path)
	}
}
