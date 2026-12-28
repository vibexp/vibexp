package postgres

import (
	"context"
	"fmt"

	"github.com/vibexp/vibexp/internal/database"
	"github.com/vibexp/vibexp/internal/models"
	"github.com/vibexp/vibexp/internal/repositories"
)

// OrganizationSettingsUsageRepository implements
// repositories.OrganizationSettingsUsageRepository for PostgreSQL (#1995).
//
// Tenancy is enforced by organization_id = $1 on every query. Shared teams are
// selected with NOT t.is_personal; personal workspaces are aggregated strictly
// as COUNT(DISTINCT ...) so their names, IDs, and owners never leave Postgres.
type OrganizationSettingsUsageRepository struct {
	db *database.DB
}

var _ repositories.OrganizationSettingsUsageRepository = (*OrganizationSettingsUsageRepository)(nil)

// NewOrganizationSettingsUsageRepository creates the repository.
func NewOrganizationSettingsUsageRepository(db *database.DB) repositories.OrganizationSettingsUsageRepository {
	return &OrganizationSettingsUsageRepository{db: db}
}

const (
	orgSettingsPresenceSQL = `
		SELECT
			EXISTS (SELECT 1 FROM model_providers WHERE organization_id = $1),
			EXISTS (SELECT 1 FROM model_providers WHERE organization_id = $1 AND is_default),
			EXISTS (SELECT 1 FROM organization_search_settings WHERE organization_id = $1),
			EXISTS (SELECT 1 FROM organization_ai_summary_settings WHERE organization_id = $1),
			EXISTS (SELECT 1 FROM organization_email_providers WHERE organization_id = $1),
			EXISTS (SELECT 1 FROM github_app_configs WHERE organization_id = $1),
			(EXISTS (SELECT 1 FROM organization_freshness_settings WHERE organization_id = $1)
				OR EXISTS (SELECT 1 FROM organization_freshness_rules WHERE organization_id = $1)),
			EXISTS (SELECT 1 FROM team_statuses WHERE organization_id = $1),
			EXISTS (SELECT 1 FROM types WHERE organization_id = $1 AND NOT is_system)`

	orgSettingsPrivateCountsSQL = `
		SELECT
			(SELECT COUNT(DISTINCT mp.team_id)
			   FROM model_providers mp
			   JOIN teams t ON t.id = mp.team_id
			  WHERE t.organization_id = $1 AND t.is_personal),
			(SELECT COUNT(DISTINCT ss.team_id)
			   FROM team_search_settings ss
			   JOIN teams t ON t.id = ss.team_id
			  WHERE t.organization_id = $1 AND t.is_personal),
			(SELECT COUNT(DISTINCT ai.team_id)
			   FROM team_ai_summary_settings ai
			   JOIN teams t ON t.id = ai.team_id
			  WHERE t.organization_id = $1 AND t.is_personal),
			(SELECT COUNT(DISTINCT ep.team_id)
			   FROM team_email_providers ep
			   JOIN teams t ON t.id = ep.team_id
			  WHERE t.organization_id = $1 AND t.is_personal),
			(SELECT COUNT(DISTINCT t.id)
			   FROM teams t
			  WHERE t.organization_id = $1 AND t.is_personal
			    AND (EXISTS (SELECT 1 FROM github_app_configs g WHERE g.team_id = t.id)
			      OR EXISTS (SELECT 1 FROM github_installations gi WHERE gi.team_id = t.id))),
			(SELECT COUNT(DISTINCT t.id)
			   FROM teams t
			  WHERE t.organization_id = $1 AND t.is_personal
			    AND (EXISTS (SELECT 1 FROM team_freshness_settings fs WHERE fs.team_id = t.id)
			      OR EXISTS (SELECT 1 FROM freshness_rules fr WHERE fr.team_id = t.id))),
			(SELECT COUNT(DISTINCT ts.team_id)
			   FROM team_statuses ts
			   JOIN teams t ON t.id = ts.team_id
			  WHERE t.organization_id = $1 AND t.is_personal),
			(SELECT COUNT(DISTINCT ty.team_id)
			   FROM types ty
			   JOIN teams t ON t.id = ty.team_id
			  WHERE t.organization_id = $1 AND t.is_personal AND NOT ty.is_system)`

	sharedModelProviderTeamsSQL = `
		SELECT t.id, t.name, COUNT(mp.id)::int
		  FROM teams t
		  JOIN model_providers mp ON mp.team_id = t.id
		 WHERE t.organization_id = $1 AND NOT t.is_personal
		 GROUP BY t.id, t.name
		 ORDER BY t.name ASC, t.id ASC`

	sharedSearchTeamsSQL = `
		SELECT t.id, t.name, 1::int
		  FROM teams t
		  JOIN team_search_settings ss ON ss.team_id = t.id
		 WHERE t.organization_id = $1 AND NOT t.is_personal
		 ORDER BY t.name ASC, t.id ASC`

	sharedAISummaryTeamsSQL = `
		SELECT t.id, t.name, 1::int
		  FROM teams t
		  JOIN team_ai_summary_settings ai ON ai.team_id = t.id
		 WHERE t.organization_id = $1 AND NOT t.is_personal
		 ORDER BY t.name ASC, t.id ASC`

	sharedEmailTeamsSQL = `
		SELECT t.id, t.name, 1::int
		  FROM teams t
		  JOIN team_email_providers ep ON ep.team_id = t.id
		 WHERE t.organization_id = $1 AND NOT t.is_personal
		 ORDER BY t.name ASC, t.id ASC`

	sharedGitHubTeamsSQL = `
		SELECT t.id, t.name, 1::int
		  FROM teams t
		 WHERE t.organization_id = $1 AND NOT t.is_personal
		   AND (EXISTS (SELECT 1 FROM github_app_configs g WHERE g.team_id = t.id)
		     OR EXISTS (SELECT 1 FROM github_installations gi WHERE gi.team_id = t.id))
		 ORDER BY t.name ASC, t.id ASC`

	sharedFreshnessTeamsSQL = `
		SELECT t.id, t.name,
		       (fs.team_id IS NOT NULL) AS has_settings,
		       COALESCE(rc.rule_count, 0)::int AS rule_count
		  FROM teams t
		  LEFT JOIN team_freshness_settings fs ON fs.team_id = t.id
		  LEFT JOIN (
		      SELECT fr.team_id, COUNT(*)::int AS rule_count
		        FROM freshness_rules fr
		        JOIN teams ft ON ft.id = fr.team_id
		       WHERE ft.organization_id = $1 AND NOT ft.is_personal
		       GROUP BY fr.team_id
		  ) rc ON rc.team_id = t.id
		 WHERE t.organization_id = $1 AND NOT t.is_personal
		   AND (fs.team_id IS NOT NULL OR COALESCE(rc.rule_count, 0) > 0)
		 ORDER BY t.name ASC, t.id ASC`

	sharedLegacyStatusesSQL = `
		SELECT t.id, t.name, ts.id, ts.resource_type, ts.slug, ts.name,
		       CASE ts.resource_type
		         WHEN 'prompt' THEN (
		           SELECT COUNT(*)::int FROM prompts p WHERE p.team_id = ts.team_id AND p.status = ts.slug)
		         WHEN 'artifact' THEN (
		           SELECT COUNT(*)::int FROM artifacts a WHERE a.team_id = ts.team_id AND a.status = ts.slug)
		         WHEN 'blueprint' THEN (
		           SELECT COUNT(*)::int FROM blueprints b WHERE b.team_id = ts.team_id AND b.status = ts.slug)
		         WHEN 'memory' THEN (
		           SELECT COUNT(*)::int FROM memories m WHERE m.team_id = ts.team_id AND m.status = ts.slug)
		         ELSE 0
		       END AS resource_count
		  FROM team_statuses ts
		  JOIN teams t ON t.id = ts.team_id
		 WHERE t.organization_id = $1 AND NOT t.is_personal
		 ORDER BY t.name ASC, t.id ASC, ts.resource_type ASC, ts.name ASC, ts.slug ASC`

	sharedLegacyTypesSQL = `
		SELECT t.id, t.name, ty.id, ty.resource_type, ty.slug, ty.name,
		       CASE ty.resource_type
		         WHEN 'artifacts' THEN (
		           SELECT COUNT(*)::int FROM artifacts a WHERE a.team_id = ty.team_id AND a.type = ty.slug)
		         ELSE 0
		       END AS resource_count
		  FROM types ty
		  JOIN teams t ON t.id = ty.team_id
		 WHERE t.organization_id = $1 AND NOT t.is_personal AND NOT ty.is_system
		 ORDER BY t.name ASC, t.id ASC, ty.resource_type ASC, ty.name ASC, ty.slug ASC`
)

// GetSnapshot implements repositories.OrganizationSettingsUsageRepository.
func (r *OrganizationSettingsUsageRepository) GetSnapshot(
	ctx context.Context, organizationID string,
) (*models.OrganizationSettingsUsageSnapshot, error) {
	snap := &models.OrganizationSettingsUsageSnapshot{}
	if err := r.loadPresenceAndPrivateCounts(ctx, organizationID, snap); err != nil {
		return nil, err
	}

	var err error
	snap.ModelProviderTeams, err = r.querySimpleTeams(ctx, sharedModelProviderTeamsSQL, organizationID, "model providers")
	if err != nil {
		return nil, err
	}
	snap.SearchTeams, err = r.querySimpleTeams(ctx, sharedSearchTeamsSQL, organizationID, "search settings")
	if err != nil {
		return nil, err
	}
	snap.AISummaryTeams, err = r.querySimpleTeams(ctx, sharedAISummaryTeamsSQL, organizationID, "AI summary settings")
	if err != nil {
		return nil, err
	}
	snap.EmailTeams, err = r.querySimpleTeams(ctx, sharedEmailTeamsSQL, organizationID, "email providers")
	if err != nil {
		return nil, err
	}
	snap.GitHubTeams, err = r.querySimpleTeams(ctx, sharedGitHubTeamsSQL, organizationID, "GitHub settings")
	if err != nil {
		return nil, err
	}
	snap.FreshnessTeams, err = r.queryFreshnessTeams(ctx, organizationID)
	if err != nil {
		return nil, err
	}
	snap.StatusTeams, err = r.queryLegacyDefinitionTeams(ctx, sharedLegacyStatusesSQL, organizationID, "statuses")
	if err != nil {
		return nil, err
	}
	snap.ArtifactTypeTeams, err = r.queryLegacyDefinitionTeams(ctx, sharedLegacyTypesSQL, organizationID, "artifact types")
	if err != nil {
		return nil, err
	}

	return snap, nil
}

func (r *OrganizationSettingsUsageRepository) loadPresenceAndPrivateCounts(
	ctx context.Context, organizationID string, snap *models.OrganizationSettingsUsageSnapshot,
) error {
	if err := r.db.QueryRowContext(ctx, orgSettingsPresenceSQL, organizationID).Scan(
		&snap.OrgHasModelProviders,
		&snap.OrgHasDefaultModelProv,
		&snap.OrgHasSearch,
		&snap.OrgHasAISummary,
		&snap.OrgHasEmail,
		&snap.OrgHasGitHub,
		&snap.OrgHasFreshness,
		&snap.OrgHasStatuses,
		&snap.OrgHasArtifactTypes,
	); err != nil {
		return fmt.Errorf("failed to check organization settings presence: %w", err)
	}

	if err := r.db.QueryRowContext(ctx, orgSettingsPrivateCountsSQL, organizationID).Scan(
		&snap.PrivateModelProviders,
		&snap.PrivateSearch,
		&snap.PrivateAISummary,
		&snap.PrivateEmail,
		&snap.PrivateGitHub,
		&snap.PrivateFreshness,
		&snap.PrivateStatuses,
		&snap.PrivateArtifactTypes,
	); err != nil {
		return fmt.Errorf("failed to count private workspace settings: %w", err)
	}
	return nil
}

func (r *OrganizationSettingsUsageRepository) querySimpleTeams(
	ctx context.Context, query, organizationID, label string,
) (teams []models.OrganizationSettingTeamUsage, err error) {
	rows, err := r.db.QueryContext(ctx, query, organizationID)
	if err != nil {
		return nil, fmt.Errorf("failed to list shared teams with %s: %w", label, err)
	}
	defer func() {
		if closeErr := rows.Close(); closeErr != nil && err == nil {
			err = fmt.Errorf("failed to close %s rows: %w", label, closeErr)
		}
	}()

	teams = make([]models.OrganizationSettingTeamUsage, 0)
	for rows.Next() {
		var item models.OrganizationSettingTeamUsage
		if err := rows.Scan(&item.TeamID, &item.TeamName, &item.ItemCount); err != nil {
			return nil, fmt.Errorf("failed to scan shared team %s usage: %w", label, err)
		}
		teams = append(teams, item)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("failed to iterate shared team %s usage: %w", label, err)
	}
	return teams, nil
}

func (r *OrganizationSettingsUsageRepository) queryFreshnessTeams(
	ctx context.Context, organizationID string,
) (teams []models.OrganizationSettingTeamUsage, err error) {
	rows, err := r.db.QueryContext(ctx, sharedFreshnessTeamsSQL, organizationID)
	if err != nil {
		return nil, fmt.Errorf("failed to list shared teams with freshness settings: %w", err)
	}
	defer func() {
		if closeErr := rows.Close(); closeErr != nil && err == nil {
			err = fmt.Errorf("failed to close freshness rows: %w", closeErr)
		}
	}()

	teams = make([]models.OrganizationSettingTeamUsage, 0)
	for rows.Next() {
		var (
			item        models.OrganizationSettingTeamUsage
			hasSettings bool
		)
		if err := rows.Scan(&item.TeamID, &item.TeamName, &hasSettings, &item.ItemCount); err != nil {
			return nil, fmt.Errorf("failed to scan shared team freshness usage: %w", err)
		}
		item.HasSettings = &hasSettings
		teams = append(teams, item)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("failed to iterate shared team freshness usage: %w", err)
	}
	return teams, nil
}

func (r *OrganizationSettingsUsageRepository) queryLegacyDefinitionTeams(
	ctx context.Context, query, organizationID, label string,
) (teams []models.OrganizationLegacyDefinitionTeamUsage, err error) {
	rows, err := r.db.QueryContext(ctx, query, organizationID)
	if err != nil {
		return nil, fmt.Errorf("failed to list shared teams with legacy %s: %w", label, err)
	}
	defer func() {
		if closeErr := rows.Close(); closeErr != nil && err == nil {
			err = fmt.Errorf("failed to close legacy %s rows: %w", label, closeErr)
		}
	}()

	teams = make([]models.OrganizationLegacyDefinitionTeamUsage, 0)
	indexByTeam := make(map[string]int)
	for rows.Next() {
		var (
			teamID, teamName string
			def              models.OrganizationLegacyDefinitionItem
		)
		if err := rows.Scan(
			&teamID, &teamName, &def.ID, &def.ResourceType, &def.Slug, &def.Name, &def.ResourceCount,
		); err != nil {
			return nil, fmt.Errorf("failed to scan legacy %s usage: %w", label, err)
		}
		idx, ok := indexByTeam[teamID]
		if !ok {
			idx = len(teams)
			indexByTeam[teamID] = idx
			teams = append(teams, models.OrganizationLegacyDefinitionTeamUsage{
				TeamID:      teamID,
				TeamName:    teamName,
				Definitions: make(models.JSONArray[models.OrganizationLegacyDefinitionItem], 0),
			})
		}
		teams[idx].Definitions = append(teams[idx].Definitions, def)
		teams[idx].DefinitionCount++
		teams[idx].ResourceCount += def.ResourceCount
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("failed to iterate legacy %s usage: %w", label, err)
	}
	return teams, nil
}
