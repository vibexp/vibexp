package postgres

import (
	"context"
	"fmt"
	"log/slog"

	"github.com/Masterminds/squirrel"

	"github.com/vibexp/vibexp/internal/database"
	"github.com/vibexp/vibexp/internal/models"
	"github.com/vibexp/vibexp/internal/repositories"
)

// EmbeddingProviderRepository implements the repositories.EmbeddingProviderRepository interface for PostgreSQL
type EmbeddingProviderRepository struct {
	db *database.DB
}

// NewEmbeddingProviderRepository creates a new EmbeddingProviderRepository
func NewEmbeddingProviderRepository(db *database.DB) repositories.EmbeddingProviderRepository {
	return &EmbeddingProviderRepository{
		db: db,
	}
}

// embeddingProviderColumns are the columns scanEmbeddingProvider reads, in its
// order. user_id is NULL for an organization's provider.
const embeddingProviderColumns = `id, COALESCE(user_id::text, ''), team_id, organization_id, name,
	provider_type, model, chunk_size, chunk_overlap, concurrency, batch_size, request_timeout_seconds,
	query_prefix, document_prefix, is_default, base_url, api_key_encrypted, configuration,
	created_at, updated_at, version`

// scanEmbeddingProvider reads one row of embeddingProviderColumns.
func scanEmbeddingProvider(row interface{ Scan(dest ...any) error }) (*models.EmbeddingProvider, error) {
	var provider models.EmbeddingProvider
	err := row.Scan(
		&provider.ID, &provider.UserID, &provider.TeamID, &provider.OrganizationID, &provider.Name,
		&provider.ProviderType, &provider.Model, &provider.ChunkSize, &provider.ChunkOverlap,
		&provider.Concurrency, &provider.BatchSize, &provider.RequestTimeoutSeconds,
		&provider.QueryPrefix, &provider.DocumentPrefix, &provider.IsDefault, &provider.BaseURL,
		&provider.APIKeyEncrypted, &provider.Configuration,
		&provider.CreatedAt, &provider.UpdatedAt, &provider.Version,
	)
	if err != nil {
		return nil, err
	}
	return &provider, nil
}

// GetByID retrieves a team's embedding provider by its ID
func (r *EmbeddingProviderRepository) GetByID(
	ctx context.Context, teamID, providerID string,
) (*models.EmbeddingProvider, error) {
	provider, err := scanEmbeddingProvider(r.db.QueryRowContext(ctx,
		`SELECT `+embeddingProviderColumns+` FROM embedding_providers WHERE id = $1 AND team_id = $2`,
		providerID, teamID))
	if err != nil {
		return nil, mapNoRows(
			fmt.Errorf("failed to get embedding provider by ID: %w", err),
			repositories.ErrEmbeddingProviderNotFound,
		)
	}
	return provider, nil
}

// List retrieves embedding providers with filtering and pagination
func (r *EmbeddingProviderRepository) List(
	ctx context.Context, teamID string, filters repositories.EmbeddingProviderFilters,
) ([]models.EmbeddingProvider, int, error) {
	// Shared WHERE conditions guarantee the count and page queries can never diverge.
	where := squirrel.And{squirrel.Eq{"team_id": teamID}}
	if filters.ProviderType != nil && *filters.ProviderType != "" {
		where = append(where, squirrel.Eq{"provider_type": *filters.ProviderType})
	}

	totalCount, err := r.countList(ctx, where)
	if err != nil {
		return nil, 0, err
	}

	providers, err := r.queryList(ctx, where, filters)
	if err != nil {
		return nil, 0, err
	}

	return providers, totalCount, nil
}

// embeddingProviderListProjection is the projection List selects (no version),
// in the order queryList scans it.
var embeddingProviderListProjection = []string{
	"id", "user_id", "team_id", "name", "provider_type", "model", "chunk_size",
	"chunk_overlap", "concurrency", "batch_size", "request_timeout_seconds", "query_prefix",
	"document_prefix", "is_default", "base_url", "api_key_encrypted", "configuration",
	"created_at", "updated_at",
}

// queryList runs the paginated page query for List using the shared WHERE
// conditions, so it can never diverge from the count query.
func (r *EmbeddingProviderRepository) queryList(
	ctx context.Context, where squirrel.Sqlizer, filters repositories.EmbeddingProviderFilters,
) ([]models.EmbeddingProvider, error) {
	// Clamp to non-negative before the unsigned conversion squirrel requires;
	// negative paging inputs would otherwise wrap to huge offsets/limits.
	// Contract: a non-positive Limit emits LIMIT 0 (empty page) — identical to
	// the previous hand-built query. Callers must pass Limit >= 1 and Page >= 1.
	limit := uint64(0)
	if filters.Limit > 0 {
		limit = uint64(filters.Limit)
	}
	// Only derive an offset from valid paging inputs: two negative factors
	// would otherwise multiply into a bogus positive offset.
	offset := uint64(0)
	if filters.Page > 1 && filters.Limit > 0 {
		if rawOffset := (filters.Page - 1) * filters.Limit; rawOffset > 0 {
			offset = uint64(rawOffset)
		}
	}

	query, args, err := psql.
		Select(embeddingProviderListProjection...).
		From("embedding_providers").
		Where(where).
		OrderBy("is_default DESC", "created_at DESC").
		Limit(limit).
		Offset(offset).
		ToSql()
	if err != nil {
		return nil, fmt.Errorf("failed to build embedding providers list query: %w", err)
	}

	rows, err := r.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("failed to list embedding providers: %w", err)
	}
	defer func() {
		if closeErr := rows.Close(); closeErr != nil {
			slog.Error("Failed to close rows", "error", closeErr)
		}
	}()

	providers := make([]models.EmbeddingProvider, 0)
	for rows.Next() {
		var provider models.EmbeddingProvider
		scanErr := rows.Scan(
			&provider.ID, &provider.UserID, &provider.TeamID, &provider.Name, &provider.ProviderType,
			&provider.Model, &provider.ChunkSize, &provider.ChunkOverlap, &provider.Concurrency,
			&provider.BatchSize, &provider.RequestTimeoutSeconds, &provider.QueryPrefix, &provider.DocumentPrefix,
			&provider.IsDefault, &provider.BaseURL, &provider.APIKeyEncrypted,
			&provider.Configuration, &provider.CreatedAt, &provider.UpdatedAt,
		)
		if scanErr != nil {
			return nil, fmt.Errorf("failed to scan embedding provider: %w", scanErr)
		}
		providers = append(providers, provider)
	}

	if err = rows.Err(); err != nil {
		return nil, fmt.Errorf("failed to iterate embedding providers: %w", err)
	}

	return providers, nil
}

// countList counts embedding providers matching the shared WHERE conditions
// used by List, so the count and page queries can never diverge.
func (r *EmbeddingProviderRepository) countList(ctx context.Context, where squirrel.Sqlizer) (int, error) {
	query, args, err := psql.
		Select("COUNT(*)").
		From("embedding_providers").
		Where(where).
		ToSql()
	if err != nil {
		return 0, fmt.Errorf("failed to build embedding providers count query: %w", err)
	}

	var totalCount int
	if err := r.db.QueryRowContext(ctx, query, args...).Scan(&totalCount); err != nil {
		return 0, fmt.Errorf("failed to count embedding providers: %w", err)
	}

	return totalCount, nil
}

// GetActiveProvider resolves the embedding provider used by the embedding
// pipeline for a team. A team that still has a provider of its own uses that
// one, so its stored vectors keep matching its queries: the default-flagged
// provider, otherwise the most recently updated. Any other team uses its
// organization's provider once it has been switched to it (#1755). Returns
// ErrNoActiveEmbeddingProvider when neither applies, so callers can treat "no
// provider configured" as embedding-disabled rather than an error.
func (r *EmbeddingProviderRepository) GetActiveProvider(
	ctx context.Context, teamID string,
) (*models.EmbeddingProvider, error) {
	provider, err := scanEmbeddingProvider(r.db.QueryRowContext(ctx,
		`SELECT `+embeddingProviderColumns+`
		FROM embedding_providers
		WHERE team_id = $1
			OR (id, organization_id) = (
				SELECT t.organization_embedding_provider_id, t.organization_id FROM teams t WHERE t.id = $1
			)
		ORDER BY (team_id IS NOT NULL) DESC, is_default DESC, updated_at DESC
		LIMIT 1`, teamID))
	if err != nil {
		return nil, mapNoRows(
			fmt.Errorf("failed to get active embedding provider: %w", err),
			repositories.ErrNoActiveEmbeddingProvider,
		)
	}
	return provider, nil
}
