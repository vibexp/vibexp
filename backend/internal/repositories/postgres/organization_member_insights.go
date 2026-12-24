package postgres

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/vibexp/vibexp/internal/database"
	"github.com/vibexp/vibexp/internal/models"
	"github.com/vibexp/vibexp/internal/repositories"
)

// What an organization's administrators see of a member (#1772). The insight
// queries are the instance-wide ones of admin_user_insights.go and
// admin_user_access.go, narrowed to the organization's teams. Private
// workspaces are left out everywhere: they are their owner's alone.

// organizationTeamJoinFilter narrows the teams of adminUserResourceCountsQueryFmt.
const organizationTeamJoinFilter = ` AND t.organization_id = $2 AND NOT t.is_personal`

// organizationTeamPredicateFmt narrows a branch with a team_id column to the
// organization whose placeholder number is %d.
const organizationTeamPredicateFmt = `
			AND team_id IN (SELECT id FROM teams WHERE organization_id = $%d AND NOT is_personal)`

const organizationMemberTeamsQuery = `
SELECT t.id, t.name, tm.role
FROM team_members tm
JOIN teams t ON t.id = tm.team_id
WHERE t.organization_id = $1 AND tm.user_id = $2 AND NOT t.is_personal
ORDER BY t.name, t.id`

// accountPendingSetupQuery is the pending_setup of the admin user listing for
// one account.
const accountPendingSetupQuery = `SELECT ` + colUserPendingSetup + `
	FROM users u
	LEFT JOIN (SELECT user_id, COUNT(*) AS n
		FROM user_identities WHERE user_id = $1 GROUP BY user_id) si ON si.user_id = u.id
	LEFT JOIN user_credentials cr ON cr.user_id = u.id
	WHERE u.id = $1`

// OrganizationMemberInsightsRepository implements
// repositories.OrganizationMemberInsightsRepository.
type OrganizationMemberInsightsRepository struct {
	db *database.DB
}

var _ repositories.OrganizationMemberInsightsRepository = (*OrganizationMemberInsightsRepository)(nil)

// NewOrganizationMemberInsightsRepository creates the repository.
func NewOrganizationMemberInsightsRepository(db *database.DB) *OrganizationMemberInsightsRepository {
	return &OrganizationMemberInsightsRepository{db: db}
}

// ListTeams implements repositories.OrganizationMemberInsightsRepository.
func (r *OrganizationMemberInsightsRepository) ListTeams(
	ctx context.Context, organizationID, userID string,
) ([]models.OrganizationMemberTeam, error) {
	return queryAdminRows(ctx, r.db, "organization member teams",
		func(rows *sql.Rows) (models.OrganizationMemberTeam, error) {
			var t models.OrganizationMemberTeam
			err := rows.Scan(&t.ID, &t.Name, &t.Role)
			return t, err
		}, organizationMemberTeamsQuery, organizationID, userID)
}

// IsPendingSetup implements repositories.OrganizationMemberInsightsRepository.
func (r *OrganizationMemberInsightsRepository) IsPendingSetup(ctx context.Context, userID string) (bool, error) {
	var pending bool
	err := r.db.QueryRowContext(ctx, accountPendingSetupQuery, userID).Scan(&pending)
	if errors.Is(err, sql.ErrNoRows) {
		return false, repositories.ErrUserNotFound
	}
	if err != nil {
		return false, fmt.Errorf("failed to read whether the account is pending setup: %w", err)
	}
	return pending, nil
}

// GetResourceCounts implements repositories.OrganizationMemberInsightsRepository.
func (r *OrganizationMemberInsightsRepository) GetResourceCounts(
	ctx context.Context, organizationID, userID string,
) ([]models.AdminUserResourceCountRow, error) {
	return queryAdminRows(ctx, r.db, "organization member resource counts", scanAdminUserResourceCount,
		fmt.Sprintf(adminUserResourceCountsQueryFmt, organizationTeamJoinFilter), userID, organizationID)
}

// GetCreationSeries implements repositories.OrganizationMemberInsightsRepository.
func (r *OrganizationMemberInsightsRepository) GetCreationSeries(
	ctx context.Context, organizationID, userID string, from, to time.Time, granularity string,
) ([]models.AdminGrowthCount, error) {
	query := fmt.Sprintf(adminUserCreationQueryFmt, adminTruncUnit(granularity),
		fmt.Sprintf(organizationTeamPredicateFmt, 6))
	return queryAdminRows(ctx, r.db, "organization member creation series", scanAdminGrowthCount,
		query, userID, from, to, from.UTC(), to.UTC(), organizationID)
}

// GetAccessBySourceSeries implements repositories.OrganizationMemberInsightsRepository.
func (r *OrganizationMemberInsightsRepository) GetAccessBySourceSeries(
	ctx context.Context, organizationID, userID string, from, to time.Time, granularity string,
) ([]models.AdminSourcePoint, error) {
	query := fmt.Sprintf(adminUserAccessBySourceQueryFmt, adminTruncUnit(granularity),
		fmt.Sprintf(organizationTeamPredicateFmt, 4))
	return queryAdminRows(ctx, r.db, "organization member access series", scanAdminSourcePoint,
		query, userID, from, to, organizationID)
}
