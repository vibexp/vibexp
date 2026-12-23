package postgres

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"

	"github.com/vibexp/vibexp/internal/models"
	"github.com/vibexp/vibexp/internal/repositories"
)

// What the invited person does with an organization invitation (#1741).

const (
	getUsableInvitationByTokenQuery = `SELECT ` + organizationInvitationColumns + `
		FROM organization_invitations WHERE token = $1 AND status = $2 AND expires_at > now()`
	listUsableInvitationsByEmailQuery = `SELECT ` + organizationInvitationColumns + `
		FROM organization_invitations WHERE invitee_email = $1 AND status = $2 AND expires_at > now()
		ORDER BY created_at DESC, id`
	// closeUsableInvitationQuery ends an invitation that can still be used. The
	// condition is part of the update, so a link is used once.
	closeUsableInvitationQuery = `
		UPDATE organization_invitations SET status = $2, updated_at = now()
		WHERE id = $1 AND status = $3 AND expires_at > now()`
)

// GetUsableByToken implements repositories.OrganizationInvitationRepository.
func (r *OrganizationInvitationRepository) GetUsableByToken(
	ctx context.Context, token string,
) (*models.OrganizationInvitation, error) {
	inv, err := scanOrganizationInvitation(r.db.QueryRowContext(
		ctx, getUsableInvitationByTokenQuery, token, models.InvitationStatusPending).Scan)
	if err != nil {
		return nil, mapNoRows(fmt.Errorf("failed to get organization invitation by token: %w", err),
			repositories.ErrOrganizationInvitationNotFound)
	}
	return inv, nil
}

// ListUsableByEmail implements repositories.OrganizationInvitationRepository.
func (r *OrganizationInvitationRepository) ListUsableByEmail(
	ctx context.Context, email string,
) ([]models.OrganizationInvitation, error) {
	rows, err := r.db.QueryContext(ctx, listUsableInvitationsByEmailQuery,
		models.NormalizeEmail(email), models.InvitationStatusPending)
	if err != nil {
		return nil, fmt.Errorf("failed to query organization invitations by email: %w", err)
	}
	defer rows.Close() //nolint:errcheck

	invitations := make([]models.OrganizationInvitation, 0)
	for rows.Next() {
		inv, err := scanOrganizationInvitation(rows.Scan)
		if err != nil {
			return nil, fmt.Errorf("failed to scan organization invitation: %w", err)
		}
		invitations = append(invitations, *inv)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("error iterating organization invitations: %w", err)
	}
	return invitations, nil
}

// Reject implements repositories.OrganizationInvitationRepository.
func (r *OrganizationInvitationRepository) Reject(ctx context.Context, invitationID string) error {
	result, err := r.db.ExecContext(ctx, closeUsableInvitationQuery,
		invitationID, models.InvitationStatusRejected, models.InvitationStatusPending)
	return invitationClosed(result, err)
}

// invitationClosed reads the outcome of closeUsableInvitationQuery.
func invitationClosed(result sql.Result, err error) error {
	if err != nil {
		return fmt.Errorf("failed to close organization invitation: %w", err)
	}
	closed, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("failed to close organization invitation: %w", err)
	}
	if closed == 0 {
		return repositories.ErrOrganizationInvitationNotPending
	}
	return nil
}

// Accept implements repositories.OrganizationInvitationRepository. It locks the
// organization first, like inviting and role changes do, so a role decided here
// cannot overwrite one changed at the same moment.
func (r *OrganizationInvitationRepository) Accept(
	ctx context.Context, invitation *models.OrganizationInvitation, userID string,
) (*models.OrganizationInvitationAcceptance, error) {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("failed to begin invitation acceptance: %w", err)
	}
	defer func() {
		if rollbackErr := tx.Rollback(); rollbackErr != nil && !errors.Is(rollbackErr, sql.ErrTxDone) {
			slog.Error("Failed to roll back an organization invitation acceptance", "error", rollbackErr)
		}
	}()

	var locked string
	err = tx.QueryRowContext(ctx, `SELECT id FROM organizations WHERE id = $1 FOR NO KEY UPDATE`,
		invitation.OrganizationID).Scan(&locked)
	if err != nil {
		return nil, mapNoRows(fmt.Errorf("failed to lock organization: %w", err), repositories.ErrOrganizationNotFound)
	}
	result, err := tx.ExecContext(ctx, closeUsableInvitationQuery,
		invitation.ID, models.InvitationStatusAccepted, models.InvitationStatusPending)
	if err = invitationClosed(result, err); err != nil {
		return nil, err
	}

	acceptance := &models.OrganizationInvitationAcceptance{}
	// Before the teams: team_members requires the organization membership.
	acceptance.RoleChange, err = joinOrganization(ctx, tx, invitation, userID)
	if err != nil {
		return nil, err
	}
	for _, assignment := range invitation.TeamAssignments {
		team, err := joinAssignedTeam(ctx, tx, invitation.OrganizationID, userID, assignment)
		if err != nil {
			return nil, err
		}
		if team != nil {
			acceptance.Teams = append(acceptance.Teams, *team)
		}
	}
	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("failed to commit invitation acceptance: %w", err)
	}
	return acceptance, nil
}

// joinOrganization makes the user an active member with at least the invited
// role. Every new account is a plain member of the default organization already,
// so an existing membership is the ordinary case, not a conflict. It returns the
// change when an active member's role was raised.
func joinOrganization(
	ctx context.Context, tx *sql.Tx, invitation *models.OrganizationInvitation, userID string,
) (*models.OrganizationRoleChange, error) {
	members, err := lockOrganizationMembers(ctx, tx, invitation.OrganizationID, []string{userID})
	if err != nil {
		return nil, err
	}
	if len(members) == 0 {
		_, err = tx.ExecContext(ctx, `
			INSERT INTO organization_members (organization_id, user_id, role)
			VALUES ($1, $2, $3)
			ON CONFLICT (organization_id, user_id) DO UPDATE
			SET (role, removed_at, purge_after, updated_at) = (EXCLUDED.role, NULL, NULL, now())`,
			invitation.OrganizationID, userID, invitation.Role)
		if err != nil {
			return nil, fmt.Errorf("failed to create organization member: %w", err)
		}
		return nil, restoreWorkspaceAccess(ctx, tx, invitation.OrganizationID, userID)
	}
	// An invitation offers admin or member, so only a plain member can gain.
	if members[0].OldRole != models.OrganizationRoleMember {
		return nil, nil
	}
	changes, err := writeOrganizationRoles(ctx, tx, members,
		map[string]models.OrganizationRole{userID: invitation.Role})
	if err != nil || len(changes) == 0 {
		return nil, err
	}
	return &changes[0], nil
}

// joinAssignedTeam adds the user to a team, keeping the role of an existing
// member. It returns nil when the team no longer exists in the organization.
func joinAssignedTeam(
	ctx context.Context, tx *sql.Tx, organizationID, userID string, assignment models.OrganizationTeamAssignment,
) (*models.OrganizationInvitationTeam, error) {
	team := &models.OrganizationInvitationTeam{}
	// The lock keeps the team from being deleted before the insert.
	err := tx.QueryRowContext(ctx, `
		SELECT id, name FROM teams WHERE id = $1 AND organization_id = $2 AND NOT is_personal
		FOR KEY SHARE`, assignment.TeamID, organizationID).Scan(&team.ID, &team.Name)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("failed to look up an assigned team: %w", err)
	}
	_, err = tx.ExecContext(ctx, `
		INSERT INTO team_members (team_id, organization_id, user_id, role)
		VALUES ($1, $2, $3, $4)
		ON CONFLICT ON CONSTRAINT team_members_unique DO NOTHING`,
		team.ID, organizationID, userID, assignment.Role)
	if err != nil {
		return nil, fmt.Errorf("failed to create team member: %w", err)
	}
	return team, nil
}
