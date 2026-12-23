package postgres

import (
	"context"
	"fmt"

	"github.com/vibexp/vibexp/internal/models"
	"github.com/vibexp/vibexp/internal/repositories"
)

// ListByOrganization implements repositories.TeamRepository.
func (r *TeamRepository) ListByOrganization(
	ctx context.Context, organizationID string, filter repositories.OrganizationTeamFilter,
) ([]models.OrganizationTeam, int, error) {
	// An empty search is the pattern %%, which matches every team.
	const where = ` WHERE t.organization_id = $1 AND NOT t.is_personal AND t.name ILIKE $2 ESCAPE '\'`
	term := "%" + escapeLikePattern(filter.Search) + "%"

	var total int
	err := r.db.QueryRowContext(ctx, `SELECT count(*) FROM teams t`+where, organizationID, term).Scan(&total)
	if err != nil {
		return nil, 0, fmt.Errorf("failed to count organization teams: %w", err)
	}

	rows, err := r.db.QueryContext(ctx, `
		SELECT t.id, t.name, t.slug, t.description, t.created_at, u.id, u.name, u.email,
			(SELECT count(*) FROM team_members tm WHERE tm.team_id = t.id)
		FROM teams t
		JOIN users u ON u.id = t.owner_id`+where+`
		ORDER BY lower(t.name), t.id LIMIT $3 OFFSET $4`, organizationID, term, filter.Limit, filter.Offset)
	if err != nil {
		return nil, 0, fmt.Errorf("failed to list organization teams: %w", err)
	}
	defer rows.Close() //nolint:errcheck

	teams := []models.OrganizationTeam{}
	for rows.Next() {
		var team models.OrganizationTeam
		if err := rows.Scan(&team.ID, &team.Name, &team.Slug, &team.Description, &team.CreatedAt,
			&team.OwnerID, &team.OwnerName, &team.OwnerEmail, &team.MemberCount); err != nil {
			return nil, 0, fmt.Errorf("failed to scan organization team: %w", err)
		}
		teams = append(teams, team)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, fmt.Errorf("error iterating organization teams: %w", err)
	}
	return teams, total, nil
}
