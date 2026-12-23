package postgres

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"

	"github.com/lib/pq"

	"github.com/vibexp/vibexp/internal/database"
	"github.com/vibexp/vibexp/internal/models"
	"github.com/vibexp/vibexp/internal/repositories"
)

// accountPurgeLockID is the advisory lock that keeps replicas from retiring
// the same accounts at once (#1748). Like auditPurgeLockID it only has to be
// unique among the advisory lock ids this application uses.
const accountPurgeLockID int64 = 0x7662_6163_7072_6772 // "vbacprgr"

// accountsDueForPurgeQuery lists the accounts due to be retired, in purge
// order: not retired yet, holding no instance admin grant or provider-sourced
// admin row, owning no private workspace (the workspace purge deletes that
// first), and having at least one organization membership, all of them
// removed, the latest purge date passed. $1 holds users to leave out, $2 the
// limit, and $3, when not NULL, the one user to check, which is how
// RetireAccount checks again under its locks with the very same predicate.
//
// The admin rows are left out here as well as checked by the service, so an
// account holding one is never retired, whatever its status.
const accountsDueForPurgeQuery = `
	SELECT u.id, u.email, u.email_verified_at, u.status, due.purge_after
	FROM users u
	CROSS JOIN LATERAL (
		SELECT max(om.purge_after) AS purge_after, bool_and(om.removed_at IS NOT NULL) AS all_removed
		FROM organization_members om WHERE om.user_id = u.id
	) due
	WHERE u.status <> 'deleted'
	  AND due.all_removed AND due.purge_after <= now()
	  AND NOT EXISTS (SELECT 1 FROM instance_admins a WHERE a.user_id = u.id)
	  AND NOT EXISTS (SELECT 1 FROM instance_provider_admins p WHERE p.user_id = u.id)
	  AND NOT EXISTS (SELECT 1 FROM teams t WHERE t.owner_id = u.id AND t.is_personal)
	  AND NOT (u.id = ANY($1::uuid[]))
	  AND ($3::uuid IS NULL OR u.id = $3::uuid)
	ORDER BY due.purge_after, u.id
	LIMIT $2`

// accountRetirementDeletes are the rows that hold an account's personal data
// or let it authenticate, deleted when it is retired. The API keys and the
// OAuth grants are revoked by revokeAPIAccess on the same transaction. What the
// account wrote, and the history of what it did, keeps its author.
var accountRetirementDeletes = []struct{ what, query string }{
	{"identities", `DELETE FROM user_identities WHERE user_id = $1`},
	{"disconnected identities", `DELETE FROM user_disconnected_identities WHERE user_id = $1`},
	{"local credential", `DELETE FROM user_credentials WHERE user_id = $1`},
	{"sessions", `DELETE FROM sessions WHERE user_id = $1`},
	{"account tokens", `DELETE FROM account_tokens WHERE user_id = $1`},
	{"preference rows", `DELETE FROM user_preferences WHERE user_id = $1`},
	{"notifications", `DELETE FROM notifications WHERE recipient_user_id = $1`},
	{"queued digest notifications", `DELETE FROM notification_digest_queue WHERE user_id = $1`},
}

// retiredAccountLockReleases release the resource locks a retired account
// holds, after recordUnlocksForDeletedUser has recorded them.
var retiredAccountLockReleases = []string{
	`UPDATE prompts SET locked_by = NULL, locked_at = NULL, lock_comment = NULL WHERE locked_by = $1`,
	`UPDATE blueprints SET locked_by = NULL, locked_at = NULL, lock_comment = NULL WHERE locked_by = $1`,
	`UPDATE artifacts SET locked_by = NULL, locked_at = NULL, lock_comment = NULL WHERE locked_by = $1`,
}

// anonymiseUserSQL replaces the account's personal data. The placeholder email
// is unique and lower-case (users_email_lowercase), under the reserved .invalid
// top-level domain, so no mail can ever reach it.
const anonymiseUserSQL = `
	UPDATE users SET
		email = 'deleted-' || id::text || '@deleted.invalid',
		name = $2, avatar_url = NULL, google_id = NULL, idp_provider = NULL, idp_subject = NULL,
		email_verified_at = NULL, default_team_id = NULL, status = $3,
		session_epoch = session_epoch + 1, version = version + 1, updated_at = now()
	WHERE id = $1`

// RetiredUserName is the name a retired account keeps.
const RetiredUserName = "Deleted user"

// AccountPurgeRepository implements repositories.AccountPurgeRepository.
type AccountPurgeRepository struct {
	db *database.DB
}

var _ repositories.AccountPurgeRepository = (*AccountPurgeRepository)(nil)

// NewAccountPurgeRepository creates an AccountPurgeRepository.
func NewAccountPurgeRepository(db *database.DB) *AccountPurgeRepository {
	return &AccountPurgeRepository{db: db}
}

// TryAccountPurgeLock implements repositories.AccountPurgeRepository.
func (r *AccountPurgeRepository) TryAccountPurgeLock(ctx context.Context) (bool, func() error, error) {
	return tryAdvisoryLock(ctx, r.db, accountPurgeLockID, "account purge")
}

// ListAccountsDueForPurge implements repositories.AccountPurgeRepository.
func (r *AccountPurgeRepository) ListAccountsDueForPurge(
	ctx context.Context, except []string, limit int,
) ([]models.PurgeDueAccount, error) {
	return scanAccountsDue(ctx, r.db, accountsDueQueryArgs(except, limit, nil))
}

// accountsDueQueryArgs are the arguments of accountsDueForPurgeQuery; a nil
// only lists every due account.
func accountsDueQueryArgs(except []string, limit int, only *string) []any {
	return []any{pq.Array(nonNilStrings(except)), limit, only}
}

// scanAccountsDue runs accountsDueForPurgeQuery on q.
func scanAccountsDue(ctx context.Context, q rowsQuerier, args []any) ([]models.PurgeDueAccount, error) {
	rows, err := q.QueryContext(ctx, accountsDueForPurgeQuery, args...)
	if err != nil {
		return nil, fmt.Errorf("failed to list accounts due for purge: %w", err)
	}
	defer func() {
		if closeErr := rows.Close(); closeErr != nil {
			slog.Error("Failed to close accounts due for purge rows", "error", closeErr)
		}
	}()

	var due []models.PurgeDueAccount
	for rows.Next() {
		var (
			a          models.PurgeDueAccount
			verifiedAt sql.NullTime
		)
		if err := rows.Scan(&a.UserID, &a.Email, &verifiedAt, &a.Status, &a.PurgeAfter); err != nil {
			return nil, fmt.Errorf("failed to scan an account due for purge: %w", err)
		}
		if verifiedAt.Valid {
			a.EmailVerifiedAt = &verifiedAt.Time
		}
		due = append(due, a)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("error iterating accounts due for purge: %w", err)
	}
	return due, nil
}

// nonNilStrings returns s, or an empty slice for nil: pq.Array sends a nil
// slice as NULL, and "= ANY(NULL)" is NULL, which would filter out every row.
func nonNilStrings(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}

// CountAccountsWithoutMembership implements repositories.AccountPurgeRepository.
func (r *AccountPurgeRepository) CountAccountsWithoutMembership(ctx context.Context) (int, error) {
	var n int
	err := r.db.QueryRowContext(ctx, `
		SELECT count(*) FROM users u
		WHERE u.status <> 'deleted'
		  AND NOT EXISTS (SELECT 1 FROM organization_members om WHERE om.user_id = u.id)`).Scan(&n)
	if err != nil {
		return 0, fmt.Errorf("failed to count accounts without a membership: %w", err)
	}
	return n, nil
}

// RetireAccount implements repositories.AccountPurgeRepository.
func (r *AccountPurgeRepository) RetireAccount(ctx context.Context, userID string) (bool, error) {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return false, fmt.Errorf("failed to begin retiring an account: %w", err)
	}
	defer func() {
		if rollbackErr := tx.Rollback(); rollbackErr != nil && !errors.Is(rollbackErr, sql.ErrTxDone) {
			slog.Error("Failed to roll back retiring an account", "error", rollbackErr)
		}
	}()

	due, err := lockAccountDueForPurge(ctx, tx, userID)
	if err != nil || !due {
		return false, err
	}
	if err := retireAccount(ctx, tx, userID); err != nil {
		return false, err
	}
	if err := tx.Commit(); err != nil {
		return false, fmt.Errorf("failed to commit retiring an account: %w", err)
	}
	return true, nil
}

// lockAccountDueForPurge locks the user row and the user's memberships, in
// that order, and reports whether the account is still due. Locking the user
// row first holds off a membership insert for it (the foreign key takes a key
// share lock on the row), and the membership locks hold off an invitation
// acceptance or a restore of a removed membership. Whichever commits first
// wins: if the person was invited back first, this sees the active membership
// and retires nothing.
func lockAccountDueForPurge(ctx context.Context, tx *sql.Tx, userID string) (bool, error) {
	var locked string
	err := tx.QueryRowContext(ctx, `SELECT id FROM users WHERE id = $1 FOR UPDATE`, userID).Scan(&locked)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("failed to lock an account due for purge: %w", err)
	}
	_, err = tx.ExecContext(ctx, `
		SELECT 1 FROM organization_members WHERE user_id = $1 ORDER BY organization_id FOR UPDATE`, userID)
	if err != nil {
		return false, fmt.Errorf("failed to lock the memberships of an account due for purge: %w", err)
	}
	due, err := scanAccountsDue(ctx, tx, accountsDueQueryArgs(nil, 1, &userID))
	if err != nil {
		return false, err
	}
	return len(due) == 1, nil
}

// retireAccount removes the account's personal data and access on tx.
func retireAccount(ctx context.Context, tx *sql.Tx, userID string) error {
	// The locks the account holds end with it; record them first, as the
	// admin hard delete does.
	if err := recordUnlocksForDeletedUser(ctx, tx, userID); err != nil {
		return err
	}
	for _, release := range retiredAccountLockReleases {
		if _, err := tx.ExecContext(ctx, release, userID); err != nil {
			return fmt.Errorf("failed to release the resource locks of a retired account: %w", err)
		}
	}
	if _, err := revokeAPIAccess(ctx, tx, userID); err != nil {
		return err
	}
	for _, d := range accountRetirementDeletes {
		if _, err := tx.ExecContext(ctx, d.query, userID); err != nil {
			return fmt.Errorf("failed to delete the %s of a retired account: %w", d.what, err)
		}
	}
	result, err := tx.ExecContext(ctx, anonymiseUserSQL, userID, RetiredUserName, models.UserStatusDeleted)
	if err != nil {
		return fmt.Errorf("failed to anonymise a retired account: %w", err)
	}
	if n, err := result.RowsAffected(); err != nil || n != 1 {
		return fmt.Errorf("failed to anonymise a retired account: %d rows, %w", n, err)
	}
	return nil
}
