package postgres

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/vibexp/vibexp/internal/database"
	"github.com/vibexp/vibexp/internal/models"
)

// OrganizationAISummarySettingsRepository implements
// repositories.OrganizationAISummarySettingsRepository for PostgreSQL.
type OrganizationAISummarySettingsRepository struct {
	db *database.DB
}

// NewOrganizationAISummarySettingsRepository creates the repository.
func NewOrganizationAISummarySettingsRepository(db *database.DB) *OrganizationAISummarySettingsRepository {
	return &OrganizationAISummarySettingsRepository{db: db}
}

// Get implements repositories.OrganizationAISummarySettingsRepository.
func (r *OrganizationAISummarySettingsRepository) Get(
	ctx context.Context, organizationID string,
) (*models.OrganizationAISummarySettings, error) {
	var settings models.OrganizationAISummarySettings
	err := r.db.QueryRowContext(ctx, `
		SELECT organization_id, enabled, model_provider_id, top_n, style, max_output_tokens,
			created_at, updated_at, version
		FROM organization_ai_summary_settings
		WHERE organization_id = $1`, organizationID).Scan(
		&settings.OrganizationID,
		&settings.Values.Enabled,
		&settings.Values.ModelProviderID,
		&settings.Values.TopN,
		&settings.Values.Style,
		&settings.Values.MaxOutputTokens,
		&settings.CreatedAt,
		&settings.UpdatedAt,
		&settings.Version,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &settings, nil
}

// Upsert implements repositories.OrganizationAISummarySettingsRepository.
func (r *OrganizationAISummarySettingsRepository) Upsert(
	ctx context.Context, settings *models.OrganizationAISummarySettings,
) error {
	settings.UpdatedAt = time.Now().UTC()
	return r.db.QueryRowContext(ctx, `
		INSERT INTO organization_ai_summary_settings (
			organization_id, enabled, model_provider_id, top_n, style, max_output_tokens,
			created_at, updated_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $7)
		ON CONFLICT (organization_id) DO UPDATE SET
			enabled = EXCLUDED.enabled,
			model_provider_id = EXCLUDED.model_provider_id,
			top_n = EXCLUDED.top_n,
			style = EXCLUDED.style,
			max_output_tokens = EXCLUDED.max_output_tokens,
			updated_at = EXCLUDED.updated_at,
			version = organization_ai_summary_settings.version + 1
		RETURNING created_at, version`,
		settings.OrganizationID,
		settings.Values.Enabled,
		settings.Values.ModelProviderID,
		settings.Values.TopN,
		settings.Values.Style,
		settings.Values.MaxOutputTokens,
		settings.UpdatedAt,
	).Scan(&settings.CreatedAt, &settings.Version)
}

// Delete implements repositories.OrganizationAISummarySettingsRepository.
func (r *OrganizationAISummarySettingsRepository) Delete(ctx context.Context, organizationID string) error {
	_, err := r.db.ExecContext(ctx,
		`DELETE FROM organization_ai_summary_settings WHERE organization_id = $1`, organizationID)
	return err
}
