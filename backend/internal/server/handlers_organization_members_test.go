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
	"github.com/vibexp/vibexp/internal/repositories"
	"github.com/vibexp/vibexp/internal/services"
	"github.com/vibexp/vibexp/internal/services/mocks"
	"github.com/vibexp/vibexp/internal/specconformance"
)

const (
	orgTestTargetID   = "3f1c9a52-0a7e-4d0e-9a55-3f5a7a0c1d22"
	orgMembersPath    = orgTestPath + "/" + orgTestID + "/members"
	orgMemberRolePath = orgMembersPath + "/" + orgTestTargetID
	orgTransferPath   = orgTestPath + "/" + orgTestID + "/transfer-ownership"
	orgTransferBody   = `{"new_owner_id":"` + orgTestTargetID + `"}`
)

type organizationMembersContainer struct {
	BaseMockContainer
	members services.OrganizationMemberServiceInterface
}

func (c *organizationMembersContainer) OrganizationMemberService() services.OrganizationMemberServiceInterface {
	return c.members
}

// serveOrgMembers sends one request as orgTestUserID and checks the response
// against the spec.
func serveOrgMembers(
	t *testing.T, svc services.OrganizationMemberServiceInterface, method, path, body string,
) *httptest.ResponseRecorder {
	t.Helper()
	r := chi.NewRouter()
	srv := &Server{container: &organizationMembersContainer{members: svc}, logger: slog.New(slog.DiscardHandler), router: r}
	srv.setupOrganizationsRoutes(r)
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req = req.WithContext(context.WithValue(req.Context(), contextKeyUserID, orgTestUserID))
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	specconformance.AssertConformsToSpec(t, req, rec)
	return rec
}

func testMemberDetail() models.OrganizationMemberDetail {
	return models.OrganizationMemberDetail{
		UserID: orgTestTargetID, Email: "jane@example.com", Name: "Jane", Role: models.OrganizationRoleAdmin,
		TeamCount: 3, JoinedAt: time.Unix(0, 0).UTC(),
	}
}

const testMemberJSON = `{"user_id":"` + orgTestTargetID + `","email":"jane@example.com","name":"Jane",
	"avatar_url":null,"role":"admin","team_count":3,"joined_at":"1970-01-01T00:00:00Z"}`

func TestListOrganizationMembers(t *testing.T) {
	t.Run("a page", func(t *testing.T) {
		svc := mocks.NewMockOrganizationMemberServiceInterface(t)
		svc.EXPECT().ListMembers(mock.Anything, orgTestUserID, orgTestID,
			repositories.OrganizationMemberFilter{Search: "ja", Limit: 10, Offset: 10}).
			Return([]models.OrganizationMemberDetail{testMemberDetail()}, 11, nil)

		rec := serveOrgMembers(t, svc, http.MethodGet, orgMembersPath+"?page=2&limit=10&search=+ja+", "")

		require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
		assert.JSONEq(t, `{"members":[`+testMemberJSON+`],"total_count":11,"page":2,"per_page":10,"total_pages":2}`,
			rec.Body.String())
	})
	t.Run("defaults, and no match is an empty array", func(t *testing.T) {
		svc := mocks.NewMockOrganizationMemberServiceInterface(t)
		svc.EXPECT().ListMembers(mock.Anything, orgTestUserID, orgTestID,
			repositories.OrganizationMemberFilter{Limit: 20}).Return(nil, 0, nil)

		rec := serveOrgMembers(t, svc, http.MethodGet, orgMembersPath, "")

		assert.JSONEq(t, `{"members":[],"total_count":0,"page":1,"per_page":20,"total_pages":1}`, rec.Body.String())
	})
	for _, query := range []string{"page=0", "page=1000001", "limit=0", "limit=101", "page=x"} {
		t.Run("rejects "+query, func(t *testing.T) {
			rec := serveOrgMembers(t, mocks.NewMockOrganizationMemberServiceInterface(t),
				http.MethodGet, orgMembersPath+"?"+query, "")
			assert.Equal(t, http.StatusBadRequest, rec.Code, rec.Body.String())
		})
	}
	t.Run("a non-member gets 404", func(t *testing.T) {
		svc := mocks.NewMockOrganizationMemberServiceInterface(t)
		svc.EXPECT().ListMembers(mock.Anything, orgTestUserID, orgTestID, mock.Anything).
			Return(nil, 0, services.ErrOrganizationNotFound)

		assert.Equal(t, http.StatusNotFound, serveOrgMembers(t, svc, http.MethodGet, orgMembersPath, "").Code)
	})
}

func TestUpdateOrganizationMemberRole(t *testing.T) {
	member := testMemberDetail()
	svc := mocks.NewMockOrganizationMemberServiceInterface(t)
	svc.EXPECT().UpdateRole(mock.Anything, orgTestUserID, orgTestID, orgTestTargetID, models.OrganizationRoleAdmin).
		Return(&member, nil)

	rec := serveOrgMembers(t, svc, http.MethodPatch, orgMemberRolePath, `{"role":"admin"}`)

	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	assert.JSONEq(t, testMemberJSON, rec.Body.String())
}

func TestTransferOrganizationOwnership(t *testing.T) {
	org := testUserOrganization()
	org.Role = models.OrganizationRoleAdmin
	svc := mocks.NewMockOrganizationMemberServiceInterface(t)
	svc.EXPECT().TransferOwnership(mock.Anything, orgTestUserID, orgTestID, orgTestTargetID).Return(&org, nil)

	rec := serveOrgMembers(t, svc, http.MethodPost, orgTransferPath, orgTransferBody)

	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	assert.Contains(t, rec.Body.String(), `"role":"admin"`)
	assert.NotContains(t, rec.Body.String(), "org.transfer")
}

func TestOrganizationMembers_InvalidRequests(t *testing.T) {
	for name, tc := range map[string]struct{ method, path, body, want string }{
		"unknown role":       {http.MethodPatch, orgMemberRolePath, `{"role":"root"}`, "role must be"},
		"no role":            {http.MethodPatch, orgMemberRolePath, `{}`, "role must be"},
		"malformed body":     {http.MethodPatch, orgMemberRolePath, `{`, "Invalid request body"},
		"user id is no UUID": {http.MethodPatch, orgMembersPath + "/jane", `{"role":"admin"}`, "user_id must be a valid UUID"},
		"no new owner":       {http.MethodPost, orgTransferPath, `{}`, "new_owner_id is required"},
	} {
		t.Run(name, func(t *testing.T) {
			rec := serveOrgMembers(t, mocks.NewMockOrganizationMemberServiceInterface(t), tc.method, tc.path, tc.body)
			require.Equal(t, http.StatusBadRequest, rec.Code, rec.Body.String())
			assert.Contains(t, rec.Body.String(), tc.want)
		})
	}
}

func TestOrganizationMembers_ErrorMapping(t *testing.T) {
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
		{"no permission", services.ErrPermissionDenied, http.StatusForbidden, "FORBIDDEN"},
		{"owner only", services.ErrOrganizationOwnerOnly, http.StatusForbidden, "Only an organization owner"},
		{"last owner", services.ErrLastOrganizationOwner, http.StatusConflict, "LAST_ORGANIZATION_OWNER"},
		{"unknown target", repositories.ErrOrganizationMemberNotFound, http.StatusNotFound, "not a member"},
		{"failure", errors.New("db down"), http.StatusInternalServerError, "Internal server error"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			svc := mocks.NewMockOrganizationMemberServiceInterface(t)
			svc.EXPECT().UpdateRole(mock.Anything, orgTestUserID, orgTestID, orgTestTargetID, mock.Anything).
				Return(nil, tt.err)

			rec := serveOrgMembers(t, svc, http.MethodPatch, orgMemberRolePath, `{"role":"admin"}`)

			require.Equal(t, tt.want, rec.Code, rec.Body.String())
			assert.Contains(t, rec.Body.String(), tt.wantBody)
			assert.NotContains(t, rec.Body.String(), "db down")
		})
	}

	t.Run("transfer to oneself", func(t *testing.T) {
		svc := mocks.NewMockOrganizationMemberServiceInterface(t)
		svc.EXPECT().TransferOwnership(mock.Anything, orgTestUserID, orgTestID, orgTestTargetID).
			Return(nil, services.ErrOrganizationTransferToSelf)
		rec := serveOrgMembers(t, svc, http.MethodPost, orgTransferPath, orgTransferBody)
		assert.Equal(t, http.StatusBadRequest, rec.Code, rec.Body.String())
	})
}

func TestRemoveOrganizationMember(t *testing.T) {
	const heir = "7f1c9a52-0a7e-4d0e-9a55-3f5a7a0c1d33"
	tests := []struct {
		name, query, wantHeir string
		err                   error
		wantStatus            int
		wantBody              string
	}{
		{name: "removed", wantStatus: http.StatusNoContent},
		{name: "teams to a named member", query: "?new_team_owner_id=" + heir, wantHeir: heir, wantStatus: http.StatusNoContent},
		{name: "not allowed", err: services.ErrPermissionDenied, wantStatus: http.StatusForbidden},
		{name: "an owner, by an admin", err: services.ErrOrganizationOwnerOnly, wantStatus: http.StatusForbidden, wantBody: "remove an owner"},
		{name: "the last owner", err: services.ErrLastOrganizationOwner, wantStatus: http.StatusConflict, wantBody: "LAST_ORGANIZATION_OWNER"},
		{name: "themselves", err: services.ErrOrganizationRemoveSelf, wantStatus: http.StatusBadRequest, wantBody: "remove yourself"},
		{name: "bad team owner", err: services.ErrInvalidTeamOwner, wantStatus: http.StatusBadRequest, wantBody: "new_team_owner_id"},
		{name: "not a member", err: repositories.ErrOrganizationMemberNotFound, wantStatus: http.StatusNotFound},
		{name: "unknown organization", err: services.ErrOrganizationNotFound, wantStatus: http.StatusNotFound},
		{name: "failure", err: errors.New("boom"), wantStatus: http.StatusInternalServerError},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			svc := mocks.NewMockOrganizationMemberServiceInterface(t)
			svc.EXPECT().RemoveMember(mock.Anything, orgTestUserID, orgTestID, orgTestTargetID, tt.wantHeir).Return(tt.err)
			rec := serveOrgMembers(t, svc, http.MethodDelete, orgMemberRolePath+tt.query, "")
			assert.Equal(t, tt.wantStatus, rec.Code)
			assert.Contains(t, rec.Body.String(), tt.wantBody)
		})
	}
	t.Run("invalid team owner id", func(t *testing.T) {
		rec := serveOrgMembers(t, mocks.NewMockOrganizationMemberServiceInterface(t),
			http.MethodDelete, orgMemberRolePath+"?new_team_owner_id=x", "")
		assert.Equal(t, http.StatusBadRequest, rec.Code)
	})
}
