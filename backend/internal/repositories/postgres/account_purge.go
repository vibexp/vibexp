package postgres

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"slices"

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

// accountStatement is one step of ending an account. $1 is the user's id.
type accountStatement struct{ what, query string }

// accountRetirementSteps remove an account's personal data and whatever lets it
// authenticate or act. The API keys and the OAuth grants are revoked by
// revokeAPIAccess on the same transaction. What the account wrote keeps its
// author. They run before the account's email is replaced, because some find
// their rows by it.
var accountRetirementSteps = []accountStatement{
	// recordUnlocksForDeletedUser has recorded these releases before. The order
	// is the one in which deleting a project locks these tables.
	{"release the locks on prompts",
		`UPDATE prompts SET locked_by = NULL, locked_at = NULL, lock_comment = NULL WHERE locked_by = $1`},
	{"release the locks on artifacts",
		`UPDATE artifacts SET locked_by = NULL, locked_at = NULL, lock_comment = NULL WHERE locked_by = $1`},
	{"release the locks on blueprints",
		`UPDATE blueprints SET locked_by = NULL, locked_at = NULL, lock_comment = NULL WHERE locked_by = $1`},
	{"delete the identities", `DELETE FROM user_identities WHERE user_id = $1`},
	{"delete the disconnected identities", `DELETE FROM user_disconnected_identities WHERE user_id = $1`},
	{"delete the local credential", `DELETE FROM user_credentials WHERE user_id = $1`},
	{"delete the sessions", `DELETE FROM sessions WHERE user_id = $1`},
	{"delete the account tokens", `DELETE FROM account_tokens WHERE user_id = $1`},
	{"delete the preference rows", `DELETE FROM user_preferences WHERE user_id = $1`},
	{"delete the notifications", `DELETE FROM notifications WHERE recipient_user_id = $1`},
	{"delete the queued digest notifications", `DELETE FROM notification_digest_queue WHERE user_id = $1`},
	{"delete the instance admin grant", `DELETE FROM instance_admins WHERE user_id = $1`},
	{"delete the provider admin rows", `DELETE FROM instance_provider_admins WHERE user_id = $1`},
	// Only a prompt's author can manage its share link, and only an agent's
	// creator can run it: nobody could end the one or use the other (#1912).
	// The new version keeps an edit based on an older copy from storing the
	// credentials again.
	{"end the prompt share links", `DELETE FROM prompt_shares WHERE created_by = $1`},
	{"clear the agent credentials", `
		UPDATE agents SET credentials = NULL, version = version + 1
		WHERE user_id = $1 AND credentials IS NOT NULL`},
	{"clear the addresses and browsers of the reads", `
		UPDATE resource_access_events SET source_ip = NULL, user_agent = NULL
		WHERE user_id = $1 AND (source_ip IS NOT NULL OR user_agent IS NOT NULL)`},
	// Copies of the email. A new account with the same address must not inherit
	// this one's access either. A pending invitation is somebody else's open
	// offer to that address, so it stays.
	{"delete the access to restricted prompts", `
		DELETE FROM prompt_share_access
		WHERE lower(email) = (SELECT email FROM users WHERE id = $1)`},
	{"delete the answered team invitations", `
		DELETE FROM team_invitations
		WHERE status <> 'pending' AND invitee_email = (SELECT email FROM users WHERE id = $1)`},
	{"delete the answered organization invitations", `
		DELETE FROM organization_invitations
		WHERE status <> 'pending' AND invitee_email = (SELECT email FROM users WHERE id = $1)`},
}

// deletedAccountWorkspaceRetentionDays is how long a deleted account's private
// workspaces stay frozen for each organization's admins to transfer (#1979),
// matching member removal retention (#1746).
const deletedAccountWorkspaceRetentionDays = 30

// freezeMembershipSteps end the user's team memberships (including everyone's
// access to their private workspaces) and delete sent/pending invitations.
// Active organization_members rows are marked removed with a 30-day purge_after
// separately so each organization can transfer the frozen private workspace
// (#1979).
var freezeMembershipSteps = []accountStatement{
	{"delete the team memberships", `
		DELETE FROM team_members tm
		USING teams t
		WHERE t.id = tm.team_id
		  AND (tm.user_id = $1 OR (t.is_personal AND t.owner_id = $1))`},
	{"delete the sent team invitations", `
		DELETE FROM team_invitations
		WHERE inviter_id = $1 OR invitee_email = (SELECT email FROM users WHERE id = $1)`},
	{"delete the sent organization invitations", `
		DELETE FROM organization_invitations
		WHERE inviter_id = $1 OR invitee_email = (SELECT email FROM users WHERE id = $1)`},
}

// ownHistorySteps delete the records only the account itself could read.
var ownHistorySteps = []accountStatement{
	{"delete the activities", `DELETE FROM activities WHERE user_id = $1`},
	{"delete the agent runs", `DELETE FROM agent_executions WHERE user_id = $1`},
}

// accountRetirement says what ends with an account besides its personal data
// and its access. The zero value is the retirement of an account that has had
// no organization for 30 days: its removed memberships and its history stay.
type accountRetirement struct {
	// freezeMemberships ends team access and invitations and marks active
	// organization memberships as removed with a 30-day purge_after so each
	// organization can transfer the frozen private workspace (#1979).
	freezeMemberships bool
	// ownHistory deletes the account's own activity list and agent runs.
	ownHistory bool
}

// anonymiseUserSQL replaces the account's personal data. The placeholder email
// is unique and lower-case (users_email_lowercase), under the reserved .invalid
// top-level domain, so no mail can ever reach it.
const anonymiseUserSQL = `
	UPDATE users SET
		email = 'deleted-' || id::text || '@deleted.invalid',
		name = $2, avatar_url = NULL, google_id = NULL, idp_provider = NULL, idp_subject = NULL,
		email_verified_at = NULL, last_organization_id = NULL, status = $3,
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
func (r *AccountPurgeRepository) RetireAccount(ctx context.Context, userID string) (retired bool, err error) {
	err = retryOnDeadlock(func() error {
		retired, err = r.retireAccount(ctx, userID)
		return err
	})
	return retired, err
}

func (r *AccountPurgeRepository) retireAccount(ctx context.Context, userID string) (bool, error) {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return false, fmt.Errorf("failed to begin retiring an account: %w", err)
	}
	defer func() {
		if rollbackErr := tx.Rollback(); rollbackErr != nil && !errors.Is(rollbackErr, sql.ErrTxDone) {
			slog.Error("Failed to roll back retiring an account", "error", rollbackErr)
		}
	}()

	if err = lockAccountSurroundings(ctx, tx, userID); err != nil {
		return false, err
	}
	due, err := lockAccountDueForPurge(ctx, tx, userID)
	if err != nil || !due {
		return false, err
	}
	if err := retireAccount(ctx, tx, userID, accountRetirement{}); err != nil {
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

// accountSurroundings are the locks to take before the user row of an account
// that is about to end. Accepting an invitation, restoring a member, deleting a
// team and granting instance admin all reach the user row last, so these come
// first; when one of them still deadlocks with the end, retryOnDeadlock retries
// the end.
//
// Writing in a workspace may check its user before its team: Postgres runs the
// foreign-key checks in trigger-name order, each taking FOR KEY SHARE. That is
// safe because nothing here conflicts with FOR KEY SHARE: the private
// workspaces are locked FOR NO KEY UPDATE, not FOR UPDATE (#1989). That is
// enough as long as neither transaction that takes these locks (the admin
// delete and the account purge) deletes a private workspace or changes its id;
// since #1979 the workspace is frozen, not deleted. A path that deletes it
// again inside one of them needs FOR UPDATE, and with it the deadlock of a
// writer that checks the user first.
var accountSurroundings = []accountStatement{
	{"organizations", `
		SELECT 1 FROM organizations
		WHERE id IN (SELECT organization_id FROM organization_members WHERE user_id = $1)
		ORDER BY id FOR NO KEY UPDATE`},
	{"private workspaces", `SELECT 1 FROM teams WHERE owner_id = $1 AND is_personal ORDER BY id FOR NO KEY UPDATE`},
	{"joined teams", `
		SELECT 1 FROM teams
		WHERE id IN (SELECT team_id FROM team_members WHERE user_id = $1
			UNION SELECT default_team_id FROM organization_members WHERE user_id = $1)
		ORDER BY id FOR KEY SHARE`},
}

// lockAccountSurroundings takes the accountSurroundings locks on tx.
func lockAccountSurroundings(ctx context.Context, tx *sql.Tx, userID string) error {
	for _, lock := range accountSurroundings {
		if _, err := tx.ExecContext(ctx, lock.query, userID); err != nil {
			return fmt.Errorf("failed to lock the %s of an account that ends: %w", lock.what, err)
		}
	}
	if _, err := tx.ExecContext(ctx, `LOCK TABLE instance_admins IN ROW EXCLUSIVE MODE`); err != nil {
		return fmt.Errorf("failed to lock the instance admins: %w", err)
	}
	return nil
}

// steps are the statements that end the account, in order.
func (o accountRetirement) steps() []accountStatement {
	steps := accountRetirementSteps
	if o.freezeMemberships {
		steps = slices.Concat(steps, freezeMembershipSteps)
	}
	if o.ownHistory {
		steps = slices.Concat(steps, ownHistorySteps)
	}
	return steps
}

// retireAccount ends an account on tx. The user row stays, without personal
// data, so that what the account wrote keeps its author. The caller holds the
// lock on the user row and has checked that the account may end.
func retireAccount(ctx context.Context, tx *sql.Tx, userID string, opts accountRetirement) error {
	// The locks the account holds end with it, so record them first.
	if err := recordUnlocksForDeletedUser(ctx, tx, userID); err != nil {
		return err
	}
	if _, err := revokeAPIAccess(ctx, tx, userID); err != nil {
		return err
	}
	for _, step := range opts.steps() {
		if _, err := tx.ExecContext(ctx, step.query, userID); err != nil {
			return fmt.Errorf("failed to %s of a retired account: %w", step.what, err)
		}
	}
	if opts.freezeMemberships {
		if _, err := tx.ExecContext(ctx, `
			UPDATE organization_members om
			SET removed_at = now(),
				purge_after = now() + make_interval(days => $2),
				updated_at = now(),
				default_team_id = (
					SELECT t.id FROM teams t
					WHERE t.organization_id = om.organization_id AND t.owner_id = om.user_id AND t.is_personal
				)
			WHERE om.user_id = $1 AND om.removed_at IS NULL`,
			userID, deletedAccountWorkspaceRetentionDays); err != nil {
			return fmt.Errorf("failed to freeze the organization memberships of a retired account: %w", err)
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
