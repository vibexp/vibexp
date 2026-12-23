package postgres

import (
	"context"
	"errors"
	"fmt"

	"github.com/vibexp/vibexp/internal/database"
)

// tryAdvisoryLock takes the session-level advisory lock id without blocking;
// what names it in errors.
//
// A session-level advisory lock belongs to one connection, so the lock and the
// unlock must run on the same one: through the pool they could land on
// different sessions, and the lock would leak until its connection closed
// (#728/#751). The connection is therefore pinned until release, which unlocks
// and closes it. The unlock runs on context.Background() so it still happens
// when the caller's own context was cancelled (shutdown, timeout). When the lock
// is already held elsewhere the connection goes straight back to the pool and
// release is a no-op.
func tryAdvisoryLock(
	ctx context.Context, db *database.DB, id int64, what string,
) (acquired bool, release func() error, err error) {
	conn, err := db.Conn(ctx)
	if err != nil {
		return false, nil, fmt.Errorf("failed to acquire connection for the %s lock: %w", what, err)
	}

	var locked bool
	if scanErr := conn.QueryRowContext(ctx, `SELECT pg_try_advisory_lock($1)`, id).Scan(&locked); scanErr != nil {
		if cerr := conn.Close(); cerr != nil {
			scanErr = errors.Join(scanErr, cerr)
		}
		return false, nil, fmt.Errorf("failed to acquire the %s lock: %w", what, scanErr)
	}

	if !locked {
		if cerr := conn.Close(); cerr != nil {
			return false, nil, fmt.Errorf("failed to release connection after a contended %s lock: %w", what, cerr)
		}
		return false, func() error { return nil }, nil
	}

	release = func() error {
		_, unlockErr := conn.ExecContext(context.Background(), `SELECT pg_advisory_unlock($1)`, id)
		if unlockErr != nil {
			unlockErr = fmt.Errorf("failed to release the %s lock: %w", what, unlockErr)
		}
		if cerr := conn.Close(); cerr != nil {
			unlockErr = errors.Join(unlockErr, fmt.Errorf("failed to close the %s lock connection: %w", what, cerr))
		}
		return unlockErr
	}
	return true, release, nil
}
