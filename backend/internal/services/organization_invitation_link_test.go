package services

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/vibexp/vibexp/internal/contextkeys"
	"github.com/vibexp/vibexp/internal/models"
	"github.com/vibexp/vibexp/internal/repositories"
	"github.com/vibexp/vibexp/internal/repositories/mocks"
)

// The invitee in these tests is the account every GetByID of newOrgInvites
// returns: ada@example.com.
func (f *orgInvites) link(email string, teams ...models.OrganizationTeamAssignment) *models.OrganizationInvitation {
	inv := &models.OrganizationInvitation{
		ID: "inv", OrganizationID: "org", InviterID: "admin", InviteeEmail: email, Role: roleAdmin,
		TeamAssignments: teams, Token: "tok", Status: models.InvitationStatusPending, ExpiresAt: time.Now().Add(time.Hour),
	}
	f.repo.EXPECT().GetUsableByToken(mock.Anything, "tok").Return(inv, nil).Maybe()
	return inv
}

func TestOrganizationInvitationLink_ViewAndList(t *testing.T) {
	ctx := context.Background()
	f := newOrgInvites(t, nil)
	inv := f.link("ada@example.com",
		models.OrganizationTeamAssignment{TeamID: "unknown"}, models.OrganizationTeamAssignment{TeamID: "shared"})

	got, err := f.svc.View(ctx, "tok")
	require.NoError(t, err)
	assert.Equal(t, inv, got.Invitation)
	assert.Equal(t, "Acme", got.OrganizationName)
	assert.Equal(t, []models.OrganizationInvitationTeam{{ID: "shared", Name: "Platform"}}, got.Teams, "a deleted team is left out")
	assert.Equal(t, "Ada", got.InvitedBy.Name)

	f.repo.EXPECT().ListUsableByEmail(mock.Anything, "ada@example.com").
		Return([]models.OrganizationInvitation{*inv}, nil).Once()
	verified := time.Now()
	list, err := f.svc.ListForInvitee(ctx, &models.User{Email: "ada@example.com", EmailVerifiedAt: &verified})
	require.NoError(t, err)
	require.Len(t, list, 1)
	assert.Equal(t, "Acme", list[0].OrganizationName)

	for organizationID, want := range map[string]int{"org": 1, "other": 0, "": 0} {
		f.repo.EXPECT().ListUsableByEmail(mock.Anything, "ada@example.com").
			Return([]models.OrganizationInvitation{*inv}, nil).Once()
		bound := contextkeys.WithCredentialOrganization(ctx, organizationID)
		list, err = f.svc.ListForInvitee(bound, &models.User{Email: "ada@example.com", EmailVerifiedAt: &verified})
		require.NoError(t, err)
		assert.Len(t, list, want, "with a credential for %q", organizationID)
	}

	// Anyone with a team invitation link for the address may hold such an account.
	list, err = f.svc.ListForInvitee(ctx, &models.User{Email: "ada@example.com"})
	require.NoError(t, err)
	assert.Empty(t, list, "an unverified account does not learn the token")
}

func TestOrganizationInvitationLink_UnusableAndForeign(t *testing.T) {
	ctx := context.Background()
	boom := errors.New("db down")
	use := map[string]func(*orgInvites, string) error{
		"accept": func(f *orgInvites, token string) error { _, err := f.svc.Accept(ctx, "ada", token); return err },
		"reject": func(f *orgInvites, token string) error { return f.svc.Reject(ctx, "ada", token) },
	}
	for name, call := range use {
		t.Run(name, func(t *testing.T) {
			f := newOrgInvites(t, nil)
			f.link("someone.else@example.com")
			f.repo.EXPECT().GetUsableByToken(mock.Anything, "gone").
				Return(nil, repositories.ErrOrganizationInvitationNotFound)
			f.repo.EXPECT().GetUsableByToken(mock.Anything, "boom").Return(nil, boom)

			require.ErrorIs(t, call(f, "tok"), ErrInvitationForOtherEmail)
			require.ErrorIs(t, call(f, "gone"), ErrInvitationUnusable)
			require.ErrorIs(t, call(f, "boom"), boom)
			for _, unstorable := range []string{"", "a\x00b", "\xff"} {
				require.ErrorIs(t, call(f, unstorable), ErrInvitationUnusable)
			}
			assert.Empty(t, f.audit.got)
		})
	}
}

func TestOrganizationInvitationLink_Accept(t *testing.T) {
	ctx := context.Background()

	t.Run("joins, lands on the first team and audits the role that was raised", func(t *testing.T) {
		f := newOrgInvites(t, nil)
		inv := f.link("ada@example.com")
		teams := []models.OrganizationInvitationTeam{{ID: "t1", Name: "One"}, {ID: "t2", Name: "Two"}}
		f.repo.EXPECT().Accept(mock.Anything, inv, "ada", privateWorkspaceDraft()).Return(&models.OrganizationInvitationAcceptance{
			Teams: teams, RoleChange: &models.OrganizationRoleChange{
				OrganizationID: "org", UserID: "ada", OldRole: roleMember, NewRole: roleAdmin,
			},
		}, nil).Once()

		got, err := f.svc.Accept(ctx, "ada", "tok")

		require.NoError(t, err)
		assert.Equal(t, &OrganizationInvitationJoin{
			OrganizationID: "org", OrganizationName: "Acme", Teams: teams, LandingTeam: teams[0],
		}, got)
		require.Len(t, f.audit.got, 2)
		accepted, raised := f.audit.got[0], f.audit.got[1]
		assert.Equal(t, models.AuditOpOrganizationInviteAccepted, accepted.Operation)
		assert.Equal(t, "ada", *accepted.Actor.UserID)
		assert.NotContains(t, accepted.Metadata, "token")
		assert.Equal(t, models.AuditOpOrganizationMemberRoleChanged, raised.Operation)
		assert.Equal(t, "invitation_accepted", raised.Metadata["trigger"])
	})

	t.Run("someone invited back lands on the private workspace they were given", func(t *testing.T) {
		f := newOrgInvites(t, nil)
		inv := f.link("ada@example.com")
		workspace := models.OrganizationInvitationTeam{ID: "ws", Name: "Private Workspace"}
		f.repo.EXPECT().Accept(mock.Anything, inv, "ada", models.Team{
			Name: "Private Workspace", Slug: models.PersonalTeamSlug,
			Description: "Your personal workspace for individual projects and resources",
		}).Return(&models.OrganizationInvitationAcceptance{Workspace: &workspace, WorkspaceCreated: true}, nil).Once()

		got, err := f.svc.Accept(ctx, "ada", "tok")

		require.NoError(t, err)
		assert.Equal(t, workspace, got.LandingTeam)
		require.Len(t, f.audit.got, 1)
		assert.Equal(t, "ws", f.audit.got[0].Metadata["workspace_id"])
		assert.Equal(t, true, f.audit.got[0].Metadata["workspace_created"])
	})

	t.Run("a link used at the same moment is unusable", func(t *testing.T) {
		f := newOrgInvites(t, nil)
		inv := f.link("ada@example.com")
		f.repo.EXPECT().Accept(mock.Anything, inv, "ada", privateWorkspaceDraft()).Return(nil, repositories.ErrOrganizationInvitationNotPending)
		_, err := f.svc.Accept(ctx, "ada", "tok")
		require.ErrorIs(t, err, ErrInvitationUnusable)
		assert.Empty(t, f.audit.got)
	})
}

func TestLandingTeam_WithoutAssignedTeams(t *testing.T) {
	f := newOrgInvites(t, nil)
	teams, organizations := mocks.NewMockTeamRepository(t), mocks.NewMockOrganizationRepository(t)
	teams.EXPECT().GetByID(mock.Anything, "home").Return(&models.Team{ID: "home", Name: "Private Workspace"}, nil)
	teams.EXPECT().GetByID(mock.Anything, "broken").Return(nil, errors.New("db down"))
	home, broken := "home", "broken"
	f.svc.deps.Teams, f.svc.deps.Organizations = teams, organizations
	land := func(defaultTeam *string, err error) models.OrganizationInvitationTeam {
		organizations.EXPECT().GetMember(mock.Anything, "org", "ada").
			Return(&models.OrganizationMember{DefaultTeamID: defaultTeam}, err).Once()
		return f.svc.landingTeam(context.Background(), &models.OrganizationInvitationAcceptance{}, "org", "ada")
	}
	assert.Equal(t, models.OrganizationInvitationTeam{ID: "home", Name: "Private Workspace"}, land(&home, nil))
	assert.Empty(t, land(&broken, nil))
	assert.Empty(t, land(&home, errors.New("db down")))

	workspaces := &MockTeamService{}
	workspaces.On("EnsurePrivateWorkspace", mock.Anything, "org", "ada").
		Return(&models.Team{ID: "new", Name: "Private Workspace"}, nil).Once()
	f.svc.deps.Workspaces = workspaces
	assert.Equal(t, models.OrganizationInvitationTeam{ID: "new", Name: "Private Workspace"}, land(nil, nil),
		"a new account the worker has not reached yet")
}

func TestLandingTeam_Order(t *testing.T) {
	f := newOrgInvites(t, nil)
	// No lookups expected: the default team is the last resort.
	f.svc.deps.Organizations = mocks.NewMockOrganizationRepository(t)
	assigned := models.OrganizationInvitationTeam{ID: "t1", Name: "One"}
	workspace := models.OrganizationInvitationTeam{ID: "ws", Name: "Private Workspace"}
	land := func(acceptance *models.OrganizationInvitationAcceptance) models.OrganizationInvitationTeam {
		return f.svc.landingTeam(context.Background(), acceptance, "org", "ada")
	}
	assert.Equal(t, assigned, land(&models.OrganizationInvitationAcceptance{
		Teams: []models.OrganizationInvitationTeam{assigned}, Workspace: &workspace,
	}), "an assigned team comes first")
	assert.Equal(t, workspace, land(&models.OrganizationInvitationAcceptance{Workspace: &workspace}),
		"then the workspace the acceptance gave them")
}

func TestOrganizationInvitationLink_Reject(t *testing.T) {
	ctx := context.Background()
	f := newOrgInvites(t, nil)
	f.link("ada@example.com")
	f.repo.EXPECT().Reject(mock.Anything, "inv").Return(nil).Once()
	require.NoError(t, f.svc.Reject(ctx, "ada", "tok"))
	require.Len(t, f.audit.got, 1)
	assert.Equal(t, models.AuditOpOrganizationInviteRejected, f.audit.got[0].Operation)

	f.repo.EXPECT().Reject(mock.Anything, "inv").Return(repositories.ErrOrganizationInvitationNotPending).Once()
	require.ErrorIs(t, f.svc.Reject(ctx, "ada", "tok"), ErrInvitationUnusable)
	assert.Len(t, f.audit.got, 1)
}
