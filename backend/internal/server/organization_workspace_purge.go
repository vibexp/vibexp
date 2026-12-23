package server

import (
	"context"
	"time"
)

// workspacePurgeInterval is how often the private workspaces of removed members
// past their retention are deleted. The retention is 30 days, so a daily run
// deletes each within a day of its purge date.
const workspacePurgeInterval = 24 * time.Hour

// workspacePurgeTimeout bounds one purge run, like auditPurgeTimeout: whatever
// is left is purged on the next run.
const workspacePurgeTimeout = 10 * time.Minute

// runWorkspacePurge deletes removed members' private workspaces past their
// purge date (#1747): once at start-up and then every interval, until ctx ends.
// It is an in-process loop for the same reason as runAuditPurge, and
// WorkspacePurgeService.Purge takes the lock across replicas.
func (s *Server) runWorkspacePurge(ctx context.Context, interval time.Duration) {
	purger := s.container.WorkspacePurgeService()
	if purger == nil {
		return
	}
	purge := func() {
		purgeCtx, cancel := context.WithTimeout(ctx, workspacePurgeTimeout)
		defer cancel()
		purged, failed, skipped, err := purger.Purge(purgeCtx)
		switch {
		case ctx.Err() != nil:
			// Shutting down; an interrupted purge is not a fault.
		case err != nil:
			s.logger.With("error", err.Error(), "purged", purged, "failed", failed).
				Warn("Failed to purge the workspaces of removed members")
		case skipped:
			s.logger.Debug("Workspace purge skipped: another replica holds the purge lock")
		default:
			s.logger.With("purged", purged, "failed", failed).Info("Purged the workspaces of removed members")
		}
	}

	purge()
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			purge()
		}
	}
}
