package services

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/vibexp/vibexp/internal/models"
	"github.com/vibexp/vibexp/internal/repositories"
	"github.com/vibexp/vibexp/internal/services/audit"
)

// organizationDeletionDelay is how long a scheduled deletion can be cancelled.
const organizationDeletionDelay = 30 * 24 * time.Hour

// auditMetaPurgeAfter is the audit metadata key of a deletion's date.
const auditMetaPurgeAfter = "purge_after"

// Refusals of AdminOrganizationLifecycle.
var (
	// ErrDefaultOrganizationPermanent: the default organization can be neither
	// suspended nor deleted.
	ErrDefaultOrganizationPermanent = errors.New("the default organization cannot be suspended or deleted")
	ErrOrganizationNotSuspended     = errors.New("only a suspended organization can be deleted")
	// ErrOrganizationDeletionScheduled: cancel the deletion before reactivating.
	ErrOrganizationDeletionScheduled = errors.New("the organization's deletion is scheduled")
	// ErrOrganizationDeletionStarted: the date has passed, so parts may be gone.
	ErrOrganizationDeletionStarted = errors.New("the organization's deletion has started")
	// ErrOwnersNeedSuccessor: only a member can replace the owners at once.
	ErrOwnersNeedSuccessor = errors.New("the new owner is not an active member")
)

// AdminOrganizationLifecycle is how instance admins suspend, delete and re-own
// an organization (#1780). Every method returns
// repositories.ErrOrganizationNotFound for an unknown one, and a step that is
// already done changes and records nothing.
type AdminOrganizationLifecycle interface {
	// Suspend returns ErrDefaultOrganizationPermanent.
	Suspend(ctx context.Context, adminID, organizationID string) (*models.AdminOrganization, error)
	// Reactivate returns ErrOrganizationDeletionScheduled.
	Reactivate(ctx context.Context, adminID, organizationID string) (*models.AdminOrganization, error)
	// ScheduleDeletion returns ErrDefaultOrganizationPermanent or
	// ErrOrganizationNotSuspended.
	ScheduleDeletion(ctx context.Context, adminID, organizationID string) (*models.AdminOrganization, error)
	// CancelDeletion returns ErrOrganizationDeletionStarted.
	CancelDeletion(ctx context.Context, adminID, organizationID string) (*models.AdminOrganization, error)
	// AppointOwner makes an active member an owner and invites anybody else.
	// demoteOthers makes the current owners admins; it returns
	// ErrOwnersNeedSuccessor for an address that is not an active member's.
	// Returns *InviteesNotAllowedError for an address that cannot be invited.
	AppointOwner(
		ctx context.Context, adminID, organizationID, email string, demoteOthers bool,
	) (*AdminOrganizationOwnerAppointment, error)
}

// AdminOrganizationOwnerAppointment is the outcome of AppointOwner.
type AdminOrganizationOwnerAppointment struct {
	Organization models.AdminOrganization
	// Invitation is nil when a member became an owner.
	Invitation *models.OrganizationInvitation
}

// lifecycleOperations are the audit operations of one step: the instance-level
// one and the one in the organization's own log.
type lifecycleOperations struct {
	instance, own models.AuditOperation
}

// Suspend implements AdminOrganizationLifecycle.
func (s *AdminOrganizationService) Suspend(
	ctx context.Context, adminID, organizationID string,
) (*models.AdminOrganization, error) {
	return s.changeLifecycle(ctx, adminID, organizationID,
		lifecycleOperations{models.AuditOpAdminOrganizationSuspended, models.AuditOpOrganizationSuspended},
		func(state models.OrganizationLifecycle) (models.OrganizationLifecycle, error) {
			if state.IsDefault {
				return state, ErrDefaultOrganizationPermanent
			}
			state.Status = models.OrganizationStatusSuspended
			return state, nil
		})
}

// Reactivate implements AdminOrganizationLifecycle.
func (s *AdminOrganizationService) Reactivate(
	ctx context.Context, adminID, organizationID string,
) (*models.AdminOrganization, error) {
	return s.changeLifecycle(ctx, adminID, organizationID,
		lifecycleOperations{models.AuditOpAdminOrganizationReactivated, models.AuditOpOrganizationReactivated},
		func(state models.OrganizationLifecycle) (models.OrganizationLifecycle, error) {
			if state.PurgeAfter != nil {
				return state, ErrOrganizationDeletionScheduled
			}
			state.Status = models.OrganizationStatusActive
			return state, nil
		})
}

// ScheduleDeletion implements AdminOrganizationLifecycle.
func (s *AdminOrganizationService) ScheduleDeletion(
	ctx context.Context, adminID, organizationID string,
) (*models.AdminOrganization, error) {
	return s.changeLifecycle(ctx, adminID, organizationID,
		lifecycleOperations{models.AuditOpAdminOrganizationDeletionScheduled, models.AuditOpOrganizationDeletionScheduled},
		func(state models.OrganizationLifecycle) (models.OrganizationLifecycle, error) {
			switch {
			case state.IsDefault:
				return state, ErrDefaultOrganizationPermanent
			case state.Status != models.OrganizationStatusSuspended:
				return state, ErrOrganizationNotSuspended
			case state.PurgeAfter == nil:
				purgeAfter := state.Now.Add(organizationDeletionDelay)
				state.PurgeAfter = &purgeAfter
			}
			return state, nil
		})
}

// CancelDeletion implements AdminOrganizationLifecycle.
func (s *AdminOrganizationService) CancelDeletion(
	ctx context.Context, adminID, organizationID string,
) (*models.AdminOrganization, error) {
	return s.changeLifecycle(ctx, adminID, organizationID,
		lifecycleOperations{models.AuditOpAdminOrganizationDeletionCancelled, models.AuditOpOrganizationDeletionCancelled},
		func(state models.OrganizationLifecycle) (models.OrganizationLifecycle, error) {
			if state.PurgeAfter != nil && !state.Now.Before(*state.PurgeAfter) {
				return state, ErrOrganizationDeletionStarted
			}
			state.PurgeAfter = nil
			return state, nil
		})
}

// changeLifecycle applies change and, if it changed something, records it in
// both logs.
func (s *AdminOrganizationService) changeLifecycle(
	ctx context.Context, adminID, organizationID string, ops lifecycleOperations,
	change func(models.OrganizationLifecycle) (models.OrganizationLifecycle, error),
) (*models.AdminOrganization, error) {
	var after models.OrganizationLifecycle
	before, err := s.deps.Organizations.ChangeLifecycle(ctx, organizationID,
		func(state models.OrganizationLifecycle) (models.OrganizationLifecycle, error) {
			var err error
			after, err = change(state)
			return after, err
		})
	if err != nil {
		return nil, err
	}
	if before.Status != after.Status || before.PurgeAfter != after.PurgeAfter {
		metadata := map[string]any{}
		if after.PurgeAfter != nil {
			metadata[auditMetaPurgeAfter] = after.PurgeAfter.UTC().Format(time.RFC3339)
		}
		s.record(ctx, adminID, ops.instance, organizationID, before.Name, metadata)
		audit.SafeRecord(ctx, s.deps.Audit, audit.Event{
			Operation: ops.own, Actor: auditActorID(adminID), OrganizationID: organizationID,
			ResourceType: models.AuditResourceTypeOrganization, ResourceID: organizationID, ResourceName: before.Name,
			Metadata: metadata,
		})
	}
	return s.deps.Organizations.Get(ctx, organizationID)
}

// AppointOwner implements AdminOrganizationLifecycle.
func (s *AdminOrganizationService) AppointOwner(
	ctx context.Context, adminID, organizationID, email string, demoteOthers bool,
) (*AdminOrganizationOwnerAppointment, error) {
	organization, err := s.deps.Organizations.Get(ctx, organizationID)
	if err != nil {
		return nil, err
	}
	email = models.NormalizeEmail(email)
	invited := false
	var invitation *models.OrganizationInvitation

	err = s.promoteMember(ctx, adminID, organization, email, demoteOthers)
	if errors.Is(err, repositories.ErrOrganizationMemberNotFound) {
		if demoteOthers {
			return nil, ErrOwnersNeedSuccessor
		}
		invited = true
		invitation, err = s.inviteOwner(ctx, adminID, organization, email)
	}
	if err != nil {
		return nil, err
	}
	s.record(ctx, adminID, models.AuditOpAdminOrganizationOwnerAppointed, organizationID, organization.Name,
		map[string]any{auditMetaOwnerEmail: email, "invited": invited, "demoted_current_owners": demoteOthers})

	organization, err = s.deps.Organizations.Get(ctx, organizationID)
	if err != nil {
		return nil, err
	}
	return &AdminOrganizationOwnerAppointment{Organization: *organization, Invitation: invitation}, nil
}

// promoteMember makes the active member with this address an owner. Returns
// repositories.ErrOrganizationMemberNotFound when there is none.
func (s *AdminOrganizationService) promoteMember(
	ctx context.Context, adminID string, organization *models.AdminOrganization, email string, demoteOthers bool,
) error {
	user, err := s.deps.Users.GetByEmail(ctx, email)
	if errors.Is(err, repositories.ErrUserNotFound) {
		return repositories.ErrOrganizationMemberNotFound
	}
	if err != nil {
		return fmt.Errorf("look up a new owner: %w", err)
	}
	userIDs := []string{user.ID}
	if demoteOthers {
		for _, owner := range organization.Owners {
			if owner.UserID != user.ID {
				userIDs = append(userIDs, owner.UserID)
			}
		}
	}
	changes, err := s.deps.Members.UpdateMemberRoles(ctx, organization.ID, userIDs,
		func(current map[string]models.OrganizationRole, _ int) (map[string]models.OrganizationRole, error) {
			return ownerReplacement(current, user.ID)
		})
	if err != nil {
		return err
	}
	for _, change := range changes {
		recordOrganizationRoleChange(ctx, s.deps.Audit, s.deps.Logger, change, auditActorID(adminID),
			organizationRoleTriggerOwnerAppointed)
	}
	return nil
}

// ownerReplacement makes userID an owner and the other owners in current admins.
func ownerReplacement(
	current map[string]models.OrganizationRole, userID string,
) (map[string]models.OrganizationRole, error) {
	if _, isMember := current[userID]; !isMember {
		return nil, repositories.ErrOrganizationMemberNotFound
	}
	roles := make(map[string]models.OrganizationRole, len(current))
	for id, role := range current {
		if role == models.OrganizationRoleOwner {
			roles[id] = models.OrganizationRoleAdmin
		}
	}
	roles[userID] = models.OrganizationRoleOwner
	return roles, nil
}

// inviteOwner invites an address as an owner, in place of any invitation it has.
func (s *AdminOrganizationService) inviteOwner(
	ctx context.Context, adminID string, organization *models.AdminOrganization, email string,
) (*models.OrganizationInvitation, error) {
	rejected, err := inviteesOutsideAllowlist(ctx, s.deps.Allowlist, []string{email})
	if err != nil {
		return nil, err
	}
	if len(rejected) > 0 {
		return nil, &InviteesNotAllowedError{Emails: rejected}
	}
	token, err := newInvitationToken()
	if err != nil {
		return nil, err
	}
	invitation := &models.OrganizationInvitation{
		InviterID: adminID, InviteeEmail: email, Role: models.OrganizationRoleOwner,
		Token: token, ExpiresAt: time.Now().Add(organizationInvitationLifetime),
	}
	replaced, err := s.deps.Organizations.CreateOwnerInvitation(ctx, organization.ID, invitation)
	if err != nil {
		return nil, err
	}
	for _, old := range replaced {
		audit.SafeRecord(ctx, s.deps.Audit, organizationInvitationEvent(
			adminID, old, models.AuditOpOrganizationInviteRevoked, organizationInviteTriggerReplaced))
	}
	audit.SafeRecord(ctx, s.deps.Audit,
		organizationInvitationEvent(adminID, invitation, models.AuditOpOrganizationInviteSent, ""))
	s.sendOwnerInvitation(ctx, adminID, organization.Name, invitation)
	return invitation, nil
}
