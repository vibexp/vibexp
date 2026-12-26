package postgres

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"

	"github.com/lib/pq"

	"github.com/vibexp/vibexp/internal/models"
	"github.com/vibexp/vibexp/internal/repositories"
)

// organizationMemberDetailQuery selects members with their account; a predicate
// on their state follows. The team count leaves out private workspaces: every
// account has one.
const organizationMemberDetailQuery = `
	SELECT om.user_id, u.email, u.name, u.avatar_url, om.role, om.created_at,
		(SELECT count(*)
		 FROM team_members tm
		 JOIN teams t ON t.id = tm.team_id
		 WHERE tm.organization_id = om.organization_id AND tm.user_id = om.user_id AND NOT t.is_personal),
		om.removed_at, om.purge_after
	FROM organization_members om
	JOIN users u ON u.id = om.user_id
	WHERE om.organization_id = $1`

// The two states a member is listed in: active, or removed and still within
// the retention (#1747).
const (
	activeMemberPredicate  = ` AND om.removed_at IS NULL`
	removedMemberPredicate = ` AND om.removed_at IS NOT NULL AND om.purge_after > now()`
)

func organizationMemberDetailFields(m *models.OrganizationMemberDetail) []any {
	return []any{
		&m.UserID, &m.Email, &m.Name, &m.AvatarURL, &m.Role, &m.JoinedAt, &m.TeamCount, &m.RemovedAt, &m.PurgeAfter,
	}
}

// GetMemberDetail implements repositories.OrganizationRepository.
func (r *OrganizationRepository) GetMemberDetail(
	ctx context.Context, organizationID, userID string,
) (*models.OrganizationMemberDetail, error) {
	var member models.OrganizationMemberDetail
	err := r.db.QueryRowContext(ctx,
		organizationMemberDetailQuery+activeMemberPredicate+` AND om.user_id = $2`, organizationID, userID).
		Scan(organizationMemberDetailFields(&member)...)
	if err != nil {
		return nil, mapNoRows(
			fmt.Errorf("failed to get organization member detail: %w", err), repositories.ErrOrganizationMemberNotFound)
	}
	return &member, nil
}

// ListMemberDetails implements repositories.OrganizationRepository.
func (r *OrganizationRepository) ListMemberDetails(
	ctx context.Context, organizationID string, filter repositories.OrganizationMemberFilter,
) ([]models.OrganizationMemberDetail, int, error) {
	// An empty search is the pattern %%, which matches everyone.
	const search = ` AND (u.name ILIKE $2 ESCAPE '\' OR u.email ILIKE $2 ESCAPE '\')`
	term := "%" + escapeLikePattern(filter.Search) + "%"
	state := activeMemberPredicate
	if filter.Removed {
		state = removedMemberPredicate
	}

	var total int
	err := r.db.QueryRowContext(ctx, `SELECT count(*)
		FROM organization_members om
		JOIN users u ON u.id = om.user_id
		WHERE om.organization_id = $1`+state+search, organizationID, term).Scan(&total)
	if err != nil {
		return nil, 0, fmt.Errorf("failed to count organization members: %w", err)
	}

	rows, err := r.db.QueryContext(ctx, organizationMemberDetailQuery+state+search+`
		ORDER BY lower(u.name), om.user_id LIMIT $3 OFFSET $4`, organizationID, term, filter.Limit, filter.Offset)
	if err != nil {
		return nil, 0, fmt.Errorf("failed to list organization member details: %w", err)
	}
	defer rows.Close() //nolint:errcheck

	members := []models.OrganizationMemberDetail{}
	for rows.Next() {
		var member models.OrganizationMemberDetail
		if err := rows.Scan(organizationMemberDetailFields(&member)...); err != nil {
			return nil, 0, fmt.Errorf("failed to scan organization member detail: %w", err)
		}
		members = append(members, member)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, fmt.Errorf("error iterating organization member details: %w", err)
	}
	return members, total, nil
}

// UpdateMemberRoles implements repositories.OrganizationRepository. Locking the
// organization row makes role changes in one organization take turns, so two
// owners who demote each other at the same time cannot both succeed.
func (r *OrganizationRepository) UpdateMemberRoles(
	ctx context.Context, organizationID string, userIDs []string, plan repositories.OrganizationRolePlan,
) ([]models.OrganizationRoleChange, error) {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("failed to begin transaction: %w", err)
	}
	defer func() {
		if rollbackErr := tx.Rollback(); rollbackErr != nil && !errors.Is(rollbackErr, sql.ErrTxDone) {
			slog.Error("Failed to roll back an organization role change", "error", rollbackErr)
		}
	}()

	var locked string
	err = tx.QueryRowContext(ctx, `SELECT id FROM organizations WHERE id = $1 FOR NO KEY UPDATE`, organizationID).
		Scan(&locked)
	if err != nil {
		return nil, mapNoRows(fmt.Errorf("failed to lock organization: %w", err), repositories.ErrOrganizationNotFound)
	}
	members, err := lockOrganizationMembers(ctx, tx, organizationID, userIDs)
	if err != nil {
		return nil, err
	}
	owners, err := countOrganizationOwners(ctx, tx, organizationID)
	if err != nil {
		return nil, err
	}

	current := make(map[string]models.OrganizationRole, len(members))
	for _, member := range members {
		current[member.UserID] = member.OldRole
	}
	planned, err := plan(current, owners)
	if err != nil {
		return nil, err
	}
	changes, err := writeOrganizationRoles(ctx, tx, members, planned)
	if err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("failed to commit organization role change: %w", err)
	}
	return changes, nil
}

// lockOrganizationMembers returns those of userIDs who are active members, as
// changes whose new role is still to be decided.
func lockOrganizationMembers(
	ctx context.Context, tx *sql.Tx, organizationID string, userIDs []string,
) ([]models.OrganizationRoleChange, error) {
	rows, err := tx.QueryContext(ctx, `
		SELECT om.user_id, u.email, om.role
		FROM organization_members om
		JOIN users u ON u.id = om.user_id
		WHERE om.organization_id = $1 AND om.user_id = ANY($2) AND om.removed_at IS NULL
		ORDER BY om.user_id
		FOR NO KEY UPDATE OF om`, organizationID, pq.Array(userIDs))
	if err != nil {
		return nil, fmt.Errorf("failed to lock organization members: %w", err)
	}
	defer rows.Close() //nolint:errcheck

	var members []models.OrganizationRoleChange
	for rows.Next() {
		member := models.OrganizationRoleChange{OrganizationID: organizationID}
		if err := rows.Scan(&member.UserID, &member.Email, &member.OldRole); err != nil {
			return nil, fmt.Errorf("failed to scan locked organization member: %w", err)
		}
		members = append(members, member)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("error iterating locked organization members: %w", err)
	}
	return members, nil
}

// countOrganizationOwners counts per role and picks the owners in Go: this
// package's SQL never filters on a role.
func countOrganizationOwners(ctx context.Context, tx *sql.Tx, organizationID string) (int, error) {
	rows, err := tx.QueryContext(ctx, `
		SELECT role, count(*) FROM organization_members
		WHERE organization_id = $1 AND removed_at IS NULL
		GROUP BY role`, organizationID)
	if err != nil {
		return 0, fmt.Errorf("failed to count organization roles: %w", err)
	}
	defer rows.Close() //nolint:errcheck

	owners := 0
	for rows.Next() {
		var role models.OrganizationRole
		var n int
		if err := rows.Scan(&role, &n); err != nil {
			return 0, fmt.Errorf("failed to scan organization role count: %w", err)
		}
		if role == models.OrganizationRoleOwner {
			owners = n
		}
	}
	if err := rows.Err(); err != nil {
		return 0, fmt.Errorf("error iterating organization role counts: %w", err)
	}
	return owners, nil
}

// writeOrganizationRoles writes the planned roles that differ from the current
// ones and returns those changes.
func writeOrganizationRoles(
	ctx context.Context, tx *sql.Tx, members []models.OrganizationRoleChange, planned map[string]models.OrganizationRole,
) ([]models.OrganizationRoleChange, error) {
	changes := make([]models.OrganizationRoleChange, 0, len(members))
	for _, member := range members {
		role, ok := planned[member.UserID]
		if !ok || role == member.OldRole {
			continue
		}
		_, err := tx.ExecContext(ctx, `
			UPDATE organization_members SET (role, updated_at) = ($3, now())
			WHERE organization_id = $1 AND user_id = $2`, member.OrganizationID, member.UserID, role)
		if err != nil {
			return nil, fmt.Errorf("failed to update organization member: %w", err)
		}
		member.NewRole = role
		changes = append(changes, member)
	}
	return changes, nil
}
