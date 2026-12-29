package postgres

import (
	"context"
	"database/sql"
	"fmt"
	"slices"

	"github.com/vibexp/vibexp/internal/models"
	"github.com/vibexp/vibexp/internal/repositories"
)

// Plain string literals for all promotion SQL statements (no + concatenation
// so static analysis never flags dynamic SQL under go:S2077).
const (
	orgStatusExistsForSlugSQL = `
		SELECT EXISTS (
			SELECT 1 FROM team_statuses
			 WHERE organization_id = $1 AND resource_type = $2 AND slug = $3
		)`

	orgStatusCountForResourceTypeSQL = `
		SELECT COUNT(*)::int
		  FROM team_statuses
		 WHERE organization_id = $1 AND resource_type = $2`

	orgStatusPromoteCandidatesSQL = `
		SELECT t.id, t.name, ts.id, ts.name,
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
		   AND ts.resource_type = $2 AND ts.slug = $3
		 ORDER BY t.name ASC, t.id ASC`

	orgStatusDeleteSharedTeamRowsSQL = `
		DELETE FROM team_statuses ts
		 USING teams t
		 WHERE ts.team_id = t.id
		   AND t.organization_id = $1
		   AND NOT t.is_personal
		   AND ts.resource_type = $2
		   AND ts.slug = $3`

	orgTypeExistsForSlugSQL = `
		SELECT EXISTS (
			SELECT 1 FROM types
			 WHERE organization_id = $1 AND resource_type = $2 AND slug = $3 AND NOT is_system
		)`

	orgTypePromoteCandidatesSQL = `
		SELECT t.id, t.name, ty.id, ty.name,
		       CASE ty.resource_type
		         WHEN 'artifacts' THEN (
		           SELECT COUNT(*)::int FROM artifacts a WHERE a.team_id = ty.team_id AND a.type = ty.slug)
		         ELSE 0
		       END AS resource_count
		  FROM types ty
		  JOIN teams t ON t.id = ty.team_id
		 WHERE t.organization_id = $1 AND NOT t.is_personal AND NOT ty.is_system
		   AND ty.resource_type = $2 AND ty.slug = $3
		 ORDER BY t.name ASC, t.id ASC`

	orgTypeDeleteSharedTeamRowsSQL = `
		DELETE FROM types ty
		 USING teams t
		 WHERE ty.team_id = t.id
		   AND t.organization_id = $1
		   AND NOT t.is_personal
		   AND NOT ty.is_system
		   AND ty.resource_type = $2
		   AND ty.slug = $3`
)

func scanPromoteAffectedTeam(rows *sql.Rows) (models.PromoteDefinitionAffectedTeam, error) {
	var item models.PromoteDefinitionAffectedTeam
	err := rows.Scan(&item.TeamID, &item.TeamName, &item.DefinitionID, &item.CurrentName, &item.ResourceCount)
	return item, err
}

func buildPromotePreview(
	resourceType, slug string, teams []models.PromoteDefinitionAffectedTeam,
) *models.PromoteOrganizationDefinitionPreview {
	distinct := make(models.JSONArray[string], 0, len(teams))
	total := 0
	for i := range teams {
		total += teams[i].ResourceCount
		if !slices.Contains(distinct, teams[i].CurrentName) {
			distinct = append(distinct, teams[i].CurrentName)
		}
	}
	suggested := ""
	if len(distinct) > 0 {
		suggested = distinct[0]
	}
	return &models.PromoteOrganizationDefinitionPreview{
		ResourceType:       resourceType,
		Slug:               slug,
		SuggestedName:      suggested,
		HasNameConflict:    len(distinct) > 1,
		DistinctNames:      distinct,
		TotalResourceCount: total,
		AffectedTeams:      models.JSONArray[models.PromoteDefinitionAffectedTeam](teams),
	}
}

func resolvePromotionDisplayName(
	requested string, preview *models.PromoteOrganizationDefinitionPreview,
) (string, error) {
	if requested != "" {
		return requested, nil
	}
	if preview.HasNameConflict {
		return "", repositories.ErrDefinitionPromotionNameRequired
	}
	return preview.SuggestedName, nil
}

func promotedTeamLists(teams []models.PromoteDefinitionAffectedTeam) (ids, names []string) {
	ids = make([]string, 0, len(teams))
	names = make([]string, 0, len(teams))
	for i := range teams {
		ids = append(ids, teams[i].TeamID)
		names = append(names, teams[i].TeamName)
	}
	return ids, names
}

type promotionPlan struct {
	teams        []models.PromoteDefinitionAffectedTeam
	preview      *models.PromoteOrganizationDefinitionPreview
	resolvedName string
}

// promotionLookup names what loadPromotionPlan reads: the candidate query and
// its label, the definition it promotes, the display name the caller asked
// for, and the not-found error of that definition's kind.
type promotionLookup struct {
	query         string
	what          string
	orgID         string
	resourceType  string
	slug          string
	requestedName string
	notFound      error
}

func loadPromotionPlan(ctx context.Context, tx *sql.Tx, l promotionLookup) (*promotionPlan, error) {
	teams, err := queryRows(ctx, tx, l.what, scanPromoteAffectedTeam, l.query, l.orgID, l.resourceType, l.slug)
	if err != nil {
		return nil, err
	}
	if len(teams) == 0 {
		return nil, l.notFound
	}
	preview := buildPromotePreview(l.resourceType, l.slug, teams)
	resolvedName, err := resolvePromotionDisplayName(l.requestedName, preview)
	if err != nil {
		return nil, err
	}
	return &promotionPlan{teams: teams, preview: preview, resolvedName: resolvedName}, nil
}

func ensureStatusReadyForPromote(
	ctx context.Context, tx *sql.Tx, orgID, resourceType, slug string, maxCustomStatuses int,
) error {
	var exists bool
	if err := tx.QueryRowContext(
		ctx, orgStatusExistsForSlugSQL, orgID, resourceType, slug,
	).Scan(&exists); err != nil {
		return fmt.Errorf("failed to check organization status existence: %w", err)
	}
	if exists {
		return repositories.ErrTeamStatusExists
	}
	var count int
	if err := tx.QueryRowContext(
		ctx, orgStatusCountForResourceTypeSQL, orgID, resourceType,
	).Scan(&count); err != nil {
		return fmt.Errorf("failed to count organization statuses: %w", err)
	}
	if maxCustomStatuses > 0 && count >= maxCustomStatuses {
		return repositories.ErrTeamStatusLimitReached
	}
	return nil
}

// PreviewPromote implements repositories.OrganizationStatusRepository (#2000).
func (r *OrganizationStatusRepository) PreviewPromote(
	ctx context.Context, organizationID, resourceType, slug string,
) (*models.PromoteOrganizationDefinitionPreview, error) {
	var exists bool
	if err := r.db.QueryRowContext(
		ctx, orgStatusExistsForSlugSQL, organizationID, resourceType, slug,
	).Scan(&exists); err != nil {
		return nil, fmt.Errorf("failed to check organization status existence: %w", err)
	}
	if exists {
		return nil, repositories.ErrTeamStatusExists
	}
	teams, err := queryAdminRows(ctx, r.db, "promotable team statuses", scanPromoteAffectedTeam,
		orgStatusPromoteCandidatesSQL, organizationID, resourceType, slug)
	if err != nil {
		return nil, err
	}
	if len(teams) == 0 {
		return nil, repositories.ErrTeamStatusNotFound
	}
	return buildPromotePreview(resourceType, slug, teams), nil
}

// Promote implements repositories.OrganizationStatusRepository (#2000).
func (r *OrganizationStatusRepository) Promote(
	ctx context.Context, status *models.TeamStatus, maxCustomStatuses int,
) (*models.OrganizationStatusPromotionResult, error) {
	var result *models.OrganizationStatusPromotionResult
	created := *status
	err := runInTx(ctx, r.db, "organization status promote", func(tx *sql.Tx) error {
		if err := lockOrganizationDefinitions(ctx, tx, created.OrganizationID); err != nil {
			return err
		}
		if err := ensureStatusReadyForPromote(
			ctx, tx, created.OrganizationID, created.ResourceType, created.Slug, maxCustomStatuses,
		); err != nil {
			return err
		}
		plan, err := loadPromotionPlan(ctx, tx, promotionLookup{
			query: orgStatusPromoteCandidatesSQL, what: "promotable team statuses",
			orgID: created.OrganizationID, resourceType: created.ResourceType, slug: created.Slug,
			requestedName: created.Name, notFound: repositories.ErrTeamStatusNotFound,
		})
		if err != nil {
			return err
		}
		created.Name = plan.resolvedName

		if _, err = tx.ExecContext(
			ctx, orgStatusDeleteSharedTeamRowsSQL, created.OrganizationID, created.ResourceType, created.Slug,
		); err != nil {
			return fmt.Errorf("failed to remove promoted team statuses: %w", err)
		}
		if err = insertPromotedOrganizationStatus(ctx, tx, &created); err != nil {
			return err
		}
		ids, names := promotedTeamLists(plan.teams)
		result = &models.OrganizationStatusPromotionResult{
			Status:                &created,
			PromotedTeamsCount:    len(plan.teams),
			PromotedTeamIDs:       ids,
			PromotedTeamNames:     names,
			AffectedResourceCount: plan.preview.TotalResourceCount,
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	*status = created
	return result, nil
}

func insertPromotedOrganizationStatus(ctx context.Context, tx *sql.Tx, created *models.TeamStatus) error {
	err := tx.QueryRowContext(ctx, orgStatusInsertSQL,
		created.OrganizationID, created.ResourceType, created.Slug, created.Name, created.CreatedBy,
	).Scan(&created.ID, &created.CreatedAt, &created.UpdatedAt)
	if uniqueViolation(err) != nil {
		return repositories.ErrTeamStatusExists
	}
	if err != nil {
		return fmt.Errorf("failed to insert promoted organization status: %w", err)
	}
	return nil
}

// PreviewPromote implements repositories.OrganizationTypeRepository (#2000).
func (r *OrganizationTypeRepository) PreviewPromote(
	ctx context.Context, organizationID, resourceType, slug string,
) (*models.PromoteOrganizationDefinitionPreview, error) {
	if err := ensureTypeSlugAvailableForPromote(ctx, r.db, organizationID, resourceType, slug); err != nil {
		return nil, err
	}
	teams, err := queryAdminRows(ctx, r.db, "promotable team types", scanPromoteAffectedTeam,
		orgTypePromoteCandidatesSQL, organizationID, resourceType, slug)
	if err != nil {
		return nil, err
	}
	if len(teams) == 0 {
		return nil, repositories.ErrTypeNotFound
	}
	return buildPromotePreview(resourceType, slug, teams), nil
}

// Promote implements repositories.OrganizationTypeRepository (#2000).
func (r *OrganizationTypeRepository) Promote(
	ctx context.Context, t *models.Type,
) (*models.OrganizationTypePromotionResult, error) {
	var result *models.OrganizationTypePromotionResult
	created := *t
	err := runInTx(ctx, r.db, "organization type promote", func(tx *sql.Tx) error {
		if err := lockOrganizationDefinitions(ctx, tx, created.OrganizationID); err != nil {
			return err
		}
		if err := ensureTypeSlugAvailableForPromote(
			ctx, tx, created.OrganizationID, created.ResourceType, created.Slug,
		); err != nil {
			return err
		}
		plan, err := loadPromotionPlan(ctx, tx, promotionLookup{
			query: orgTypePromoteCandidatesSQL, what: "promotable team types",
			orgID: created.OrganizationID, resourceType: created.ResourceType, slug: created.Slug,
			requestedName: created.Name, notFound: repositories.ErrTypeNotFound,
		})
		if err != nil {
			return err
		}
		created.Name = plan.resolvedName

		if _, err = tx.ExecContext(
			ctx, orgTypeDeleteSharedTeamRowsSQL, created.OrganizationID, created.ResourceType, created.Slug,
		); err != nil {
			return fmt.Errorf("failed to remove promoted team types: %w", err)
		}
		if err = insertPromotedOrganizationType(ctx, tx, &created); err != nil {
			return err
		}
		ids, names := promotedTeamLists(plan.teams)
		result = &models.OrganizationTypePromotionResult{
			Type:                  &created,
			PromotedTeamsCount:    len(plan.teams),
			PromotedTeamIDs:       ids,
			PromotedTeamNames:     names,
			AffectedResourceCount: plan.preview.TotalResourceCount,
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	*t = created
	return result, nil
}

func insertPromotedOrganizationType(ctx context.Context, tx *sql.Tx, created *models.Type) error {
	err := tx.QueryRowContext(ctx, orgTypeInsertSQL,
		created.OrganizationID, created.ResourceType, created.Slug, created.Name,
		sql.NullString{String: created.CreatedBy, Valid: created.CreatedBy != ""},
	).Scan(&created.ID, &created.CreatedAt, &created.UpdatedAt)
	if uniqueViolation(err) != nil {
		return repositories.ErrTypeAlreadyExists
	}
	if err != nil {
		return fmt.Errorf("failed to insert promoted organization type: %w", err)
	}
	created.IsSystem = false
	return nil
}

type queryRowContexter interface {
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

func ensureTypeSlugAvailableForPromote(
	ctx context.Context, q queryRowContexter, organizationID, resourceType, slug string,
) error {
	var system bool
	if err := q.QueryRowContext(ctx, orgTypeSystemSlugSQL, resourceType, slug).Scan(&system); err != nil {
		return fmt.Errorf("failed to look up the slug in the system types: %w", err)
	}
	if system {
		return repositories.ErrTypeAlreadyExists
	}
	var exists bool
	if err := q.QueryRowContext(
		ctx, orgTypeExistsForSlugSQL, organizationID, resourceType, slug,
	).Scan(&exists); err != nil {
		return fmt.Errorf("failed to check organization type existence: %w", err)
	}
	if exists {
		return repositories.ErrTypeAlreadyExists
	}
	return nil
}
