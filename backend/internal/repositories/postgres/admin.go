package postgres

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"strings"

	"github.com/Masterminds/squirrel"
	"github.com/lib/pq"

	"github.com/vibexp/vibexp/internal/database"
	"github.com/vibexp/vibexp/internal/models"
	"github.com/vibexp/vibexp/internal/repositories"
)

// AdminRepository implements the repositories.AdminRepository interface for
// PostgreSQL.
type AdminRepository struct {
	db *database.DB
}

// NewAdminRepository creates a new AdminRepository.
func NewAdminRepository(db *database.DB) repositories.AdminRepository {
	return &AdminRepository{
		db: db,
	}
}

// instanceCountsQuery gathers every instance-wide total in a single round-trip
// via correlated scalar subqueries. Table names are hardcoded (not user input),
// so there is no injection surface. Users are the accounts that were not deleted.
const instanceCountsQuery = `
SELECT
	(SELECT COUNT(*) FROM users WHERE status <> 'deleted') AS users,
	(SELECT COUNT(*) FROM teams)     AS teams,
	(SELECT COUNT(*) FROM prompts)   AS prompts,
	(SELECT COUNT(*) FROM artifacts) AS artifacts,
	(SELECT COUNT(*) FROM memories)  AS memories
`

// GetInstanceCounts returns unscoped totals for the top-level entities.
func (r *AdminRepository) GetInstanceCounts(ctx context.Context) (models.InstanceCounts, error) {
	var counts models.InstanceCounts
	err := r.db.QueryRowContext(ctx, instanceCountsQuery).Scan(
		&counts.Users,
		&counts.Teams,
		&counts.Prompts,
		&counts.Artifacts,
		&counts.Memories,
	)
	if err != nil {
		return models.InstanceCounts{}, fmt.Errorf("failed to query instance counts: %w", err)
	}
	return counts, nil
}

// CountTeamsWithSearchSettingsOverride returns how many teams store search
// settings of their own. team_search_settings is keyed by team_id, so one row
// is one team.
func (r *AdminRepository) CountTeamsWithSearchSettingsOverride(ctx context.Context) (int, error) {
	var n int
	if err := r.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM team_search_settings`).Scan(&n); err != nil {
		return 0, fmt.Errorf("failed to count teams with search settings: %w", err)
	}
	return n, nil
}

// CountTeamsWithAISummarySettingsOverride returns how many teams store AI
// summary settings of their own. team_ai_summary_settings is keyed by team_id,
// so one row is one team.
func (r *AdminRepository) CountTeamsWithAISummarySettingsOverride(ctx context.Context) (int, error) {
	var n int
	if err := r.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM team_ai_summary_settings`).Scan(&n); err != nil {
		return 0, fmt.Errorf("failed to count teams with AI summary settings: %w", err)
	}
	return n, nil
}

// applyAdminWhere attaches the shared conditions to a select builder, skipping
// an empty conjunction (squirrel would emit a dangling "WHERE" for it).
func applyAdminWhere(sb squirrel.SelectBuilder, where squirrel.And) squirrel.SelectBuilder {
	if len(where) == 0 {
		return sb
	}
	return sb.Where(where)
}

// adminSortDirection maps the allowlisted sort_order enum to SQL. Anything
// other than "asc" (including the empty default) sorts descending.
func adminSortDirection(sortOrder string) string {
	if strings.EqualFold(sortOrder, "asc") {
		return "ASC"
	}
	return "DESC"
}

// adminPageBounds converts page/limit into the unsigned LIMIT/OFFSET squirrel
// requires, clamping first (the same guard as prompt.go queryList): negative
// paging inputs would otherwise wrap to huge values, and two negative factors
// would multiply into a bogus positive offset. Contract: a non-positive limit
// emits LIMIT 0 (empty page); the service clamps to page>=1, limit in [1,100].
func adminPageBounds(page, limit int) (boundedLimit, offset uint64) {
	if limit > 0 {
		boundedLimit = uint64(limit)
	}
	if page > 1 && limit > 0 {
		if raw := (page - 1) * limit; raw > 0 {
			offset = uint64(raw)
		}
	}
	return boundedLimit, offset
}

// adminInternalIdentityProviders is internalIdentityProviders as an SQL list,
// for the si aggregate above. Both values are package constants, so nothing
// from a request reaches the query text; TestAdminInternalIdentityProvidersSQL
// keeps the two in step.
const adminInternalIdentityProviders = "'" + models.LegacyGoogleIdentityProvider + "', '" +
	models.DevIdentityProvider + "'"

// Aggregate expressions over adminUserStatsCTE, shared by the projection, the
// filters and the sort allowlist so the three can never disagree.
const (

	// Sign-in state (#1436). An account has a way in when it has a password
	// (cr) or any identity at all, internal ones included (si.n): a dev-login
	// or legacy row still means somebody signed in. The listed methods leave
	// the internal ones out. A retired account (status deleted, #1748) has had
	// both removed, but it is not waiting to be set up, so it is never pending
	// (#1831).
	colUserHasLocalSignIn  = "(cr.user_id IS NOT NULL)"
	colUserLocalSignInOff  = "COALESCE(cr.disabled, false)"
	colUserIdentityMethods = "COALESCE(si.providers, '{}')"
	colUserPendingSetup    = "(u.status <> 'deleted' AND cr.user_id IS NULL AND COALESCE(si.n, 0) = 0)"
)

// appendAdminCountRange appends the inclusive bounds of r on the aggregate
// expression col. An open bound adds nothing. Reusable by the team and project
// listings (#1138, #1143).
func appendAdminCountRange(where squirrel.And, col string, r repositories.AdminCountRange) squirrel.And {
	if r.Min != nil {
		where = append(where, squirrel.GtOrEq{col: *r.Min})
	}
	if r.Max != nil {
		where = append(where, squirrel.LtOrEq{col: *r.Max})
	}
	return where
}

// eachAdminListRow runs an admin listing query and calls fn for each scanned
// row, stopping at the first scan, callback or iteration error. The rows are
// closed on every path, which is what releases the connection when an export's
// consumer goes away mid-stream.
func eachAdminListRow[T any](
	ctx context.Context, r *AdminRepository, sb squirrel.SelectBuilder, noun string,
	scan func(*sql.Rows) (T, error), fn func(T) error,
) error {
	rows, err := r.runAdminListQuery(ctx, sb, noun)
	if err != nil {
		return err
	}
	defer closeAdminListRows(rows, noun)

	for rows.Next() {
		item, scanErr := scan(rows)
		if scanErr != nil {
			return fmt.Errorf("failed to scan admin %s: %w", noun, scanErr)
		}
		if fnErr := fn(item); fnErr != nil {
			return fnErr
		}
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("failed to iterate admin %ss: %w", noun, err)
	}
	return nil
}

// collectAdminListRows is eachAdminListRow gathering every row into a non-nil
// slice, for the paginated page queries.
func collectAdminListRows[T any](
	ctx context.Context, r *AdminRepository, sb squirrel.SelectBuilder, noun string,
	scan func(*sql.Rows) (T, error),
) ([]T, error) {
	out := make([]T, 0)
	err := eachAdminListRow(ctx, r, sb, noun, scan, func(item T) error {
		out = append(out, item)
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// runAdminListQuery renders and runs an admin listing page query; noun ("user",
// "team") only shapes the error text.
func (r *AdminRepository) runAdminListQuery(
	ctx context.Context, sb squirrel.SelectBuilder, noun string,
) (*sql.Rows, error) {
	query, args, err := sb.ToSql()
	if err != nil {
		return nil, fmt.Errorf("failed to build admin %s list query: %w", noun, err)
	}
	rows, err := r.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("failed to list %ss: %w", noun, err)
	}
	return rows, nil
}

// closeAdminListRows closes a listing's rows, logging (not returning) a close
// error, as every repository in this package does.
func closeAdminListRows(rows *sql.Rows, noun string) {
	if closeErr := rows.Close(); closeErr != nil {
		slog.Error("Failed to close admin "+noun+" rows", "error", closeErr)
	}
}

// adminUserOrganizationsQuery returns the organizations a user is an active
// member of, by name. A membership that was ended (removed_at) is not one. It
// selects nothing else of the organization: not the user's role in it, no team.
const adminUserOrganizationsQuery = `
SELECT o.id, o.name
FROM organization_members om
JOIN organizations o ON o.id = om.organization_id
WHERE om.user_id = $1 AND om.removed_at IS NULL
ORDER BY o.name, o.id
`

// GetUserDetailByEmail implements repositories.AdminRepository. users.email is
// unique and stored normalised, so the comparison is an exact one.
func (r *AdminRepository) GetUserDetailByEmail(
	ctx context.Context, email string,
) (*models.AdminUserDetail, error) {
	var id string
	err := r.db.QueryRowContext(ctx, `SELECT id FROM users WHERE email = $1`, email).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("failed to look up admin user by email: %w", err)
	}
	return r.GetUserDetail(ctx, id)
}

// GetUserDetail returns one user with the organizations they belong to, or
// (nil, nil) when no user with that id exists.
func (r *AdminRepository) GetUserDetail(
	ctx context.Context, id string,
) (*models.AdminUserDetail, error) {
	var detail models.AdminUserDetail
	var identities pq.StringArray
	err := r.db.QueryRowContext(ctx, adminUserDetailQuery, id).Scan(
		&detail.ID, &detail.Email, &detail.Name, &detail.IDPProvider, &detail.Status, &detail.CreatedAt,
		&detail.EmailVerifiedAt,
		&detail.SignIn.HasPassword, &detail.SignIn.PasswordDisabled, &identities, &detail.SignIn.PendingSetup,
	)
	detail.SignIn.Methods = adminSignInMethods(detail.SignIn.HasPassword, identities)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("failed to query admin user: %w", err)
	}

	rows, err := r.db.QueryContext(ctx, adminUserOrganizationsQuery, id)
	if err != nil {
		return nil, fmt.Errorf("failed to query user organizations: %w", err)
	}
	defer func() {
		if closeErr := rows.Close(); closeErr != nil {
			slog.Error("Failed to close user organization rows", "error", closeErr)
		}
	}()

	detail.Organizations = make([]models.AdminUserOrganization, 0)
	for rows.Next() {
		var o models.AdminUserOrganization
		if scanErr := rows.Scan(&o.ID, &o.Name); scanErr != nil {
			return nil, fmt.Errorf("failed to scan user organization: %w", scanErr)
		}
		detail.Organizations = append(detail.Organizations, o)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("failed to iterate user organizations: %w", err)
	}
	return &detail, nil
}

// adminUserDetailQuery reads one user with its sign-in state, from the same
// aggregates and expressions as the listing so the two cannot disagree.
var adminUserDetailQuery = `SELECT u.id, u.email, u.name, u.idp_provider, u.status, u.created_at, ` +
	`u.email_verified_at, ` +
	colUserHasLocalSignIn + `, ` + colUserLocalSignInOff + `, ` + colUserIdentityMethods + `, ` +
	colUserPendingSetup + `
	FROM users u
	LEFT JOIN (SELECT user_id, COUNT(*) AS n,
			COALESCE(array_agg(DISTINCT provider ORDER BY provider)
				FILTER (WHERE provider NOT IN (` + adminInternalIdentityProviders + `)), '{}') AS providers
		FROM user_identities WHERE user_id = $1 GROUP BY user_id) si ON si.user_id = u.id
	LEFT JOIN (SELECT user_id, disabled_at IS NOT NULL AS disabled FROM user_credentials
		WHERE user_id = $1) cr ON cr.user_id = u.id
	WHERE u.id = $1`

// adminSignInMethods is an account's sign-in methods as listed to an admin:
// "password" first when it has one, then its identity providers.
func adminSignInMethods(hasPassword bool, identities []string) []string {
	methods := make([]string, 0, len(identities)+1)
	if hasPassword {
		methods = append(methods, models.LocalSignInMethod)
	}
	return append(methods, identities...)
}

// UpdateUserStatus sets a user's lifecycle status, reporting whether a row was
// actually matched so the caller can 404 an unknown id without a second query.
// The status value is written as a bound parameter and additionally constrained
// by the users_status_check CHECK constraint, so an unexpected value fails at
// the database rather than being stored.
func (r *AdminRepository) UpdateUserStatus(ctx context.Context, id, status string) (bool, error) {
	result, err := r.db.ExecContext(ctx,
		"UPDATE users SET status = $1, updated_at = NOW() WHERE id = $2 AND status <> 'deleted'", status, id)
	if err != nil {
		return false, fmt.Errorf("failed to update user status: %w", err)
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return false, fmt.Errorf("failed to read affected rows for user status update: %w", err)
	}
	return affected > 0, nil
}

// adminUserDeleteBlockersQuery lists the shared teams a user owns, also those
// without another member: a team never ends as a side effect of deleting an
// account (#1912). It needs a new owner or has to be deleted on purpose first.
// Private workspaces are left out, they go with the account.
//
// Ownership predicate only; no role predicate (decision D3).
const adminUserDeleteBlockersQuery = `
SELECT t.id, t.name, (SELECT COUNT(*) FROM team_members tm WHERE tm.team_id = t.id)
FROM teams t
WHERE t.owner_id = $1
  AND t.is_personal = false
ORDER BY t.name, t.id
`

// DeleteUserIfUnblocked implements repositories.AdminRepository.
//
// The checks and the retirement share one transaction, and its locks make them
// hold: with the user row locked, no team can be given to the user until this
// commits, and afterwards a transfer or a new team finds no membership. The
// organizations and teams are locked before the user row, as other paths do. It
// runs at READ COMMITTED on purpose, so that each check reads what was committed
// while it waited for a lock.
func (r *AdminRepository) DeleteUserIfUnblocked(
	ctx context.Context, id string, deleteObjects func(keys []string) error,
) (blockers []models.AdminDeleteBlocker, found bool, err error) {
	err = retryOnDeadlock(func() error {
		blockers, found, err = r.deleteUserIfUnblocked(ctx, id, deleteObjects)
		return err
	})
	return blockers, found, err
}

func (r *AdminRepository) deleteUserIfUnblocked(
	ctx context.Context, id string, deleteObjects func(keys []string) error,
) ([]models.AdminDeleteBlocker, bool, error) {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, false, fmt.Errorf("failed to begin delete transaction: %w", err)
	}
	defer func() {
		if rollbackErr := tx.Rollback(); rollbackErr != nil && !errors.Is(rollbackErr, sql.ErrTxDone) {
			slog.Error("Failed to roll back admin user delete transaction", "error", rollbackErr)
		}
	}()

	blockers, found, err := lockAndCheckUserToDelete(ctx, tx, id)
	if err != nil || !found || len(blockers) > 0 {
		return blockers, found, err
	}
	err = retireAccount(ctx, tx, id, accountRetirement{
		memberships: true, ownHistory: true, workspaces: true, deleteObjects: deleteObjects,
	})
	if err != nil {
		return nil, false, fmt.Errorf("failed to delete user: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return nil, false, fmt.Errorf("failed to commit user delete: %w", err)
	}
	return nil, true, nil
}

// lockAndCheckUserToDelete takes the locks of a delete and reports what stands
// in its way: blocking teams, an error, or found=false for an unknown id.
func lockAndCheckUserToDelete(ctx context.Context, tx *sql.Tx, id string) ([]models.AdminDeleteBlocker, bool, error) {
	if err := lockAccountSurroundings(ctx, tx, id); err != nil {
		return nil, false, err
	}
	// Reported only when no team blocks the delete: the teams come with a list.
	ownerErr := guardOnlyOrganizationOwner(ctx, tx, id)
	if ownerErr != nil && !errors.Is(ownerErr, repositories.ErrOnlyOrganizationOwner) {
		return nil, false, ownerErr
	}

	var status string
	err := tx.QueryRowContext(ctx, `SELECT status FROM users WHERE id = $1 FOR UPDATE`, id).Scan(&status)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, fmt.Errorf("failed to lock the user to delete: %w", err)
	}
	if status == models.UserStatusDeleted {
		return nil, true, repositories.ErrUserAlreadyDeleted
	}

	blockers, err := scanDeleteBlockers(ctx, tx, id)
	if err != nil {
		return nil, false, err
	}
	if len(blockers) == 0 && ownerErr != nil {
		return nil, false, ownerErr
	}
	return blockers, true, nil
}

// The three statements that write the lock history of an account deletion
// (issue #1290), one whole literal per lockable table. Ending an account
// releases every lock it holds, and each of these records that release as an
// unlock event first, so the history does not show a lock that silently stopped
// existing. actor_user_id stays NULL: nobody unlocked the resource.
const (
	adminUserDeletePromptUnlocksSQL = `
		INSERT INTO resource_lock_events (team_id, resource_type, resource_id, action)
		SELECT team_id, 'prompt', id, 'unlock' FROM prompts WHERE locked_by = $1`

	adminUserDeleteBlueprintUnlocksSQL = `
		INSERT INTO resource_lock_events (team_id, resource_type, resource_id, action)
		SELECT team_id, 'blueprint', id, 'unlock' FROM blueprints WHERE locked_by = $1`

	adminUserDeleteArtifactUnlocksSQL = `
		INSERT INTO resource_lock_events (team_id, resource_type, resource_id, action)
		SELECT team_id, 'artifact', id, 'unlock' FROM artifacts WHERE locked_by = $1`
)

// recordUnlocksForDeletedUser writes one unlock event per lock the user holds,
// on the transaction that is about to end the account.
func recordUnlocksForDeletedUser(ctx context.Context, tx *sql.Tx, userID string) error {
	for _, query := range []string{
		adminUserDeletePromptUnlocksSQL,
		adminUserDeleteBlueprintUnlocksSQL,
		adminUserDeleteArtifactUnlocksSQL,
	} {
		if _, err := tx.ExecContext(ctx, query, userID); err != nil {
			return fmt.Errorf("failed to record unlock events for deleted user: %w", err)
		}
	}
	return nil
}

// scanDeleteBlockers runs the blocker query on the supplied executor.
func scanDeleteBlockers(
	ctx context.Context, tx *sql.Tx, userID string,
) ([]models.AdminDeleteBlocker, error) {
	rows, err := tx.QueryContext(ctx, adminUserDeleteBlockersQuery, userID)
	if err != nil {
		return nil, fmt.Errorf("failed to query delete blockers: %w", err)
	}
	defer func() {
		if closeErr := rows.Close(); closeErr != nil {
			slog.Error("Failed to close delete blocker rows", "error", closeErr)
		}
	}()

	blockers := make([]models.AdminDeleteBlocker, 0)
	for rows.Next() {
		var b models.AdminDeleteBlocker
		if scanErr := rows.Scan(&b.TeamID, &b.TeamName, &b.MemberCount); scanErr != nil {
			return nil, fmt.Errorf("failed to scan delete blocker: %w", scanErr)
		}
		blockers = append(blockers, b)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("failed to iterate delete blockers: %w", err)
	}
	return blockers, nil
}

// UpdateUserName updates the only user field an instance admin may edit. The
// signature is deliberately narrow: email and the IdP identity fields are owned
// by the identity provider, so making them unrepresentable here is stronger than
// rejecting them at the edge. Reports false when no user with that id exists or
// the account was deleted.
func (r *AdminRepository) UpdateUserName(ctx context.Context, id, name string) (bool, error) {
	result, err := r.db.ExecContext(ctx,
		"UPDATE users SET name = $1, updated_at = NOW() WHERE id = $2 AND status <> 'deleted'", name, id)
	if err != nil {
		return false, fmt.Errorf("failed to update user name: %w", err)
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return false, fmt.Errorf("failed to read affected rows for user name update: %w", err)
	}
	return affected > 0, nil
}
