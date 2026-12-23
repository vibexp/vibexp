package services

import (
	"context"
	"errors"
	"log/slog"

	"github.com/vibexp/vibexp/internal/authz"
	"github.com/vibexp/vibexp/internal/models"
	"github.com/vibexp/vibexp/internal/repositories"
	"github.com/vibexp/vibexp/internal/services/audit"
)

var (
	// ErrOrganizationOwnerOnly is returned when someone who is not an owner
	// changes an owner's role or makes someone an owner.
	ErrOrganizationOwnerOnly = errors.New("only an organization owner may change an owner")
	// ErrLastOrganizationOwner is returned when a change would leave the
	// organization without an owner.
	ErrLastOrganizationOwner = errors.New("the organization must keep at least one owner")
	// ErrOrganizationTransferToSelf is returned when an owner names themselves
	// as the new owner.
	ErrOrganizationTransferToSelf = errors.New("ownership cannot be transferred to its current holder")
)

// organizationRoleTriggerTransfer marks the two role changes a transfer makes.
const organizationRoleTriggerTransfer = "ownership_transferred"

// OrganizationMemberServiceInterface is the member directory of an organization
// and the changes to its roles (#1739). For a caller who is not a member every
// method returns ErrOrganizationNotFound; for a target who is not one,
// repositories.ErrOrganizationMemberNotFound.
type OrganizationMemberServiceInterface interface {
	// ListMembers returns a page of the directory and the number of members that
	// match. Any member may read it.
	ListMembers(
		ctx context.Context, userID, organizationID string, filter repositories.OrganizationMemberFilter,
	) ([]models.OrganizationMemberDetail, int, error)
	// UpdateRole sets the role of targetUserID. Besides the permission, it
	// returns ErrOrganizationOwnerOnly and ErrLastOrganizationOwner.
	UpdateRole(
		ctx context.Context, userID, organizationID, targetUserID string, role models.OrganizationRole,
	) (*models.OrganizationMemberDetail, error)
	// TransferOwnership makes newOwnerID an owner and the caller an admin. Other
	// owners stay owners. It returns the organization with the caller's new role.
	TransferOwnership(ctx context.Context, userID, organizationID, newOwnerID string) (*models.UserOrganization, error)
}

// OrganizationMemberService implements OrganizationMemberServiceInterface.
type OrganizationMemberService struct {
	organizations repositories.OrganizationRepository
	authz         OrganizationAuthorizationServiceInterface
	audit         audit.Recorder
	logger        *slog.Logger
}

var _ OrganizationMemberServiceInterface = (*OrganizationMemberService)(nil)

// NewOrganizationMemberService creates the service; a nil recorder audits nothing.
func NewOrganizationMemberService(
	organizations repositories.OrganizationRepository, authorizer OrganizationAuthorizationServiceInterface,
	recorder audit.Recorder, logger *slog.Logger,
) *OrganizationMemberService {
	return &OrganizationMemberService{organizations: organizations, authz: authorizer, audit: recorder, logger: logger}
}

// ListMembers implements OrganizationMemberServiceInterface.
func (s *OrganizationMemberService) ListMembers(
	ctx context.Context, userID, organizationID string, filter repositories.OrganizationMemberFilter,
) ([]models.OrganizationMemberDetail, int, error) {
	_, err := s.organizations.GetMember(ctx, organizationID, userID)
	if errors.Is(err, repositories.ErrOrganizationMemberNotFound) {
		return nil, 0, ErrOrganizationNotFound
	}
	if err != nil {
		return nil, 0, err
	}
	return s.organizations.ListMemberDetails(ctx, organizationID, filter)
}

// UpdateRole implements OrganizationMemberServiceInterface.
func (s *OrganizationMemberService) UpdateRole(
	ctx context.Context, userID, organizationID, targetUserID string, role models.OrganizationRole,
) (*models.OrganizationMemberDetail, error) {
	if err := s.authz.Can(ctx, userID, organizationID, authz.OrganizationMemberRoleUpdate); err != nil {
		return nil, err
	}
	// Read before the change: nothing in it but the role changes, and a failed
	// read must not report a committed change as failed.
	member, err := s.organizations.GetMemberDetail(ctx, organizationID, targetUserID)
	if err != nil {
		return nil, err
	}
	changes, err := s.organizations.UpdateMemberRoles(ctx, organizationID, []string{userID, targetUserID},
		planRoleUpdate(userID, targetUserID, role))
	if err != nil {
		return nil, err
	}
	s.record(ctx, userID, changes, "")
	member.Role = role
	return member, nil
}

// planRoleUpdate decides a role change from the roles read under the lock. The
// actor's permission is checked again there: someone demoted while waiting for
// the lock could otherwise give themselves the role back.
func planRoleUpdate(actorID, targetID string, role models.OrganizationRole) repositories.OrganizationRolePlan {
	return func(current map[string]models.OrganizationRole, owners int) (map[string]models.OrganizationRole, error) {
		if !authz.OrganizationAllowed(current[actorID], authz.OrganizationMemberRoleUpdate) {
			return nil, ErrPermissionDenied
		}
		old, ok := current[targetID]
		if !ok {
			return nil, repositories.ErrOrganizationMemberNotFound
		}
		touchesOwner := old == models.OrganizationRoleOwner || role == models.OrganizationRoleOwner
		if touchesOwner && current[actorID] != models.OrganizationRoleOwner {
			return nil, ErrOrganizationOwnerOnly
		}
		if old == models.OrganizationRoleOwner && role != models.OrganizationRoleOwner && owners <= 1 {
			return nil, ErrLastOrganizationOwner
		}
		return map[string]models.OrganizationRole{targetID: role}, nil
	}
}

// TransferOwnership implements OrganizationMemberServiceInterface.
func (s *OrganizationMemberService) TransferOwnership(
	ctx context.Context, userID, organizationID, newOwnerID string,
) (*models.UserOrganization, error) {
	if err := s.authz.Can(ctx, userID, organizationID, authz.OrganizationTransfer); err != nil {
		return nil, err
	}
	if newOwnerID == userID {
		return nil, ErrOrganizationTransferToSelf
	}
	organization, err := s.organizations.GetByID(ctx, organizationID)
	if errors.Is(err, repositories.ErrOrganizationNotFound) {
		return nil, ErrOrganizationNotFound
	}
	if err != nil {
		return nil, err
	}
	changes, err := s.organizations.UpdateMemberRoles(ctx, organizationID, []string{userID, newOwnerID},
		planTransfer(userID, newOwnerID))
	if err != nil {
		return nil, err
	}
	s.record(ctx, userID, changes, organizationRoleTriggerTransfer)
	return &models.UserOrganization{Organization: *organization, Role: models.OrganizationRoleAdmin}, nil
}

func planTransfer(fromID, toID string) repositories.OrganizationRolePlan {
	return func(current map[string]models.OrganizationRole, _ int) (map[string]models.OrganizationRole, error) {
		if current[fromID] != models.OrganizationRoleOwner {
			return nil, ErrOrganizationOwnerOnly
		}
		if _, ok := current[toID]; !ok {
			return nil, repositories.ErrOrganizationMemberNotFound
		}
		return map[string]models.OrganizationRole{
			toID: models.OrganizationRoleOwner, fromID: models.OrganizationRoleAdmin,
		}, nil
	}
}

func (s *OrganizationMemberService) record(
	ctx context.Context, actorID string, changes []models.OrganizationRoleChange, trigger string,
) {
	for _, change := range changes {
		recordOrganizationRoleChange(ctx, s.audit, s.logger, change, auditActorID(actorID), trigger)
	}
}
