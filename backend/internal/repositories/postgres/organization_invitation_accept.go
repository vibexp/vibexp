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
	// invitationOrganizationIsActive leaves out the invitations to a suspended
	// organization. They can be used again once it is reactivated.
	invitationOrganizationIsActive = `EXISTS (
			SELECT 1 FROM organizations o WHERE o.id = organization_id AND o.status = 'active')`
	getUsableInvitationByTokenQuery = `SELECT ` + organizationInvitationColumns + `
		FROM organization_invitations WHERE token = $1 AND status = $2 AND expires_at > now()
		  AND ` + invitationOrganizationIsActive
	listUsableInvitationsByEmailQuery = `SELECT ` + organizationInvitationColumns + `
		FROM organization_invitations WHERE invitee_email = $1 AND status = $2 AND expires_at > now()
		  AND ` + invitationOrganizationIsActive + `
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
// cannot overwrite one changed at the same moment, and a restore, a workspace
// transfer or a purge of the same person waits for it.
func (r *OrganizationInvitationRepository) Accept(
	ctx context.Context, invitation *models.OrganizationInvitation, userID string, workspace models.Team,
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
	err = tx.QueryRowContext(ctx, `
		SELECT id FROM organizations WHERE id = $1 AND status = 'active' FOR NO KEY UPDATE`,
		invitation.OrganizationID).Scan(&locked)
	if err != nil { // no row: suspended or deleted since the invitation was looked up
		return nil, mapNoRows(
			fmt.Errorf("failed to lock organization: %w", err), repositories.ErrOrganizationInvitationNotPending)
	}
	result, err := tx.ExecContext(ctx, closeUsableInvitationQuery,
		invitation.ID, models.InvitationStatusAccepted, models.InvitationStatusPending)
	if err = invitationClosed(result, err); err != nil {
		return nil, err
	}

	acceptance := &models.OrganizationInvitationAcceptance{}
	// Before the teams: team_members requires the organization membership.
	joined := organizationJoin{invitation: invitation, userID: userID, workspace: workspace}
	if err := joinOrganization(ctx, tx, joined, acceptance); err != nil {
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
	// Last, like everything else that reaches the user row (accountSurroundings).
	if err := setLastOrganization(ctx, tx, invitation.OrganizationID, userID); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("failed to commit invitation acceptance: %w", err)
	}
	return acceptance, nil
}

// organizationJoin is who joins through which invitation. workspace drafts the
// private workspace of someone who has none in the organization: they are new, or
// theirs was transferred while they were away.
type organizationJoin struct {
	invitation *models.OrganizationInvitation
	userID     string
	workspace  models.Team
}

// joinOrganization makes the user an active member with at least the invited
// role, recording in acceptance what changed. Every new account is a plain
// member of the default organization already, so an existing membership is the
// ordinary case, not a conflict. Someone who was removed comes back with their
// private workspace, as a restore would give it to them (#1829).
func joinOrganization(
	ctx context.Context, tx *sql.Tx, join organizationJoin, acceptance *models.OrganizationInvitationAcceptance,
) error {
	invitation, userID := join.invitation, join.userID
	members, err := lockOrganizationMembers(ctx, tx, invitation.OrganizationID, []string{userID})
	if err != nil {
		return err
	}
	if len(members) == 0 {
		_, err = tx.ExecContext(ctx, `
			INSERT INTO organization_members (organization_id, user_id, role)
			VALUES ($1, $2, $3)
			ON CONFLICT (organization_id, user_id) DO UPDATE
			SET (role, removed_at, purge_after, updated_at) = (EXCLUDED.role, NULL, NULL, now())`,
			invitation.OrganizationID, userID, invitation.Role)
		if err != nil {
			return fmt.Errorf("failed to create organization member: %w", err)
		}
		return joinWorkspace(ctx, tx, join, acceptance)
	}
	// An invitation raises a role and never lowers one.
	if !invitation.Role.Above(members[0].OldRole) {
		return nil
	}
	changes, err := writeOrganizationRoles(ctx, tx, members,
		map[string]models.OrganizationRole{userID: invitation.Role})
	if err != nil || len(changes) == 0 {
		return err
	}
	acceptance.RoleChange = &changes[0]
	return nil
}

// joinWorkspace gives someone who has just joined the organization, for the first
// time or again, their private workspace and records it in acceptance.
func joinWorkspace(
	ctx context.Context, tx *sql.Tx, join organizationJoin, acceptance *models.OrganizationInvitationAcceptance,
) error {
	workspaceID, created, err := restoreWorkspace(ctx, tx, join.invitation.OrganizationID, join.userID,
		join.workspace)
	if err != nil {
		return err
	}
	workspace := &models.OrganizationInvitationTeam{ID: workspaceID}
	err = tx.QueryRowContext(ctx, `SELECT name FROM teams WHERE id = $1`, workspaceID).Scan(&workspace.Name)
	if err != nil {
		return fmt.Errorf("failed to read a private workspace: %w", err)
	}
	acceptance.Workspace, acceptance.WorkspaceCreated = workspace, created
	return nil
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
