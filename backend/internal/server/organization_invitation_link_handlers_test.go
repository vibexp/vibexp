package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/vibexp/vibexp/internal/models"
	"github.com/vibexp/vibexp/internal/repositories"
	"github.com/vibexp/vibexp/internal/services"
	servicesmocks "github.com/vibexp/vibexp/internal/services/mocks"
	"github.com/vibexp/vibexp/internal/specconformance"
)

const (
	orgLinkOrgID  = "770e8400-e29b-41d4-a716-446655440222"
	orgLinkUserID = "user-1"
)

// orgLinkContainer adds the organization invitation service to the container of
// the team invitation tests: the token endpoints use both.
type orgLinkContainer struct {
	*invConfContainer
	organizations services.OrganizationInvitationServiceInterface
}

func (c *orgLinkContainer) OrganizationInvitationService() services.OrganizationInvitationServiceInterface {
	return c.organizations
}

type orgLinkFixture struct {
	srv   *Server
	teams *invConfMocks
	svc   *servicesmocks.MockOrganizationInvitationServiceInterface
}

func newOrgLinkFixture(t *testing.T) *orgLinkFixture {
	t.Helper()
	f := &orgLinkFixture{teams: newInvConfMocks(t), svc: servicesmocks.NewMockOrganizationInvitationServiceInterface(t)}
	f.srv = newInvConfServer(f.teams)
	f.srv.container = &orgLinkContainer{
		invConfContainer: f.srv.container.(*invConfContainer), organizations: f.svc,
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
			ID: confInvitationID, OrganizationID: orgLinkOrgID, InviteeEmail: "invitee@example.com",
			Role: models.OrganizationRoleAdmin, Token: "tok", Status: models.InvitationStatusPending,
			ExpiresAt: time.Now().Add(time.Hour), CreatedAt: time.Now(),
		},
		OrganizationName: "Acme", Teams: teams,
		InvitedBy: &models.InviterInfo{ID: "i", Name: "Ada", Email: "ada@example.com"},
	}
}

func platformTeam() models.OrganizationInvitationTeam {
	return models.OrganizationInvitationTeam{ID: confTeamID, Name: "Platform"}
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
	assert.Equal(t, []models.InvitationTeam{{ID: confTeamID, Name: "Platform"}}, got.Invitation.Teams)
	assert.Equal(t, "Platform", got.Invitation.TeamName)
	assert.Equal(t, "admin", got.Invitation.Role)
}

func TestOrganizationInvitationLink_PendingListsBothKinds(t *testing.T) {
	f := newOrgLinkFixture(t)
	verified := time.Now()
	invitee := &models.User{ID: orgLinkUserID, Email: "invitee@example.com", EmailVerifiedAt: &verified}
	f.teams.userRepo.On("GetByID", mock.Anything, orgLinkUserID).
		Return(invitee, nil)
	f.teams.userRepo.On("GetByID", mock.Anything, "inviter-1").Return(&models.User{ID: "inviter-1", Name: "Boss"}, nil)
	f.teams.invRepo.On("GetPendingByEmail", mock.Anything, "invitee@example.com").
		Return([]models.TeamInvitation{pendingInvitation()}, nil)
	f.teams.teamRepo.On("GetByID", mock.Anything, confTeamID).Return(&models.Team{ID: confTeamID, Name: "Team"}, nil)
	f.svc.EXPECT().ListForInvitee(mock.Anything, invitee).
		Return([]services.OrganizationInvitationDetails{orgLinkDetails()}, nil).Once()

	rec := f.send(t, http.MethodGet, "pending")

	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	var got models.PendingInvitationsListResponse
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &got))
	require.Len(t, got.Invitations, 2)
	assert.Equal(t, 2, got.TotalCount)
	assert.Empty(t, got.Invitations[0].OrganizationID)
	assert.Equal(t, "Acme", got.Invitations[1].TeamName, "without teams, the organization's name")
}

// An account whose address is not verified sees neither kind of pending
// invitation, and no token of either (#1810).
func TestOrganizationInvitationLink_PendingHidesBothKindsFromAnUnverifiedAccount(t *testing.T) {
	f := newOrgLinkFixture(t)
	invitee := &models.User{ID: orgLinkUserID, Email: "invitee@example.com"}
	f.teams.userRepo.On("GetByID", mock.Anything, orgLinkUserID).Return(invitee, nil)
	f.svc.EXPECT().ListForInvitee(mock.Anything, invitee).
		Return([]services.OrganizationInvitationDetails{}, nil).Once()

	rec := f.send(t, http.MethodGet, "pending")

	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	var got models.PendingInvitationsListResponse
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &got))
	assert.Empty(t, got.Invitations)
	assert.Equal(t, 0, got.TotalCount)
	assert.Contains(t, rec.Body.String(), `"invitations":[]`)
	f.teams.invRepo.AssertNotCalled(t, "GetPendingByEmail", mock.Anything, mock.Anything)
}

func TestOrganizationInvitationLink_Accept(t *testing.T) {
	f := newOrgLinkFixture(t)
	f.svc.EXPECT().Accept(mock.Anything, orgLinkUserID, "tok").Return(&services.OrganizationInvitationJoin{
		OrganizationID: orgLinkOrgID, OrganizationName: "Acme",
		Teams: []models.OrganizationInvitationTeam{platformTeam()}, LandingTeam: platformTeam(),
	}, nil).Once()

	rec := f.send(t, http.MethodPost, "tok/accept")

	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	assert.JSONEq(t, `{"team_id":"`+confTeamID+`","team_name":"Platform","message":"Successfully joined Acme",
		"organization_id":"`+orgLinkOrgID+`","organization_name":"Acme","teams":[{"id":"`+confTeamID+`","name":"Platform"}]}`,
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
	f.teams.invRepo.On("GetByToken", mock.Anything, "tok").Return(nil, repositories.ErrTeamInvitationNotFound).Times(3)

	for method, path := range map[string]string{"GET": "tok", "POST": "tok/accept"} {
		assert.Equal(t, http.StatusNotFound, f.send(t, method, path).Code, path)
	}
	assert.Equal(t, http.StatusNotFound, f.send(t, http.MethodPost, "tok/reject").Code)
}
