package postgres

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"log/slog"
	"time"

	"github.com/Masterminds/squirrel"

	"github.com/vibexp/vibexp/internal/database"
	"github.com/vibexp/vibexp/internal/models"
	"github.com/vibexp/vibexp/internal/repositories"
)

// MemoryRepository implements the repositories.MemoryRepository interface for PostgreSQL
type MemoryRepository struct {
	db *database.DB
}

// NewMemoryRepository creates a new MemoryRepository

// memoryTimestamp is the value written to memories.created_at / updated_at.
//
// Those columns are `timestamp WITHOUT time zone` (every other resource table
// uses timestamptz), so Postgres stores the wall-clock reading it is handed
// and discards the offset. A time.Time in the server's local zone would
// therefore be stored hours off on any machine that is not on UTC, and read
// back as if it were UTC — memories dated into the future or the past. Every
// write converts to UTC first, so the column holds UTC whatever zone the
// process runs in. Changing the column type is a migration and is deliberately
// not part of this fix.
func memoryTimestamp(t time.Time) time.Time {
	return t.UTC()
}

func NewMemoryRepository(db *database.DB) repositories.MemoryRepository {
	return &MemoryRepository{
		db: db,
	}
}

// Create creates a new memory
func (r *MemoryRepository) Create(ctx context.Context, memory *models.Memory) error {
	metadataJSON, err := json.Marshal(memory.Metadata)
	if err != nil {
		return fmt.Errorf("failed to marshal metadata: %w", err)
	}

	// Default to active when the caller leaves status unset, so the explicit
	// INSERT value never stores an empty status.
	status := memory.Status
	if status == "" {
		status = models.MemoryStatusActive
	}
	memory.Status = status

	query := `
		INSERT INTO memories (user_id, team_id, project_id, title, text, status, metadata, created_at, updated_at, labels)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)
		RETURNING id, created_at, updated_at
	`

	err = r.db.QueryRowContext(ctx, query,
		memory.UserID, memory.TeamID, memory.ProjectID, memory.Title, memory.Text, status, metadataJSON,
		memoryTimestamp(memory.CreatedAt), memoryTimestamp(memory.UpdatedAt), memory.Labels,
	).Scan(&memory.ID, &memory.CreatedAt, &memory.UpdatedAt)

	if err != nil {
		return fmt.Errorf("failed to create memory: %w", err)
	}

	return nil
}

// GetByID retrieves a memory by its ID
// Uses EXISTS subqueries to avoid Cartesian product with multi-member teams
func (r *MemoryRepository) GetByID(ctx context.Context, userID, teamID, memoryID string) (*models.Memory, error) {
	query := `
		SELECT m.id, m.user_id, m.team_id, m.project_id, m.title, m.text, m.status, m.metadata,
		       m.created_at, m.updated_at, m.version, m.labels,
		       ` + projectSummaryProjection + `,
		       ` + resourceLastWriteProjection + `
		FROM memories m` + projectSummaryJoin("m") + `
		LEFT JOIN ` + resourceLastWriteLateral(models.RelationResourceTypeMemory, "m") + `
		WHERE m.id = $1
			AND m.team_id = $2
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

	var memory models.Memory
	var metadataJSON []byte
	var project projectSummaryScan
	var lastWrite resourceLastWriteScan

	err := r.db.QueryRowContext(ctx, query, memoryID, teamID, userID).Scan(
		&memory.ID, &memory.UserID, &memory.TeamID, &memory.ProjectID, &memory.Title, &memory.Text, &memory.Status,
		&metadataJSON, &memory.CreatedAt, &memory.UpdatedAt, &memory.Version, &memory.Labels,
		&project.id, &project.name, &project.slug,
		&lastWrite.source, &lastWrite.assistantName,
	)

	if err != nil {
		return nil, mapNoRows(fmt.Errorf("failed to get memory by ID: %w", err), repositories.ErrMemoryNotFound)
	}
	memory.Project = project.value()
	memory.LastWrite = lastWrite.value()

	if err := json.Unmarshal(metadataJSON, &memory.Metadata); err != nil {
		return nil, fmt.Errorf("failed to unmarshal metadata: %w", err)
	}

	return &memory, nil
}

// GetByIDCrossTeam retrieves a memory by ID across all user's teams
func (r *MemoryRepository) GetByIDCrossTeam(ctx context.Context, userID, memoryID string) (*models.Memory, error) {
	query := `
		SELECT m.id, m.user_id, m.team_id, m.project_id, m.title, m.text, m.status, m.metadata,
		       m.created_at, m.updated_at, m.version, m.labels,
		       ` + resourceLastWriteProjection + `
		FROM memories m
		LEFT JOIN ` + resourceLastWriteLateral(models.RelationResourceTypeMemory, "m") + `
		WHERE m.id = $1 AND m.user_id = $2
	`

	var memory models.Memory
	var metadataJSON []byte
	var lastWrite resourceLastWriteScan

	err := r.db.QueryRowContext(ctx, query, memoryID, userID).Scan(
		&memory.ID, &memory.UserID, &memory.TeamID, &memory.ProjectID, &memory.Title, &memory.Text, &memory.Status,
		&metadataJSON, &memory.CreatedAt, &memory.UpdatedAt, &memory.Version, &memory.Labels,
		&lastWrite.source, &lastWrite.assistantName,
	)

	if err != nil {
		return nil, mapNoRows(fmt.Errorf("failed to get memory by ID (cross-team): %w", err), repositories.ErrMemoryNotFound)
	}
	memory.LastWrite = lastWrite.value()

	if err := json.Unmarshal(metadataJSON, &memory.Metadata); err != nil {
		return nil, fmt.Errorf("failed to unmarshal metadata: %w", err)
	}

	return &memory, nil
}

// buildMemoryOrderByClause builds the ORDER BY clause for memory list query using allowlisted fields
func buildMemoryOrderByClause(filters repositories.MemoryFilters) string {
	orderBy := "m.updated_at DESC"
	if filters.SortBy == "" {
		return orderBy
	}
	direction := "DESC"
	if filters.SortOrder == "asc" {
		direction = "ASC"
	}
	switch filters.SortBy {
	case "text", "updated_at", "created_at":
		return fmt.Sprintf("m.%s %s", filters.SortBy, direction)
	}
	return orderBy
}

// applyMemoryStatusVisibility appends the status-visibility predicate to a memory
// query's WHERE clause, mirroring applyArtifactStatusVisibility: a keyword search
// returns only live memories (every status but the non-live system ones, so a
// team's custom statuses are included); an explicit status filter returns exactly
// that status; otherwise archived memories are hidden from the default listing (active
// + draft remain visible). statusCol is the (optionally alias-qualified) status
// column for the query path — "m.status" for the aliased list query, "status" for
// the unaliased metadata search. The text-search ILIKE predicate is added by the
// caller, so this helper only constrains status.
func applyMemoryStatusVisibility(
	where squirrel.And, statusCol string, filters repositories.MemoryFilters,
) squirrel.And {
	switch {
	case filters.Search != "":
		return append(where, squirrel.NotEq{statusCol: models.NonLiveStatusesFor(models.StatusResourceTypeMemory)})
	case filters.Status != nil && *filters.Status != "":
		return append(where, squirrel.Eq{statusCol: *filters.Status})
	default:
		return append(where, squirrel.NotEq{statusCol: models.MemoryStatusArchived})
	}
}

// buildMemoryListWhereClause builds the shared WHERE conditions for the memory
// list query. Count and page queries consume the same conditions, so they can
// never diverge. EXISTS subqueries avoid a Cartesian product with multi-member
// teams.
func buildMemoryListWhereClause(userID string, filters repositories.MemoryFilters) squirrel.Sqlizer {
	teamID := filters.TeamID
	where := squirrel.And{
		squirrel.Eq{"m.team_id": teamID},
		teamShareReadAccess(teamID, userID),
	}

	if filters.ProjectID != nil {
		where = append(where, squirrel.Eq{"m.project_id": *filters.ProjectID})
	}

	if filters.Freshness != nil && *filters.Freshness == FreshnessFilterStale {
		where = applyStaleFilter(where, models.RelationResourceTypeMemory, "m.id")
	}

	if filters.Search != "" {
		where = append(where, squirrel.Expr("m.text ILIKE ?", "%"+filters.Search+"%"))
	}

	if containment := metadataContainment("m.metadata", filters.MetadataFilter); containment != nil {
		where = append(where, containment)
	}

	where = applyLabelsFilter(where, "m.labels", filters.Labels)

	return applyMemoryStatusVisibility(where, "m.status", filters)
}

// List retrieves memories with filtering and pagination
// Uses EXISTS subqueries to avoid Cartesian product with multi-member teams
func (r *MemoryRepository) List(
	ctx context.Context, userID string, filters repositories.MemoryFilters,
) ([]models.Memory, int, error) {
	// Validate required TeamID
	if filters.TeamID == "" {
		return nil, 0, fmt.Errorf("TeamID is required but was empty")
	}

	// Shared WHERE conditions guarantee the count and page queries can never diverge.
	where := buildMemoryListWhereClause(userID, filters)

	totalCount, err := r.countList(ctx, where)
	if err != nil {
		return nil, 0, err
	}

	memories, err := r.queryList(ctx, where, filters)
	if err != nil {
		return nil, 0, err
	}

	return memories, totalCount, nil
}

// countList counts memories matching the shared WHERE conditions used by List,
// so the count and page queries can never diverge. COUNT(*) is safe because the
// EXISTS subqueries (rather than a JOIN) eliminate multi-member duplicates.
func (r *MemoryRepository) countList(ctx context.Context, where squirrel.Sqlizer) (int, error) {
	query, args, err := psql.
		Select("COUNT(*)").
		From("memories m").
		Where(where).
		ToSql()
	if err != nil {
		return 0, fmt.Errorf("failed to build memories count query: %w", err)
	}

	var totalCount int
	if err := r.db.QueryRowContext(ctx, query, args...).Scan(&totalCount); err != nil {
		return 0, fmt.Errorf("failed to count memories: %w", err)
	}

	return totalCount, nil
}

// queryList runs the paginated page query for List using the shared WHERE
// conditions, so it can never diverge from the count query.
func (r *MemoryRepository) queryList(
	ctx context.Context, where squirrel.Sqlizer, filters repositories.MemoryFilters,
) ([]models.Memory, error) {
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

	query, args, err := psql.
		Select(
			"m.id", "m.user_id", "m.team_id", "m.project_id", "m.title",
			"m.text", "m.status", "m.metadata", "m.created_at", "m.updated_at", "m.labels",
		).
		Columns(resourceLastWriteColumns...).
		From("memories m").
		LeftJoin(resourceLastWriteLateral(models.RelationResourceTypeMemory, "m")).
		Where(where).
		OrderBy(buildMemoryOrderByClause(filters)).
		Limit(limit).
		Offset(offset).
		ToSql()
	if err != nil {
		return nil, fmt.Errorf("failed to build memories list query: %w", err)
	}

	rows, err := r.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("failed to list memories: %w", err)
	}
	defer func() {
		if closeErr := rows.Close(); closeErr != nil {
			slog.Error("Failed to close rows", "error", closeErr)
		}
	}()

	memories, err := scanMemoryRows(rows)
	if err != nil {
		return nil, err
	}

	if err = rows.Err(); err != nil {
		return nil, fmt.Errorf("failed to iterate memories: %w", err)
	}

	return memories, nil
}

// scanMemoryRows scans the 11-column memory list projection followed by the
// last-write columns, unmarshalling the JSON metadata column per row.
func scanMemoryRows(rows *sql.Rows) ([]models.Memory, error) {
	memories := make([]models.Memory, 0)
	for rows.Next() {
		var memory models.Memory
		var metadataJSON []byte
		var lastWrite resourceLastWriteScan

		scanErr := rows.Scan(
			&memory.ID, &memory.UserID, &memory.TeamID, &memory.ProjectID, &memory.Title, &memory.Text, &memory.Status,
			&metadataJSON, &memory.CreatedAt, &memory.UpdatedAt, &memory.Labels,
			&lastWrite.source, &lastWrite.assistantName,
		)
		if scanErr != nil {
			return nil, fmt.Errorf("failed to scan memory: %w", scanErr)
		}

		if jsonErr := json.Unmarshal(metadataJSON, &memory.Metadata); jsonErr != nil {
			return nil, fmt.Errorf("failed to unmarshal metadata: %w", jsonErr)
		}

		memory.LastWrite = lastWrite.value()
		memories = append(memories, memory)
	}

	return memories, nil
}

// Update updates an existing memory with optimistic locking
// Uses EXISTS subqueries to avoid Cartesian product with multi-member teams
func (r *MemoryRepository) Update(ctx context.Context, memory *models.Memory) error {
	// Existence-in-team check BEFORE checking version, so a missing memory is not
	// reported as an optimistic-lock conflict. TENANCY ONLY (epic #220 decision
	// D3): whether the caller's ROLE permits the update is decided by
	// MemoryService via the authz matrix before this is reached.
	var exists bool
	existsQuery := `
		SELECT EXISTS(
			SELECT 1 FROM memories m
			WHERE m.id = $1
				AND m.team_id = $2
		)
	`
	err := r.db.QueryRowContext(ctx, existsQuery, memory.ID, memory.TeamID).Scan(&exists)
	if err != nil {
		return fmt.Errorf("failed to validate memory: %w", err)
	}
	if !exists {
		return repositories.ErrMemoryNotFound
	}

	metadataJSON, err := json.Marshal(memory.Metadata)
	if err != nil {
		return fmt.Errorf("failed to marshal metadata: %w", err)
	}

	// Use EXISTS subqueries to avoid Cartesian product with multi-member teams
	// Default to active when status is unset, so the UPDATE never writes an empty
	// status.
	status := memory.Status
	if status == "" {
		status = models.MemoryStatusActive
	}
	memory.Status = status

	query := `
		UPDATE memories
		SET text = $2, status = $3, metadata = $4, project_id = $5, team_id = $6, updated_at = $7,
		labels = $10, title = $11, version = version + 1
		WHERE id = $1
			AND team_id = $8
			AND version = $9
		RETURNING updated_at, version
	`

	err = r.db.QueryRowContext(ctx, query,
		memory.ID, memory.Text, status, metadataJSON, memory.ProjectID, memory.TeamID,
		memoryTimestamp(memory.UpdatedAt),
		memory.TeamID, memory.Version, memory.Labels, memory.Title,
	).Scan(&memory.UpdatedAt, &memory.Version)

	if err != nil {
		// No rows: ownership was already validated, so this must be a version mismatch.
		return mapNoRows(
			fmt.Errorf("failed to update memory: %w", err),
			fmt.Errorf("version conflict: resource was modified by another request"),
		)
	}

	return nil
}

// Delete deletes a memory
// Allows deletion if user is: resource owner, team owner, or team admin
// Uses EXISTS subqueries to avoid Cartesian product with multi-member teams
func (r *MemoryRepository) Delete(ctx context.Context, userID, teamID, memoryID string) error {
	query := `
		DELETE FROM memories
		WHERE id = $1
			AND team_id = $2
			AND (
				EXISTS (SELECT 1 FROM team_members WHERE team_id = $2 AND user_id = $3)
			)
	`

	result, err := r.db.ExecContext(ctx, query, memoryID, teamID, userID)
	if err != nil {
		return fmt.Errorf("failed to delete memory: %w", err)
	}

	rowsAffected, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("failed to get rows affected: %w", err)
	}

	if rowsAffected == 0 {
		return repositories.ErrMemoryNotFound
	}

	return nil
}

// GetNamesByIDsCrossTeam returns a map of memoryID → truncated text (first 60 chars) for the given
// IDs visible to userID across all teams the user belongs to.
// Unknown or inaccessible IDs are omitted from the result map.
func (r *MemoryRepository) GetNamesByIDsCrossTeam(
	ctx context.Context, userID string, ids []string,
) (map[string]string, error) {
	if len(ids) == 0 {
		return map[string]string{}, nil
	}

	// Memories have no name column; use the first 60 characters of text as display value.
	// squirrel.Eq{"mem.id": ids} expands the IN list and binds each id.
	query, args, err := psql.
		Select("mem.id", "LEFT(mem.text, 60)").
		From("memories mem").
		Where(squirrel.Eq{"mem.id": ids}).
		Where(teamRowShareReadAccess("mem.team_id", userID)).
		ToSql()
	if err != nil {
		return nil, fmt.Errorf("failed to build memory names query: %w", err)
	}

	rows, err := r.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("get memory names by ids: %w", err)
	}

	result, scanErr := scanIDNameRows(rows, len(ids), "memory")
	if closeErr := rows.Close(); closeErr != nil && scanErr == nil {
		return nil, fmt.Errorf("close memory name rows: %w", closeErr)
	}
	if scanErr != nil {
		return nil, scanErr
	}
	return result, nil
}

// CountAll counts all memories for a user across all teams they have access to
func (r *MemoryRepository) CountAll(ctx context.Context, userID string) (int, error) {
	// Count memories in teams the user is a member of (same logic as List)
	query := `
		SELECT COUNT(DISTINCT m.id)
		FROM memories m
		WHERE (
			EXISTS (SELECT 1 FROM team_members WHERE team_id = m.team_id AND user_id = $1)
		)
	`

	var count int
	err := r.db.QueryRowContext(ctx, query, userID).Scan(&count)
	if err != nil {
		return 0, fmt.Errorf("failed to count memories: %w", err)
	}

	return count, nil
}
