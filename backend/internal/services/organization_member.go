package services

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/vibexp/vibexp/internal/authz"
	"github.com/vibexp/vibexp/internal/contextkeys"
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
	// ErrOrganizationRemoveSelf is returned when someone removes themselves:
	// nobody would be left to take over their teams.
	ErrOrganizationRemoveSelf = errors.New("members cannot remove themselves")
	// ErrInvalidTeamOwner is returned when the person named to take over the
	// teams of a removed member is that member, or not in the organization.
	ErrInvalidTeamOwner = errors.New("the new team owner must be another member of the organization")
)

// organizationRoleTriggerTransfer marks the two role changes a transfer makes.
const organizationRoleTriggerTransfer = "ownership_transferred"

// organizationRemovalRetentionDays is how long the private workspace of a
// removed member is kept.
const organizationRemovalRetentionDays = 30

// OrganizationMemberServiceInterface is the member directory of an organization
// and the changes to its roles (#1739). For a caller who is not a member every
// method returns ErrOrganizationNotFound; for a target who is not one,
// repositories.ErrOrganizationMemberNotFound.
type OrganizationMemberServiceInterface interface {
	// ListMembers returns a page of the directory and the number of members that
	// match. Any member may read it; the removed members (filter.Removed) only
	// holders of org.member.remove.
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
	// RemoveMember removes targetUserID from the organization and all its teams
	// (#1746). The teams they own pass to teamOwnerID, or to the caller when it
	// is empty. What they wrote in teams stays; nobody can open their private
	// workspace. Besides the permission, it returns ErrOrganizationOwnerOnly,
	// ErrLastOrganizationOwner, ErrOrganizationRemoveSelf and ErrInvalidTeamOwner.
	RemoveMember(ctx context.Context, userID, organizationID, targetUserID, teamOwnerID string) error
	// RestoreMember makes a member removed less than 30 days ago a member again,
	// with their role and their private workspace (#1747). Their team
	// memberships are not restored. Besides the permission, it returns
	// ErrOrganizationOwnerOnly for a former owner, and the repository's
	// ErrOrganizationMemberActive and ErrOrganizationMemberPurgeDue.
	RestoreMember(
		ctx context.Context, userID, organizationID, targetUserID string,
	) (*models.OrganizationMemberDetail, error)
	// TransferMemberWorkspace turns the private workspace of a member removed
	// less than 30 days ago into a team named name, owned by ownerID or, when it
	// is empty, the caller (#1747). Besides the errors of RestoreMember it
	// returns ErrInvalidTeamOwner and the repository's
	// ErrOrganizationWorkspaceTransferred and ErrOrganizationMemberHasNoWorkspace.
	TransferMemberWorkspace(
		ctx context.Context, userID, organizationID, targetUserID, ownerID, name string,
	) (*models.OrganizationTeam, error)
}

// OrganizationMemberService implements OrganizationMemberServiceInterface.
type OrganizationMemberService struct {
	organizations repositories.OrganizationRepository
	teams         repositories.TeamRepository
	authz         OrganizationAuthorizationServiceInterface
	audit         audit.Recorder
	logger        *slog.Logger
}

var _ OrganizationMemberServiceInterface = (*OrganizationMemberService)(nil)

// NewOrganizationMemberService creates the service; a nil recorder audits nothing.
func NewOrganizationMemberService(
	organizations repositories.OrganizationRepository, teams repositories.TeamRepository,
	authorizer OrganizationAuthorizationServiceInterface, recorder audit.Recorder, logger *slog.Logger,
) *OrganizationMemberService {
	return &OrganizationMemberService{
		organizations: organizations, teams: teams, authz: authorizer, audit: recorder, logger: logger,
	}
}

// ListMembers implements OrganizationMemberServiceInterface.
func (s *OrganizationMemberService) ListMembers(
	ctx context.Context, userID, organizationID string, filter repositories.OrganizationMemberFilter,
) ([]models.OrganizationMemberDetail, int, error) {
	if filter.Removed {
		if err := s.authz.Can(ctx, userID, organizationID, authz.OrganizationMemberRemove); err != nil {
			return nil, 0, err
		}
		return s.organizations.ListMemberDetails(ctx, organizationID, filter)
	}
	if !contextkeys.CredentialAllowsOrganization(ctx, organizationID) {
		return nil, 0, ErrOrganizationNotFound
	}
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

// RemoveMember implements OrganizationMemberServiceInterface.
func (s *OrganizationMemberService) RemoveMember(
	ctx context.Context, userID, organizationID, targetUserID, teamOwnerID string,
) error {
	if err := s.authz.Can(ctx, userID, organizationID, authz.OrganizationMemberRemove); err != nil {
		return err
	}
	if teamOwnerID == "" {
		teamOwnerID = userID
	}
	removal := repositories.OrganizationMemberRemoval{
		OrganizationID: organizationID, ActorID: userID, UserID: targetUserID, TeamOwnerID: teamOwnerID,
		RetentionDays: organizationRemovalRetentionDays,
	}
	removed, err := s.organizations.RemoveMember(ctx, removal, checkRemoval(removal))
	if err != nil {
		return err
	}
	s.recordRemoval(ctx, removal, removed)
	return nil
}

// checkRemoval decides a removal from the roles read under the lock, the
// caller's included: see planRoleUpdate.
func checkRemoval(removal repositories.OrganizationMemberRemoval) repositories.OrganizationRemovalCheck {
	return func(current map[string]models.OrganizationRole, owners int) error {
		actorRole := current[removal.ActorID]
		if !authz.OrganizationAllowed(actorRole, authz.OrganizationMemberRemove) {
			return ErrPermissionDenied
		}
		role, ok := current[removal.UserID]
		if !ok {
			return repositories.ErrOrganizationMemberNotFound
		}
		if role == models.OrganizationRoleOwner {
			if err := checkOwnerRemoval(actorRole, owners); err != nil {
				return err
			}
		}
		if removal.UserID == removal.ActorID {
			return ErrOrganizationRemoveSelf
		}
		if _, ok := current[removal.TeamOwnerID]; !ok || removal.TeamOwnerID == removal.UserID {
			return ErrInvalidTeamOwner
		}
		return nil
	}
}

func checkOwnerRemoval(actorRole models.OrganizationRole, owners int) error {
	if actorRole != models.OrganizationRoleOwner {
		return ErrOrganizationOwnerOnly
	}
	if owners <= 1 {
		return ErrLastOrganizationOwner
	}
	return nil
}

// recordRemoval writes one event for the whole removal, including the
// invitations it revoked.
func (s *OrganizationMemberService) recordRemoval(
	ctx context.Context, removal repositories.OrganizationMemberRemoval, removed *models.RemovedOrganizationMember,
) {
	s.logger.Info("Organization member removed", "organization_id", removed.OrganizationID,
		"user_id", removed.UserID, "transferred_teams", len(removed.TransferredTeams),
		"api_access_revoked", removed.APIAccessRevoked)
	metadata := map[string]any{
		auditMetaTargetUserID: removed.UserID, auditMetaTargetEmail: removed.Email,
		auditMetaOldRole:     string(removed.Role),
		"api_access_revoked": removed.APIAccessRevoked,
		"deleted_api_keys":   removed.DeletedAPIKeys,
		"purge_after":        removed.PurgeAfter.UTC().Format(time.RFC3339),
	}
	if len(removed.TransferredTeams) > 0 {
		metadata["transferred_teams"] = removed.TransferredTeams
		metadata["new_team_owner_id"] = removal.TeamOwnerID
	}
	if len(removed.RevokedInvitationIDs) > 0 {
		metadata["revoked_invitation_ids"] = removed.RevokedInvitationIDs
	}
	audit.SafeRecord(ctx, s.audit, audit.Event{
		Operation: models.AuditOpOrganizationMemberRemoved, Actor: auditActorID(removal.ActorID),
		OrganizationID: removed.OrganizationID,
		ResourceType:   models.AuditResourceTypeOrganizationMember,
		ResourceID:     removed.UserID, ResourceName: removed.Email,
		Metadata: metadata,
	})
}

func (s *OrganizationMemberService) record(
	ctx context.Context, actorID string, changes []models.OrganizationRoleChange, trigger string,
) {
	for _, change := range changes {
		recordOrganizationRoleChange(ctx, s.audit, s.logger, change, auditActorID(actorID), trigger)
	}
}
