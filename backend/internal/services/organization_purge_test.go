package services

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/vibexp/vibexp/internal/logging/logtest"
	"github.com/vibexp/vibexp/internal/models"
	"github.com/vibexp/vibexp/internal/repositories/mocks"
	"github.com/vibexp/vibexp/internal/storage"
)

type purgedObjects struct {
	storage.ObjectStore
	deleted []string
}

func (s *purgedObjects) Delete(_ context.Context, key string) error {
	if key == "stuck" {
		return errors.New("storage down")
	}
	s.deleted = append(s.deleted, key)
	return nil
}

func TestOrganizationPurge(t *testing.T) {
	repo, orgs := mocks.NewMockOrganizationPurgeRepository(t), mocks.NewMockAdminOrganizationRepository(t)
	store, events := &purgedObjects{}, &auditEvents{}
	logger, _ := logtest.New()
	released := false
	repo.EXPECT().TryOrganizationPurgeLock(mock.Anything).
		Return(true, func() error { released = true; return nil }, nil).Once()
	repo.EXPECT().ListOrganizationsDueForPurge(mock.Anything).Return([]models.PurgeDueOrganization{
		{ID: "stuck"}, {ID: "cancelled"}, {ID: "org", Name: "Acme", Slug: "acme"},
	}, nil).Once()
	orgs.EXPECT().Get(mock.Anything, mock.Anything).Return(&models.AdminOrganization{
		Usage: models.AdminOrganizationUsage{Members: 7, Projects: 3, Resources: 9},
	}, nil).Times(3)
	// Every organization has one team with these objects, and then none.
	keys := map[string][]string{"stuck": {"stuck"}, "org": {"one", "two"}}
	repo.EXPECT().PurgeNextTeam(mock.Anything, mock.Anything, mock.Anything).RunAndReturn(
		func(_ context.Context, id string, deleteObjects func([]string) error) (bool, error) {
			team, found := keys[id]
			delete(keys, id)
			return found, deleteObjects(team)
		})
	repo.EXPECT().PurgeOrganization(mock.Anything, "cancelled").Return(false, nil).Once()
	repo.EXPECT().PurgeOrganization(mock.Anything, "org").Return(true, nil).Once()

	purged, failed, skipped, err := NewOrganizationPurgeService(repo, orgs, store, events, logger).
		Purge(context.Background())

	require.NoError(t, err)
	assert.Equal(t, []any{1, 1, false}, []any{purged, failed, skipped})
	assert.True(t, released)
	assert.Equal(t, []string{"one", "two"}, store.deleted)
	event := events.only(t)
	assert.Equal(t, models.AuditOpInstanceOrganizationPurged, event.Operation)
	assert.Empty(t, event.OrganizationID, "the organization's own log is gone")
	assert.Nil(t, event.Actor)
	assert.Equal(t, "Acme", event.ResourceName)
	assert.Equal(t, map[string]any{
		"slug": "acme", "attachments_deleted": 2,
		"counts": purgedCounts{Members: 7, Teams: 1, Projects: 3, Resources: 9},
	}, event.Metadata)
}

func TestOrganizationPurge_LockAndListFailures(t *testing.T) {
	logger, _ := logtest.New()
	failure := errors.New("db down")
	release := func() error { return failure } // logged only
	for name, tt := range map[string]struct {
		acquired         bool
		lockErr, listErr error
		skipped          bool
	}{
		"another replica purges": {skipped: true},
		"lock fails":             {lockErr: failure},
		"list fails":             {acquired: true, listErr: failure},
	} {
		t.Run(name, func(t *testing.T) {
			repo := mocks.NewMockOrganizationPurgeRepository(t)
			repo.EXPECT().TryOrganizationPurgeLock(mock.Anything).Return(tt.acquired, release, tt.lockErr).Once()
			repo.EXPECT().ListOrganizationsDueForPurge(mock.Anything).Return(nil, tt.listErr).Maybe()
			_, _, skipped, err := NewOrganizationPurgeService(repo, nil, nil, nil, logger).Purge(context.Background())
			assert.Equal(t, tt.skipped, skipped)
			assert.Equal(t, !tt.skipped, errors.Is(err, failure))
		})
	}
}
