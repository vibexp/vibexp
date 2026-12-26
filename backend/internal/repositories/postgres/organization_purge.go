package postgres

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/vibexp/vibexp/internal/database"
	"github.com/vibexp/vibexp/internal/models"
	"github.com/vibexp/vibexp/internal/repositories"
)

// organizationPurgeLockID is the advisory lock that keeps replicas from purging
// the same organizations at once (#1780). Like auditPurgeLockID it only has to
// be unique among this database's advisory locks.
const organizationPurgeLockID int64 = 0x7662_6f72_7072_6772 // "vborprgr"

// Deleting a team or an organization removes the rows whose foreign keys cascade
// from it, directly or through other tables. The statements below remove the
// rest: tables without such a key, or with one that is set to NULL. The isolation
// suite (#1778) fails when a purge leaves a row of the organization behind in
// any table.
var (
	purgeTeamLeftovers = []string{
		// The queue names records only by their id. It goes first, while they exist.
		`DELETE FROM embedding_jobs j USING (
			SELECT id FROM prompts WHERE team_id = $1
			UNION ALL SELECT id FROM memories WHERE team_id = $1
			UNION ALL SELECT id FROM artifacts WHERE team_id = $1
			UNION ALL SELECT id FROM blueprints WHERE team_id = $1
			UNION ALL SELECT id FROM feed_items WHERE team_id = $1
		) x WHERE j.entity_id = x.id::text`,
		`DELETE FROM notifications WHERE team_id = $1`,
		`DELETE FROM misplaced_record_moves WHERE team_id = $1`,
		`DELETE FROM webhook_events WHERE team_id = $1::uuid::text`,
	}
	purgeOrganizationLeftovers = []string{
		`DELETE FROM activities WHERE organization_id = $1`,
		`DELETE FROM audit_events WHERE organization_id = $1::uuid::text`,
	}
)

// OrganizationPurgeRepository implements repositories.OrganizationPurgeRepository
// for PostgreSQL.
type OrganizationPurgeRepository struct {
	db *database.DB
}

// NewOrganizationPurgeRepository creates a new OrganizationPurgeRepository.
func NewOrganizationPurgeRepository(db *database.DB) repositories.OrganizationPurgeRepository {
	return &OrganizationPurgeRepository{db: db}
}

// TryOrganizationPurgeLock implements repositories.OrganizationPurgeRepository.
func (r *OrganizationPurgeRepository) TryOrganizationPurgeLock(ctx context.Context) (bool, func() error, error) {
	return tryAdvisoryLock(ctx, r.db, organizationPurgeLockID, "organization purge")
}

// ListOrganizationsDueForPurge implements repositories.OrganizationPurgeRepository.
func (r *OrganizationPurgeRepository) ListOrganizationsDueForPurge(
	ctx context.Context,
) ([]models.PurgeDueOrganization, error) {
	return queryAdminRows(ctx, r.db, "organizations due for purge",
		func(rows *sql.Rows) (models.PurgeDueOrganization, error) {
			var due models.PurgeDueOrganization
			err := rows.Scan(&due.ID, &due.Name, &due.Slug)
			return due, err
		}, `
		SELECT id, name, slug FROM organizations
		WHERE status = 'suspended' AND purge_after <= now()
		ORDER BY purge_after, id`)
}

// PurgeNextTeam implements repositories.OrganizationPurgeRepository.
func (r *OrganizationPurgeRepository) PurgeNextTeam(
	ctx context.Context, organizationID string, deleteObjects func(keys []string) error,
) (bool, error) {
	found := false
	err := runInTx(ctx, r.db, "the purge of a team", func(tx *sql.Tx) error {
		due, err := lockDueOrganization(ctx, tx, organizationID)
		if err != nil || !due {
			return err
		}
		var teamID string
		err = tx.QueryRowContext(ctx, `
			SELECT id FROM teams WHERE organization_id = $1 ORDER BY id LIMIT 1 FOR UPDATE`, organizationID).Scan(&teamID)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("failed to lock a team to purge: %w", err)
		}
		found = true
		return purgeTeam(ctx, tx, teamID, deleteObjects)
	})
	return found && err == nil, err
}

func purgeTeam(ctx context.Context, tx *sql.Tx, teamID string, deleteObjects func(keys []string) error) error {
	keys, err := attachmentObjectKeys(ctx, tx, teamID)
	if err != nil {
		return err
	}
	if err := deleteObjects(keys); err != nil {
		return err
	}
	if err := deleteLeftovers(ctx, tx, purgeTeamLeftovers, teamID); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM teams WHERE id = $1`, teamID); err != nil {
		return fmt.Errorf("failed to delete a team: %w", err)
	}
	return nil
}

// PurgeOrganization implements repositories.OrganizationPurgeRepository.
func (r *OrganizationPurgeRepository) PurgeOrganization(ctx context.Context, organizationID string) (bool, error) {
	done := false
	err := runInTx(ctx, r.db, "the purge of an organization", func(tx *sql.Tx) error {
		due, err := lockDueOrganization(ctx, tx, organizationID)
		if err != nil || !due {
			return err
		}
		if err := deleteLeftovers(ctx, tx, purgeOrganizationLeftovers, organizationID); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM organizations WHERE id = $1`, organizationID); err != nil {
			return fmt.Errorf("failed to delete an organization: %w", err)
		}
		done = true
		return nil
	})
	return done && err == nil, err
}

// lockDueOrganization locks the organization and reports whether its deletion is
// due. The lock makes a cancellation wait, which then finds it too late.
func lockDueOrganization(ctx context.Context, tx *sql.Tx, organizationID string) (bool, error) {
	var locked string
	err := tx.QueryRowContext(ctx, `
		SELECT id FROM organizations
		WHERE id = $1 AND status = 'suspended' AND purge_after <= now() AND NOT is_default
		FOR UPDATE`, organizationID).Scan(&locked)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("failed to lock an organization due for purge: %w", err)
	}
	return true, nil
}

func deleteLeftovers(ctx context.Context, tx *sql.Tx, statements []string, id string) error {
	for _, statement := range statements {
		if _, err := tx.ExecContext(ctx, statement, id); err != nil {
			return fmt.Errorf("failed to delete what a purge leaves behind: %w", err)
		}
	}
	return nil
}
