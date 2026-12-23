package postgres

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/lib/pq"

	"github.com/vibexp/vibexp/internal/database"
	"github.com/vibexp/vibexp/internal/models"
	"github.com/vibexp/vibexp/internal/repositories"
)

// OrganizationInvitationRepository implements
// repositories.OrganizationInvitationRepository for PostgreSQL.
type OrganizationInvitationRepository struct {
	db *database.DB
}

// NewOrganizationInvitationRepository creates a new OrganizationInvitationRepository.
func NewOrganizationInvitationRepository(db *database.DB) repositories.OrganizationInvitationRepository {
	return &OrganizationInvitationRepository{db: db}
}

const organizationInvitationColumns = `id, organization_id, inviter_id, invitee_email, role, team_assignments,
	token, status, expires_at, created_at, updated_at`

// The statements that return whole invitations, built from constants only.
const (
	// One literal, with organizationInvitationColumns written out: SonarCloud
	// (go:S2077) reports a concatenation passed to sql.Tx, even of constants.
	revokeExpiredInvitationsQuery = `
		UPDATE organization_invitations SET status = $3, updated_at = now()
		WHERE organization_id = $1 AND invitee_email = ANY($2) AND status = $4 AND expires_at <= now()
		RETURNING id, organization_id, inviter_id, invitee_email, role, team_assignments,
			token, status, expires_at, created_at, updated_at`
	listPendingInvitationsQuery = `SELECT ` + organizationInvitationColumns + `
		FROM organization_invitations WHERE organization_id = $1 AND status = $2
		ORDER BY created_at DESC, id LIMIT $3 OFFSET $4`
	listPendingTeamInvitationsQuery = `SELECT ` + organizationInvitationColumns + `
		FROM organization_invitations
		WHERE organization_id = $1 AND status = $2 AND team_assignments @> $3::jsonb
		ORDER BY created_at DESC, id`
	getOrganizationInvitationQuery = `SELECT ` + organizationInvitationColumns + `
		FROM organization_invitations WHERE organization_id = $1 AND id = $2`
	revokeInvitationQuery = `
		UPDATE organization_invitations SET status = $4, updated_at = now()
		WHERE organization_id = $1 AND id = $2 AND status = $3
		RETURNING ` + organizationInvitationColumns
	extendInvitationQuery = `
		UPDATE organization_invitations SET expires_at = $4, updated_at = now()
		WHERE organization_id = $1 AND id = $2 AND status = $3
		RETURNING ` + organizationInvitationColumns
)

func scanOrganizationInvitation(scan func(...any) error) (*models.OrganizationInvitation, error) {
	var inv models.OrganizationInvitation
	var assignments []byte
	if err := scan(&inv.ID, &inv.OrganizationID, &inv.InviterID, &inv.InviteeEmail, &inv.Role, &assignments,
		&inv.Token, &inv.Status, &inv.ExpiresAt, &inv.CreatedAt, &inv.UpdatedAt); err != nil {
		return nil, err
	}
	if err := json.Unmarshal(assignments, &inv.TeamAssignments); err != nil {
		return nil, fmt.Errorf("failed to decode team assignments: %w", err)
	}
	return &inv, nil
}

// CreateBatch implements repositories.OrganizationInvitationRepository.
func (r *OrganizationInvitationRepository) CreateBatch(
	ctx context.Context, organizationID string, invitations []*models.OrganizationInvitation,
) (created, replaced []*models.OrganizationInvitation, err error) {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, nil, fmt.Errorf("failed to begin creating invitations: %w", err)
	}
	defer func() {
		if rollbackErr := tx.Rollback(); rollbackErr != nil && !errors.Is(rollbackErr, sql.ErrTxDone) {
			slog.Error("Failed to roll back creating invitations", "error", rollbackErr)
		}
	}()

	// The lock makes calls for one organization take turns, so two of them
	// cannot both find that an address has no pending invitation.
	var locked string
	err = tx.QueryRowContext(ctx, `SELECT id FROM organizations WHERE id = $1 FOR NO KEY UPDATE`, organizationID).
		Scan(&locked)
	if err != nil {
		return nil, nil, mapNoRows(fmt.Errorf("failed to lock organization: %w", err), repositories.ErrOrganizationNotFound)
	}

	emails := make([]string, 0, len(invitations))
	for _, inv := range invitations {
		inv.InviteeEmail = models.NormalizeEmail(inv.InviteeEmail)
		emails = append(emails, inv.InviteeEmail)
	}
	// Before looking for live invitations: a resend at the same moment either
	// commits first and is found below, or finds its invitation revoked.
	replaced, err = revokeExpiredInvitations(ctx, tx, organizationID, emails)
	if err != nil {
		return nil, nil, err
	}
	pending, err := pendingInvitees(ctx, tx, organizationID, emails)
	if err != nil {
		return nil, nil, err
	}
	created = make([]*models.OrganizationInvitation, 0, len(invitations))
	for _, inv := range invitations {
		if pending[inv.InviteeEmail] {
			continue
		}
		if err = insertOrganizationInvitation(ctx, tx, organizationID, inv); err != nil {
			return nil, nil, err
		}
		created = append(created, inv)
	}
	if err = tx.Commit(); err != nil {
		return nil, nil, fmt.Errorf("failed to commit invitations: %w", err)
	}
	return created, replaced, nil
}

// CreateForTeam implements repositories.OrganizationInvitationRepository.
func (r *OrganizationInvitationRepository) CreateForTeam(
	ctx context.Context, organizationID, teamID string, invitations []*models.OrganizationInvitation,
) ([]*models.OrganizationInvitation, error) {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("failed to begin creating invitations: %w", err)
	}
	defer func() {
		if rollbackErr := tx.Rollback(); rollbackErr != nil && !errors.Is(rollbackErr, sql.ErrTxDone) {
			slog.Error("Failed to roll back creating invitations", "error", rollbackErr)
		}
	}()

	// The same lock as CreateBatch, so two sends for one organization take
	// turns and cannot both find that an address has no pending invitation.
	var locked string
	err = tx.QueryRowContext(ctx, `SELECT id FROM organizations WHERE id = $1 FOR NO KEY UPDATE`, organizationID).
		Scan(&locked)
	if err != nil {
		return nil, mapNoRows(fmt.Errorf("failed to lock organization: %w", err), repositories.ErrOrganizationNotFound)
	}

	emails := make([]string, 0, len(invitations))
	for _, inv := range invitations {
		inv.InviteeEmail = models.NormalizeEmail(inv.InviteeEmail)
		emails = append(emails, inv.InviteeEmail)
	}
	pending, err := pendingTeamInvitees(ctx, tx, organizationID, teamID, emails)
	if err != nil {
		return nil, err
	}
	created := make([]*models.OrganizationInvitation, 0, len(invitations))
	for _, inv := range invitations {
		if pending[inv.InviteeEmail] {
			continue
		}
		if err = insertOrganizationInvitation(ctx, tx, organizationID, inv); err != nil {
			return nil, err
		}
		pending[inv.InviteeEmail] = true
		created = append(created, inv)
	}
	if err = tx.Commit(); err != nil {
		return nil, fmt.Errorf("failed to commit invitations: %w", err)
	}
	return created, nil
}

// teamAssignmentFilter is the jsonb containment operand that matches an
// invitation assigning teamID, whatever the role.
func teamAssignmentFilter(teamID string) (string, error) {
	type teamOnly struct {
		TeamID string `json:"team_id"`
	}
	filter, err := json.Marshal([]teamOnly{{TeamID: teamID}})
	if err != nil {
		return "", fmt.Errorf("failed to encode team filter: %w", err)
	}
	return string(filter), nil
}

// pendingTeamInvitees returns which of emails have a pending, unexpired
// invitation assigning teamID.
func pendingTeamInvitees(
	ctx context.Context, tx *sql.Tx, organizationID, teamID string, emails []string,
) (map[string]bool, error) {
	filter, err := teamAssignmentFilter(teamID)
	if err != nil {
		return nil, err
	}
	rows, err := tx.QueryContext(ctx, `
		SELECT DISTINCT invitee_email FROM organization_invitations
		WHERE organization_id = $1 AND invitee_email = ANY($2) AND status = $3 AND expires_at > now()
			AND team_assignments @> $4::jsonb`,
		organizationID, pq.Array(emails), models.InvitationStatusPending, filter)
	if err != nil {
		return nil, fmt.Errorf("failed to query pending team invitations: %w", err)
	}
	defer rows.Close() //nolint:errcheck

	pending := make(map[string]bool)
	for rows.Next() {
		var email string
		if err := rows.Scan(&email); err != nil {
			return nil, fmt.Errorf("failed to scan pending team invitation: %w", err)
		}
		pending[email] = true
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("error iterating pending team invitations: %w", err)
	}
	return pending, nil
}

// ListPendingForTeam implements repositories.OrganizationInvitationRepository.
func (r *OrganizationInvitationRepository) ListPendingForTeam(
	ctx context.Context, organizationID, teamID string,
) ([]models.OrganizationInvitation, error) {
	filter, err := teamAssignmentFilter(teamID)
	if err != nil {
		return nil, err
	}
	rows, err := r.db.QueryContext(ctx, listPendingTeamInvitationsQuery,
		organizationID, models.InvitationStatusPending, filter)
	if err != nil {
		return nil, fmt.Errorf("failed to query team invitations: %w", err)
	}
	defer rows.Close() //nolint:errcheck

	invitations := make([]models.OrganizationInvitation, 0)
	for rows.Next() {
		inv, err := scanOrganizationInvitation(rows.Scan)
		if err != nil {
			return nil, fmt.Errorf("failed to scan team invitation: %w", err)
		}
		invitations = append(invitations, *inv)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("error iterating team invitations: %w", err)
	}
	return invitations, nil
}

// pendingInvitees returns which of emails have a pending, unexpired invitation.
func pendingInvitees(ctx context.Context, tx *sql.Tx, organizationID string, emails []string) (map[string]bool, error) {
	rows, err := tx.QueryContext(ctx, `
		SELECT DISTINCT invitee_email FROM organization_invitations
		WHERE organization_id = $1 AND invitee_email = ANY($2) AND status = $3 AND expires_at > now()`,
		organizationID, pq.Array(emails), models.InvitationStatusPending)
	if err != nil {
		return nil, fmt.Errorf("failed to query pending invitations: %w", err)
	}
	defer rows.Close() //nolint:errcheck

	pending := make(map[string]bool)
	for rows.Next() {
		var email string
		if err := rows.Scan(&email); err != nil {
			return nil, fmt.Errorf("failed to scan pending invitation: %w", err)
		}
		pending[email] = true
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("error iterating pending invitations: %w", err)
	}
	return pending, nil
}

// revokeExpiredInvitations retires the expired invitations of addresses that are
// invited again and returns them.
func revokeExpiredInvitations(
	ctx context.Context, tx *sql.Tx, organizationID string, emails []string,
) ([]*models.OrganizationInvitation, error) {
	rows, err := tx.QueryContext(ctx, revokeExpiredInvitationsQuery,
		organizationID, pq.Array(emails), models.InvitationStatusRevoked, models.InvitationStatusPending)
	if err != nil {
		return nil, fmt.Errorf("failed to revoke expired invitations: %w", err)
	}
	defer rows.Close() //nolint:errcheck

	var revoked []*models.OrganizationInvitation
	for rows.Next() {
		inv, err := scanOrganizationInvitation(rows.Scan)
		if err != nil {
			return nil, fmt.Errorf("failed to scan revoked invitation: %w", err)
		}
		revoked = append(revoked, inv)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("error iterating revoked invitations: %w", err)
	}
	return revoked, nil
}

func insertOrganizationInvitation(
	ctx context.Context, tx *sql.Tx, organizationID string, inv *models.OrganizationInvitation,
) error {
	if inv.TeamAssignments == nil {
		inv.TeamAssignments = []models.OrganizationTeamAssignment{}
	}
	assignments, err := json.Marshal(inv.TeamAssignments)
	if err != nil {
		return fmt.Errorf("failed to encode team assignments: %w", err)
	}
	inv.OrganizationID, inv.Status = organizationID, models.InvitationStatusPending
	err = tx.QueryRowContext(ctx, `
		INSERT INTO organization_invitations
			(organization_id, inviter_id, invitee_email, role, team_assignments, token, status, expires_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
		RETURNING id, expires_at, created_at, updated_at`,
		organizationID, inv.InviterID, inv.InviteeEmail, inv.Role, assignments, inv.Token, inv.Status, inv.ExpiresAt,
	).Scan(&inv.ID, &inv.ExpiresAt, &inv.CreatedAt, &inv.UpdatedAt)
	if err != nil {
		return fmt.Errorf("failed to create organization invitation: %w", err)
	}
	return nil
}

// ListPending implements repositories.OrganizationInvitationRepository.
func (r *OrganizationInvitationRepository) ListPending(
	ctx context.Context, organizationID string, limit, offset int,
) ([]models.OrganizationInvitation, int, error) {
	var total int
	err := r.db.QueryRowContext(ctx,
		`SELECT count(*) FROM organization_invitations WHERE organization_id = $1 AND status = $2`,
		organizationID, models.InvitationStatusPending).Scan(&total)
	if err != nil {
		return nil, 0, fmt.Errorf("failed to count organization invitations: %w", err)
	}
	rows, err := r.db.QueryContext(ctx, listPendingInvitationsQuery,
		organizationID, models.InvitationStatusPending, limit, offset)
	if err != nil {
		return nil, 0, fmt.Errorf("failed to query organization invitations: %w", err)
	}
	defer rows.Close() //nolint:errcheck

	invitations := make([]models.OrganizationInvitation, 0)
	for rows.Next() {
		inv, err := scanOrganizationInvitation(rows.Scan)
		if err != nil {
			return nil, 0, fmt.Errorf("failed to scan organization invitation: %w", err)
		}
		invitations = append(invitations, *inv)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, fmt.Errorf("error iterating organization invitations: %w", err)
	}
	return invitations, total, nil
}

// GetPending implements repositories.OrganizationInvitationRepository.
func (r *OrganizationInvitationRepository) GetPending(
	ctx context.Context, organizationID, invitationID string,
) (*models.OrganizationInvitation, error) {
	inv, err := scanOrganizationInvitation(r.db.QueryRowContext(
		ctx, getOrganizationInvitationQuery, organizationID, invitationID).Scan)
	if err != nil {
		return nil, mapNoRows(fmt.Errorf("failed to get organization invitation: %w", err),
			repositories.ErrOrganizationInvitationNotFound)
	}
	if inv.Status != models.InvitationStatusPending {
		return nil, repositories.ErrOrganizationInvitationNotPending
	}
	return inv, nil
}

// Revoke implements repositories.OrganizationInvitationRepository.
func (r *OrganizationInvitationRepository) Revoke(
	ctx context.Context, organizationID, invitationID string,
) (*models.OrganizationInvitation, error) {
	return r.updatePending(ctx, revokeInvitationQuery, organizationID, invitationID, models.InvitationStatusRevoked)
}

// Extend implements repositories.OrganizationInvitationRepository.
func (r *OrganizationInvitationRepository) Extend(
	ctx context.Context, organizationID, invitationID string, expiresAt time.Time,
) (*models.OrganizationInvitation, error) {
	return r.updatePending(ctx, extendInvitationQuery, organizationID, invitationID, expiresAt)
}

// updatePending runs query, whose new value is $4, while the invitation is
// pending. The condition is part of the query, so an acceptance or revocation
// at the same moment cannot be overwritten.
func (r *OrganizationInvitationRepository) updatePending(
	ctx context.Context, query, organizationID, invitationID string, value any,
) (*models.OrganizationInvitation, error) {
	inv, err := scanOrganizationInvitation(r.db.QueryRowContext(ctx, query,
		organizationID, invitationID, models.InvitationStatusPending, value).Scan)
	if err == nil {
		return inv, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return nil, fmt.Errorf("failed to update organization invitation: %w", err)
	}
	var exists bool
	err = r.db.QueryRowContext(ctx,
		`SELECT EXISTS (SELECT 1 FROM organization_invitations WHERE organization_id = $1 AND id = $2)`,
		organizationID, invitationID).Scan(&exists)
	if err != nil {
		return nil, fmt.Errorf("failed to look up organization invitation: %w", err)
	}
	if exists {
		return nil, repositories.ErrOrganizationInvitationNotPending
	}
	return nil, repositories.ErrOrganizationInvitationNotFound
}
