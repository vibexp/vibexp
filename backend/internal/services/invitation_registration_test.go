package services

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/vibexp/vibexp/internal/auth/password"
	"github.com/vibexp/vibexp/internal/logging/logtest"
	"github.com/vibexp/vibexp/internal/models"
	"github.com/vibexp/vibexp/internal/repositories"
	repo_mocks "github.com/vibexp/vibexp/internal/repositories/mocks"
	"github.com/vibexp/vibexp/pkg/events"
)

const (
	invRegToken   = "tok-invitation"
	invRegEmail   = "new.person@example.com"
	invRegTeamID  = "team-1"
	invRegInvID   = "inv-1"
	invRegInviter = "user-inviter"
	invRegPhrase  = "a long invited passphrase"
	// invRegRootEmail is the fixture's root instance admin (auth.instance_admins).
	invRegRootEmail = "root.admin@example.com"
)

// invRegAllowlist admits everything but the addresses in denied.
type invRegAllowlist struct {
	AccessAllowlistResolver
	denied map[string]bool
	err    error
}

func (a invRegAllowlist) IsEmailAllowed(_ context.Context, email string) (allowed, active bool, err error) {
	return !a.denied[email], len(a.denied) > 0, a.err
}

// invRegHasher applies the real password policy and returns a marker hash.
type invRegHasher struct {
	hashed int
	err    error
}

const invRegHash = "hash-of-the-passphrase"

func (h *invRegHasher) HashNewPassword(_ context.Context, plaintext, email string) (string, error) {
	if err := password.Validate(plaintext, email); err != nil {
		return "", err
	}
	if h.err != nil {
		return "", h.err
	}
	h.hashed++
	return invRegHash, nil
}

// invRegEvents records published events.
type invRegEvents struct {
	published []events.Event
	err       error
}

func (e *invRegEvents) Publish(_ context.Context, event events.Event) error {
	if e.err != nil {
		return e.err
	}
	e.published = append(e.published, event)
	return nil
}

type invRegFixture struct {
	svc *InvitationRegistrationService
	// orgInvites finds nothing unless organizationInvite was called.
	orgInvites  *repo_mocks.MockOrganizationInvitationRepository
	orgInvite   *models.OrganizationInvitation
	audit       *auditEvents
	invitations *repo_mocks.MockTeamInvitationRepository
	teams       *repo_mocks.MockTeamRepository
	users       *repo_mocks.MockUserRepository
	hasher      *invRegHasher
	events      *invRegEvents
	allowlist   *invRegAllowlist
	now         time.Time
}

func newInvRegFixture(t *testing.T, policy AuthPolicyResolver) *invRegFixture {
	t.Helper()
	logger, _ := logtest.New()
	f := &invRegFixture{
		orgInvites:  repo_mocks.NewMockOrganizationInvitationRepository(t),
		audit:       &auditEvents{},
		invitations: repo_mocks.NewMockTeamInvitationRepository(t),
		teams:       repo_mocks.NewMockTeamRepository(t),
		users:       repo_mocks.NewMockUserRepository(t),
		hasher:      &invRegHasher{},
		events:      &invRegEvents{},
		allowlist:   &invRegAllowlist{denied: map[string]bool{}},
		now:         time.Date(2026, 10, 14, 10, 0, 0, 0, time.UTC),
	}
	f.orgInvites.EXPECT().GetUsableByToken(mock.Anything, mock.Anything).RunAndReturn(
		func(context.Context, string) (*models.OrganizationInvitation, error) {
			if f.orgInvite == nil {
				return nil, repositories.ErrOrganizationInvitationNotFound
			}
			return f.orgInvite, nil
		}).Maybe()
	organizations := repo_mocks.NewMockOrganizationRepository(t)
	organizations.EXPECT().GetByID(mock.Anything, "org").Return(&models.Organization{ID: "org", Name: "Acme Inc"}, nil).Maybe()
	f.svc = NewInvitationRegistrationService(InvitationRegistrationDeps{
		OrganizationInvitations: f.orgInvites, Organizations: organizations, Audit: f.audit,
		Invitations: f.invitations, Teams: f.teams, Users: f.users, Passwords: f.hasher,
		Policy: policy, Allowlist: f.allowlist, Events: f.events, Logger: logger,
		IsRootAdmin: func(email string) bool { return email == invRegRootEmail },
	})
	f.svc.now = func() time.Time { return f.now }
	return f
}

// invitation is a pending invitation that expires tomorrow, changed by mutate.
func (f *invRegFixture) invitation(mutate func(*models.TeamInvitation)) *models.TeamInvitation {
	inv := &models.TeamInvitation{
		ID: invRegInvID, TeamID: invRegTeamID, InviterID: invRegInviter, InviteeEmail: invRegEmail,
		Role: models.TeamMemberRoleAdmin, Token: invRegToken, Status: models.InvitationStatusPending,
		ExpiresAt: f.now.Add(24 * time.Hour),
	}
	if mutate != nil {
		mutate(inv)
	}
	return inv
}

func (f *invRegFixture) pending() {
	f.invitations.On("GetByToken", mock.Anything, invRegToken).Return(f.invitation(nil), nil)
}

func (f *invRegFixture) noAccount() {
	f.users.On("GetByEmail", mock.Anything, invRegEmail).Return(nil, repositories.ErrUserNotFound)
}

// unusableInvitations are the states one uniform error covers.
func unusableInvitations() map[string]func(*models.TeamInvitation) {
	return map[string]func(*models.TeamInvitation){
		"accepted": func(i *models.TeamInvitation) { i.Status = models.InvitationStatusAccepted },
		"rejected": func(i *models.TeamInvitation) { i.Status = models.InvitationStatusRejected },
		"revoked":  func(i *models.TeamInvitation) { i.Status = models.InvitationStatusRevoked },
		"expired":  func(i *models.TeamInvitation) { i.ExpiresAt = i.ExpiresAt.Add(-48 * time.Hour) },
		"expiring this instant": func(i *models.TeamInvitation) {
			i.ExpiresAt = time.Date(2026, 10, 14, 10, 0, 0, 0, time.UTC)
		},
	}
}

func TestInvitationRegistration_Preview(t *testing.T) {
	ctx := context.Background()

	t.Run("a pending invitation for an email with no account", func(t *testing.T) {
		f := newInvRegFixture(t, passwordLoginOn)
		f.pending()
		f.noAccount()
		f.teams.On("GetByID", mock.Anything, invRegTeamID).Return(&models.Team{ID: invRegTeamID, Name: "Acme"}, nil)
		f.users.On("GetByID", mock.Anything, invRegInviter).
			Return(&models.User{ID: invRegInviter, Name: "Ada Lovelace", Email: "ada@example.com"}, nil)

		preview, err := f.svc.Preview(ctx, invRegToken)

		require.NoError(t, err)
		assert.Equal(t, &InvitationPreview{
			TeamName: "Acme", TeamNames: []string{"Acme"}, InviterName: "Ada Lovelace", Email: invRegEmail, Role: "admin",
			ExpiresAt: f.now.Add(24 * time.Hour), PasswordRegistration: true,
		}, preview)
	})

	t.Run("an existing account, or password login off, cannot register", func(t *testing.T) {
		for name, tc := range map[string]struct {
			policy AuthPolicyResolver
			exists bool
		}{
			"account exists":     {passwordLoginOn, true},
			"password login off": {passwordLoginOff, false},
		} {
			f := newInvRegFixture(t, tc.policy)
			f.pending()
			if tc.exists {
				f.users.On("GetByEmail", mock.Anything, invRegEmail).Return(&models.User{ID: "u-existing"}, nil)
			} else {
				f.noAccount()
			}
			f.teams.On("GetByID", mock.Anything, invRegTeamID).Return(&models.Team{Name: "Acme"}, nil)
			// A deleted inviter does not make the invitation unreadable.
			f.users.On("GetByID", mock.Anything, invRegInviter).Return(nil, repositories.ErrUserNotFound)

			preview, err := f.svc.Preview(ctx, invRegToken)

			require.NoError(t, err, name)
			assert.Equal(t, tc.exists, preview.AccountExists, name)
			assert.False(t, preview.PasswordRegistration, name)
			assert.Empty(t, preview.InviterName, name)
		}
	})

	t.Run("every unusable link is the same error", func(t *testing.T) {
		for name, mutate := range unusableInvitations() {
			f := newInvRegFixture(t, passwordLoginOn)
			f.invitations.On("GetByToken", mock.Anything, invRegToken).Return(f.invitation(mutate), nil)

			_, err := f.svc.Preview(ctx, invRegToken)

			require.ErrorIs(t, err, ErrInvitationUnusable, name)
		}
		f := newInvRegFixture(t, passwordLoginOn)
		f.invitations.On("GetByToken", mock.Anything, "nope").Return(nil, repositories.ErrTeamInvitationNotFound)
		_, err := f.svc.Preview(ctx, "nope")
		require.ErrorIs(t, err, ErrInvitationUnusable, "unknown")
		_, err = f.svc.Preview(ctx, "")
		require.ErrorIs(t, err, ErrInvitationUnusable, "empty")
	})

	t.Run("a storage failure is not reported as an unusable link", func(t *testing.T) {
		f := newInvRegFixture(t, passwordLoginOn)
		f.invitations.On("GetByToken", mock.Anything, invRegToken).Return(nil, errors.New("pq: down"))

		_, err := f.svc.Preview(ctx, invRegToken)

		require.Error(t, err)
		require.NotErrorIs(t, err, ErrInvitationUnusable)
	})
}

func TestInvitationRegistration_Register(t *testing.T) {
	ctx := context.Background()

	// arrange expects the account to be created WITH its credential in one
	// call (given id "user-new") and returns the fixture. stored is what the
	// re-read of the account returns; nil means the row as created.
	arrange := func(t *testing.T, stored *models.User) *invRegFixture {
		t.Helper()
		f := newInvRegFixture(t, passwordLoginOn)
		f.pending()
		f.noAccount()
		var created models.User
		f.users.On("CreateWithCredential", mock.Anything, mock.MatchedBy(func(u *models.User) bool {
			return u.Email == invRegEmail && u.EmailVerifiedAt == nil
		}), invRegHash).Run(func(args mock.Arguments) {
			u := args.Get(1).(*models.User)
			u.ID = "user-new"
			created = *u
		}).Return(nil).Once()
		f.users.On("GetByID", mock.Anything, "user-new").
			Return(func(context.Context, string) (*models.User, error) {
				if stored != nil {
					return stored, nil
				}
				row := created
				row.Version = 1
				return &row, nil
			}).Maybe()
		return f
	}

	t.Run("creates the account with its password, provisions it and joins the team", func(t *testing.T) {
		f := arrange(t, nil)
		f.invitations.On("Accept", mock.Anything, invRegInvID, mock.MatchedBy(func(m *models.TeamMember) bool {
			return m.TeamID == invRegTeamID && m.UserID == "user-new" && m.Role == models.TeamMemberRoleAdmin
		})).Return(nil).Once()

		result, err := f.svc.Register(ctx, invRegToken, invRegPhrase, "  Grace Hopper ")

		require.NoError(t, err)
		assert.Equal(t, "user-new", result.User.ID)
		assert.Equal(t, "Grace Hopper", result.User.Name)
		assert.EqualValues(t, 1, result.User.Version, "the stored row, not the struct that was inserted")
		assert.Nil(t, result.User.EmailVerifiedAt, "holding the link does not prove the mailbox")
		assert.Equal(t, invRegTeamID, result.TeamID)
		assert.True(t, result.InvitationAccepted)
		require.Len(t, f.events.published, 1, "user.created provisions the workspace")
		assert.Equal(t, 1, f.hasher.hashed)
		// The account and its password are one write: never Create plus a
		// separate password store.
		f.users.AssertNotCalled(t, "Create", mock.Anything, mock.Anything)
	})

	t.Run("with no name, the part of the email before the @ is used", func(t *testing.T) {
		f := arrange(t, nil)
		f.invitations.On("Accept", mock.Anything, invRegInvID, mock.Anything).Return(nil).Once()

		result, err := f.svc.Register(ctx, invRegToken, invRegPhrase, "   ")

		require.NoError(t, err)
		assert.Equal(t, "new.person", result.User.Name)
	})

	t.Run("a failure to join the team leaves a complete account and says so", func(t *testing.T) {
		for name, acceptErr := range map[string]error{
			"revoked at that moment": repositories.ErrTeamInvitationNotPending,
			"storage failure":        errors.New("pq: down"),
		} {
			f := arrange(t, nil)
			f.invitations.On("Accept", mock.Anything, invRegInvID, mock.Anything).Return(acceptErr).Once()

			result, err := f.svc.Register(ctx, invRegToken, invRegPhrase, "")

			require.NoError(t, err, name)
			assert.False(t, result.InvitationAccepted, name)
			assert.Equal(t, "user-new", result.User.ID, name)
			f.users.AssertNotCalled(t, "DeleteByID", mock.Anything, mock.Anything)
		}
	})

	// The address's owner signed in through a provider while the registration
	// ran. That sign-in claimed the account (and removed the password that was
	// written with it), so the registrant gets no session for it.
	t.Run("an account claimed by a verified sign-in meanwhile is not handed to the registrant", func(t *testing.T) {
		verified := time.Date(2026, 10, 14, 10, 0, 1, 0, time.UTC)
		claimed := &models.User{ID: "user-new", Email: invRegEmail, EmailVerifiedAt: &verified, SessionEpoch: 1}
		f := arrange(t, claimed)
		f.invitations.On("Accept", mock.Anything, invRegInvID, mock.Anything).Return(nil).Once()

		result, err := f.svc.Register(ctx, invRegToken, invRegPhrase, "")

		require.ErrorIs(t, err, ErrInvitationAccountExists)
		assert.Nil(t, result)
		f.users.AssertNotCalled(t, "DeleteByID", mock.Anything, mock.Anything)
	})

	// The claim's writes are separate: password removed, epoch bumped, THEN the
	// email marked verified. A read between the last two sees an unverified
	// row whose epoch moved; a session minted from it would be valid on the
	// owner's account.
	t.Run("an account in the middle of being claimed is not handed over either", func(t *testing.T) {
		midClaim := &models.User{ID: "user-new", Email: invRegEmail, SessionEpoch: 1}
		f := arrange(t, midClaim)
		f.invitations.On("Accept", mock.Anything, invRegInvID, mock.Anything).Return(nil).Once()

		result, err := f.svc.Register(ctx, invRegToken, invRegPhrase, "")

		require.ErrorIs(t, err, ErrInvitationAccountExists)
		assert.Nil(t, result)
	})

	t.Run("a failed provisioning removes the account again", func(t *testing.T) {
		f := arrange(t, nil)
		f.events.err = errors.New("bus down")
		f.users.On("DeleteByID", mock.Anything, "user-new").Return(nil).Once()

		_, err := f.svc.Register(ctx, invRegToken, invRegPhrase, "")

		require.Error(t, err)
		f.invitations.AssertNotCalled(t, "Accept", mock.Anything, mock.Anything, mock.Anything)
	})

	t.Run("the removal runs even when the request is already cancelled", func(t *testing.T) {
		f := arrange(t, nil)
		f.events.err = errors.New("bus down")
		cancelled, cancel := context.WithCancel(ctx)
		f.users.On("DeleteByID", mock.MatchedBy(func(c context.Context) bool { return c.Err() == nil }), "user-new").
			Return(nil).Once()
		cancel()

		_, err := f.svc.Register(cancelled, invRegToken, invRegPhrase, "")

		require.Error(t, err)
	})

	t.Run("a failure to hash writes nothing", func(t *testing.T) {
		f := newInvRegFixture(t, passwordLoginOn) // strict mocks: no create is expected
		f.pending()
		f.noAccount()
		f.hasher.err = errors.New("hashing abandoned")

		_, err := f.svc.Register(ctx, invRegToken, invRegPhrase, "")

		require.Error(t, err)
		assert.Empty(t, f.events.published)
	})
}

func TestInvitationRegistration_RefusalsWriteNothing(t *testing.T) {
	ctx := context.Background()
	// Every fixture uses strict mocks: Create, Accept and DeleteByID are never
	// expected, so any write fails the test.

	t.Run("an unusable link", func(t *testing.T) {
		for name, mutate := range unusableInvitations() {
			f := newInvRegFixture(t, passwordLoginOn)
			f.invitations.On("GetByToken", mock.Anything, invRegToken).Return(f.invitation(mutate), nil)

			_, err := f.svc.Register(ctx, invRegToken, invRegPhrase, "")

			require.ErrorIs(t, err, ErrInvitationUnusable, name)
		}
	})

	t.Run("an account already has the email", func(t *testing.T) {
		f := newInvRegFixture(t, passwordLoginOn)
		f.pending()
		f.users.On("GetByEmail", mock.Anything, invRegEmail).Return(&models.User{ID: "u-existing"}, nil)

		_, err := f.svc.Register(ctx, invRegToken, invRegPhrase, "")

		require.ErrorIs(t, err, ErrInvitationAccountExists)
	})

	t.Run("the allowlist no longer admits the email, or cannot be read", func(t *testing.T) {
		denied := newInvRegFixture(t, passwordLoginOn)
		denied.pending()
		denied.noAccount()
		denied.allowlist.denied[invRegEmail] = true
		_, err := denied.svc.Register(ctx, invRegToken, invRegPhrase, "")
		require.ErrorIs(t, err, ErrInvitationEmailNotAllowed)

		unreadable := newInvRegFixture(t, passwordLoginOn)
		unreadable.pending()
		unreadable.noAccount()
		unreadable.allowlist.err = errors.New("pq: down")
		_, err = unreadable.svc.Register(ctx, invRegToken, invRegPhrase, "")
		require.Error(t, err)
		require.NotErrorIs(t, err, ErrInvitationEmailNotAllowed, "a failure is not a verdict")
	})

	t.Run("a password that breaks the policy", func(t *testing.T) {
		for name, plaintext := range map[string]string{"too short": "short", "the email itself": invRegEmail} {
			f := newInvRegFixture(t, passwordLoginOn)
			f.pending()
			f.noAccount()

			_, err := f.svc.Register(ctx, invRegToken, plaintext, "")

			var policyErr *password.PolicyError
			require.ErrorAs(t, err, &policyErr, name)
		}
	})

	t.Run("a simultaneous registration won the email", func(t *testing.T) {
		f := newInvRegFixture(t, passwordLoginOn)
		f.pending()
		f.noAccount()
		f.users.On("CreateWithCredential", mock.Anything, mock.Anything, invRegHash).
			Return(repositories.ErrUserEmailTaken).Once()

		_, err := f.svc.Register(ctx, invRegToken, invRegPhrase, "")

		require.ErrorIs(t, err, ErrInvitationAccountExists)
		assert.Empty(t, f.events.published)
	})
}

// A root instance admin has instance-admin power by its address alone. Anyone
// who can invite to a team could invite such an address, copy the link and
// register it: the registration is refused, and the preview does not offer it.
func TestInvitationRegistration_RootAdminAddressesCannotRegister(t *testing.T) {
	ctx := context.Background()
	rootInvitation := func(f *invRegFixture) {
		f.invitations.On("GetByToken", mock.Anything, invRegToken).
			Return(f.invitation(func(i *models.TeamInvitation) { i.InviteeEmail = "Root.Admin@Example.com" }), nil)
		f.users.On("GetByEmail", mock.Anything, mock.Anything).Return(nil, repositories.ErrUserNotFound)
	}

	t.Run("register is refused and writes nothing", func(t *testing.T) {
		f := newInvRegFixture(t, passwordLoginOn) // strict mocks: no create is expected
		rootInvitation(f)

		_, err := f.svc.Register(ctx, invRegToken, invRegPhrase, "")

		require.ErrorIs(t, err, ErrInvitationForRootAdmin)
		assert.Zero(t, f.hasher.hashed)
		assert.Empty(t, f.events.published)
	})

	t.Run("the preview does not offer password registration", func(t *testing.T) {
		f := newInvRegFixture(t, passwordLoginOn)
		rootInvitation(f)
		f.teams.On("GetByID", mock.Anything, invRegTeamID).Return(&models.Team{Name: "Acme"}, nil)
		f.users.On("GetByID", mock.Anything, invRegInviter).Return(nil, repositories.ErrUserNotFound)

		preview, err := f.svc.Preview(ctx, invRegToken)

		require.NoError(t, err)
		assert.False(t, preview.AccountExists)
		assert.False(t, preview.PasswordRegistration)
	})
}

// A token the database cannot even compare is an unknown token, never a fault
// an anonymous caller can provoke at will.
func TestInvitationRegistration_MalformedTokensAreUnusable(t *testing.T) {
	ctx := context.Background()
	for name, token := range map[string]string{
		"a NUL byte": "abc\x00def", "invalid UTF-8": "abc\xff\xfedef", "empty": "",
	} {
		f := newInvRegFixture(t, passwordLoginOn) // strict mocks: the repository is never asked

		_, err := f.svc.Preview(ctx, token)
		require.ErrorIs(t, err, ErrInvitationUnusable, name)
		_, err = f.svc.Register(ctx, token, invRegPhrase, "")
		require.ErrorIs(t, err, ErrInvitationUnusable, name)
	}
}

func TestInvitationRegistration_OrganizationInvitation(t *testing.T) {
	ctx := context.Background()
	setup := func(t *testing.T, teams ...string) *invRegFixture {
		f := newInvRegFixture(t, passwordLoginOn)
		f.orgInvite = &models.OrganizationInvitation{
			ID: "org-inv", OrganizationID: "org", InviterID: invRegInviter, InviteeEmail: invRegEmail,
			Role: models.OrganizationRoleAdmin, Token: invRegToken, ExpiresAt: f.now.Add(time.Hour),
		}
		for _, id := range teams {
			f.orgInvite.TeamAssignments = append(f.orgInvite.TeamAssignments,
				models.OrganizationTeamAssignment{TeamID: id, Role: models.TeamMemberRoleMember})
			f.teams.EXPECT().GetByID(mock.Anything, id).
				Return(&models.Team{ID: id, Name: "Team " + id, OrganizationID: "org"}, nil).Maybe()
		}
		f.noAccount()
		return f
	}

	t.Run("the preview names the organization and its teams", func(t *testing.T) {
		f := setup(t, "a", "b")
		f.users.EXPECT().GetByID(mock.Anything, invRegInviter).Return(&models.User{Name: "Ada"}, nil)
		got, err := f.svc.Preview(ctx, invRegToken)
		require.NoError(t, err)
		assert.Equal(t, "Acme Inc", got.OrganizationName)
		assert.Equal(t, []string{"Team a", "Team b"}, got.TeamNames)
		assert.Equal(t, "Team a", got.TeamName)
		assert.Equal(t, "admin", got.Role)
		assert.Equal(t, "Ada", got.InviterName)
	})

	t.Run("without teams, the organization stands in for the team name", func(t *testing.T) {
		f := setup(t)
		f.users.EXPECT().GetByID(mock.Anything, invRegInviter).Return(nil, repositories.ErrUserNotFound)
		got, err := f.svc.Preview(ctx, invRegToken)
		require.NoError(t, err)
		assert.Equal(t, "Acme Inc", got.TeamName)
		assert.Empty(t, got.TeamNames)
	})

	register := func(t *testing.T, f *invRegFixture, joined []models.OrganizationInvitationTeam, acceptErr error) *InvitationRegistration {
		t.Helper()
		workspace := "workspace"
		f.users.EXPECT().CreateWithCredential(mock.Anything, mock.Anything, mock.Anything).RunAndReturn(
			func(_ context.Context, user *models.User, _ string) error { user.ID = "new"; return nil })
		f.users.EXPECT().GetByID(mock.Anything, "new").Return(&models.User{ID: "new", DefaultTeamID: &workspace}, nil)
		var acceptance *models.OrganizationInvitationAcceptance
		if acceptErr == nil {
			acceptance = &models.OrganizationInvitationAcceptance{Teams: joined}
		}
		f.orgInvites.EXPECT().Accept(mock.Anything, f.orgInvite, "new", privateWorkspaceDraft()).Return(acceptance, acceptErr)
		got, err := f.svc.Register(ctx, invRegToken, "a long invited passphrase", "")
		require.NoError(t, err)
		assert.Equal(t, "org", got.OrganizationID)
		return got
	}

	t.Run("registering lands on the first joined team", func(t *testing.T) {
		f := setup(t, "a", "b")
		// Team a was deleted between opening the link and joining.
		got := register(t, f, []models.OrganizationInvitationTeam{{ID: "b"}}, nil)
		assert.Equal(t, "b", got.TeamID)
		assert.True(t, got.InvitationAccepted)
		require.Len(t, f.audit.got, 1)
		assert.Equal(t, models.AuditOpOrganizationInviteAccepted, f.audit.got[0].Operation)
		assert.Equal(t, "new", *f.audit.got[0].Actor.UserID)
	})

	t.Run("without teams it lands on the private workspace", func(t *testing.T) {
		got := register(t, setup(t), nil, nil)
		assert.Equal(t, "workspace", got.TeamID)
	})

	t.Run("an account stands when joining fails", func(t *testing.T) {
		f := setup(t, "a")
		got := register(t, f, nil, errors.New("db down"))
		assert.False(t, got.InvitationAccepted)
		assert.Equal(t, "workspace", got.TeamID)
		assert.Empty(t, f.audit.got)
	})
}
