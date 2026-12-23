package services

import (
	"context"
	"errors"
	"fmt"
	"log/slog"

	"github.com/vibexp/vibexp/internal/authz"
	"github.com/vibexp/vibexp/internal/logging"
	"github.com/vibexp/vibexp/internal/models"
	"github.com/vibexp/vibexp/internal/services/audit"
)

// AuthorizationServiceInterface is the single enforcement point for team
// permissions. It resolves the caller's role and consults the authz matrix;
// callers never inspect roles themselves.
type AuthorizationServiceInterface interface {
	// Can reports whether the user may perform perm within the team, returning
	// nil when allowed and an ErrPermissionDenied-wrapped error when not.
	Can(ctx context.Context, userID, teamID string, perm authz.Permission) error

	// Authorize is Can, additionally returning the caller's resolved role. Use
	// it when the caller must also echo the role back to the client, so the
	// role lookup happens once per request rather than twice.
	Authorize(ctx context.Context, userID, teamID string, perm authz.Permission) (models.TeamMemberRole, error)

	// IsMember reports whether the user belongs to the team at all, in any
	// role, returning nil when they do and an ErrPermissionDenied-wrapped error
	// when they do not. A manager (TeamAccessManager) does not: services guard
	// content with this check.
	//
	// It is deliberately NOT a permission: membership carries no role dimension
	// and so is not a cell in the authz matrix, and adding a constant for it
	// would widen the published team `permissions` array. Use it only where the
	// operation itself authorizes on membership alone AND no tenancy middleware
	// already covers the team — today that is the SOURCE team of a cross-team
	// custom-types copy (#829), which appears in a request body rather than in
	// the URL and is therefore never seen by teamValidationMiddleware.
	IsMember(ctx context.Context, userID, teamID string) error

	// CanActOnResource is the own-vs-any variant of Can, for actions whose
	// policy depends on whether the caller created the resource (deletes, feed
	// moderation). It checks ownPerm when the caller owns the resource and
	// anyPerm otherwise.
	CanActOnResource(
		ctx context.Context,
		userID, teamID, resourceOwnerID string,
		ownPerm, anyPerm authz.Permission,
	) error

	// Allows reports whether the user may perform perm, WITHOUT recording a
	// denial in the audit log. Use it only where the answer picks a branch and
	// a "no" is not a refused request: UI gating, filtering, "can I show this
	// button". Can, Authorize and CanActOnResource record every denial
	// (authz.denied, #1515), so a probe made through them would fill the log
	// with denials nobody asked for. A database failure is still an error.
	Allows(ctx context.Context, userID, teamID string, perm authz.Permission) (bool, error)
}

// AuthorizationService implements AuthorizationServiceInterface. The caller's
// role comes from the TeamAccessResolver, never from a query of its own.
type AuthorizationService struct {
	teamAccess TeamAccessResolver
	logger     *slog.Logger
	// audit records denials (#1515); nil records nothing.
	audit audit.Recorder
}

// AuthorizationServiceOption customizes an AuthorizationService at
// construction.
type AuthorizationServiceOption func(*AuthorizationService)

// WithAuthorizationAuditRecorder makes the service record every denial of Can,
// Authorize and CanActOnResource as authz.denied.
func WithAuthorizationAuditRecorder(recorder audit.Recorder) AuthorizationServiceOption {
	return func(s *AuthorizationService) { s.audit = recorder }
}

// NewAuthorizationService creates a new AuthorizationService
func NewAuthorizationService(
	teamAccess TeamAccessResolver,
	logger *slog.Logger,
	opts ...AuthorizationServiceOption,
) *AuthorizationService {
	if logger == nil {
		logger = logging.New(logging.Config{})
	}
	s := &AuthorizationService{
		teamAccess: teamAccess,
		logger:     logger,
	}
	for _, opt := range opts {
		opt(s)
	}
	return s
}

// Can returns nil when the user's role in the team grants perm, and an error
// wrapping ErrPermissionDenied (naming the permission) when it does not.
//
// A genuine database failure is propagated (wrapped) and never reported as a
// denial: an unreachable database must surface as a 500, not a 403.
func (s *AuthorizationService) Can(ctx context.Context, userID, teamID string, perm authz.Permission) error {
	_, err := s.Authorize(ctx, userID, teamID, perm)
	return err
}

// Authorize checks perm and returns the caller's role, recording a denial.
func (s *AuthorizationService) Authorize(
	ctx context.Context, userID, teamID string, perm authz.Permission,
) (models.TeamMemberRole, error) {
	role, err := s.decide(ctx, userID, teamID, perm)
	if err != nil {
		if errors.Is(err, ErrPermissionDenied) {
			recordDenial(ctx, s.audit, denial{userID: userID, teamID: teamID, perm: perm.String(), role: string(role)})
		}
		return "", err
	}
	return role, nil
}

// Allows implements AuthorizationServiceInterface: decide, with no recording.
func (s *AuthorizationService) Allows(
	ctx context.Context, userID, teamID string, perm authz.Permission,
) (bool, error) {
	_, err := s.decide(ctx, userID, teamID, perm)
	if errors.Is(err, ErrPermissionDenied) {
		return false, nil
	}
	return err == nil, err
}

// decide carries the logic every check shares and records nothing. On a
// denial it still returns the role that was refused ("" for a non-member), so
// the denial can name it; on success it returns the role.
func (s *AuthorizationService) decide(
	ctx context.Context, userID, teamID string, perm authz.Permission,
) (models.TeamMemberRole, error) {
	access, err := s.accessOf(ctx, userID, teamID)
	if err != nil {
		return "", err
	}
	if access.Level == TeamAccessNone {
		return "", errNotTeamMember
	}

	if !authz.Allowed(access.Role, perm) {
		return access.Role, fmt.Errorf("%w: role %q may not perform %q", ErrPermissionDenied, access.Role, perm)
	}

	return access.Role, nil
}

// denial is one refused check, as authz.denied records it.
type denial struct {
	userID string
	// Exactly one of teamID and organizationID is set: what the check was about.
	teamID, organizationID string
	perm                   string
	// role is the caller's role there, "" when they are not a member.
	role string
	// resourceOwnerID is set for an own-vs-any check (CanActOnResource).
	resourceOwnerID string
}

// auditRoleNonMember is the role a denial names for a caller who is not a
// member of the team or organization.
const auditRoleNonMember = "non_member"

// auditMetaPermission is the metadata key naming the permission a denial refused.
const auditMetaPermission = "permission"

// recordDenial records one denial: a single SafeRecord call on the hot path.
// Team and organization checks share it. It does no I/O of its own; the
// recorder resolves the actor's and the team's names off the request path. A
// database error is never a denial and never reaches here.
func recordDenial(ctx context.Context, recorder audit.Recorder, d denial) {
	role := d.role
	if role == "" {
		role = auditRoleNonMember
	}
	metadata := map[string]any{auditMetaPermission: d.perm, "role": role}
	if d.resourceOwnerID != "" {
		metadata["resource_owner_id"] = d.resourceOwnerID
	}
	userID := d.userID
	audit.SafeRecord(ctx, recorder, audit.Event{
		Operation: models.AuditOpAuthzDenied, Outcome: models.AuditOutcomeDenied,
		Actor:  &audit.Actor{UserID: &userID},
		TeamID: d.teamID, OrganizationID: d.organizationID, Metadata: metadata,
	})
}

// IsMember implements AuthorizationServiceInterface. Every team role is a
// member, so the matrix has nothing to add.
func (s *AuthorizationService) IsMember(ctx context.Context, userID, teamID string) error {
	access, err := s.accessOf(ctx, userID, teamID)
	if err != nil {
		return err
	}
	if !access.IsMember() {
		return errNotTeamMember
	}
	return nil
}

// errNotTeamMember refuses someone who is not in the team.
var errNotTeamMember = fmt.Errorf("%w: user is not a member of the team", ErrPermissionDenied)

// CanActOnResource checks ownPerm when userID created the resource and anyPerm
// otherwise. resourceOwnerID is the resource's creator/owner user ID.
//
// It checks exactly one permission, so a denial records one authz.denied,
// naming the resource's owner.
func (s *AuthorizationService) CanActOnResource(
	ctx context.Context,
	userID, teamID, resourceOwnerID string,
	ownPerm, anyPerm authz.Permission,
) error {
	perm := anyPerm
	if userID == resourceOwnerID {
		perm = ownPerm
	}
	role, err := s.decide(ctx, userID, teamID, perm)
	if errors.Is(err, ErrPermissionDenied) {
		recordDenial(ctx, s.audit, denial{
			userID: userID, teamID: teamID, perm: perm.String(), role: string(role), resourceOwnerID: resourceOwnerID,
		})
	}
	return err
}

// accessOf resolves the user's access to the team through the shared
// TeamAccessResolver. Having none is a result and never an error, so that
// callers cannot mistake a database failure for a denial.
func (s *AuthorizationService) accessOf(ctx context.Context, userID, teamID string) (TeamAccess, error) {
	access, err := s.teamAccess.ResolveTeamAccess(ctx, userID, teamID)
	if err != nil {
		s.logger.With(
			"service", "vibexp-api",
			"component", "authorization-service",
			"team_id", teamID,
			"user_id", userID,
			"error", fmt.Sprintf("%+v", err),
		).Error("Failed to resolve team member role")

		return TeamAccess{}, fmt.Errorf("failed to resolve team member role: %w", err)
	}
	return access, nil
}
