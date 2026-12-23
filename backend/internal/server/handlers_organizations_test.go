package server

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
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
	orgTestUserID = "user-1"
	orgTestID     = "7c0a1f0e-52f3-4c39-9a5e-6f2b1f5a1c11"
	orgTestPath   = "/api/v1/organizations"
)

type organizationsContainer struct {
	BaseMockContainer
	organizations services.OrganizationServiceInterface
}

func (c *organizationsContainer) OrganizationService() services.OrganizationServiceInterface {
	return c.organizations
}

func testUserOrganization() models.UserOrganization {
	createdBy := "someone-else"
	return models.UserOrganization{
		Organization: models.Organization{
			ID: orgTestID, Name: "Acme", Slug: "acme", Status: models.OrganizationStatusActive, IsDefault: true,
			AllowTeamOverrides: []byte(`{"internal":true}`), CreatedBy: &createdBy,
			CreatedAt: time.Unix(0, 0).UTC(), UpdatedAt: time.Unix(0, 0).UTC(),
		},
		Role: models.OrganizationRoleMember,
	}
}

func serveOrganizations(
	t *testing.T, svc services.OrganizationServiceInterface, path, userID string,
) (*http.Request, *httptest.ResponseRecorder) {
	t.Helper()
	r := chi.NewRouter()
	srv := &Server{container: &organizationsContainer{organizations: svc}, logger: slog.New(slog.DiscardHandler), router: r}
	srv.setupOrganizationsRoutes(r)
	req := httptest.NewRequest(http.MethodGet, path, nil)
	if userID != "" {
		req = req.WithContext(context.WithValue(req.Context(), contextKeyUserID, userID))
	}
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	return req, rec
}

func TestListOrganizations(t *testing.T) {
	t.Run("the caller's organizations", func(t *testing.T) {
		svc := mocks.NewMockOrganizationServiceInterface(t)
		svc.EXPECT().ListForUser(mock.Anything, orgTestUserID).
			Return([]models.UserOrganization{testUserOrganization()}, nil)

		req, rec := serveOrganizations(t, svc, orgTestPath, orgTestUserID)

		require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
		specconformance.AssertConformsToSpec(t, req, rec)
		assert.JSONEq(t, `{"organizations":[{"id":"`+orgTestID+`","name":"Acme","slug":"acme","status":"active",
			"role":"member","permissions":[],
			"created_at":"1970-01-01T00:00:00Z","updated_at":"1970-01-01T00:00:00Z"}]}`, rec.Body.String(),
			"internal fields such as created_by and allow_team_overrides stay off the wire")
	})
	t.Run("none is an empty array", func(t *testing.T) {
		svc := mocks.NewMockOrganizationServiceInterface(t)
		svc.EXPECT().ListForUser(mock.Anything, orgTestUserID).Return(nil, nil)

		req, rec := serveOrganizations(t, svc, orgTestPath, orgTestUserID)

		specconformance.AssertConformsToSpec(t, req, rec)
		assert.JSONEq(t, `{"organizations":[]}`, rec.Body.String())
	})
}

// organizationPermissionsByRole spells out the wire strings instead of asking
// authz for them, so a wrong grant fails here too.
var organizationPermissionsByRole = map[models.OrganizationRole]string{
	models.OrganizationRoleOwner: `["org.update","org.settings.update","org.audit.read","org.member.invite",
		"org.member.remove","org.member.role.update","org.team.create","org.team.manage","org.transfer"]`,
	models.OrganizationRoleAdmin: `["org.update","org.settings.update","org.audit.read","org.member.invite",
		"org.member.remove","org.member.role.update","org.team.create","org.team.manage"]`,
	models.OrganizationRoleMember: `[]`,
}

func TestOrganizations_PermissionsPerRole(t *testing.T) {
	type payload struct {
		Permissions json.RawMessage `json:"permissions"`
	}
	for role, want := range organizationPermissionsByRole {
		t.Run(string(role), func(t *testing.T) {
			org := testUserOrganization()
			org.Role = role
			svc := mocks.NewMockOrganizationServiceInterface(t)
			svc.EXPECT().ListForUser(mock.Anything, orgTestUserID).Return([]models.UserOrganization{org}, nil)
			svc.EXPECT().GetForUser(mock.Anything, orgTestUserID, orgTestID).Return(&org, nil)

			req, rec := serveOrganizations(t, svc, orgTestPath, orgTestUserID)
			specconformance.AssertConformsToSpec(t, req, rec)
			var list struct {
				Organizations []payload `json:"organizations"`
			}
			require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &list))
			require.Len(t, list.Organizations, 1)
			assert.JSONEq(t, want, string(list.Organizations[0].Permissions))

			req, rec = serveOrganizations(t, svc, orgTestPath+"/"+orgTestID, orgTestUserID)
			specconformance.AssertConformsToSpec(t, req, rec)
			var got payload
			require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &got))
			assert.JSONEq(t, want, string(got.Permissions))
		})
	}
}

func TestGetOrganization(t *testing.T) {
	org := testUserOrganization()
	tests := []struct {
		name string
		org  *models.UserOrganization
		err  error
		want int
	}{
		{"a member reads it", &org, nil, http.StatusOK},
		{"a non-member gets 404", nil, services.ErrOrganizationNotFound, http.StatusNotFound},
		{"a failure is a 500 without details", nil, errors.New("db down"), http.StatusInternalServerError},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			svc := mocks.NewMockOrganizationServiceInterface(t)
			svc.EXPECT().GetForUser(mock.Anything, orgTestUserID, orgTestID).Return(tt.org, tt.err)

			req, rec := serveOrganizations(t, svc, orgTestPath+"/"+orgTestID, orgTestUserID)

			require.Equal(t, tt.want, rec.Code, rec.Body.String())
			specconformance.AssertConformsToSpec(t, req, rec)
			assert.NotContains(t, rec.Body.String(), "db down")
		})
	}
}

func TestOrganizations_RejectedBeforeTheService(t *testing.T) {
	for name, tc := range map[string]struct {
		path, userID string
		want         int
	}{
		"list without a user":   {orgTestPath, "", http.StatusUnauthorized},
		"get without a user":    {orgTestPath + "/" + orgTestID, "", http.StatusUnauthorized},
		"an id that is no UUID": {orgTestPath + "/acme", orgTestUserID, http.StatusBadRequest},
	} {
		t.Run(name, func(t *testing.T) {
			req, rec := serveOrganizations(t, mocks.NewMockOrganizationServiceInterface(t), tc.path, tc.userID)
			require.Equal(t, tc.want, rec.Code, rec.Body.String())
			specconformance.AssertConformsToSpec(t, req, rec)
		})
	}
}
