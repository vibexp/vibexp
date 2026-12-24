package postgres

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"strings"

	"github.com/Masterminds/squirrel"

	"github.com/vibexp/vibexp/internal/database"
	"github.com/vibexp/vibexp/internal/models"
	"github.com/vibexp/vibexp/internal/repositories"
)

const modelProvidersTable = "model_providers"

// modelProviderColumns is the projection scanModelProvider reads.
var modelProviderColumns = strings.Fields(`
	id user_id team_id organization_id name provider_type model
	is_default base_url api_key_encrypted configuration
	created_at updated_at version`)

// modelProviderOwner selects the providers of one owner. Every read and delete
// goes through it, so none can reach another owner's rows.
type modelProviderOwner struct {
	column, id string
}

func newModelProviderOwner(column, id string) modelProviderOwner {
	return modelProviderOwner{column: column, id: id}
}

func teamModelProviders(teamID string) modelProviderOwner {
	return newModelProviderOwner("team_id", teamID)
}

func organizationModelProviders(organizationID string) modelProviderOwner {
	return newModelProviderOwner("organization_id", organizationID)
}

func (o modelProviderOwner) where() squirrel.Eq {
	return squirrel.Eq{o.column: o.id}
}

// ModelProviderRepository implements the repositories.ModelProviderRepository interface for PostgreSQL
type ModelProviderRepository struct {
	db *database.DB
}

// NewModelProviderRepository creates a new ModelProviderRepository
func NewModelProviderRepository(db *database.DB) repositories.ModelProviderRepository {
	return &ModelProviderRepository{
		db: db,
	}
}

func scanModelProvider(row interface{ Scan(dest ...any) error }) (*models.ModelProvider, error) {
	var provider models.ModelProvider
	err := row.Scan(
		&provider.ID, &provider.UserID, &provider.TeamID, &provider.OrganizationID, &provider.Name,
		&provider.ProviderType, &provider.Model, &provider.IsDefault, &provider.BaseURL,
		&provider.APIKeyEncrypted, &provider.Configuration, &provider.CreatedAt, &provider.UpdatedAt,
		&provider.Version,
	)
	if err != nil {
		return nil, err
	}
	return &provider, nil
}

// inTx runs fn in a transaction, committed when fn returns nil.
func (r *ModelProviderRepository) inTx(ctx context.Context, fn func(tx *sql.Tx) error) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("failed to begin transaction: %w", err)
	}
	defer func() {
		if rollbackErr := tx.Rollback(); rollbackErr != nil && !errors.Is(rollbackErr, sql.ErrTxDone) {
			slog.Error("Failed to rollback transaction", "error", rollbackErr)
		}
	}()
	if err := fn(tx); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("failed to commit transaction: %w", err)
	}
	return nil
}

// clearOtherDefaults unsets the default among the other providers of provider's
// owner. The version moves with it, so an update that read the old default
// cannot write it back.
func clearOtherDefaults(ctx context.Context, tx *sql.Tx, provider *models.ModelProvider) error {
	_, err := tx.ExecContext(ctx, `
		UPDATE model_providers SET is_default = false, version = version + 1
		WHERE is_default AND (team_id = $1 OR organization_id = $2) AND id::text <> $3
	`, provider.TeamID, provider.OrganizationID, provider.ID)
	if err != nil {
		return fmt.Errorf("failed to clear the previous default model provider: %w", err)
	}
	return nil
}

// Create creates a new model provider
func (r *ModelProviderRepository) Create(ctx context.Context, provider *models.ModelProvider) error {
	if !provider.IsDefault {
		return insertModelProvider(ctx, r.db, provider)
	}
	return r.inTx(ctx, func(tx *sql.Tx) error {
		if err := clearOtherDefaults(ctx, tx, provider); err != nil {
			return err
		}
		return insertModelProvider(ctx, tx, provider)
	})
}

// modelProviderQuerier is what a single-row write needs: the pool or a transaction.
type modelProviderQuerier interface {
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

func insertModelProvider(ctx context.Context, db modelProviderQuerier, provider *models.ModelProvider) error {
	query := `
		INSERT INTO model_providers
		(user_id, team_id, organization_id, name, provider_type, model,
		is_default, base_url, api_key_encrypted, configuration, created_at, updated_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12)
		RETURNING id, created_at, updated_at
	`

	err := db.QueryRowContext(ctx, query,
		provider.UserID, provider.TeamID, provider.OrganizationID, provider.Name, provider.ProviderType,
		provider.Model, provider.IsDefault, provider.BaseURL, provider.APIKeyEncrypted,
		provider.Configuration, provider.CreatedAt, provider.UpdatedAt,
	).Scan(&provider.ID, &provider.CreatedAt, &provider.UpdatedAt)

	if err != nil {
		return fmt.Errorf("failed to create model provider: %w", err)
	}

	return nil
}

// GetByID retrieves one of the team's own model providers
func (r *ModelProviderRepository) GetByID(
	ctx context.Context, teamID, providerID string,
) (*models.ModelProvider, error) {
	return r.getByID(ctx, teamModelProviders(teamID), providerID)
}

// GetByIDForOrganization retrieves one of the organization's model providers
func (r *ModelProviderRepository) GetByIDForOrganization(
	ctx context.Context, organizationID, providerID string,
) (*models.ModelProvider, error) {
	return r.getByID(ctx, organizationModelProviders(organizationID), providerID)
}

func (r *ModelProviderRepository) getByID(
	ctx context.Context, owner modelProviderOwner, providerID string,
) (*models.ModelProvider, error) {
	query, args, err := psql.Select(modelProviderColumns...).From(modelProvidersTable).
		Where(squirrel.Eq{"id": providerID}).Where(owner.where()).ToSql()
	if err != nil {
		return nil, fmt.Errorf("failed to build model provider query: %w", err)
	}
	provider, err := scanModelProvider(r.db.QueryRowContext(ctx, query, args...))
	if err != nil {
		return nil, mapNoRows(
			fmt.Errorf("failed to get model provider by ID: %w", err),
			repositories.ErrModelProviderNotFound,
		)
	}
	return provider, nil
}

// List retrieves model providers with filtering and pagination
func (r *ModelProviderRepository) List(
	ctx context.Context, teamID string, filters repositories.ModelProviderFilters,
) ([]models.ModelProvider, int, error) {
	// Shared WHERE conditions guarantee the count and page queries can never diverge.
	where := squirrel.And{teamModelProviders(teamID).where()}
	if filters.ProviderType != nil && *filters.ProviderType != "" {
		where = append(where, squirrel.Eq{"provider_type": *filters.ProviderType})
	}

	totalCount, err := r.count(ctx, where)
	if err != nil {
		return nil, 0, err
	}

	providers, err := r.queryList(ctx, pageModelProviders(selectModelProviders(where), filters))
	if err != nil {
		return nil, 0, err
	}

	return providers, totalCount, nil
}

// ListForOrganization returns every provider of the organization, unpaginated.
func (r *ModelProviderRepository) ListForOrganization(
	ctx context.Context, organizationID string,
) ([]models.ModelProvider, error) {
	return r.queryList(ctx, selectModelProviders(organizationModelProviders(organizationID).where()))
}

// selectModelProviders selects the matching providers, the default first.
func selectModelProviders(where squirrel.Sqlizer) squirrel.SelectBuilder {
	return psql.Select(modelProviderColumns...).From(modelProvidersTable).
		Where(where).OrderBy("is_default DESC", "created_at DESC")
}

func pageModelProviders(
	query squirrel.SelectBuilder, filters repositories.ModelProviderFilters,
) squirrel.SelectBuilder {
	// Clamp to non-negative before the unsigned conversion squirrel requires;
	// negative paging inputs would otherwise wrap to huge offsets/limits.
	// Contract: a non-positive Limit emits LIMIT 0 (empty page). Callers must
	// pass Limit >= 1 and Page >= 1.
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
	return query.Limit(limit).Offset(offset)
}

func (r *ModelProviderRepository) queryList(
	ctx context.Context, builder squirrel.SelectBuilder,
) ([]models.ModelProvider, error) {
	query, args, err := builder.ToSql()
	if err != nil {
		return nil, fmt.Errorf("failed to build model providers list query: %w", err)
	}

	rows, err := r.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("failed to list model providers: %w", err)
	}
	defer func() {
		if closeErr := rows.Close(); closeErr != nil {
			slog.Error("Failed to close rows", "error", closeErr)
		}
	}()

	providers := make([]models.ModelProvider, 0)
	for rows.Next() {
		provider, scanErr := scanModelProvider(rows)
		if scanErr != nil {
			return nil, fmt.Errorf("failed to scan model provider: %w", scanErr)
		}
		providers = append(providers, *provider)
	}

	if err = rows.Err(); err != nil {
		return nil, fmt.Errorf("failed to iterate model providers: %w", err)
	}

	return providers, nil
}

// Update updates an existing model provider using optimistic locking on version.
func (r *ModelProviderRepository) Update(ctx context.Context, provider *models.ModelProvider) error {
	if !provider.IsDefault {
		return updateModelProvider(ctx, r.db, provider)
	}
	return r.inTx(ctx, func(tx *sql.Tx) error {
		if err := clearOtherDefaults(ctx, tx, provider); err != nil {
			return err
		}
		return updateModelProvider(ctx, tx, provider)
	})
}

func updateModelProvider(ctx context.Context, db modelProviderQuerier, provider *models.ModelProvider) error {
	query := `
		UPDATE model_providers
		SET name = $2, provider_type = $3, model = $4, is_default = $5, base_url = $6,
		api_key_encrypted = $7, configuration = $8, updated_at = $9, version = version + 1
		WHERE id = $1 AND (team_id = $10 OR organization_id = $11) AND version = $12
		RETURNING updated_at, version
	`

	err := db.QueryRowContext(ctx, query,
		provider.ID, provider.Name, provider.ProviderType, provider.Model,
		provider.IsDefault, provider.BaseURL, provider.APIKeyEncrypted, provider.Configuration,
		provider.UpdatedAt, provider.TeamID, provider.OrganizationID, provider.Version,
	).Scan(&provider.UpdatedAt, &provider.Version)

	if err != nil {
		return mapNoRows(
			fmt.Errorf("failed to update model provider: %w", err),
			repositories.ErrModelProviderConflict,
		)
	}

	return nil
}

// Delete deletes one of the team's own model providers
func (r *ModelProviderRepository) Delete(ctx context.Context, teamID, providerID string) error {
	return r.delete(ctx, teamModelProviders(teamID), providerID)
}

// DeleteForOrganization deletes one of the organization's model providers
func (r *ModelProviderRepository) DeleteForOrganization(
	ctx context.Context, organizationID, providerID string,
) error {
	return r.delete(ctx, organizationModelProviders(organizationID), providerID)
}

func (r *ModelProviderRepository) delete(ctx context.Context, owner modelProviderOwner, providerID string) error {
	query, args, err := psql.Delete(modelProvidersTable).
		Where(squirrel.Eq{"id": providerID}).Where(owner.where()).ToSql()
	if err != nil {
		return fmt.Errorf("failed to build model provider delete: %w", err)
	}

	result, err := r.db.ExecContext(ctx, query, args...)
	if err != nil {
		return fmt.Errorf("failed to delete model provider: %w", err)
	}

	rowsAffected, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("failed to get rows affected: %w", err)
	}

	if rowsAffected == 0 {
		return repositories.ErrModelProviderNotFound
	}

	return nil
}

// GetDefault retrieves the team's own default model provider
func (r *ModelProviderRepository) GetDefault(
	ctx context.Context, teamID string,
) (*models.ModelProvider, error) {
	return r.getDefault(ctx, teamModelProviders(teamID))
}

// GetDefaultForOrganization retrieves the organization's default model provider
func (r *ModelProviderRepository) GetDefaultForOrganization(
	ctx context.Context, organizationID string,
) (*models.ModelProvider, error) {
	return r.getDefault(ctx, organizationModelProviders(organizationID))
}

func (r *ModelProviderRepository) getDefault(
	ctx context.Context, owner modelProviderOwner,
) (*models.ModelProvider, error) {
	query, args, err := psql.Select(modelProviderColumns...).From(modelProvidersTable).
		Where(owner.where()).Where("is_default = true").Limit(1).ToSql()
	if err != nil {
		return nil, fmt.Errorf("failed to build default model provider query: %w", err)
	}
	provider, err := scanModelProvider(r.db.QueryRowContext(ctx, query, args...))
	if err != nil {
		return nil, mapNoRows(
			fmt.Errorf("failed to get default model provider: %w", err),
			repositories.ErrDefaultModelProviderNotFound,
		)
	}
	return provider, nil
}

// UnsetAllDefaults unsets all default model providers for a team
func (r *ModelProviderRepository) UnsetAllDefaults(ctx context.Context, teamID string) error {
	query := `UPDATE model_providers SET is_default = false WHERE team_id = $1`

	_, err := r.db.ExecContext(ctx, query, teamID)
	if err != nil {
		return fmt.Errorf("failed to unset all default providers: %w", err)
	}

	return nil
}

// Count returns the number of the team's own model providers
func (r *ModelProviderRepository) Count(ctx context.Context, teamID string) (int, error) {
	return r.count(ctx, teamModelProviders(teamID).where())
}

// CountForOrganization returns the number of the organization's model providers
func (r *ModelProviderRepository) CountForOrganization(ctx context.Context, organizationID string) (int, error) {
	return r.count(ctx, organizationModelProviders(organizationID).where())
}

func (r *ModelProviderRepository) count(ctx context.Context, where squirrel.Sqlizer) (int, error) {
	query, args, err := psql.Select("COUNT(*)").From(modelProvidersTable).Where(where).ToSql()
	if err != nil {
		return 0, fmt.Errorf("failed to build model providers count query: %w", err)
	}

	var count int
	if err := r.db.QueryRowContext(ctx, query, args...).Scan(&count); err != nil {
		return 0, fmt.Errorf("failed to count model providers: %w", err)
	}

	return count, nil
}

// ListNames returns every provider name in the team, unpaginated. See the
// interface doc for why the cross-team copy cannot reuse List for this.
func (r *ModelProviderRepository) ListNames(ctx context.Context, teamID string) ([]string, error) {
	query := `SELECT name FROM model_providers WHERE team_id = $1`

	rows, err := r.db.QueryContext(ctx, query, teamID)
	if err != nil {
		return nil, fmt.Errorf("failed to list model provider names: %w", err)
	}
	defer func() {
		if closeErr := rows.Close(); closeErr != nil {
			slog.Error("Failed to close rows", "error", closeErr)
		}
	}()

	names := make([]string, 0)
	for rows.Next() {
		var name string
		if scanErr := rows.Scan(&name); scanErr != nil {
			return nil, fmt.Errorf("failed to scan model provider name: %w", scanErr)
		}
		names = append(names, name)
	}
	if rowsErr := rows.Err(); rowsErr != nil {
		return nil, fmt.Errorf("failed to iterate model provider names: %w", rowsErr)
	}

	return names, nil
}
