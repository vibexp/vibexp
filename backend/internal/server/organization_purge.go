package server

import (
	"context"
	"time"
)

// organizationPurgeInterval is how often the organizations whose scheduled
// deletion is due are deleted: within a day of their date.
const organizationPurgeInterval = 24 * time.Hour

// organizationPurgeTimeout bounds one purge run. Each team is deleted in a
// transaction of its own, so the next run continues where this one stopped.
const organizationPurgeTimeout = time.Hour

// runOrganizationPurge deletes the organizations whose scheduled deletion is due
// (#1780), the way runWorkspacePurge deletes workspaces.
func (s *Server) runOrganizationPurge(ctx context.Context, interval time.Duration) {
	purger := s.container.OrganizationPurgeService()
	if purger == nil {
		return
	}
	purge := func() {
		purgeCtx, cancel := context.WithTimeout(ctx, organizationPurgeTimeout)
		defer cancel()
		purged, failed, skipped, err := purger.Purge(purgeCtx)
		switch {
		case ctx.Err() != nil:
			// Shutting down; an interrupted purge is not a fault.
		case err != nil:
			s.logger.With("error", err.Error(), "purged", purged, "failed", failed).
				Warn("Failed to purge the organizations due for deletion")
		case skipped:
			s.logger.Debug("Organization purge skipped: another replica holds the purge lock")
		default:
			s.logger.With("purged", purged, "failed", failed).Info("Purged the organizations due for deletion")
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
