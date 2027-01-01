package postgres

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/vibexp/vibexp/internal/database"
	"github.com/vibexp/vibexp/internal/models"
	"github.com/vibexp/vibexp/internal/repositories"
)

// TeamRepository implements the repositories.TeamRepository interface for PostgreSQL
type TeamRepository struct {
	db *database.DB
}

// NewTeamRepository creates a new TeamRepository
func NewTeamRepository(db *database.DB) repositories.TeamRepository {
	return &TeamRepository{
		db: db,
	}
}

// teamMembersOrganizationMemberFK requires a team member to be a member of the
// team's organization (migration 025).
const teamMembersOrganizationMemberFK = "team_members_organization_member_fkey"

// personalTeamUnique allows one private workspace per user and organization
// (migration 028).
const personalTeamUnique = "teams_organization_personal_unique"

// Create implements repositories.TeamRepository: the team and its owner's
// membership in ONE statement, so no team exists without its owner in it.
func (r *TeamRepository) Create(ctx context.Context, team *models.Team) error {
	if team.OrganizationID == "" {
		return errors.New("failed to create team: organization is required")
	}

	query := `
		WITH new_team AS (
			INSERT INTO teams (organization_id, owner_id, name, slug, description, is_personal, created_at, updated_at,
			                   organization_embedding_provider_id)
			SELECT om.organization_id, om.user_id, $3::varchar, $4::varchar, $5::text, $6::boolean,
			       $7::timestamptz, $8::timestamptz,
			       (SELECT ep.id FROM embedding_providers ep WHERE ep.organization_id = om.organization_id)
			FROM organization_members om
			WHERE om.organization_id = $1 AND om.user_id = $2 AND om.removed_at IS NULL
			-- Waits for a removal of the owner that is under way (#1746).
			FOR SHARE OF om
			RETURNING id, organization_id, owner_id, is_personal, created_at, updated_at
		), owner_membership AS (
			INSERT INTO team_members (team_id, organization_id, user_id, role, created_at, updated_at)
			SELECT id, organization_id, owner_id, $9, created_at, updated_at FROM new_team
		)
		SELECT id, is_personal, created_at, updated_at FROM new_team
	`

	err := r.db.QueryRowContext(ctx, query,
		team.OrganizationID, team.OwnerID, team.Name, team.Slug, team.Description, team.IsPersonal,
		team.CreatedAt, team.UpdatedAt, models.TeamMemberRoleOwner,
	).Scan(&team.ID, &team.IsPersonal, &team.CreatedAt, &team.UpdatedAt)

	// No row: the owner has no active membership. The foreign key catches one
	// deleted while this statement ran.
	if errors.Is(err, sql.ErrNoRows) || isFKViolationOf(err, teamMembersOrganizationMemberFK) {
		return fmt.Errorf("failed to create team: %w", repositories.ErrOrganizationMemberNotFound)
	}
	if isTeamSlugTaken(err) {
		return fmt.Errorf("failed to create team: %w", repositories.ErrTeamSlugTaken)
	}
	if pqErr := uniqueViolation(err); pqErr != nil && pqErr.Constraint == personalTeamUnique {
		return fmt.Errorf("failed to create team: %w", repositories.ErrPersonalTeamExists)
	}
	if err != nil {
		return fmt.Errorf("failed to create team: %w", err)
	}

	return nil
}

// GetByID retrieves a team by its ID
func (r *TeamRepository) GetByID(ctx context.Context, teamID string) (*models.Team, error) {
	query := `
		SELECT id, organization_id, owner_id, name, slug, description, is_personal, created_at, updated_at
		FROM teams WHERE id = $1
	`

	var team models.Team
	err := r.db.QueryRowContext(ctx, query, teamID).Scan(
		&team.ID, &team.OrganizationID, &team.OwnerID, &team.Name, &team.Slug,
		&team.Description, &team.IsPersonal, &team.CreatedAt, &team.UpdatedAt,
	)

	if err != nil {
		return nil, mapNoRows(fmt.Errorf("failed to get team by ID: %w", err), repositories.ErrTeamNotFound)
	}

	return &team, nil
}

// GetNamesByIDs returns a map of teamID → team name for the given set of IDs.
// Unknown IDs are silently omitted from the result map — that absence IS the
// answer for the settings audit log (#832), whose source_team_id column has no
// foreign key precisely so an entry outlives the team it names.
//
// Deliberately NOT membership-filtered: the caller is reading teams that were
// named as the SOURCE of a copy into a team they already have permission on,
// and they need not be a member of that source team to see where the
// configuration came from. Repositories here are tenancy-only (decision D3);
// the permission check is the calling service's.
func (r *TeamRepository) GetNamesByIDs(ctx context.Context, ids []string) (map[string]string, error) {
	if len(ids) == 0 {
		return map[string]string{}, nil
	}

	placeholders := make([]string, len(ids))
	args := make([]interface{}, len(ids))
	for i, id := range ids {
		placeholders[i] = fmt.Sprintf("$%d", i+1)
		args[i] = id
	}

	query := fmt.Sprintf(
		`SELECT id, name FROM teams WHERE id IN (%s)`,
		strings.Join(placeholders, ", "),
	)

	rows, err := r.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("get team names by ids: %w", err)
	}

	result, scanErr := scanTeamNameRows(rows, len(ids))
	if closeErr := rows.Close(); closeErr != nil && scanErr == nil {
		return nil, fmt.Errorf("close team name rows: %w", closeErr)
	}
	if scanErr != nil {
		return nil, scanErr
	}
	return result, nil
}

func scanTeamNameRows(rows interface {
	Next() bool
	Scan(...interface{}) error
	Err() error
}, capacity int) (map[string]string, error) {
	result := make(map[string]string, capacity)
	for rows.Next() {
		var id, name string
		if err := rows.Scan(&id, &name); err != nil {
			return nil, fmt.Errorf("scan team name row: %w", err)
		}
		result[id] = name
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate team name rows: %w", err)
	}
	return result, nil
}

// GetByOwnerID retrieves the first team owned by a user
func (r *TeamRepository) GetByOwnerID(ctx context.Context, ownerID string) (*models.Team, error) {
	query := `
		SELECT id, organization_id, owner_id, name, slug, description, is_personal, created_at, updated_at
		FROM teams WHERE owner_id = $1
		ORDER BY created_at ASC
		LIMIT 1
	`

	var team models.Team
	err := r.db.QueryRowContext(ctx, query, ownerID).Scan(
		&team.ID, &team.OrganizationID, &team.OwnerID, &team.Name, &team.Slug,
		&team.Description, &team.IsPersonal, &team.CreatedAt, &team.UpdatedAt,
	)

	if err != nil {
		return nil, mapNoRows(fmt.Errorf("failed to get team by owner ID: %w", err), repositories.ErrTeamNotFound)
	}

	return &team, nil
}

// GetPersonal implements repositories.TeamRepository.
func (r *TeamRepository) GetPersonal(ctx context.Context, organizationID, ownerID string) (*models.Team, error) {
	query := `
		SELECT id, organization_id, owner_id, name, slug, description, is_personal, created_at, updated_at
		FROM teams WHERE organization_id = $1 AND owner_id = $2 AND is_personal`

	var team models.Team
	err := r.db.QueryRowContext(ctx, query, organizationID, ownerID).Scan(
		&team.ID, &team.OrganizationID, &team.OwnerID, &team.Name, &team.Slug,
		&team.Description, &team.IsPersonal, &team.CreatedAt, &team.UpdatedAt,
	)
	if err != nil {
		return nil, mapNoRows(fmt.Errorf("failed to get the private workspace: %w", err), repositories.ErrTeamNotFound)
	}
	return &team, nil
}

// IsSlugTaken implements repositories.TeamRepository.
func (r *TeamRepository) IsSlugTaken(
	ctx context.Context, organizationID, slug, exceptTeamID string,
) (bool, error) {
	const query = `SELECT count(*) > 0 FROM teams
		WHERE organization_id = $1 AND slug = $2 AND NOT is_personal AND id IS DISTINCT FROM $3::uuid`
	var taken bool
	err := r.db.QueryRowContext(ctx, query, organizationID, slug, uuidOrNil(exceptTeamID)).Scan(&taken)
	if err != nil {
		return false, fmt.Errorf("failed to check team slug: %w", err)
	}
	return taken, nil
}

// isTeamSlugTaken reports whether err is a violation of the unique slug per
// organization (migration 028).
func isTeamSlugTaken(err error) bool {
	pqErr := uniqueViolation(err)
	return pqErr != nil && pqErr.Constraint == "teams_organization_slug_unique"
}

// TransferOwnership moves ownership of a team from fromUserID to toUserID.
//
// All three writes — teams.owner_id, the new owner's role, and the old owner's
// demotion to admin — happen in one transaction, because a team must always have
// exactly one owner: a partial apply would either strand the team with no owner
// or leave owner_id disagreeing with team_members.role, which is the authority
// the authz layer reads.
//
// It is the caller's job to authorize the transfer and to validate that both
// users are members; this method enforces only what the data can prove:
// ErrTeamNotFound when fromUserID does not currently own the team (which also
// makes a concurrent double-transfer a clean no-op rather than a lost update),
// and ErrTeamMemberNotFound when either membership row is missing.
func (r *TeamRepository) TransferOwnership(ctx context.Context, teamID, fromUserID, toUserID string) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("failed to begin transaction: %w", err)
	}
	defer func() {
		if rollbackErr := tx.Rollback(); rollbackErr != nil && !errors.Is(rollbackErr, sql.ErrTxDone) {
			slog.Error("Failed to rollback ownership transfer transaction", "error", rollbackErr)
		}
	}()

	now := time.Now()

	// Guarding on owner_id makes this the concurrency control point: two racing
	// transfers cannot both win, the loser sees ErrTeamNotFound.
	res, err := tx.ExecContext(ctx, `
		UPDATE teams
		SET owner_id = $1, updated_at = $2
		WHERE id = $3 AND owner_id = $4
	`, toUserID, now, teamID, fromUserID)
	if err != nil {
		return fmt.Errorf("failed to update team owner: %w", err)
	}
	if rowErr := expectOneRow(res, repositories.ErrTeamNotFound); rowErr != nil {
		return rowErr
	}

	res, err = tx.ExecContext(ctx, `
		UPDATE team_members
		SET role = $1, updated_at = $2
		WHERE team_id = $3 AND user_id = $4
	`, models.TeamMemberRoleOwner, now, teamID, toUserID)
	if err != nil {
		return fmt.Errorf("failed to promote new owner: %w", err)
	}
	if rowErr := expectOneRow(res, repositories.ErrTeamMemberNotFound); rowErr != nil {
		return rowErr
	}

	res, err = tx.ExecContext(ctx, `
		UPDATE team_members
		SET role = $1, updated_at = $2
		WHERE team_id = $3 AND user_id = $4
	`, models.TeamMemberRoleAdmin, now, teamID, fromUserID)
	if err != nil {
		return fmt.Errorf("failed to demote previous owner: %w", err)
	}
	if rowErr := expectOneRow(res, repositories.ErrTeamMemberNotFound); rowErr != nil {
		return rowErr
	}

	if commitErr := tx.Commit(); commitErr != nil {
		return fmt.Errorf("failed to commit ownership transfer: %w", commitErr)
	}

	return nil
}

// expectOneRow turns a zero-row UPDATE into notFound, so a transfer step that
// silently matched nothing aborts the transaction instead of committing a
// half-transferred team.
func expectOneRow(res sql.Result, notFound error) error {
	rowsAffected, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("failed to get rows affected: %w", err)
	}
	if rowsAffected == 0 {
		return notFound
	}
	return nil
}

// Update updates an existing team
func (r *TeamRepository) Update(ctx context.Context, team *models.Team) error {
	query := `
		UPDATE teams
		SET name = $1, slug = $2, description = $3, updated_at = $4
		WHERE id = $5 AND owner_id = $6
		RETURNING updated_at
	`

	err := r.db.QueryRowContext(ctx, query,
		team.Name, team.Slug, team.Description, team.UpdatedAt,
		team.ID, team.OwnerID,
	).Scan(&team.UpdatedAt)

	if isTeamSlugTaken(err) {
		return fmt.Errorf("failed to update team: %w", repositories.ErrTeamSlugTaken)
	}
	if err != nil {
		return mapNoRows(fmt.Errorf("failed to update team: %w", err), repositories.ErrTeamNotFound)
	}

	return nil
}

// Delete deletes a team by owner ID and team ID
func (r *TeamRepository) Delete(ctx context.Context, ownerID, teamID string) error {
	query := `DELETE FROM teams WHERE id = $1 AND owner_id = $2`

	result, err := r.db.ExecContext(ctx, query, teamID, ownerID)
	if err != nil {
		return fmt.Errorf("failed to delete team: %w", err)
	}

	rowsAffected, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("failed to get rows affected: %w", err)
	}

	if rowsAffected == 0 {
		return repositories.ErrTeamNotFound
	}

	return nil
}

// ListByOwnerID retrieves all teams owned by a user with pagination
func (r *TeamRepository) ListByOwnerID(
	ctx context.Context, ownerID string, limit, offset int,
) ([]models.Team, int, error) {
	// Get total count
	countQuery := `SELECT COUNT(*) FROM teams WHERE owner_id = $1`
	var totalCount int
	err := r.db.QueryRowContext(ctx, countQuery, ownerID).Scan(&totalCount)
	if err != nil {
		return nil, 0, fmt.Errorf("failed to count teams: %w", err)
	}

	// Get teams with pagination
	query := `
		SELECT id, organization_id, owner_id, name, slug, description, is_personal, created_at, updated_at
		FROM teams
		WHERE owner_id = $1
		ORDER BY created_at DESC
		LIMIT $2 OFFSET $3
	`

	rows, err := r.db.QueryContext(ctx, query, ownerID, limit, offset)
	if err != nil {
		return nil, 0, fmt.Errorf("failed to list teams: %w", err)
	}
	defer rows.Close() //nolint:errcheck

	var teams []models.Team
	for rows.Next() {
		var team models.Team
		err := rows.Scan(
			&team.ID, &team.OrganizationID, &team.OwnerID, &team.Name, &team.Slug,
			&team.Description, &team.IsPersonal, &team.CreatedAt, &team.UpdatedAt,
		)
		if err != nil {
			return nil, 0, fmt.Errorf("failed to scan team: %w", err)
		}
		teams = append(teams, team)
	}

	if err := rows.Err(); err != nil {
		return nil, 0, fmt.Errorf("error iterating teams: %w", err)
	}

	return teams, totalCount, nil
}

// ListByUserID retrieves all teams where the user is a member, with pagination
// Uses EXISTS subqueries to avoid Cartesian product with multi-member teams
func (r *TeamRepository) ListByUserID(
	ctx context.Context, userID, organizationID string, limit, offset int,
) ([]models.Team, int, error) {
	organization := nullableID(organizationID)
	countQuery := `
		SELECT COUNT(*)
		FROM teams t
		WHERE EXISTS (SELECT 1 FROM team_members WHERE team_id = t.id AND user_id = $1)
		  AND ($2::uuid IS NULL OR t.organization_id = $2)
		  AND EXISTS (SELECT 1 FROM organizations o WHERE o.id = t.organization_id AND o.status = 'active')
	`
	var totalCount int
	err := r.db.QueryRowContext(ctx, countQuery, userID, organization).Scan(&totalCount)
	if err != nil {
		return nil, 0, fmt.Errorf("failed to count teams: %w", err)
	}

	query := `
		SELECT t.id, t.organization_id, t.owner_id, t.name, t.slug, t.description, t.is_personal,
		t.created_at, t.updated_at
		FROM teams t
		WHERE EXISTS (SELECT 1 FROM team_members WHERE team_id = t.id AND user_id = $1)
		  AND ($2::uuid IS NULL OR t.organization_id = $2)
		  AND EXISTS (SELECT 1 FROM organizations o WHERE o.id = t.organization_id AND o.status = 'active')
		ORDER BY t.created_at DESC
		LIMIT $3 OFFSET $4
	`

	rows, err := r.db.QueryContext(ctx, query, userID, organization, limit, offset)
	if err != nil {
		return nil, 0, fmt.Errorf("failed to list teams: %w", err)
	}
	defer rows.Close() //nolint:errcheck

	var teams []models.Team
	for rows.Next() {
		var team models.Team
		err := rows.Scan(
			&team.ID, &team.OrganizationID, &team.OwnerID, &team.Name, &team.Slug,
			&team.Description, &team.IsPersonal, &team.CreatedAt, &team.UpdatedAt,
		)
		if err != nil {
			return nil, 0, fmt.Errorf("failed to scan team: %w", err)
		}
		teams = append(teams, team)
	}

	if err := rows.Err(); err != nil {
		return nil, 0, fmt.Errorf("error iterating teams: %w", err)
	}

	return teams, totalCount, nil
}

const (
	listAccessibleTeamsCountQuery = `
		SELECT COUNT(*)
		FROM teams t
		WHERE (
			EXISTS (SELECT 1 FROM team_members WHERE team_id = t.id AND user_id = $1)
			OR EXISTS (
				SELECT 1 FROM team_shares ts
				JOIN teams st ON st.id = ts.source_team_id AND NOT st.is_personal
				JOIN organizations so ON so.id = ts.organization_id AND so.status <> 'suspended'
				JOIN team_members stm ON stm.organization_id = ts.organization_id
					AND (ts.target_team_id IS NULL OR stm.team_id = ts.target_team_id)
				WHERE ts.source_team_id = t.id AND stm.user_id = $1
			)
		)
		  AND ($2::uuid IS NULL OR t.organization_id = $2)
		  AND EXISTS (SELECT 1 FROM organizations o WHERE o.id = t.organization_id AND o.status = 'active')
	`

	listAccessibleTeamsQuery = `
		SELECT t.id, t.organization_id, t.owner_id, t.name, t.slug, t.description, t.is_personal,
			t.created_at, t.updated_at,
			CASE
				WHEN EXISTS (SELECT 1 FROM team_members WHERE team_id = t.id AND user_id = $1) THEN 'member'
				ELSE 'shared'
			END AS access
		FROM teams t
		WHERE (
			EXISTS (SELECT 1 FROM team_members WHERE team_id = t.id AND user_id = $1)
			OR EXISTS (
				SELECT 1 FROM team_shares ts
				JOIN teams st ON st.id = ts.source_team_id AND NOT st.is_personal
				JOIN organizations so ON so.id = ts.organization_id AND so.status <> 'suspended'
				JOIN team_members stm ON stm.organization_id = ts.organization_id
					AND (ts.target_team_id IS NULL OR stm.team_id = ts.target_team_id)
				WHERE ts.source_team_id = t.id AND stm.user_id = $1
			)
		)
		  AND ($2::uuid IS NULL OR t.organization_id = $2)
		  AND EXISTS (SELECT 1 FROM organizations o WHERE o.id = t.organization_id AND o.status = 'active')
		ORDER BY EXISTS (SELECT 1 FROM team_members WHERE team_id = t.id AND user_id = $1) DESC,
			t.created_at DESC,
			t.id ASC
		LIMIT $3 OFFSET $4
	`
)

// ListAccessibleByUserID retrieves teams where the user is a member or has
// share-reader access via an intra-organization team share (#1710), with
// pagination. Member teams are ordered ahead of shared teams, each row carries
// its Access ("member" or "shared"), and suspended organizations are excluded.
func (r *TeamRepository) ListAccessibleByUserID(
	ctx context.Context, userID, organizationID string, limit, offset int,
) ([]models.Team, int, error) {
	organization := nullableID(organizationID)
	var totalCount int
	err := r.db.QueryRowContext(ctx, listAccessibleTeamsCountQuery, userID, organization).Scan(&totalCount)
	if err != nil {
		return nil, 0, fmt.Errorf("failed to count accessible teams: %w", err)
	}

	rows, err := r.db.QueryContext(ctx, listAccessibleTeamsQuery, userID, organization, limit, offset)
	if err != nil {
		return nil, 0, fmt.Errorf("failed to list accessible teams: %w", err)
	}
	defer rows.Close() //nolint:errcheck

	teams := make([]models.Team, 0)
	for rows.Next() {
		var team models.Team
		err := rows.Scan(
			&team.ID, &team.OrganizationID, &team.OwnerID, &team.Name, &team.Slug,
			&team.Description, &team.IsPersonal, &team.CreatedAt, &team.UpdatedAt, &team.Access,
		)
		if err != nil {
			return nil, 0, fmt.Errorf("failed to scan accessible team: %w", err)
		}
		teams = append(teams, team)
	}

	if err := rows.Err(); err != nil {
		return nil, 0, fmt.Errorf("error iterating accessible teams: %w", err)
	}

	return teams, totalCount, nil
}

// resolveTeamByIdentifierQuery resolves a team UUID or slug under a
// member-or-share-reader predicate (#812, #1710). Package-level so the
// integration suite can EXPLAIN the exact statement production runs (see
// ResolveByIdentifier for why each binding is shaped the way it is).
const resolveTeamByIdentifierQuery = `
	SELECT t.id, t.organization_id, t.owner_id, t.name, t.slug, t.description, t.is_personal,
		t.created_at, t.updated_at
	FROM teams t
	WHERE (($3::uuid IS NOT NULL AND t.id = $3::uuid)
			OR (t.slug = $2 AND NOT t.is_personal)
			OR (t.is_personal AND t.owner_id = $1 AND $2 IN (t.slug, '` + models.PersonalTeamSlug + `')))
		AND (
			EXISTS (SELECT 1 FROM team_members WHERE team_id = t.id AND user_id = $1)
			OR EXISTS (
				SELECT 1 FROM team_shares ts
				JOIN teams st ON st.id = ts.source_team_id AND NOT st.is_personal
				JOIN organizations so ON so.id = ts.organization_id AND so.status <> 'suspended'
				JOIN team_members stm ON stm.organization_id = ts.organization_id
					AND (ts.target_team_id IS NULL OR stm.team_id = ts.target_team_id)
				WHERE ts.source_team_id = t.id AND stm.user_id = $1
			)
		)
		AND ($4::uuid IS NULL OR t.organization_id = $4::uuid)
	ORDER BY (t.id = $3::uuid) IS TRUE DESC,
		EXISTS (SELECT 1 FROM team_members WHERE team_id = t.id AND user_id = $1) DESC,
		t.is_personal,
		t.created_at,
		t.id
	LIMIT 1
`

// uuidOrNil returns identifier as a bindable uuid parameter when it is
// UUID-shaped, and nil otherwise. Binding nil (rather than the raw string) is
// what lets a single statement carry an indexable `t.id = $3::uuid` arm that the
// planner prunes entirely for slug lookups.
//
// It binds the CANONICAL form, not the input: uuid.Parse also accepts
// `urn:uuid:...`, `{...}` and the hyphenless form, and Postgres rejects the first
// of those outright (22P02). Passing the input through would turn an identifier
// that is merely unusual into an infrastructure error — same generic message to
// the caller, but logged as a failure rather than a rejection.
func uuidOrNil(identifier string) interface{} {
	parsed, err := uuid.Parse(identifier)
	if err != nil {
		return nil
	}
	return parsed.String()
}

// ResolveByIdentifier resolves a team UUID or slug to a single team accessible
// to userID (as a member or via an intra-organization team share, #1710) in a
// single query, enforcing access in the SQL rather than post-filtering in Go.
// Member teams take precedence over shared teams. Returns
// repositories.ErrTeamNotFound when nothing matches, whether the team does not
// exist or the user has no access to it — callers rely on that
// indistinguishability for anti-enumeration.
func (r *TeamRepository) ResolveByIdentifier(
	ctx context.Context, userID, organizationID, identifier string,
) (*models.Team, error) {
	// The identifier is bound TWICE, and both bindings are load-bearing:
	//
	//   $2 (text) serves the slug arm. It cannot also serve the id arm —
	//   `t.id = $2 OR t.slug = $2` asks Postgres to infer one type for two
	//   incompatible comparisons and fails for EVERY identifier, UUID ones
	//   included (measured 42883, "operator does not exist: character varying =
	//   uuid", since lib/pq sends the argument as text).
	//
	//   $3 (uuid, NULL unless the identifier is UUID-shaped) serves the id arm.
	//   Casting the COLUMN instead (`t.id::text = $2`) fixes the type error but
	//   matches no index, and an OR with one unindexable arm seq-scans the whole
	//   table — measured 10.09ms over 50k teams versus 0.08ms here, plus a seq
	//   scan of team_members as the correlated EXISTS degrades with it. Comparing
	//   the column bare against a typed parameter keeps teams_pkey reachable, and
	//   a slug identifier prunes the NULL arm. The planner may also start from
	//   the user's memberships, which is as good: a user has few.
	//
	// The personal arm is served by the caller's own teams (owner_id). ORDER BY
	// makes the choice the documented one, and the same on every call: a shared
	// team's slug is unique per organization, not across several.
	//
	// Neither property is visible to sqlmock (it never type-checks arguments and
	// never plans anything) — the integration suite proves both, which is why the
	// statement is a package-level const it can EXPLAIN directly rather than a
	// copy that would drift from this one.
	var team models.Team
	err := r.db.QueryRowContext(
		ctx, resolveTeamByIdentifierQuery, userID, identifier, uuidOrNil(identifier), nullableID(organizationID),
	).Scan(
		&team.ID, &team.OrganizationID, &team.OwnerID, &team.Name, &team.Slug,
		&team.Description, &team.IsPersonal, &team.CreatedAt, &team.UpdatedAt,
	)
	if err != nil {
		return nil, mapNoRows(
			fmt.Errorf("failed to resolve team by identifier: %w", err),
			repositories.ErrTeamNotFound,
		)
	}

	return &team, nil
}

// CountByOwnerID counts all teams owned by a user
func (r *TeamRepository) CountByOwnerID(ctx context.Context, ownerID string) (int, error) {
	var count int
	query := "SELECT COUNT(*) FROM teams WHERE owner_id = $1"
	err := r.db.QueryRowContext(ctx, query, ownerID).Scan(&count)
	if err != nil {
		return 0, fmt.Errorf("failed to count teams: %w", err)
	}
	return count, nil
}

// GetTeamStats returns team-wide resource counts (projects, prompts, artifacts,
// blueprints, memories, feed_items) for the given team. Team access is authorized
// by the caller (the handler validates membership) so this counts purely by
// team_id; a team with no resources yields all-zero counts rather than an error.
func (r *TeamRepository) GetTeamStats(ctx context.Context, teamID string) (*models.TeamStatsResponse, error) {
	const query = `
		SELECT
			(SELECT COUNT(*) FROM projects   WHERE team_id = $1),
			(SELECT COUNT(*) FROM prompts    WHERE team_id = $1),
			(SELECT COUNT(*) FROM artifacts  WHERE team_id = $1),
			(SELECT COUNT(*) FROM blueprints WHERE team_id = $1),
			(SELECT COUNT(*) FROM memories   WHERE team_id = $1),
			(SELECT COUNT(*) FROM feed_items WHERE team_id = $1)`

	var stats models.TeamStatsResponse
	err := r.db.QueryRowContext(ctx, query, teamID).Scan(
		&stats.TotalProjects,
		&stats.TotalPrompts,
		&stats.TotalArtifacts,
		&stats.TotalBlueprints,
		&stats.TotalMemories,
		&stats.TotalFeedItems,
	)
	if err != nil {
		return nil, fmt.Errorf("failed to get team stats: %w", err)
	}

	return &stats, nil
}

// GetTeamResourceCreationMetrics returns sparse per-day creation counts per
// resource type (prompts, artifacts, blueprints, memories, projects) for the
// given team, counting rows created at or after `since`. Days with no creations
// for a type are omitted — the caller zero-fills them into a continuous daily
// series. Team access is authorized by the caller; this aggregates purely by
// team_id.
func (r *TeamRepository) GetTeamResourceCreationMetrics(
	ctx context.Context, teamID string, since time.Time,
) ([]models.TeamResourceCreationCount, error) {
	// The TO_CHAR keys must match the zero-fill series keys the handler builds,
	// which are UTC calendar days -- a key the handler did not generate is
	// dropped by the map lookup, silently, with no error and no log (#773).
	//
	// So the bucket has to be an explicitly UTC day, and the expression differs
	// by column family. prompts/artifacts/blueprints/projects are TIMESTAMPTZ:
	// `AT TIME ZONE 'UTC'` CONVERTS them, replacing the session timezone that a
	// bare DATE() would otherwise cast through. memories.created_at is a plain
	// TIMESTAMP, where the same operator does the OPPOSITE -- it assumes the
	// value is UTC and produces an aware one -- so that branch keeps a bare
	// DATE(), which is already session-independent. Same rule as
	// admin_dashboard.go, which documents the overload in full.
	//
	// Range predicates stay on the raw column so they remain index-eligible.
	// The memories branch needs its OWN placeholder, though: $2 is also bound to
	// TIMESTAMPTZ columns in the other branches, so Postgres infers it as
	// timestamptz -- and comparing the naive memories.created_at against a
	// timestamptz converts the COLUMN through the session timezone, dropping
	// every memory within the session's offset of `since`. That is the same
	// defect as the bucket, on the window edge, and casting the shared $2 does
	// not fix it (the cast then happens in the session zone too). A separate
	// $3::timestamp, bound to the same instant in UTC, is what makes the
	// comparison naive-to-naive. Verified against real Postgres under
	// Pacific/Auckland; see analytics_timezone_integration_test.go.
	const query = `
		SELECT TO_CHAR((created_at AT TIME ZONE 'UTC')::date, 'YYYY-MM-DD') AS date,
		       'prompts' AS resource_type, COUNT(*) AS count
		FROM prompts WHERE team_id = $1 AND created_at >= $2
		GROUP BY (created_at AT TIME ZONE 'UTC')::date
		UNION ALL
		SELECT TO_CHAR((created_at AT TIME ZONE 'UTC')::date, 'YYYY-MM-DD'), 'artifacts', COUNT(*)
		FROM artifacts WHERE team_id = $1 AND created_at >= $2
		GROUP BY (created_at AT TIME ZONE 'UTC')::date
		UNION ALL
		SELECT TO_CHAR((created_at AT TIME ZONE 'UTC')::date, 'YYYY-MM-DD'), 'blueprints', COUNT(*)
		FROM blueprints WHERE team_id = $1 AND created_at >= $2
		GROUP BY (created_at AT TIME ZONE 'UTC')::date
		UNION ALL
		SELECT TO_CHAR(DATE(created_at), 'YYYY-MM-DD'), 'memories', COUNT(*)
		FROM memories WHERE team_id = $1 AND created_at >= $3::timestamp GROUP BY DATE(created_at)
		UNION ALL
		SELECT TO_CHAR((created_at AT TIME ZONE 'UTC')::date, 'YYYY-MM-DD'), 'projects', COUNT(*)
		FROM projects WHERE team_id = $1 AND created_at >= $2
		GROUP BY (created_at AT TIME ZONE 'UTC')::date
		ORDER BY date, resource_type`

	rows, err := r.db.QueryContext(ctx, query, teamID, since, since.UTC())
	if err != nil {
		return nil, fmt.Errorf("failed to query team resource creation metrics: %w", err)
	}
	defer func() {
		if closeErr := rows.Close(); closeErr != nil {
			slog.Error("Failed to close rows", "error", closeErr)
		}
	}()

	counts := []models.TeamResourceCreationCount{}
	for rows.Next() {
		var c models.TeamResourceCreationCount
		if scanErr := rows.Scan(&c.Date, &c.ResourceType, &c.Count); scanErr != nil {
			return nil, fmt.Errorf("failed to scan team resource creation metric: %w", scanErr)
		}
		counts = append(counts, c)
	}
	if rowsErr := rows.Err(); rowsErr != nil {
		return nil, fmt.Errorf("failed to iterate team resource creation metrics: %w", rowsErr)
	}

	return counts, nil
}

// GetTeamFeedCreationMetrics returns sparse per-day creation counts for feeds
// (channels) and feed_items (AI updates) belonging to the given team, counting
// rows created at or after `since`. Days with no creations for an entity kind are
// omitted — the caller zero-fills them into a continuous daily series. Team access
// is authorized by the caller; this aggregates purely by team_id.
func (r *TeamRepository) GetTeamFeedCreationMetrics(
	ctx context.Context, teamID string, since time.Time,
) ([]models.TeamFeedCreationCount, error) {
	// feeds.created_at and feed_items.posted_at are both TIMESTAMPTZ, so both are
	// converted to a UTC day before bucketing -- a bare DATE() would cast through
	// the session timezone and produce keys the handler's zero-fill series never
	// generated, which the map lookup then drops silently (#773). TO_CHAR renders
	// the exact YYYY-MM-DD form those keys take.
	const query = `
		SELECT TO_CHAR((created_at AT TIME ZONE 'UTC')::date, 'YYYY-MM-DD') AS date,
		       'feeds' AS entity_type, COUNT(*) AS count
		FROM feeds WHERE team_id = $1 AND created_at >= $2
		GROUP BY (created_at AT TIME ZONE 'UTC')::date
		UNION ALL
		SELECT TO_CHAR((posted_at AT TIME ZONE 'UTC')::date, 'YYYY-MM-DD'), 'feed_items', COUNT(*)
		FROM feed_items WHERE team_id = $1 AND posted_at >= $2
		GROUP BY (posted_at AT TIME ZONE 'UTC')::date
		ORDER BY date, entity_type`

	rows, err := r.db.QueryContext(ctx, query, teamID, since)
	if err != nil {
		return nil, fmt.Errorf("failed to query team feed creation metrics: %w", err)
	}
	defer func() {
		if closeErr := rows.Close(); closeErr != nil {
			slog.Error("Failed to close rows", "error", closeErr)
		}
	}()

	counts := []models.TeamFeedCreationCount{}
	for rows.Next() {
		var c models.TeamFeedCreationCount
		if scanErr := rows.Scan(&c.Date, &c.EntityType, &c.Count); scanErr != nil {
			return nil, fmt.Errorf("failed to scan team feed creation metric: %w", scanErr)
		}
		counts = append(counts, c)
	}
	if rowsErr := rows.Err(); rowsErr != nil {
		return nil, fmt.Errorf("failed to iterate team feed creation metrics: %w", rowsErr)
	}

	return counts, nil
}

// teamSearchSpec describes the `teams` table for the keyword ladder. The FTS and
// trigram expressions must stay byte-identical (modulo the `t.` qualifier) to
// the migration-016 index expressions.
func teamSearchSpec() entitySearchSpec {
	return entitySearchSpec{
		table: "teams t",
		columns: "t.id, t.organization_id, t.owner_id, t.name, t.slug, t.description, t.is_personal, " +
			"t.created_at, t.updated_at, " +
			"CASE WHEN EXISTS (SELECT 1 FROM team_members WHERE team_id = t.id AND user_id = $2) " +
			"THEN 'member' ELSE 'shared' END AS access",
		nameExpr: "t.name",
		bodyExpr: "t.description",
		slugExpr: "t.slug",
		idExpr:   "t.id",
		// Tenancy-only member or share-reader check in active organizations
		// (D3: no role predicates in repository SQL; #1710). The status check
		// stays a scalar subquery rather than an EXISTS semi-join so the
		// planner does not drive the trigram pass from idx_teams_organization_id
		// instead of idx_teams_name_trgm.
		accessWhere: "(EXISTS (SELECT 1 FROM team_members WHERE team_id = t.id AND user_id = $2) " +
			"OR EXISTS (SELECT 1 FROM team_shares ts " +
			"JOIN teams st ON st.id = ts.source_team_id AND NOT st.is_personal " +
			"JOIN organizations so ON so.id = ts.organization_id AND so.status <> 'suspended' " +
			"JOIN team_members stm ON stm.organization_id = ts.organization_id " +
			"AND (ts.target_team_id IS NULL OR stm.team_id = ts.target_team_id) " +
			"WHERE ts.source_team_id = t.id AND stm.user_id = $2)) " +
			"AND (SELECT o.status FROM organizations o WHERE o.id = t.organization_id) = 'active'",
		organizationExpr: "t.organization_id",
		orderTiebreak:    "t.id ASC",
	}
}

// SearchTeams returns the teams the user can access (as a member or via an
// intra-organization team share) that match query, best match first, through
// the shared keyword ladder (exact -> strict FTS -> relaxed FTS -> trigram; see
// entity_search.go). Access is enforced in the SQL on every pass, so a team the
// caller cannot access can never appear.
//
// A blank query returns no rows rather than every team: "search for nothing" has
// no meaningful ranking, and callers that want a listing have ListAccessibleByUserID.
func (r *TeamRepository) SearchTeams(
	ctx context.Context, userID, organizationID, query string, limit int,
) ([]models.TeamSearchResult, error) {
	if strings.TrimSpace(query) == "" {
		return []models.TeamSearchResult{}, nil
	}

	var results []models.TeamSearchResult
	scan := func(rows *sql.Rows) (int, error) {
		results = results[:0]
		for rows.Next() {
			var hit models.TeamSearchResult
			if err := rows.Scan(
				&hit.ID, &hit.OrganizationID, &hit.OwnerID, &hit.Name, &hit.Slug,
				&hit.Description, &hit.IsPersonal, &hit.CreatedAt, &hit.UpdatedAt, &hit.Access, &hit.Score,
			); err != nil {
				return 0, fmt.Errorf("failed to scan team search result: %w", err)
			}
			results = append(results, hit)
		}
		return len(results), nil
	}

	in := searchInputs{
		query: query, userID: userID, uuidArg: uuidOrNil(query),
		organizationArg: nullableID(organizationID), limit: limit,
	}
	if err := runSearchLadder(ctx, r.db, teamSearchSpec(), in, scan); err != nil {
		return nil, err
	}

	if results == nil {
		results = []models.TeamSearchResult{}
	}
	return results, nil
}
