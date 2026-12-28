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

// OrganizationFreshnessRepository implements
// repositories.OrganizationFreshnessRepository for PostgreSQL.
type OrganizationFreshnessRepository struct {
	db *database.DB
}

var _ repositories.OrganizationFreshnessRepository = (*OrganizationFreshnessRepository)(nil)

// NewOrganizationFreshnessRepository creates the repository.
func NewOrganizationFreshnessRepository(db *database.DB) *OrganizationFreshnessRepository {
	return &OrganizationFreshnessRepository{db: db}
}

// write runs change with the organization and its teams locked, then syncs the
// teams' schedules.
func (r *OrganizationFreshnessRepository) write(
	ctx context.Context, organizationID, what string, change func(tx *sql.Tx) error,
) error {
	return runInTx(ctx, r.db, what, func(tx *sql.Tx) error {
		if err := lockOrganizationAndTeams(ctx, tx, organizationID); err != nil {
			return err
		}
		if err := change(tx); err != nil {
			return err
		}
		return syncOrganizationFreshnessSchedules(ctx, tx, organizationID)
	})
}

// GetSettings implements repositories.OrganizationFreshnessRepository.
func (r *OrganizationFreshnessRepository) GetSettings(
	ctx context.Context, organizationID string,
) (*models.FreshnessSettingsValues, error) {
	var values models.FreshnessSettingsValues
	err := r.db.QueryRowContext(ctx, `
		SELECT interval_seconds, reversibility_enabled
		FROM organization_freshness_settings
		WHERE organization_id = $1`, organizationID).Scan(&values.IntervalSeconds, &values.ReversibilityEnabled)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("failed to get organization freshness settings: %w", err)
	}
	return &values, nil
}

// SaveSettings implements repositories.OrganizationFreshnessRepository.
func (r *OrganizationFreshnessRepository) SaveSettings(
	ctx context.Context, organizationID string, values models.FreshnessSettingsValues,
) error {
	return r.write(ctx, organizationID, "organization freshness settings save", func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `
			INSERT INTO organization_freshness_settings (organization_id, interval_seconds, reversibility_enabled)
			VALUES ($1, $2, $3)
			ON CONFLICT (organization_id) DO UPDATE SET
				interval_seconds = EXCLUDED.interval_seconds,
				reversibility_enabled = EXCLUDED.reversibility_enabled,
				updated_at = now(),
				version = organization_freshness_settings.version + 1`,
			organizationID, values.IntervalSeconds, values.ReversibilityEnabled)
		if err != nil {
			return fmt.Errorf("failed to save organization freshness settings: %w", err)
		}
		return nil
	})
}

// DeleteSettings implements repositories.OrganizationFreshnessRepository.
func (r *OrganizationFreshnessRepository) DeleteSettings(ctx context.Context, organizationID string) error {
	return r.write(ctx, organizationID, "organization freshness settings reset", func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx,
			`DELETE FROM organization_freshness_settings WHERE organization_id = $1`, organizationID)
		if err != nil {
			return fmt.Errorf("failed to delete organization freshness settings: %w", err)
		}
		return nil
	})
}

// organizationFreshnessRuleColumns is read by scanOrganizationFreshnessRule in
// this order.
const organizationFreshnessRuleColumns = `id, organization_id, team_id, project_id, resource_types, mediums,
			threshold_days, enabled, created_at, updated_at`

// The statements spell out organizationFreshnessRuleColumns as plain string
// literals (no + concatenation) because static analysis reads concatenation as
// dynamic SQL (go:S2077). A test keeps them equal.
const (
	listOrganizationFreshnessRulesSQL = `
		SELECT r.id, r.organization_id, r.team_id, t.name, r.project_id, p.name,
			r.resource_types, r.mediums, r.threshold_days, r.enabled, r.created_at, r.updated_at
		FROM organization_freshness_rules r
		LEFT JOIN teams t ON t.id = r.team_id
		LEFT JOIN projects p ON p.id = r.project_id
		WHERE r.organization_id = $1
		ORDER BY r.created_at ASC, r.id ASC`
	getOrganizationFreshnessRuleSQL = `
		SELECT id, organization_id, team_id, project_id, resource_types, mediums,
			threshold_days, enabled, created_at, updated_at
		FROM organization_freshness_rules
		WHERE organization_id = $1 AND id = $2`
	insertOrganizationFreshnessRuleSQL = `
		INSERT INTO organization_freshness_rules
			(organization_id, team_id, project_id, resource_types, mediums, threshold_days, enabled)
		VALUES ($1, $2, $3, $4, $5, $6, $7)
		RETURNING id, organization_id, team_id, project_id, resource_types, mediums,
			threshold_days, enabled, created_at, updated_at`
	updateOrganizationFreshnessRuleSQL = `
		UPDATE organization_freshness_rules
		SET team_id = $3, project_id = $4, resource_types = $5, mediums = $6,
			threshold_days = $7, enabled = $8, updated_at = now()
		WHERE organization_id = $1 AND id = $2
		RETURNING id, organization_id, team_id, project_id, resource_types, mediums,
			threshold_days, enabled, created_at, updated_at`
	deleteOrganizationFreshnessRuleSQL = `
		DELETE FROM organization_freshness_rules
		WHERE organization_id = $1 AND id = $2
		RETURNING id, organization_id, team_id, project_id, resource_types, mediums,
			threshold_days, enabled, created_at, updated_at`
	verifyRuleTargetTeamSQL = `
		SELECT name FROM teams WHERE id = $1 AND organization_id = $2 AND NOT is_personal`
	verifyRuleTargetProjectSQL = `
		SELECT name FROM projects WHERE id = $1 AND team_id = $2 FOR KEY SHARE`
)

func scanOrganizationFreshnessRule(scan func(dest ...any) error, rule *models.OrganizationFreshnessRule) error {
	return scan(&rule.ID, &rule.OrganizationID, &rule.TeamID, &rule.ProjectID,
		pq.Array(&rule.ResourceTypes), pq.Array(&rule.Mediums),
		&rule.ThresholdDays, &rule.Enabled, &rule.CreatedAt, &rule.UpdatedAt)
}

func scanOrganizationFreshnessRuleWithNames(
	scan func(dest ...any) error, rule *models.OrganizationFreshnessRule,
) error {
	return scan(&rule.ID, &rule.OrganizationID, &rule.TeamID, &rule.TeamName, &rule.ProjectID, &rule.ProjectName,
		pq.Array(&rule.ResourceTypes), pq.Array(&rule.Mediums),
		&rule.ThresholdDays, &rule.Enabled, &rule.CreatedAt, &rule.UpdatedAt)
}

// verifyOrganizationRuleTarget checks in-transaction that an optional team_id
// is a shared team of organizationID and an optional project_id belongs to that
// team, populating TeamName and ProjectName on rule.
func verifyOrganizationRuleTarget(
	ctx context.Context, tx *sql.Tx, organizationID string, rule *models.OrganizationFreshnessRule,
) error {
	rule.TeamName = nil
	rule.ProjectName = nil
	if rule.TeamID == nil {
		if rule.ProjectID != nil {
			return repositories.ErrFreshnessRuleTargetProjectNotFound
		}
		return nil
	}
	var teamName string
	if err := tx.QueryRowContext(ctx, verifyRuleTargetTeamSQL, *rule.TeamID, organizationID).
		Scan(&teamName); err != nil {
		return mapNoRows(fmt.Errorf("verify freshness rule target team: %w", err), repositories.ErrTeamNotFound)
	}
	rule.TeamName = &teamName
	if rule.ProjectID == nil {
		return nil
	}
	var projectName string
	if err := tx.QueryRowContext(ctx, verifyRuleTargetProjectSQL, *rule.ProjectID, *rule.TeamID).
		Scan(&projectName); err != nil {
		return mapNoRows(
			fmt.Errorf("verify freshness rule target project: %w", err),
			repositories.ErrFreshnessRuleTargetProjectNotFound,
		)
	}
	rule.ProjectName = &projectName
	return nil
}

// ListRules implements repositories.OrganizationFreshnessRepository.
func (r *OrganizationFreshnessRepository) ListRules(
	ctx context.Context, organizationID string,
) (rules []*models.OrganizationFreshnessRule, err error) {
	rows, err := r.db.QueryContext(ctx, listOrganizationFreshnessRulesSQL, organizationID)
	if err != nil {
		return nil, fmt.Errorf("failed to list organization freshness rules: %w", err)
	}
	defer func() {
		if closeErr := rows.Close(); closeErr != nil {
			slog.Error("Failed to close organization freshness rule rows", "error", closeErr)
			if err == nil {
				err = fmt.Errorf("close organization freshness rule rows: %w", closeErr)
			}
		}
	}()

	rules = make([]*models.OrganizationFreshnessRule, 0)
	for rows.Next() {
		var rule models.OrganizationFreshnessRule
		if scanErr := scanOrganizationFreshnessRuleWithNames(rows.Scan, &rule); scanErr != nil {
			return nil, fmt.Errorf("failed to scan organization freshness rule: %w", scanErr)
		}
		rules = append(rules, &rule)
	}
	if err = rows.Err(); err != nil {
		return nil, fmt.Errorf("failed to iterate organization freshness rules: %w", err)
	}
	return rules, nil
}

// CreateRule implements repositories.OrganizationFreshnessRepository.
func (r *OrganizationFreshnessRepository) CreateRule(
	ctx context.Context, rule *models.OrganizationFreshnessRule,
) error {
	return r.write(ctx, rule.OrganizationID, "organization freshness rule create", func(tx *sql.Tx) error {
		if err := verifyOrganizationRuleTarget(ctx, tx, rule.OrganizationID, rule); err != nil {
			return err
		}
		row := tx.QueryRowContext(ctx, insertOrganizationFreshnessRuleSQL,
			rule.OrganizationID, rule.TeamID, rule.ProjectID,
			pq.Array(rule.ResourceTypes), pq.Array(freshnessMediums(rule.Mediums)),
			rule.ThresholdDays, rule.Enabled)
		if err := scanOrganizationFreshnessRule(row.Scan, rule); err != nil {
			return fmt.Errorf("failed to create organization freshness rule: %w", err)
		}
		return nil
	})
}

// CreateRules implements repositories.OrganizationFreshnessRepository (#1999).
func (r *OrganizationFreshnessRepository) CreateRules(
	ctx context.Context, organizationID string, rules []*models.OrganizationFreshnessRule,
) error {
	if len(rules) == 0 {
		return nil
	}
	return r.write(ctx, organizationID, "organization freshness rules copy", func(tx *sql.Tx) error {
		for _, rule := range rules {
			rule.OrganizationID = organizationID
			if err := verifyOrganizationRuleTarget(ctx, tx, organizationID, rule); err != nil {
				return err
			}
			row := tx.QueryRowContext(ctx, insertOrganizationFreshnessRuleSQL,
				organizationID, rule.TeamID, rule.ProjectID,
				pq.Array(rule.ResourceTypes), pq.Array(freshnessMediums(rule.Mediums)),
				rule.ThresholdDays, rule.Enabled)
			if err := scanOrganizationFreshnessRule(row.Scan, rule); err != nil {
				return fmt.Errorf("failed to create copied organization freshness rule: %w", err)
			}
		}
		return nil
	})
}

// UpdateRule implements repositories.OrganizationFreshnessRepository.
func (r *OrganizationFreshnessRepository) UpdateRule(
	ctx context.Context, rule *models.OrganizationFreshnessRule,
) (*models.OrganizationFreshnessRule, error) {
	var previous models.OrganizationFreshnessRule
	err := r.write(ctx, rule.OrganizationID, "organization freshness rule update", func(tx *sql.Tx) error {
		// The organization's lock keeps the rule from changing before the update.
		stored := tx.QueryRowContext(ctx, getOrganizationFreshnessRuleSQL, rule.OrganizationID, rule.ID)
		if err := scanOrganizationFreshnessRule(stored.Scan, &previous); err != nil {
			return mapNoRows(
				fmt.Errorf("failed to read organization freshness rule: %w", err), repositories.ErrFreshnessRuleNotFound)
		}
		if err := verifyOrganizationRuleTarget(ctx, tx, rule.OrganizationID, rule); err != nil {
			return err
		}
		updated := tx.QueryRowContext(ctx, updateOrganizationFreshnessRuleSQL,
			rule.OrganizationID, rule.ID, rule.TeamID, rule.ProjectID,
			pq.Array(rule.ResourceTypes), pq.Array(freshnessMediums(rule.Mediums)),
			rule.ThresholdDays, rule.Enabled)
		if err := scanOrganizationFreshnessRule(updated.Scan, rule); err != nil {
			return fmt.Errorf("failed to update organization freshness rule: %w", err)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return &previous, nil
}

// DeleteRule implements repositories.OrganizationFreshnessRepository.
func (r *OrganizationFreshnessRepository) DeleteRule(
	ctx context.Context, organizationID, ruleID string,
) (*models.OrganizationFreshnessRule, error) {
	var deleted models.OrganizationFreshnessRule
	err := r.write(ctx, organizationID, "organization freshness rule delete", func(tx *sql.Tx) error {
		row := tx.QueryRowContext(ctx, deleteOrganizationFreshnessRuleSQL, organizationID, ruleID)
		if err := scanOrganizationFreshnessRule(row.Scan, &deleted); err != nil {
			return mapNoRows(
				fmt.Errorf("failed to delete organization freshness rule: %w", err),
				repositories.ErrFreshnessRuleNotFound)
		}
		_, err := removeFreshnessRule(ctx, tx, ruleID)
		return err
	})
	if err != nil {
		return nil, err
	}
	return &deleted, nil
}
