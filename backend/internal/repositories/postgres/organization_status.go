package postgres

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/vibexp/vibexp/internal/database"
	"github.com/vibexp/vibexp/internal/models"
	"github.com/vibexp/vibexp/internal/repositories"
)

// OrganizationStatusRepository is the Postgres implementation of
// repositories.OrganizationStatusRepository. Its rows are those of
// `team_statuses` that carry an organization_id.
type OrganizationStatusRepository struct {
	db *database.DB
}

// NewOrganizationStatusRepository creates a new OrganizationStatusRepository.
func NewOrganizationStatusRepository(db *database.DB) repositories.OrganizationStatusRepository {
	return &OrganizationStatusRepository{db: db}
}

// The column order of the statements that return a row matches scanTeamStatus.
const (
	orgStatusInsertSQL = `
		INSERT INTO team_statuses (organization_id, resource_type, slug, name, created_by)
		VALUES ($1, $2, $3, $4, $5)
		RETURNING id, created_at, updated_at`

	orgStatusGetByIDSQL = `
		SELECT id, team_id, organization_id, resource_type, slug, name, created_by, created_at, updated_at
		  FROM team_statuses
		 WHERE organization_id = $1 AND id = $2`

	orgStatusListSQL = `
		SELECT id, team_id, organization_id, resource_type, slug, name, created_by, created_at, updated_at
		  FROM team_statuses
		 WHERE organization_id = $1 AND resource_type = $2
		 ORDER BY name ASC, slug ASC`

	// orgStatusLockNameSQL is teamStatusLockNameSQL for an organization's row.
	orgStatusLockNameSQL = `
		SELECT name
		  FROM team_statuses
		 WHERE organization_id = $1 AND id = $2
		   FOR NO KEY UPDATE`

	orgStatusUpdateNameSQL = `
		UPDATE team_statuses
		   SET name = $3, updated_at = now()
		 WHERE organization_id = $1 AND id = $2
		RETURNING id, team_id, organization_id, resource_type, slug, name, created_by, created_at, updated_at`

	orgStatusDeleteReturningSQL = `
		DELETE FROM team_statuses
		 WHERE organization_id = $1 AND id = $2
		RETURNING id, team_id, organization_id, resource_type, slug, name, created_by, created_at, updated_at`

	// orgStatusUsedByTeamsSQL names the normal teams that define the slug. A
	// private workspace does not count (see OrganizationStatusRepository).
	orgStatusUsedByTeamsSQL = `
		SELECT t.name, count(*) OVER ()
		  FROM team_statuses s
		  JOIN teams t ON t.id = s.team_id
		 WHERE t.organization_id = $1 AND s.resource_type = $2 AND s.slug = $3 AND NOT t.is_personal
		 ORDER BY t.name, t.id
		 LIMIT $4`

	// orgStatusInheritedSQL restricts a resource statement to status $3 in the
	// teams of organization $1 that inherit it, which are those without a status
	// of their own for the slug.
	orgStatusInheritedSQL = ` status = $3 AND team_id IN (
		SELECT t.id FROM teams t
		 WHERE t.organization_id = $1
		   AND NOT EXISTS (
			SELECT 1 FROM team_statuses own
			 WHERE own.team_id = t.id AND own.resource_type = $2 AND own.slug = $3))`

	// orgStatusUsageSQL ends a count of resources r per status: those of the
	// organization's teams, without the ones that carry a team's own status.
	orgStatusUsageSQL = `
		  JOIN teams t ON t.id = r.team_id
		 WHERE t.organization_id = $1
		   AND NOT EXISTS (
			SELECT 1 FROM team_statuses own
			 WHERE own.team_id = r.team_id AND own.resource_type = $2 AND own.slug = r.status)
		 GROUP BY r.status`
)

// orgStatusResourceSQL is teamStatusResourceSQL over the teams of an
// organization.
type orgStatusResourceSQL struct {
	usage string
	// reassign moves the inheriting teams' rows from status $3 to status $4,
	// leaving updated_at alone.
	reassign string
	// locked counts the rows reassign would move that are locked. Empty for
	// memories, which cannot be locked.
	locked string
}

var orgStatusResourceTables = map[string]orgStatusResourceSQL{
	models.StatusResourceTypePrompt: {
		usage:    `SELECT r.status, count(*) FROM prompts r` + orgStatusUsageSQL,
		reassign: `UPDATE prompts SET status = $4 WHERE` + orgStatusInheritedSQL,
		locked:   `SELECT count(*) FROM prompts WHERE locked_by IS NOT NULL AND` + orgStatusInheritedSQL,
	},
	models.StatusResourceTypeArtifact: {
		usage:    `SELECT r.status, count(*) FROM artifacts r` + orgStatusUsageSQL,
		reassign: `UPDATE artifacts SET status = $4 WHERE` + orgStatusInheritedSQL,
		locked:   `SELECT count(*) FROM artifacts WHERE locked_by IS NOT NULL AND` + orgStatusInheritedSQL,
	},
	models.StatusResourceTypeBlueprint: {
		usage:    `SELECT r.status, count(*) FROM blueprints r` + orgStatusUsageSQL,
		reassign: `UPDATE blueprints SET status = $4 WHERE` + orgStatusInheritedSQL,
		locked:   `SELECT count(*) FROM blueprints WHERE locked_by IS NOT NULL AND` + orgStatusInheritedSQL,
	},
	models.StatusResourceTypeMemory: {
		usage:    `SELECT r.status, count(*) FROM memories r` + orgStatusUsageSQL,
		reassign: `UPDATE memories SET status = $4 WHERE` + orgStatusInheritedSQL,
	},
}

// Create implements repositories.OrganizationStatusRepository.
func (r *OrganizationStatusRepository) Create(ctx context.Context, status *models.TeamStatus) error {
	created := *status
	err := runInTx(ctx, r.db, "organization status create", func(tx *sql.Tx) error {
		if err := lockOrganizationDefinitions(ctx, tx, created.OrganizationID); err != nil {
			return err
		}
		if err := refuseIfUsedByTeams(ctx, tx, orgStatusUsedByTeamsSQL,
			created.OrganizationID, created.ResourceType, created.Slug); err != nil {
			return err
		}
		err := tx.QueryRowContext(ctx, orgStatusInsertSQL,
			created.OrganizationID, created.ResourceType, created.Slug, created.Name, created.CreatedBy,
		).Scan(&created.ID, &created.CreatedAt, &created.UpdatedAt)
		if uniqueViolation(err) != nil {
			return repositories.ErrTeamStatusExists
		}
		if err != nil {
			return fmt.Errorf("failed to create organization status: %w", err)
		}
		return nil
	})
	if err != nil {
		return err
	}
	*status = created
	return nil
}

// GetByID implements repositories.OrganizationStatusRepository.
func (r *OrganizationStatusRepository) GetByID(
	ctx context.Context, organizationID, id string,
) (*models.TeamStatus, error) {
	status, err := scanTeamStatus(r.db.QueryRowContext(ctx, orgStatusGetByIDSQL, organizationID, id))
	if err != nil {
		return nil, mapNoRows(
			fmt.Errorf("failed to get organization status: %w", err), repositories.ErrTeamStatusNotFound)
	}
	return &status, nil
}

// List implements repositories.OrganizationStatusRepository.
func (r *OrganizationStatusRepository) List(
	ctx context.Context, organizationID, resourceType string,
) ([]models.TeamStatus, error) {
	return queryAdminRows(ctx, r.db, "organization statuses",
		func(rows *sql.Rows) (models.TeamStatus, error) { return scanTeamStatus(rows) },
		orgStatusListSQL, organizationID, resourceType)
}

// UpdateName implements repositories.OrganizationStatusRepository.
func (r *OrganizationStatusRepository) UpdateName(
	ctx context.Context, organizationID, id, name string,
) (repositories.TeamStatusChange, error) {
	var change repositories.TeamStatusChange
	err := runInTx(ctx, r.db, "organization status rename", func(tx *sql.Tx) error {
		err := tx.QueryRowContext(ctx, orgStatusLockNameSQL, organizationID, id).Scan(&change.PreviousName)
		if err != nil {
			return mapNoRows(
				fmt.Errorf("failed to read organization status for rename: %w", err),
				repositories.ErrTeamStatusNotFound)
		}
		renamed, err := scanTeamStatus(tx.QueryRowContext(ctx, orgStatusUpdateNameSQL, organizationID, id, name))
		if err != nil {
			return fmt.Errorf("failed to rename organization status: %w", err)
		}
		change.Status = &renamed
		return nil
	})
	if err != nil {
		return repositories.TeamStatusChange{}, err
	}
	return change, nil
}

// UsageCounts implements repositories.OrganizationStatusRepository.
func (r *OrganizationStatusRepository) UsageCounts(
	ctx context.Context, organizationID, resourceType string,
) (map[string]int, error) {
	table, ok := orgStatusResourceTables[resourceType]
	if !ok {
		return nil, fmt.Errorf("%w: %q", errTeamStatusResourceTypeUnknown, resourceType)
	}
	return queryStatusCounts(ctx, r.db, table.usage, organizationID, resourceType)
}

// DeleteAndReassign implements repositories.OrganizationStatusRepository.
func (r *OrganizationStatusRepository) DeleteAndReassign(
	ctx context.Context, organizationID, id, defaultStatus string,
) (repositories.TeamStatusChange, error) {
	var change repositories.TeamStatusChange
	err := runInTx(ctx, r.db, "organization status delete", func(tx *sql.Tx) error {
		// The lock settles which teams have a row of their own for the slug: a
		// team delete either committed before it, and the team's resources move
		// here, or runs after this one and moves them itself.
		if err := lockOrganizationDefinitions(ctx, tx, organizationID); err != nil {
			return err
		}
		deleted, err := scanTeamStatus(tx.QueryRowContext(ctx, orgStatusDeleteReturningSQL, organizationID, id))
		if err != nil {
			return mapNoRows(
				fmt.Errorf("failed to delete organization status: %w", err), repositories.ErrTeamStatusNotFound)
		}
		change.Status = &deleted
		change.ReassignedCount, err = reassignOrganizationStatus(ctx, tx, &deleted, defaultStatus)
		return err
	})
	if err != nil {
		return repositories.TeamStatusChange{}, err
	}
	return change, nil
}

// reassignOrganizationStatus moves the resources that carry a deleted
// organization status to defaultStatus and returns how many there were.
func reassignOrganizationStatus(
	ctx context.Context, tx *sql.Tx, deleted *models.TeamStatus, defaultStatus string,
) (int, error) {
	table, ok := orgStatusResourceTables[deleted.ResourceType]
	if !ok {
		return 0, fmt.Errorf("%w: %q", errTeamStatusResourceTypeUnknown, deleted.ResourceType)
	}
	if table.locked != "" {
		if err := refuseIfLockedCount(ctx, tx, repositories.ErrTeamStatusUsedByLockedResource,
			table.locked, deleted.OrganizationID, deleted.ResourceType, deleted.Slug); err != nil {
			return 0, err
		}
	}
	if _, err := tx.ExecContext(ctx, teamStatusPreserveUpdatedAtSQL); err != nil {
		return 0, fmt.Errorf("failed to preserve updated_at for status reassignment: %w", err)
	}
	moved, err := execCount(ctx, tx, table.reassign,
		deleted.OrganizationID, deleted.ResourceType, deleted.Slug, defaultStatus)
	if err != nil {
		return 0, fmt.Errorf("failed to reassign %s resources after organization status delete: %w",
			deleted.ResourceType, err)
	}
	return moved, nil
}
