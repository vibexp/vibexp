package services

import (
	"context"
	stderrors "errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/vibexp/vibexp/internal/authz"
	"github.com/vibexp/vibexp/internal/logging/logtest"
	"github.com/vibexp/vibexp/internal/models"
	"github.com/vibexp/vibexp/internal/repositories"
	"github.com/vibexp/vibexp/internal/repositories/mocks"
	"github.com/vibexp/vibexp/internal/services/notifications"
)

// sentNotifications keeps what TeamService sends, and fails with err.
type sentNotifications struct {
	requests []*notifications.SendRequest
	err      error
	ctxErr   error // of the last call
}

func (s *sentNotifications) Send(ctx context.Context, req *notifications.SendRequest) error {
	s.requests = append(s.requests, req)
	s.ctxErr = ctx.Err()
	return s.err
}

type addMembersFixture struct {
	members *mocks.MockTeamMemberRepository
	users   *mocks.MockUserRepository
	events  *auditEvents
	sent    *sentNotifications
	service *TeamService
}

// newAddMembersFixture has testAuthzUserID in the team testAuthzTeamID as role.
func newAddMembersFixture(t *testing.T, role models.TeamMemberRole, personal bool) *addMembersFixture {
	t.Helper()
	f := &addMembersFixture{
		members: mocks.NewMockTeamMemberRepository(t), users: mocks.NewMockUserRepository(t),
		events: &auditEvents{}, sent: &sentNotifications{},
	}
	f.members.EXPECT().GetByTeamAndUser(mock.Anything, testAuthzTeamID, testAuthzUserID).
		Return(&models.TeamMember{Role: role, OrganizationStatus: models.OrganizationStatusActive}, nil).Maybe()
	teams := mocks.NewMockTeamRepository(t)
	teams.EXPECT().GetByID(mock.Anything, testAuthzTeamID).
		Return(&models.Team{
			ID: testAuthzTeamID, OrganizationID: "org-acme", Name: "Acme", IsPersonal: personal,
		}, nil).Maybe()
	logger, _ := logtest.New()
	f.service = NewTeamService(nil, teams, f.members, f.users,
		NewAuthorizationService(NewTeamAccessResolver(f.members), logger), logger,
		WithTeamAuditRecorder(f.events), WithTeamNotifications(f.sent, "https://vibexp.example.com/"))
	return f
}

// stores makes the repository accept the members, who all have a user.
func (f *addMembersFixture) stores() {
	f.members.EXPECT().CreateAll(mock.Anything, mock.Anything).
		RunAndReturn(func(_ context.Context, members []*models.TeamMember) error {
			for _, m := range members {
				m.ID = "membership-" + m.UserID
			}
			return nil
		}).Once()
	f.users.EXPECT().GetByID(mock.Anything, mock.Anything).
		RunAndReturn(func(_ context.Context, id string) (*models.User, error) {
			return &models.User{ID: id, Email: id + "@example.com", Name: "Name of " + id}, nil
		}).Maybe()
}

func (f *addMembersFixture) add(ids ...string) ([]models.TeamMemberDetail, error) {
	return f.service.AddTeamMembers(
		context.Background(), testAuthzUserID, testAuthzTeamID, ids, models.TeamMemberRoleMember)
}

func TestAddTeamMembers_AddsRecordsAndNotifies(t *testing.T) {
	for _, role := range []models.TeamMemberRole{models.TeamMemberRoleOwner, models.TeamMemberRoleAdmin} {
		t.Run(string(role), func(t *testing.T) {
			f := newAddMembersFixture(t, role, false)
			f.stores()

			added, err := f.add("ann", "bob", "ann")
			require.NoError(t, err)

			require.Len(t, added, 2, "a repeated ID counts once")
			assert.Equal(t, "ann", added[0].UserID)
			assert.Equal(t, "ann@example.com", added[0].Email)
			assert.Equal(t, "Name of ann", added[0].Name)
			assert.Equal(t, "member", added[0].Role)
			_, err = time.Parse(time.RFC3339, added[0].JoinedAt)
			require.NoError(t, err)

			require.Len(t, f.events.got, 2)
			for i, id := range []string{"ann", "bob"} {
				event := f.events.got[i]
				assert.Equal(t, models.AuditOpTeamMemberAdded, event.Operation)
				assert.Equal(t, id, event.ResourceID)
				assert.Equal(t, "member", event.Metadata["role"])

				sent := f.sent.requests[i]
				assert.Equal(t, id, sent.RecipientUserID)
				assert.Equal(t, "You were added to the team Acme", sent.Title)
				assert.Equal(t,
					"https://vibexp.example.com/teams/"+testAuthzTeamID+"?organization=org-acme",
					sent.ActionURL)
				assert.Equal(t, "team.membership.created:membership-"+id, sent.DedupeKey)
			}
			assert.Len(t, f.sent.requests, 2)
		})
	}
}

func TestAddTeamMembers_IsNotEmailedByDefault(t *testing.T) {
	assert.Equal(t, models.NotificationTypePreference{InApp: true, Email: "none"},
		models.DefaultNotificationPreferences().Types[models.NotificationTypeTeamMembershipCreated])
}

// TestAddTeamMembers_FinishesAfterTheRequestIsGone covers a client that
// disconnects once the members are stored.
func TestAddTeamMembers_FinishesAfterTheRequestIsGone(t *testing.T) {
	f := newAddMembersFixture(t, models.TeamMemberRoleAdmin, false)
	ctx, disconnect := context.WithCancel(context.Background())
	f.members.EXPECT().CreateAll(mock.Anything, mock.Anything).
		RunAndReturn(func(context.Context, []*models.TeamMember) error { disconnect(); return nil }).Once()
	f.users.EXPECT().GetByID(mock.Anything, "ann").
		RunAndReturn(func(ctx context.Context, id string) (*models.User, error) {
			return &models.User{ID: id, Email: "ann@example.com"}, ctx.Err()
		}).Once()

	added, err := f.service.AddTeamMembers(
		ctx, testAuthzUserID, testAuthzTeamID, []string{"ann"}, models.TeamMemberRoleMember)
	require.NoError(t, err)
	assert.Equal(t, "ann@example.com", added[0].Email)
	require.Len(t, f.sent.requests, 1)
	assert.NoError(t, f.sent.ctxErr)
}

func TestAddTeamMembers_SucceedsWhenTheExtrasFail(t *testing.T) {
	f := newAddMembersFixture(t, models.TeamMemberRoleAdmin, false)
	f.sent.err = stderrors.New("notifications are down")
	f.members.EXPECT().CreateAll(mock.Anything, mock.Anything).Return(nil).Once()
	f.users.EXPECT().GetByID(mock.Anything, "ann").Return(nil, stderrors.New("users are down")).Once()

	added, err := f.add("ann")
	require.NoError(t, err)
	require.Len(t, added, 1)
	assert.Equal(t, "ann", added[0].UserID)
	assert.Len(t, f.events.got, 1)
}

func TestAddTeamMembers_Refusals(t *testing.T) {
	tooMany := make([]string, MaxTeamMembersPerAdd+1)
	for name, tc := range map[string]struct {
		caller   models.TeamMemberRole
		personal bool
		role     models.TeamMemberRole
		ids      []string
		want     error
	}{
		"plain member":  {caller: "member", role: "member", ids: []string{"ann"}, want: ErrPermissionDenied},
		"owner role":    {caller: "owner", role: "owner", ids: []string{"ann"}, want: ErrInvalidMemberRole},
		"manager role":  {caller: "owner", role: authz.RoleManager, ids: []string{"ann"}, want: ErrInvalidMemberRole},
		"nobody":        {caller: "owner", role: "member", want: ErrInvalidTeamMemberCount},
		"too many":      {caller: "owner", role: "member", ids: tooMany, want: ErrInvalidTeamMemberCount},
		"private space": {caller: "owner", personal: true, role: "member", ids: []string{"ann"}},
	} {
		t.Run(name, func(t *testing.T) {
			f := newAddMembersFixture(t, tc.caller, tc.personal)
			_, err := f.service.AddTeamMembers(context.Background(), testAuthzUserID, testAuthzTeamID, tc.ids, tc.role)
			if tc.personal {
				var personal *PersonalWorkspaceError
				require.ErrorAs(t, err, &personal)
			} else {
				require.ErrorIs(t, err, tc.want)
			}
			assert.Empty(t, f.sent.requests)
		})
	}
}

func TestAddTeamMembers_NobodyIsAdded(t *testing.T) {
	for _, repoErr := range []error{
		repositories.ErrOrganizationMemberNotFound, repositories.ErrTeamMemberExists, stderrors.New("database is down"),
	} {
		t.Run(repoErr.Error(), func(t *testing.T) {
			f := newAddMembersFixture(t, models.TeamMemberRoleAdmin, false)
			f.members.EXPECT().CreateAll(mock.Anything, mock.Anything).Return(repoErr).Once()

			_, err := f.add("ann")
			require.ErrorIs(t, err, repoErr)
			assert.Empty(t, f.events.got)
			assert.Empty(t, f.sent.requests)
		})
	}
}
