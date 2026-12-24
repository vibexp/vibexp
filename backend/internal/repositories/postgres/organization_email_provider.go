package postgres

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/vibexp/vibexp/internal/database"
	"github.com/vibexp/vibexp/internal/models"
	"github.com/vibexp/vibexp/internal/repositories"
)

// OrganizationEmailProviderRepository implements
// repositories.OrganizationEmailProviderRepository for PostgreSQL. Every
// statement is keyed on organization_id, the primary key.
type OrganizationEmailProviderRepository struct {
	db *database.DB
}

// NewOrganizationEmailProviderRepository creates an
// OrganizationEmailProviderRepository.
func NewOrganizationEmailProviderRepository(db *database.DB) repositories.OrganizationEmailProviderRepository {
	return &OrganizationEmailProviderRepository{db: db}
}

// Get implements repositories.OrganizationEmailProviderRepository.
func (r *OrganizationEmailProviderRepository) Get(
	ctx context.Context, organizationID string,
) (*models.OrganizationEmailProvider, error) {
	var p models.OrganizationEmailProvider
	err := r.db.QueryRowContext(ctx, `
		SELECT organization_id, provider_type, settings, secret_encrypted, from_address, from_name, reply_to,
			last_success_at, last_error, last_error_at, created_at, updated_at, version
		FROM organization_email_providers
		WHERE organization_id = $1`, organizationID,
	).Scan(
		&p.OrganizationID, &p.ProviderType, &p.Settings, &p.SecretEncrypted, &p.FromAddress, &p.FromName, &p.ReplyTo,
		&p.LastSuccessAt, &p.LastError, &p.LastErrorAt, &p.CreatedAt, &p.UpdatedAt, &p.Version,
	)
	if err != nil {
		return nil, mapNoRows(
			fmt.Errorf("failed to get organization email provider: %w", err),
			repositories.ErrOrganizationEmailProviderNotFound,
		)
	}
	return &p, nil
}

// Upsert implements repositories.OrganizationEmailProviderRepository.
func (r *OrganizationEmailProviderRepository) Upsert(
	ctx context.Context, p *models.OrganizationEmailProvider,
) error {
	// The column default does not apply to a column the statement names, and
	// SendGrid has no settings at all.
	if len(p.Settings) == 0 {
		p.Settings = json.RawMessage(`{}`)
	}
	err := r.db.QueryRowContext(ctx, `
		INSERT INTO organization_email_providers
			(organization_id, provider_type, settings, secret_encrypted, from_address, from_name, reply_to)
		VALUES ($1, $2, $3, $4, $5, $6, $7)
		ON CONFLICT (organization_id) DO UPDATE SET
			provider_type = EXCLUDED.provider_type,
			settings = EXCLUDED.settings,
			secret_encrypted = EXCLUDED.secret_encrypted,
			from_address = EXCLUDED.from_address,
			from_name = EXCLUDED.from_name,
			reply_to = EXCLUDED.reply_to,
			updated_at = CURRENT_TIMESTAMP,
			version = organization_email_providers.version + 1
		RETURNING last_success_at, last_error, last_error_at, created_at, updated_at, version`,
		p.OrganizationID, p.ProviderType, p.Settings, p.SecretEncrypted, p.FromAddress, p.FromName, p.ReplyTo,
	).Scan(&p.LastSuccessAt, &p.LastError, &p.LastErrorAt, &p.CreatedAt, &p.UpdatedAt, &p.Version)
	if err != nil {
		return fmt.Errorf("failed to upsert organization email provider: %w", err)
	}
	return nil
}

// Delete implements repositories.OrganizationEmailProviderRepository.
func (r *OrganizationEmailProviderRepository) Delete(ctx context.Context, organizationID string) error {
	result, err := r.db.ExecContext(ctx,
		`DELETE FROM organization_email_providers WHERE organization_id = $1`, organizationID)
	if err != nil {
		return fmt.Errorf("failed to delete organization email provider: %w", err)
	}
	rows, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("failed to get rows affected: %w", err)
	}
	if rows == 0 {
		return repositories.ErrOrganizationEmailProviderNotFound
	}
	return nil
}

// RecordSendResult implements repositories.OrganizationEmailProviderRepository.
// It writes the health columns only, so it cannot undo a save that happened
// while the message was being sent.
func (r *OrganizationEmailProviderRepository) RecordSendResult(
	ctx context.Context, organizationID string, sendErr error, at time.Time,
) error {
	query := `UPDATE organization_email_providers SET last_success_at = $2 WHERE organization_id = $1`
	args := []any{organizationID, at}
	if sendErr != nil {
		query = `UPDATE organization_email_providers SET last_error = $2, last_error_at = $3 WHERE organization_id = $1`
		args = []any{organizationID, sendErr.Error(), at}
	}
	if _, err := r.db.ExecContext(ctx, query, args...); err != nil {
		return fmt.Errorf("failed to record organization email provider send result: %w", err)
	}
	return nil
}
