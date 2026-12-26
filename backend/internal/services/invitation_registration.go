package services

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/vibexp/vibexp/internal/auth/password"
	"github.com/vibexp/vibexp/internal/models"
	"github.com/vibexp/vibexp/internal/repositories"
	"github.com/vibexp/vibexp/internal/services/audit"
	"github.com/vibexp/vibexp/pkg/events"
)

// Joining through an invitation link without an account (#1435, epic #1426).
//
// Password accounts are invite-only: nobody can sign up for one. The invitation
// link is therefore the only way a person with no account, on an instance with
// no identity provider they can use, gets in. Two things are public here, for
// whoever holds a link: a preview of what the invitation is, and registration
// with a password, which creates the account, joins the team and signs in.
//
// The link is a bearer link, and a team admin can copy it ("Copy invite link"),
// so completing it does NOT prove the mailbox: the account's email is left
// unverified. A later sign-in through a provider that verifies the address
// claims the account and removes this password (the account-claim rule).

var (
	// ErrInvitationUnusable is the ONE answer for a link that cannot be used:
	// unknown, expired, revoked, accepted or rejected. A caller must not be
	// able to tell which.
	ErrInvitationUnusable = errors.New("the invitation link is not valid")
	// ErrInvitationAccountExists is returned by Register when an account
	// already has the invited email: the person signs in and accepts instead.
	ErrInvitationAccountExists = errors.New("an account already exists for the invited email")
	// ErrInvitationEmailNotAllowed is returned by Register when an active
	// access allowlist does not admit the invited email.
	ErrInvitationEmailNotAllowed = errors.New("the invited email is not permitted by the access allowlist")
	// ErrInvitationForRootAdmin is returned by Register when the invited email
	// is a root instance admin (auth.instance_admins). Such an account has
	// instance-admin power by its address alone, so it is never created from a
	// link a team admin can copy: the operator creates it (setup page, recovery
	// CLI) or its owner signs in through a provider.
	ErrInvitationForRootAdmin = errors.New("the invited email is a root instance admin")
)

// InvitationNameMaxLength bounds the display name given at registration.
const InvitationNameMaxLength = 255

// InvitationPreview is what a link holder may see before signing in. It holds
// no identifier and no inviter email.
type InvitationPreview struct {
	// TeamName is the team joined first, or the organization's name when an
	// organization invitation assigns none.
	TeamName string
	// OrganizationName is set for an organization invitation, whose role is
	// then the one in the organization.
	OrganizationName string
	// TeamNames are the teams the person joins.
	TeamNames []string
	// InviterName is the inviter's display name; empty when the inviter no
	// longer exists or has none.
	InviterName string
	Email       string
	Role        string
	ExpiresAt   time.Time
	// AccountExists: an account already has the invited email.
	AccountExists bool
	// PasswordRegistration: this link can create an account with a password
	// right now (password login is on and no account has the email).
	PasswordRegistration bool
}

// InvitationRegistration is the outcome of Register.
type InvitationRegistration struct {
	User *models.User
	// TeamID is the team to take the person to: the invited one, or their
	// private workspace when an organization invitation assigns none.
	TeamID string
	// OrganizationID is set for an organization invitation.
	OrganizationID string
	// InvitationAccepted is false when the account was created but joining the
	// team failed. The invitation is then still pending and the person, now
	// signed in, accepts it by opening the link again.
	InvitationAccepted bool
}

// InvitationRegistrationServiceInterface is the public side of invitations.
type InvitationRegistrationServiceInterface interface {
	// Preview describes the invitation behind token. It returns
	// ErrInvitationUnusable for every unusable link.
	Preview(ctx context.Context, token string) (*InvitationPreview, error)
	// Register creates an account for the invited email with the given
	// password, joins the team and returns the user to sign in. name may be
	// empty. Refusals, each changing nothing: ErrInvitationUnusable,
	// ErrInvitationAccountExists, ErrInvitationEmailNotAllowed, a
	// *password.PolicyError. Whether password login is on is the caller's gate.
	Register(ctx context.Context, token, plaintext, name string) (*InvitationRegistration, error)
}

// InvitationPasswordHasher checks the new account's password against the
// policy and hashes it; PasswordAuthServiceInterface satisfies it. The hash is
// stored with the account row in one statement
// (UserRepository.CreateWithCredential).
type InvitationPasswordHasher interface {
	HashNewPassword(ctx context.Context, plaintext, email string) (string, error)
}

// PrivateWorkspaceCreator gives an account its private workspace, or returns
// the one it has; TeamServiceInterface satisfies it.
type PrivateWorkspaceCreator interface {
	CreateDefaultTeam(ctx context.Context, userID string) (*models.Team, error)
	EnsurePrivateWorkspace(ctx context.Context, organizationID, userID string) (*models.Team, error)
}

// InvitationRegistrationDeps are the collaborators of the service.
type InvitationRegistrationDeps struct {
	OrganizationInvitations repositories.OrganizationInvitationRepository
	Organizations           repositories.OrganizationRepository
	Teams                   repositories.TeamRepository
	Users                   repositories.UserRepository
	Passwords               InvitationPasswordHasher
	Policy                  AuthPolicyResolver
	Allowlist               AccessAllowlistResolver
	// IsRootAdmin reports whether an email is in auth.instance_admins
	// (InstanceAdminResolver.IsRootAdmin). Registration is refused for one.
	IsRootAdmin func(email string) bool
	// Workspaces creates the account's private workspace within the request: the
	// answer names it when the invitation assigns no team, and the worker behind
	// user.created may not have run by then (#1925).
	Workspaces PrivateWorkspaceCreator
	// Events publishes user.created. Its worker finds the workspace and adds the
	// default project.
	Events events.EventPublisher
	Logger *slog.Logger
	// Audit records the invitation accepted by a registration (#1515); nil
	// records nothing.
	Audit audit.Recorder
}

// InvitationRegistrationService implements InvitationRegistrationServiceInterface.
type InvitationRegistrationService struct {
	deps InvitationRegistrationDeps
	now  func() time.Time
}

var _ InvitationRegistrationServiceInterface = (*InvitationRegistrationService)(nil)

// NewInvitationRegistrationService creates the service.
func NewInvitationRegistrationService(deps InvitationRegistrationDeps) *InvitationRegistrationService {
	return &InvitationRegistrationService{deps: deps, now: time.Now}
}

// accountExists reports whether an account has email.
func (s *InvitationRegistrationService) accountExists(ctx context.Context, email string) (bool, error) {
	_, err := s.deps.Users.GetByEmail(ctx, email)
	if errors.Is(err, repositories.ErrUserNotFound) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("failed to look up the invited account: %w", err)
	}
	return true, nil
}

// Preview implements InvitationRegistrationServiceInterface.
func (s *InvitationRegistrationService) Preview(ctx context.Context, token string) (*InvitationPreview, error) {
	link, err := s.open(ctx, token)
	if err != nil {
		return nil, err
	}
	preview, err := link.preview(ctx)
	if err != nil {
		return nil, err
	}
	exists, err := s.accountExists(ctx, preview.Email)
	if err != nil {
		return nil, err
	}
	policy, err := s.deps.Policy.Policy(ctx)
	if err != nil {
		return nil, fmt.Errorf("failed to read the authentication policy: %w", err)
	}

	preview.AccountExists = exists
	preview.PasswordRegistration = policy.PasswordLoginEnabled && !exists &&
		!s.deps.IsRootAdmin(models.NormalizeEmail(preview.Email))
	// Best effort, as on the authenticated invitation page: a deleted inviter
	// does not make the invitation unreadable.
	if inviter, inviterErr := s.deps.Users.GetByID(ctx, link.inviterID); inviterErr == nil {
		preview.InviterName = inviter.Name
	}
	return preview, nil
}

// Register implements InvitationRegistrationServiceInterface.
//
// Every check runs before anything is written. The account row and its
// password are written in one statement. A failure to provision the account
// afterwards removes the row again (as admin user creation does), so the link
// works once more. A failure to join is left standing when the account already
// has a private workspace: it is complete by then, and the invitation is still
// pending for an ordinary accept. Without one the account is in no organization
// (the instance has several, #1782), so joining is part of making it and the
// account is removed.
func (s *InvitationRegistrationService) Register(
	ctx context.Context, token, plaintext, name string,
) (*InvitationRegistration, error) {
	link, err := s.open(ctx, token)
	if err != nil {
		return nil, err
	}
	email := models.NormalizeEmail(link.email)
	if err = s.admit(ctx, email, plaintext); err != nil {
		return nil, err
	}

	created, workspaceID, err := s.createAccount(ctx, email, displayName(name, email), plaintext)
	if err != nil {
		return nil, err
	}
	log := s.deps.Logger.With("user_id", created.ID, "invitation_id", link.id)

	acceptErr := link.accept(ctx, created.ID)
	if acceptErr != nil && workspaceID == "" {
		return nil, s.undo(ctx, created, fmt.Errorf("failed to join the inviting organization: %w", acceptErr))
	}

	// The stored row, not the struct that was inserted: it has the default team
	// by now, and the caller mints the session from its epoch.
	user, err := s.deps.Users.GetByID(ctx, created.ID)
	if err != nil {
		return nil, fmt.Errorf("failed to read the registered account: %w", err)
	}
	if claimed(created, user) {
		// The account is its owner's now: no session for the registrant. (A
		// claim that bumps the epoch AFTER this read invalidates the cookie
		// minted from it.)
		log.Warn("Account registered through an invitation was claimed by a verified sign-in " +
			"before the registration finished")
		return nil, ErrInvitationAccountExists
	}

	result := &InvitationRegistration{User: user, TeamID: link.teamID, OrganizationID: link.organizationID}
	if result.TeamID == "" {
		result.TeamID = workspaceID
	}
	if acceptErr != nil {
		// The account stands. Someone revoking the invitation at this moment,
		// or a storage failure, must not undo a registration that succeeded.
		log.With("error", acceptErr.Error()).
			Error("Account registered through an invitation, but joining failed; the invitation is still pending")
		return result, nil
	}
	result.InvitationAccepted = true
	log.Info("Account registered through an invitation and joined")
	return result, nil
}

// claimed reports whether the address's owner signed in through a provider while
// the registration ran. That sign-in claimed the account and removed the
// password stored with it. A claim removes the password and bumps the session
// epoch in one transaction, and marks the email verified in a later write: a
// read between the two sees an unverified row, so the epoch is checked too.
// created.SessionEpoch is the column default, 0, which the insert does not read
// back.
func claimed(created, stored *models.User) bool {
	return stored.EmailVerifiedAt != nil || stored.SessionEpoch != created.SessionEpoch
}

// admit runs the refusals that depend on the invited email and the password:
// an existing account, a root admin address, the allowlist, the password
// policy.
func (s *InvitationRegistrationService) admit(ctx context.Context, email, plaintext string) error {
	exists, err := s.accountExists(ctx, email)
	if err != nil {
		return err
	}
	if exists {
		return ErrInvitationAccountExists
	}
	// A root admin has instance-admin power by its address alone, and the
	// allowlist exempts it. Anyone who can invite to a team could otherwise
	// invite such an address, copy the link and register as an instance admin.
	if s.deps.IsRootAdmin(email) {
		return ErrInvitationForRootAdmin
	}
	// The allowlist is the hard boundary. Inviting an address it rejects is
	// refused up front (#1434), but the allowlist may have changed since.
	allowed, _, err := s.deps.Allowlist.IsEmailAllowed(ctx, email)
	if err != nil {
		return fmt.Errorf("failed to evaluate the access allowlist: %w", err)
	}
	if !allowed {
		return ErrInvitationEmailNotAllowed
	}
	// Before the account is created: a refused password must leave nothing.
	return password.Validate(plaintext, email)
}

// createAccount hashes the password, creates the user WITH its credential in
// one statement, gives it its private workspace, whose id it returns, and
// publishes user.created. The id is empty when the account is in no organization
// yet: accepting the invitation creates the workspace then. When one of these fails, the account is removed
// again. A concurrent registration that won the email is
// ErrInvitationAccountExists.
//
// One statement, because the account must never be visible without its
// password: a verified provider sign-in that claims an unverified account
// removes the password it finds. Between two separate writes it would find
// none, and the password stored afterwards would stay on an account that now
// belongs to someone else.
func (s *InvitationRegistrationService) createAccount(
	ctx context.Context, email, name, plaintext string,
) (user *models.User, workspaceID string, err error) {
	hash, err := s.deps.Passwords.HashNewPassword(ctx, plaintext, email)
	if err != nil {
		// A *password.PolicyError is unreachable after admit, and is passed on
		// as it is if it happens.
		return nil, "", err
	}
	now := s.now()
	// EmailVerifiedAt stays nil: holding the link does not prove the mailbox.
	user = &models.User{Email: email, Name: name, CreatedAt: now, UpdatedAt: now}
	if err = s.deps.Users.CreateWithCredential(ctx, user, hash); err != nil {
		if errors.Is(err, repositories.ErrUserEmailTaken) {
			return nil, "", ErrInvitationAccountExists
		}
		return nil, "", fmt.Errorf("failed to create the account: %w", err)
	}

	// From here on the account exists: a client that goes away must not leave it
	// half made.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	workspace, err := s.deps.Workspaces.CreateDefaultTeam(ctx, user.ID)
	switch {
	case err == nil:
		workspaceID = workspace.ID
	case !errors.Is(err, repositories.ErrOrganizationMemberNotFound):
		return nil, "", s.undo(ctx, user, fmt.Errorf("failed to create the account's private workspace: %w", err))
	}
	event := events.NewUserCreatedEvent(user.ID, user.Email, user.Name, user.CreatedAt)
	if err = s.deps.Events.Publish(ctx, event); err != nil {
		return nil, "", s.undo(ctx, user, fmt.Errorf("failed to provision the account: %w", err))
	}
	return user, workspaceID, nil
}

// undo removes the half-made account and returns cause, joined with the
// removal's own failure when there is one. Without the removal the invited
// email would be taken by an account nobody can sign in to, and the link dead.
//
// An account that a verified sign-in has claimed meanwhile belongs to someone
// who can sign in, so it stays, and the worker gives it what is missing.
func (s *InvitationRegistrationService) undo(ctx context.Context, user *models.User, cause error) error {
	// The request may be gone by now; the cleanup must still run.
	cleanupCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	stored, err := s.deps.Users.GetByID(cleanupCtx, user.ID)
	if err != nil {
		return fmt.Errorf("%w (and the account could not be read to remove it: %w)", cause, err)
	}
	if claimed(user, stored) {
		event := events.NewUserCreatedEvent(user.ID, user.Email, user.Name, user.CreatedAt)
		if err := s.deps.Events.Publish(cleanupCtx, event); err != nil {
			s.deps.Logger.With("user_id", user.ID, "error", err.Error()).
				Error("Failed to provision an account that was claimed during its registration")
		}
		return ErrInvitationAccountExists
	}
	if err := s.deps.Users.DeleteByID(cleanupCtx, user.ID); err != nil {
		s.deps.Logger.With("user_id", user.ID, "error", err.Error()).
			Error("Failed to remove a half-registered account; its email is taken until it is deleted")
		return fmt.Errorf("%w (and the account could not be removed again: %w)", cause, err)
	}
	return cause
}

// displayName is the trimmed name given at registration, or the part of the
// email before the @ when none was given.
func displayName(name, email string) string {
	if name = strings.TrimSpace(name); name != "" {
		return name
	}
	local, _, _ := strings.Cut(email, "@")
	return local
}
