package postgres

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/vibexp/vibexp/internal/database"
	"github.com/vibexp/vibexp/internal/models"
	"github.com/vibexp/vibexp/internal/repositories"
)

// auditPurgeLockID is the fixed key of the Postgres advisory lock that lets
// only one replica run the audit retention purge at a time. The value is an
// arbitrary, stable application-chosen constant; it only has to be unique among
// the advisory lock ids this application uses.
const auditPurgeLockID int64 = 0x7662_6175_6470_7267 // "vbaudprg"

// InstanceAuditSettingsRepository implements
// repositories.InstanceAuditSettingsRepository for PostgreSQL.
//
// The table's primary key is `id boolean CHECK (id)`, so it holds at most one
// row and statements carry no WHERE clause and no tenancy or role predicate:
// the scope is the instance itself.
type InstanceAuditSettingsRepository struct {
	db *database.DB
}

// NewInstanceAuditSettingsRepository creates a new
// InstanceAuditSettingsRepository.
func NewInstanceAuditSettingsRepository(db *database.DB) repositories.InstanceAuditSettingsRepository {
	return &InstanceAuditSettingsRepository{db: db}
}

// instanceAuditSettingsSelect reads the singleton row;
// scanInstanceAuditSettings reads its columns in this order.
const instanceAuditSettingsSelect = `SELECT retention_weeks, capture_ip_ua,
		created_at, updated_at, updated_by, version
		FROM instance_audit_settings`

// instanceAuditSettingsUpsert creates or replaces the row in one INSERT ... ON
// CONFLICT (id). id is omitted: its default (true) is the only value the
// singleton CHECK admits.
const instanceAuditSettingsUpsert = `
	INSERT INTO instance_audit_settings (retention_weeks, capture_ip_ua, updated_by)
	VALUES ($1, $2, $3)
		ON CONFLICT (id)
		DO UPDATE SET
			retention_weeks = EXCLUDED.retention_weeks,
			capture_ip_ua = EXCLUDED.capture_ip_ua,
			updated_by = EXCLUDED.updated_by,
			updated_at = CURRENT_TIMESTAMP,
			version = instance_audit_settings.version + 1
		RETURNING created_at, updated_at, version`

func scanInstanceAuditSettings(row *sql.Row) (*models.InstanceAuditSettings, error) {
	var s models.InstanceAuditSettings
	if err := row.Scan(
		&s.RetentionWeeks, &s.CaptureIPUA,
		&s.CreatedAt, &s.UpdatedAt, &s.UpdatedBy, &s.Version,
	); err != nil {
		return nil, err
	}
	return &s, nil
}

// Get retrieves the stored settings, or ErrInstanceAuditSettingsNotFound when
// none are stored.
func (r *InstanceAuditSettingsRepository) Get(ctx context.Context) (*models.InstanceAuditSettings, error) {
	s, err := scanInstanceAuditSettings(r.db.QueryRowContext(ctx, instanceAuditSettingsSelect))
	if err != nil {
		return nil, mapNoRows(
			fmt.Errorf("failed to get instance audit settings: %w", err),
			repositories.ErrInstanceAuditSettingsNotFound,
		)
	}

	return s, nil
}

// instanceAuditSettingsSubject names the table's contents in errors and logs.
const instanceAuditSettingsSubject = "instance audit settings"

// UpsertAudited creates or replaces the stored settings and appends the audit
// entry audit builds, in one transaction. A non-nil expectedVersion is checked
// against the row read under the lock (see checkSingletonVersion).
func (r *InstanceAuditSettingsRepository) UpsertAudited(
	ctx context.Context, s *models.InstanceAuditSettings, expectedVersion *int64,
	audit repositories.InstanceAuditSettingsAuditFunc,
) error {
	return r.inAuditedTx(ctx, "upsert", func(tx *sql.Tx, before *models.InstanceAuditSettings) (bool, error) {
		var storedVersion *int64
		if before != nil {
			storedVersion = &before.Version
		}
		if err := checkSingletonVersion(expectedVersion, storedVersion); err != nil {
			return false, err
		}
		err := tx.QueryRowContext(ctx, instanceAuditSettingsUpsert, s.RetentionWeeks, s.CaptureIPUA, s.UpdatedBy).
			Scan(&s.CreatedAt, &s.UpdatedAt, &s.Version)
		if err != nil {
			return false, fmt.Errorf("failed to upsert instance audit settings: %w", err)
		}
		return true, appendBuiltSingletonAudit[models.InstanceAuditSettings](
			ctx, tx, instanceAuditSettingsSubject, audit, before, s)
	})
}

// DeleteAudited removes the stored settings and appends the audit entry audit
// builds, in one transaction. With no row stored it writes nothing.
func (r *InstanceAuditSettingsRepository) DeleteAudited(
	ctx context.Context, audit repositories.InstanceAuditSettingsAuditFunc,
) (bool, error) {
	var deleted bool
	err := r.inAuditedTx(ctx, "delete", func(tx *sql.Tx, before *models.InstanceAuditSettings) (bool, error) {
		if before == nil {
			return false, nil
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM instance_audit_settings`); err != nil {
			return false, fmt.Errorf("failed to delete instance audit settings: %w", err)
		}
		deleted = true
		return true, appendBuiltSingletonAudit[models.InstanceAuditSettings](
			ctx, tx, instanceAuditSettingsSubject, audit, before, nil)
	})
	return deleted, err
}

// instanceAuditSettingsWriteLock serializes audited writes; see
// runAuditedSingletonTx for why it is a table lock.
const instanceAuditSettingsWriteLock = `LOCK TABLE instance_audit_settings IN SHARE ROW EXCLUSIVE MODE`

// inAuditedTx runs change under the table's write lock with the current row;
// see runAuditedSingletonTx.
func (r *InstanceAuditSettingsRepository) inAuditedTx(
	ctx context.Context, op string,
	change func(tx *sql.Tx, before *models.InstanceAuditSettings) (bool, error),
) error {
	return runAuditedSingletonTx(ctx, r.db, instanceAuditSettingsSubject, op, instanceAuditSettingsWriteLock,
		func(tx *sql.Tx) (*models.InstanceAuditSettings, error) {
			return scanInstanceAuditSettings(tx.QueryRowContext(ctx, instanceAuditSettingsSelect))
		}, change)
}

// TryPurgeLock takes the audit purge's advisory lock without blocking; see
// tryAdvisoryLock.
func (r *InstanceAuditSettingsRepository) TryPurgeLock(
	ctx context.Context,
) (acquired bool, release func() error, err error) {
	return tryAdvisoryLock(ctx, r.db, auditPurgeLockID, "audit purge")
}
