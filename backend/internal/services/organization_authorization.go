package services

import (
	"context"
	"errors"
	"fmt"

	"github.com/vibexp/vibexp/internal/authz"
	"github.com/vibexp/vibexp/internal/contextkeys"
	"github.com/vibexp/vibexp/internal/models"
	"github.com/vibexp/vibexp/internal/repositories"
	"github.com/vibexp/vibexp/internal/services/audit"
)

// OrganizationAuthorizationServiceInterface is the single enforcement point for
// organization permissions, as AuthorizationServiceInterface is for team
// permissions. The two roles are separate: a team role grants nothing here.
type OrganizationAuthorizationServiceInterface interface {
	// Can reports whether the user may perform perm in the organization. It
	// returns nil when allowed and an ErrPermissionDenied-wrapped error when
	// not. For a user who is not a member, an organization that does not exist or
	// is suspended, and a credential bound to another organization, the error also
	// wraps ErrOrganizationNotFound, so a handler can answer 404 without revealing
	// which it was.
	Can(ctx context.Context, userID, organizationID string, perm authz.OrganizationPermission) error

	// Authorize is Can, additionally returning the caller's resolved role.
	Authorize(
		ctx context.Context, userID, organizationID string, perm authz.OrganizationPermission,
	) (models.OrganizationRole, error)
}

// OrganizationAuthorizationService implements
// OrganizationAuthorizationServiceInterface.
type OrganizationAuthorizationService struct {
	organizations repositories.OrganizationRepository
	// audit records denials; nil records nothing.
	audit audit.Recorder
}

var _ OrganizationAuthorizationServiceInterface = (*OrganizationAuthorizationService)(nil)

// NewOrganizationAuthorizationService creates a new
// OrganizationAuthorizationService.
func NewOrganizationAuthorizationService(
	organizations repositories.OrganizationRepository, recorder audit.Recorder,
) *OrganizationAuthorizationService {
	return &OrganizationAuthorizationService{organizations: organizations, audit: recorder}
}

// Can implements OrganizationAuthorizationServiceInterface.
func (s *OrganizationAuthorizationService) Can(
	ctx context.Context, userID, organizationID string, perm authz.OrganizationPermission,
) error {
	_, err := s.Authorize(ctx, userID, organizationID, perm)
	return err
}

// Authorize implements OrganizationAuthorizationServiceInterface. It records a
// denial. A failed lookup is neither a denial nor recorded as one.
func (s *OrganizationAuthorizationService) Authorize(
	ctx context.Context, userID, organizationID string, perm authz.OrganizationPermission,
) (models.OrganizationRole, error) {
	if !contextkeys.CredentialAllowsOrganization(ctx, organizationID) {
		s.recordDenial(ctx, userID, organizationID, perm, "")
		return "", fmt.Errorf("%w: credential is bound to another organization: %w",
			ErrPermissionDenied, ErrOrganizationNotFound)
	}
	member, err := s.organizations.GetMember(ctx, organizationID, userID)
	if err == nil && member.OrganizationStatus == models.OrganizationStatusSuspended {
		err = repositories.ErrOrganizationMemberNotFound // a suspended organization gives nobody access
	}
	if errors.Is(err, repositories.ErrOrganizationMemberNotFound) {
		s.recordDenial(ctx, userID, organizationID, perm, "")
		return "", fmt.Errorf("%w: user is not a member: %w", ErrPermissionDenied, ErrOrganizationNotFound)
	}
	if err != nil {
		return "", fmt.Errorf("failed to resolve organization role: %w", err)
	}
	if !authz.OrganizationAllowed(member.Role, perm) {
		s.recordDenial(ctx, userID, organizationID, perm, member.Role)
		return "", fmt.Errorf(
			"%w: organization role %q may not perform %q", ErrPermissionDenied, member.Role, perm)
	}
	return member.Role, nil
}

func (s *OrganizationAuthorizationService) recordDenial(
	ctx context.Context, userID, organizationID string, perm authz.OrganizationPermission, role models.OrganizationRole,
) {
	recordDenial(ctx, s.audit, denial{
		userID: userID, organizationID: organizationID, perm: perm.String(), role: string(role),
	})
}
