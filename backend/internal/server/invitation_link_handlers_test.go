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

	"github.com/vibexp/vibexp/internal/config"
	"github.com/vibexp/vibexp/internal/models"
	"github.com/vibexp/vibexp/internal/repositories"
	repomocks "github.com/vibexp/vibexp/internal/repositories/mocks"
	"github.com/vibexp/vibexp/internal/services"
	servicesmocks "github.com/vibexp/vibexp/internal/services/mocks"
	"github.com/vibexp/vibexp/internal/specconformance"
)

const (
	orgLinkOrgID        = "770e8400-e29b-41d4-a716-446655440222"
	orgLinkTeamID       = "550e8400-e29b-41d4-a716-446655440000"
	orgLinkInvitationID = "660e8400-e29b-41d4-a716-446655440111"
	orgLinkUserID       = "user-1"
)

type orgLinkContainer struct {
	BaseMockContainer
	users         repositories.UserRepository
	organizations services.OrganizationInvitationServiceInterface
}

func (c *orgLinkContainer) UserRepository() repositories.UserRepository { return c.users }
func (c *orgLinkContainer) OrganizationInvitationService() services.OrganizationInvitationServiceInterface {
	return c.organizations
}

type orgLinkFixture struct {
	srv   *Server
	users *repomocks.MockUserRepository
	svc   *servicesmocks.MockOrganizationInvitationServiceInterface
}

func newOrgLinkFixture(t *testing.T) *orgLinkFixture {
	t.Helper()
	f := &orgLinkFixture{
		users: repomocks.NewMockUserRepository(t), svc: servicesmocks.NewMockOrganizationInvitationServiceInterface(t),
	}
	f.srv = &Server{
		port: "8080", logger: slog.New(slog.DiscardHandler),
		container: &orgLinkContainer{users: f.users, organizations: f.svc},
	}
	return f
}

// send serves one signed-in request and checks the response against the spec.
func (f *orgLinkFixture) send(t *testing.T, method, path string) *httptest.ResponseRecorder {
	t.Helper()
	r := chi.NewRouter()
	r.Get("/api/v1/invitations/pending", f.srv.handleGetPendingInvitations)
	r.Get("/api/v1/invitations/{token}", f.srv.handleGetInvitationByToken)
	r.Post("/api/v1/invitations/{token}/accept", f.srv.handleAcceptInvitation)
	r.Post("/api/v1/invitations/{token}/reject", f.srv.handleRejectInvitation)
	req := httptest.NewRequest(method, "/api/v1/invitations/"+path, nil)
	req = req.WithContext(context.WithValue(req.Context(), contextKeyUserID, orgLinkUserID))
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	specconformance.AssertConformsToSpec(t, req, rec)
	return rec
}

func orgLinkDetails(teams ...models.OrganizationInvitationTeam) services.OrganizationInvitationDetails {
	return services.OrganizationInvitationDetails{
		Invitation: &models.OrganizationInvitation{
			ID: orgLinkInvitationID, OrganizationID: orgLinkOrgID, InviteeEmail: "invitee@example.com",
			Role: models.OrganizationRoleAdmin, Token: "tok", Status: models.InvitationStatusPending,
			ExpiresAt: time.Now().Add(time.Hour), CreatedAt: time.Now(),
		},
		OrganizationName: "Acme", Teams: teams,
		InvitedBy: &models.InviterInfo{ID: "i", Name: "Ada", Email: "ada@example.com"},
	}
}

func platformTeam() models.OrganizationInvitationTeam {
	return models.OrganizationInvitationTeam{ID: orgLinkTeamID, Name: "Platform"}
}

func TestOrganizationInvitationLink_Get(t *testing.T) {
	f := newOrgLinkFixture(t)
	details := orgLinkDetails(platformTeam())
	// The token arrives percent-decoded; a plus sign stays one.
	f.svc.EXPECT().View(mock.Anything, "a+b=").Return(&details, nil).Once()

	rec := f.send(t, http.MethodGet, "a+b%3D")

	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	var got models.InvitationDetailsResponse
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &got))
	assert.Equal(t, orgLinkOrgID, got.Invitation.OrganizationID)
	assert.Equal(t, "Acme", got.Invitation.OrganizationName)
	assert.Equal(t, []models.InvitationTeam{{ID: orgLinkTeamID, Name: "Platform"}}, got.Invitation.Teams)
	assert.Equal(t, "Platform", got.Invitation.TeamName)
	assert.Equal(t, "admin", got.Invitation.Role)
}

func TestOrganizationInvitationLink_Pending(t *testing.T) {
	f := newOrgLinkFixture(t)
	verified := time.Now()
	invitee := &models.User{ID: orgLinkUserID, Email: "invitee@example.com", EmailVerifiedAt: &verified}
	f.users.EXPECT().GetByID(mock.Anything, orgLinkUserID).Return(invitee, nil)
	f.svc.EXPECT().ListForInvitee(mock.Anything, invitee).
		Return([]services.OrganizationInvitationDetails{orgLinkDetails(platformTeam()), orgLinkDetails()}, nil).Once()

	rec := f.send(t, http.MethodGet, "pending")

	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	var got models.PendingInvitationsListResponse
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &got))
	require.Len(t, got.Invitations, 2)
	assert.Equal(t, 2, got.TotalCount)
	assert.Equal(t, "Platform", got.Invitations[0].TeamName)
	assert.Equal(t, "Acme", got.Invitations[1].TeamName, "without teams, the organization's name")
}

func TestOrganizationInvitationLink_PendingNone(t *testing.T) {
	f := newOrgLinkFixture(t)
	invitee := &models.User{ID: orgLinkUserID, Email: "invitee@example.com"}
	f.users.EXPECT().GetByID(mock.Anything, orgLinkUserID).Return(invitee, nil)
	f.svc.EXPECT().ListForInvitee(mock.Anything, invitee).
		Return([]services.OrganizationInvitationDetails{}, nil).Once()

	rec := f.send(t, http.MethodGet, "pending")

	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	assert.Contains(t, rec.Body.String(), `"invitations":[]`)
}

func TestOrganizationInvitationLink_PendingFailures(t *testing.T) {
	t.Run("the account cannot be read", func(t *testing.T) {
		f := newOrgLinkFixture(t)
		f.users.EXPECT().GetByID(mock.Anything, orgLinkUserID).Return(nil, errors.New("db down"))
		rec := f.send(t, http.MethodGet, "pending")
		assert.Equal(t, http.StatusInternalServerError, rec.Code)
		assert.NotContains(t, rec.Body.String(), "db down")
	})
	t.Run("the invitations cannot be read", func(t *testing.T) {
		f := newOrgLinkFixture(t)
		f.users.EXPECT().GetByID(mock.Anything, orgLinkUserID).Return(&models.User{ID: orgLinkUserID}, nil)
		f.svc.EXPECT().ListForInvitee(mock.Anything, mock.Anything).Return(nil, errors.New("db down"))
		rec := f.send(t, http.MethodGet, "pending")
		assert.Equal(t, http.StatusInternalServerError, rec.Code)
		assert.NotContains(t, rec.Body.String(), "db down")
	})
}

func TestOrganizationInvitationLink_Accept(t *testing.T) {
	f := newOrgLinkFixture(t)
	f.svc.EXPECT().Accept(mock.Anything, orgLinkUserID, "tok").Return(&services.OrganizationInvitationJoin{
		OrganizationID: orgLinkOrgID, OrganizationName: "Acme",
		Teams: []models.OrganizationInvitationTeam{platformTeam()}, LandingTeam: platformTeam(),
	}, nil).Once()

	rec := f.send(t, http.MethodPost, "tok/accept")

	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	assert.JSONEq(t, `{"team_id":"`+orgLinkTeamID+`","team_name":"Platform","message":"Successfully joined Acme",
		"organization_id":"`+orgLinkOrgID+`","organization_name":"Acme","teams":[{"id":"`+orgLinkTeamID+`","name":"Platform"}]}`,
		rec.Body.String())
}

func TestOrganizationInvitationLink_Reject(t *testing.T) {
	f := newOrgLinkFixture(t)
	f.svc.EXPECT().Reject(mock.Anything, orgLinkUserID, "tok").Return(nil).Once()
	assert.Equal(t, http.StatusNoContent, f.send(t, http.MethodPost, "tok/reject").Code)
}

func TestOrganizationInvitationLink_Refusals(t *testing.T) {
	boom := errors.New("db down")
	for name, tc := range map[string]struct {
		err  error
		want int
	}{
		"another account's invitation": {services.ErrInvitationForOtherEmail, http.StatusForbidden},
		"a storage failure":            {boom, http.StatusInternalServerError},
	} {
		t.Run(name, func(t *testing.T) {
			f := newOrgLinkFixture(t)
			f.svc.EXPECT().Accept(mock.Anything, orgLinkUserID, "tok").Return(nil, tc.err).Once()
			f.svc.EXPECT().Reject(mock.Anything, orgLinkUserID, "tok").Return(tc.err).Once()
			for _, action := range []string{"accept", "reject"} {
				rec := f.send(t, http.MethodPost, "tok/"+action)
				assert.Equal(t, tc.want, rec.Code)
				assert.NotContains(t, rec.Body.String(), "db down")
			}
		})
	}

	t.Run("joined, with no team to land on", func(t *testing.T) {
		f := newOrgLinkFixture(t)
		f.svc.EXPECT().Accept(mock.Anything, orgLinkUserID, "tok").
			Return(&services.OrganizationInvitationJoin{OrganizationID: orgLinkOrgID}, nil).Once()
		assert.Equal(t, http.StatusInternalServerError, f.send(t, http.MethodPost, "tok/accept").Code)
	})

	t.Run("reading fails", func(t *testing.T) {
		f := newOrgLinkFixture(t)
		f.svc.EXPECT().View(mock.Anything, "tok").Return(nil, boom).Once()
		assert.Equal(t, http.StatusInternalServerError, f.send(t, http.MethodGet, "tok").Code)
	})
}

// An expired, revoked or used organization link and an unknown token end in the
// same place, so nobody can tell them apart.
func TestOrganizationInvitationLink_UnusableIsAnUnknownToken(t *testing.T) {
	f := newOrgLinkFixture(t)
	f.svc.EXPECT().View(mock.Anything, "tok").Return(nil, services.ErrInvitationUnusable).Once()
	f.svc.EXPECT().Accept(mock.Anything, orgLinkUserID, "tok").Return(nil, services.ErrInvitationUnusable).Once()
	f.svc.EXPECT().Reject(mock.Anything, orgLinkUserID, "tok").Return(services.ErrInvitationUnusable).Once()

	for method, path := range map[string]string{"GET": "tok", "POST": "tok/accept"} {
		assert.Equal(t, http.StatusNotFound, f.send(t, method, path).Code, path)
	}
	assert.Equal(t, http.StatusNotFound, f.send(t, http.MethodPost, "tok/reject").Code)
}

// The token cannot be decoded, so no service is asked about it. The request is
// built by hand: net/http refuses a malformed escape while parsing the URI.
func TestOrganizationInvitationLink_MalformedTokenEncoding(t *testing.T) {
	f := newOrgLinkFixture(t)
	for _, tc := range []struct {
		method, suffix string
		handler        http.HandlerFunc
	}{
		{http.MethodGet, "", f.srv.handleGetInvitationByToken},
		{http.MethodPost, "/accept", f.srv.handleAcceptInvitation},
		{http.MethodPost, "/reject", f.srv.handleRejectInvitation},
	} {
		req := createAuthenticatedRequest(tc.method, "/api/v1/invitations/placeholder"+tc.suffix, "", orgLinkUserID)
		req = addURLParams(req, map[string]string{"token": "bad%ZZtoken"})
		rec := httptest.NewRecorder()

		tc.handler(rec, req)

		require.Equal(t, http.StatusBadRequest, rec.Code)
		assert.Contains(t, rec.Body.String(), invitationMsgInvalidTokenEncoding)
		specconformance.AssertConformsToSpec(t, req, rec)
	}
}

// TestGetPendingInvitations_Unauthorized tests getting pending invitations without auth
func TestGetPendingInvitations_Unauthorized(t *testing.T) {
	cfg := &config.Config{}
	logger := slog.New(slog.DiscardHandler)
	srv := New("8080", nil, "test-api-key", cfg, logger)

	req, err := http.NewRequest("GET", "/api/v1/invitations/pending", nil)
	require.NoError(t, err)

	rr := httptest.NewRecorder()
	srv.ServeHTTP(rr, req)

	assert.Equal(t, http.StatusUnauthorized, rr.Code)
}

// TestGetPendingInvitations_RouteRegistered verifies the route is registered
func TestGetPendingInvitations_RouteRegistered(t *testing.T) {
	cfg := &config.Config{}
	logger := slog.New(slog.DiscardHandler)
	srv := New("8080", nil, "test-api-key", cfg, logger)

	req, err := http.NewRequest("GET", "/api/v1/invitations/pending", nil)
	require.NoError(t, err)
	req.Header.Set("Authorization", "Bearer test-token")

	rr := httptest.NewRecorder()
	srv.ServeHTTP(rr, req)

	// Should not return 404 (route not found)
	assert.NotEqual(t, http.StatusNotFound, rr.Code, "Route should be registered")
}

// TestAcceptInvitation_Unauthorized tests accepting invitation without auth
func TestAcceptInvitation_Unauthorized(t *testing.T) {
	cfg := &config.Config{}
	logger := slog.New(slog.DiscardHandler)
	srv := New("8080", nil, "test-api-key", cfg, logger)

	req, err := http.NewRequest("POST", "/api/v1/invitations/test-token-123/accept", nil)
	require.NoError(t, err)

	rr := httptest.NewRecorder()
	srv.ServeHTTP(rr, req)

	assert.Equal(t, http.StatusUnauthorized, rr.Code)
}

// TestAcceptInvitation_RouteRegistered verifies the route is registered
func TestAcceptInvitation_RouteRegistered(t *testing.T) {
	cfg := &config.Config{}
	logger := slog.New(slog.DiscardHandler)
	srv := New("8080", nil, "test-api-key", cfg, logger)

	req, err := http.NewRequest("POST", "/api/v1/invitations/test-token-123/accept", nil)
	require.NoError(t, err)
	req.Header.Set("Authorization", "Bearer test-token")

	rr := httptest.NewRecorder()
	srv.ServeHTTP(rr, req)

	// Should not return 404 (route not found)
	assert.NotEqual(t, http.StatusNotFound, rr.Code, "Route should be registered")
}

// TestRejectInvitation_Unauthorized tests rejecting invitation without auth
func TestRejectInvitation_Unauthorized(t *testing.T) {
	cfg := &config.Config{}
	logger := slog.New(slog.DiscardHandler)
	srv := New("8080", nil, "test-api-key", cfg, logger)

	req, err := http.NewRequest("POST", "/api/v1/invitations/test-token-123/reject", nil)
	require.NoError(t, err)

	rr := httptest.NewRecorder()
	srv.ServeHTTP(rr, req)

	assert.Equal(t, http.StatusUnauthorized, rr.Code)
}

// TestRejectInvitation_RouteRegistered verifies the route is registered
func TestRejectInvitation_RouteRegistered(t *testing.T) {
	cfg := &config.Config{}
	logger := slog.New(slog.DiscardHandler)
	srv := New("8080", nil, "test-api-key", cfg, logger)

	req, err := http.NewRequest("POST", "/api/v1/invitations/test-token-123/reject", nil)
	require.NoError(t, err)
	req.Header.Set("Authorization", "Bearer test-token")

	rr := httptest.NewRecorder()
	srv.ServeHTTP(rr, req)

	// Should not return 404 (route not found)
	assert.NotEqual(t, http.StatusNotFound, rr.Code, "Route should be registered")
}

// TestGetInvitationByToken_Unauthorized verifies anonymous callers receive 401.
func TestGetInvitationByToken_Unauthorized(t *testing.T) {
	cfg := &config.Config{}
	logger := slog.New(slog.DiscardHandler)
	srv := New("8080", nil, "test-api-key", cfg, logger)

	req, err := http.NewRequest("GET", "/api/v1/invitations/some-token-123", nil)
	require.NoError(t, err)

	rr := httptest.NewRecorder()
	srv.ServeHTTP(rr, req)

	assert.Equal(t, http.StatusUnauthorized, rr.Code)
}

// TestGetInvitationByToken_RouteRegistered confirms chi can match the new route.
func TestGetInvitationByToken_RouteRegistered(t *testing.T) {
	cfg := &config.Config{}
	logger := slog.New(slog.DiscardHandler)
	srv := New("8080", nil, "test-api-key", cfg, logger)

	req, err := http.NewRequest("GET", "/api/v1/invitations/some-token-123", nil)
	require.NoError(t, err)
	req.Header.Set("Authorization", "Bearer test-token")

	rr := httptest.NewRecorder()
	srv.ServeHTTP(rr, req)

	// Route registered → not a 404 (a 401 from auth middleware is the expected outcome
	// when the bearer token is invalid; either way it must NOT be a missing route).
	assert.NotEqual(t, http.StatusNotFound, rr.Code, "Route should be registered")
}

// TestGetInvitationByToken_PendingPath_NotShadowed verifies the existing
// /api/v1/invitations/pending route still hits the pending handler instead of
// being captured by the new {token} route.
//
// Asserting "not 404" is insufficient: auth middleware returns 401 before the
// handler runs, and a 401 satisfies "not 404" even if {token} did shadow
// /pending. So we use chi.Mux.Match to inspect the route pattern that chi
// actually picks for the path — that bypasses middleware and proves the
// static /pending route wins.
func TestGetInvitationByToken_PendingPath_NotShadowed(t *testing.T) {
	cfg := &config.Config{}
	logger := slog.New(slog.DiscardHandler)
	srv := New("8080", nil, "test-api-key", cfg, logger)

	rctx := chi.NewRouteContext()
	matched := srv.router.Match(rctx, http.MethodGet, "/api/v1/invitations/pending")
	require.True(t, matched, "router must register a route for /api/v1/invitations/pending")

	patterns := rctx.RoutePatterns
	require.NotEmpty(t, patterns, "chi must record at least one route pattern")
	last := patterns[len(patterns)-1]
	assert.Equal(t, "/pending", last,
		"GET /api/v1/invitations/pending must match the static /pending route, not {token}; got %v",
		patterns,
	)

	// And the {token} route is itself reachable for non-/pending paths.
	rctx2 := chi.NewRouteContext()
	matched2 := srv.router.Match(rctx2, http.MethodGet, "/api/v1/invitations/some-token-abc")
	require.True(t, matched2, "router must register a route for /api/v1/invitations/{token}")
	patterns2 := rctx2.RoutePatterns
	require.NotEmpty(t, patterns2)
	assert.Equal(t, "/{token}", patterns2[len(patterns2)-1],
		"non-pending path must match the {token} route; got %v", patterns2,
	)
}

// TestAcceptInvitation_EmptyToken tests accepting with empty token
func TestAcceptInvitation_EmptyToken(t *testing.T) {
	cfg := &config.Config{}
	logger := slog.New(slog.DiscardHandler)
	srv := New("8080", nil, "test-api-key", cfg, logger)

	// Empty token in URL
	req, err := http.NewRequest("POST", "/api/v1/invitations//accept", nil)
	require.NoError(t, err)
	req.Header.Set("Authorization", "Bearer test-token")

	rr := httptest.NewRecorder()
	srv.ServeHTTP(rr, req)

	// Should fail - either 404 (route not matched) or bad request
	assert.True(t, rr.Code >= 400)
}
