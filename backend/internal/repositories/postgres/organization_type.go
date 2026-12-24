package postgres

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/vibexp/vibexp/internal/database"
	"github.com/vibexp/vibexp/internal/models"
	"github.com/vibexp/vibexp/internal/repositories"
)

// OrganizationTypeRepository is the Postgres implementation of
// repositories.OrganizationTypeRepository. Its rows are those of `types` that
// carry an organization_id.
type OrganizationTypeRepository struct {
	db *database.DB
}

// NewOrganizationTypeRepository creates a new OrganizationTypeRepository.
func NewOrganizationTypeRepository(db *database.DB) repositories.OrganizationTypeRepository {
	return &OrganizationTypeRepository{db: db}
}

// The column order of the statements that return a row matches scanType.
const (
	orgTypeListSQL = `
		SELECT id, team_id, organization_id, resource_type, slug, name, is_system, created_by, created_at, updated_at
		  FROM types
		 WHERE resource_type = $1 AND (is_system OR organization_id = $2)
		 ORDER BY is_system DESC, name ASC, slug ASC`

	orgTypeSystemSlugSQL = `
		SELECT EXISTS (SELECT 1 FROM types WHERE is_system AND resource_type = $1 AND slug = $2)`

	// orgTypeUsedByTeamsSQL is orgStatusUsedByTeamsSQL for types.
	orgTypeUsedByTeamsSQL = `
		SELECT t.name, count(*) OVER ()
		  FROM types y
		  JOIN teams t ON t.id = y.team_id
		 WHERE t.organization_id = $1 AND y.resource_type = $2 AND y.slug = $3 AND NOT t.is_personal
		 ORDER BY t.name, t.id
		 LIMIT $4`

	orgTypeInsertSQL = `
		INSERT INTO types (organization_id, resource_type, slug, name, is_system, created_by)
		VALUES ($1, $2, $3, $4, FALSE, $5)
		RETURNING id, created_at, updated_at`

	orgTypeDeleteReturningSQL = `
		DELETE FROM types
		 WHERE organization_id = $1 AND id = $2
		RETURNING id, team_id, organization_id, resource_type, slug, name, is_system, created_by, created_at, updated_at`

	// orgTypeInheritedArtifactsSQL restricts an artifacts statement to type $3
	// in the teams of organization $1 that inherit it, which are those without a
	// type of their own for the slug.
	orgTypeInheritedArtifactsSQL = ` type = $3 AND team_id IN (
		SELECT t.id FROM teams t
		 WHERE t.organization_id = $1
		   AND NOT EXISTS (
			SELECT 1 FROM types own
			 WHERE own.team_id = t.id AND own.resource_type = $2 AND own.slug = $3))`

	orgTypeLockedArtifactsSQL = `
		SELECT count(*) FROM artifacts WHERE locked_by IS NOT NULL AND` + orgTypeInheritedArtifactsSQL

	orgTypeReassignArtifactsSQL = `
		UPDATE artifacts SET type = $4, updated_at = now() WHERE` + orgTypeInheritedArtifactsSQL
)

// Create implements repositories.OrganizationTypeRepository.
func (r *OrganizationTypeRepository) Create(ctx context.Context, t *models.Type) error {
	created := *t
	err := runInTx(ctx, r.db, "organization type create", func(tx *sql.Tx) error {
		if err := lockOrganizationDefinitions(ctx, tx, created.OrganizationID); err != nil {
			return err
		}
		// No unique index spans the system rows and the organization's.
		var system bool
		err := tx.QueryRowContext(ctx, orgTypeSystemSlugSQL, created.ResourceType, created.Slug).Scan(&system)
		if err != nil {
			return fmt.Errorf("failed to look up the slug in the system types: %w", err)
		}
		if system {
			return repositories.ErrTypeAlreadyExists
		}
		if err = refuseIfUsedByTeams(ctx, tx, orgTypeUsedByTeamsSQL,
			created.OrganizationID, created.ResourceType, created.Slug); err != nil {
			return err
		}
		err = tx.QueryRowContext(ctx, orgTypeInsertSQL,
			created.OrganizationID, created.ResourceType, created.Slug, created.Name,
			sql.NullString{String: created.CreatedBy, Valid: created.CreatedBy != ""},
		).Scan(&created.ID, &created.CreatedAt, &created.UpdatedAt)
		if uniqueViolation(err) != nil {
			return repositories.ErrTypeAlreadyExists
		}
		if err != nil {
			return fmt.Errorf("failed to create organization type: %w", err)
		}
		return nil
	})
	if err != nil {
		return err
	}
	created.IsSystem = false
	*t = created
	return nil
}

// List implements repositories.OrganizationTypeRepository.
func (r *OrganizationTypeRepository) List(
	ctx context.Context, organizationID, resourceType string,
) ([]models.Type, error) {
	return queryAdminRows(ctx, r.db, "organization types", scanTypeRow, orgTypeListSQL, resourceType, organizationID)
}

// DeleteCustom implements repositories.OrganizationTypeRepository.
func (r *OrganizationTypeRepository) DeleteCustom(
	ctx context.Context, organizationID, id, fallbackSlug string,
) (*models.Type, int, error) {
	var (
		deleted *models.Type
		moved   int
	)
	err := runInTx(ctx, r.db, "organization type delete", func(tx *sql.Tx) error {
		// Same reason as in OrganizationStatusRepository.DeleteAndReassign.
		if err := lockOrganizationDefinitions(ctx, tx, organizationID); err != nil {
			return err
		}
		var err error
		deleted, err = scanType(tx.QueryRowContext(ctx, orgTypeDeleteReturningSQL, organizationID, id))
		if err != nil {
			return mapNoRows(
				fmt.Errorf("failed to delete organization type: %w", err), repositories.ErrTypeNotFound)
		}
		// Only artifacts consume types today (TypeRepository.DeleteCustom).
		if deleted.ResourceType != typeResourceArtifacts {
			return nil
		}
		if err = refuseIfLockedCount(ctx, tx, repositories.ErrTypeUsedByLockedResource,
			orgTypeLockedArtifactsSQL, organizationID, deleted.ResourceType, deleted.Slug); err != nil {
			return err
		}
		moved, err = execCount(ctx, tx, orgTypeReassignArtifactsSQL,
			organizationID, deleted.ResourceType, deleted.Slug, fallbackSlug)
		if err != nil {
			return fmt.Errorf("failed to reassign artifacts after organization type delete: %w", err)
		}
		return nil
	})
	if err != nil {
		return nil, 0, err
	}
	return deleted, moved, nil
}
