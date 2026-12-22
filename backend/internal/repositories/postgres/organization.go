package postgres

import (
	"context"
	"fmt"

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
	query := `SELECT ` + organizationColumns + `, om.role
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
		if err := rows.Scan(append(organizationFields(&org.Organization), &org.Role)...); err != nil {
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
	query := `SELECT ` + organizationMemberColumns + `
		FROM organization_members
		WHERE organization_id = $1 AND user_id = $2 AND removed_at IS NULL`

	var member models.OrganizationMember
	err := r.db.QueryRowContext(ctx, query, organizationID, userID).Scan(organizationMemberFields(&member)...)
	if err != nil {
		return nil, mapNoRows(
			fmt.Errorf("failed to get organization member: %w", err), repositories.ErrOrganizationMemberNotFound)
	}
	return &member, nil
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
