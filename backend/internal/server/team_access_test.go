package server

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/go-chi/chi/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/vibexp/vibexp/internal/authz"
	"github.com/vibexp/vibexp/internal/logging/logtest"
	"github.com/vibexp/vibexp/internal/models"
	"github.com/vibexp/vibexp/internal/repositories"
	repomocks "github.com/vibexp/vibexp/internal/repositories/mocks"
	"github.com/vibexp/vibexp/internal/services"
)

// teamServiceAccess resolves access from a mocked TeamService, so handler tests
// keep stating membership through IsUserMemberOfTeam.
type teamServiceAccess struct{ teams services.TeamServiceInterface }

func (a teamServiceAccess) ResolveTeamAccess(
	ctx context.Context, userID, teamID string,
) (services.TeamAccess, error) {
	access := services.TeamAccess{UserID: userID, TeamID: teamID, Level: services.TeamAccessNone}
	member, err := a.teams.IsUserMemberOfTeam(ctx, userID, teamID)
	if err != nil {
		return access, err
	}
	if member {
		access.Level = services.TeamAccessMember
		access.Role = models.TeamMemberRoleMember
	}
	return access, nil
}

// mcpTeamAccess admits every user. The MCP tool tests already state which teams
// the user belongs to through stubTeamResolution; the refusal by the resolver
// itself is covered by TestResolveTeam_ResolverRefusalIsGeneric.
type mcpTeamAccess struct{}

func (mcpTeamAccess) ResolveTeamAccess(
	_ context.Context, userID, teamID string,
) (services.TeamAccess, error) {
	return services.TeamAccess{
		UserID: userID, TeamID: teamID, Level: services.TeamAccessMember, Role: models.TeamMemberRoleMember,
	}, nil
}

// realAccessContainer uses the real resolver over a mocked membership table.
type realAccessContainer struct {
	BaseMockContainer
	members repositories.TeamMemberRepository
	teams   repositories.TeamRepository
}

func (c *realAccessContainer) TeamAccessResolver() services.TeamAccessResolver {
	return services.NewTeamAccessResolver(c.members)
}

func (c *realAccessContainer) TeamRepository() repositories.TeamRepository { return c.teams }

// refusedMemberships are the lookups that must refuse access everywhere, and look
// the same to the client.
func refusedMemberships() map[string]struct {
	member *models.TeamMember
	err    error
} {
	return map[string]struct {
		member *models.TeamMember
		err    error
	}{
		"not a member": {err: repositories.ErrTeamMemberNotFound},
		"organization suspended": {member: &models.TeamMember{
			Role: models.TeamMemberRoleOwner, OrganizationStatus: models.OrganizationStatusSuspended,
		}},
		"lookup failed": {err: errors.New("connection refused")},
	}
}

func TestTeamValidationMiddleware_RefusalsLookTheSame(t *testing.T) {
	for name, tc := range refusedMemberships() {
		t.Run(name, func(t *testing.T) {
			members := repomocks.NewMockTeamMemberRepository(t)
			members.EXPECT().GetByTeamAndUser(mock.Anything, testTeamUUID, testMemberUserID).Return(tc.member, tc.err)
			rec := serveTeamRoute(t, members, func(http.ResponseWriter, *http.Request) {
				t.Error("handler reached without team access")
			})
			assert.Equal(t, http.StatusForbidden, rec.Code)
			assert.Contains(t, rec.Body.String(), "Access denied")
		})
	}
}

// TestTeamValidationMiddleware_ResolvesOnce pins that a permission check behind
// the middleware reuses its answer: the membership lookup is expected once.
func TestTeamValidationMiddleware_ResolvesOnce(t *testing.T) {
	members := repomocks.NewMockTeamMemberRepository(t)
	members.EXPECT().GetByTeamAndUser(mock.Anything, testTeamUUID, testMemberUserID).
		Return(&models.TeamMember{Role: models.TeamMemberRoleAdmin}, nil).Once()
	logger, _ := logtest.New()
	authorizer := services.NewAuthorizationService(services.NewTeamAccessResolver(members), logger)

	rec := serveTeamRoute(t, members, func(w http.ResponseWriter, r *http.Request) {
		role, err := authorizer.Authorize(r.Context(), testMemberUserID, testTeamUUID, authz.TeamUpdate)
		assert.NoError(t, err)
		assert.Equal(t, models.TeamMemberRoleAdmin, role)
		w.WriteHeader(http.StatusNoContent)
	})
	assert.Equal(t, http.StatusNoContent, rec.Code)
}

func serveTeamRoute(
	t *testing.T, members repositories.TeamMemberRepository, handler http.HandlerFunc,
) *httptest.ResponseRecorder {
	t.Helper()
	srv := newServerWithNullLogger(t)
	srv.container = &realAccessContainer{members: members}

	router := chi.NewRouter()
	router.With(srv.teamValidationMiddleware()).Get("/{team_id}/probe", handler)
	req := httptest.NewRequest(http.MethodGet, "/"+testTeamUUID+"/probe", http.NoBody)
	req = req.WithContext(context.WithValue(req.Context(), contextKeyUserID, testMemberUserID))
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	return rec
}

// TestResolveTeam_ResolverRefusalIsGeneric covers a team the identifier lookup
// finds but the resolver refuses: same message as an unknown team.
func TestResolveTeam_ResolverRefusalIsGeneric(t *testing.T) {
	for name, tc := range refusedMemberships() {
		t.Run(name, func(t *testing.T) {
			members := repomocks.NewMockTeamMemberRepository(t)
			members.EXPECT().GetByTeamAndUser(mock.Anything, testTeamUUID, testMemberUserID).Return(tc.member, tc.err)
			srv := newServerWithNullLogger(t)
			srv.container = &realAccessContainer{
				members: members, teams: stubTeamResolution(t, []models.Team{memberTeam()}),
			}

			access, errResult := srv.resolveTeam(context.Background(), testMemberUserID, testTeamSlug, "vibexp_io_search")

			require.NotNil(t, errResult)
			assert.Empty(t, access.TeamID)
			assertGenericAccessDenied(t, errResult)
		})
	}
}
