package server

import (
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/vibexp/vibexp/internal/authz"
	"github.com/vibexp/vibexp/internal/models"
	"github.com/vibexp/vibexp/internal/repositories"
	repomocks "github.com/vibexp/vibexp/internal/repositories/mocks"
	"github.com/vibexp/vibexp/internal/services"
	"github.com/vibexp/vibexp/internal/services/mocks"
	"github.com/vibexp/vibexp/internal/specconformance"
)

// Share-reader HTTP allowlist, manager+share-reader overlap, and Team.access
// spec conformance (#1706).

func shareReaderTeamAccess(
	t *testing.T,
	role models.OrganizationRole,
	team models.Team,
	shared bool,
) services.TeamAccessResolver {
	t.Helper()
	members := repomocks.NewMockTeamMemberRepository(t)
	members.EXPECT().GetByTeamAndUser(mock.Anything, mock.Anything, testMemberUserID).
		Return(nil, repositories.ErrTeamMemberNotFound).Maybe()
	teams := repomocks.NewMockTeamRepository(t)
	teams.EXPECT().GetByID(mock.Anything, testTeamUUID).Return(&team, nil).Maybe()
	organizations := repomocks.NewMockOrganizationRepository(t)
	organizations.EXPECT().GetMember(mock.Anything, managedOrgID, testMemberUserID).
		Return(&models.OrganizationMember{Role: role, OrganizationStatus: models.OrganizationStatusActive}, nil).Maybe()
	shares := repomocks.NewMockTeamShareRepository(t)
	shares.EXPECT().HasReadAccess(mock.Anything, managedOrgID, testTeamUUID, testMemberUserID).
		Return(shared, nil).Maybe()
	return services.NewTeamAccessResolver(
		members,
		services.WithTeamManagers(teams, organizations),
		services.WithTeamShares(shares),
	)
}

func teamIDRoutes() []string {
	var ops []string
	for _, op := range authz.RegisteredOperations() {
		if strings.Contains(op, "/{team_id}/") {
			ops = append(ops, op)
		}
	}
	return ops
}

// TestShareReader_MiddlewareAllowlistAndRefusal runs EVERY /{team_id}/
// operation in the OpenAPI registry against a pure share reader and verifies:
//   - every ReaderAllowed operation is admitted by teamValidationMiddleware
//   - every non-allowlisted operation returns 403 identical to a stranger
func TestShareReader_MiddlewareAllowlistAndRefusal(t *testing.T) {
	reader := newManagedTeamServer(t, shareReaderTeamAccess(t, models.OrganizationRoleMember, sharedTeam(), true))
	stranger := newManagedTeamServer(t, shareReaderTeamAccess(t, models.OrganizationRoleMember, sharedTeam(), false))

	ops := teamIDRoutes()
	require.NotEmpty(t, ops)
	for _, op := range ops {
		method, path, _ := strings.Cut(op, " ")
		wantAdmitted := authz.OperationAllowsReader(method, path)
		t.Run(op, func(t *testing.T) {
			got := requestTeamOperation(t, reader, op)
			if wantAdmitted {
				assert.False(t, got.refused(), "reader-allowed operation was refused: %+v", got)
			} else {
				assert.True(t, got.refused(), "non-reader operation was admitted: %+v", got)
				assert.Equal(t, requestTeamOperation(t, stranger, op), got)
			}
		})
	}
}

// TestManagerShareReader_AdmittedOnManagementAndReaderAllowedOnly verifies the
// manager + share-reader overlap: an org owner/admin who is not a member of a
// shared team is admitted on BOTH SurfaceManagement and ReaderAllowed content
// operations, and stays refused on all content writes and non-allowlisted
// content operations (feeds, comments, versions, locks, agents, analytics, etc.).
func TestManagerShareReader_AdmittedOnManagementAndReaderAllowedOnly(t *testing.T) {
	mgrShared := newManagedTeamServer(t, shareReaderTeamAccess(t, models.OrganizationRoleOwner, sharedTeam(), true))
	mgrUnshared := newManagedTeamServer(t, shareReaderTeamAccess(t, models.OrganizationRoleOwner, sharedTeam(), false))
	stranger := newManagedTeamServer(t, shareReaderTeamAccess(t, models.OrganizationRoleMember, sharedTeam(), false))

	ops := teamIDRoutes()
	require.NotEmpty(t, ops)
	for _, op := range ops {
		method, path, _ := strings.Cut(op, " ")
		policy, ok := authz.OperationAccess(method, path)
		require.True(t, ok, op)
		wantSharedAdmitted := policy.Surface == authz.SurfaceManagement || policy.ReaderAllowed
		wantUnsharedAdmitted := policy.Surface == authz.SurfaceManagement

		t.Run(op, func(t *testing.T) {
			gotShared := requestTeamOperation(t, mgrShared, op)
			if wantSharedAdmitted {
				assert.False(t, gotShared.refused(), "manager_shared refused on %s: %+v", op, gotShared)
			} else {
				assert.True(t, gotShared.refused(), "manager_shared admitted on %s: %+v", op, gotShared)
				assert.Equal(t, requestTeamOperation(t, stranger, op), gotShared)
			}

			gotUnshared := requestTeamOperation(t, mgrUnshared, op)
			assert.Equal(t, !wantUnsharedAdmitted, gotUnshared.refused(),
				"unshared manager privacy wall broken on %s: %+v", op, gotUnshared)
		})
	}
}

func TestShareReader_RefusedForPersonalTeamAndOtherOrgKey(t *testing.T) {
	cases := map[string]*Server{
		"personal workspace": newManagedTeamServer(t,
			shareReaderTeamAccess(t, models.OrganizationRoleMember, personalTeam(), true)),
		"key bound to another org": newServerWithKeyOf(t, "550e8400-e29b-41d4-a716-446655440bbb",
			shareReaderTeamAccess(t, models.OrganizationRoleMember, sharedTeam(), true)),
	}
	readerOps := []string{
		"GET /api/v1/{team_id}/prompts",
		"GET /api/v1/{team_id}/blueprints",
		"GET /api/v1/{team_id}/memories",
		"GET /api/v1/{team_id}/artifacts",
		"GET /api/v1/{team_id}/attachments",
		"GET /api/v1/{team_id}/projects",
		"GET /api/v1/{team_id}/relations",
		"POST /api/v1/{team_id}/search",
		"GET /api/v1/{team_id}/statuses",
		"GET /api/v1/{team_id}/types",
	}
	for name, srv := range cases {
		t.Run(name, func(t *testing.T) {
			for _, op := range readerOps {
				got := requestTeamOperation(t, srv, op)
				assert.True(t, got.refused(), "%s: %+v", op, got)
			}
		})
	}
}

func TestShareReader_CannotDisguiseNonReaderRoute(t *testing.T) {
	reader := newManagedTeamServer(t, shareReaderTeamAccess(t, models.OrganizationRoleMember, sharedTeam(), true))
	stranger := newManagedTeamServer(t, shareReaderTeamAccess(t, models.OrganizationRoleMember, sharedTeam(), false))
	const team = "/api/v1/" + testTeamUUID

	for _, request := range []string{
		"GET " + team + "%2Ffeeds/prompts/",
		"POST " + team + "/prompts/",
		"DELETE " + team + "/prompts/some-slug/",
		"GET " + team + "/prompts/some-slug/versions/",
		"GET " + team + "/settings/search/",
		"GET " + team + "/comments/",
	} {
		t.Run(request, func(t *testing.T) {
			method, path, _ := strings.Cut(request, " ")
			got := requestTeamPath(t, reader, method, path)
			assert.True(t, got.refused(), "got %+v", got)
			assert.Equal(t, requestTeamPath(t, stranger, method, path), got)
		})
	}
}

// teamEndpointContainer wires a real TeamService + real TeamAccessResolver for
// full-router /api/v1/teams/{id}/* tests (spec conformance + 403 checks).
type teamEndpointContainer struct {
	managerContainer
	teamSvc services.TeamServiceInterface
}

func (c *teamEndpointContainer) TeamService() services.TeamServiceInterface { return c.teamSvc }

func newRealTeamEndpointServer(
	t *testing.T,
	role models.OrganizationRole,
	isMember bool,
	shared bool,
	sharing *models.TeamSharing,
) *Server {
	t.Helper()
	logger := slog.New(slog.DiscardHandler)
	now := time.Now().UTC().Truncate(time.Second)
	team := &models.Team{
		ID: testTeamUUID, OrganizationID: managedOrgID, OwnerID: "user-owner",
		Name: "Platform", Slug: testTeamSlug, Description: "Shared team",
		CreatedAt: now, UpdatedAt: now,
	}

	members := repomocks.NewMockTeamMemberRepository(t)
	if isMember {
		members.EXPECT().GetByTeamAndUser(mock.Anything, testTeamUUID, testMemberUserID).
			Return(&models.TeamMember{
				TeamID: testTeamUUID, OrganizationID: managedOrgID,
				OrganizationStatus: models.OrganizationStatusActive,
				UserID:             testMemberUserID, Role: models.TeamMemberRoleMember, CreatedAt: now,
			}, nil).Maybe()
	} else {
		members.EXPECT().GetByTeamAndUser(mock.Anything, testTeamUUID, testMemberUserID).
			Return(nil, repositories.ErrTeamMemberNotFound).Maybe()
	}
	members.EXPECT().GetByTeamID(mock.Anything, testTeamUUID).
		Return([]models.TeamMember{
			{TeamID: testTeamUUID, UserID: "user-owner", Role: models.TeamMemberRoleOwner, CreatedAt: now},
		}, nil).Maybe()

	teams := repomocks.NewMockTeamRepository(t)
	teams.EXPECT().GetByID(mock.Anything, testTeamUUID).Return(team, nil).Maybe()

	orgs := repomocks.NewMockOrganizationRepository(t)
	orgs.EXPECT().GetMember(mock.Anything, managedOrgID, testMemberUserID).
		Return(&models.OrganizationMember{Role: role, OrganizationStatus: models.OrganizationStatusActive}, nil).Maybe()

	shares := repomocks.NewMockTeamShareRepository(t)
	shares.EXPECT().HasReadAccess(mock.Anything, managedOrgID, testTeamUUID, testMemberUserID).
		Return(shared, nil).Maybe()
	if sharing != nil {
		shares.EXPECT().GetForTeam(mock.Anything, managedOrgID, testTeamUUID).
			Return(sharing, nil).Maybe()
	}

	users := repomocks.NewMockUserRepository(t)
	users.EXPECT().GetByID(mock.Anything, testMemberUserID).
		Return(&models.User{ID: testMemberUserID, Status: models.UserStatusActive}, nil).Maybe()
	users.EXPECT().GetByID(mock.Anything, "user-owner").
		Return(&models.User{ID: "user-owner", Name: "Owner", Email: "owner@example.com"}, nil).Maybe()

	keys := mocks.NewMockAPIKeyServiceInterface(t)
	keys.EXPECT().ValidateAPIKey(mock.Anything, mock.Anything).
		Return(&models.APIKey{ID: "key-1", UserID: testMemberUserID, OrganizationID: managedOrgID}, nil).Maybe()

	resolver := services.NewTeamAccessResolver(
		members,
		services.WithTeamManagers(teams, orgs),
		services.WithTeamShares(shares),
	)
	authorizer := services.NewAuthorizationService(resolver, logger)
	teamSvc := services.NewTeamService(
		orgs, teams, members, users, authorizer, logger,
		services.WithTeamAccessResolver(resolver),
		services.WithTeamShareRepository(shares),
	)

	srv := newServerWithNullLogger(t)
	srv.container = &teamEndpointContainer{
		managerContainer: managerContainer{
			TestContainer: TestContainer{APIKeyServiceMock: keys, TeamAccessMock: resolver},
			users:         users,
		},
		teamSvc: teamSvc,
	}
	return srv
}

// TestGetTeam_AccessAndSharingSpecConformance pins GET /api/v1/teams/{id} for
// all four access levels with specconformance.AssertConformsToSpec (#1706).
func TestGetTeam_AccessAndSharingSpecConformance(t *testing.T) {
	tests := []struct {
		name        string
		role        models.OrganizationRole
		isMember    bool
		shared      bool
		sharing     *models.TeamSharing
		wantAccess  string
		wantRole    string
		wantPermLen int
		wantSharing *models.TeamSharingSummary
	}{
		{
			name:        "pure share reader",
			role:        models.OrganizationRoleMember,
			isMember:    false,
			shared:      true,
			wantAccess:  "shared",
			wantRole:    "",
			wantPermLen: 0,
			wantSharing: nil,
		},
		{
			name:     "member on shared team",
			role:     models.OrganizationRoleMember,
			isMember: true,
			shared:   true,
			sharing: &models.TeamSharing{
				TeamID:        testTeamUUID,
				Mode:          models.TeamSharingModeSelected,
				TargetTeamIDs: models.JSONArray[string]{"t-1", "t-2"},
			},
			wantAccess:  "member",
			wantRole:    "member",
			wantPermLen: len(authz.RolePermissionStrings(models.TeamMemberRoleMember)),
			wantSharing: &models.TeamSharingSummary{Mode: models.TeamSharingModeSelected, TargetCount: 2},
		},
		{
			name:        "manager on unshared team",
			role:        models.OrganizationRoleAdmin,
			isMember:    false,
			shared:      false,
			sharing:     &models.TeamSharing{TeamID: testTeamUUID, Mode: models.TeamSharingModeOff},
			wantAccess:  "manager",
			wantRole:    "manager",
			wantPermLen: len(authz.RolePermissionStrings(authz.RoleManager)),
			wantSharing: &models.TeamSharingSummary{Mode: models.TeamSharingModeOff, TargetCount: 0},
		},
		{
			name:        "manager_shared on shared team",
			role:        models.OrganizationRoleOwner,
			isMember:    false,
			shared:      true,
			sharing:     &models.TeamSharing{TeamID: testTeamUUID, Mode: models.TeamSharingModeAll},
			wantAccess:  "manager_shared",
			wantRole:    "manager",
			wantPermLen: len(authz.RolePermissionStrings(authz.RoleManager)),
			wantSharing: &models.TeamSharingSummary{Mode: models.TeamSharingModeAll, TargetCount: 0},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv := newRealTeamEndpointServer(t, tt.role, tt.isMember, tt.shared, tt.sharing)
			req := httptest.NewRequest(http.MethodGet, "/api/v1/teams/"+testTeamUUID, http.NoBody)
			req.Header.Set("Authorization", "Bearer "+models.PrefixVibeXPKey+"test")
			rec := httptest.NewRecorder()

			srv.ServeHTTP(rec, req)

			require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
			specconformance.AssertConformsToSpec(t, req, rec)

			var got models.Team
			require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &got))
			assert.Equal(t, tt.wantAccess, got.Access)
			assert.Equal(t, tt.wantRole, got.Role)
			assert.Len(t, got.Permissions, tt.wantPermLen)
			assert.Equal(t, tt.wantSharing, got.Sharing)
			if tt.wantPermLen == 0 {
				assert.Contains(t, rec.Body.String(), `"permissions":[]`)
			}
		})
	}
}

// TestShareReader_TeamRoutes verifies /api/v1/teams/{id}/* endpoints for a pure
// share reader: GET team & GET members succeed; every write and analytics route
// returns 403 Forbidden.
func TestShareReader_TeamRoutes(t *testing.T) {
	srv := newRealTeamEndpointServer(t, models.OrganizationRoleMember, false, true, nil)

	t.Run("GET /api/v1/teams/{id}/members succeeds", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/api/v1/teams/"+testTeamUUID+"/members", http.NoBody)
		req.Header.Set("Authorization", "Bearer "+models.PrefixVibeXPKey+"test")
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, req)
		require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
		specconformance.AssertConformsToSpec(t, req, rec)
	})

	forbidden := []struct {
		method, path, body string
	}{
		{http.MethodPut, "/api/v1/teams/" + testTeamUUID, `{"name":"Hijack"}`},
		{http.MethodDelete, "/api/v1/teams/" + testTeamUUID, ``},
		{http.MethodPost, "/api/v1/teams/" + testTeamUUID + "/members",
			`{"user_ids":["` + testOtherTeamUUID + `"],"role":"member"}`},
		{http.MethodDelete, "/api/v1/teams/" + testTeamUUID + "/members/" + testOtherTeamUUID, ``},
		{http.MethodPatch, "/api/v1/teams/" + testTeamUUID + "/members/" + testOtherTeamUUID + "/role",
			`{"role":"admin"}`},
		{http.MethodPost, "/api/v1/teams/" + testTeamUUID + "/transfer-ownership",
			`{"new_owner_id":"` + testOtherTeamUUID + `"}`},
		{http.MethodGet, "/api/v1/teams/" + testTeamUUID + "/stats", ``},
		{http.MethodGet, "/api/v1/teams/" + testTeamUUID + "/resource-access-metrics", ``},
		{http.MethodGet, "/api/v1/teams/" + testTeamUUID + "/resource-creation-metrics", ``},
		{http.MethodGet, "/api/v1/teams/" + testTeamUUID + "/feed-creation-metrics", ``},
		{http.MethodGet, "/api/v1/teams/" + testTeamUUID + "/top-accessed-resources", ``},
	}

	for _, tc := range forbidden {
		t.Run(tc.method+" "+tc.path, func(t *testing.T) {
			req := httptest.NewRequest(tc.method, tc.path, strings.NewReader(tc.body))
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("Authorization", "Bearer "+models.PrefixVibeXPKey+"test")
			rec := httptest.NewRecorder()
			srv.ServeHTTP(rec, req)
			assert.Equal(t, http.StatusForbidden, rec.Code, rec.Body.String())
		})
	}
}

// TestListTeams_SharedTeamsSpecConformance exercises GET /api/v1/teams (both
// unscoped and ?organization_id=...) through the full router and real
// TeamService, verifying member + shared entries conform to the OpenAPI spec
// and that shared entries expose no member-only fields (#1708).
func TestListTeams_SharedTeamsSpecConformance(t *testing.T) {
	logger := slog.New(slog.DiscardHandler)
	now := time.Now().UTC().Truncate(time.Second)

	memberTeam := models.Team{
		ID: testOtherTeamUUID, OrganizationID: managedOrgID, OwnerID: testMemberUserID,
		Name: "Product Team", Slug: "product-team", Description: "Member workspace",
		CreatedAt: now, UpdatedAt: now,
	}
	sharedTeam := models.Team{
		ID: testTeamUUID, OrganizationID: managedOrgID, OwnerID: "user-owner",
		Name: "Platform Brain", Slug: testTeamSlug, Description: "Shared org brain",
		CreatedAt: now, UpdatedAt: now,
	}

	buildServer := func(t *testing.T) *Server {
		t.Helper()
		members := repomocks.NewMockTeamMemberRepository(t)
		members.EXPECT().GetByTeamAndUser(mock.Anything, testOtherTeamUUID, testMemberUserID).
			Return(&models.TeamMember{
				TeamID: testOtherTeamUUID, OrganizationID: managedOrgID,
				OrganizationStatus: models.OrganizationStatusActive,
				UserID:             testMemberUserID, Role: models.TeamMemberRoleOwner, CreatedAt: now,
			}, nil).Once()
		members.EXPECT().GetByTeamID(mock.Anything, testOtherTeamUUID).
			Return([]models.TeamMember{{TeamID: testOtherTeamUUID, UserID: testMemberUserID}}, nil).Once()
		members.EXPECT().GetByTeamID(mock.Anything, testTeamUUID).
			Return([]models.TeamMember{{TeamID: testTeamUUID, UserID: "user-owner"}}, nil).Once()

		teams := repomocks.NewMockTeamRepository(t)
		teams.EXPECT().ListByUserID(mock.Anything, testMemberUserID, managedOrgID, 20, 0).
			Return([]models.Team{memberTeam}, 1, nil).Once()

		orgs := repomocks.NewMockOrganizationRepository(t)
		shares := repomocks.NewMockTeamShareRepository(t)
		shares.EXPECT().ListSharedWithUser(mock.Anything, testMemberUserID, managedOrgID, 19, 0).
			Return([]models.Team{sharedTeam}, 1, nil).Once()

		users := repomocks.NewMockUserRepository(t)
		users.EXPECT().GetByID(mock.Anything, testMemberUserID).
			Return(&models.User{ID: testMemberUserID, Status: models.UserStatusActive}, nil).Maybe()

		keys := mocks.NewMockAPIKeyServiceInterface(t)
		keys.EXPECT().ValidateAPIKey(mock.Anything, mock.Anything).
			Return(&models.APIKey{ID: "key-1", UserID: testMemberUserID, OrganizationID: managedOrgID}, nil).Maybe()

		resolver := services.NewTeamAccessResolver(
			members,
			services.WithTeamManagers(teams, orgs),
			services.WithTeamShares(shares),
		)
		authorizer := services.NewAuthorizationService(resolver, logger)
		teamSvc := services.NewTeamService(
			orgs, teams, members, users, authorizer, logger,
			services.WithTeamAccessResolver(resolver),
			services.WithTeamShareRepository(shares),
		)

		srv := newServerWithNullLogger(t)
		srv.container = &teamEndpointContainer{
			managerContainer: managerContainer{
				TestContainer: TestContainer{APIKeyServiceMock: keys, TeamAccessMock: resolver},
				users:         users,
			},
			teamSvc: teamSvc,
		}
		return srv
	}

	for _, target := range []string{
		"/api/v1/teams",
		"/api/v1/teams?organization_id=" + managedOrgID,
	} {
		t.Run("GET "+target, func(t *testing.T) {
			srv := buildServer(t)
			req := httptest.NewRequest(http.MethodGet, target, http.NoBody)
			req.Header.Set("Authorization", "Bearer "+models.PrefixVibeXPKey+"test")
			rec := httptest.NewRecorder()

			srv.ServeHTTP(rec, req)

			require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
			specconformance.AssertConformsToSpec(t, req, rec)

			var resp models.TeamListResponse
			require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &resp))
			assert.Equal(t, 2, resp.TotalCount)
			require.Len(t, resp.Teams, 2)

			assert.Equal(t, testOtherTeamUUID, resp.Teams[0].ID)
			assert.Equal(t, "member", resp.Teams[0].Access)
			assert.Equal(t, "owner", resp.Teams[0].Role)
			assert.Equal(t, []string(authz.RolePermissionStrings(models.TeamMemberRoleOwner)),
				[]string(resp.Teams[0].Permissions))

			assert.Equal(t, testTeamUUID, resp.Teams[1].ID)
			assert.Equal(t, "shared", resp.Teams[1].Access)
			assert.Empty(t, resp.Teams[1].Role)
			assert.NotNil(t, resp.Teams[1].Permissions)
			assert.Empty(t, resp.Teams[1].Permissions)
			assert.Nil(t, resp.Teams[1].Sharing)

			// Verify raw JSON on the shared entry carries [] (not null) and no
			// member-only fields (sharing, settings, provider config).
			var raw struct {
				Teams []map[string]any `json:"teams"`
			}
			require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &raw))
			require.Len(t, raw.Teams, 2)
			sharedObj := raw.Teams[1]
			assert.Equal(t, "shared", sharedObj["access"])
			assert.Equal(t, "", sharedObj["role"])
			assert.Equal(t, []any{}, sharedObj["permissions"])
			for _, forbiddenKey := range []string{
				"sharing", "settings", "search_settings", "embedding_provider", "model_provider",
			} {
				_, exists := sharedObj[forbiddenKey]
				assert.False(t, exists, "shared entry must not expose %q", forbiddenKey)
			}
		})
	}
}
