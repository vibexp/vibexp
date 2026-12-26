package services

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"

	"github.com/vibexp/vibexp/internal/models"
	"github.com/vibexp/vibexp/internal/repositories"
	"github.com/vibexp/vibexp/internal/services/audit"
)

// Organization roles that follow from being an instance admin (#1731, epic
// #1725). Root admins are listed in config.yaml, which a migration cannot read,
// so the server assigns them:
//
//   - at boot, when the default organization has no owner, every instance admin
//     becomes one (SeedDefaultOrganizationOwners);
//   - while the instance has one organization, a verified root admin becomes an
//     owner of it when they sign in, which covers an account that did not exist
//     at boot (AssignRootAdminOwner);
//   - while the instance has one organization, whoever is made an instance
//     admin later becomes an admin of it (PromoteInstanceAdmin).
//
// The first two assign a member once ever, so a later demotion stands. Losing
// instance admin does not change the organization role.
//
// Once the instance holds a second organization, becoming an instance admin
// gives no role in any of them (epic #1729, decision 6; #1783): the instance and
// its organizations are administered by different people then. Only the boot
// seed stays, for a default organization that has no owner at all.

// Why a role was assigned: the audit metadata's trigger.
const (
	organizationRoleTriggerBoot          = "boot"
	organizationRoleTriggerRootAdmin     = "root_admin_account"
	organizationRoleTriggerInstanceAdmin = "instance_admin_granted"
	// organizationRoleTriggerOwnerAppointed is an instance admin appointing or
	// replacing an owner (#1780).
	organizationRoleTriggerOwnerAppointed = "owner_appointed"
)

// OrganizationRoleService assigns those roles and audits each change. Its
// methods log failures instead of returning them, because none may fail the
// boot, sign-in or grant it belongs to. A nil service does nothing.
type OrganizationRoleService struct {
	organizations repositories.OrganizationRepository
	audit         audit.Recorder
	logger        *slog.Logger
}

// NewOrganizationRoleService creates the service; a nil recorder audits nothing.
func NewOrganizationRoleService(
	organizations repositories.OrganizationRepository, recorder audit.Recorder, logger *slog.Logger,
) *OrganizationRoleService {
	return &OrganizationRoleService{organizations: organizations, audit: recorder, logger: logger}
}

// InstanceAdminSources is where the current instance admins are read from.
type InstanceAdminSources struct {
	Admins         InstanceAdminResolver
	Users          repositories.UserRepository
	Grants         repositories.InstanceAdminRepository
	ProviderAdmins repositories.InstanceProviderAdminRepository
}

// SeedDefaultOrganizationOwners makes every current instance admin an owner of
// the default organization if it has no owner. All are assigned in one
// statement, after every source was read, so a failure assigns nobody and the
// next boot tries again.
func (s *OrganizationRoleService) SeedDefaultOrganizationOwners(ctx context.Context, sources InstanceAdminSources) {
	if s == nil {
		return
	}
	if err := s.seedOwners(ctx, sources); err != nil {
		s.logger.Error("Could not make the instance admins owners of the default organization; "+
			"the next start tries again", "error", err)
	}
}

func (s *OrganizationRoleService) seedOwners(ctx context.Context, sources InstanceAdminSources) error {
	organization, err := s.organizations.GetDefault(ctx)
	if err != nil {
		return err
	}
	members, err := s.organizations.ListMembers(ctx, organization.ID)
	if err != nil {
		return err
	}
	if slices.ContainsFunc(members, func(m models.OrganizationMember) bool {
		return m.Role == models.OrganizationRoleOwner
	}) {
		return nil
	}
	userIDs, err := sources.currentAdminIDs(ctx)
	if err != nil {
		return err
	}
	return s.assignOwners(ctx, organization.ID, userIDs, organizationRoleTriggerBoot)
}

// currentAdminIDs returns the users who are instance admins right now, by any
// of the three sources.
func (src InstanceAdminSources) currentAdminIDs(ctx context.Context) ([]string, error) {
	candidates, err := src.candidates(ctx)
	if err != nil {
		return nil, err
	}
	// The resolver has the last word: an unverified root address or a suspended
	// account is listed but holds no admin power.
	admins := make([]string, 0, len(candidates))
	for id, user := range candidates {
		isAdmin, err := src.Admins.IsInstanceAdmin(ctx, user)
		if err != nil {
			return nil, err
		}
		if isAdmin {
			admins = append(admins, id)
		}
	}
	slices.Sort(admins)
	return admins, nil
}

// candidates returns the accounts that root config, a DB grant or a provider
// names as instance admin, by user ID.
func (src InstanceAdminSources) candidates(ctx context.Context) (map[string]*models.User, error) {
	users := map[string]*models.User{}
	add := func(user *models.User, err error) error {
		if errors.Is(err, repositories.ErrUserNotFound) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("failed to look up an instance admin: %w", err)
		}
		users[user.ID] = user
		return nil
	}

	for _, email := range src.Admins.RootAdminEmails() {
		if err := add(src.Users.GetByEmail(ctx, email)); err != nil {
			return nil, err
		}
	}
	grants, err := src.Grants.List(ctx)
	if err != nil {
		return nil, err
	}
	for _, grant := range grants {
		if err = add(src.Users.GetByID(ctx, grant.UserID)); err != nil {
			return nil, err
		}
	}
	sourced, err := src.ProviderAdmins.List(ctx)
	if err != nil {
		return nil, err
	}
	for _, admin := range sourced {
		if err = add(src.Users.GetByID(ctx, admin.UserID)); err != nil {
			return nil, err
		}
	}
	return users, nil
}

// AssignRootAdminOwner makes a verified root admin an owner of the default
// organization, once, while the instance has exactly one organization. The
// caller has checked that the user is one
// (InstanceAdminResolver.IsVerifiedRootAdmin).
func (s *OrganizationRoleService) AssignRootAdminOwner(ctx context.Context, user *models.User) {
	if s == nil || user == nil {
		return
	}
	if err := s.assignRootAdminOwner(ctx, user.ID); err != nil {
		s.logger.Error("Could not make a root instance admin an owner of the default organization; "+
			"their next sign-in tries again", "user_id", user.ID, "error", err)
	}
}

func (s *OrganizationRoleService) assignRootAdminOwner(ctx context.Context, userID string) error {
	count, err := s.organizations.Count(ctx)
	if err != nil || count != 1 {
		return err
	}
	organization, err := s.organizations.GetDefault(ctx)
	if err != nil {
		return err
	}
	return s.assignOwners(ctx, organization.ID, []string{userID}, organizationRoleTriggerRootAdmin)
}

func (s *OrganizationRoleService) assignOwners(
	ctx context.Context, organizationID string, userIDs []string, trigger string,
) error {
	if len(userIDs) == 0 {
		return nil
	}
	changes, err := s.organizations.AssignOwnersOnce(ctx, organizationID, userIDs)
	if err != nil {
		return err
	}
	for _, change := range changes {
		s.record(ctx, change, &audit.Actor{Type: models.AuditActorSystem}, trigger)
	}
	return nil
}

// PromoteInstanceAdmin makes a user who was just made an instance admin an
// admin of the organization, while the instance has exactly one. An owner stays
// an owner. A nil actor is read from ctx.
func (s *OrganizationRoleService) PromoteInstanceAdmin(ctx context.Context, userID string, actor *audit.Actor) {
	if s == nil {
		return
	}
	if err := s.promote(ctx, userID, actor); err != nil {
		s.logger.Error("Could not make a new instance admin an admin of the organization",
			"user_id", userID, "error", err)
	}
}

func (s *OrganizationRoleService) promote(ctx context.Context, userID string, actor *audit.Actor) error {
	count, err := s.organizations.Count(ctx)
	if err != nil || count != 1 {
		return err
	}
	organization, err := s.organizations.GetDefault(ctx)
	if err != nil {
		return err
	}
	change, err := s.organizations.PromoteMemberToAdmin(ctx, organization.ID, userID)
	if err != nil {
		return err
	}
	s.record(ctx, *change, actor, organizationRoleTriggerInstanceAdmin)
	return nil
}

// record logs and audits one role change.
func (s *OrganizationRoleService) record(
	ctx context.Context, change models.OrganizationRoleChange, actor *audit.Actor, trigger string,
) {
	recordOrganizationRoleChange(ctx, s.audit, s.logger, change, actor, trigger)
}

// recordOrganizationRoleChange logs and audits one role change; a write that
// left the role as it was is not a change. The trigger is empty when the actor
// asked for exactly this change.
func recordOrganizationRoleChange(
	ctx context.Context, recorder audit.Recorder, logger *slog.Logger,
	change models.OrganizationRoleChange, actor *audit.Actor, trigger string,
) {
	if !change.Changed() {
		return
	}
	logger.Info("Organization role assigned", "organization_id", change.OrganizationID,
		"user_id", change.UserID, "old_role", change.OldRole, "new_role", change.NewRole, "trigger", trigger)
	metadata := map[string]any{
		auditMetaTargetUserID: change.UserID, auditMetaTargetEmail: change.Email,
		auditMetaOldRole: string(change.OldRole), auditMetaNewRole: string(change.NewRole),
	}
	if trigger != "" {
		metadata[auditMetaTrigger] = trigger
	}
	audit.SafeRecord(ctx, recorder, audit.Event{
		Operation: models.AuditOpOrganizationMemberRoleChanged, Actor: actor,
		OrganizationID: change.OrganizationID,
		ResourceType:   models.AuditResourceTypeOrganizationMember,
		ResourceID:     change.UserID, ResourceName: change.Email,
		Metadata: metadata,
	})
}
