package services

import (
	"context"
	"errors"
	"io"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/vibexp/vibexp/internal/logging/logtest"
	"github.com/vibexp/vibexp/internal/models"
	"github.com/vibexp/vibexp/internal/repositories/mocks"
)

// purgeObjectStore records deletes and fails those of the keys in fail.
type purgeObjectStore struct {
	mu      sync.Mutex
	deleted []string
	fail    map[string]bool
}

func (s *purgeObjectStore) Upload(context.Context, string, string, io.Reader) error { return nil }
func (s *purgeObjectStore) Download(context.Context, string) (io.ReadCloser, error) {
	return nil, errors.New("not used")
}
func (s *purgeObjectStore) Delete(_ context.Context, key string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.fail[key] {
		return errors.New("store down")
	}
	s.deleted = append(s.deleted, key)
	return nil
}

// purgeFixture is a WorkspacePurgeService over a repository fake that holds
// due workspaces with their attachment keys.
type purgeFixture struct {
	repo  *mocks.MockOrganizationRepository
	store *purgeObjectStore
	audit *auditEvents
	svc   *WorkspacePurgeService
	// due maps a team to its attachment keys; stale teams are no longer due
	// when PurgeWorkspace checks again.
	due   map[string][]string
	stale map[string]bool
	order []string
}

func newPurgeFixture(t *testing.T, store *purgeObjectStore) *purgeFixture {
	t.Helper()
	f := &purgeFixture{
		repo: mocks.NewMockOrganizationRepository(t), store: store, audit: &auditEvents{},
		due: map[string][]string{}, stale: map[string]bool{},
	}
	logger, _ := logtest.New()
	if store == nil {
		// A nil *purgeObjectStore in the interface would not be a nil store.
		f.svc = NewWorkspacePurgeService(f.repo, nil, f.audit, logger)
	} else {
		f.svc = NewWorkspacePurgeService(f.repo, store, f.audit, logger)
	}
	return f
}

func (f *purgeFixture) add(teamID string, keys ...string) {
	f.due[teamID] = keys
	f.order = append(f.order, teamID)
}

func (f *purgeFixture) expectLock(acquired bool) {
	f.repo.EXPECT().TryWorkspacePurgeLock(mock.Anything).Return(acquired, func() error { return nil }, nil).Once()
}

func (f *purgeFixture) expectWork() {
	f.repo.EXPECT().ListWorkspacesDueForPurge(mock.Anything, mock.Anything, WorkspacePurgeBatchSize).RunAndReturn(
		func(_ context.Context, except []string, limit int) ([]models.PurgeDueWorkspace, error) {
			skip := map[string]bool{}
			for _, id := range except {
				skip[id] = true
			}
			var out []models.PurgeDueWorkspace
			for _, id := range f.order {
				if _, ok := f.due[id]; ok && !skip[id] && len(out) < limit {
					out = append(out, models.PurgeDueWorkspace{
						OrganizationID: "org", UserID: "user-" + id, TeamID: id, TeamName: "Private Workspace",
					})
				}
			}
			return out, nil
		})
	f.repo.EXPECT().PurgeWorkspace(mock.Anything, mock.Anything, mock.Anything).RunAndReturn(
		func(_ context.Context, w models.PurgeDueWorkspace, deleteObjects func([]string) error) (bool, error) {
			if f.stale[w.TeamID] {
				delete(f.due, w.TeamID)
				return false, nil
			}
			if err := deleteObjects(f.due[w.TeamID]); err != nil {
				return false, err
			}
			delete(f.due, w.TeamID)
			return true, nil
		})
}

func TestWorkspacePurge_DeletesEveryDueWorkspaceAndItsObjects(t *testing.T) {
	f := newPurgeFixture(t, &purgeObjectStore{})
	f.add("t1", "k1", "k2")
	f.add("t2")
	f.add("t3", "k3")
	f.expectLock(true)
	f.expectWork()

	purged, failed, skipped, err := f.svc.Purge(context.Background())

	require.NoError(t, err)
	assert.False(t, skipped)
	assert.Equal(t, 3, purged)
	assert.Zero(t, failed)
	assert.Empty(t, f.due)
	assert.ElementsMatch(t, []string{"k1", "k2", "k3"}, f.store.deleted, "every stored object is deleted")
	events := eventsOf(f.audit, models.AuditOpOrganizationWorkspacePurged)
	require.Len(t, events, 3, "one audit event per purged workspace")
	assert.Nil(t, events[0].Actor, "the system purges: no actor")
	assert.Equal(t, "org", events[0].OrganizationID)
	assert.Equal(t, "t1", events[0].ResourceID)
	assert.Empty(t, events[0].ResourceName, "the workspace's name is private")
	assert.Equal(t, 2, events[0].Metadata["attachments_deleted"])
}

// A workspace whose objects cannot be deleted is left for the next run, and the
// others are still purged.
func TestWorkspacePurge_CarriesOnPastAFailure(t *testing.T) {
	f := newPurgeFixture(t, &purgeObjectStore{fail: map[string]bool{"bad": true}})
	f.add("t1", "bad")
	f.add("t2", "good")
	f.expectLock(true)
	f.expectWork()

	purged, failed, _, err := f.svc.Purge(context.Background())

	require.NoError(t, err)
	assert.Equal(t, 1, purged)
	assert.Equal(t, 1, failed)
	assert.Contains(t, f.due, "t1", "the failed workspace stays for the next run")
	assert.Len(t, eventsOf(f.audit, models.AuditOpOrganizationWorkspacePurged), 1)
}

// A workspace no longer due when checked under the lock (the person was invited
// back) is neither deleted nor recorded.
func TestWorkspacePurge_SkipsAWorkspaceNoLongerDue(t *testing.T) {
	f := newPurgeFixture(t, &purgeObjectStore{})
	f.add("t1", "k1")
	f.stale["t1"] = true
	f.expectLock(true)
	f.expectWork()

	purged, failed, _, err := f.svc.Purge(context.Background())

	require.NoError(t, err)
	assert.Zero(t, purged)
	assert.Zero(t, failed)
	assert.Empty(t, f.store.deleted)
	assert.Empty(t, f.audit.got)
}

func TestWorkspacePurge_SkippedWhileAnotherReplicaHoldsTheLock(t *testing.T) {
	f := newPurgeFixture(t, &purgeObjectStore{})
	f.expectLock(false)

	purged, _, skipped, err := f.svc.Purge(context.Background())

	require.NoError(t, err)
	assert.True(t, skipped)
	assert.Zero(t, purged)
}

func TestWorkspacePurge_Errors(t *testing.T) {
	errDB := errors.New("db down")
	t.Run("the lock", func(t *testing.T) {
		f := newPurgeFixture(t, nil)
		f.repo.EXPECT().TryWorkspacePurgeLock(mock.Anything).Return(false, nil, errDB).Once()
		_, _, _, err := f.svc.Purge(context.Background())
		require.ErrorIs(t, err, errDB)
	})
	t.Run("the listing", func(t *testing.T) {
		f := newPurgeFixture(t, nil)
		released := false
		f.repo.EXPECT().TryWorkspacePurgeLock(mock.Anything).
			Return(true, func() error { released = true; return errors.New("unlock failed") }, nil).Once()
		f.repo.EXPECT().ListWorkspacesDueForPurge(mock.Anything, mock.Anything, mock.Anything).Return(nil, errDB).Once()
		_, _, _, err := f.svc.Purge(context.Background())
		require.ErrorIs(t, err, errDB)
		assert.True(t, released, "the lock is released after a failure")
	})
	t.Run("a cancelled context", func(t *testing.T) {
		f := newPurgeFixture(t, nil)
		f.add("t1")
		f.expectLock(true)
		f.repo.EXPECT().ListWorkspacesDueForPurge(mock.Anything, mock.Anything, mock.Anything).
			Return([]models.PurgeDueWorkspace{{TeamID: "t1"}}, nil).Once()
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		_, _, _, err := f.svc.Purge(ctx)
		require.ErrorIs(t, err, context.Canceled)
	})
}

// With no attachment store configured there are no objects to delete, and the
// workspace is still purged.
func TestWorkspacePurge_WithoutAnObjectStore(t *testing.T) {
	f := newPurgeFixture(t, nil)
	f.add("t1", "k1")
	f.expectLock(true)
	f.expectWork()

	purged, _, _, err := f.svc.Purge(context.Background())

	require.NoError(t, err)
	assert.Equal(t, 1, purged)
}
