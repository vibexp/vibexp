package services

import (
	"context"
	stderrors "errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/vibexp/vibexp/internal/config"
	"github.com/vibexp/vibexp/internal/models"
	"github.com/vibexp/vibexp/internal/repositories"
	"github.com/vibexp/vibexp/internal/repositories/mocks"
)

// Fixtures shared by the Accept/Reject/Revoke/Get tests below. Tokens are plain
// strings: the service treats them as opaque lookup keys.
const (
	invActionToken  = "invitation-token-abc"
	invActionInvID  = "inv-100"
	invActionTeamID = "team-100"
	invActionUserID = "user-100"
	invActionEmail  = "invitee@example.com"
)

// invitationActionMocks bundles every mock the invitation-action tests touch.
type invitationActionMocks struct {
	invitationRepo *mocks.MockTeamInvitationRepository
	orgInvitations *mocks.MockOrganizationInvitationRepository
	teamRepo       *mocks.MockTeamRepository
	teamMemberRepo *mocks.MockTeamMemberRepository
	userRepo       *mocks.MockUserRepository
}

// newInvitationActionMocks wires a TeamInvitationService to fresh mocks. The
// authz dependency is the real AuthorizationService fed by the member-repo mock,
// so tests stub the caller's membership row to choose an authz outcome — they do
// not re-test the permission matrix itself (internal/authz owns that).
func newInvitationActionMocks() (*TeamInvitationService, *invitationActionMocks) {
	m := &invitationActionMocks{
		invitationRepo: &mocks.MockTeamInvitationRepository{},
		orgInvitations: &mocks.MockOrganizationInvitationRepository{},
		teamRepo:       &mocks.MockTeamRepository{},
		teamMemberRepo: &mocks.MockTeamMemberRepository{},
		userRepo:       &mocks.MockUserRepository{},
	}
	svc := NewTeamInvitationService(TeamInvitationServiceDeps{
		InvitationRepo:             m.invitationRepo,
		OrganizationInvitationRepo: m.orgInvitations,
		TeamRepo:                   m.teamRepo,
		TeamMemberRepo:             m.teamMemberRepo,
		UserRepo:                   m.userRepo,
		EmailService:               &MockEmailService{},
		Authz:                      NewAuthorizationService(NewTeamAccessResolver(m.teamMemberRepo), nil),
		Cfg:                        &config.Config{},
		Logger:                     nil,
	})
	return svc, m
}

// pendingInvitationFixture returns a pending, unexpired invitation carrying an
// admin role — deliberately not the default member role, so the tests can prove
// the role is copied from the invitation rather than defaulted.
func pendingInvitationFixture() *models.TeamInvitation {
	return &models.TeamInvitation{
		ID:           invActionInvID,
		TeamID:       invActionTeamID,
		InviterID:    "user-inviter",
		InviteeEmail: invActionEmail,
		Role:         models.TeamMemberRoleAdmin,
		Token:        invActionToken,
		Status:       models.InvitationStatusPending,
		ExpiresAt:    time.Now().Add(24 * time.Hour),
		CreatedAt:    time.Now().Add(-time.Hour),
		UpdatedAt:    time.Now().Add(-time.Hour),
	}
}

// acceptInvitationCase drives one AcceptInvitation scenario. All cases share
// the same wiring; the flags say how far execution must get.
type acceptInvitationCase struct {
	name            string
	mutate          func(*models.TeamInvitation)
	userEmail       string
	alreadyMember   bool
	acceptErr       error
	wantErrContains string
	// wantAccepted: execution reached the repository's Accept.
	wantAccepted bool
}

func acceptInvitationCases() []acceptInvitationCase {
	return []acceptInvitationCase{
		{
			name:         "success with exact email match",
			userEmail:    invActionEmail,
			wantAccepted: true,
		},
		{
			// The comparison is strings.EqualFold: a case-different email is the
			// SAME mailbox and must be accepted, not rejected.
			name:         "success with case-different email",
			userEmail:    "INVITEE@Example.COM",
			wantAccepted: true,
		},
		{
			name:            "wrong email is rejected",
			userEmail:       "someone-else@example.com",
			wantErrContains: "different email address",
		},
		{
			name:            "already accepted invitation cannot be accepted again",
			mutate:          func(i *models.TeamInvitation) { i.Status = models.InvitationStatusAccepted },
			userEmail:       invActionEmail,
			wantErrContains: "invitation is not pending",
		},
		{
			name:            "revoked invitation cannot be accepted",
			mutate:          func(i *models.TeamInvitation) { i.Status = models.InvitationStatusRevoked },
			userEmail:       invActionEmail,
			wantErrContains: "invitation is not pending",
		},
		{
			name:            "expired invitation cannot be accepted",
			mutate:          func(i *models.TeamInvitation) { i.ExpiresAt = time.Now().Add(-time.Minute) },
			userEmail:       invActionEmail,
			wantErrContains: "invitation has expired",
		},
		{
			name:            "existing team member cannot accept again",
			userEmail:       invActionEmail,
			alreadyMember:   true,
			wantErrContains: "already a member of this team",
		},
		{
			// The member row and the status change are ONE repository call
			// (#1435): a failure writes neither.
			name:            "a storage failure aborts the accept",
			userEmail:       invActionEmail,
			acceptErr:       stderrors.New("insert failed"),
			wantErrContains: "failed to accept invitation",
			wantAccepted:    true,
		},
		{
			name:            "another request accepted it first",
			userEmail:       invActionEmail,
			acceptErr:       repositories.ErrTeamInvitationNotPending,
			wantErrContains: "invitation is not pending",
			wantAccepted:    true,
		},
		{
			name:            "the user became a member in between",
			userEmail:       invActionEmail,
			acceptErr:       repositories.ErrTeamMemberExists,
			wantErrContains: "already a member of this team",
			wantAccepted:    true,
		},
	}
}

// arrangeAcceptInvitation builds the service and wires every mock one
// AcceptInvitation case needs: the (optionally mutated) pending invitation, the
// caller's user row, the membership lookup chosen by tc.alreadyMember, and the
// Accept outcome injected by tc.acceptErr. Which of
// those calls actually happen is what the test body asserts per case.
func arrangeAcceptInvitation(tc acceptInvitationCase) (*TeamInvitationService, *invitationActionMocks) {
	svc, m := newInvitationActionMocks()
	invitation := pendingInvitationFixture()
	if tc.mutate != nil {
		tc.mutate(invitation)
	}

	m.invitationRepo.On("GetByToken", mock.Anything, invActionToken).Return(invitation, nil)
	m.userRepo.On("GetByID", mock.Anything, invActionUserID).
		Return(&models.User{ID: invActionUserID, Email: tc.userEmail}, nil)
	if tc.alreadyMember {
		m.teamMemberRepo.On("GetByTeamAndUser", mock.Anything, invActionTeamID, invActionUserID).
			Return(&models.TeamMember{TeamID: invActionTeamID, UserID: invActionUserID}, nil)
	} else {
		m.teamMemberRepo.On("GetByTeamAndUser", mock.Anything, invActionTeamID, invActionUserID).
			Return((*models.TeamMember)(nil), repositories.ErrTeamMemberNotFound)
	}
	// The role on the new member row must be the role from the
	// invitation (admin here), never a default.
	m.invitationRepo.On("Accept", mock.Anything, invActionInvID, mock.MatchedBy(func(member *models.TeamMember) bool {
		return member.TeamID == invActionTeamID &&
			member.UserID == invActionUserID &&
			member.Role == invitation.Role &&
			!member.CreatedAt.IsZero() &&
			!member.UpdatedAt.IsZero()
	})).Return(tc.acceptErr)

	return svc, m
}

func TestTeamInvitationService_AcceptInvitation(t *testing.T) {
	for _, tc := range acceptInvitationCases() {
		t.Run(tc.name, func(t *testing.T) {
			svc, m := arrangeAcceptInvitation(tc)

			teamID, err := svc.AcceptInvitation(context.Background(), invActionToken, invActionUserID)

			if tc.wantErrContains != "" {
				require.Error(t, err)
				assert.Contains(t, err.Error(), tc.wantErrContains)
				assert.Empty(t, teamID)
			} else {
				require.NoError(t, err)
				assert.Equal(t, invActionTeamID, teamID)
			}

			if tc.wantAccepted {
				m.invitationRepo.AssertCalled(t, "Accept", mock.Anything, invActionInvID, mock.Anything)
			} else {
				m.invitationRepo.AssertNotCalled(t, "Accept", mock.Anything, mock.Anything, mock.Anything)
			}
			// The two writes never happen on their own any more.
			m.teamMemberRepo.AssertNotCalled(t, "Create", mock.Anything, mock.Anything)
			m.invitationRepo.AssertNotCalled(t, "UpdateStatus", mock.Anything, mock.Anything, mock.Anything)
		})
	}
}

func TestTeamInvitationService_AcceptInvitation_TokenLookupFails(t *testing.T) {
	svc, m := newInvitationActionMocks()
	m.invitationRepo.On("GetByToken", mock.Anything, "missing-token").
		Return((*models.TeamInvitation)(nil), repositories.ErrTeamInvitationNotFound)

	teamID, err := svc.AcceptInvitation(context.Background(), "missing-token", invActionUserID)

	require.Error(t, err)
	assert.Contains(t, err.Error(), "invalid invitation token")
	assert.Empty(t, teamID)
	m.userRepo.AssertNotCalled(t, "GetByID", mock.Anything, mock.Anything)
	m.teamMemberRepo.AssertNotCalled(t, "Create", mock.Anything, mock.Anything)
}

func TestTeamInvitationService_AcceptInvitation_UserLookupFails(t *testing.T) {
	svc, m := newInvitationActionMocks()
	m.invitationRepo.On("GetByToken", mock.Anything, invActionToken).Return(pendingInvitationFixture(), nil)
	m.userRepo.On("GetByID", mock.Anything, invActionUserID).
		Return((*models.User)(nil), stderrors.New("database unavailable"))

	teamID, err := svc.AcceptInvitation(context.Background(), invActionToken, invActionUserID)

	require.Error(t, err)
	assert.Contains(t, err.Error(), "failed to get user")
	assert.Empty(t, teamID)
	m.teamMemberRepo.AssertNotCalled(t, "Create", mock.Anything, mock.Anything)
	m.invitationRepo.AssertNotCalled(t, "UpdateStatus", mock.Anything, mock.Anything, mock.Anything)
}

// rejectInvitationCase drives one RejectInvitation scenario.
type rejectInvitationCase struct {
	name              string
	mutate            func(*models.TeamInvitation)
	userEmail         string
	updateErr         error
	wantErrContains   string
	wantStatusUpdated bool
}

func rejectInvitationCases() []rejectInvitationCase {
	return []rejectInvitationCase{
		{
			name:              "success with exact email match",
			userEmail:         invActionEmail,
			wantStatusUpdated: true,
		},
		{
			name:              "success with case-different email",
			userEmail:         "Invitee@EXAMPLE.com",
			wantStatusUpdated: true,
		},
		{
			// Pinned semantics: RejectInvitation checks pending-ness but NOT
			// expiry, so an expired-but-still-pending invitation can be
			// rejected — declining a dead invitation is harmless.
			name:              "expired but pending invitation can still be rejected",
			mutate:            func(i *models.TeamInvitation) { i.ExpiresAt = time.Now().Add(-time.Hour) },
			userEmail:         invActionEmail,
			wantStatusUpdated: true,
		},
		{
			name:            "wrong email is rejected",
			userEmail:       "someone-else@example.com",
			wantErrContains: "not authorized to reject",
		},
		{
			name:            "already accepted invitation cannot be rejected",
			mutate:          func(i *models.TeamInvitation) { i.Status = models.InvitationStatusAccepted },
			userEmail:       invActionEmail,
			wantErrContains: "invitation is not pending",
		},
		{
			name:            "revoked invitation cannot be rejected",
			mutate:          func(i *models.TeamInvitation) { i.Status = models.InvitationStatusRevoked },
			userEmail:       invActionEmail,
			wantErrContains: "invitation is not pending",
		},
		{
			name:              "status update failure propagates",
			userEmail:         invActionEmail,
			updateErr:         stderrors.New("update failed"),
			wantErrContains:   "failed to update invitation status",
			wantStatusUpdated: true,
		},
	}
}

func TestTeamInvitationService_RejectInvitation(t *testing.T) {
	for _, tc := range rejectInvitationCases() {
		t.Run(tc.name, func(t *testing.T) {
			svc, m := newInvitationActionMocks()
			invitation := pendingInvitationFixture()
			if tc.mutate != nil {
				tc.mutate(invitation)
			}

			m.invitationRepo.On("GetByToken", mock.Anything, invActionToken).Return(invitation, nil)
			m.userRepo.On("GetByID", mock.Anything, invActionUserID).
				Return(&models.User{ID: invActionUserID, Email: tc.userEmail}, nil)
			m.invitationRepo.On("UpdateStatus", mock.Anything, invActionInvID, models.InvitationStatusRejected).
				Return(tc.updateErr)

			err := svc.RejectInvitation(context.Background(), invActionToken, invActionUserID)

			if tc.wantErrContains != "" {
				require.Error(t, err)
				assert.Contains(t, err.Error(), tc.wantErrContains)
			} else {
				require.NoError(t, err)
			}

			if tc.wantStatusUpdated {
				m.invitationRepo.AssertCalled(t, "UpdateStatus", mock.Anything, invActionInvID,
					models.InvitationStatusRejected)
			} else {
				m.invitationRepo.AssertNotCalled(t, "UpdateStatus", mock.Anything, mock.Anything, mock.Anything)
			}
		})
	}
}

func TestTeamInvitationService_RejectInvitation_TokenLookupFails(t *testing.T) {
	svc, m := newInvitationActionMocks()
	m.invitationRepo.On("GetByToken", mock.Anything, "missing-token").
		Return((*models.TeamInvitation)(nil), repositories.ErrTeamInvitationNotFound)

	err := svc.RejectInvitation(context.Background(), "missing-token", invActionUserID)

	require.Error(t, err)
	assert.Contains(t, err.Error(), "invalid invitation token")
	m.invitationRepo.AssertNotCalled(t, "UpdateStatus", mock.Anything, mock.Anything, mock.Anything)
}

func TestTeamInvitationService_RejectInvitation_UserLookupFails(t *testing.T) {
	svc, m := newInvitationActionMocks()
	m.invitationRepo.On("GetByToken", mock.Anything, invActionToken).Return(pendingInvitationFixture(), nil)
	m.userRepo.On("GetByID", mock.Anything, invActionUserID).
		Return((*models.User)(nil), stderrors.New("database unavailable"))

	err := svc.RejectInvitation(context.Background(), invActionToken, invActionUserID)

	require.Error(t, err)
	assert.Contains(t, err.Error(), "failed to get user")
	m.invitationRepo.AssertNotCalled(t, "UpdateStatus", mock.Anything, mock.Anything, mock.Anything)
}

// stubRevokerRole stubs the caller's membership row that the authz check
// resolves during RevokeInvitation / GetTeamInvitations.
func stubRevokerRole(m *invitationActionMocks, role models.TeamMemberRole) {
	m.teamMemberRepo.On("GetByTeamAndUser", mock.Anything, invActionTeamID, invActionUserID).
		Return(&models.TeamMember{TeamID: invActionTeamID, UserID: invActionUserID, Role: role}, nil)
}

// Revoke and list read organization invitations that assign the team (#1742).
const (
	invActionOrgID      = "org-100"
	invActionOrgInvID   = "7c9e6679-7425-40de-944b-e07fc1f90ae7"
	invActionOtherTeam  = "team-200"
	invActionRevokeTeam = invActionTeamID
)

// stubActionTeam stubs the shared team the revoke and list tests act on.
func stubActionTeam(m *invitationActionMocks) {
	m.teamRepo.On("GetByID", mock.Anything, invActionTeamID).
		Return(&models.Team{ID: invActionTeamID, OrganizationID: invActionOrgID, Name: "Acme"}, nil)
}

// orgInvitationFixture is a pending organization invitation assigning teams,
// each with the admin role.
func orgInvitationFixture(teamIDs ...string) *models.OrganizationInvitation {
	assignments := make([]models.OrganizationTeamAssignment, 0, len(teamIDs))
	for _, id := range teamIDs {
		assignments = append(assignments, models.OrganizationTeamAssignment{TeamID: id, Role: models.TeamMemberRoleAdmin})
	}
	return &models.OrganizationInvitation{
		ID: invActionOrgInvID, OrganizationID: invActionOrgID, InviterID: "user-inviter",
		InviteeEmail: invActionEmail, Role: models.OrganizationRoleMember, TeamAssignments: assignments,
		Token: invActionToken, Status: models.InvitationStatusPending, ExpiresAt: time.Now().Add(time.Hour),
	}
}

func TestTeamInvitationService_RevokeInvitation_Success(t *testing.T) {
	svc, m := newInvitationActionMocks()
	stubRevokerRole(m, models.TeamMemberRoleOwner)
	stubActionTeam(m)
	m.orgInvitations.On("GetPending", mock.Anything, invActionOrgID, invActionOrgInvID).
		Return(orgInvitationFixture(invActionRevokeTeam), nil)
	m.orgInvitations.On("Revoke", mock.Anything, invActionOrgID, invActionOrgInvID).
		Return(orgInvitationFixture(invActionRevokeTeam), nil)

	err := svc.RevokeInvitation(context.Background(), invActionUserID, invActionTeamID, invActionOrgInvID)

	require.NoError(t, err)
	m.orgInvitations.AssertCalled(t, "Revoke", mock.Anything, invActionOrgID, invActionOrgInvID)
	m.invitationRepo.AssertNotCalled(t, "UpdateStatus", mock.Anything, mock.Anything, mock.Anything)
}

func TestTeamInvitationService_RevokeInvitation_PermissionDenied(t *testing.T) {
	svc, m := newInvitationActionMocks()
	// A plain member lacks authz.MemberInvite; the matrix decides, this test
	// only stubs the membership row that feeds it.
	stubRevokerRole(m, models.TeamMemberRoleMember)

	err := svc.RevokeInvitation(context.Background(), invActionUserID, invActionTeamID, invActionOrgInvID)

	require.Error(t, err)
	assert.ErrorIs(t, err, ErrPermissionDenied)
	m.orgInvitations.AssertNotCalled(t, "GetPending", mock.Anything, mock.Anything, mock.Anything)
	m.orgInvitations.AssertNotCalled(t, "Revoke", mock.Anything, mock.Anything, mock.Anything)
}

// Everything that is not a pending invitation of this team reads as not found,
// so the deprecated endpoint never reveals invitations of other teams.
func TestTeamInvitationService_RevokeInvitation_NotFound(t *testing.T) {
	cases := []struct {
		name         string
		invitationID string
		stored       *models.OrganizationInvitation
		lookupErr    error
	}{
		{name: "not a uuid", invitationID: "missing-inv"},
		{name: "unknown", invitationID: invActionOrgInvID, lookupErr: repositories.ErrOrganizationInvitationNotFound},
		{name: "no longer pending", invitationID: invActionOrgInvID,
			lookupErr: repositories.ErrOrganizationInvitationNotPending},
		{name: "another team's", invitationID: invActionOrgInvID, stored: orgInvitationFixture(invActionOtherTeam)},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			svc, m := newInvitationActionMocks()
			stubRevokerRole(m, models.TeamMemberRoleAdmin)
			stubActionTeam(m)
			if tc.stored != nil || tc.lookupErr != nil {
				m.orgInvitations.On("GetPending", mock.Anything, invActionOrgID, tc.invitationID).
					Return(tc.stored, tc.lookupErr)
			}

			err := svc.RevokeInvitation(context.Background(), invActionUserID, invActionTeamID, tc.invitationID)

			var notFound *InvitationNotFoundError
			require.ErrorAs(t, err, &notFound)
			assert.Contains(t, err.Error(), "invitation not found")
			m.orgInvitations.AssertNotCalled(t, "Revoke", mock.Anything, mock.Anything, mock.Anything)
		})
	}
}

// An invitation that also assigns other teams is left to the organization
// endpoint (decision 4 of #1742).
func TestTeamInvitationService_RevokeInvitation_SpansTeams(t *testing.T) {
	svc, m := newInvitationActionMocks()
	stubRevokerRole(m, models.TeamMemberRoleAdmin)
	stubActionTeam(m)
	m.orgInvitations.On("GetPending", mock.Anything, invActionOrgID, invActionOrgInvID).
		Return(orgInvitationFixture(invActionTeamID, invActionOtherTeam), nil)

	err := svc.RevokeInvitation(context.Background(), invActionUserID, invActionTeamID, invActionOrgInvID)

	var spans *TeamInvitationSpansTeamsError
	require.ErrorAs(t, err, &spans)
	assert.Equal(t, "/api/v1/organizations/"+invActionOrgID+"/invitations/"+invActionOrgInvID, spans.ReplacementPath())
	assert.Contains(t, err.Error(), spans.ReplacementPath())
	m.orgInvitations.AssertNotCalled(t, "Revoke", mock.Anything, mock.Anything, mock.Anything)
}

func TestTeamInvitationService_RevokeInvitation_TeamLookupFails(t *testing.T) {
	svc, m := newInvitationActionMocks()
	stubRevokerRole(m, models.TeamMemberRoleAdmin)
	m.teamRepo.On("GetByID", mock.Anything, invActionTeamID).Return((*models.Team)(nil), stderrors.New("db down"))

	err := svc.RevokeInvitation(context.Background(), invActionUserID, invActionTeamID, invActionOrgInvID)

	require.Error(t, err)
	assert.Contains(t, err.Error(), "failed to get team")
}

func TestTeamInvitationService_RevokeInvitation_RevokeFails(t *testing.T) {
	cases := map[string]struct {
		err  error
		want string
	}{
		"database":         {err: stderrors.New("update failed"), want: "failed to revoke invitation"},
		"revoked meantime": {err: repositories.ErrOrganizationInvitationNotPending, want: "invitation not found"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			svc, m := newInvitationActionMocks()
			stubRevokerRole(m, models.TeamMemberRoleAdmin)
			stubActionTeam(m)
			m.orgInvitations.On("GetPending", mock.Anything, invActionOrgID, invActionOrgInvID).
				Return(orgInvitationFixture(invActionTeamID), nil)
			m.orgInvitations.On("Revoke", mock.Anything, invActionOrgID, invActionOrgInvID).Return(nil, tc.err)

			err := svc.RevokeInvitation(context.Background(), invActionUserID, invActionTeamID, invActionOrgInvID)

			require.Error(t, err)
			assert.Contains(t, err.Error(), tc.want)
		})
	}
}

func TestTeamInvitationService_GetTeamInvitations_Success(t *testing.T) {
	svc, m := newInvitationActionMocks()
	stubRevokerRole(m, models.TeamMemberRoleAdmin)
	stubActionTeam(m)
	multi := *orgInvitationFixture(invActionOtherTeam, invActionTeamID)
	multi.ID = "inv-2"
	multi.TeamAssignments[1].Role = models.TeamMemberRoleMember
	stored := []models.OrganizationInvitation{*orgInvitationFixture(invActionTeamID), multi}
	m.orgInvitations.On("ListPendingForTeam", mock.Anything, invActionOrgID, invActionTeamID).Return(stored, nil)

	invitations, err := svc.GetTeamInvitations(context.Background(), invActionUserID, invActionTeamID)

	require.NoError(t, err)
	require.Len(t, invitations, 2)
	// Each in the team invitation shape, with the role it grants in this team.
	assert.Equal(t, models.TeamInvitation{
		ID: invActionOrgInvID, TeamID: invActionTeamID, InviterID: "user-inviter", InviteeEmail: invActionEmail,
		Role: models.TeamMemberRoleAdmin, Token: invActionToken, Status: models.InvitationStatusPending,
		ExpiresAt: stored[0].ExpiresAt,
	}, invitations[0])
	assert.Equal(t, "inv-2", invitations[1].ID)
	assert.Equal(t, invActionTeamID, invitations[1].TeamID)
	assert.Equal(t, models.TeamMemberRoleMember, invitations[1].Role)
	m.invitationRepo.AssertNotCalled(t, "GetByTeamID", mock.Anything, mock.Anything)
}

func TestTeamInvitationService_GetTeamInvitations_PermissionDenied(t *testing.T) {
	svc, m := newInvitationActionMocks()
	// A non-member resolves to a denial, and the invitation list must never be
	// fetched.
	m.teamMemberRepo.On("GetByTeamAndUser", mock.Anything, invActionTeamID, invActionUserID).
		Return((*models.TeamMember)(nil), repositories.ErrTeamMemberNotFound)

	invitations, err := svc.GetTeamInvitations(context.Background(), invActionUserID, invActionTeamID)

	require.Error(t, err)
	assert.ErrorIs(t, err, ErrPermissionDenied)
	assert.Nil(t, invitations)
	m.orgInvitations.AssertNotCalled(t, "ListPendingForTeam", mock.Anything, mock.Anything, mock.Anything)
}

func TestTeamInvitationService_GetTeamInvitations_RepoError(t *testing.T) {
	svc, m := newInvitationActionMocks()
	stubRevokerRole(m, models.TeamMemberRoleOwner)
	stubActionTeam(m)
	m.orgInvitations.On("ListPendingForTeam", mock.Anything, invActionOrgID, invActionTeamID).
		Return([]models.OrganizationInvitation(nil), stderrors.New("database unavailable"))

	invitations, err := svc.GetTeamInvitations(context.Background(), invActionUserID, invActionTeamID)

	require.Error(t, err)
	assert.Contains(t, err.Error(), "failed to get team invitations")
	assert.Nil(t, invitations)
}

func TestTeamInvitationService_GetTeamInvitations_TeamLookupFails(t *testing.T) {
	svc, m := newInvitationActionMocks()
	stubRevokerRole(m, models.TeamMemberRoleOwner)
	m.teamRepo.On("GetByID", mock.Anything, invActionTeamID).Return((*models.Team)(nil), stderrors.New("db down"))

	_, err := svc.GetTeamInvitations(context.Background(), invActionUserID, invActionTeamID)

	require.Error(t, err)
	assert.Contains(t, err.Error(), "failed to get team")
}

func TestTeamInvitationService_GetPendingInvitations_Success(t *testing.T) {
	svc, m := newInvitationActionMocks()
	// Pinned semantics: the service does NO pending-filtering of its own — the
	// repository query (GetPendingByEmail) owns that contract. The service only
	// converts values to pointers, preserving order.
	stored := []models.TeamInvitation{
		{ID: "inv-1", TeamID: "team-a", InviteeEmail: invActionEmail, Status: models.InvitationStatusPending},
		{ID: "inv-2", TeamID: "team-b", InviteeEmail: invActionEmail, Status: models.InvitationStatusPending},
	}
	m.invitationRepo.On("GetPendingByEmail", mock.Anything, invActionEmail).Return(stored, nil)

	invitations, err := svc.GetPendingInvitations(context.Background(), invActionVerifiedUser())

	require.NoError(t, err)
	require.Len(t, invitations, 2)
	assert.Equal(t, "inv-1", invitations[0].ID)
	assert.Equal(t, "inv-2", invitations[1].ID)
	assert.Equal(t, stored[0], *invitations[0])
	assert.Equal(t, stored[1], *invitations[1])
}

func TestTeamInvitationService_GetPendingInvitations_Empty(t *testing.T) {
	svc, m := newInvitationActionMocks()
	m.invitationRepo.On("GetPendingByEmail", mock.Anything, invActionEmail).
		Return([]models.TeamInvitation{}, nil)

	invitations, err := svc.GetPendingInvitations(context.Background(), invActionVerifiedUser())

	require.NoError(t, err)
	assert.Empty(t, invitations)
}

func TestTeamInvitationService_GetPendingInvitations_RepoError(t *testing.T) {
	svc, m := newInvitationActionMocks()
	m.invitationRepo.On("GetPendingByEmail", mock.Anything, invActionEmail).
		Return([]models.TeamInvitation(nil), stderrors.New("database unavailable"))

	invitations, err := svc.GetPendingInvitations(context.Background(), invActionVerifiedUser())

	require.Error(t, err)
	assert.Contains(t, err.Error(), "failed to get pending invitations")
	assert.Nil(t, invitations)
}

func invActionVerifiedUser() *models.User {
	verified := time.Now()
	return &models.User{ID: invActionUserID, Email: invActionEmail, EmailVerifiedAt: &verified}
}

// An account whose address is not verified gets no team invitations, as it
// gets no organization invitations, and the store is not asked (#1810).
func TestTeamInvitationService_GetPendingInvitations_UnverifiedAccount(t *testing.T) {
	svc, m := newInvitationActionMocks()

	invitations, err := svc.GetPendingInvitations(context.Background(),
		&models.User{ID: invActionUserID, Email: invActionEmail})

	require.NoError(t, err)
	assert.NotNil(t, invitations)
	assert.Empty(t, invitations)
	m.invitationRepo.AssertNotCalled(t, "GetPendingByEmail", mock.Anything, mock.Anything)
}
