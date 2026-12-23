package server

import (
	"context"
	"errors"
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
	orgInvitesPath = orgTestPath + "/" + orgTestID + "/invitations"
	orgInviteID    = "0b0d3f5e-4a53-4b0e-8f5c-7a1f6f1f2a33"
	orgInviteTeam  = "7b0c5a7e-6f0e-4f43-9a53-0f3c1f4f1a10"
	orgInvitePath  = orgInvitesPath + "/" + orgInviteID
	orgInviteJSON  = `{"id":"` + orgInviteID + `","organization_id":"` + orgTestID + `","inviter_id":"` + orgTestTargetID + `",
		"invitee_email":"new@example.com","role":"member","team_assignments":[{"team_id":"` + orgInviteTeam + `","role":"admin"}],
		"token":"tok","status":"pending","expires_at":"1970-01-01T00:00:00Z","created_at":"1970-01-01T00:00:00Z"}`
)

type organizationInvitationsContainer struct {
	BaseMockContainer
	invitations services.OrganizationInvitationServiceInterface
}

func (c *organizationInvitationsContainer) OrganizationInvitationService() services.OrganizationInvitationServiceInterface {
	return c.invitations
}

func serveOrgInvites(
	t *testing.T, svc services.OrganizationInvitationServiceInterface, method, path, body string,
) *httptest.ResponseRecorder {
	t.Helper()
	r := chi.NewRouter()
	srv := &Server{
		container: &organizationInvitationsContainer{invitations: svc}, logger: slog.New(slog.DiscardHandler), router: r,
	}
	srv.setupOrganizationsRoutes(r)
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req = req.WithContext(context.WithValue(req.Context(), contextKeyUserID, orgTestUserID))
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	specconformance.AssertConformsToSpec(t, req, rec)
	return rec
}

func testOrgInvitation() *models.OrganizationInvitation {
	return &models.OrganizationInvitation{
		ID: orgInviteID, OrganizationID: orgTestID, InviterID: orgTestTargetID, InviteeEmail: "new@example.com",
		Role: models.OrganizationRoleMember, Token: "tok", Status: models.InvitationStatusPending,
		TeamAssignments: []models.OrganizationTeamAssignment{{TeamID: orgInviteTeam, Role: models.TeamMemberRoleAdmin}},
		ExpiresAt:       time.Unix(0, 0).UTC(), CreatedAt: time.Unix(0, 0).UTC(),
	}
}

func TestCreateOrganizationInvitations(t *testing.T) {
	svc := mocks.NewMockOrganizationInvitationServiceInterface(t)
	svc.EXPECT().Invite(mock.Anything, orgTestUserID, orgTestID, services.OrganizationInviteRequest{
		Emails: []string{"new@example.com", "old@example.com"}, Role: models.OrganizationRoleMember,
		TeamAssignments: testOrgInvitation().TeamAssignments,
	}).Return(&services.OrganizationInviteResult{
		Invitations: []*models.OrganizationInvitation{testOrgInvitation()}, AlreadyInvited: []string{"old@example.com"},
	}, nil).Once()

	rec := serveOrgInvites(t, svc, http.MethodPost, orgInvitesPath, `{"emails":["new@example.com","old@example.com"],
		"role":"member","team_assignments":[{"team_id":"`+orgInviteTeam+`","role":"admin"}]}`)
	require.Equal(t, http.StatusCreated, rec.Code, rec.Body.String())
	assert.JSONEq(t, `{"invitations":[`+orgInviteJSON+`],"already_invited":["old@example.com"]}`, rec.Body.String())

	// No teams, nothing created: arrays, never null.
	svc.EXPECT().Invite(mock.Anything, orgTestUserID, orgTestID, mock.Anything).
		Return(&services.OrganizationInviteResult{}, nil).Once()
	rec = serveOrgInvites(t, svc, http.MethodPost, orgInvitesPath, `{"emails":["old@example.com"],"role":"admin"}`)
	assert.JSONEq(t, `{"invitations":[],"already_invited":[]}`, rec.Body.String())
}

func TestCreateOrganizationInvitations_InvalidRequests(t *testing.T) {
	const teamJSON = `{"team_id":"` + orgInviteTeam + `","role":"member"}`
	many := `"a@example.com"` + strings.Repeat(`,"a@example.com"`, 50)
	for name, tc := range map[string]struct{ body, want string }{
		"no addresses":       {`{"emails":[],"role":"member"}`, "between 1 and 50"},
		"too many addresses": {`{"emails":[` + many + `],"role":"member"}`, "between 1 and 50"},
		"not an address":     {`{"emails":["nope"],"role":"member"}`, "valid email address"},
		"address too long": {
			`{"emails":["` + strings.Repeat("a", 250) + `@example.com"],"role":"member"}`, "at most 255",
		},
		"owner role": {`{"emails":["a@example.com"],"role":"owner"}`, "role must be"},
		"team twice": {
			`{"emails":["a@example.com"],"role":"member","team_assignments":[` + teamJSON + `,` + teamJSON + `]}`, "more than once",
		},
		"team owner role": {
			`{"emails":["a@example.com"],"role":"member","team_assignments":[{"team_id":"` + orgInviteTeam + `","role":"owner"}]}`,
			"team role must be",
		},
		"too many teams": {
			`{"emails":["a@example.com"],"role":"member","team_assignments":[` + teamJSON + strings.Repeat(`,`+teamJSON, 50) + `]}`,
			"at most 50",
		},
		"malformed": {`{`, "Invalid request body"},
	} {
		t.Run(name, func(t *testing.T) {
			rec := serveOrgInvites(t, mocks.NewMockOrganizationInvitationServiceInterface(t),
				http.MethodPost, orgInvitesPath, tc.body)
			require.Equal(t, http.StatusBadRequest, rec.Code, rec.Body.String())
			assert.Contains(t, rec.Body.String(), tc.want)
		})
	}
}

func TestListOrganizationInvitations(t *testing.T) {
	svc := mocks.NewMockOrganizationInvitationServiceInterface(t)
	svc.EXPECT().ListPending(mock.Anything, orgTestUserID, orgTestID, 10, 10).
		Return([]models.OrganizationInvitation{*testOrgInvitation()}, 11, nil).Once()
	rec := serveOrgInvites(t, svc, http.MethodGet, orgInvitesPath+"?page=2&limit=10", "")
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	assert.JSONEq(t, `{"invitations":[`+orgInviteJSON+`],"total_count":11,"page":2,"per_page":10,"total_pages":2}`,
		rec.Body.String())

	svc.EXPECT().ListPending(mock.Anything, orgTestUserID, orgTestID, 20, 0).Return(nil, 0, nil).Once()
	rec = serveOrgInvites(t, svc, http.MethodGet, orgInvitesPath, "")
	assert.Contains(t, rec.Body.String(), `"invitations":[]`)

	for _, query := range []string{"page=0", "limit=101"} {
		assert.Equal(t, http.StatusBadRequest, serveOrgInvites(t, svc, http.MethodGet, orgInvitesPath+"?"+query, "").Code)
	}
}

func TestRevokeAndResendOrganizationInvitation(t *testing.T) {
	svc := mocks.NewMockOrganizationInvitationServiceInterface(t)
	svc.EXPECT().Revoke(mock.Anything, orgTestUserID, orgTestID, orgInviteID).Return(nil)
	svc.EXPECT().Resend(mock.Anything, orgTestUserID, orgTestID, orgInviteID).Return(testOrgInvitation(), nil)

	assert.Equal(t, http.StatusNoContent, serveOrgInvites(t, svc, http.MethodDelete, orgInvitePath, "").Code)
	rec := serveOrgInvites(t, svc, http.MethodPost, orgInvitePath+"/resend", "")
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	assert.JSONEq(t, orgInviteJSON, rec.Body.String())
}

func TestOrganizationInvitations_ErrorMapping(t *testing.T) {
	const invite = `{"emails":["a@example.com"],"role":"member"}`
	for name, tc := range map[string]struct {
		err      error
		want     int
		wantBody string
	}{
		"allowlist":    {&services.InviteesNotAllowedError{Emails: []string{"a@example.com"}}, 400, codeEmailNotAllowed},
		"members":      {&services.OrganizationMembersExistError{Emails: []string{"a@example.com"}}, 409, `"duplicate_emails":["a@example.com"]`},
		"teams":        {&services.InvalidTeamAssignmentsError{TeamIDs: []string{orgInviteTeam}}, 400, codeInvalidTeam},
		"no right":     {services.ErrPermissionDenied, 403, "FORBIDDEN"},
		"organization": {services.ErrOrganizationNotFound, 404, "Organization not found"},
		"failure":      {errors.New("db down"), 500, "Internal server error"},
	} {
		t.Run(name, func(t *testing.T) {
			svc := mocks.NewMockOrganizationInvitationServiceInterface(t)
			svc.EXPECT().Invite(mock.Anything, mock.Anything, mock.Anything, mock.Anything).Return(nil, tc.err)
			rec := serveOrgInvites(t, svc, http.MethodPost, orgInvitesPath, invite)
			require.Equal(t, tc.want, rec.Code, rec.Body.String())
			assert.Contains(t, rec.Body.String(), tc.wantBody)
		})
	}
	for want, err := range map[int]error{
		404: repositories.ErrOrganizationInvitationNotFound, 409: repositories.ErrOrganizationInvitationNotPending,
	} {
		svc := mocks.NewMockOrganizationInvitationServiceInterface(t)
		svc.EXPECT().Revoke(mock.Anything, mock.Anything, mock.Anything, mock.Anything).Return(err)
		svc.EXPECT().Resend(mock.Anything, mock.Anything, mock.Anything, mock.Anything).Return(nil, err)
		assert.Equal(t, want, serveOrgInvites(t, svc, http.MethodDelete, orgInvitePath, "").Code)
		assert.Equal(t, want, serveOrgInvites(t, svc, http.MethodPost, orgInvitePath+"/resend", "").Code)
	}
}
