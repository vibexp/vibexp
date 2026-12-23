package services

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/vibexp/vibexp/internal/logging/logtest"
	"github.com/vibexp/vibexp/internal/models"
	"github.com/vibexp/vibexp/internal/repositories/mocks"
)

// purgeAdmins answers the instance admin checks of the account purge: root
// lists root emails, admin the users holding a grant, failing the users whose
// check errors. The rest of the interface is not used.
type purgeAdmins struct {
	InstanceAdminResolver
	root, admin, failing map[string]bool
}

func (a *purgeAdmins) IsRootAdmin(email string) bool { return a.root[email] }

func (a *purgeAdmins) IsInstanceAdmin(_ context.Context, user *models.User) (bool, error) {
	if a.failing[user.ID] {
		return false, errors.New("grants unreadable")
	}
	return a.admin[user.ID], nil
}

// accountPurgeFixture is an AccountPurgeService over a repository fake holding
// due accounts.
type accountPurgeFixture struct {
	repo   *mocks.MockAccountPurgeRepository
	admins *purgeAdmins
	audit  *auditEvents
	logs   *logtest.Recorder
	svc    *AccountPurgeService
	// due lists the accounts in order; stale ones are no longer due when
	// RetireAccount checks again, broken ones fail.
	order          []string
	due            map[string]bool
	stale, broken  map[string]bool
	withoutMembers int
}

func newAccountPurgeFixture(t *testing.T) *accountPurgeFixture {
	t.Helper()
	f := &accountPurgeFixture{
		repo:   mocks.NewMockAccountPurgeRepository(t),
		admins: &purgeAdmins{root: map[string]bool{}, admin: map[string]bool{}, failing: map[string]bool{}},
		audit:  &auditEvents{}, due: map[string]bool{}, stale: map[string]bool{}, broken: map[string]bool{},
	}
	logger, logs := logtest.New()
	f.logs = logs
	f.svc = NewAccountPurgeService(f.repo, f.admins, f.audit, logger)
	return f
}

// loggedMessage reports whether a log entry's message contains text.
func loggedMessage(logs *logtest.Recorder, text string) bool {
	for _, e := range logs.AllEntries() {
		if strings.Contains(e.Message, text) {
			return true
		}
	}
	return false
}

func (f *accountPurgeFixture) add(ids ...string) {
	for _, id := range ids {
		f.due[id] = true
		f.order = append(f.order, id)
	}
}

func (f *accountPurgeFixture) expectLock(acquired bool) {
	f.repo.EXPECT().TryAccountPurgeLock(mock.Anything).Return(acquired, func() error { return nil }, nil).Once()
}

func (f *accountPurgeFixture) expectWork(t *testing.T) {
	t.Helper()
	f.repo.EXPECT().CountAccountsWithoutMembership(mock.Anything).RunAndReturn(
		func(context.Context) (int, error) { return f.withoutMembers, nil }).Once()
	f.repo.EXPECT().ListAccountsDueForPurge(mock.Anything, mock.Anything, AccountPurgeBatchSize).RunAndReturn(
		func(_ context.Context, except []string, limit int) ([]models.PurgeDueAccount, error) {
			skip := map[string]bool{}
			for _, id := range except {
				skip[id] = true
			}
			var out []models.PurgeDueAccount
			for _, id := range f.order {
				if f.due[id] && !skip[id] && len(out) < limit {
					out = append(out, models.PurgeDueAccount{
						UserID: id, Email: id + "@example.com", Status: models.UserStatusActive,
						PurgeAfter: time.Date(2026, 11, 20, 10, 0, 0, 0, time.UTC),
					})
				}
			}
			return out, nil
		})
	f.repo.EXPECT().RetireAccount(mock.Anything, mock.Anything).RunAndReturn(
		func(_ context.Context, id string) (bool, error) {
			if f.broken[id] {
				return false, errors.New("deadlock detected")
			}
			delete(f.due, id)
			return !f.stale[id], nil
		}).Maybe()
}

func TestAccountPurge_RetiresEveryDueAccountAndRecordsEach(t *testing.T) {
	f := newAccountPurgeFixture(t)
	f.add("u1", "u2", "u3")
	f.expectLock(true)
	f.expectWork(t)

	retired, failed, skipped, err := f.svc.Purge(context.Background())

	require.NoError(t, err)
	assert.False(t, skipped)
	assert.Equal(t, 3, retired)
	assert.Zero(t, failed)
	assert.Empty(t, f.due)
	events := eventsOf(f.audit, models.AuditOpInstanceUserPurged)
	require.Len(t, events, 3, "one audit event per retired account")
	e := events[0]
	assert.Nil(t, e.Actor, "the system retires: no actor")
	assert.Empty(t, e.OrganizationID, "an instance-level event")
	assert.Empty(t, e.TeamID)
	assert.Equal(t, models.AuditResourceTypeUser, e.ResourceType)
	assert.Equal(t, "u1", e.ResourceID)
	assert.Equal(t, "u1@example.com", e.ResourceName)
	assert.Equal(t, "2026-11-20T10:00:00Z", e.Metadata["purge_after"])
}

// Root admins (listed, verified or not) and granted admins are never retired,
// and an account whose admin check fails is skipped: the check fails closed.
func TestAccountPurge_NeverRetiresAnInstanceAdmin(t *testing.T) {
	f := newAccountPurgeFixture(t)
	f.add("root", "granted", "unknown", "plain")
	f.admins.root["root@example.com"] = true
	f.admins.admin["granted"] = true
	f.admins.failing["unknown"] = true
	f.expectLock(true)
	f.expectWork(t)

	retired, failed, _, err := f.svc.Purge(context.Background())

	require.NoError(t, err)
	assert.Equal(t, 1, retired)
	assert.Equal(t, 1, failed, "the failed check counts as a failure")
	assert.Equal(t, map[string]bool{"root": true, "granted": true, "unknown": true}, f.due)
	f.repo.AssertNotCalled(t, "RetireAccount", mock.Anything, "root")
	f.repo.AssertNotCalled(t, "RetireAccount", mock.Anything, "granted")
	f.repo.AssertNotCalled(t, "RetireAccount", mock.Anything, "unknown")
	events := eventsOf(f.audit, models.AuditOpInstanceUserPurged)
	require.Len(t, events, 1)
	assert.Equal(t, "plain", events[0].ResourceID)
}

// One account that fails is left for the next run; the others are retired.
func TestAccountPurge_CarriesOnPastAFailure(t *testing.T) {
	f := newAccountPurgeFixture(t)
	f.add("bad", "good")
	f.broken["bad"] = true
	f.expectLock(true)
	f.expectWork(t)

	retired, failed, _, err := f.svc.Purge(context.Background())

	require.NoError(t, err)
	assert.Equal(t, 1, retired)
	assert.Equal(t, 1, failed)
	assert.True(t, f.due["bad"], "the failed account stays for the next run")
	assert.Len(t, eventsOf(f.audit, models.AuditOpInstanceUserPurged), 1)
	assert.True(t, loggedMessage(f.logs, "Failed to retire an account"))
}

// An account no longer due when checked under the lock (invited back) is
// neither retired nor recorded.
func TestAccountPurge_SkipsAnAccountNoLongerDue(t *testing.T) {
	f := newAccountPurgeFixture(t)
	f.add("back")
	f.stale["back"] = true
	f.expectLock(true)
	f.expectWork(t)

	retired, failed, _, err := f.svc.Purge(context.Background())

	require.NoError(t, err)
	assert.Zero(t, retired)
	assert.Zero(t, failed)
	assert.Empty(t, f.audit.got)
}

// More due accounts than one batch holds are read batch by batch.
func TestAccountPurge_ReadsInBatches(t *testing.T) {
	f := newAccountPurgeFixture(t)
	for i := range AccountPurgeBatchSize + 5 {
		f.add(fmt.Sprintf("u%d", i))
	}
	f.expectLock(true)
	f.expectWork(t)

	retired, _, _, err := f.svc.Purge(context.Background())

	require.NoError(t, err)
	assert.Equal(t, AccountPurgeBatchSize+5, retired)
}

func TestAccountPurge_ReportsAccountsWithoutAnyMembership(t *testing.T) {
	f := newAccountPurgeFixture(t)
	f.withoutMembers = 2
	f.expectLock(true)
	f.expectWork(t)

	_, _, _, err := f.svc.Purge(context.Background())

	require.NoError(t, err)
	assert.True(t, loggedMessage(f.logs, "Accounts without any organization membership found"))
}

func TestAccountPurge_SkippedWhileAnotherReplicaHoldsTheLock(t *testing.T) {
	f := newAccountPurgeFixture(t)
	f.expectLock(false)

	retired, _, skipped, err := f.svc.Purge(context.Background())

	require.NoError(t, err)
	assert.True(t, skipped)
	assert.Zero(t, retired)
}

func TestAccountPurge_Errors(t *testing.T) {
	errDB := errors.New("db down")
	t.Run("the lock", func(t *testing.T) {
		f := newAccountPurgeFixture(t)
		f.repo.EXPECT().TryAccountPurgeLock(mock.Anything).Return(false, nil, errDB).Once()
		_, _, _, err := f.svc.Purge(context.Background())
		require.ErrorIs(t, err, errDB)
	})
	t.Run("the listing", func(t *testing.T) {
		f := newAccountPurgeFixture(t)
		released := false
		f.repo.EXPECT().TryAccountPurgeLock(mock.Anything).
			Return(true, func() error { released = true; return errors.New("unlock failed") }, nil).Once()
		f.repo.EXPECT().CountAccountsWithoutMembership(mock.Anything).Return(0, errDB).Once()
		f.repo.EXPECT().ListAccountsDueForPurge(mock.Anything, mock.Anything, mock.Anything).Return(nil, errDB).Once()
		_, _, _, err := f.svc.Purge(context.Background())
		require.ErrorIs(t, err, errDB)
		assert.True(t, released, "the lock is released after a failure")
	})
	t.Run("a cancelled context", func(t *testing.T) {
		f := newAccountPurgeFixture(t)
		f.expectLock(true)
		f.repo.EXPECT().CountAccountsWithoutMembership(mock.Anything).Return(0, nil).Once()
		f.repo.EXPECT().ListAccountsDueForPurge(mock.Anything, mock.Anything, mock.Anything).
			Return([]models.PurgeDueAccount{{UserID: "u1"}}, nil).Once()
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		_, _, _, err := f.svc.Purge(ctx)
		require.ErrorIs(t, err, context.Canceled)
	})
	t.Run("no admin resolver", func(t *testing.T) {
		f := newAccountPurgeFixture(t)
		logger, _ := logtest.New()
		f.svc = NewAccountPurgeService(f.repo, nil, f.audit, logger)
		f.add("u1")
		f.expectLock(true)
		f.expectWork(t)
		retired, failed, _, err := f.svc.Purge(context.Background())
		require.NoError(t, err)
		assert.Zero(t, retired, "without the check nobody is retired")
		assert.Equal(t, 1, failed)
	})
}
