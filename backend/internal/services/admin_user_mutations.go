package services

import (
	"context"
	"errors"
	"fmt"

	"github.com/vibexp/vibexp/internal/models"
	"github.com/vibexp/vibexp/internal/repositories"
)

// Admin user edit + guarded delete (#455).
//
// Deleting a user ends the account but keeps its row, without personal data, so
// that what the user created in shared teams stays (#1912). It cannot be undone.

// ErrAdminDeleteSelf is returned when an admin targets their own account.
type ErrAdminDeleteSelf struct{}

func (e *ErrAdminDeleteSelf) Error() string {
	return "an instance admin cannot delete their own account"
}

// ErrAdminDeleteInstanceAdmin is returned when the target is a ROOT
// (config-listed) instance admin. A DB-granted admin can be deleted.
type ErrAdminDeleteInstanceAdmin struct {
	Email string
}

func (e *ErrAdminDeleteInstanceAdmin) Error() string {
	return fmt.Sprintf("%s is a configured instance admin and cannot be deleted", e.Email)
}

// ErrAdminDeleteAlreadyDeleted is returned when the account was deleted or
// retired before. Nothing was changed.
type ErrAdminDeleteAlreadyDeleted struct{}

func (e *ErrAdminDeleteAlreadyDeleted) Error() string {
	return "this account is already deleted"
}

// ErrAdminDeleteOrganizationOwner is returned when the user is the only owner of
// an organization. Nothing was deleted.
type ErrAdminDeleteOrganizationOwner struct{}

func (e *ErrAdminDeleteOrganizationOwner) Error() string {
	return "user is the only owner of an organization; make someone else an owner before deleting"
}

// ErrAdminDeleteNoTeamOwner is returned when the user owns a shared team in an
// organization that has no other owner or admin to take it. Nothing was
// deleted. It names neither the team nor the organization: who administers the
// instance does not read what an organization holds (#1783).
type ErrAdminDeleteNoTeamOwner struct{}

func (e *ErrAdminDeleteNoTeamOwner) Error() string {
	return "user owns a shared team in an organization that has no other owner or admin to take it; " +
		"the organization has to name one before the user can be deleted"
}

// AdminDeletedUser is an account an instance admin deleted.
type AdminDeletedUser struct {
	// Email is the address the account had: afterwards the row no longer has
	// it, so the caller's audit entry would otherwise be unable to name it.
	Email string
	// Handovers are the shared teams that passed to another member of their
	// organization, for the audit log of each organization.
	Handovers []models.AccountTeamHandover
}

// UpdateUserName changes the only field an instance admin may edit and returns
// the refreshed detail. (nil, nil) means no such user — the handler 404s. A
// deleted account is refused with *ErrAdminAccountRetired.
func (s *AdminService) UpdateUserName(
	ctx context.Context, targetID, name string,
) (*models.AdminUserDetail, error) {
	updated, err := s.adminRepo.UpdateUserName(ctx, targetID, name)
	if err != nil {
		return nil, err
	}
	detail, err := s.adminRepo.GetUserDetail(ctx, targetID)
	if err != nil {
		return nil, err
	}
	if !updated && detail != nil {
		return nil, &ErrAdminAccountRetired{}
	}
	return detail, nil
}

// DeleteUser ends a user's account after these guards, in order:
//
//  1. unknown id → (nil, nil), which the handler maps to 404;
//  2. self-deletion → *ErrAdminDeleteSelf;
//  3. root (config-listed) instance admin → *ErrAdminDeleteInstanceAdmin;
//  4. only owner of an organization → *ErrAdminDeleteOrganizationOwner;
//  5. already deleted or retired → *ErrAdminDeleteAlreadyDeleted;
//  6. owner of a shared team nobody else of its organization can take →
//     *ErrAdminDeleteNoTeamOwner.
//
// Guards 4 to 6 are evaluated by the repository inside the delete
// transaction, so nothing can change between the check and the delete.
//
// The shared teams the user owns are no guard (#1783): they pass to another
// member of their organization, and the result lists them for the audit log.
func (s *AdminService) DeleteUser(
	ctx context.Context, actingAdminID, targetID string, isInstanceAdmin InstanceAdminPredicate,
) (*AdminDeletedUser, error) {
	target, err := s.adminRepo.GetUserDetail(ctx, targetID)
	if err != nil {
		return nil, err
	}
	if target == nil {
		return nil, nil
	}

	if targetID == actingAdminID {
		return nil, &ErrAdminDeleteSelf{}
	}
	if isProtectedRootAdmin(isInstanceAdmin, target) {
		return nil, &ErrAdminDeleteInstanceAdmin{Email: target.Email}
	}

	handovers, found, err := s.adminRepo.DeleteUserIfUnblocked(ctx, targetID, func(keys []string) error {
		return deleteStoredObjects(ctx, s.store, keys)
	})
	switch {
	case errors.Is(err, repositories.ErrUserAlreadyDeleted):
		return nil, &ErrAdminDeleteAlreadyDeleted{}
	case errors.Is(err, repositories.ErrOnlyOrganizationOwner):
		return nil, &ErrAdminDeleteOrganizationOwner{}
	case errors.Is(err, repositories.ErrNoOrganizationTeamOwner):
		return nil, &ErrAdminDeleteNoTeamOwner{}
	case err != nil:
		return nil, err
	case !found:
		return nil, nil
	}
	return &AdminDeletedUser{Email: target.Email, Handovers: handovers}, nil
}
