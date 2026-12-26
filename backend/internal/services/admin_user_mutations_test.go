package services

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/vibexp/vibexp/internal/models"
	"github.com/vibexp/vibexp/internal/repositories"
	repomocks "github.com/vibexp/vibexp/internal/repositories/mocks"
)

const (
	deleteActingAdmin = "admin-1"
	deleteTarget      = "user-2"
)

// deleteTargetDetail builds the target fixture. Only the email varies across
// cases — the id is always the shared deleteTarget constant.
func deleteTargetDetail(email string) *models.AdminUserDetail {
	return &models.AdminUserDetail{ID: deleteTarget, Email: email, Status: models.UserStatusActive}
}

func TestUpdateUserName_Success(t *testing.T) {
	repo := repomocks.NewMockAdminRepository(t)
	repo.On("UpdateUserName", mock.Anything, deleteTarget, "Renamed").Return(true, nil)
	repo.On("GetUserDetail", mock.Anything, deleteTarget).
		Return(&models.AdminUserDetail{ID: deleteTarget, Name: "Renamed"}, nil)

	got, err := newReadOnlyAdminService(repo).UpdateUserName(context.Background(), deleteTarget, "Renamed")
	require.NoError(t, err)
	require.NotNil(t, got)
	assert.Equal(t, "Renamed", got.Name)
}

func TestUpdateUserName_UnknownTarget(t *testing.T) {
	repo := repomocks.NewMockAdminRepository(t)
	repo.On("UpdateUserName", mock.Anything, deleteTarget, "Renamed").Return(false, nil)
	repo.On("GetUserDetail", mock.Anything, deleteTarget).Return(nil, nil)

	got, err := newReadOnlyAdminService(repo).UpdateUserName(context.Background(), deleteTarget, "Renamed")
	require.NoError(t, err)
	assert.Nil(t, got)
}

func TestUpdateUserName_DeletedAccount(t *testing.T) {
	repo := repomocks.NewMockAdminRepository(t)
	repo.On("UpdateUserName", mock.Anything, deleteTarget, "Renamed").Return(false, nil)
	repo.On("GetUserDetail", mock.Anything, deleteTarget).Return(&models.AdminUserDetail{}, nil)

	_, err := newReadOnlyAdminService(repo).UpdateUserName(context.Background(), deleteTarget, "Renamed")
	var retiredErr *ErrAdminAccountRetired
	require.ErrorAs(t, err, &retiredErr)
}

func TestUpdateUserName_RepositoryError(t *testing.T) {
	repo := repomocks.NewMockAdminRepository(t)
	repo.On("UpdateUserName", mock.Anything, deleteTarget, "Renamed").
		Return(false, errors.New("boom"))

	_, err := newReadOnlyAdminService(repo).UpdateUserName(context.Background(), deleteTarget, "Renamed")
	require.Error(t, err)
}

// TestDeleteUser_Success is the allowed path.
func TestDeleteUser_Success(t *testing.T) {
	repo := repomocks.NewMockAdminRepository(t)
	repo.On("GetUserDetail", mock.Anything, deleteTarget).
		Return(deleteTargetDetail("target@example.com"), nil)
	repo.On("DeleteUserIfUnblocked", mock.Anything, deleteTarget, mock.Anything).Return(nil, true, nil)

	deleted, err := newReadOnlyAdminService(repo).DeleteUser(
		context.Background(), deleteActingAdmin, deleteTarget, noInstanceAdmins,
	)
	require.NoError(t, err)
	require.NotNil(t, deleted)
	// The email must come back so the caller can name the account in its audit
	// row — after the delete the account no longer has it.
	assert.Equal(t, "target@example.com", deleted.Email)
}

// The stored attachments of the private workspace go with it, and a store that
// fails stops the delete.
func TestDeleteUser_DeletesTheStoredAttachments(t *testing.T) {
	for name, fails := range map[string]bool{"deleted": false, "store fails": true} {
		t.Run(name, func(t *testing.T) {
			repo := repomocks.NewMockAdminRepository(t)
			repo.On("GetUserDetail", mock.Anything, deleteTarget).
				Return(deleteTargetDetail("target@example.com"), nil)
			var deleteErr error
			repo.EXPECT().DeleteUserIfUnblocked(mock.Anything, deleteTarget, mock.Anything).
				Run(func(_ context.Context, _ string, deleteObjects func([]string) error) {
					deleteErr = deleteObjects([]string{"key-1"})
				}).
				Return(nil, true, nil)
			store := &purgeObjectStore{fail: map[string]bool{"key-1": fails}}
			svc := NewAdminService(repo, nil, nil, nil, WithAdminObjectStore(store))

			_, err := svc.DeleteUser(context.Background(), deleteActingAdmin, deleteTarget, noInstanceAdmins)

			require.NoError(t, err)
			if fails {
				require.Error(t, deleteErr)
				return
			}
			require.NoError(t, deleteErr)
			assert.Equal(t, []string{"key-1"}, store.deleted)
		})
	}
}

func TestDeleteUser_AlreadyDeleted(t *testing.T) {
	repo := repomocks.NewMockAdminRepository(t)
	repo.On("GetUserDetail", mock.Anything, deleteTarget).
		Return(deleteTargetDetail("deleted-1@deleted.invalid"), nil)
	repo.On("DeleteUserIfUnblocked", mock.Anything, deleteTarget, mock.Anything).
		Return(nil, true, repositories.ErrUserAlreadyDeleted)

	deleted, err := newReadOnlyAdminService(repo).DeleteUser(
		context.Background(), deleteActingAdmin, deleteTarget, noInstanceAdmins,
	)

	assert.Nil(t, deleted)
	var deletedErr *ErrAdminDeleteAlreadyDeleted
	require.ErrorAs(t, err, &deletedErr)
}

// TestDeleteUser_LockoutGuardsNeverReachTheRepository is the load-bearing test
// for the epic's only destructive endpoint.
//
// DeleteUserIfUnblocked has NO expectation here. Because the repository is a
// strict mock, a guard that stopped short-circuiting would call it and fail the
// test — rather than quietly deleting the account and, via
// teams_owner_id_fkey ON DELETE CASCADE, every team the user owns.
func TestDeleteUser_LockoutGuardsNeverReachTheRepository(t *testing.T) {
	tests := []struct {
		name      string
		actingID  string
		target    *models.AdminUserDetail
		predicate InstanceAdminPredicate
		assertErr func(*testing.T, error)
	}{
		{
			name:      "acting admin cannot delete themselves",
			actingID:  deleteTarget,
			target:    deleteTargetDetail("me@example.com"),
			predicate: noInstanceAdmins,
			assertErr: func(t *testing.T, err error) {
				var e *ErrAdminDeleteSelf
				require.ErrorAs(t, err, &e)
			},
		},
		{
			name:      "config-listed instance admin cannot be deleted",
			actingID:  deleteActingAdmin,
			target:    verifiedSuspensionTarget(deleteTarget, "root@example.com", models.UserStatusActive),
			predicate: rootAdminPredicate(),
			assertErr: func(t *testing.T, err error) {
				var e *ErrAdminDeleteInstanceAdmin
				require.ErrorAs(t, err, &e)
				assert.Equal(t, "root@example.com", e.Email)
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			repo := repomocks.NewMockAdminRepository(t)
			repo.On("GetUserDetail", mock.Anything, deleteTarget).Return(tc.target, nil)

			deleted, err := newReadOnlyAdminService(repo).DeleteUser(
				context.Background(), tc.actingID, deleteTarget, tc.predicate,
			)
			assert.Nil(t, deleted)
			tc.assertErr(t, err)
		})
	}
}

// The shared teams the user owned are no reason to refuse (#1783): the
// repository passes them on, and the service hands the list to the caller for
// the audit log of each organization.
func TestDeleteUser_ReturnsTheTeamsThatChangedOwner(t *testing.T) {
	handovers := []models.AccountTeamHandover{{
		OrganizationID: "org-1", NewOwnerID: "owner-2",
		Teams: []models.TransferredTeam{{ID: "t1", Name: "Acme Engineering"}, {ID: "t2", Name: "Beta Squad"}},
	}}
	repo := repomocks.NewMockAdminRepository(t)
	repo.On("GetUserDetail", mock.Anything, deleteTarget).
		Return(deleteTargetDetail("target@example.com"), nil)
	repo.On("DeleteUserIfUnblocked", mock.Anything, deleteTarget, mock.Anything).Return(handovers, true, nil)

	deleted, err := newReadOnlyAdminService(repo).DeleteUser(
		context.Background(), deleteActingAdmin, deleteTarget, noInstanceAdmins,
	)

	require.NoError(t, err)
	require.NotNil(t, deleted)
	assert.Equal(t, "target@example.com", deleted.Email)
	assert.Equal(t, handovers, deleted.Handovers)
}

// A team nobody else of its organization can take stops the delete, and the
// refusal names neither the team nor the organization.
func TestDeleteUser_NobodyToTakeATeam(t *testing.T) {
	repo := repomocks.NewMockAdminRepository(t)
	repo.On("GetUserDetail", mock.Anything, deleteTarget).
		Return(deleteTargetDetail("target@example.com"), nil)
	repo.On("DeleteUserIfUnblocked", mock.Anything, deleteTarget, mock.Anything).
		Return(nil, false, repositories.ErrNoOrganizationTeamOwner)

	deleted, err := newReadOnlyAdminService(repo).DeleteUser(
		context.Background(), deleteActingAdmin, deleteTarget, noInstanceAdmins,
	)

	assert.Nil(t, deleted, "a refused delete reports that nothing was deleted")
	var teamErr *ErrAdminDeleteNoTeamOwner
	require.ErrorAs(t, err, &teamErr)
	assert.Contains(t, teamErr.Error(), "no other owner or admin")
}

func TestDeleteUser_OnlyOrganizationOwner(t *testing.T) {
	repo := repomocks.NewMockAdminRepository(t)
	repo.On("GetUserDetail", mock.Anything, deleteTarget).
		Return(deleteTargetDetail("target@example.com"), nil)
	repo.On("DeleteUserIfUnblocked", mock.Anything, deleteTarget, mock.Anything).
		Return(nil, false, repositories.ErrOnlyOrganizationOwner)

	deleted, err := newReadOnlyAdminService(repo).DeleteUser(
		context.Background(), deleteActingAdmin, deleteTarget, noInstanceAdmins,
	)
	assert.Nil(t, deleted)
	var ownerErr *ErrAdminDeleteOrganizationOwner
	require.ErrorAs(t, err, &ownerErr)
}

// TestDeleteUser_UnverifiedRootAddressIsNotProtected pins #1467: an
// unverified account at a root admin's address can be deleted like any user.
func TestDeleteUser_UnverifiedRootAddressIsNotProtected(t *testing.T) {
	repo := repomocks.NewMockAdminRepository(t)
	repo.On("GetUserDetail", mock.Anything, deleteTarget).
		Return(deleteTargetDetail("root@example.com"), nil)
	repo.On("DeleteUserIfUnblocked", mock.Anything, deleteTarget, mock.Anything).Return(nil, true, nil)

	deleted, err := newReadOnlyAdminService(repo).DeleteUser(
		context.Background(), deleteActingAdmin, deleteTarget, rootAdminPredicate(),
	)
	require.NoError(t, err)
	require.NotNil(t, deleted)
	assert.Equal(t, "root@example.com", deleted.Email)
}

// TestDeleteUser_UnknownTarget returns (false, nil) so the handler 404s, both
// when the pre-read finds nothing and when the row vanishes before the delete.
func TestDeleteUser_UnknownTarget(t *testing.T) {
	t.Run("absent at the pre-read", func(t *testing.T) {
		repo := repomocks.NewMockAdminRepository(t)
		repo.On("GetUserDetail", mock.Anything, deleteTarget).Return(nil, nil)

		deleted, err := newReadOnlyAdminService(repo).DeleteUser(
			context.Background(), deleteActingAdmin, deleteTarget, noInstanceAdmins,
		)
		require.NoError(t, err)
		assert.Nil(t, deleted)
	})

	t.Run("vanished before the delete", func(t *testing.T) {
		repo := repomocks.NewMockAdminRepository(t)
		repo.On("GetUserDetail", mock.Anything, deleteTarget).
			Return(deleteTargetDetail("t@example.com"), nil)
		repo.On("DeleteUserIfUnblocked", mock.Anything, deleteTarget, mock.Anything).Return(nil, false, nil)

		deleted, err := newReadOnlyAdminService(repo).DeleteUser(
			context.Background(), deleteActingAdmin, deleteTarget, noInstanceAdmins,
		)
		require.NoError(t, err)
		assert.Nil(t, deleted)
	})
}

// TestDeleteUser_NilPredicateStillGuardsSelf: a missing predicate degrades to
// "no config-admin protection" rather than panicking, and the self-guard is
// independent of it.
func TestDeleteUser_NilPredicateStillGuardsSelf(t *testing.T) {
	repo := repomocks.NewMockAdminRepository(t)
	repo.On("GetUserDetail", mock.Anything, deleteTarget).
		Return(deleteTargetDetail("me@example.com"), nil)

	_, err := newReadOnlyAdminService(repo).DeleteUser(
		context.Background(), deleteTarget, deleteTarget, nil,
	)
	var e *ErrAdminDeleteSelf
	require.ErrorAs(t, err, &e)
}

// TestDeleteUser_RepositoryErrors propagate rather than being reported as a
// successful delete.
func TestDeleteUser_RepositoryErrors(t *testing.T) {
	t.Run("pre-read fails", func(t *testing.T) {
		repo := repomocks.NewMockAdminRepository(t)
		repo.On("GetUserDetail", mock.Anything, deleteTarget).Return(nil, errors.New("boom"))

		deleted, err := newReadOnlyAdminService(repo).DeleteUser(
			context.Background(), deleteActingAdmin, deleteTarget, noInstanceAdmins,
		)
		require.Error(t, err)
		assert.Nil(t, deleted)
	})

	t.Run("delete fails", func(t *testing.T) {
		repo := repomocks.NewMockAdminRepository(t)
		repo.On("GetUserDetail", mock.Anything, deleteTarget).
			Return(deleteTargetDetail("t@example.com"), nil)
		repo.On("DeleteUserIfUnblocked", mock.Anything, deleteTarget, mock.Anything).
			Return(nil, false, errors.New("serialization failure"))

		deleted, err := newReadOnlyAdminService(repo).DeleteUser(
			context.Background(), deleteActingAdmin, deleteTarget, noInstanceAdmins,
		)
		require.Error(t, err)
		assert.Nil(t, deleted)
	})
}

// TestDeleteGuardErrorMessages pins the refusal messages: each becomes the 409
// detail an operator reads, so they must say WHY the delete was refused.
func TestDeleteGuardErrorMessages(t *testing.T) {
	selfErr := &ErrAdminDeleteSelf{}
	assert.Contains(t, selfErr.Error(), "cannot delete their own account")

	adminErr := &ErrAdminDeleteInstanceAdmin{Email: "root@example.com"}
	assert.Contains(t, adminErr.Error(), "root@example.com")
	assert.Contains(t, adminErr.Error(), "configured instance admin")

	// What an organization holds is not for whoever administers the instance:
	// these two say what stands in the way without a name.
	assert.Contains(t, (&ErrAdminDeleteOrganizationOwner{}).Error(), "only owner of an organization")
	assert.Contains(t, (&ErrAdminDeleteNoTeamOwner{}).Error(), "no other owner or admin")
}
