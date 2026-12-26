package services

import (
	"context"
	"fmt"
	"log/slog"

	"github.com/vibexp/vibexp/internal/models"
	"github.com/vibexp/vibexp/internal/repositories"
	"github.com/vibexp/vibexp/internal/services/audit"
	"github.com/vibexp/vibexp/internal/storage"
)

// auditMetaAttachmentsDeleted is the audit metadata key of how many stored
// objects a purge deleted.
const auditMetaAttachmentsDeleted = "attachments_deleted"

// WorkspacePurgeBatchSize is how many due workspaces one purge reads at a time.
const WorkspacePurgeBatchSize = 100

// WorkspacePurger deletes the private workspaces of removed members whose
// retention has ended (#1747).
type WorkspacePurger interface {
	// Purge deletes every due workspace with everything in it, the stored
	// objects of its attachments included. A workspace that fails is left for
	// the next run and the others are still purged; failed counts them.
	// skipped is true, with nothing done, when another replica holds the purge
	// lock.
	Purge(ctx context.Context) (purged, failed int, skipped bool, err error)
}

// WorkspacePurgeService implements WorkspacePurger.
type WorkspacePurgeService struct {
	organizations repositories.OrganizationRepository
	// store is nil when no attachment store is configured: then there are no
	// stored objects to delete.
	store  storage.ObjectStore
	audit  audit.Recorder
	logger *slog.Logger
}

var _ WorkspacePurger = (*WorkspacePurgeService)(nil)

// NewWorkspacePurgeService creates the purge; a nil recorder audits nothing.
func NewWorkspacePurgeService(
	organizations repositories.OrganizationRepository, store storage.ObjectStore, recorder audit.Recorder,
	logger *slog.Logger,
) *WorkspacePurgeService {
	return &WorkspacePurgeService{organizations: organizations, store: store, audit: recorder, logger: logger}
}

// Purge implements WorkspacePurger.
func (s *WorkspacePurgeService) Purge(ctx context.Context) (purged, failed int, skipped bool, err error) {
	acquired, release, err := s.organizations.TryWorkspacePurgeLock(ctx)
	if err != nil {
		return 0, 0, false, fmt.Errorf("WorkspacePurgeService.Purge: %w", err)
	}
	if !acquired {
		return 0, 0, true, nil
	}
	defer func() {
		if releaseErr := release(); releaseErr != nil {
			s.logger.With("error", releaseErr.Error()).Warn("failed to release the workspace purge lock")
		}
	}()

	// A workspace that failed is passed back as an exception, so the next batch
	// moves on instead of reading it again.
	var failedIDs []string
	for {
		due, err := s.organizations.ListWorkspacesDueForPurge(ctx, failedIDs, WorkspacePurgeBatchSize)
		if err != nil {
			return purged, len(failedIDs), false, fmt.Errorf("WorkspacePurgeService.Purge: %w", err)
		}
		if len(due) == 0 {
			return purged, len(failedIDs), false, nil
		}
		n, err := s.purgeBatch(ctx, due, &failedIDs)
		purged += n
		if err != nil {
			return purged, len(failedIDs), false, fmt.Errorf("WorkspacePurgeService.Purge: %w", err)
		}
	}
}

// purgeBatch purges the workspaces of one batch and appends those that failed
// to failedIDs. It stops only when ctx ends.
func (s *WorkspacePurgeService) purgeBatch(
	ctx context.Context, due []models.PurgeDueWorkspace, failedIDs *[]string,
) (int, error) {
	purged := 0
	for _, workspace := range due {
		if err := ctx.Err(); err != nil {
			return purged, err
		}
		done, err := s.purge(ctx, workspace)
		switch {
		case err != nil:
			s.logger.With("error", err.Error(), "team_id", workspace.TeamID,
				"organization_id", workspace.OrganizationID).Warn("Failed to purge a private workspace")
			*failedIDs = append(*failedIDs, workspace.TeamID)
		case done:
			purged++
		default:
			// No longer due, typically because the person was invited back
			// meanwhile; the next batch no longer lists it.
		}
	}
	return purged, nil
}

// purge deletes one workspace and records it.
func (s *WorkspacePurgeService) purge(ctx context.Context, workspace models.PurgeDueWorkspace) (bool, error) {
	objects := 0
	done, err := s.organizations.PurgeWorkspace(ctx, workspace, func(keys []string) error {
		objects = len(keys)
		return s.deleteObjects(ctx, keys)
	})
	if err != nil || !done {
		return false, err
	}
	// The team is gone: the event identifies it and names its organization
	// itself. It leaves out the workspace's name, which the owner chose and the
	// organization's admins, who read this event, never see.
	audit.SafeRecord(ctx, s.audit, audit.Event{
		Operation:      models.AuditOpOrganizationWorkspacePurged, // no actor: the system purges
		OrganizationID: workspace.OrganizationID,
		ResourceType:   models.AuditResourceTypeTeam, ResourceID: workspace.TeamID,
		Metadata: map[string]any{auditMetaTargetUserID: workspace.UserID, auditMetaAttachmentsDeleted: objects},
	})
	return true, nil
}

// deleteObjects deletes the stored objects of a workspace's attachments.
// Deleting a missing object is not an error, so a retried purge is harmless.
func (s *WorkspacePurgeService) deleteObjects(ctx context.Context, keys []string) error {
	if len(keys) == 0 {
		return nil
	}
	if s.store == nil {
		s.logger.With("objects", len(keys)).
			Warn("No attachment store is configured; the stored objects of a purged workspace are left in place")
		return nil
	}
	return deleteStoredObjects(ctx, s.store, keys)
}

// deleteStoredObjects deletes attachment objects. Without a store there is
// nothing to delete.
func deleteStoredObjects(ctx context.Context, store storage.ObjectStore, keys []string) error {
	if store == nil {
		return nil
	}
	for _, key := range keys {
		if err := store.Delete(ctx, key); err != nil {
			return fmt.Errorf("delete attachment object: %w", err)
		}
	}
	return nil
}
