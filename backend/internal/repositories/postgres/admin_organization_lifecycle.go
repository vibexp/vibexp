package postgres

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/lib/pq"

	"github.com/vibexp/vibexp/internal/models"
	"github.com/vibexp/vibexp/internal/repositories"
)

// revokePendingInvitationsQuery is one literal for the same reason as
// revokeExpiredInvitationsQuery.
const revokePendingInvitationsQuery = `
	UPDATE organization_invitations SET status = $3, updated_at = now()
	WHERE organization_id = $1 AND invitee_email = ANY($2) AND status = $4
	RETURNING id, organization_id, inviter_id, invitee_email, role, team_assignments,
		token, status, expires_at, created_at, updated_at`

// ChangeLifecycle implements repositories.AdminOrganizationRepository.
func (r *AdminOrganizationRepository) ChangeLifecycle(
	ctx context.Context, organizationID string,
	change func(models.OrganizationLifecycle) (models.OrganizationLifecycle, error),
) (*models.OrganizationLifecycle, error) {
	var before models.OrganizationLifecycle
	err := runInTx(ctx, r.db, "an organization's lifecycle change", func(tx *sql.Tx) error {
		err := tx.QueryRowContext(ctx, `
			SELECT name, status, is_default, purge_after, now()
			FROM organizations WHERE id = $1 FOR NO KEY UPDATE`, organizationID).
			Scan(&before.Name, &before.Status, &before.IsDefault, &before.PurgeAfter, &before.Now)
		if err != nil {
			return mapNoRows(fmt.Errorf("failed to lock organization: %w", err), repositories.ErrOrganizationNotFound)
		}
		after, err := change(before)
		if err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, `
			UPDATE organizations SET (status, purge_after, updated_at) = ($2, $3, now())
			WHERE id = $1 AND (status, purge_after) IS DISTINCT FROM ($2::varchar, $3::timestamptz)`,
			organizationID, after.Status, after.PurgeAfter); err != nil {
			return fmt.Errorf("failed to change an organization's lifecycle: %w", err)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return &before, nil
}

// CreateOwnerInvitation implements repositories.AdminOrganizationRepository.
func (r *AdminOrganizationRepository) CreateOwnerInvitation(
	ctx context.Context, organizationID string, owner *models.OrganizationInvitation,
) ([]*models.OrganizationInvitation, error) {
	owner.InviteeEmail = models.NormalizeEmail(owner.InviteeEmail)
	var replaced []*models.OrganizationInvitation
	err := runInTx(ctx, r.db, "an owner invitation", func(tx *sql.Tx) error {
		// The lock CreateBatch takes, so an address never gets two invitations.
		var locked string
		err := tx.QueryRowContext(ctx, `SELECT id FROM organizations WHERE id = $1 FOR NO KEY UPDATE`, organizationID).
			Scan(&locked)
		if err != nil {
			return mapNoRows(fmt.Errorf("failed to lock organization: %w", err), repositories.ErrOrganizationNotFound)
		}
		rows, err := tx.QueryContext(ctx, revokePendingInvitationsQuery, organizationID,
			pq.Array([]string{owner.InviteeEmail}), models.InvitationStatusRevoked, models.InvitationStatusPending)
		if err != nil {
			return fmt.Errorf("failed to revoke pending invitations: %w", err)
		}
		if replaced, err = scanRevokedInvitations(rows); err != nil {
			return err
		}
		return insertOrganizationInvitation(ctx, tx, organizationID, owner)
	})
	if err != nil {
		return nil, err
	}
	return replaced, nil
}
