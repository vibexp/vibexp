package postgres

import (
	"context"
	"fmt"

	"github.com/lib/pq"

	"github.com/vibexp/vibexp/internal/database"
	"github.com/vibexp/vibexp/internal/models"
	"github.com/vibexp/vibexp/internal/repositories"
)

const (
	organizationColumns = `o.id, o.name, o.slug, o.status, o.is_default, o.allow_team_overrides,
		o.created_by, o.created_at, o.updated_at`
	organizationMemberColumns = `organization_id, user_id, role, default_team_id,
		removed_at, purge_after, created_at, updated_at`
)

// OrganizationRepository implements repositories.OrganizationRepository for PostgreSQL.
type OrganizationRepository struct {
	db *database.DB
}

// NewOrganizationRepository creates a new OrganizationRepository.
func NewOrganizationRepository(db *database.DB) repositories.OrganizationRepository {
	return &OrganizationRepository{db: db}
}

// organizationFields are the scan targets for organizationColumns, in order.
func organizationFields(o *models.Organization) []any {
	return []any{
		&o.ID, &o.Name, &o.Slug, &o.Status, &o.IsDefault, &o.AllowTeamOverrides,
		&o.CreatedBy, &o.CreatedAt, &o.UpdatedAt,
	}
}

// organizationMemberFields are the scan targets for organizationMemberColumns, in order.
func organizationMemberFields(m *models.OrganizationMember) []any {
	return []any{
		&m.OrganizationID, &m.UserID, &m.Role, &m.DefaultTeamID,
		&m.RemovedAt, &m.PurgeAfter, &m.CreatedAt, &m.UpdatedAt,
	}
}

// GetByID implements repositories.OrganizationRepository.
func (r *OrganizationRepository) GetByID(ctx context.Context, organizationID string) (*models.Organization, error) {
	return r.getOne(ctx, `SELECT `+organizationColumns+` FROM organizations o WHERE o.id = $1`, organizationID)
}

// GetDefault implements repositories.OrganizationRepository.
func (r *OrganizationRepository) GetDefault(ctx context.Context) (*models.Organization, error) {
	return r.getOne(ctx, `SELECT `+organizationColumns+` FROM organizations o WHERE o.is_default`)
}

func (r *OrganizationRepository) getOne(ctx context.Context, query string, args ...any) (*models.Organization, error) {
	var org models.Organization
	if err := r.db.QueryRowContext(ctx, query, args...).Scan(organizationFields(&org)...); err != nil {
		return nil, mapNoRows(fmt.Errorf("failed to get organization: %w", err), repositories.ErrOrganizationNotFound)
	}
	return &org, nil
}

// ListForUser implements repositories.OrganizationRepository.
func (r *OrganizationRepository) ListForUser(ctx context.Context, userID string) ([]models.UserOrganization, error) {
	query := `SELECT ` + organizationColumns + `, om.role, om.default_team_id
		FROM organizations o
		JOIN organization_members om ON om.organization_id = o.id
		WHERE om.user_id = $1 AND om.removed_at IS NULL
		ORDER BY o.is_default DESC, o.name, o.id`

	rows, err := r.db.QueryContext(ctx, query, userID)
	if err != nil {
		return nil, fmt.Errorf("failed to list organizations for user: %w", err)
	}
	defer rows.Close() //nolint:errcheck

	organizations := []models.UserOrganization{}
	for rows.Next() {
		var org models.UserOrganization
		if err := rows.Scan(append(organizationFields(&org.Organization), &org.Role, &org.DefaultTeamID)...); err != nil {
			return nil, fmt.Errorf("failed to scan organization: %w", err)
		}
		organizations = append(organizations, org)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("error iterating organizations: %w", err)
	}
	return organizations, nil
}

// GetMember implements repositories.OrganizationRepository.
func (r *OrganizationRepository) GetMember(
	ctx context.Context, organizationID, userID string,
) (*models.OrganizationMember, error) {
	query := `SELECT ` + organizationMemberColumns + `,
			(SELECT o.status FROM organizations o WHERE o.id = organization_id)
		FROM organization_members
		WHERE organization_id = $1 AND user_id = $2 AND removed_at IS NULL`

	var member models.OrganizationMember
	err := r.db.QueryRowContext(ctx, query, organizationID, userID).
		Scan(append(organizationMemberFields(&member), &member.OrganizationStatus)...)
	if err != nil {
		return nil, mapNoRows(
			fmt.Errorf("failed to get organization member: %w", err), repositories.ErrOrganizationMemberNotFound)
	}
	return &member, nil
}

// SetMissingDefaultTeam implements repositories.OrganizationRepository.
func (r *OrganizationRepository) SetMissingDefaultTeam(
	ctx context.Context, organizationID, userID, teamID string,
) error {
	return setMissingDefaultTeam(ctx, r.db, organizationID, userID, teamID)
}

func setMissingDefaultTeam(ctx context.Context, db sqlExecer, organizationID, userID, teamID string) error {
	_, err := db.ExecContext(ctx, `
		UPDATE organization_members SET default_team_id = $3, updated_at = now()
		WHERE organization_id = $1 AND user_id = $2 AND default_team_id IS NULL`,
		organizationID, userID, teamID)
	if err != nil {
		return fmt.Errorf("failed to set the default team of an organization member: %w", err)
	}
	return nil
}

// SetLastOrganization implements repositories.OrganizationRepository.
func (r *OrganizationRepository) SetLastOrganization(ctx context.Context, organizationID, userID string) error {
	return setLastOrganization(ctx, r.db, organizationID, userID)
}

func setLastOrganization(ctx context.Context, db sqlExecer, organizationID, userID string) error {
	result, err := db.ExecContext(ctx, `
		UPDATE users u SET last_organization_id = o.id
		FROM organizations o
		JOIN organization_members om ON om.organization_id = o.id
		WHERE u.id = $2 AND om.user_id = u.id AND o.id = $1
		  AND om.removed_at IS NULL AND o.status = 'active' AND u.status <> 'deleted'`, organizationID, userID)
	if err != nil {
		return fmt.Errorf("failed to set the last organization of a user: %w", err)
	}
	updated, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("failed to set the last organization of a user: %w", err)
	}
	if updated == 0 {
		return repositories.ErrOrganizationMemberNotFound
	}
	return nil
}

// ListMembers implements repositories.OrganizationRepository.
func (r *OrganizationRepository) ListMembers(
	ctx context.Context, organizationID string,
) ([]models.OrganizationMember, error) {
	query := `SELECT ` + organizationMemberColumns + `
		FROM organization_members
		WHERE organization_id = $1 AND removed_at IS NULL
		ORDER BY created_at, user_id`

	rows, err := r.db.QueryContext(ctx, query, organizationID)
	if err != nil {
		return nil, fmt.Errorf("failed to list organization members: %w", err)
	}
	defer rows.Close() //nolint:errcheck

	members := []models.OrganizationMember{}
	for rows.Next() {
		var member models.OrganizationMember
		if err := rows.Scan(organizationMemberFields(&member)...); err != nil {
			return nil, fmt.Errorf("failed to scan organization member: %w", err)
		}
		members = append(members, member)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("error iterating organization members: %w", err)
	}
	return members, nil
}

// Count implements repositories.OrganizationRepository.
func (r *OrganizationRepository) Count(ctx context.Context) (int, error) {
	var n int
	if err := r.db.QueryRowContext(ctx, `SELECT count(*) FROM organizations`).Scan(&n); err != nil {
		return 0, fmt.Errorf("failed to count organizations: %w", err)
	}
	return n, nil
}

// AssignOwnersOnce implements repositories.OrganizationRepository. The marker
// is checked again on the row the UPDATE locks, so two servers booting at once
// assign, and report, each member once.
func (r *OrganizationRepository) AssignOwnersOnce(
	ctx context.Context, organizationID string, userIDs []string,
) ([]models.OrganizationRoleChange, error) {
	const query = `
		WITH before AS (
			SELECT om.user_id, om.role, u.email
			FROM organization_members om
			JOIN users u ON u.id = om.user_id
			WHERE om.organization_id = $1 AND om.user_id = ANY($2)
			  AND om.removed_at IS NULL AND om.owner_assigned_at IS NULL
			FOR UPDATE OF om
		)
		UPDATE organization_members om
		SET (role, owner_assigned_at, updated_at) = ($3, now(), now())
		FROM before
		WHERE om.organization_id = $1 AND om.user_id = before.user_id AND om.owner_assigned_at IS NULL
		RETURNING om.user_id, before.email, before.role, om.role`

	rows, err := r.db.QueryContext(ctx, query, organizationID, pq.Array(userIDs), models.OrganizationRoleOwner)
	if err != nil {
		return nil, fmt.Errorf("failed to assign organization owners: %w", err)
	}
	defer rows.Close() //nolint:errcheck

	var changes []models.OrganizationRoleChange
	for rows.Next() {
		change := models.OrganizationRoleChange{OrganizationID: organizationID}
		if err := rows.Scan(&change.UserID, &change.Email, &change.OldRole, &change.NewRole); err != nil {
			return nil, fmt.Errorf("failed to scan assigned organization owner: %w", err)
		}
		changes = append(changes, change)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("error iterating assigned organization owners: %w", err)
	}
	return changes, nil
}

// PromoteMemberToAdmin implements repositories.OrganizationRepository. It is
// one statement, so a member made an owner meanwhile is not lowered to admin.
func (r *OrganizationRepository) PromoteMemberToAdmin(
	ctx context.Context, organizationID, userID string,
) (*models.OrganizationRoleChange, error) {
	const query = `
		WITH before AS (
			SELECT om.user_id, om.role, u.email
			FROM organization_members om
			JOIN users u ON u.id = om.user_id
			WHERE om.organization_id = $1 AND om.user_id = $2 AND om.removed_at IS NULL
			FOR UPDATE OF om
		)
		UPDATE organization_members om
		SET (role, updated_at) = (CASE before.role WHEN $3 THEN $4 ELSE before.role END, now())
		FROM before
		WHERE om.organization_id = $1 AND om.user_id = before.user_id
		RETURNING before.email, before.role, om.role`

	change := models.OrganizationRoleChange{OrganizationID: organizationID, UserID: userID}
	err := r.db.QueryRowContext(ctx, query, organizationID, userID,
		models.OrganizationRoleMember, models.OrganizationRoleAdmin,
	).Scan(&change.Email, &change.OldRole, &change.NewRole)
	if err != nil {
		return nil, mapNoRows(
			fmt.Errorf("failed to promote organization member: %w", err), repositories.ErrOrganizationMemberNotFound)
	}
	return &change, nil
}
