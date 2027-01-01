package postgres

import (
	"context"
	"database/sql"
	"fmt"
	"log/slog"
	"strings"

	"github.com/Masterminds/squirrel"
	"github.com/lib/pq"

	"github.com/vibexp/vibexp/internal/database"
	"github.com/vibexp/vibexp/internal/models"
	"github.com/vibexp/vibexp/internal/repositories"
)

// promptStatusColumn is the qualified status column, named once so the list
// projection and the status filters cannot drift apart.
const promptStatusColumn = "p.status"

// promptListSelectColumns is the 13-column projection shared by both variants
// of the prompt list SELECT clause; each variant appends its own is_shared
// expression and then the lock columns (see buildListSelectClause).
var promptListSelectColumns = []string{
	"p.id", "p.name", "p.slug", "p.description", "p.body", "p.user_id", "p.team_id",
	"p.project_id", promptStatusColumn, "p.mcp_expose", "p.labels", "p.created_at", "p.updated_at",
}

// PromptRepository implements the repositories.PromptRepository interface for PostgreSQL
type PromptRepository struct {
	db *database.DB
}

// NewPromptRepository creates a new PromptRepository
func NewPromptRepository(db *database.DB) repositories.PromptRepository {
	return &PromptRepository{
		db: db,
	}
}

// Create creates a new prompt
func (r *PromptRepository) Create(ctx context.Context, prompt *models.Prompt) error {
	query := `
		INSERT INTO prompts (name, slug, description, body, user_id, team_id, project_id,
			status, mcp_expose, labels, created_at, updated_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12)
		RETURNING id, created_at, updated_at
	`

	err := r.db.QueryRowContext(ctx, query,
		prompt.Name, prompt.Slug, prompt.Description, prompt.Body, prompt.UserID,
		prompt.TeamID, prompt.ProjectID, prompt.Status, prompt.MCPExpose, pq.Array(prompt.Labels),
		prompt.CreatedAt, prompt.UpdatedAt,
	).Scan(&prompt.ID, &prompt.CreatedAt, &prompt.UpdatedAt)

	if err != nil {
		if pqErr := uniqueViolation(err); pqErr != nil && strings.Contains(pqErr.Detail, "slug") {
			return fmt.Errorf("prompt with slug '%s' already exists for this user", prompt.Slug)
		}
		return fmt.Errorf("failed to create prompt: %w", err)
	}

	return nil
}

// GetByID retrieves a prompt by its ID
func (r *PromptRepository) GetByID(ctx context.Context, userID, teamID, promptID string) (*models.Prompt, error) {
	var query string
	var args []interface{}

	if userID == "" {
		// For shared prompts, retrieve without user check. The owner's membership
		// is missing only from the private workspace of someone removed from the
		// organization, whose share links must not work (#1746).
		query = `
			SELECT
				p.id, p.name, p.slug, p.description, p.body, p.user_id, p.team_id, p.project_id,
				p.status, p.mcp_expose, p.labels, p.created_at, p.updated_at, p.version,
				CASE WHEN ps.id IS NOT NULL THEN true ELSE false END as is_shared,
				p.locked_by::text, p.locked_at, p.lock_comment, lock_u.name, ` + resourceLastWriteProjection + `
			FROM prompts p
			LEFT JOIN prompt_shares ps ON p.id = ps.prompt_id
				AND ps.is_active = true
				AND (ps.expires_at IS NULL OR ps.expires_at > NOW())
			LEFT JOIN users lock_u ON lock_u.id = p.locked_by
			LEFT JOIN ` + resourceLastWriteLateral(models.RelationResourceTypePrompt, "p") + `
			JOIN teams owned ON owned.id = p.team_id
			JOIN team_members owner_member
				ON owner_member.team_id = owned.id AND owner_member.user_id = owned.owner_id
			WHERE p.id = $1
		`
		args = []interface{}{promptID}
	} else {
		// Normal case: check team membership
		// Use EXISTS subqueries to avoid Cartesian product with multi-member teams
		query = `
			SELECT
				p.id, p.name, p.slug, p.description, p.body, p.user_id, p.team_id, p.project_id,
				p.status, p.mcp_expose, p.labels, p.created_at, p.updated_at, p.version,
				CASE WHEN ps.id IS NOT NULL THEN true ELSE false END as is_shared,
				p.locked_by::text, p.locked_at, p.lock_comment, lock_u.name, ` + resourceLastWriteProjection + `
			FROM prompts p
			LEFT JOIN prompt_shares ps ON p.id = ps.prompt_id
				AND ps.is_active = true
				AND (ps.expires_at IS NULL OR ps.expires_at > NOW())
			LEFT JOIN users lock_u ON lock_u.id = p.locked_by
			LEFT JOIN ` + resourceLastWriteLateral(models.RelationResourceTypePrompt, "p") + `
			WHERE p.id = $1
				AND p.team_id = $2
				AND (
					EXISTS (SELECT 1 FROM team_members WHERE team_id = $2 AND user_id = $3)
					OR EXISTS (
						SELECT 1 FROM team_shares ts
						JOIN teams st ON st.id = ts.source_team_id AND NOT st.is_personal
						JOIN organizations so ON so.id = ts.organization_id AND so.status <> 'suspended'
						JOIN team_members stm ON stm.organization_id = ts.organization_id
							AND (ts.target_team_id IS NULL OR stm.team_id = ts.target_team_id)
						WHERE ts.source_team_id = $2 AND stm.user_id = $3
					)
				)
		`
		args = []interface{}{promptID, teamID, userID}
	}

	var prompt models.Prompt
	var lock resourceLockScan
	var lastWrite resourceLastWriteScan
	err := r.db.QueryRowContext(ctx, query, args...).Scan(
		&prompt.ID, &prompt.Name, &prompt.Slug, &prompt.Description, &prompt.Body,
		&prompt.UserID, &prompt.TeamID, &prompt.ProjectID, &prompt.Status, &prompt.MCPExpose,
		&prompt.Labels, &prompt.CreatedAt, &prompt.UpdatedAt, &prompt.Version, &prompt.IsShared,
		&lock.lockedBy, &lock.lockedAt, &lock.comment, &lock.lockerName, &lastWrite.source, &lastWrite.assistantName,
	)

	if err != nil {
		return nil, mapNoRows(fmt.Errorf("failed to get prompt by ID: %w", err), repositories.ErrPromptNotFound)
	}
	prompt.Lock = lock.value()
	prompt.LastWrite = lastWrite.value()

	return &prompt, nil
}

// GetBySlug retrieves a prompt by its slug
func (r *PromptRepository) GetBySlug(ctx context.Context, userID, teamID, slug string) (*models.Prompt, error) {
	// Use EXISTS subqueries to avoid Cartesian product with multi-member teams
	query := `
		SELECT
			p.id, p.name, p.slug, p.description, p.body, p.user_id, p.team_id, p.project_id,
			p.status, p.mcp_expose, p.labels, p.created_at, p.updated_at,
			p.version, CASE WHEN ps.id IS NOT NULL THEN true ELSE false END as is_shared,
			` + projectSummaryProjection + `,
			p.locked_by::text, p.locked_at, p.lock_comment, lock_u.name, ` + resourceLastWriteProjection + `
		FROM prompts p
		LEFT JOIN prompt_shares ps ON p.id = ps.prompt_id
			AND ps.is_active = true
			AND (ps.expires_at IS NULL OR ps.expires_at > NOW())
		LEFT JOIN users lock_u ON lock_u.id = p.locked_by
		LEFT JOIN ` + resourceLastWriteLateral(models.RelationResourceTypePrompt, "p") + `
		` + projectSummaryJoin("p") + `
		WHERE p.slug = $1
			AND p.team_id = $2
			AND (
				EXISTS (SELECT 1 FROM team_members WHERE team_id = $2 AND user_id = $3)
				OR EXISTS (
					SELECT 1 FROM team_shares ts
					JOIN teams st ON st.id = ts.source_team_id AND NOT st.is_personal
					JOIN organizations so ON so.id = ts.organization_id AND so.status <> 'suspended'
					JOIN team_members stm ON stm.organization_id = ts.organization_id
						AND (ts.target_team_id IS NULL OR stm.team_id = ts.target_team_id)
					WHERE ts.source_team_id = $2 AND stm.user_id = $3
				)
			)
	`

	var prompt models.Prompt
	var project projectSummaryScan
	var lock resourceLockScan
	var lastWrite resourceLastWriteScan
	err := r.db.QueryRowContext(ctx, query, slug, teamID, userID).Scan(
		&prompt.ID, &prompt.Name, &prompt.Slug, &prompt.Description, &prompt.Body,
		&prompt.UserID, &prompt.TeamID, &prompt.ProjectID, &prompt.Status, &prompt.MCPExpose,
		&prompt.Labels, &prompt.CreatedAt, &prompt.UpdatedAt, &prompt.Version, &prompt.IsShared,
		&project.id, &project.name, &project.slug,
		&lock.lockedBy, &lock.lockedAt, &lock.comment, &lock.lockerName, &lastWrite.source, &lastWrite.assistantName,
	)

	if err != nil {
		return nil, mapNoRows(fmt.Errorf("failed to get prompt by slug: %w", err), repositories.ErrPromptNotFound)
	}
	prompt.Project = project.value()
	prompt.Lock = lock.value()
	prompt.LastWrite = lastWrite.value()

	return &prompt, nil
}

// GetByIDCrossTeam retrieves a prompt by ID across all user's teams
func (r *PromptRepository) GetByIDCrossTeam(ctx context.Context, userID, promptID string) (*models.Prompt, error) {
	query := `
		SELECT
			p.id, p.name, p.slug, p.description, p.body, p.user_id, p.team_id, p.project_id,
			p.status, p.mcp_expose, p.labels, p.created_at, p.updated_at, p.version,
			CASE WHEN ps.id IS NOT NULL THEN true ELSE false END as is_shared,
			p.locked_by::text, p.locked_at, p.lock_comment, lock_u.name, ` + resourceLastWriteProjection + `
		FROM prompts p
		LEFT JOIN prompt_shares ps ON p.id = ps.prompt_id
			AND ps.is_active = true
			AND (ps.expires_at IS NULL OR ps.expires_at > NOW())
		LEFT JOIN users lock_u ON lock_u.id = p.locked_by
		LEFT JOIN ` + resourceLastWriteLateral(models.RelationResourceTypePrompt, "p") + `
		WHERE p.id = $1 AND p.user_id = $2
	`

	var prompt models.Prompt
	var lock resourceLockScan
	var lastWrite resourceLastWriteScan
	err := r.db.QueryRowContext(ctx, query, promptID, userID).Scan(
		&prompt.ID, &prompt.Name, &prompt.Slug, &prompt.Description, &prompt.Body,
		&prompt.UserID, &prompt.TeamID, &prompt.ProjectID, &prompt.Status, &prompt.MCPExpose,
		&prompt.Labels, &prompt.CreatedAt, &prompt.UpdatedAt, &prompt.Version, &prompt.IsShared,
		&lock.lockedBy, &lock.lockedAt, &lock.comment, &lock.lockerName, &lastWrite.source, &lastWrite.assistantName,
	)

	if err != nil {
		return nil, mapNoRows(fmt.Errorf("failed to get prompt by ID (cross-team): %w", err), repositories.ErrPromptNotFound)
	}
	prompt.Lock = lock.value()
	prompt.LastWrite = lastWrite.value()

	return &prompt, nil
}

// GetBySlugInTeam retrieves a prompt by slug within a team, regardless of who
// authored it. It is tenancy-only (no user or role predicate): callers resolve
// @slug references inside the owning team of a prompt they already loaded
// through a membership-checked lookup. Slugs are unique per team
// (prompts_slug_team_id_key), so the result is deterministic.
func (r *PromptRepository) GetBySlugInTeam(ctx context.Context, teamID, slug string) (*models.Prompt, error) {
	query := `
		SELECT
			p.id, p.name, p.slug, p.description, p.body, p.user_id, p.team_id, p.project_id,
			p.status, p.mcp_expose, p.labels, p.created_at, p.updated_at, p.version,
			CASE WHEN ps.id IS NOT NULL THEN true ELSE false END as is_shared,
			p.locked_by::text, p.locked_at, p.lock_comment, lock_u.name, ` + resourceLastWriteProjection + `
		FROM prompts p
		LEFT JOIN prompt_shares ps ON p.id = ps.prompt_id
			AND ps.is_active = true
			AND (ps.expires_at IS NULL OR ps.expires_at > NOW())
		LEFT JOIN users lock_u ON lock_u.id = p.locked_by
		LEFT JOIN ` + resourceLastWriteLateral(models.RelationResourceTypePrompt, "p") + `
		WHERE p.slug = $1 AND p.team_id = $2
	`

	var prompt models.Prompt
	var lock resourceLockScan
	var lastWrite resourceLastWriteScan
	err := r.db.QueryRowContext(ctx, query, slug, teamID).Scan(
		&prompt.ID, &prompt.Name, &prompt.Slug, &prompt.Description, &prompt.Body,
		&prompt.UserID, &prompt.TeamID, &prompt.ProjectID, &prompt.Status, &prompt.MCPExpose,
		&prompt.Labels, &prompt.CreatedAt, &prompt.UpdatedAt, &prompt.Version, &prompt.IsShared,
		&lock.lockedBy, &lock.lockedAt, &lock.comment, &lock.lockerName, &lastWrite.source, &lastWrite.assistantName,
	)

	if err != nil {
		return nil, mapNoRows(
			fmt.Errorf("failed to get prompt by slug in team: %w", err),
			repositories.ErrPromptNotFound,
		)
	}
	prompt.Lock = lock.value()
	prompt.LastWrite = lastWrite.value()

	return &prompt, nil
}

// buildListFromClause applies the FROM/JOIN for the prompt list query to a
// squirrel select builder. Team membership is checked via EXISTS subqueries in
// the WHERE clause, so the base FROM is just prompts; the prompt_shares LEFT
// JOIN is added only when filtering by IsShared.
func buildListFromClause(
	sb squirrel.SelectBuilder, filters repositories.PromptFilters,
) squirrel.SelectBuilder {
	sb = sb.From("prompts p")
	if filters.IsShared != nil {
		sb = sb.LeftJoin("prompt_shares ps ON p.id = ps.prompt_id " +
			"AND ps.is_active = true " +
			"AND (ps.expires_at IS NULL OR ps.expires_at > NOW())")
	}
	return sb
}

// buildListWhereClause builds the shared WHERE conditions for the prompt list
// query. Count and page queries consume the same conditions, so they can never
// diverge. EXISTS subqueries avoid a Cartesian product with multi-member teams.
func buildListWhereClause(userID string, filters repositories.PromptFilters) squirrel.Sqlizer {
	teamID := filters.TeamID
	where := squirrel.And{
		squirrel.Eq{"p.team_id": teamID},
		teamShareReadAccess(teamID, userID),
	}

	if filters.Status != "" {
		where = append(where, squirrel.Eq{promptStatusColumn: filters.Status})
	}

	if len(filters.ExcludeStatuses) > 0 {
		where = append(where, squirrel.NotEq{promptStatusColumn: filters.ExcludeStatuses})
	}

	if filters.Freshness != nil && *filters.Freshness == FreshnessFilterStale {
		where = applyStaleFilter(where, models.RelationResourceTypePrompt, "p.id")
	}

	if filters.MCPExpose != nil {
		where = append(where, squirrel.Eq{"p.mcp_expose": *filters.MCPExpose})
	}

	if filters.IsShared != nil {
		if *filters.IsShared {
			where = append(where, squirrel.Expr("ps.id IS NOT NULL"))
		} else {
			where = append(where, squirrel.Expr("ps.id IS NULL"))
		}
	}

	if filters.Search != "" {
		term := "%" + filters.Search + "%"
		where = append(where, squirrel.Expr(
			"(p.name ILIKE ? OR p.description ILIKE ? OR p.body ILIKE ?)",
			term, term, term,
		))
	}

	where = applyLabelsFilter(where, "p.labels", filters.Labels)

	where = applyLockedFilter(where, "p", filters.Locked)

	if filters.ProjectID != nil && *filters.ProjectID != "" {
		where = append(where, squirrel.Eq{"p.project_id": *filters.ProjectID})
	}

	return where
}

// buildListSelectClause returns the SELECT projection columns for the prompt
// list query. DISTINCT (applied separately) is needed only when filtering by
// IsShared due to the prompt_shares LEFT JOIN, which can otherwise duplicate
// rows; the is_shared column is then computed from the join. Without the join,
// EXISTS subqueries eliminate team_members duplicates and is_shared is computed
// via a correlated EXISTS subquery.
func buildListSelectClause(filters repositories.PromptFilters) []string {
	isShared := "EXISTS(SELECT 1 FROM prompt_shares ps2 WHERE ps2.prompt_id = p.id AND ps2.is_active = true " +
		"AND (ps2.expires_at IS NULL OR ps2.expires_at > NOW())) as is_shared"
	if filters.IsShared != nil {
		isShared = "CASE WHEN ps.id IS NOT NULL THEN true ELSE false END as is_shared"
	}
	columns := append(append([]string{}, promptListSelectColumns...), isShared)
	columns = append(columns, resourceLockColumns("p")...)
	return append(columns, resourceLastWriteColumns...)
}

// buildListOrderByClause builds the ORDER BY clause for prompt list query using allowlisted fields.
// This is an SQL-injection control: only allowlisted column names reach the query.
func buildListOrderByClause(filters repositories.PromptFilters) string {
	orderBy := "p.updated_at DESC"
	if filters.SortBy != "" {
		direction := "DESC"
		if filters.SortOrder == "asc" {
			direction = "ASC"
		}
		switch filters.SortBy {
		case "name", "status", "updated_at", "created_at":
			orderBy = fmt.Sprintf("p.%s %s", filters.SortBy, direction)
		}
	}
	return orderBy
}

// List retrieves prompts with filtering and pagination
func (r *PromptRepository) List(
	ctx context.Context, userID string, filters repositories.PromptFilters,
) ([]models.Prompt, int, error) {
	// Validate required TeamID
	if filters.TeamID == "" {
		return nil, 0, fmt.Errorf("TeamID is required but was empty")
	}

	// Shared WHERE conditions guarantee the count and page queries can never diverge.
	where := buildListWhereClause(userID, filters)

	totalCount, err := r.countList(ctx, where, filters)
	if err != nil {
		return nil, 0, err
	}

	prompts, err := r.queryList(ctx, where, filters)
	if err != nil {
		return nil, 0, err
	}

	return prompts, totalCount, nil
}

// countList counts prompts matching the shared WHERE conditions used by List,
// so the count and page queries can never diverge. COUNT(DISTINCT p.id) is used
// when filtering by IsShared because the prompt_shares LEFT JOIN can duplicate
// rows; otherwise the EXISTS subqueries make COUNT(*) safe.
func (r *PromptRepository) countList(
	ctx context.Context, where squirrel.Sqlizer, filters repositories.PromptFilters,
) (int, error) {
	countColumn := "COUNT(*)"
	if filters.IsShared != nil {
		countColumn = "COUNT(DISTINCT p.id)"
	}

	sb := buildListFromClause(psql.Select(countColumn), filters).Where(where)
	query, args, err := sb.ToSql()
	if err != nil {
		return 0, fmt.Errorf("failed to build prompts count query: %w", err)
	}

	var totalCount int
	if err := r.db.QueryRowContext(ctx, query, args...).Scan(&totalCount); err != nil {
		return 0, fmt.Errorf("failed to count prompts: %w", err)
	}

	return totalCount, nil
}

// queryList runs the paginated page query for List using the shared WHERE
// conditions, so it can never diverge from the count query.
func (r *PromptRepository) queryList(
	ctx context.Context, where squirrel.Sqlizer, filters repositories.PromptFilters,
) ([]models.Prompt, error) {
	// Clamp to non-negative before the unsigned conversion squirrel requires;
	// negative paging inputs would otherwise wrap to huge offsets/limits.
	// Contract: a non-positive Limit emits LIMIT 0 (empty page) — identical to
	// the previous hand-built query. Callers must pass Limit >= 1 and Page >= 1.
	limit := uint64(0)
	if filters.Limit > 0 {
		limit = uint64(filters.Limit)
	}
	// Only derive an offset from valid paging inputs: two negative factors
	// would otherwise multiply into a bogus positive offset.
	offset := uint64(0)
	if filters.Page > 1 && filters.Limit > 0 {
		if rawOffset := (filters.Page - 1) * filters.Limit; rawOffset > 0 {
			offset = uint64(rawOffset)
		}
	}

	sb := psql.Select(buildListSelectClause(filters)...)
	if filters.IsShared != nil {
		// DISTINCT needed due to prompt_shares LEFT JOIN which can produce duplicates.
		sb = sb.Distinct()
	}
	// The locker join is on the page query only: the count needs lock STATE,
	// which is on the row, not the locker's name.
	sb = buildListFromClause(sb, filters).
		LeftJoin(resourceLockJoin("p")).
		LeftJoin(resourceLastWriteLateral(models.RelationResourceTypePrompt, "p")).
		Where(where).
		OrderBy(buildListOrderByClause(filters)).
		Limit(limit).
		Offset(offset)

	query, args, err := sb.ToSql()
	if err != nil {
		return nil, fmt.Errorf("failed to build prompts list query: %w", err)
	}

	rows, err := r.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("failed to list prompts: %w", err)
	}
	defer func() {
		if closeErr := rows.Close(); closeErr != nil {
			slog.Error("Failed to close rows", "error", closeErr)
		}
	}()

	prompts, err := scanPromptListRows(rows)
	if err != nil {
		return nil, err
	}

	if err = rows.Err(); err != nil {
		return nil, fmt.Errorf("failed to iterate prompts: %w", err)
	}

	return prompts, nil
}

// scanPromptListRows scans the prompt list projection built by
// buildListSelectClause: the 13 shared columns, is_shared, the lock columns,
// then the last-write columns.
func scanPromptListRows(rows *sql.Rows) ([]models.Prompt, error) {
	prompts := make([]models.Prompt, 0)
	for rows.Next() {
		var prompt models.Prompt
		var lock resourceLockScan
		var lastWrite resourceLastWriteScan
		scanErr := rows.Scan(
			&prompt.ID, &prompt.Name, &prompt.Slug, &prompt.Description,
			&prompt.Body, &prompt.UserID, &prompt.TeamID, &prompt.ProjectID, &prompt.Status, &prompt.MCPExpose, &prompt.Labels,
			&prompt.CreatedAt, &prompt.UpdatedAt, &prompt.IsShared,
			&lock.lockedBy, &lock.lockedAt, &lock.comment, &lock.lockerName, &lastWrite.source, &lastWrite.assistantName,
		)
		if scanErr != nil {
			return nil, fmt.Errorf("failed to scan prompt: %w", scanErr)
		}
		prompt.Lock = lock.value()
		prompt.LastWrite = lastWrite.value()
		prompts = append(prompts, prompt)
	}

	return prompts, nil
}

// validatePromptOwnerOrAdmin checks if user can modify the prompt (owner, team owner, or team admin)
// Uses EXISTS subqueries to avoid Cartesian product with multi-member teams
// validatePromptInTeam proves the prompt exists within the team. It is a
// TENANCY check only (epic #220 decision D3): whether the caller's ROLE permits
// the update is decided by PromptService via the authz matrix before this is
// reached. It is kept because the caller relies on ErrPromptNotFound to tell a
// missing prompt apart from an optimistic-lock version conflict.
func (r *PromptRepository) validatePromptInTeam(ctx context.Context, promptID, teamID string) error {
	var exists bool
	query := `SELECT EXISTS(SELECT 1 FROM prompts p WHERE p.id = $1 AND p.team_id = $2)`
	if err := r.db.QueryRowContext(ctx, query, promptID, teamID).Scan(&exists); err != nil {
		return fmt.Errorf("failed to validate prompt: %w", err)
	}
	if !exists {
		return repositories.ErrPromptNotFound
	}
	return nil
}

// Update updates an existing prompt
func (r *PromptRepository) Update(ctx context.Context, prompt *models.Prompt) error {
	// Prove the prompt exists in the team before checking version, so a missing
	// prompt is not reported as a version conflict. Role is NOT checked here —
	// PromptService authorized the caller already.
	if err := r.validatePromptInTeam(ctx, prompt.ID, prompt.TeamID); err != nil {
		return err
	}

	// Use EXISTS subqueries to avoid multiple row matches from JOIN
	query := `UPDATE prompts
		SET name = $2, slug = $3, description = $4, body = $5, project_id = $6,
		status = $7, mcp_expose = $8, labels = $9, team_id = $10, updated_at = $11, version = version + 1
		WHERE id = $1 AND team_id = $12 AND version = $13
		RETURNING updated_at, version`

	err := r.db.QueryRowContext(ctx, query,
		prompt.ID, prompt.Name, prompt.Slug, prompt.Description, prompt.Body,
		prompt.ProjectID, prompt.Status, prompt.MCPExpose, pq.Array(prompt.Labels),
		prompt.TeamID, prompt.UpdatedAt, prompt.TeamID, prompt.Version,
	).Scan(&prompt.UpdatedAt, &prompt.Version)

	if err != nil {
		if pqErr := uniqueViolation(err); pqErr != nil && strings.Contains(pqErr.Detail, "slug") {
			return fmt.Errorf("prompt with slug '%s' already exists for this user", prompt.Slug)
		}
		return mapNoRows(
			fmt.Errorf("failed to update prompt: %w", err),
			fmt.Errorf("version conflict: resource was modified by another request"),
		)
	}
	return nil
}

// SetLock locks a prompt. See repositories.PromptRepository.
func (r *PromptRepository) SetLock(ctx context.Context, teamID, promptID, lockerID, comment string) error {
	stmt := lockStatement{query: promptSetLockSQL, inTeam: r.validatePromptInTeam}
	return setResourceLock(ctx, r.db, stmt, teamID, promptID, lockerID, comment)
}

// ClearLock unlocks a prompt. See repositories.PromptRepository.
func (r *PromptRepository) ClearLock(ctx context.Context, teamID, promptID string) error {
	stmt := lockStatement{query: promptClearLockSQL, inTeam: r.validatePromptInTeam}
	return clearResourceLock(ctx, r.db, stmt, teamID, promptID)
}

// Delete deletes a prompt
// Allows deletion if user is: resource owner, team owner, or team admin
func (r *PromptRepository) Delete(ctx context.Context, userID, teamID, promptID string) error {
	// Use EXISTS subqueries to avoid multiple row matches from JOIN
	query := `
		DELETE FROM prompts
		WHERE id = $1
			AND team_id = $2
			AND (
				EXISTS (SELECT 1 FROM team_members WHERE team_id = $2 AND user_id = $3)
			)
	`

	result, err := r.db.ExecContext(ctx, query, promptID, teamID, userID)
	if err != nil {
		return fmt.Errorf("failed to delete prompt: %w", err)
	}

	rowsAffected, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("failed to get rows affected: %w", err)
	}

	if rowsAffected == 0 {
		return repositories.ErrPromptNotFound
	}

	return nil
}

// CountByStatus counts prompts by status for a user
func (r *PromptRepository) CountByStatus(ctx context.Context, userID, status string) (int, error) {
	query := `SELECT COUNT(*) FROM prompts WHERE user_id = $1 AND status = $2`

	var count int
	err := r.db.QueryRowContext(ctx, query, userID, status).Scan(&count)
	if err != nil {
		return 0, fmt.Errorf("failed to count prompts by status: %w", err)
	}

	return count, nil
}

// GetLabels retrieves the distinct labels of a team's prompts. Like List, it
// returns nothing to someone who is neither a team member nor a share reader.
func (r *PromptRepository) GetLabels(ctx context.Context, teamID, userID string) ([]string, error) {
	query := `
		SELECT DISTINCT unnest(labels) as label
		FROM prompts
		WHERE team_id = $1 AND labels IS NOT NULL AND array_length(labels, 1) > 0
		  AND (
			EXISTS (SELECT 1 FROM team_members WHERE team_id = $1 AND user_id = $2)
			OR EXISTS (
				SELECT 1 FROM team_shares ts
				JOIN teams st ON st.id = ts.source_team_id AND NOT st.is_personal
				JOIN organizations so ON so.id = ts.organization_id AND so.status <> 'suspended'
				JOIN team_members stm ON stm.organization_id = ts.organization_id
					AND (ts.target_team_id IS NULL OR stm.team_id = ts.target_team_id)
				WHERE ts.source_team_id = $1 AND stm.user_id = $2
			)
		  )
		ORDER BY label
	`

	rows, err := r.db.QueryContext(ctx, query, teamID, userID)
	if err != nil {
		return nil, fmt.Errorf("failed to get prompt labels: %w", err)
	}
	defer func() {
		if closeErr := rows.Close(); closeErr != nil {
			slog.Error("Failed to close rows", "error", closeErr)
		}
	}()

	labels := make([]string, 0)
	for rows.Next() {
		var label string
		if scanErr := rows.Scan(&label); scanErr != nil {
			return nil, fmt.Errorf("failed to scan label: %w", scanErr)
		}
		labels = append(labels, label)
	}

	if err = rows.Err(); err != nil {
		return nil, fmt.Errorf("failed to iterate labels: %w", err)
	}

	return labels, nil
}

// GetNamesByIDsCrossTeam returns a map of promptID → name for the given IDs visible to userID
// across all teams the user belongs to.
// Unknown or inaccessible IDs are omitted from the result map.
func (r *PromptRepository) GetNamesByIDsCrossTeam(
	ctx context.Context, userID string, ids []string,
) (map[string]string, error) {
	if len(ids) == 0 {
		return map[string]string{}, nil
	}

	// $1 is userID; prompt IDs start at $2
	placeholders := make([]string, len(ids))
	args := make([]interface{}, len(ids)+1)
	args[0] = userID
	for i, id := range ids {
		placeholders[i] = fmt.Sprintf("$%d", i+2)
		args[i+1] = id
	}

	query := fmt.Sprintf(
		`SELECT pr.id, pr.name FROM prompts pr
		WHERE pr.id IN (%s)
			AND (
				EXISTS (SELECT 1 FROM team_members tm WHERE tm.team_id = pr.team_id AND tm.user_id = $1)
				OR EXISTS (
					SELECT 1 FROM team_shares ts
					JOIN teams st ON st.id = ts.source_team_id AND NOT st.is_personal
					JOIN organizations so ON so.id = ts.organization_id AND so.status <> 'suspended'
					JOIN team_members stm ON stm.organization_id = ts.organization_id
						AND (ts.target_team_id IS NULL OR stm.team_id = ts.target_team_id)
					WHERE ts.source_team_id = pr.team_id AND stm.user_id = $1
				)
			)`,
		strings.Join(placeholders, ", "),
	)

	rows, err := r.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("get prompt names by ids: %w", err)
	}

	result, scanErr := scanIDNameRows(rows, len(ids), "prompt")
	if closeErr := rows.Close(); closeErr != nil && scanErr == nil {
		return nil, fmt.Errorf("close prompt name rows: %w", closeErr)
	}
	if scanErr != nil {
		return nil, scanErr
	}
	return result, nil
}
