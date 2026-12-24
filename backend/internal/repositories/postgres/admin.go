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
// so there is no injection surface.
const instanceCountsQuery = `
SELECT
	(SELECT COUNT(*) FROM users)     AS users,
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

// Column identifiers shared by the admin user and team listings' projections,
// filters and sort clauses.
const (
	colUserEmail       = "u.email"
	colUserName        = "u.name"
	colUserIDPProvider = "u.idp_provider"
	colUserStatus      = "u.status"
	colUserCreatedAt   = "u.created_at"
	colTeamCreatedAt   = "t.created_at"
)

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

// # The admin list count-aggregate pattern (#1133)
//
// The admin user listing exposes eleven per-user aggregates (teams, projects and
// nine authored-resource types) that can each be filtered and sorted on. The
// team (#1138) and project (#1143) listings copy this shape, so its rules are
// stated here once:
//
//  1. One CTE per source table, pre-aggregated and GROUP BY'd on the key the
//     listing joins on (here the author column). Each yields (user_id, n) plus,
//     for resource tables, last_at = MAX(<created column>).
//  2. Every CTE is LEFT JOINed 1:1 onto the listing's base table. Because each
//     CTE is unique on its join key there is no row fan-out, hence no outer
//     GROUP BY and no COUNT(DISTINCT). Joining the raw tables instead would
//     multiply rows across every extra LEFT JOIN.
//  3. Filters are plain WHERE predicates on COALESCE(alias.n, 0) — never HAVING —
//     so they compose with the base table's own predicates unchanged.
//  4. A `timestamp without time zone` column (memories.created_at) is normalized
//     INSIDE its CTE (`MAX(created_at) AT TIME ZONE 'UTC'`, which assumes UTC and
//     yields an aware value; see the admin_dashboard.go header). Every last_at is
//     then timestamptz, so no bound placeholder ever meets a naive column and the
//     split-placeholder rule does not arise.
//  5. The count query and the page query share one FROM builder and one WHERE
//     builder, so total_count always equals the rows the filter can page through.
//     An aggregate no predicate references is dropped by the planner's join
//     removal (a LEFT JOIN to a subquery unique on the join key), so an
//     unfiltered count still plans as a scan of the base table alone.
//  6. Sort keys map to constant expressions through an allowlist; the request's
//     sort_by never reaches the query text. Nullable sort keys use NULLS LAST.
//  7. Every row counts regardless of status or archive state, matching the
//     dashboard and project-detail counts.
//
// None of the source tables is soft-deleted. feed_items has no created_at: its
// creation time is posted_at. attachments.user_id is nullable (ON DELETE SET
// NULL), and rows without an author count for nobody.
const adminUserStatsCTE = `WITH
	tc AS (SELECT user_id, COUNT(*) AS n FROM team_members GROUP BY user_id),
	pj AS (SELECT user_id, COUNT(*) AS n FROM projects GROUP BY user_id),
	pr AS (SELECT user_id, COUNT(*) AS n, MAX(created_at) AS last_at FROM prompts GROUP BY user_id),
	me AS (SELECT user_id, COUNT(*) AS n, MAX(created_at) AT TIME ZONE 'UTC' AS last_at
		FROM memories GROUP BY user_id),
	ar AS (SELECT user_id, COUNT(*) AS n, MAX(created_at) AS last_at FROM artifacts GROUP BY user_id),
	bp AS (SELECT user_id, COUNT(*) AS n, MAX(created_at) AS last_at FROM blueprints GROUP BY user_id),
	ag AS (SELECT user_id, COUNT(*) AS n, MAX(created_at) AS last_at FROM agents GROUP BY user_id),
	fd AS (SELECT created_by_user_id AS user_id, COUNT(*) AS n, MAX(created_at) AS last_at
		FROM feeds GROUP BY created_by_user_id),
	fi AS (SELECT posted_by_user_id AS user_id, COUNT(*) AS n, MAX(posted_at) AS last_at
		FROM feed_items GROUP BY posted_by_user_id),
	cm AS (SELECT user_id, COUNT(*) AS n, MAX(created_at) AS last_at FROM comments GROUP BY user_id),
	att AS (SELECT user_id, COUNT(*) AS n, MAX(created_at) AS last_at
		FROM attachments WHERE user_id IS NOT NULL GROUP BY user_id),
	si AS (SELECT user_id,
			COUNT(*) AS n,
			COALESCE(array_agg(DISTINCT provider ORDER BY provider)
				FILTER (WHERE provider NOT IN (` + adminInternalIdentityProviders + `)), '{}') AS providers
		FROM user_identities GROUP BY user_id),
	cr AS (SELECT user_id, disabled_at IS NOT NULL AS disabled FROM user_credentials)`

// adminInternalIdentityProviders is internalIdentityProviders as an SQL list,
// for the si aggregate above. Both values are package constants, so nothing
// from a request reaches the query text; TestAdminInternalIdentityProvidersSQL
// keeps the two in step.
const adminInternalIdentityProviders = "'" + models.LegacyGoogleIdentityProvider + "', '" +
	models.DevIdentityProvider + "'"

// adminUserStatsAliases are the CTE aliases of adminUserStatsCTE, each LEFT
// JOINed onto users on user_id.
var adminUserStatsAliases = []string{"tc", "pj", "pr", "me", "ar", "bp", "ag", "fd", "fi", "cm", "att", "si", "cr"}

// Aggregate expressions over adminUserStatsCTE, shared by the projection, the
// filters and the sort allowlist so the three can never disagree.
const (
	colUserTeamCount       = "COALESCE(tc.n, 0)"
	colUserProjectCount    = "COALESCE(pj.n, 0)"
	colUserPromptCount     = "COALESCE(pr.n, 0)"
	colUserMemoryCount     = "COALESCE(me.n, 0)"
	colUserArtifactCount   = "COALESCE(ar.n, 0)"
	colUserBlueprintCount  = "COALESCE(bp.n, 0)"
	colUserAgentCount      = "COALESCE(ag.n, 0)"
	colUserFeedCount       = "COALESCE(fd.n, 0)"
	colUserFeedItemCount   = "COALESCE(fi.n, 0)"
	colUserCommentCount    = "COALESCE(cm.n, 0)"
	colUserAttachmentCount = "COALESCE(att.n, 0)"

	colUserTotalResourceCount = "(" + colUserPromptCount + " + " + colUserMemoryCount + " + " +
		colUserArtifactCount + " + " + colUserBlueprintCount + " + " + colUserAgentCount + " + " +
		colUserFeedCount + " + " + colUserFeedItemCount + " + " + colUserCommentCount + " + " +
		colUserAttachmentCount + ")"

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

	// GREATEST ignores NULLs, so this is NULL only for a user with no resources.
	colUserLastResourceCreatedAt = "GREATEST(pr.last_at, me.last_at, ar.last_at, bp.last_at, " +
		"ag.last_at, fd.last_at, fi.last_at, cm.last_at, att.last_at)"
)

// adminUserListSelectColumns is the projection for the admin user listing, in
// the order queryAdminUsers scans it. No role predicate (decision D3) — the
// team_members aggregate is keyed on user_id only.
var adminUserListSelectColumns = []string{
	"u.id", colUserEmail, colUserName, colUserIDPProvider, colUserStatus, colUserCreatedAt,
	colUserTeamCount + " AS team_count",
	colUserProjectCount + " AS project_count",
	colUserPromptCount + " AS prompt_count",
	colUserMemoryCount + " AS memory_count",
	colUserArtifactCount + " AS artifact_count",
	colUserBlueprintCount + " AS blueprint_count",
	colUserAgentCount + " AS agent_count",
	colUserFeedCount + " AS feed_count",
	colUserFeedItemCount + " AS feed_item_count",
	colUserCommentCount + " AS comment_count",
	colUserAttachmentCount + " AS attachment_count",
	colUserTotalResourceCount + " AS total_resource_count",
	colUserLastResourceCreatedAt + " AS last_resource_created_at",
	colUserHasLocalSignIn + " AS has_password",
	colUserLocalSignInOff + " AS password_disabled",
	colUserIdentityMethods + " AS identity_methods",
	colUserPendingSetup + " AS pending_setup",
}

// adminUserSortColumns is the ORDER BY allowlist: sort_by enum value -> fixed
// expression. Anything absent falls back to u.created_at.
var adminUserSortColumns = map[string]string{
	"email":                    colUserEmail,
	"name":                     colUserName,
	"created_at":               colUserCreatedAt,
	"team_count":               colUserTeamCount,
	"project_count":            colUserProjectCount,
	"prompt_count":             colUserPromptCount,
	"memory_count":             colUserMemoryCount,
	"artifact_count":           colUserArtifactCount,
	"blueprint_count":          colUserBlueprintCount,
	"agent_count":              colUserAgentCount,
	"feed_count":               colUserFeedCount,
	"feed_item_count":          colUserFeedItemCount,
	"comment_count":            colUserCommentCount,
	"attachment_count":         colUserAttachmentCount,
	"total_resource_count":     colUserTotalResourceCount,
	"last_resource_created_at": colUserLastResourceCreatedAt,
}

// adminUserListFrom is the FROM/JOIN shared by the count and page queries: the
// aggregate CTEs plus one 1:1 LEFT JOIN each onto users.
func adminUserListFrom(sb squirrel.SelectBuilder) squirrel.SelectBuilder {
	sb = sb.Prefix(adminUserStatsCTE).From("users u")
	for _, alias := range adminUserStatsAliases {
		sb = sb.LeftJoin(alias + " ON " + alias + ".user_id = u.id")
	}
	return sb
}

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

// appendPendingSetupFilter keeps only accounts that are (true) or are not
// (false) waiting to be set up; nil adds nothing. A retired account is never
// pending, so false includes it.
func appendPendingSetupFilter(where squirrel.And, pendingSetup *bool) squirrel.And {
	switch {
	case pendingSetup == nil:
		return where
	case *pendingSetup:
		return append(where, squirrel.Expr(colUserPendingSetup))
	default:
		return append(where, squirrel.Expr("NOT "+colUserPendingSetup))
	}
}

// buildAdminUserWhere builds the shared WHERE conditions for the admin user
// listing. The count and page queries consume the same conditions over the same
// FROM (adminUserListFrom), so the pagination envelope can never diverge from
// the returned rows.
func buildAdminUserWhere(filters repositories.AdminUserFilters) squirrel.And {
	where := squirrel.And{}

	if filters.Search != nil && *filters.Search != "" {
		term := "%" + *filters.Search + "%"
		where = append(where, squirrel.Expr("(u.email ILIKE ? OR u.name ILIKE ?)", term, term))
	}
	where = appendPendingSetupFilter(where, filters.PendingSetup)
	if filters.IDPProvider != nil && *filters.IDPProvider != "" {
		where = append(where, squirrel.Eq{colUserIDPProvider: *filters.IDPProvider})
	}
	if filters.Status != nil && *filters.Status != "" {
		where = append(where, squirrel.Eq{colUserStatus: *filters.Status})
	}
	if filters.CreatedFrom != nil {
		where = append(where, squirrel.GtOrEq{colUserCreatedAt: *filters.CreatedFrom})
	}
	if filters.CreatedTo != nil {
		where = append(where, squirrel.LtOrEq{colUserCreatedAt: *filters.CreatedTo})
	}

	for _, cr := range []struct {
		col string
		r   repositories.AdminCountRange
	}{
		{colUserTeamCount, filters.TeamCount},
		{colUserProjectCount, filters.ProjectCount},
		{colUserPromptCount, filters.PromptCount},
		{colUserMemoryCount, filters.MemoryCount},
		{colUserArtifactCount, filters.ArtifactCount},
		{colUserBlueprintCount, filters.BlueprintCount},
		{colUserAgentCount, filters.AgentCount},
		{colUserFeedCount, filters.FeedCount},
		{colUserFeedItemCount, filters.FeedItemCount},
		{colUserCommentCount, filters.CommentCount},
		{colUserAttachmentCount, filters.AttachmentCount},
		{colUserTotalResourceCount, filters.TotalResourceCount},
	} {
		where = appendAdminCountRange(where, cr.col, cr.r)
	}

	// A NULL GREATEST (no resources) fails both comparisons, so such users never
	// match a last-resource bound.
	if filters.LastResourceCreatedFrom != nil {
		where = append(where, squirrel.GtOrEq{colUserLastResourceCreatedAt: *filters.LastResourceCreatedFrom})
	}
	if filters.LastResourceCreatedTo != nil {
		where = append(where, squirrel.LtOrEq{colUserLastResourceCreatedAt: *filters.LastResourceCreatedTo})
	}

	return where
}

// buildAdminUserOrderBy builds the ORDER BY clause from an allowlist. This is an
// SQL-injection control: the request's sort_by never reaches the query text, only
// an expression selected from adminUserSortColumns. The u.id tie-breaker keeps
// paging stable when the sort column has duplicates. last_resource_created_at is
// NULL for users with no resources; NULLS LAST keeps them at the end in both
// directions.
func buildAdminUserOrderBy(filters repositories.AdminUserFilters) string {
	column, ok := adminUserSortColumns[filters.SortBy]
	if !ok {
		column = colUserCreatedAt
	}
	clause := column + " " + adminSortDirection(filters.SortOrder)
	if column == colUserLastResourceCreatedAt {
		clause += " NULLS LAST"
	}
	return clause + ", u.id"
}

// ListUsers returns a page of users matching the filters with their team,
// project and resource counts, plus the total count of the filtered set.
func (r *AdminRepository) ListUsers(
	ctx context.Context, filters repositories.AdminUserFilters,
) ([]models.AdminUserListItem, int, error) {
	where := buildAdminUserWhere(filters)

	totalCount, err := r.countAdminUsers(ctx, where)
	if err != nil {
		return nil, 0, err
	}

	users, err := r.queryAdminUsers(ctx, where, filters)
	if err != nil {
		return nil, 0, err
	}

	return users, totalCount, nil
}

// countAdminUsers counts users matching the shared WHERE conditions over the
// same aggregate FROM as the page query. Aggregates no predicate references are
// removed by the planner (rule 5 of the pattern above), so an unfiltered count
// costs a scan of users alone.
func (r *AdminRepository) countAdminUsers(ctx context.Context, where squirrel.And) (int, error) {
	query, args, err := applyAdminWhere(adminUserListFrom(psql.Select("COUNT(*)")), where).ToSql()
	if err != nil {
		return 0, fmt.Errorf("failed to build admin user count query: %w", err)
	}

	var totalCount int
	if scanErr := r.db.QueryRowContext(ctx, query, args...).Scan(&totalCount); scanErr != nil {
		return 0, fmt.Errorf("failed to count users: %w", scanErr)
	}
	return totalCount, nil
}

// queryAdminUsers runs the paginated page query using the same FROM and WHERE
// conditions as countAdminUsers.
func (r *AdminRepository) queryAdminUsers(
	ctx context.Context, where squirrel.And, filters repositories.AdminUserFilters,
) ([]models.AdminUserListItem, error) {
	limit, offset := adminPageBounds(filters.Page, filters.Limit)
	sb := applyAdminWhere(adminUserListFrom(psql.Select(adminUserListSelectColumns...)), where).
		OrderBy(buildAdminUserOrderBy(filters)).
		Limit(limit).
		Offset(offset)
	return collectAdminListRows(ctx, r, sb, "user", scanAdminUserListItem)
}

// scanAdminUserListItem scans one row of adminUserListSelectColumns. The page
// query and the export stream share it, so their columns cannot drift.
func scanAdminUserListItem(rows *sql.Rows) (models.AdminUserListItem, error) {
	var u models.AdminUserListItem
	rc := &u.ResourceCounts
	var identities pq.StringArray
	err := rows.Scan(
		&u.ID, &u.Email, &u.Name, &u.IDPProvider, &u.Status, &u.CreatedAt, &u.TeamCount, &u.ProjectCount,
		&rc.Prompts, &rc.Memories, &rc.Artifacts, &rc.Blueprints, &rc.Agents,
		&rc.Feeds, &rc.FeedItems, &rc.Comments, &rc.Attachments, &rc.Total,
		&u.LastResourceCreatedAt,
		&u.SignIn.HasPassword, &u.SignIn.PasswordDisabled, &identities, &u.SignIn.PendingSetup,
	)
	u.SignIn.Methods = adminSignInMethods(u.SignIn.HasPassword, identities)
	return u, err
}

// CountUsers returns the size of the filtered user set, from the same count
// query the listing's pagination envelope uses.
func (r *AdminRepository) CountUsers(ctx context.Context, filters repositories.AdminUserFilters) (int, error) {
	return r.countAdminUsers(ctx, buildAdminUserWhere(filters))
}

// StreamUsers calls fn for each user matching the filters, in the listing's
// order, up to limit rows (#1149). It is the listing's page query without
// OFFSET, so an export can never disagree with the list.
func (r *AdminRepository) StreamUsers(
	ctx context.Context, filters repositories.AdminUserFilters, limit int,
	fn func(models.AdminUserListItem) error,
) error {
	sb := applyAdminWhere(adminUserListFrom(psql.Select(adminUserListSelectColumns...)), buildAdminUserWhere(filters)).
		OrderBy(buildAdminUserOrderBy(filters)).
		Limit(adminStreamLimit(limit))
	return eachAdminListRow(ctx, r, sb, "user", scanAdminUserListItem, fn)
}

// adminStreamLimit converts a stream row cap to squirrel's unsigned LIMIT; a
// non-positive cap streams nothing, matching adminPageBounds.
func adminStreamLimit(limit int) uint64 {
	if limit <= 0 {
		return 0
	}
	return uint64(limit)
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

// adminUserMembershipsQuery returns the teams a user belongs to with the user's
// role as a plain column (no role predicate — decision D3).
const adminUserMembershipsQuery = `
SELECT t.id, t.name, tm.role
FROM team_members tm
JOIN teams t ON t.id = tm.team_id
WHERE tm.user_id = $1
ORDER BY t.name, t.id
`

// GetUserDetail returns one user with their team memberships, or (nil, nil) when
// no user with that id exists.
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

	rows, err := r.db.QueryContext(ctx, adminUserMembershipsQuery, id)
	if err != nil {
		return nil, fmt.Errorf("failed to query user memberships: %w", err)
	}
	defer func() {
		if closeErr := rows.Close(); closeErr != nil {
			slog.Error("Failed to close membership rows", "error", closeErr)
		}
	}()

	detail.Memberships = make([]models.AdminTeamMembership, 0)
	for rows.Next() {
		var m models.AdminTeamMembership
		if scanErr := rows.Scan(&m.TeamID, &m.TeamName, &m.Role); scanErr != nil {
			return nil, fmt.Errorf("failed to scan membership: %w", scanErr)
		}
		detail.Memberships = append(detail.Memberships, m)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("failed to iterate memberships: %w", err)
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

// adminTeamMembersQuery returns a team's members with the member's role (plain
// column — no role predicate, decision D3) and join time.
const adminTeamMembersQuery = `
SELECT u.id, u.email, u.name, tm.role, tm.created_at
FROM team_members tm
JOIN users u ON u.id = tm.user_id
WHERE tm.team_id = $1
ORDER BY u.name, u.id
`

// GetTeamDetail returns one team with owner and member list, or (nil, nil) when
// no team with that id exists.
func (r *AdminRepository) GetTeamDetail(
	ctx context.Context, id string,
) (*models.AdminTeamDetail, error) {
	var detail models.AdminTeamDetail
	err := r.db.QueryRowContext(ctx,
		`SELECT t.id, t.name, t.slug, t.is_personal, t.created_at, u.id, u.email, u.name
		 FROM teams t JOIN users u ON u.id = t.owner_id WHERE t.id = $1`, id,
	).Scan(
		&detail.ID, &detail.Name, &detail.Slug, &detail.IsPersonal, &detail.CreatedAt,
		&detail.Owner.ID, &detail.Owner.Email, &detail.Owner.Name,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("failed to query admin team: %w", err)
	}

	rows, err := r.db.QueryContext(ctx, adminTeamMembersQuery, id)
	if err != nil {
		return nil, fmt.Errorf("failed to query team members: %w", err)
	}
	defer func() {
		if closeErr := rows.Close(); closeErr != nil {
			slog.Error("Failed to close team member rows", "error", closeErr)
		}
	}()

	detail.Members = make([]models.AdminTeamMember, 0)
	for rows.Next() {
		var m models.AdminTeamMember
		if scanErr := rows.Scan(&m.UserID, &m.Email, &m.Name, &m.Role, &m.JoinedAt); scanErr != nil {
			return nil, fmt.Errorf("failed to scan team member: %w", scanErr)
		}
		detail.Members = append(detail.Members, m)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("failed to iterate team members: %w", err)
	}
	return &detail, nil
}

// UpdateUserStatus sets a user's lifecycle status, reporting whether a row was
// actually matched so the caller can 404 an unknown id without a second query.
// The status value is written as a bound parameter and additionally constrained
// by the users_status_check CHECK constraint, so an unexpected value fails at
// the database rather than being stored.
func (r *AdminRepository) UpdateUserStatus(ctx context.Context, id, status string) (bool, error) {
	result, err := r.db.ExecContext(ctx,
		"UPDATE users SET status = $1, updated_at = NOW() WHERE id = $2", status, id)
	if err != nil {
		return false, fmt.Errorf("failed to update user status: %w", err)
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return false, fmt.Errorf("failed to read affected rows for user status update: %w", err)
	}
	return affected > 0, nil
}

// adminUserDeleteBlockersQuery lists the SHARED teams a user owns that still
// have another member. These are the teams that make a hard delete unsafe.
//
// Why this exists at all: teams_owner_id_fkey is ON DELETE CASCADE
// (migrations/001_baseline.up.sql:4068), and 19 further constraints cascade FROM
// teams. So deleting a user does not merely remove their own rows — it destroys
// every team they own, and with each shared team, all of its OTHER members'
// data. This query is the guard that makes the endpoint safe rather than a
// data-loss bug with an HTTP interface.
//
// Personal teams are excluded deliberately: they are the user's own workspace
// and are meant to cascade away with them. A shared team the user owns ALONE is
// also fine to cascade — there is nobody else's data in it.
//
// Ownership/count predicate only; no role predicate (decision D3).
const adminUserDeleteBlockersQuery = `
SELECT t.id, t.name, member_counts.count
FROM teams t
JOIN LATERAL (
	SELECT COUNT(*) AS count FROM team_members tm WHERE tm.team_id = t.id
) AS member_counts ON TRUE
WHERE t.owner_id = $1
  AND t.is_personal = false
  AND member_counts.count > 1
ORDER BY t.name, t.id
`

// adminDeleteTxOptions is SERIALIZABLE deliberately, and the whole TOCTOU
// argument for this endpoint rests on it: at a weaker level a member could join
// one of the target's shared teams between the blocker check and the delete, and
// the cascade would destroy their data. Named (rather than inline) so a test can
// assert it — sqlmock ignores tx options, so a silent downgrade to the default
// would otherwise leave every test green while reopening the race.
var adminDeleteTxOptions = &sql.TxOptions{Isolation: sql.LevelSerializable}

// DeleteUserIfUnblocked runs the blocker check and the delete inside ONE
// SERIALIZABLE transaction, returning the blockers when the delete was refused.
//
// The two halves cannot be separate calls. If a member joined one of the user's
// shared teams between an earlier check and this delete, the cascade would
// destroy that member's data — which is precisely the outcome the guard exists
// to prevent. SERIALIZABLE makes Postgres abort one of the two transactions
// instead; a serialization failure surfaces as an error and the admin retries,
// which is the correct outcome for a rare, irreversible, admin-initiated action.
//
// Returns:
//   - (blockers, true, nil)  — refused; blockers is non-empty and NOTHING was deleted
//   - (nil, true, nil)       — deleted
//   - (nil, false, nil)      — no such user (the caller maps this to 404)
//   - ErrOnlyOrganizationOwner — refused; an organization would lose its owner
func (r *AdminRepository) DeleteUserIfUnblocked(
	ctx context.Context, id string, teamDeleted *models.AuditEvent,
) ([]models.AdminDeleteBlocker, bool, error) {
	tx, err := r.db.BeginTx(ctx, adminDeleteTxOptions)
	if err != nil {
		return nil, false, fmt.Errorf("failed to begin delete transaction: %w", err)
	}
	defer func() {
		if rollbackErr := tx.Rollback(); rollbackErr != nil && !errors.Is(rollbackErr, sql.ErrTxDone) {
			slog.Error("Failed to roll back admin user delete transaction", "error", rollbackErr)
		}
	}()

	blockers, err := scanDeleteBlockers(ctx, tx, id)
	if err != nil {
		return nil, false, err
	}
	if len(blockers) > 0 {
		// Refuse and let the deferred rollback undo the (read-only) transaction.
		return blockers, true, nil
	}

	if err = guardOnlyOrganizationOwner(ctx, tx, id); err != nil {
		return nil, false, err
	}

	if err = recordUnlocksForDeletedUser(ctx, tx, id); err != nil {
		return nil, false, err
	}
	if err = recordTeamsOfDeletedUser(ctx, tx, id, teamDeleted); err != nil {
		return nil, false, err
	}

	result, err := tx.ExecContext(ctx, "DELETE FROM users WHERE id = $1", id)
	if err != nil {
		return nil, false, fmt.Errorf("failed to delete user: %w", err)
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return nil, false, fmt.Errorf("failed to read affected rows for user delete: %w", err)
	}
	if affected == 0 {
		return nil, false, nil
	}

	if commitErr := tx.Commit(); commitErr != nil {
		return nil, false, fmt.Errorf("failed to commit user delete: %w", commitErr)
	}
	return nil, true, nil
}

// The three statements that write the lock history of an account deletion
// (issue #1290), one whole literal per lockable table. Deleting a user releases
// every lock they hold -- locked_by is ON DELETE SET NULL -- and each of these
// records that release as an unlock event first, so the history does not show
// a lock that silently stopped existing. actor_user_id stays NULL: nobody
// unlocked the resource, and the foreign key would null the deleted account's
// id anyway.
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
// on the transaction that is about to delete the account. A resource the same
// delete then cascades away keeps its event: the history is built to outlive
// its resource, and goes only with the team.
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

// adminUserDeletedTeamsSQL lists the shared teams that a user's deletion
// cascades to. The blocker check has already refused those with other members.
const adminUserDeletedTeamsSQL = `
	SELECT id, name, organization_id FROM teams WHERE owner_id = $1 AND NOT is_personal ORDER BY name, id`

// recordTeamsOfDeletedUser stores one audit event per shared team that goes
// with the user, on the transaction that is about to delete the account. The
// event also keeps the team's other events in its organization's log, which
// shows those of a deleted team only when it proves that the team was shared.
func recordTeamsOfDeletedUser(ctx context.Context, tx *sql.Tx, userID string, prepared *models.AuditEvent) error {
	teams, err := scanDeletedTeams(ctx, tx, userID)
	if err != nil || len(teams) == 0 {
		return err
	}
	if prepared == nil {
		return errors.New("deleting a user's teams needs their audit event")
	}
	for _, team := range teams {
		event := *prepared
		event.OrganizationID = &team.OrganizationID
		event.TeamID, event.TeamName = &team.ID, &team.Name
		event.ResourceID, event.ResourceName = &team.ID, &team.Name
		if err := insertAuditEvent(ctx, tx, &event); err != nil {
			return err
		}
	}
	return nil
}

func scanDeletedTeams(ctx context.Context, tx *sql.Tx, userID string) ([]models.Team, error) {
	rows, err := tx.QueryContext(ctx, adminUserDeletedTeamsSQL, userID)
	if err != nil {
		return nil, fmt.Errorf("failed to query the teams of a deleted user: %w", err)
	}
	defer func() {
		if closeErr := rows.Close(); closeErr != nil {
			slog.Error("Failed to close deleted team rows", "error", closeErr)
		}
	}()

	var teams []models.Team
	for rows.Next() {
		var team models.Team
		if scanErr := rows.Scan(&team.ID, &team.Name, &team.OrganizationID); scanErr != nil {
			return nil, fmt.Errorf("failed to scan a team of a deleted user: %w", scanErr)
		}
		teams = append(teams, team)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("failed to iterate the teams of a deleted user: %w", err)
	}
	return teams, nil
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
// rejecting them at the edge. Reports false when no user with that id exists.
func (r *AdminRepository) UpdateUserName(ctx context.Context, id, name string) (bool, error) {
	result, err := r.db.ExecContext(ctx,
		"UPDATE users SET name = $1, updated_at = NOW() WHERE id = $2", name, id)
	if err != nil {
		return false, fmt.Errorf("failed to update user name: %w", err)
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return false, fmt.Errorf("failed to read affected rows for user name update: %w", err)
	}
	return affected > 0, nil
}
