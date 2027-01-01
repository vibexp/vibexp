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

	"github.com/vibexp/vibexp/internal/authz"
	"github.com/vibexp/vibexp/internal/models"
	"github.com/vibexp/vibexp/internal/repositories"
	"github.com/vibexp/vibexp/internal/services"
	"github.com/vibexp/vibexp/internal/services/mocks"
	"github.com/vibexp/vibexp/internal/specconformance"
)

const orgTeamsPath = orgTestPath + "/" + orgTestID + "/teams"

func serveOrgTeams(t *testing.T, svc services.TeamServiceInterface, query string) *httptest.ResponseRecorder {
	t.Helper()
	r := chi.NewRouter()
	srv := &Server{container: &teamAuthzContainer{teamSvc: svc}, logger: slog.New(slog.DiscardHandler), router: r}
	srv.setupOrganizationsRoutes(r)
	req := httptest.NewRequest(http.MethodGet, orgTeamsPath+query, nil)
	req = req.WithContext(context.WithValue(req.Context(), contextKeyUserID, orgTestUserID))
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	specconformance.AssertConformsToSpec(t, req, rec)
	return rec
}

func TestListOrganizationTeams(t *testing.T) {
	t.Run("a page", func(t *testing.T) {
		svc := mocks.NewMockTeamServiceInterface(t)
		svc.EXPECT().ListOrganizationTeams(mock.Anything, orgTestUserID, orgTestID,
			repositories.OrganizationTeamFilter{Search: "eng", Limit: 10, Offset: 10}).
			Return([]models.OrganizationTeam{{
				ID: orgTestID, Name: "Engineering", Slug: "engineering", OwnerID: orgTestTargetID, OwnerName: "Jane",
				OwnerEmail: "jane@example.com", MemberCount: 4, CreatedAt: time.Unix(0, 0).UTC(),
				Permissions: []string{"team.update", "member.add"},
			}}, 11, nil)

		rec := serveOrgTeams(t, svc, "?page=2&limit=10&search=+eng+")

		require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
		assert.JSONEq(t, `{"teams":[{"id":"`+orgTestID+`","name":"Engineering","slug":"engineering","description":"",
			"owner":{"user_id":"`+orgTestTargetID+`","name":"Jane","email":"jane@example.com"},"member_count":4,
			"created_at":"1970-01-01T00:00:00Z","permissions":["team.update","member.add"]}],"total_count":11,"page":2,"per_page":10,"total_pages":2}`,
			rec.Body.String())
	})
	t.Run("no permissions is an empty array", func(t *testing.T) {
		svc := mocks.NewMockTeamServiceInterface(t)
		svc.EXPECT().ListOrganizationTeams(mock.Anything, orgTestUserID, orgTestID,
			repositories.OrganizationTeamFilter{Limit: 20}).
			Return([]models.OrganizationTeam{{ID: orgTestID, OwnerID: orgTestTargetID, OwnerEmail: "jane@example.com"}}, 1, nil)
		rec := serveOrgTeams(t, svc, "")
		require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
		assert.Contains(t, rec.Body.String(), `"permissions":[]`)
	})
	t.Run("no team is an empty array", func(t *testing.T) {
		svc := mocks.NewMockTeamServiceInterface(t)
		svc.EXPECT().ListOrganizationTeams(mock.Anything, orgTestUserID, orgTestID,
			repositories.OrganizationTeamFilter{Limit: 20}).Return(nil, 0, nil)
		assert.JSONEq(t, `{"teams":[],"total_count":0,"page":1,"per_page":20,"total_pages":1}`,
			serveOrgTeams(t, svc, "").Body.String())
	})
	for _, query := range []string{"?page=0", "?limit=101"} {
		t.Run("rejects "+query, func(t *testing.T) {
			assert.Equal(t, http.StatusBadRequest,
				serveOrgTeams(t, mocks.NewMockTeamServiceInterface(t), query).Code)
		})
	}
	for want, err := range map[int]error{
		http.StatusForbidden: services.ErrPermissionDenied,
		http.StatusNotFound:  fmt.Errorf("%w: %w", services.ErrPermissionDenied, services.ErrOrganizationNotFound),
	} {
		t.Run(http.StatusText(want), func(t *testing.T) {
			svc := mocks.NewMockTeamServiceInterface(t)
			svc.EXPECT().ListOrganizationTeams(mock.Anything, mock.Anything, mock.Anything, mock.Anything).
				Return(nil, 0, err)
			assert.Equal(t, want, serveOrgTeams(t, svc, "").Code)
		})
	}
}

func postTeam(t *testing.T, container *MockTeamContainer, body string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, "/api/v1/teams", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req = req.WithContext(context.WithValue(req.Context(), contextKeyUserID, orgTestUserID))
	rec := httptest.NewRecorder()
	createTestTeamServer(container).ServeHTTP(rec, req)
	specconformance.AssertConformsToSpec(t, req, rec)
	return rec
}

func TestCreateTeam_Errors(t *testing.T) {
	for name, tt := range map[string]struct {
		err    error
		status int
	}{
		"plain member":           {services.ErrPermissionDenied, http.StatusForbidden},
		"not in it":              {fmt.Errorf("%w: %w", services.ErrPermissionDenied, services.ErrOrganizationNotFound), http.StatusNotFound},
		"several organizations":  {services.ErrOrganizationRequired, http.StatusBadRequest},
		"owner is not in it":     {fmt.Errorf("x: %w", repositories.ErrOrganizationMemberNotFound), http.StatusBadRequest},
		"anything else is a 500": {errors.New("boom"), http.StatusInternalServerError},
	} {
		t.Run(name, func(t *testing.T) {
			container := newMockTeamContainer(t)
			container.teamService.EXPECT().CreateTeam(mock.Anything, orgTestUserID, mock.Anything).Return(nil, tt.err)
			rec := postTeam(t, container, `{"name":"Platform"}`)
			assert.Equal(t, tt.status, rec.Code, rec.Body.String())
		})
	}
	for _, field := range []string{"organization_id", "owner_id"} {
		t.Run("malformed "+field, func(t *testing.T) {
			rec := postTeam(t, newMockTeamContainer(t), `{"name":"Platform","`+field+`":"x"}`)
			assert.Equal(t, http.StatusBadRequest, rec.Code)
			assert.Contains(t, rec.Body.String(), field)
		})
	}
}

// Every spelling of a UUID reaches the service in the canonical form.
func TestCreateTeam_NormalizesIDs(t *testing.T) {
	for _, spelling := range []string{strings.ToUpper(orgTestTargetID), "urn:uuid:" + orgTestTargetID} {
		container := newMockTeamContainer(t)
		container.teamService.EXPECT().CreateTeam(mock.Anything, orgTestUserID, &models.CreateTeamRequest{
			Name: "Platform", OrganizationID: orgTestTargetID, OwnerID: orgTestTargetID,
		}).Return(nil, services.ErrPermissionDenied).Once()
		postTeam(t, container, `{"name":"Platform","organization_id":"`+spelling+`","owner_id":"`+spelling+`"}`)
	}
}

// The creator may not create projects in a team someone else owns, so the
// default project is created as the owner.
func TestCreateTeam_ForAnotherOwnerBootstrapsTheProjectAsThem(t *testing.T) {
	container := newMockTeamContainer(t)
	container.teamService.EXPECT().CreateTeam(mock.Anything, orgTestUserID, &models.CreateTeamRequest{
		Name: "Platform", OrganizationID: orgTestID, OwnerID: orgTestTargetID,
	}).Return(&models.Team{
		ID: orgTestID, Name: "Platform", OwnerID: orgTestTargetID, Role: string(authz.RoleManager),
		Access: string(services.TeamAccessManager), Permissions: authz.RolePermissionStrings(authz.RoleManager),
	}, nil)
	container.projectService.EXPECT().
		CreateProject(mock.Anything, orgTestTargetID, orgTestID, models.DefaultProjectRequest()).
		Return(&models.Project{}, nil).Once()

	rec := postTeam(t, container,
		`{"name":"Platform","organization_id":"`+orgTestID+`","owner_id":"`+orgTestTargetID+`"}`)
	require.Equal(t, http.StatusCreated, rec.Code, rec.Body.String())
	assert.Contains(t, rec.Body.String(), `"role":"manager"`)
}
