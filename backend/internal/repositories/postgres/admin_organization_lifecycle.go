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

// setDefaultLockQuery locks the organization and the current default in ID
// order, so two writers that lock both never wait on each other in a cycle.
const setDefaultLockQuery = `
	SELECT id, name, status, is_default, purge_after, now()
	FROM organizations WHERE id = $1 OR is_default
	ORDER BY id FOR NO KEY UPDATE`

// SetDefault implements repositories.AdminOrganizationRepository.
func (r *AdminOrganizationRepository) SetDefault(
	ctx context.Context, organizationID string, check func(models.OrganizationDefaultCandidate) error,
) (string, error) {
	var previous string
	err := runInTx(ctx, r.db, "a change of the default organization", func(tx *sql.Tx) error {
		// One writer at a time: a row lock alone lets a second writer, whose
		// snapshot predates the first one's commit, miss the new default.
		if _, err := tx.ExecContext(ctx,
			`SELECT pg_advisory_xact_lock(hashtextextended('organizations:default', 0))`); err != nil {
			return fmt.Errorf("failed to lock the default organization: %w", err)
		}
		candidate, current, err := lockDefaultCandidate(ctx, tx, organizationID)
		if err != nil {
			return err
		}
		if err = check(candidate); err != nil {
			return err
		}
		previous = current
		if candidate.IsDefault {
			return nil
		}
		// The unique index organizations_single_default allows one default, so the
		// old flag goes first.
		if _, err = tx.ExecContext(ctx, `
			UPDATE organizations SET (is_default, updated_at) = (false, now())
			WHERE is_default AND id <> $1`, organizationID); err != nil {
			return fmt.Errorf("failed to clear the default organization: %w", err)
		}
		if _, err = tx.ExecContext(ctx, `
			UPDATE organizations SET (is_default, updated_at) = (true, now()) WHERE id = $1`,
			organizationID); err != nil {
			return fmt.Errorf("failed to set the default organization: %w", err)
		}
		return nil
	})
	if err != nil {
		return "", err
	}
	return previous, nil
}

// lockDefaultCandidate locks the organization and the current default and reads
// the organization's state and the roles of its active members, which stay
// locked too. It returns the current default's ID.
func lockDefaultCandidate(
	ctx context.Context, tx *sql.Tx, organizationID string,
) (models.OrganizationDefaultCandidate, string, error) {
	var candidate models.OrganizationDefaultCandidate
	var current string
	found := false
	rows, err := tx.QueryContext(ctx, setDefaultLockQuery, organizationID)
	if err != nil {
		return candidate, "", fmt.Errorf("failed to lock organizations: %w", err)
	}
	defer closeAdminRows(rows, "default organization candidates")
	for rows.Next() {
		var id string
		var state models.OrganizationLifecycle
		if scanErr := rows.Scan(&id, &state.Name, &state.Status, &state.IsDefault, &state.PurgeAfter,
			&state.Now); scanErr != nil {
			return candidate, "", fmt.Errorf("failed to scan organization: %w", scanErr)
		}
		if state.IsDefault {
			current = id
		}
		if id == organizationID {
			candidate.OrganizationLifecycle, found = state, true
		}
	}
	if err = rows.Err(); err != nil {
		return candidate, "", fmt.Errorf("error iterating organizations: %w", err)
	}
	if !found {
		return candidate, "", repositories.ErrOrganizationNotFound
	}
	// The roles are read, not filtered on (TestNoRolePredicatesInRepositorySQL):
	// the service decides what makes an owner.
	roleRows, err := tx.QueryContext(ctx, `
		SELECT role FROM organization_members
		WHERE organization_id = $1 AND removed_at IS NULL
		FOR SHARE`, organizationID)
	if err != nil {
		return candidate, "", fmt.Errorf("failed to read organization members: %w", err)
	}
	defer closeAdminRows(roleRows, "organization member roles")
	for roleRows.Next() {
		var role models.OrganizationRole
		if scanErr := roleRows.Scan(&role); scanErr != nil {
			return candidate, "", fmt.Errorf("failed to scan organization member: %w", scanErr)
		}
		candidate.ActiveMemberRoles = append(candidate.ActiveMemberRoles, role)
	}
	if err = roleRows.Err(); err != nil {
		return candidate, "", fmt.Errorf("error iterating organization members: %w", err)
	}
	return candidate, current, nil
}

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
