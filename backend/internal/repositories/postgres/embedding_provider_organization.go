package postgres

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/vibexp/vibexp/internal/models"
	"github.com/vibexp/vibexp/internal/repositories"
)

// The organization's embedding provider (#1755): at most one per organization,
// and the only kind of provider that can still be written.

const selectOrganizationEmbeddingProvider = `SELECT ` + embeddingProviderColumns +
	` FROM embedding_providers WHERE organization_id = $1`

// GetForOrganization implements repositories.EmbeddingProviderRepository.
func (r *EmbeddingProviderRepository) GetForOrganization(
	ctx context.Context, organizationID string,
) (*models.EmbeddingProvider, error) {
	return getOrganizationEmbeddingProvider(ctx, r.db, organizationID)
}

func getOrganizationEmbeddingProvider(
	ctx context.Context, q rowQuerier, organizationID string,
) (*models.EmbeddingProvider, error) {
	provider, err := scanEmbeddingProvider(q.QueryRowContext(ctx, selectOrganizationEmbeddingProvider, organizationID))
	if err != nil {
		return nil, mapNoRows(
			fmt.Errorf("failed to get the organization's embedding provider: %w", err),
			repositories.ErrEmbeddingProviderNotFound,
		)
	}
	return provider, nil
}

// SaveForOrganization implements repositories.EmbeddingProviderRepository. The
// organization row is locked first, so two saves take turns and the second one
// builds on what the first one stored.
func (r *EmbeddingProviderRepository) SaveForOrganization(
	ctx context.Context, organizationID string, build repositories.OrganizationEmbeddingProviderBuilder,
) (*models.EmbeddingProvider, *models.EmbeddingProvider, error) {
	var previous, saved *models.EmbeddingProvider
	err := runInTx(ctx, r.db, "embedding provider save", func(tx *sql.Tx) error {
		if err := lockOrganization(ctx, tx, organizationID); err != nil {
			return err
		}
		stored, err := getOrganizationEmbeddingProvider(ctx, tx, organizationID)
		if err != nil && !errors.Is(err, repositories.ErrEmbeddingProviderNotFound) {
			return err
		}
		next, err := build(stored)
		if err != nil {
			return err
		}
		written, err := upsertOrganizationEmbeddingProvider(ctx, tx, organizationID, next)
		if err != nil {
			return err
		}
		previous, saved = stored, written
		if stored != nil && stored.Model == written.Model {
			return nil
		}
		return switchTeamsWithoutContent(ctx, tx, organizationID, written.ID)
	})
	if err != nil {
		return nil, nil, err
	}
	return previous, saved, nil
}

func lockOrganization(ctx context.Context, tx *sql.Tx, organizationID string) error {
	var id string
	err := tx.QueryRowContext(ctx,
		`SELECT id FROM organizations WHERE id = $1 FOR NO KEY UPDATE`, organizationID).Scan(&id)
	if err != nil {
		return mapNoRows(fmt.Errorf("failed to lock organization: %w", err), repositories.ErrOrganizationNotFound)
	}
	return nil
}

// lockOrganizationTeams keeps the organization's teams from being deleted until
// the transaction ends, and waits for deletions that have started. Without it, a
// row could be written for a team that is going away, and a team's cascade could
// deadlock with the change. The caller holds lockOrganization.
func lockOrganizationTeams(ctx context.Context, tx *sql.Tx, organizationID string) error {
	_, err := tx.ExecContext(ctx,
		`SELECT id FROM teams WHERE organization_id = $1 ORDER BY id FOR KEY SHARE`, organizationID)
	if err != nil {
		return fmt.Errorf("failed to lock the organization's teams: %w", err)
	}
	return nil
}

// lockOrganizationAndTeams locks the organization for a change that writes rows of
// its teams.
func lockOrganizationAndTeams(ctx context.Context, tx *sql.Tx, organizationID string) error {
	if err := lockOrganization(ctx, tx, organizationID); err != nil {
		return err
	}
	return lockOrganizationTeams(ctx, tx, organizationID)
}

// switchTeamsWithoutContentSQL has one EXISTS for every type in
// coverageEntityTypes, which a test checks.
const switchTeamsWithoutContentSQL = `
	UPDATE teams SET organization_embedding_provider_id = CASE
		WHEN EXISTS (SELECT 1 FROM embedding_providers ep WHERE ep.team_id = teams.id)
			OR EXISTS (SELECT 1 FROM prompts p WHERE p.team_id = teams.id)
			OR EXISTS (SELECT 1 FROM artifacts a WHERE a.team_id = teams.id)
			OR EXISTS (SELECT 1 FROM memories m WHERE m.team_id = teams.id)
			OR EXISTS (SELECT 1 FROM blueprints b WHERE b.team_id = teams.id)
			OR EXISTS (SELECT 1 FROM feed_items f WHERE f.team_id = teams.id)
		THEN NULL ELSE $2::uuid END
	WHERE organization_id = $1`

// switchTeamsWithoutContent puts the organization's teams on a provider whose
// model is new to them. A team with content has nothing embedded with that model,
// so it goes (back) to keyword search, which still finds everything, until its
// content is embedded. A team with a legacy provider stays on that one.
func switchTeamsWithoutContent(ctx context.Context, tx *sql.Tx, organizationID, providerID string) error {
	// A switch under way was embedding with the previous model.
	if _, err := tx.ExecContext(ctx,
		`DELETE FROM embedding_switches WHERE organization_id = $1`, organizationID); err != nil {
		return fmt.Errorf("failed to drop the organization's embedding switches: %w", err)
	}
	if _, err := tx.ExecContext(ctx, switchTeamsWithoutContentSQL, organizationID, providerID); err != nil {
		return fmt.Errorf("failed to switch teams to the organization's embedding provider: %w", err)
	}
	return nil
}

func upsertOrganizationEmbeddingProvider(
	ctx context.Context, q rowQuerier, organizationID string, provider *models.EmbeddingProvider,
) (*models.EmbeddingProvider, error) {
	saved, err := scanEmbeddingProvider(q.QueryRowContext(ctx, `
		INSERT INTO embedding_providers
			(organization_id, name, provider_type, model, chunk_size, chunk_overlap, concurrency, batch_size,
			request_timeout_seconds, query_prefix, document_prefix, base_url, api_key_encrypted, is_default)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, true)
		ON CONFLICT (organization_id) WHERE organization_id IS NOT NULL DO UPDATE SET
			name = EXCLUDED.name, provider_type = EXCLUDED.provider_type, model = EXCLUDED.model,
			chunk_size = EXCLUDED.chunk_size, chunk_overlap = EXCLUDED.chunk_overlap,
			concurrency = EXCLUDED.concurrency, batch_size = EXCLUDED.batch_size,
			request_timeout_seconds = EXCLUDED.request_timeout_seconds,
			query_prefix = EXCLUDED.query_prefix, document_prefix = EXCLUDED.document_prefix,
			base_url = EXCLUDED.base_url, api_key_encrypted = EXCLUDED.api_key_encrypted,
			updated_at = CURRENT_TIMESTAMP, version = embedding_providers.version + 1
		RETURNING `+embeddingProviderColumns,
		organizationID, provider.Name, provider.ProviderType, provider.Model, provider.ChunkSize,
		provider.ChunkOverlap, provider.Concurrency, provider.BatchSize, provider.RequestTimeoutSeconds,
		provider.QueryPrefix, provider.DocumentPrefix, provider.BaseURL, provider.APIKeyEncrypted,
	))
	if err != nil {
		return nil, fmt.Errorf("failed to save the organization's embedding provider: %w", err)
	}
	return saved, nil
}

// DeleteForOrganization implements repositories.EmbeddingProviderRepository. It
// locks the organization like a save does: a delete between a save's read and its
// write would otherwise be undone, with the deleted API key.
func (r *EmbeddingProviderRepository) DeleteForOrganization(
	ctx context.Context, organizationID string,
) (*models.EmbeddingProvider, error) {
	deleted, err := scanEmbeddingProvider(r.db.QueryRowContext(ctx,
		`WITH locked AS MATERIALIZED (
			SELECT id FROM organizations WHERE id = $1 FOR NO KEY UPDATE
		)
		DELETE FROM embedding_providers WHERE organization_id = (SELECT id FROM locked)
		RETURNING `+embeddingProviderColumns,
		organizationID))
	if err != nil {
		return nil, mapNoRows(
			fmt.Errorf("failed to delete the organization's embedding provider: %w", err),
			repositories.ErrEmbeddingProviderNotFound,
		)
	}
	return deleted, nil
}

// GetSwitchTarget implements repositories.EmbeddingProviderRepository.
func (r *EmbeddingProviderRepository) GetSwitchTarget(
	ctx context.Context, teamID string,
) (*models.EmbeddingProvider, error) {
	provider, err := scanEmbeddingProvider(r.db.QueryRowContext(ctx,
		`SELECT `+embeddingProviderColumns+` FROM embedding_providers
		WHERE id = (SELECT provider_id FROM embedding_switches WHERE team_id = $1 AND status = 'running')`, teamID))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("failed to get the embedding provider the team is switching to: %w", err)
	}
	return provider, nil
}
