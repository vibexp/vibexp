package postgres

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/lib/pq"

	"github.com/vibexp/vibexp/internal/database"
	"github.com/vibexp/vibexp/internal/models"
	"github.com/vibexp/vibexp/internal/repositories"
)

// EmbeddingSwitchRepository implements repositories.EmbeddingSwitchRepository
// for PostgreSQL (#1756).
type EmbeddingSwitchRepository struct {
	db *database.DB
}

// NewEmbeddingSwitchRepository creates a new EmbeddingSwitchRepository.
func NewEmbeddingSwitchRepository(db *database.DB) repositories.EmbeddingSwitchRepository {
	return &EmbeddingSwitchRepository{db: db}
}

// listSwitchTeamsSQL counts the types in coverageEntityTypes, which a test checks.
const listSwitchTeamsSQL = `
	WITH org_teams AS (
		SELECT id, name, is_personal, organization_embedding_provider_id FROM teams WHERE organization_id = $1
	), documents AS (
		SELECT 'prompt' AS entity_type, p.id, p.team_id FROM prompts p
		UNION ALL SELECT 'artifact', a.id, a.team_id FROM artifacts a
		UNION ALL SELECT 'memory', m.id, m.team_id FROM memories m
		UNION ALL SELECT 'blueprint', b.id, b.team_id FROM blueprints b
		UNION ALL SELECT 'feed_item', f.id, f.team_id FROM feed_items f
	), counts AS (
		SELECT d.team_id, COUNT(*) AS total,
			COUNT(*) FILTER (WHERE NOT EXISTS (
				SELECT 1 FROM embeddings e
				WHERE e.entity_type = d.entity_type AND e.entity_id = d.id AND e.model_id = $3
			)) AS missing
		FROM documents d
		WHERE d.team_id IN (SELECT id FROM org_teams)
		GROUP BY d.team_id
	)
	SELECT t.id, t.name, t.is_personal,
		COALESCE(t.organization_embedding_provider_id = $2 AND legacy.model IS NULL, false),
		legacy.model, s.status, s.failure_reason,
		COALESCE(s.embedded_count, 0), COALESCE(s.skipped_count, 0),
		COALESCE(c.total, 0), COALESCE(c.missing, 0)
	FROM org_teams t
	LEFT JOIN LATERAL (
		SELECT ep.model FROM embedding_providers ep WHERE ep.team_id = t.id
		ORDER BY ep.is_default DESC, ep.updated_at DESC LIMIT 1
	) legacy ON true
	LEFT JOIN embedding_switches s ON s.team_id = t.id AND s.provider_id = $2
	LEFT JOIN counts c ON c.team_id = t.id
	ORDER BY lower(t.name), t.id`

// ListTeams implements repositories.EmbeddingSwitchRepository.
func (r *EmbeddingSwitchRepository) ListTeams(
	ctx context.Context, provider *models.EmbeddingProvider,
) ([]models.EmbeddingSwitchTeam, error) {
	return listSwitchTeams(ctx, r.db, provider)
}

func listSwitchTeams(
	ctx context.Context, q rowsQuerier, provider *models.EmbeddingProvider,
) ([]models.EmbeddingSwitchTeam, error) {
	rows, err := q.QueryContext(ctx, listSwitchTeamsSQL, provider.OrganizationID, provider.ID, provider.Model)
	if err != nil {
		return nil, fmt.Errorf("failed to list teams to switch: %w", err)
	}
	defer func() {
		if closeErr := rows.Close(); closeErr != nil {
			slog.Error("Failed to close switch team rows", "error", closeErr)
		}
	}()
	teams := make([]models.EmbeddingSwitchTeam, 0)
	for rows.Next() {
		var t models.EmbeddingSwitchTeam
		if scanErr := rows.Scan(&t.TeamID, &t.Name, &t.IsPersonal, &t.Switched, &t.LegacyModel, &t.Status,
			&t.FailureReason, &t.Counts.Embedded, &t.Counts.Skipped, &t.Documents, &t.Missing); scanErr != nil {
			return nil, fmt.Errorf("failed to scan team to switch: %w", scanErr)
		}
		teams = append(teams, t)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("failed to iterate teams to switch: %w", err)
	}
	return teams, nil
}

// getTeamSwitchOverSQL decides "switched" as listSwitchTeamsSQL does.
const getTeamSwitchOverSQL = `
	SELECT p.model,
		COALESCE(t.organization_embedding_provider_id = p.id, false)
			AND NOT EXISTS (SELECT 1 FROM embedding_providers own WHERE own.team_id = t.id),
		COALESCE(s.status, $2), COALESCE(s.embedded_count, 0)
	FROM teams t
	JOIN embedding_providers p ON p.organization_id = t.organization_id
	LEFT JOIN embedding_switches s ON s.team_id = t.id AND s.provider_id = p.id
	WHERE t.id = $1`

// GetForTeam implements repositories.EmbeddingSwitchRepository.
func (r *EmbeddingSwitchRepository) GetForTeam(
	ctx context.Context, teamID string,
) (*models.TeamEmbeddingSwitchOver, error) {
	var over models.TeamEmbeddingSwitchOver
	err := r.db.QueryRowContext(ctx, getTeamSwitchOverSQL, teamID, models.EmbeddingSwitchNotStarted).
		Scan(&over.Model, &over.Switched, &over.Status, &over.EmbeddedCount)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("failed to get the team's embedding switch: %w", err)
	}
	return &over, nil
}

// Start implements repositories.EmbeddingSwitchRepository. It locks the
// organization and its teams, so the provider cannot change and no team can
// be deleted between the choice of the teams and their switches.
func (r *EmbeddingSwitchRepository) Start(
	ctx context.Context, organizationID, requestedBy string, teamIDs []string,
) (*models.EmbeddingProvider, []models.EmbeddingSwitchTeam, error) {
	var provider *models.EmbeddingProvider
	var started []models.EmbeddingSwitchTeam
	err := runInTx(ctx, r.db, "embedding switch start", func(tx *sql.Tx) error {
		if err := lockOrganizationAndTeams(ctx, tx, organizationID); err != nil {
			return err
		}
		stored, err := getOrganizationEmbeddingProvider(ctx, tx, organizationID)
		if err != nil {
			return err
		}
		teams, err := listSwitchTeams(ctx, tx, stored)
		if err != nil {
			return err
		}
		provider = stored
		started, err = startableTeams(teams, teamIDs)
		if err != nil || len(started) == 0 {
			return err
		}
		return insertSwitches(ctx, tx, stored, requestedBy, started)
	})
	if err != nil {
		return nil, nil, err
	}
	return provider, started, nil
}

// startableTeams keeps the teams a start does something for, among teamIDs or
// among all when teamIDs is nil. A private workspace is never named by a
// caller, so an id of one is as unknown as any other.
func startableTeams(teams []models.EmbeddingSwitchTeam, teamIDs []string) ([]models.EmbeddingSwitchTeam, error) {
	wanted := make(map[string]bool, len(teamIDs))
	for _, id := range teamIDs {
		wanted[id] = true
	}
	started := make([]models.EmbeddingSwitchTeam, 0)
	for i := range teams {
		named := wanted[teams[i].TeamID] && !teams[i].IsPersonal
		if named {
			delete(wanted, teams[i].TeamID)
		}
		if (teamIDs == nil && teams[i].Startable()) || (named && teams[i].StartableByName()) {
			started = append(started, teams[i])
		}
	}
	if len(wanted) > 0 {
		return nil, repositories.ErrTeamNotFound
	}
	return started, nil
}

func insertSwitches(
	ctx context.Context, tx *sql.Tx, provider *models.EmbeddingProvider, requestedBy string,
	teams []models.EmbeddingSwitchTeam,
) error {
	ids := make([]string, len(teams))
	for i := range teams {
		ids[i] = teams[i].TeamID
	}
	_, err := tx.ExecContext(ctx, `
		INSERT INTO embedding_switches (team_id, organization_id, provider_id, model_id, requested_by)
		SELECT unnest($1::uuid[]), $2, $3, $4, $5
		ON CONFLICT (team_id) DO UPDATE SET
			organization_id = EXCLUDED.organization_id, provider_id = EXCLUDED.provider_id,
			model_id = EXCLUDED.model_id, requested_by = EXCLUDED.requested_by, requested_at = now(),
			status = 'pending', failure_reason = NULL, embedded_count = 0, skipped_count = 0,
			claimed_by = NULL, lease_expires_at = NULL, finished_at = NULL`,
		pq.Array(ids), provider.OrganizationID, provider.ID, provider.Model, requestedBy)
	if err != nil {
		return fmt.Errorf("failed to insert embedding switches: %w", err)
	}
	return nil
}

// Claim implements repositories.EmbeddingSwitchRepository. The partial unique
// index settles two workers that pick different teams of one organization: the
// second one fails on it and has claimed nothing.
func (r *EmbeddingSwitchRepository) Claim(
	ctx context.Context, workerID string, lease time.Duration,
) (*models.EmbeddingSwitch, error) {
	var s models.EmbeddingSwitch
	err := r.db.QueryRowContext(ctx, `
		UPDATE embedding_switches SET status = 'running', claimed_by = $1,
			lease_expires_at = now() + make_interval(secs => $2)
		WHERE team_id = (
			SELECT s.team_id FROM embedding_switches s
			WHERE (s.status = 'running' AND s.lease_expires_at < now())
				OR (s.status = 'pending' AND NOT EXISTS (
					SELECT 1 FROM embedding_switches r
					WHERE r.organization_id = s.organization_id AND r.status = 'running'))
			ORDER BY (s.status = 'running') DESC, s.requested_at, s.team_id
			LIMIT 1 FOR UPDATE SKIP LOCKED)
		RETURNING team_id, organization_id, provider_id, model_id, embedded_count,
			(SELECT is_personal FROM teams WHERE id = team_id)`,
		workerID, lease.Seconds()).Scan(&s.TeamID, &s.OrganizationID, &s.ProviderID, &s.ModelID, &s.Embedded, &s.IsPersonal)
	if errors.Is(err, sql.ErrNoRows) || uniqueViolation(err) != nil {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("failed to claim an embedding switch: %w", err)
	}
	return &s, nil
}

// Renew implements repositories.EmbeddingSwitchRepository.
func (r *EmbeddingSwitchRepository) Renew(
	ctx context.Context, teamID, workerID string, lease time.Duration, counts models.EmbeddingSwitchCounts,
) (bool, error) {
	return r.settle(ctx, "renew", `
		UPDATE embedding_switches SET lease_expires_at = now() + make_interval(secs => $3),
			embedded_count = $4, skipped_count = $5
		WHERE team_id = $1 AND claimed_by = $2 AND status = 'running'`,
		teamID, workerID, lease.Seconds(), counts.Embedded, counts.Skipped)
}

// Fail implements repositories.EmbeddingSwitchRepository.
func (r *EmbeddingSwitchRepository) Fail(
	ctx context.Context, teamID, workerID string, reason models.EmbeddingSwitchFailure,
	counts models.EmbeddingSwitchCounts,
) (bool, error) {
	return r.settle(ctx, "fail", `
		UPDATE embedding_switches SET status = 'failed', failure_reason = $3, finished_at = now(),
			embedded_count = $4, skipped_count = $5, claimed_by = NULL, lease_expires_at = NULL
		WHERE team_id = $1 AND claimed_by = $2 AND status = 'running'`,
		teamID, workerID, reason, counts.Embedded, counts.Skipped)
}

func (r *EmbeddingSwitchRepository) settle(ctx context.Context, what, query string, args ...any) (bool, error) {
	result, err := r.db.ExecContext(ctx, query, args...)
	if err != nil {
		return false, fmt.Errorf("failed to %s an embedding switch: %w", what, err)
	}
	changed, err := result.RowsAffected()
	if err != nil {
		return false, fmt.Errorf("failed to %s an embedding switch: %w", what, err)
	}
	return changed > 0, nil
}

// Complete implements repositories.EmbeddingSwitchRepository. The organization
// is locked first, like in every write of its provider, so the model cannot
// change between the check and the switch.
func (r *EmbeddingSwitchRepository) Complete(
	ctx context.Context, claimed *models.EmbeddingSwitch, workerID string, counts models.EmbeddingSwitchCounts,
) (bool, error) {
	completed := false
	err := runInTx(ctx, r.db, "embedding switch completion", func(tx *sql.Tx) error {
		err := lockOrganization(ctx, tx, claimed.OrganizationID)
		if errors.Is(err, repositories.ErrOrganizationNotFound) {
			return nil
		}
		if err != nil {
			return err
		}
		// Before the switch, like a deletion of the team does, so that the two
		// cannot deadlock. New content of the team is not held up by this lock.
		if _, err = tx.ExecContext(ctx, `SELECT 1 FROM teams WHERE id = $1 FOR NO KEY UPDATE`, claimed.TeamID); err != nil {
			return fmt.Errorf("failed to lock the team to switch: %w", err)
		}
		result, err := tx.ExecContext(ctx, `
			UPDATE embedding_switches s SET status = 'done', finished_at = now(),
				embedded_count = $3, skipped_count = $4, claimed_by = NULL, lease_expires_at = NULL
			FROM embedding_providers ep, teams t
			WHERE s.team_id = $1 AND s.claimed_by = $2 AND s.status = 'running'
				AND ep.id = s.provider_id AND ep.model = s.model_id
				AND t.id = s.team_id AND t.organization_id = ep.organization_id`,
			claimed.TeamID, workerID, counts.Embedded, counts.Skipped)
		if err != nil {
			return fmt.Errorf("failed to finish the embedding switch: %w", err)
		}
		changed, err := result.RowsAffected()
		if err != nil {
			return fmt.Errorf("failed to finish the embedding switch: %w", err)
		}
		if changed == 0 {
			return nil
		}
		completed = true
		return moveTeamToProvider(ctx, tx, claimed)
	})
	return completed && err == nil, err
}

// moveTeamToProvider makes the switched-to provider the team's only one and
// drops the vectors no search reads any more.
func moveTeamToProvider(ctx context.Context, tx *sql.Tx, claimed *models.EmbeddingSwitch) error {
	if _, err := tx.ExecContext(ctx,
		`UPDATE teams SET organization_embedding_provider_id = $2 WHERE id = $1`,
		claimed.TeamID, claimed.ProviderID); err != nil {
		return fmt.Errorf("failed to switch the team's embedding provider: %w", err)
	}
	if _, err := tx.ExecContext(ctx,
		`DELETE FROM embedding_providers WHERE team_id = $1`, claimed.TeamID); err != nil {
		return fmt.Errorf("failed to retire the team's embedding provider: %w", err)
	}
	if _, err := tx.ExecContext(ctx,
		`DELETE FROM embeddings WHERE team_id = $1 AND model_id <> $2`, claimed.TeamID, claimed.ModelID); err != nil {
		return fmt.Errorf("failed to delete the team's previous embeddings: %w", err)
	}
	return nil
}
