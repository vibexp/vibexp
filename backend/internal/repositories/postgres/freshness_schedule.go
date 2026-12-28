package postgres

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/vibexp/vibexp/internal/database"
	"github.com/vibexp/vibexp/internal/models"
	"github.com/vibexp/vibexp/internal/repositories"
)

// FreshnessScheduleRepository implements repositories.FreshnessScheduleRepository
// for PostgreSQL.
type FreshnessScheduleRepository struct {
	db *database.DB
}

var _ repositories.FreshnessScheduleRepository = (*FreshnessScheduleRepository)(nil)

// NewFreshnessScheduleRepository creates the repository.
func NewFreshnessScheduleRepository(db *database.DB) *FreshnessScheduleRepository {
	return &FreshnessScheduleRepository{db: db}
}

// freshnessTeamNeedsSchedule is the condition documented on
// repositories.FreshnessScheduleRepository, for a team row t.
const freshnessTeamNeedsSchedule = `(
	EXISTS (SELECT 1 FROM freshness_rules fr WHERE fr.team_id = t.id)
	OR EXISTS (
		SELECT 1 FROM organization_freshness_rules ofr
		WHERE ofr.organization_id = t.organization_id
			AND (ofr.team_id IS NULL OR ofr.team_id = t.id)
	)
	OR EXISTS (SELECT 1 FROM resource_freshness rf WHERE rf.team_id = t.id)
)`

// freshnessScheduleScope limits a statement to one team ($2), to the teams of
// one organization ($3), or, with both NULL, not at all.
const freshnessScheduleScope = `($2::uuid IS NULL OR t.id = $2::uuid)
	AND ($3::uuid IS NULL OR t.organization_id = $3::uuid)`

// upsertFreshnessSchedulesSQL writes the schedules in the scope. The
// precedence in "wanted" is that of models.ResolveSettingSource; an integration
// test compares the two.
//
// $6 forces a write for teams whose schedule is right already, to make them due.
// The next runs of one statement are 10 seconds apart and wrap after an hour.
// Without $6 only wrong rows are counted, so one repaired team does not wait
// behind healthy ones. LEAST keeps an earlier next run.
const upsertFreshnessSchedulesSQL = `
	WITH wanted AS (
		SELECT t.id AS team_id, COALESCE(ts.interval_seconds, os.interval_seconds, $4::integer) AS interval_seconds
		FROM teams t
		JOIN organizations o ON o.id = t.organization_id
		LEFT JOIN team_freshness_settings ts
			ON ts.team_id = t.id AND (o.allow_team_overrides -> $5::text) = 'true'::jsonb
		LEFT JOIN organization_freshness_settings os ON os.organization_id = t.organization_id
		WHERE ` + freshnessScheduleScope + ` AND ` + freshnessTeamNeedsSchedule + `
	), changed AS (
		SELECT w.team_id, w.interval_seconds, row_number() OVER (ORDER BY w.team_id) - 1 AS position
		FROM wanted w
		LEFT JOIN schedules s ON s.team_id = w.team_id AND s.job_type = $1
		WHERE $6::boolean OR s.id IS NULL OR s.interval_seconds <> w.interval_seconds
	)
	INSERT INTO schedules (team_id, job_type, interval_seconds, next_run_at)
	SELECT team_id, $1, interval_seconds, now() + make_interval(secs => (position * 10) % 3600)
	FROM changed
	ORDER BY team_id
	ON CONFLICT (team_id, job_type) DO UPDATE SET
		interval_seconds = EXCLUDED.interval_seconds,
		next_run_at = LEAST(schedules.next_run_at, EXCLUDED.next_run_at),
		updated_at = now()`

const deleteFreshnessSchedulesSQL = `
	DELETE FROM schedules s
	USING teams t
	WHERE s.job_type = $1 AND t.id = s.team_id
		AND ` + freshnessScheduleScope + ` AND NOT ` + freshnessTeamNeedsSchedule

// sqlExecer is the ExecContext half shared by *sql.DB and *sql.Tx.
type sqlExecer interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
}

// freshnessScheduleSync is the scope of one sync: one team, the teams of one
// organization, or every team when both ids are nil. makeDue is $6 of
// upsertFreshnessSchedulesSQL.
type freshnessScheduleSync struct {
	teamID, organizationID *string
	makeDue                bool
}

func (s freshnessScheduleSync) run(ctx context.Context, q sqlExecer) (written, removed int64, err error) {
	written, err = execRowsAffected(ctx, q, upsertFreshnessSchedulesSQL,
		models.JobTypeFreshnessEvaluate, s.teamID, s.organizationID,
		models.DefaultFreshnessIntervalSeconds, string(models.OrganizationSettingGroupFreshness), s.makeDue)
	if err != nil {
		return 0, 0, fmt.Errorf("failed to write freshness schedules: %w", err)
	}
	removed, err = execRowsAffected(ctx, q, deleteFreshnessSchedulesSQL,
		models.JobTypeFreshnessEvaluate, s.teamID, s.organizationID)
	if err != nil {
		return 0, 0, fmt.Errorf("failed to remove freshness schedules: %w", err)
	}
	return written, removed, nil
}

func execRowsAffected(ctx context.Context, q sqlExecer, query string, args ...any) (int64, error) {
	res, err := q.ExecContext(ctx, query, args...)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// syncOrganizationFreshnessSchedules makes the organization's teams due, spread
// out, inside the transaction of the change that calls for it. The caller holds
// lockOrganizationTeams.
func syncOrganizationFreshnessSchedules(ctx context.Context, tx *sql.Tx, organizationID string) error {
	_, _, err := freshnessScheduleSync{organizationID: &organizationID, makeDue: true}.run(ctx, tx)
	return err
}

// SyncTeam implements repositories.FreshnessScheduleRepository.
func (r *FreshnessScheduleRepository) SyncTeam(ctx context.Context, teamID string) error {
	_, _, err := freshnessScheduleSync{teamID: &teamID, makeDue: true}.run(ctx, r.db)
	return err
}

// SyncAll implements repositories.FreshnessScheduleRepository.
func (r *FreshnessScheduleRepository) SyncAll(ctx context.Context) (written, removed int64, err error) {
	return freshnessScheduleSync{}.run(ctx, r.db)
}
