package postgres

import (
	"context"
	"database/sql"
	"fmt"
	"log/slog"

	"github.com/vibexp/vibexp/internal/database"
	"github.com/vibexp/vibexp/internal/models"
	"github.com/vibexp/vibexp/internal/repositories"
)

// TypeRepository is the Postgres implementation of repositories.TypeRepository.
// Global system defaults, an organization's types and a team's own live in the
// same table; reads union the three and writes are scoped to the team.
type TypeRepository struct {
	db *database.DB
}

// NewTypeRepository creates a new TypeRepository.
func NewTypeRepository(db *database.DB) repositories.TypeRepository {
	return &TypeRepository{db: db}
}

// typeColumns is the shared SELECT column list, ordered to match scanType.
const typeColumns = "id, team_id, organization_id, resource_type, slug, name, is_system, " +
	"created_by, created_at, updated_at"

// typeResourceArtifacts is the one resource type that consumes types today.
const typeResourceArtifacts = "artifacts"

const (
	// typeInOrganizationSQL reports whether organization $1 defines the slug.
	typeInOrganizationSQL = `
		SELECT EXISTS (
			SELECT 1 FROM types
			 WHERE organization_id = $1 AND resource_type = $2 AND slug = $3)`

	// typeVisibleSQL restricts a statement on types y with resource type $1 to
	// the rows team $2 can use: system defaults, its own, and its organization's
	// unless the team has its own row for the slug.
	typeVisibleSQL = ` y.resource_type = $1
		AND (y.is_system
		     OR y.team_id = $2
		     OR (y.organization_id = (SELECT organization_id FROM teams WHERE id = $2)
		         AND NOT EXISTS (
		             SELECT 1 FROM types own
		              WHERE own.team_id = $2 AND own.resource_type = $1 AND own.slug = y.slug)))`
)

func (r *TypeRepository) Create(ctx context.Context, t *models.Type) error {
	query := `
		INSERT INTO types (team_id, resource_type, slug, name, is_system, created_by)
		VALUES ($1, $2, $3, $4, FALSE, $5)
		RETURNING id, created_at, updated_at
	`
	// created_by is nullable (ON DELETE SET NULL); store NULL for an empty creator.
	var createdBy interface{}
	if t.CreatedBy != "" {
		createdBy = t.CreatedBy
	}

	created := *t
	err := runInTx(ctx, r.db, "type create", func(tx *sql.Tx) error {
		organizationID, err := lockOrganizationOfTeam(ctx, tx, t.TeamID, repositories.ErrTeamNotFound)
		if err != nil {
			return err
		}
		taken, err := organizationDefines(ctx, tx, typeInOrganizationSQL, organizationID, t.ResourceType, t.Slug)
		if err != nil {
			return err
		}
		if taken {
			return repositories.ErrTypeInOrganization
		}
		return mapTypeInsertError(tx.QueryRowContext(ctx, query,
			t.TeamID, t.ResourceType, t.Slug, t.Name, createdBy,
		).Scan(&created.ID, &created.CreatedAt, &created.UpdatedAt))
	})
	if err != nil {
		return err
	}
	created.IsSystem = false
	*t = created
	return nil
}

// mapTypeInsertError names the constraint failures an insert into types can hit.
func mapTypeInsertError(err error) error {
	switch {
	case err == nil:
		return nil
	case uniqueViolation(err) != nil:
		return repositories.ErrTypeAlreadyExists
	case isFKViolation(err):
		return fmt.Errorf("team not found for type: %w", err)
	default:
		return fmt.Errorf("failed to create type: %w", err)
	}
}

func (r *TypeRepository) GetBySlug(
	ctx context.Context, teamID, resourceType, slug string,
) (*models.Type, error) {
	query := "SELECT " + typeColumns + " FROM types y WHERE" + typeVisibleSQL + " AND y.slug = $3 LIMIT 1"

	t, err := scanType(r.db.QueryRowContext(ctx, query, resourceType, teamID, slug))
	if err != nil {
		return nil, mapNoRows(
			fmt.Errorf("failed to get type by slug: %w", err),
			repositories.ErrTypeNotFound,
		)
	}
	return t, nil
}

func (r *TypeRepository) List(
	ctx context.Context, teamID, resourceType string,
) ([]models.Type, error) {
	query := "SELECT " + typeColumns + " FROM types y WHERE" + typeVisibleSQL +
		" ORDER BY y.is_system DESC, (y.team_id IS NOT NULL), y.name ASC"

	rows, err := r.db.QueryContext(ctx, query, resourceType, teamID)
	if err != nil {
		return nil, fmt.Errorf("failed to list types: %w", err)
	}
	defer func() {
		if closeErr := rows.Close(); closeErr != nil {
			slog.Error("Failed to close rows", "error", closeErr)
		}
	}()

	types := make([]models.Type, 0)
	for rows.Next() {
		t, scanErr := scanType(rows)
		if scanErr != nil {
			return nil, fmt.Errorf("failed to scan type: %w", scanErr)
		}
		types = append(types, *t)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("failed to iterate types: %w", err)
	}
	return types, nil
}

func (r *TypeRepository) DeleteCustom(
	ctx context.Context, teamID, id, fallbackSlug string,
) error {
	tx, err := r.db.Begin()
	if err != nil {
		return fmt.Errorf("failed to begin transaction: %w", err)
	}
	committed := false
	defer func() {
		if committed {
			return
		}
		if rbErr := tx.Rollback(); rbErr != nil &&
			rbErr.Error() != "sql: transaction has already been committed or rolled back" {
			slog.Error("Failed to rollback transaction", "error", rbErr)
		}
	}()

	organizationID, err := lockOrganizationOfTeam(ctx, tx, teamID, repositories.ErrTypeNotFound)
	if err != nil {
		return err
	}

	// Delete only a non-system row owned by this team; capture its slug and
	// resource_type so we can reassign the resources that referenced it. A
	// system default or another team's row matches nothing here.
	var deletedSlug, resourceType string
	delErr := tx.QueryRowContext(ctx,
		"DELETE FROM types WHERE id = $1 AND team_id = $2 AND is_system = FALSE "+
			"RETURNING slug, resource_type",
		id, teamID,
	).Scan(&deletedSlug, &resourceType)
	if delErr != nil {
		return mapNoRows(
			fmt.Errorf("failed to delete custom type: %w", delErr),
			repositories.ErrTypeNotFound,
		)
	}

	// The organization's type of the same slug now applies to the team, so the
	// resources carry a valid type and stay as they are.
	inherited, err := organizationDefines(ctx, tx, typeInOrganizationSQL, organizationID, resourceType, deletedSlug)
	if err != nil {
		return err
	}

	// Reassign resources that referenced the deleted type to the fallback. Only
	// artifacts consume types today; other resource types will be added here as
	// they adopt the customizable-types system.
	if resourceType == typeResourceArtifacts && !inherited {
		// type is a frozen field of a locked artifact (issue #1290). Refusing
		// here, after the DELETE, lets the deferred rollback restore the type
		// row, so nothing changes.
		if err := refuseIfLocked(ctx, tx, repositories.ErrTypeUsedByLockedResource,
			typeLockedArtifactsSQL, teamID, deletedSlug); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx,
			"UPDATE artifacts SET type = $1, updated_at = now() WHERE team_id = $2 AND type = $3",
			fallbackSlug, teamID, deletedSlug,
		); err != nil {
			return fmt.Errorf("failed to reassign artifacts after type delete: %w", err)
		}
	}

	if err := tx.Commit(); err != nil {
		return fmt.Errorf("failed to commit transaction: %w", err)
	}
	committed = true
	return nil
}

// scanType scans one type row (from *sql.Row or *sql.Rows via rowScanner),
// mapping the nullable owners and created_by to empty strings on the model (a
// global default has no owner).
func scanType(s rowScanner) (*models.Type, error) {
	var (
		t                                 models.Type
		teamID, organizationID, createdBy sql.NullString
	)
	if err := s.Scan(
		&t.ID, &teamID, &organizationID, &t.ResourceType, &t.Slug, &t.Name,
		&t.IsSystem, &createdBy, &t.CreatedAt, &t.UpdatedAt,
	); err != nil {
		return nil, err
	}
	t.TeamID = teamID.String
	t.OrganizationID = organizationID.String
	t.CreatedBy = createdBy.String
	return &t, nil
}

// scanTypeRow is scanType for the list helpers, which collect values.
func scanTypeRow(rows *sql.Rows) (models.Type, error) {
	t, err := scanType(rows)
	if err != nil {
		return models.Type{}, err
	}
	return *t, nil
}
