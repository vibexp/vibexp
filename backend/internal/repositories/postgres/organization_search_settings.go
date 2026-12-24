package postgres

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/vibexp/vibexp/internal/database"
	"github.com/vibexp/vibexp/internal/models"
)

// OrganizationSearchSettingsRepository implements
// repositories.OrganizationSearchSettingsRepository for PostgreSQL.
type OrganizationSearchSettingsRepository struct {
	db *database.DB
}

// NewOrganizationSearchSettingsRepository creates the repository.
func NewOrganizationSearchSettingsRepository(db *database.DB) *OrganizationSearchSettingsRepository {
	return &OrganizationSearchSettingsRepository{db: db}
}

// Get implements repositories.OrganizationSearchSettingsRepository.
func (r *OrganizationSearchSettingsRepository) Get(
	ctx context.Context, organizationID string,
) (*models.OrganizationSearchSettings, error) {
	var settings models.OrganizationSearchSettings
	err := r.db.QueryRowContext(ctx, `
		SELECT organization_id, recency_ranking_enabled,
			rank_weight_relevance, rank_weight_created, rank_weight_updated, rank_half_life_days,
			created_at, updated_at, version
		FROM organization_search_settings
		WHERE organization_id = $1`, organizationID).Scan(
		&settings.OrganizationID,
		&settings.Values.RecencyRankingEnabled,
		&settings.Values.RankWeightRelevance,
		&settings.Values.RankWeightCreated,
		&settings.Values.RankWeightUpdated,
		&settings.Values.RankHalfLifeDays,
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

// Upsert implements repositories.OrganizationSearchSettingsRepository.
func (r *OrganizationSearchSettingsRepository) Upsert(
	ctx context.Context, settings *models.OrganizationSearchSettings,
) error {
	settings.UpdatedAt = time.Now().UTC()
	return r.db.QueryRowContext(ctx, `
		INSERT INTO organization_search_settings (
			organization_id, recency_ranking_enabled,
			rank_weight_relevance, rank_weight_created, rank_weight_updated, rank_half_life_days,
			created_at, updated_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $7)
		ON CONFLICT (organization_id) DO UPDATE SET
			recency_ranking_enabled = EXCLUDED.recency_ranking_enabled,
			rank_weight_relevance = EXCLUDED.rank_weight_relevance,
			rank_weight_created = EXCLUDED.rank_weight_created,
			rank_weight_updated = EXCLUDED.rank_weight_updated,
			rank_half_life_days = EXCLUDED.rank_half_life_days,
			updated_at = EXCLUDED.updated_at,
			version = organization_search_settings.version + 1
		RETURNING created_at, version`,
		settings.OrganizationID,
		settings.Values.RecencyRankingEnabled,
		settings.Values.RankWeightRelevance,
		settings.Values.RankWeightCreated,
		settings.Values.RankWeightUpdated,
		settings.Values.RankHalfLifeDays,
		settings.UpdatedAt,
	).Scan(&settings.CreatedAt, &settings.Version)
}

// Delete implements repositories.OrganizationSearchSettingsRepository.
func (r *OrganizationSearchSettingsRepository) Delete(ctx context.Context, organizationID string) error {
	_, err := r.db.ExecContext(ctx,
		`DELETE FROM organization_search_settings WHERE organization_id = $1`, organizationID)
	return err
}
