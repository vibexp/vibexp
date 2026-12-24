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
const organizationFreshnessRuleColumns = `id, organization_id, resource_types, mediums, ` +
	`threshold_days, enabled, created_at, updated_at`

// The statements spell out organizationFreshnessRuleColumns, because static analysis
// reads a concatenation as dynamic SQL (go:S2077). A test keeps them equal.
const (
	getOrganizationFreshnessRuleSQL = `
		SELECT id, organization_id, resource_types, mediums, threshold_days, enabled, created_at, updated_at
		FROM organization_freshness_rules
		WHERE organization_id = $1 AND id = $2`
	insertOrganizationFreshnessRuleSQL = `
		INSERT INTO organization_freshness_rules
			(organization_id, resource_types, mediums, threshold_days, enabled)
		VALUES ($1, $2, $3, $4, $5)
		RETURNING id, organization_id, resource_types, mediums, threshold_days, enabled, created_at, updated_at`
	updateOrganizationFreshnessRuleSQL = `
		UPDATE organization_freshness_rules
		SET resource_types = $3, mediums = $4, threshold_days = $5, enabled = $6, updated_at = now()
		WHERE organization_id = $1 AND id = $2
		RETURNING id, organization_id, resource_types, mediums, threshold_days, enabled, created_at, updated_at`
	deleteOrganizationFreshnessRuleSQL = `
		DELETE FROM organization_freshness_rules
		WHERE organization_id = $1 AND id = $2
		RETURNING id, organization_id, resource_types, mediums, threshold_days, enabled, created_at, updated_at`
)

func scanOrganizationFreshnessRule(scan func(dest ...any) error, rule *models.OrganizationFreshnessRule) error {
	return scan(&rule.ID, &rule.OrganizationID, pq.Array(&rule.ResourceTypes), pq.Array(&rule.Mediums),
		&rule.ThresholdDays, &rule.Enabled, &rule.CreatedAt, &rule.UpdatedAt)
}

// ListRules implements repositories.OrganizationFreshnessRepository.
func (r *OrganizationFreshnessRepository) ListRules(
	ctx context.Context, organizationID string,
) ([]*models.OrganizationFreshnessRule, error) {
	rows, err := r.db.QueryContext(ctx, `
		SELECT `+organizationFreshnessRuleColumns+`
		FROM organization_freshness_rules
		WHERE organization_id = $1
		ORDER BY created_at ASC, id ASC`, organizationID)
	if err != nil {
		return nil, fmt.Errorf("failed to list organization freshness rules: %w", err)
	}
	defer func() {
		if closeErr := rows.Close(); closeErr != nil {
			slog.Error("Failed to close organization freshness rule rows", "error", closeErr)
		}
	}()

	rules := make([]*models.OrganizationFreshnessRule, 0)
	for rows.Next() {
		var rule models.OrganizationFreshnessRule
		if err := scanOrganizationFreshnessRule(rows.Scan, &rule); err != nil {
			return nil, fmt.Errorf("failed to scan organization freshness rule: %w", err)
		}
		rules = append(rules, &rule)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("failed to iterate organization freshness rules: %w", err)
	}
	return rules, nil
}

// CreateRule implements repositories.OrganizationFreshnessRepository.
func (r *OrganizationFreshnessRepository) CreateRule(
	ctx context.Context, rule *models.OrganizationFreshnessRule,
) error {
	return r.write(ctx, rule.OrganizationID, "organization freshness rule create", func(tx *sql.Tx) error {
		row := tx.QueryRowContext(ctx, insertOrganizationFreshnessRuleSQL,
			rule.OrganizationID, pq.Array(rule.ResourceTypes), pq.Array(freshnessMediums(rule.Mediums)),
			rule.ThresholdDays, rule.Enabled)
		if err := scanOrganizationFreshnessRule(row.Scan, rule); err != nil {
			return fmt.Errorf("failed to create organization freshness rule: %w", err)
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
		updated := tx.QueryRowContext(ctx, updateOrganizationFreshnessRuleSQL,
			rule.OrganizationID, rule.ID, pq.Array(rule.ResourceTypes), pq.Array(freshnessMediums(rule.Mediums)),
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
