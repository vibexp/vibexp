package server

import (
	"context"
	"time"
)

// accountPurgeInterval is how often the accounts with no organization
// membership past their purge date are retired. A daily run retires each
// within a day of that date, or within two when its private workspace was
// still waiting for the workspace purge.
const accountPurgeInterval = 24 * time.Hour

// accountPurgeTimeout bounds one purge run, like workspacePurgeTimeout:
// whatever is left is retired on the next run.
const accountPurgeTimeout = 10 * time.Minute

// runAccountPurge retires the accounts that have had no organization
// membership for 30 days (#1748): once at start-up and then every interval,
// until ctx ends. It is an in-process loop for the same reason as
// runAuditPurge, and AccountPurgeService.Purge takes the lock across replicas.
// An account whose private workspace still exists is skipped until the
// workspace purge has deleted it, so the two loops never work on the same rows.
func (s *Server) runAccountPurge(ctx context.Context, interval time.Duration) {
	purger := s.container.AccountPurgeService()
	if purger == nil {
		return
	}
	purge := func() {
		purgeCtx, cancel := context.WithTimeout(ctx, accountPurgeTimeout)
		defer cancel()
		retired, failed, skipped, err := purger.Purge(purgeCtx)
		switch {
		case ctx.Err() != nil:
			// Shutting down; an interrupted purge is not a fault.
		case err != nil:
			s.logger.With("error", err.Error(), "retired", retired, "failed", failed).
				Warn("Failed to retire the accounts without an organization")
		case skipped:
			s.logger.Debug("Account purge skipped: another replica holds the purge lock")
		default:
			s.logger.With("retired", retired, "failed", failed).Info("Retired the accounts without an organization")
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
