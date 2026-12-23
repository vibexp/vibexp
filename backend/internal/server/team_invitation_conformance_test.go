package server

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/vibexp/vibexp/internal/authz"
	"github.com/vibexp/vibexp/internal/config"
	"github.com/vibexp/vibexp/internal/models"
	"github.com/vibexp/vibexp/internal/repositories"
	repomocks "github.com/vibexp/vibexp/internal/repositories/mocks"
	"github.com/vibexp/vibexp/internal/services"
	servicesmocks "github.com/vibexp/vibexp/internal/services/mocks"
	"github.com/vibexp/vibexp/internal/specconformance"
)

// These tests close the invitations slice of the progressive-conformance work
// (#255 / epic #122): every invitation op gets a spec-validated success-response
// assertion so hand-marshaled drift becomes a build failure. #249 already covered
// GET /teams/{id}/invitations; this file covers the remaining six.
//
// All six handlers reach a *concrete* *services.TeamInvitationService (not an
// interface), so each test constructs a real service wired to mocked repos +
// collaborators and serves it through a container that also exposes the handler's
// direct container reads (UserRepository/TeamRepository/TeamService).

const (
	confTeamID       = "550e8400-e29b-41d4-a716-446655440000"
	confInvitationID = "660e8400-e29b-41d4-a716-446655440111"
	confOrgID        = "770e8400-e29b-41d4-a716-446655440222"
)

type invConfMocks struct {
	invRepo    *repomocks.MockTeamInvitationRepository
	orgInvRepo *repomocks.MockOrganizationInvitationRepository
	teamRepo   *repomocks.MockTeamRepository
	userRepo   *repomocks.MockUserRepository
	memberRepo *repomocks.MockTeamMemberRepository
	email      *servicesmocks.MockEmailServiceInterface
	authz      *servicesmocks.MockAuthorizationServiceInterface
	teamSvc    *servicesmocks.MockTeamServiceInterface
	// allowlist is the access allowlist invitations are checked against; nil
	// (the default) is an instance without one.
	allowlist services.AccessAllowlistResolver
}

func newInvConfMocks(t *testing.T) *invConfMocks {
	return &invConfMocks{
		invRepo:    repomocks.NewMockTeamInvitationRepository(t),
		orgInvRepo: repomocks.NewMockOrganizationInvitationRepository(t),
		teamRepo:   repomocks.NewMockTeamRepository(t),
		userRepo:   repomocks.NewMockUserRepository(t),
		memberRepo: repomocks.NewMockTeamMemberRepository(t),
		email:      servicesmocks.NewMockEmailServiceInterface(t),
		authz:      servicesmocks.NewMockAuthorizationServiceInterface(t),
		teamSvc:    servicesmocks.NewMockTeamServiceInterface(t),
	}
}

// invConfContainer embeds BaseMockContainer (nil defaults) and overrides only the
// accessors the invitation handlers touch.
type invConfContainer struct {
	BaseMockContainer
	invitationSvc *services.TeamInvitationService
	teamSvc       services.TeamServiceInterface
	userRepo      repositories.UserRepository
	teamRepo      repositories.TeamRepository
}

func (c *invConfContainer) TeamInvitationService() *services.TeamInvitationService {
	return c.invitationSvc
}
func (c *invConfContainer) TeamAccessResolver() services.TeamAccessResolver {
	return teamServiceAccess{teams: c.teamSvc}
}

func (c *invConfContainer) TeamService() services.TeamServiceInterface  { return c.teamSvc }
func (c *invConfContainer) UserRepository() repositories.UserRepository { return c.userRepo }
func (c *invConfContainer) TeamRepository() repositories.TeamRepository { return c.teamRepo }

func newInvConfServer(m *invConfMocks) *Server {
	logger := slog.New(slog.DiscardHandler)
	svc := services.NewTeamInvitationService(services.TeamInvitationServiceDeps{
		InvitationRepo:             m.invRepo,
		OrganizationInvitationRepo: m.orgInvRepo,
		TeamRepo:                   m.teamRepo,
		TeamMemberRepo:             m.memberRepo,
		UserRepo:                   m.userRepo,
		EmailService:               m.email,
		Authz:                      m.authz,
		Allowlist:                  m.allowlist,
		Cfg:                        &config.Config{},
		Logger:                     logger,
	})
	return &Server{
		port: "8080",
		container: &invConfContainer{
			invitationSvc: svc,
			teamSvc:       m.teamSvc,
			userRepo:      m.userRepo,
			teamRepo:      m.teamRepo,
		},
		logger: logger,
	}
}

func pendingInvitation() models.TeamInvitation {
	return models.TeamInvitation{
		ID:           confInvitationID,
		TeamID:       confTeamID,
		InviterID:    "inviter-1",
		InviteeEmail: "invitee@example.com",
		Role:         models.TeamMemberRoleMember,
		Token:        "tok-abc-123",
		Status:       models.InvitationStatusPending,
		ExpiresAt:    time.Now().Add(48 * time.Hour),
		CreatedAt:    time.Now(),
		UpdatedAt:    time.Now(),
	}
}

// GET /api/v1/invitations/pending
func TestHandleGetPendingInvitations_Conformance(t *testing.T) {
	m := newInvConfMocks(t)
	inv := pendingInvitation()

	verified := time.Now()
	m.userRepo.On("GetByID", mock.Anything, "user-1").
		Return(&models.User{ID: "user-1", Email: "invitee@example.com", Name: "Invitee", EmailVerifiedAt: &verified}, nil).Once()
	m.invRepo.On("GetPendingByEmail", mock.Anything, "invitee@example.com").
		Return([]models.TeamInvitation{inv}, nil).Once()
	m.teamRepo.On("GetByID", mock.Anything, confTeamID).
		Return(&models.Team{ID: confTeamID, Name: "Acme"}, nil).Once()
	m.userRepo.On("GetByID", mock.Anything, "inviter-1").
		Return(&models.User{ID: "inviter-1", Email: "boss@example.com", Name: "Boss"}, nil).Once()

	srv := newInvConfServer(m)
	req := createAuthenticatedRequest("GET", "/api/v1/invitations/pending", "", "user-1")
	rr := httptest.NewRecorder()

	srv.handleGetPendingInvitations(rr, req)

	require.Equal(t, http.StatusOK, rr.Code)
	var resp models.PendingInvitationsListResponse
	require.NoError(t, json.Unmarshal(rr.Body.Bytes(), &resp))
	require.Len(t, resp.Invitations, 1)
	assert.Equal(t, "Acme", resp.Invitations[0].TeamName)
	specconformance.AssertConformsToSpec(t, req, rr)
}

// GET /api/v1/invitations/{token}
func TestHandleGetInvitationByToken_Conformance(t *testing.T) {
	m := newInvConfMocks(t)
	inv := pendingInvitation()

	m.invRepo.On("GetByToken", mock.Anything, "tok-abc-123").Return(&inv, nil).Once()
	m.teamRepo.On("GetByID", mock.Anything, confTeamID).
		Return(&models.Team{ID: confTeamID, Name: "Acme"}, nil).Once()
	m.userRepo.On("GetByID", mock.Anything, "inviter-1").
		Return(&models.User{ID: "inviter-1", Email: "boss@example.com", Name: "Boss"}, nil).Once()

	srv := newInvConfServer(m)
	req := createAuthenticatedRequest("GET", "/api/v1/invitations/tok-abc-123", "", "user-1")
	req = addURLParams(req, map[string]string{"token": "tok-abc-123"})
	rr := httptest.NewRecorder()

	srv.handleGetInvitationByToken(rr, req)

	require.Equal(t, http.StatusOK, rr.Code)
	var resp models.InvitationDetailsResponse
	require.NoError(t, json.Unmarshal(rr.Body.Bytes(), &resp))
	assert.Equal(t, "tok-abc-123", resp.Invitation.Token)
	assert.Equal(t, "Acme", resp.Invitation.TeamName)
	specconformance.AssertConformsToSpec(t, req, rr)
}

// POST /api/v1/invitations/{token}/accept
func TestHandleAcceptInvitation_Conformance(t *testing.T) {
	m := newInvConfMocks(t)
	inv := pendingInvitation()

	m.invRepo.On("GetByToken", mock.Anything, "tok-abc-123").Return(&inv, nil).Once()
	m.userRepo.On("GetByID", mock.Anything, "user-1").
		Return(&models.User{ID: "user-1", Email: "invitee@example.com"}, nil).Once()
	// Not yet a member → GetByTeamAndUser returns an error (the success path).
	m.memberRepo.On("GetByTeamAndUser", mock.Anything, confTeamID, "user-1").
		Return((*models.TeamMember)(nil), repositories.ErrUserNotFound).Once()
	m.invRepo.On("Accept", mock.Anything, confInvitationID, mock.AnythingOfType("*models.TeamMember")).
		Return(nil).Once()
	m.teamSvc.On("GetTeam", mock.Anything, "user-1", confTeamID).
		Return(&models.Team{ID: confTeamID, Name: "Acme"}, nil).Once()

	srv := newInvConfServer(m)
	req := createAuthenticatedRequest("POST", "/api/v1/invitations/tok-abc-123/accept", "", "user-1")
	req = addURLParams(req, map[string]string{"token": "tok-abc-123"})
	rr := httptest.NewRecorder()

	srv.handleAcceptInvitation(rr, req)

	require.Equal(t, http.StatusOK, rr.Code)
	var resp models.AcceptInvitationResponse
	require.NoError(t, json.Unmarshal(rr.Body.Bytes(), &resp))
	assert.Equal(t, confTeamID, resp.TeamID)
	assert.Equal(t, "Acme", resp.TeamName)
	specconformance.AssertConformsToSpec(t, req, rr)
}

// POST /api/v1/invitations/{token}/reject
func TestHandleRejectInvitation_Conformance(t *testing.T) {
	m := newInvConfMocks(t)
	inv := pendingInvitation()

	m.invRepo.On("GetByToken", mock.Anything, "tok-abc-123").Return(&inv, nil).Once()
	m.userRepo.On("GetByID", mock.Anything, "user-1").
		Return(&models.User{ID: "user-1", Email: "invitee@example.com"}, nil).Once()
	m.invRepo.On("UpdateStatus", mock.Anything, confInvitationID, models.InvitationStatusRejected).
		Return(nil).Once()

	srv := newInvConfServer(m)
	req := createAuthenticatedRequest("POST", "/api/v1/invitations/tok-abc-123/reject", "", "user-1")
	req = addURLParams(req, map[string]string{"token": "tok-abc-123"})
	rr := httptest.NewRecorder()

	srv.handleRejectInvitation(rr, req)

	require.Equal(t, http.StatusNoContent, rr.Code)
	specconformance.AssertConformsToSpec(t, req, rr)
}

// POST /api/v1/teams/{id}/invitations
func TestHandleSendTeamInvitations_Conformance(t *testing.T) {
	m := newInvConfMocks(t)

	m.authz.On("Can", mock.Anything, "user-1", confTeamID, authz.MemberInvite).Return(nil).Once()
	m.teamRepo.On("GetByID", mock.Anything, confTeamID).Return(confTeam(), nil).Once()
	// Inviter display-name lookup.
	m.userRepo.On("GetByID", mock.Anything, "user-1").
		Return(&models.User{ID: "user-1", Name: "Boss", Email: "boss@example.com"}, nil).Once()
	// New invitee: not an existing user. Stored as an organization invitation
	// assigning the team (#1742); nothing reaches team_invitations.
	m.userRepo.On("GetByEmail", mock.Anything, "new@example.com").
		Return((*models.User)(nil), repositories.ErrUserNotFound).Once()
	m.orgInvRepo.On("CreateForTeam", mock.Anything, confOrgID, confTeamID, mock.Anything).
		Return(func(
			_ context.Context, _, _ string, invitations []*models.OrganizationInvitation,
		) []*models.OrganizationInvitation {
			for _, invitation := range invitations {
				invitation.ID, invitation.OrganizationID = confInvitationID, confOrgID
				invitation.Status, invitation.CreatedAt = models.InvitationStatusPending, time.Now()
			}
			return invitations
		}, nil).Once()
	m.email.On("SendTeamInvitation", mock.Anything, confTeamID,
		mock.AnythingOfType("*models.TeamInvitation"), "Acme", "Boss").
		Return(nil).Once()

	srv := newInvConfServer(m)
	body := `{"emails":["new@example.com"],"role":"admin"}`
	req := createAuthenticatedRequest("POST", "/api/v1/teams/"+confTeamID+"/invitations", body, "user-1")
	req = addURLParams(req, map[string]string{"id": confTeamID})
	rr := httptest.NewRecorder()

	srv.handleSendTeamInvitations(rr, req)

	require.Equal(t, http.StatusCreated, rr.Code)
	var resp []models.InvitationResponse
	require.NoError(t, json.Unmarshal(rr.Body.Bytes(), &resp))
	require.Len(t, resp, 1)
	assert.Equal(t, confInvitationID, resp[0].ID)
	assert.Equal(t, confTeamID, resp[0].TeamID)
	assert.Equal(t, "admin", resp[0].Role, "the team role, not the organization role")
	assert.Equal(t, "pending", resp[0].Status)
	assert.Equal(t, "new@example.com", resp[0].InviteeEmail)
	assert.Empty(t, resp[0].Token, "the create response must not carry the token")
	specconformance.AssertConformsToSpec(t, req, rr)
}

// confTeam is the shared team of confOrgID the invitation handlers act on.
func confTeam() *models.Team {
	return &models.Team{ID: confTeamID, Name: "Acme", OrganizationID: confOrgID}
}

// confOrgInvitation is a pending organization invitation assigning teamIDs.
func confOrgInvitation(teamIDs ...string) *models.OrganizationInvitation {
	inv := &models.OrganizationInvitation{
		ID: confInvitationID, OrganizationID: confOrgID, InviterID: "inviter-1",
		InviteeEmail: "invitee@example.com", Role: models.OrganizationRoleMember, Token: "tok-abc-123",
		Status: models.InvitationStatusPending, ExpiresAt: time.Now().Add(48 * time.Hour), CreatedAt: time.Now(),
	}
	for _, id := range teamIDs {
		inv.TeamAssignments = append(inv.TeamAssignments,
			models.OrganizationTeamAssignment{TeamID: id, Role: models.TeamMemberRoleMember})
	}
	return inv
}

// DELETE /api/v1/teams/{id}/invitations/{invitationId}
func TestHandleRevokeInvitation_Conformance(t *testing.T) {
	m := newInvConfMocks(t)

	m.authz.On("Can", mock.Anything, "user-1", confTeamID, authz.MemberInvite).Return(nil).Once()
	m.teamRepo.On("GetByID", mock.Anything, confTeamID).Return(confTeam(), nil).Once()
	m.orgInvRepo.On("GetPending", mock.Anything, confOrgID, confInvitationID).
		Return(confOrgInvitation(confTeamID), nil).Once()
	m.orgInvRepo.On("Revoke", mock.Anything, confOrgID, confInvitationID).
		Return(confOrgInvitation(confTeamID), nil).Once()

	srv := newInvConfServer(m)
	req := createAuthenticatedRequest("DELETE",
		"/api/v1/teams/"+confTeamID+"/invitations/"+confInvitationID, "", "user-1")
	req = addURLParams(req, map[string]string{"id": confTeamID, "invitationId": confInvitationID})
	rr := httptest.NewRecorder()

	srv.handleRevokeInvitation(rr, req)

	require.Equal(t, http.StatusNoContent, rr.Code)
	specconformance.AssertConformsToSpec(t, req, rr)
}

// POST /api/v1/teams/{id}/invitations with an address the access allowlist does
// not admit (#1434): the whole request is a spec-conformant 400 naming it, and
// nothing is created, not even for the admitted address.
func TestHandleSendTeamInvitations_OutsideAllowlist_Conformance(t *testing.T) {
	m := newInvConfMocks(t)
	m.allowlist = staticAllowlistResolver([]string{"example.com"}, nil)
	m.authz.On("Can", mock.Anything, "user-1", confTeamID, authz.MemberInvite).Return(nil).Once()
	m.teamRepo.On("GetByID", mock.Anything, confTeamID).
		Return(&models.Team{ID: confTeamID, Name: "Acme", IsPersonal: false}, nil).Once()
	// invRepo and email are strict mocks with no expectations: creating or
	// sending anything fails the test.

	srv := newInvConfServer(m)
	body := `{"emails":["inside@example.com","Mallory@Elsewhere.test"],"role":"member"}`
	req := createAuthenticatedRequest("POST", "/api/v1/teams/"+confTeamID+"/invitations", body, "user-1")
	req = addURLParams(req, map[string]string{"id": confTeamID})
	rr := httptest.NewRecorder()

	srv.handleSendTeamInvitations(rr, req)

	require.Equal(t, http.StatusBadRequest, rr.Code, rr.Body.String())
	var resp struct {
		Code             string `json:"code"`
		Detail           string `json:"detail"`
		ValidationErrors []struct {
			Field, Message, Code string
		} `json:"validation_errors"`
	}
	require.NoError(t, json.Unmarshal(rr.Body.Bytes(), &resp))
	assert.Equal(t, "VALIDATION_FAILED", resp.Code)
	assert.Contains(t, resp.Detail, "mallory@elsewhere.test")
	assert.NotContains(t, resp.Detail, "inside@example.com", "only the rejected address is named")
	require.Len(t, resp.ValidationErrors, 1)
	assert.Equal(t, "emails", resp.ValidationErrors[0].Field)
	assert.Equal(t, codeEmailNotAllowed, resp.ValidationErrors[0].Code)
	assert.Contains(t, resp.ValidationErrors[0].Message, "mallory@elsewhere.test")
	specconformance.AssertConformsToSpec(t, req, rr)
}
