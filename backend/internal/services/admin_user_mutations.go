package services

import (
	"context"
	"errors"
	"fmt"
	"strings"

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

// ErrAdminDeleteBlocked is returned when the user owns shared teams. It carries
// the full blocker list so the client can tell the admin exactly which teams
// need a new owner first. NOTHING was deleted.
type ErrAdminDeleteBlocked struct {
	Blockers []models.AdminDeleteBlocker
}

// ErrAdminDeleteOrganizationOwner is returned when the user is the only owner of
// an organization. Nothing was deleted.
type ErrAdminDeleteOrganizationOwner struct{}

func (e *ErrAdminDeleteOrganizationOwner) Error() string {
	return "user is the only owner of the organization; make someone else an owner before deleting"
}

func (e *ErrAdminDeleteBlocked) Error() string {
	names := make([]string, 0, len(e.Blockers))
	for _, b := range e.Blockers {
		names = append(names, b.TeamName)
	}
	return fmt.Sprintf(
		"user owns shared team(s) (%s); give each a new owner or delete it before deleting the user",
		strings.Join(names, ", "),
	)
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
//  1. unknown id → ("", false, nil), which the handler maps to 404;
//  2. self-deletion → *ErrAdminDeleteSelf;
//  3. root (config-listed) instance admin → *ErrAdminDeleteInstanceAdmin;
//  4. already deleted or retired → *ErrAdminDeleteAlreadyDeleted;
//  5. owns shared teams → *ErrAdminDeleteBlocked;
//  6. only owner of an organization → *ErrAdminDeleteOrganizationOwner.
//
// Guards 4 to 6 are evaluated by the repository inside the delete
// transaction, so nothing can change between the check and the delete.
//
// Returns the deleted user's email alongside the outcome: afterwards the row no
// longer has it, so the caller's audit entry would otherwise be unable to name
// the account. (email, true, nil) when deleted; ("", false, nil) when there was
// no such user.
func (s *AdminService) DeleteUser(
	ctx context.Context, actingAdminID, targetID string, isInstanceAdmin InstanceAdminPredicate,
) (string, bool, error) {
	target, err := s.adminRepo.GetUserDetail(ctx, targetID)
	if err != nil {
		return "", false, err
	}
	if target == nil {
		return "", false, nil
	}

	if targetID == actingAdminID {
		return "", false, &ErrAdminDeleteSelf{}
	}
	if isProtectedRootAdmin(isInstanceAdmin, target) {
		return "", false, &ErrAdminDeleteInstanceAdmin{Email: target.Email}
	}

	blockers, found, err := s.adminRepo.DeleteUserIfUnblocked(ctx, targetID, func(keys []string) error {
		return deleteStoredObjects(ctx, s.store, keys)
	})
	switch {
	case errors.Is(err, repositories.ErrUserAlreadyDeleted):
		return "", false, &ErrAdminDeleteAlreadyDeleted{}
	case errors.Is(err, repositories.ErrOnlyOrganizationOwner):
		return "", false, &ErrAdminDeleteOrganizationOwner{}
	case err != nil:
		return "", false, err
	case len(blockers) > 0:
		return "", false, &ErrAdminDeleteBlocked{Blockers: blockers}
	case !found:
		return "", false, nil
	}
	return target.Email, true, nil
}
