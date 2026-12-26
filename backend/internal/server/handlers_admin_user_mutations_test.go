package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/vibexp/vibexp/internal/config"
	"github.com/vibexp/vibexp/internal/models"
	admingen "github.com/vibexp/vibexp/internal/server/gen/admin"
	"github.com/vibexp/vibexp/internal/services"
	"github.com/vibexp/vibexp/internal/services/activities"
	servicesmocks "github.com/vibexp/vibexp/internal/services/mocks"
	"github.com/vibexp/vibexp/internal/specconformance"
)

func adminUserDetailNamed(id, name string) *models.AdminUserDetail {
	return &models.AdminUserDetail{
		ID:            id,
		Email:         "target@example.com",
		Name:          name,
		Status:        models.UserStatusActive,
		CreatedAt:     time.Now(),
		Organizations: []models.AdminUserOrganization{},
	}
}

func patchUserRequest(t *testing.T, id string, body any) *http.Request {
	t.Helper()
	raw, err := json.Marshal(body)
	require.NoError(t, err)
	req := httptest.NewRequest("PATCH", "/api/v1/admin/users/"+id, bytes.NewReader(raw))
	req.Header.Set("Content-Type", "application/json")
	return req
}

// TestUpdateAdminUser_Success renames a user and asserts the RESULT, not just a
// 200 — a converter that dropped the field would still return 200.
func TestUpdateAdminUser_Success(t *testing.T) {
	id := uuid.NewString()
	mockAdmin := servicesmocks.NewMockAdminServiceInterface(t)
	mockAdmin.On("UpdateUserName", mock.Anything, id, "Renamed").
		Return(adminUserDetailNamed(id, "Renamed"), nil)
	srv := newAdminTestServer(&config.Config{}, &adminMockContainer{adminService: mockAdmin})

	req := patchUserRequest(t, id, map[string]string{"name": "Renamed"})
	rr := httptest.NewRecorder()
	mountAdminStrictRouter(srv).ServeHTTP(rr, req)

	require.Equal(t, http.StatusOK, rr.Code)
	var resp admingen.AdminUserDetail
	require.NoError(t, json.Unmarshal(rr.Body.Bytes(), &resp))
	assert.Equal(t, "Renamed", resp.Name)

	specconformance.AssertConformsToSpec(t, req, rr)
}

func TestUpdateAdminUser_UnknownIDReturns404(t *testing.T) {
	id := uuid.NewString()
	mockAdmin := servicesmocks.NewMockAdminServiceInterface(t)
	mockAdmin.On("UpdateUserName", mock.Anything, id, "Renamed").Return(nil, nil)
	srv := newAdminTestServer(&config.Config{}, &adminMockContainer{adminService: mockAdmin})

	req := patchUserRequest(t, id, map[string]string{"name": "Renamed"})
	rr := httptest.NewRecorder()
	mountAdminStrictRouter(srv).ServeHTTP(rr, req)

	require.Equal(t, http.StatusNotFound, rr.Code)
	specconformance.AssertConformsToSpec(t, req, rr)
}

func TestUpdateAdminUser_ServiceErrorReturns500(t *testing.T) {
	id := uuid.NewString()
	mockAdmin := servicesmocks.NewMockAdminServiceInterface(t)
	mockAdmin.On("UpdateUserName", mock.Anything, id, "Renamed").Return(nil, errors.New("db down"))
	srv := newAdminTestServer(&config.Config{}, &adminMockContainer{adminService: mockAdmin})

	req := patchUserRequest(t, id, map[string]string{"name": "Renamed"})
	rr := httptest.NewRecorder()
	mountAdminStrictRouter(srv).ServeHTTP(rr, req)

	require.Equal(t, http.StatusInternalServerError, rr.Code)
}

// TestDeleteAdminUser_Success is the allowed path: 204 and no body.
func TestDeleteAdminUser_Success(t *testing.T) {
	id := uuid.NewString()
	mockAdmin := servicesmocks.NewMockAdminServiceInterface(t)
	mockAdmin.On("DeleteUser", mock.Anything, mock.Anything, id, mock.Anything).
		Return(&services.AdminDeletedUser{Email: "target@example.com"}, nil)
	srv := newAdminTestServer(&config.Config{}, &adminMockContainer{adminService: mockAdmin})

	req := httptest.NewRequest("DELETE", "/api/v1/admin/users/"+id, nil)
	rr := httptest.NewRecorder()
	mountAdminStrictRouter(srv).ServeHTTP(rr, req)

	require.Equal(t, http.StatusNoContent, rr.Code)
	assert.Empty(t, rr.Body.String())
	specconformance.AssertConformsToSpec(t, req, rr)
}

// TestDeleteAdminUser_RefusalsReturn409 covers every refusal: each is the one
// documented 409, a problem document that says why and names no team.
func TestDeleteAdminUser_RefusalsReturn409(t *testing.T) {
	tests := []struct {
		name    string
		err     error
		wantMsg string
	}{
		{"self-delete", &services.ErrAdminDeleteSelf{}, "cannot delete their own account"},
		{
			"config-listed instance admin",
			&services.ErrAdminDeleteInstanceAdmin{Email: "root@example.com"},
			"configured instance admin",
		},
		{"only organization owner", &services.ErrAdminDeleteOrganizationOwner{}, "only owner of an organization"},
		{"nobody to take a team", &services.ErrAdminDeleteNoTeamOwner{}, "no other owner or admin to take it"},
		{"already deleted", &services.ErrAdminDeleteAlreadyDeleted{}, "already deleted"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			id := uuid.NewString()
			mockAdmin := servicesmocks.NewMockAdminServiceInterface(t)
			mockAdmin.On("DeleteUser", mock.Anything, mock.Anything, id, mock.Anything).
				Return(nil, tc.err)
			srv := newAdminTestServer(&config.Config{}, &adminMockContainer{adminService: mockAdmin})

			req := httptest.NewRequest("DELETE", "/api/v1/admin/users/"+id, nil)
			rr := httptest.NewRecorder()
			mountAdminStrictRouter(srv).ServeHTTP(rr, req)

			require.Equal(t, http.StatusConflict, rr.Code)
			assert.Equal(t, "application/problem+json", rr.Header().Get("Content-Type"))
			assert.Contains(t, rr.Body.String(), tc.wantMsg)
			assert.NotContains(t, rr.Body.String(), "blockers")
			specconformance.AssertConformsToSpec(t, req, rr)
		})
	}
}

func TestDeleteAdminUser_UnknownIDReturns404(t *testing.T) {
	id := uuid.NewString()
	mockAdmin := servicesmocks.NewMockAdminServiceInterface(t)
	mockAdmin.On("DeleteUser", mock.Anything, mock.Anything, id, mock.Anything).Return(nil, nil)
	srv := newAdminTestServer(&config.Config{}, &adminMockContainer{adminService: mockAdmin})

	req := httptest.NewRequest("DELETE", "/api/v1/admin/users/"+id, nil)
	rr := httptest.NewRecorder()
	mountAdminStrictRouter(srv).ServeHTTP(rr, req)

	require.Equal(t, http.StatusNotFound, rr.Code)
	specconformance.AssertConformsToSpec(t, req, rr)
}

func TestDeleteAdminUser_ServiceErrorReturns500(t *testing.T) {
	id := uuid.NewString()
	mockAdmin := servicesmocks.NewMockAdminServiceInterface(t)
	mockAdmin.On("DeleteUser", mock.Anything, mock.Anything, id, mock.Anything).
		Return(nil, errors.New("db down"))
	srv := newAdminTestServer(&config.Config{}, &adminMockContainer{adminService: mockAdmin})

	req := httptest.NewRequest("DELETE", "/api/v1/admin/users/"+id, nil)
	rr := httptest.NewRecorder()
	mountAdminStrictRouter(srv).ServeHTTP(rr, req)

	require.Equal(t, http.StatusInternalServerError, rr.Code)
}

// TestAdminUserMutations_RecordActivity asserts both mutations write an audit
// row attributed to the ACTING ADMIN. That attribution is load-bearing for the
// delete: activities.user_id is ON DELETE CASCADE, so a row owned by the target
// would be erased by the very delete it records.
func TestAdminUserMutations_RecordActivity(t *testing.T) {
	tests := []struct {
		name     string
		wantType string
		run      func(*testing.T, *servicesmocks.MockAdminServiceInterface, string) *http.Request
	}{
		{
			name:     "update",
			wantType: activities.ActivityTypeAdminUserUpdated,
			run: func(t *testing.T, m *servicesmocks.MockAdminServiceInterface, id string) *http.Request {
				m.On("UpdateUserName", mock.Anything, id, "Renamed").
					Return(adminUserDetailNamed(id, "Renamed"), nil)
				return patchUserRequest(t, id, map[string]string{"name": "Renamed"})
			},
		},
		{
			name:     "delete",
			wantType: activities.ActivityTypeAdminUserDeleted,
			run: func(t *testing.T, m *servicesmocks.MockAdminServiceInterface, id string) *http.Request {
				m.On("DeleteUser", mock.Anything, mock.Anything, id, mock.Anything).
					Return(&services.AdminDeletedUser{Email: "target@example.com"}, nil)
				return httptest.NewRequest("DELETE", "/api/v1/admin/users/"+id, nil)
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			targetID := uuid.NewString()
			actingID := uuid.NewString()

			mockAdmin := servicesmocks.NewMockAdminServiceInterface(t)
			req := tc.run(t, mockAdmin, targetID)

			activitySvc := &MockActivityService{}
			activitySvc.On("RecordResourceActivity",
				mock.Anything,
				actingID,
				tc.wantType,
				activities.EntityTypeUser,
				mock.MatchedBy(func(entityID *string) bool {
					return entityID != nil && *entityID == targetID
				}),
				mock.Anything,
				mock.MatchedBy(func(md map[string]interface{}) bool {
					// The email must be captured BEFORE the delete, or the audit
					// row names nobody.
					return md["target_user_id"] == targetID && md["target_email"] == "target@example.com"
				}),
			).Return(nil).Once()

			srv := newAdminTestServer(&config.Config{}, &adminMockContainer{
				adminService:    mockAdmin,
				activityService: activitySvc,
			})

			req = req.WithContext(context.WithValue(req.Context(), contextKeyUserID, actingID))
			rr := httptest.NewRecorder()
			mountAdminStrictRouter(srv).ServeHTTP(rr, req)

			require.Contains(t, []int{http.StatusOK, http.StatusNoContent}, rr.Code)
			activitySvc.AssertExpectations(t)
		})
	}
}

// TestDeleteAdminUser_PassesActingAdminAndPredicate proves the handler supplies
// the two things the guards need. A stubbed-out predicate would silently disable
// the config-admin protection on the epic's only destructive endpoint.
func TestDeleteAdminUser_PassesActingAdminAndPredicate(t *testing.T) {
	targetID := uuid.NewString()
	actingID := uuid.NewString()

	cfg := &config.Config{}
	cfg.Auth.InstanceAdmins = []string{"root@example.com"}

	mockAdmin := servicesmocks.NewMockAdminServiceInterface(t)
	mockAdmin.On("DeleteUser",
		mock.Anything,
		actingID,
		targetID,
		mock.MatchedBy(func(p services.InstanceAdminPredicate) bool {
			return isVerifiedRootPredicate(p, "root@example.com", "someone@example.com")
		}),
	).Return(&services.AdminDeletedUser{Email: "target@example.com"}, nil)

	srv := newAdminTestServer(cfg, &adminMockContainer{adminService: mockAdmin})

	req := httptest.NewRequest("DELETE", "/api/v1/admin/users/"+targetID, nil)
	req = req.WithContext(context.WithValue(req.Context(), contextKeyUserID, actingID))
	rr := httptest.NewRecorder()
	mountAdminStrictRouter(srv).ServeHTTP(rr, req)

	require.Equal(t, http.StatusNoContent, rr.Code)
}
