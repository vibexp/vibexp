package services

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/vibexp/vibexp/internal/authz"
	"github.com/vibexp/vibexp/internal/models"
	"github.com/vibexp/vibexp/internal/repositories"
	"github.com/vibexp/vibexp/internal/services/audit"
)

var (
	// ErrOrganizationLinkOwnAccount refuses an administrator who asks for a link
	// for themselves; they use forgot-password or their account page.
	ErrOrganizationLinkOwnAccount = errors.New("a link cannot be sent for your own account here")
	// ErrOrganizationLinkOwnerOnly is returned when someone who is not an owner
	// asks for a link for an owner.
	ErrOrganizationLinkOwnerOnly = errors.New("only an organization owner may send a link to an owner")
)

// OrganizationMemberAccountServiceInterface is what an organization's
// administrators see of a member and do for their sign-in (#1772). Every method
// needs org.member.role.update. For a caller who is not a member it returns
// ErrOrganizationNotFound; for a target who is not a current one,
// repositories.ErrOrganizationMemberNotFound.
//
// The numbers cover the organization's teams only: no other organization and no
// private workspace, the member's own included.
type OrganizationMemberAccountServiceInterface interface {
	// GetProfile returns the member, their teams and whether they still have to
	// set up their account.
	GetProfile(ctx context.Context, userID, organizationID, targetUserID string) (*models.OrganizationMemberProfile, error)
	// GetInsights counts what the member created, in total and per team. The
	// teams carry no projects.
	GetInsights(ctx context.Context, userID, organizationID, targetUserID string) (*models.AdminUserInsights, error)
	// GetCreationMetrics returns the resources the member created over time. An
	// invalid range is an *ErrAdminTimeseriesRange.
	GetCreationMetrics(
		ctx context.Context, userID, organizationID, targetUserID string, q AdminTimeseriesQuery,
	) (*models.AdminUserCreationMetrics, error)
	// GetAccessMetrics returns the member's resource accesses by source over
	// time. An invalid range is an *ErrAdminTimeseriesRange.
	GetAccessMetrics(
		ctx context.Context, userID, organizationID, targetUserID string, q AdminTimeseriesQuery,
	) (*models.AdminUserAccessMetrics, error)
	// EmailLink emails the member a setup or reset link (purpose, a
	// models.AccountTokenPurpose*) through the instance's email provider and
	// returns when it expires. The link itself never reaches the caller: it
	// opens the member's account in every organization. Besides the permission it
	// returns ErrOrganizationLinkOwnAccount, ErrOrganizationLinkOwnerOnly,
	// ErrAdminLocalSignInOff, ErrAccountEmailUnavailable, ErrAccountLinkTooRecent,
	// and ErrAccountLinkIneligible for every reason that lies in the account,
	// such as belonging to an instance administrator.
	EmailLink(ctx context.Context, userID, organizationID, targetUserID, purpose string) (time.Time, error)
}

// OrganizationMemberAccountDeps are the collaborators of
// OrganizationMemberAccountService.
type OrganizationMemberAccountDeps struct {
	Organizations repositories.OrganizationRepository
	Insights      repositories.OrganizationMemberInsightsRepository
	Users         repositories.UserRepository
	Authorizer    OrganizationAuthorizationServiceInterface
	Admins        InstanceAdminResolver
	Policy        AuthPolicyResolver
	Mailer        AccountLinkMailerInterface
	// Recorder audits the links; nil records nothing.
	Recorder audit.Recorder
}

// OrganizationMemberAccountService implements
// OrganizationMemberAccountServiceInterface.
type OrganizationMemberAccountService struct {
	deps OrganizationMemberAccountDeps
}

var _ OrganizationMemberAccountServiceInterface = (*OrganizationMemberAccountService)(nil)

// NewOrganizationMemberAccountService creates the service.
func NewOrganizationMemberAccountService(deps OrganizationMemberAccountDeps) *OrganizationMemberAccountService {
	return &OrganizationMemberAccountService{deps: deps}
}

// member authorizes the caller and returns their role and the target's entry.
func (s *OrganizationMemberAccountService) member(
	ctx context.Context, userID, organizationID, targetUserID string,
) (models.OrganizationRole, *models.OrganizationMemberDetail, error) {
	role, err := s.deps.Authorizer.Authorize(ctx, userID, organizationID, authz.OrganizationMemberRoleUpdate)
	if err != nil {
		return "", nil, err
	}
	member, err := s.deps.Organizations.GetMemberDetail(ctx, organizationID, targetUserID)
	if err != nil {
		return "", nil, err
	}
	return role, member, nil
}

// GetProfile implements OrganizationMemberAccountServiceInterface.
func (s *OrganizationMemberAccountService) GetProfile(
	ctx context.Context, userID, organizationID, targetUserID string,
) (*models.OrganizationMemberProfile, error) {
	_, member, err := s.member(ctx, userID, organizationID, targetUserID)
	if err != nil {
		return nil, err
	}
	teams, err := s.deps.Insights.ListTeams(ctx, organizationID, targetUserID)
	if err != nil {
		return nil, err
	}
	pending, err := s.deps.Insights.IsPendingSetup(ctx, targetUserID)
	if err != nil {
		return nil, err
	}
	return &models.OrganizationMemberProfile{Member: *member, Teams: teams, NeedsSetup: pending}, nil
}

// GetInsights implements OrganizationMemberAccountServiceInterface.
func (s *OrganizationMemberAccountService) GetInsights(
	ctx context.Context, userID, organizationID, targetUserID string,
) (*models.AdminUserInsights, error) {
	if _, _, err := s.member(ctx, userID, organizationID, targetUserID); err != nil {
		return nil, err
	}
	rows, err := s.deps.Insights.GetResourceCounts(ctx, organizationID, targetUserID)
	if err != nil {
		return nil, err
	}
	insights := pivotUserResourceCounts(rows)
	insights.UserID = targetUserID
	// Project names are the team's, not the organization's, to show.
	for i := range insights.Teams {
		insights.Teams[i].Projects = nil
	}
	return &insights, nil
}

// GetCreationMetrics implements OrganizationMemberAccountServiceInterface.
func (s *OrganizationMemberAccountService) GetCreationMetrics(
	ctx context.Context, userID, organizationID, targetUserID string, q AdminTimeseriesQuery,
) (*models.AdminUserCreationMetrics, error) {
	if _, _, err := s.member(ctx, userID, organizationID, targetUserID); err != nil {
		return nil, err
	}
	resolved, err := resolveAdminRange(q, time.Now())
	if err != nil {
		return nil, err
	}
	rows, err := s.deps.Insights.GetCreationSeries(
		ctx, organizationID, targetUserID, resolved.from, resolved.to, resolved.granularity)
	if err != nil {
		return nil, err
	}
	return &models.AdminUserCreationMetrics{
		From: resolved.from, To: resolved.to, Granularity: resolved.granularity,
		Series: fillUserCreation(adminBuckets(resolved), rows),
	}, nil
}

// GetAccessMetrics implements OrganizationMemberAccountServiceInterface.
func (s *OrganizationMemberAccountService) GetAccessMetrics(
	ctx context.Context, userID, organizationID, targetUserID string, q AdminTimeseriesQuery,
) (*models.AdminUserAccessMetrics, error) {
	if _, _, err := s.member(ctx, userID, organizationID, targetUserID); err != nil {
		return nil, err
	}
	resolved, err := resolveAdminRange(q, time.Now())
	if err != nil {
		return nil, err
	}
	rows, err := s.deps.Insights.GetAccessBySourceSeries(
		ctx, organizationID, targetUserID, resolved.from, resolved.to, resolved.granularity)
	if err != nil {
		return nil, err
	}
	return &models.AdminUserAccessMetrics{
		From: resolved.from, To: resolved.to, Granularity: resolved.granularity,
		AccessBySource: fillSources(adminBuckets(resolved), rows),
	}, nil
}

// EmailLink implements OrganizationMemberAccountServiceInterface.
func (s *OrganizationMemberAccountService) EmailLink(
	ctx context.Context, userID, organizationID, targetUserID, purpose string,
) (time.Time, error) {
	if !models.ValidAccountTokenPurpose(purpose) {
		return time.Time{}, fmt.Errorf("%w: unknown purpose %q", ErrInvalidAccountTokenRequest, purpose)
	}
	role, member, err := s.member(ctx, userID, organizationID, targetUserID)
	if err != nil {
		return time.Time{}, err
	}
	if targetUserID == userID {
		return time.Time{}, ErrOrganizationLinkOwnAccount
	}
	if member.Role == models.OrganizationRoleOwner && role != models.OrganizationRoleOwner {
		return time.Time{}, ErrOrganizationLinkOwnerOnly
	}
	if err = s.checkInstance(ctx); err != nil {
		return time.Time{}, err
	}
	if err = s.checkAccount(ctx, targetUserID, purpose); err != nil {
		return time.Time{}, err
	}
	expiresAt, err := s.deps.Mailer.EmailMemberLink(ctx, targetUserID, purpose)
	switch {
	case errors.Is(err, ErrAccountLinkIneligible), errors.Is(err, ErrAccountLinkTooRecent),
		errors.Is(err, ErrAccountEmailUnavailable):
		// Refused: nothing was sent.
		return time.Time{}, err
	case err != nil:
		// The mail may have gone out all the same, with a link that no longer works.
		s.recordLink(ctx, userID, organizationID, member, purpose, models.AuditOutcomeFailure)
		return time.Time{}, err
	}
	s.recordLink(ctx, userID, organizationID, member, purpose, models.AuditOutcomeSuccess)
	return expiresAt, nil
}

// recordLink audits a link in the organization's log. The link itself is never
// recorded.
func (s *OrganizationMemberAccountService) recordLink(
	ctx context.Context, actorID, organizationID string, member *models.OrganizationMemberDetail, purpose string,
	outcome models.AuditOutcome,
) {
	audit.SafeRecord(ctx, s.deps.Recorder, audit.Event{
		Operation: models.AuditOpAuthLocalCredentialResetLinkIssued, Outcome: outcome, Actor: auditActorID(actorID),
		OrganizationID: organizationID,
		ResourceType:   models.AuditResourceTypeOrganizationMember,
		ResourceID:     member.UserID, ResourceName: member.Email,
		Metadata: map[string]any{
			"purpose": purpose, "delivery": models.AccountTokenDeliveryEmail,
			auditMetaTargetUserID: member.UserID, auditMetaTargetEmail: member.Email,
		},
	})
}

// checkInstance refuses when the instance cannot take or send a link at all.
// It runs before checkAccount so that these answers are the same for everyone.
func (s *OrganizationMemberAccountService) checkInstance(ctx context.Context) error {
	policy, err := s.deps.Policy.Policy(ctx)
	if err != nil {
		return fmt.Errorf("read the authentication policy: %w", err)
	}
	if !policy.PasswordLoginEnabled {
		return ErrAdminLocalSignInOff
	}
	channel, err := s.deps.Policy.PasswordResetChannel(ctx)
	if err != nil {
		return fmt.Errorf("read whether the instance has email: %w", err)
	}
	if channel != PasswordResetByEmail {
		return ErrAccountEmailUnavailable
	}
	return nil
}

// checkAccount refuses an instance administrator's account, an address reserved
// for one, and a purpose that does not fit: a setup link is for an account that
// has no way to sign in, a reset link for one that has. The mailer checks the
// rest. All of it is one error, which does not say why.
func (s *OrganizationMemberAccountService) checkAccount(ctx context.Context, targetUserID, purpose string) error {
	user, err := s.deps.Users.GetByID(ctx, targetUserID)
	if err != nil {
		return fmt.Errorf("load the account for a member link: %w", err)
	}
	admin, err := s.deps.Admins.IsInstanceAdmin(ctx, user)
	if err != nil {
		return err
	}
	if admin || s.deps.Admins.IsRootAdmin(user.Email) {
		return ErrAccountLinkIneligible
	}
	pending, err := s.deps.Insights.IsPendingSetup(ctx, targetUserID)
	if err != nil {
		return err
	}
	if pending != (purpose == models.AccountTokenPurposeSetup) {
		return ErrAccountLinkIneligible
	}
	return nil
}
