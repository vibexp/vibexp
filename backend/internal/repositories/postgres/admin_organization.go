package postgres

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"

	"github.com/lib/pq"

	"github.com/vibexp/vibexp/internal/database"
	"github.com/vibexp/vibexp/internal/models"
	"github.com/vibexp/vibexp/internal/repositories"
)

// organizationSlugUnique is the constraint that keeps organization slugs unique
// across the instance.
const organizationSlugUnique = "organizations_slug_unique"

// adminOrganizationUsage counts what is in the teams of organization o. An
// index on team_id serves each subquery. Resources are the types the admin team
// listing totals (colTeamTotalResourceCount).
const adminOrganizationUsage = `
	(SELECT COUNT(*) FROM teams t WHERE t.organization_id = o.id AND NOT t.is_personal),
	(SELECT COUNT(*) FROM projects x JOIN teams t ON t.id = x.team_id WHERE t.organization_id = o.id),
	(SELECT COUNT(*) FROM prompts x JOIN teams t ON t.id = x.team_id WHERE t.organization_id = o.id)
	+ (SELECT COUNT(*) FROM memories x JOIN teams t ON t.id = x.team_id WHERE t.organization_id = o.id)
	+ (SELECT COUNT(*) FROM artifacts x JOIN teams t ON t.id = x.team_id WHERE t.organization_id = o.id)
	+ (SELECT COUNT(*) FROM blueprints x JOIN teams t ON t.id = x.team_id WHERE t.organization_id = o.id)
	+ (SELECT COUNT(*) FROM agents x JOIN teams t ON t.id = x.team_id WHERE t.organization_id = o.id)
	+ (SELECT COUNT(*) FROM feeds x JOIN teams t ON t.id = x.team_id WHERE t.organization_id = o.id)
	+ (SELECT COUNT(*) FROM feed_items x JOIN teams t ON t.id = x.team_id WHERE t.organization_id = o.id)
	+ (SELECT COUNT(*) FROM comments x JOIN teams t ON t.id = x.team_id WHERE t.organization_id = o.id)
	+ (SELECT COUNT(*) FROM attachments x JOIN teams t ON t.id = x.team_id WHERE t.organization_id = o.id),
	(SELECT COALESCE(SUM(x.size_bytes), 0)::bigint
		FROM attachments x JOIN teams t ON t.id = x.team_id WHERE t.organization_id = o.id)`

const (
	listAdminOrganizationsQuery = `SELECT ` + organizationColumns + `, o.purge_after, ` + adminOrganizationUsage + `
		FROM organizations o
		ORDER BY o.is_default DESC, o.name, o.id
		LIMIT $1 OFFSET $2`
	getAdminOrganizationQuery = `SELECT ` + organizationColumns + `, o.purge_after, ` + adminOrganizationUsage + `
		FROM organizations o
		WHERE o.id = $1`
	// The role is returned, not filtered on: repository SQL holds no role
	// predicate (TestNoRolePredicatesInRepositorySQL).
	adminOrganizationMembersQuery = `
		SELECT om.organization_id, om.role, u.id, u.email, u.name
		FROM organization_members om
		JOIN users u ON u.id = om.user_id
		WHERE om.organization_id = ANY($1) AND om.removed_at IS NULL
		ORDER BY om.created_at, om.user_id`
	adminOrganizationInvitationsQuery = `
		SELECT organization_id, role, invitee_email, expires_at
		FROM organization_invitations
		WHERE organization_id = ANY($1) AND status = $2
		ORDER BY created_at, id`
)

// AdminOrganizationRepository implements repositories.AdminOrganizationRepository
// for PostgreSQL.
type AdminOrganizationRepository struct {
	db *database.DB
}

// NewAdminOrganizationRepository creates a new AdminOrganizationRepository.
func NewAdminOrganizationRepository(db *database.DB) repositories.AdminOrganizationRepository {
	return &AdminOrganizationRepository{db: db}
}

// Create implements repositories.AdminOrganizationRepository.
func (r *AdminOrganizationRepository) Create(
	ctx context.Context, org *models.Organization, owner *models.OrganizationInvitation,
) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("failed to begin creating an organization: %w", err)
	}
	defer func() {
		if rollbackErr := tx.Rollback(); rollbackErr != nil && !errors.Is(rollbackErr, sql.ErrTxDone) {
			slog.Error("Failed to roll back creating an organization", "error", rollbackErr)
		}
	}()

	// The column defaults make it active, not the default organization, and
	// without team overrides.
	err = tx.QueryRowContext(ctx, `
		INSERT INTO organizations AS o (name, slug, created_by) VALUES ($1, $2, $3)
		RETURNING o.id, o.name, o.slug, o.status, o.is_default, o.allow_team_overrides,
			o.created_by, o.created_at, o.updated_at`,
		org.Name, org.Slug, org.CreatedBy).Scan(organizationFields(org)...)
	if pqErr := uniqueViolation(err); pqErr != nil && pqErr.Constraint == organizationSlugUnique {
		return repositories.ErrOrganizationSlugTaken
	}
	if err != nil {
		return fmt.Errorf("failed to create organization: %w", err)
	}
	if err = insertOrganizationInvitation(ctx, tx, org.ID, owner); err != nil {
		return err
	}
	if err = tx.Commit(); err != nil {
		return fmt.Errorf("failed to commit an organization: %w", err)
	}
	return nil
}

func adminOrganizationFields(o *models.AdminOrganization) []any {
	return append(organizationFields(&o.Organization), &o.PurgeAfter,
		&o.Usage.Teams, &o.Usage.Projects, &o.Usage.Resources, &o.Usage.AttachmentBytes)
}

// List implements repositories.AdminOrganizationRepository.
func (r *AdminOrganizationRepository) List(
	ctx context.Context, limit, offset int,
) ([]models.AdminOrganization, int, error) {
	var total int
	if err := r.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM organizations`).Scan(&total); err != nil {
		return nil, 0, fmt.Errorf("failed to count organizations: %w", err)
	}
	organizations, err := queryAdminRows(ctx, r.db, "organizations",
		func(rows *sql.Rows) (models.AdminOrganization, error) {
			var org models.AdminOrganization
			err := rows.Scan(adminOrganizationFields(&org)...)
			return org, err
		}, listAdminOrganizationsQuery, limit, offset)
	if err != nil {
		return nil, 0, err
	}
	if err := r.addPeople(ctx, organizations); err != nil {
		return nil, 0, err
	}
	return organizations, total, nil
}

// Get implements repositories.AdminOrganizationRepository.
func (r *AdminOrganizationRepository) Get(
	ctx context.Context, organizationID string,
) (*models.AdminOrganization, error) {
	found := make([]models.AdminOrganization, 1)
	err := r.db.QueryRowContext(ctx, getAdminOrganizationQuery, organizationID).
		Scan(adminOrganizationFields(&found[0])...)
	if err != nil {
		return nil, mapNoRows(fmt.Errorf("failed to get organization: %w", err), repositories.ErrOrganizationNotFound)
	}
	if err := r.addPeople(ctx, found); err != nil {
		return nil, err
	}
	return &found[0], nil
}

// addPeople fills in the member counts, the owners and the invited owners.
func (r *AdminOrganizationRepository) addPeople(
	ctx context.Context, organizations []models.AdminOrganization,
) error {
	ids := make([]string, 0, len(organizations))
	byID := make(map[string]*models.AdminOrganization, len(organizations))
	for i := range organizations {
		ids = append(ids, organizations[i].ID)
		byID[organizations[i].ID] = &organizations[i]
	}
	if err := r.addMembers(ctx, ids, byID); err != nil {
		return err
	}
	return r.addPendingOwners(ctx, ids, byID)
}

func (r *AdminOrganizationRepository) addPendingOwners(
	ctx context.Context, ids []string, byID map[string]*models.AdminOrganization,
) error {
	rows, err := r.db.QueryContext(ctx, adminOrganizationInvitationsQuery,
		pq.Array(ids), models.InvitationStatusPending)
	if err != nil {
		return fmt.Errorf("failed to query organization invitations: %w", err)
	}
	defer closeAdminRows(rows, "organization invitations")

	for rows.Next() {
		var organizationID string
		var role models.OrganizationRole
		var pending models.AdminOrganizationPendingOwner
		if err := rows.Scan(&organizationID, &role, &pending.Email, &pending.ExpiresAt); err != nil {
			return fmt.Errorf("failed to scan organization invitation: %w", err)
		}
		if role == models.OrganizationRoleOwner {
			org := byID[organizationID]
			org.PendingOwnerInvitations = append(org.PendingOwnerInvitations, pending)
		}
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("error iterating organization invitations: %w", err)
	}
	return nil
}

func (r *AdminOrganizationRepository) addMembers(
	ctx context.Context, ids []string, byID map[string]*models.AdminOrganization,
) error {
	rows, err := r.db.QueryContext(ctx, adminOrganizationMembersQuery, pq.Array(ids))
	if err != nil {
		return fmt.Errorf("failed to query organization members: %w", err)
	}
	defer closeAdminRows(rows, "organization members")

	for rows.Next() {
		var organizationID string
		var role models.OrganizationRole
		var member models.AdminOrganizationOwner
		if err := rows.Scan(&organizationID, &role, &member.UserID, &member.Email, &member.Name); err != nil {
			return fmt.Errorf("failed to scan organization member: %w", err)
		}
		org := byID[organizationID]
		org.Usage.Members++
		if role == models.OrganizationRoleOwner {
			org.Owners = append(org.Owners, member)
		}
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("error iterating organization members: %w", err)
	}
	return nil
}

// Update implements repositories.AdminOrganizationRepository.
func (r *AdminOrganizationRepository) Update(
	ctx context.Context, organizationID string, name, slug *string,
) (models.OrganizationIdentity, error) {
	var old models.OrganizationIdentity
	err := r.db.QueryRowContext(ctx, `
		WITH before AS (SELECT id, name, slug FROM organizations WHERE id = $1 FOR NO KEY UPDATE)
		UPDATE organizations o
		SET (name, slug, updated_at) = (COALESCE($2, before.name), COALESCE($3, before.slug), now())
		FROM before WHERE o.id = before.id
		RETURNING before.name, before.slug`, organizationID, name, slug).Scan(&old.Name, &old.Slug)
	if pqErr := uniqueViolation(err); pqErr != nil && pqErr.Constraint == organizationSlugUnique {
		return old, repositories.ErrOrganizationSlugTaken
	}
	if err != nil {
		return old, mapNoRows(fmt.Errorf("failed to update organization: %w", err), repositories.ErrOrganizationNotFound)
	}
	return old, nil
}
