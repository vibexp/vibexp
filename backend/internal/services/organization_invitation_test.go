package services

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/vibexp/vibexp/internal/logging/logtest"
	"github.com/vibexp/vibexp/internal/models"
	"github.com/vibexp/vibexp/internal/repositories"
	"github.com/vibexp/vibexp/internal/repositories/mocks"
)

// orgInvites is an organization with an owner, an admin and a member, and the
// teams "shared", "private" and "foreign" (of another organization).
type orgInvites struct {
	repo  *mocks.MockOrganizationInvitationRepository
	email *MockEmailService
	audit *auditEvents
	svc   *OrganizationInvitationService
}

func newOrgInvites(t *testing.T, allowed []string) *orgInvites {
	t.Helper()
	logger, _ := logtest.New()
	f := &orgInvites{
		repo: mocks.NewMockOrganizationInvitationRepository(t), email: &MockEmailService{}, audit: &auditEvents{},
	}
	members := newOrgMembers(t, map[string]models.OrganizationRole{
		"owner": roleOwner, "admin": roleAdmin, "member": roleMember,
	})
	users := mocks.NewMockUserRepository(t)
	users.EXPECT().GetByID(mock.Anything, mock.Anything).
		Return(&models.User{Name: "Ada", Email: "ada@example.com"}, nil).Maybe()
	users.EXPECT().GetByEmail(mock.Anything, "member@example.com").Return(&models.User{ID: "member"}, nil).Maybe()
	users.EXPECT().GetByEmail(mock.Anything, "outsider@example.com").Return(&models.User{ID: "outsider"}, nil).Maybe()
	users.EXPECT().GetByEmail(mock.Anything, mock.Anything).Return(nil, repositories.ErrUserNotFound).Maybe()
	teams := mocks.NewMockTeamRepository(t)
	for _, team := range []models.Team{
		{ID: "shared", Name: "Platform", OrganizationID: "org"},
		{ID: "private", OrganizationID: "org", IsPersonal: true},
		{ID: "foreign", OrganizationID: "other"},
	} {
		teams.EXPECT().GetByID(mock.Anything, team.ID).Return(&team, nil).Maybe()
	}
	teams.EXPECT().GetByID(mock.Anything, "unknown").Return(nil, repositories.ErrTeamNotFound).Maybe()
	f.svc = NewOrganizationInvitationService(OrganizationInvitationServiceDeps{
		Invitations: f.repo, Organizations: members.repo, Teams: teams, Users: users, Email: f.email,
		Authz:     NewOrganizationAuthorizationService(members.repo, f.audit),
		Allowlist: newStaticAllowlistResolver(logger, allowed), Audit: f.audit, Logger: logger,
	})
	return f
}

// createExcept makes CreateBatch store every invitation but those for skip and
// report replaced.
func (f *orgInvites) createExcept(skip string, replaced ...*models.OrganizationInvitation) {
	f.repo.EXPECT().CreateBatch(mock.Anything, "org", mock.Anything).RunAndReturn(
		func(_ context.Context, id string, in []*models.OrganizationInvitation) (
			[]*models.OrganizationInvitation, []*models.OrganizationInvitation, error,
		) {
			var out []*models.OrganizationInvitation
			for _, inv := range in {
				if inv.InviteeEmail != skip {
					inv.ID, inv.OrganizationID = "inv-"+inv.InviteeEmail, id
					out = append(out, inv)
				}
			}
			return out, replaced, nil
		}).Once()
}

func platformAs(role models.TeamMemberRole) []models.OrganizationTeamAssignment {
	return []models.OrganizationTeamAssignment{{TeamID: "shared", Role: role}}
}

func TestOrganizationInvitation_Invite(t *testing.T) {
	f := newOrgInvites(t, nil)
	f.createExcept("pending@example.com")
	// A failed email does not fail the request: the link can still be shared.
	f.email.On("SendOrganizationInvitation", mock.Anything, mock.Anything, "Acme", "Ada", []string{"Platform"}).
		Return(errors.New("smtp down")).Twice()

	got, err := f.svc.Invite(context.Background(), "admin", "org", OrganizationInviteRequest{
		Emails: []string{" New@Example.com", "new@example.com", "outsider@example.com", "pending@example.com"},
		Role:   roleAdmin, TeamAssignments: platformAs(models.TeamMemberRoleAdmin),
	})

	require.NoError(t, err)
	require.Len(t, got.Invitations, 2)
	assert.Equal(t, []string{"pending@example.com"}, got.AlreadyInvited)
	first, second := got.Invitations[0], got.Invitations[1]
	assert.Equal(t, "new@example.com", first.InviteeEmail, "normalized and invited once")
	assert.Equal(t, "outsider@example.com", second.InviteeEmail, "an account outside the organization can be invited")
	assert.Equal(t, "admin", first.InviterID)
	assert.Equal(t, roleAdmin, first.Role)
	assert.Equal(t, platformAs(models.TeamMemberRoleAdmin), first.TeamAssignments)
	assert.WithinDuration(t, time.Now().Add(7*24*time.Hour), first.ExpiresAt, time.Minute)
	assert.NotEqual(t, first.Token, second.Token)
	f.email.AssertExpectations(t)

	require.Len(t, f.audit.got, 2, "one event per invitation")
	event := f.audit.got[0]
	assert.Equal(t, models.AuditOpOrganizationInviteSent, event.Operation)
	assert.Equal(t, "org", event.OrganizationID)
	assert.Equal(t, "admin", *event.Actor.UserID)
	assert.Equal(t, map[string]any{
		"invitee_email": "new@example.com", "role": "admin", "team_ids": []string{"shared"},
	}, event.Metadata, "the token is not recorded")
}

func TestOrganizationInvitation_InviteAuditsReplacedInvitations(t *testing.T) {
	f := newOrgInvites(t, nil)
	f.createExcept("", &models.OrganizationInvitation{
		ID: "expired", OrganizationID: "org", InviteeEmail: "new@example.com", Role: roleMember,
	})
	f.email.On("SendOrganizationInvitation", mock.Anything, mock.Anything, "Acme", "Ada", []string(nil)).Return(nil).Once()

	_, err := f.svc.Invite(context.Background(), "admin", "org",
		OrganizationInviteRequest{Emails: []string{"new@example.com"}, Role: roleMember})

	require.NoError(t, err)
	f.email.AssertExpectations(t)
	require.Len(t, f.audit.got, 2)
	revoked, sent := f.audit.got[0], f.audit.got[1]
	assert.Equal(t, models.AuditOpOrganizationInviteRevoked, revoked.Operation)
	assert.Equal(t, "expired", revoked.ResourceID)
	assert.Equal(t, "admin", *revoked.Actor.UserID)
	assert.Equal(t, "replaced", revoked.Metadata["trigger"])
	assert.Equal(t, models.AuditOpOrganizationInviteSent, sent.Operation)
}

// A refused batch creates nothing and sends nothing: the repository and email
// mocks fail the test on any call.
func TestOrganizationInvitation_InviteRefused(t *testing.T) {
	ok := []string{"new@example.com"}
	team := func(id string) []models.OrganizationTeamAssignment {
		return []models.OrganizationTeamAssignment{{TeamID: "shared"}, {TeamID: id}}
	}
	tests := []struct {
		name    string
		actor   string
		req     OrganizationInviteRequest
		wantErr string
		wantIs  error
	}{
		{name: "a plain member", actor: "member", req: OrganizationInviteRequest{Emails: ok}, wantIs: ErrPermissionDenied},
		{name: "a non-member", actor: "stranger", req: OrganizationInviteRequest{Emails: ok}, wantIs: ErrOrganizationNotFound},
		{
			name: "an existing member", actor: "admin",
			req:     OrganizationInviteRequest{Emails: append(ok, "Member@example.com")},
			wantErr: (&OrganizationMembersExistError{Emails: []string{"member@example.com"}}).Error(),
		},
		{
			name: "not on the allowlist", actor: "admin",
			req:     OrganizationInviteRequest{Emails: append(ok, "blocked@example.com")},
			wantErr: (&InviteesNotAllowedError{Emails: []string{"blocked@example.com"}}).Error(),
		},
		{
			name: "a private workspace", actor: "admin", req: OrganizationInviteRequest{Emails: ok, TeamAssignments: team("private")},
			wantErr: (&InvalidTeamAssignmentsError{TeamIDs: []string{"private"}}).Error(),
		},
		{
			name: "a team of another organization", actor: "admin",
			req:     OrganizationInviteRequest{Emails: ok, TeamAssignments: team("foreign")},
			wantErr: (&InvalidTeamAssignmentsError{TeamIDs: []string{"foreign"}}).Error(),
		},
		{
			name: "an unknown team", actor: "admin", req: OrganizationInviteRequest{Emails: ok, TeamAssignments: team("unknown")},
			wantErr: (&InvalidTeamAssignmentsError{TeamIDs: []string{"unknown"}}).Error(),
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newOrgInvites(t, []string{"new@example.com", "member@example.com"})
			tt.req.Role = roleMember
			got, err := f.svc.Invite(context.Background(), tt.actor, "org", tt.req)
			assert.Nil(t, got)
			if tt.wantIs != nil {
				require.ErrorIs(t, err, tt.wantIs)
				return
			}
			require.EqualError(t, err, tt.wantErr)
			assert.Empty(t, f.audit.got)
		})
	}
}

func TestOrganizationInvitation_Revoke(t *testing.T) {
	f := newOrgInvites(t, nil)
	f.repo.EXPECT().Revoke(mock.Anything, "org", "inv").Return(&models.OrganizationInvitation{
		ID: "inv", OrganizationID: "org", InviteeEmail: "new@example.com", Role: roleMember,
	}, nil).Once()

	require.NoError(t, f.svc.Revoke(context.Background(), "owner", "org", "inv"))

	event := f.audit.only(t)
	assert.Equal(t, models.AuditOpOrganizationInviteRevoked, event.Operation)
	assert.Equal(t, "inv", event.ResourceID)
	assert.Equal(t, "owner", *event.Actor.UserID)

	f.repo.EXPECT().Revoke(mock.Anything, "org", "gone").
		Return(nil, repositories.ErrOrganizationInvitationNotPending).Once()
	require.ErrorIs(t, f.svc.Revoke(context.Background(), "owner", "org", "gone"),
		repositories.ErrOrganizationInvitationNotPending)
	assert.Len(t, f.audit.got, 1, "a failed revocation is not recorded")
}

func TestOrganizationInvitation_Resend(t *testing.T) {
	f := newOrgInvites(t, nil)
	// One assigned team was deleted since: the email names the remaining one.
	stored := &models.OrganizationInvitation{
		ID: "inv", OrganizationID: "org", InviteeEmail: "new@example.com", Role: roleMember, Token: "same",
		TeamAssignments: []models.OrganizationTeamAssignment{{TeamID: "unknown"}, {TeamID: "shared"}},
	}
	f.repo.EXPECT().GetPending(mock.Anything, "org", "inv").Return(stored, nil).Once()
	f.repo.EXPECT().Extend(mock.Anything, "org", "inv", mock.MatchedBy(func(at time.Time) bool {
		return time.Until(at) > 6*24*time.Hour
	})).Return(stored, nil).Once()
	f.email.On("SendOrganizationInvitation", mock.Anything, stored, "Acme", "Ada", []string{"Platform"}).Return(nil).Once()

	got, err := f.svc.Resend(context.Background(), "admin", "org", "inv")

	require.NoError(t, err)
	assert.Equal(t, "same", got.Token, "the link stays the same")
	f.email.AssertExpectations(t)
	event := f.audit.only(t)
	assert.Equal(t, models.AuditOpOrganizationInviteSent, event.Operation)
	assert.Equal(t, "resend", event.Metadata["trigger"])
}

// Extend and the email are not expected: a refused resend changes nothing.
func TestOrganizationInvitation_ResendRefused(t *testing.T) {
	for email, want := range map[string]error{
		"blocked@example.com": &InviteesNotAllowedError{Emails: []string{"blocked@example.com"}},
		"member@example.com":  &OrganizationMembersExistError{Emails: []string{"member@example.com"}},
	} {
		f := newOrgInvites(t, []string{"member@example.com"})
		f.repo.EXPECT().GetPending(mock.Anything, "org", "inv").
			Return(&models.OrganizationInvitation{ID: "inv", InviteeEmail: email}, nil).Once()
		_, err := f.svc.Resend(context.Background(), "admin", "org", "inv")
		assert.Equal(t, want, err)
		assert.Empty(t, f.audit.got)
	}
	f := newOrgInvites(t, nil)
	f.repo.EXPECT().GetPending(mock.Anything, "org", "gone").
		Return(nil, repositories.ErrOrganizationInvitationNotPending).Once()
	_, err := f.svc.Resend(context.Background(), "admin", "org", "gone")
	require.ErrorIs(t, err, repositories.ErrOrganizationInvitationNotPending)
}

func TestOrganizationInvitation_ManagingNeedsThePermission(t *testing.T) {
	f := newOrgInvites(t, nil)
	ctx := context.Background()
	for actor, want := range map[string]error{"member": ErrPermissionDenied, "stranger": ErrOrganizationNotFound} {
		_, _, err := f.svc.ListPending(ctx, actor, "org", 10, 0)
		require.ErrorIs(t, err, want)
		require.ErrorIs(t, f.svc.Revoke(ctx, actor, "org", "inv"), want)
		_, err = f.svc.Resend(ctx, actor, "org", "inv")
		require.ErrorIs(t, err, want)
	}
	f.repo.EXPECT().ListPending(mock.Anything, "org", 10, 20).Return([]models.OrganizationInvitation{{ID: "inv"}}, 21, nil)
	got, total, err := f.svc.ListPending(ctx, "admin", "org", 10, 20)
	require.NoError(t, err)
	assert.Len(t, got, 1)
	assert.Equal(t, 21, total)
}

// An owner invitation comes from an instance admin (#1780).
func TestOrganizationInvitation_OwnerInvitation(t *testing.T) {
	f := newOrgInvites(t, nil)
	ctx := context.Background()
	invitation := models.OrganizationInvitation{ID: "inv", OrganizationID: "org", Role: roleOwner, Token: "secret"}
	ordinary := models.OrganizationInvitation{ID: "other", Role: roleMember, Token: "shared"}
	f.repo.EXPECT().ListPending(mock.Anything, "org", 10, 0).
		Return([]models.OrganizationInvitation{invitation, ordinary}, 2, nil).Once()
	f.repo.EXPECT().GetPending(mock.Anything, "org", "inv").Return(&invitation, nil)

	listed, _, err := f.svc.ListPending(ctx, "owner", "org", 10, 0)
	require.NoError(t, err)
	assert.Empty(t, listed[0].Token)
	assert.Equal(t, "shared", listed[1].Token)

	_, err = f.svc.Resend(ctx, "owner", "org", "inv")
	require.ErrorIs(t, err, ErrOwnerInvitationNotResendable)
	require.ErrorIs(t, f.svc.Revoke(ctx, "admin", "org", "inv"), ErrOrganizationOwnerOnly)
	assert.Empty(t, f.audit.got)

	f.repo.EXPECT().Revoke(mock.Anything, "org", "inv").Return(&invitation, nil).Once()
	require.NoError(t, f.svc.Revoke(ctx, "owner", "org", "inv"))
}
