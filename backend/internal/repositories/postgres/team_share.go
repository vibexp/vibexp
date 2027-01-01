package postgres

import (
	"context"
	"database/sql"
	"fmt"
	"log/slog"
	"slices"

	"github.com/lib/pq"

	"github.com/vibexp/vibexp/internal/database"
	"github.com/vibexp/vibexp/internal/models"
	"github.com/vibexp/vibexp/internal/repositories"
)

// TeamShareRepository implements repositories.TeamShareRepository for PostgreSQL (#1705).
type TeamShareRepository struct {
	db *database.DB
}

var _ repositories.TeamShareRepository = (*TeamShareRepository)(nil)

// NewTeamShareRepository creates a new TeamShareRepository.
func NewTeamShareRepository(db *database.DB) repositories.TeamShareRepository {
	return &TeamShareRepository{db: db}
}

// GetForTeam implements repositories.TeamShareRepository.
func (r *TeamShareRepository) GetForTeam(
	ctx context.Context, organizationID, teamID string,
) (*models.TeamSharing, error) {
	var isPersonal bool
	err := r.db.QueryRowContext(ctx,
		`SELECT is_personal FROM teams WHERE id = $1 AND organization_id = $2`,
		teamID, organizationID,
	).Scan(&isPersonal)
	if err != nil {
		return nil, mapNoRows(fmt.Errorf("failed to look up team for sharing: %w", err), repositories.ErrTeamNotFound)
	}
	if isPersonal {
		return nil, repositories.ErrTeamNotFound
	}
	sharing, err := readTeamSharing(ctx, r.db, organizationID, teamID)
	if err != nil {
		return nil, err
	}
	return &sharing, nil
}

// HasReadAccess implements repositories.TeamShareRepository (#1706).
// Uses the canonical share-reader EXISTS predicate from sql.go (#1707), scoped
// to organizationID and an active organization membership.
func (r *TeamShareRepository) HasReadAccess(
	ctx context.Context, organizationID, sourceTeamID, userID string,
) (bool, error) {
	var allowed bool
	err := r.db.QueryRowContext(ctx, `
		SELECT COALESCE((
			SELECT EXISTS (
				SELECT 1 FROM team_shares ts
				JOIN teams st ON st.id = ts.source_team_id AND NOT st.is_personal
				JOIN organizations so ON so.id = ts.organization_id AND so.status <> 'suspended'
				JOIN team_members stm ON stm.organization_id = ts.organization_id
				  AND (ts.target_team_id IS NULL OR stm.team_id = ts.target_team_id)
				WHERE ts.source_team_id = t.id AND stm.user_id = $3
			)
			FROM teams t
			JOIN organization_members om
			  ON om.organization_id = t.organization_id
			 AND om.user_id = $3
			 AND om.removed_at IS NULL
			WHERE t.id = $2 AND t.organization_id = $1
		), false)`,
		organizationID, sourceTeamID, userID,
	).Scan(&allowed)
	if err != nil {
		return false, fmt.Errorf("failed to check team share read access: %w", err)
	}
	return allowed, nil
}

// ListSharedSourceTeamIDs implements repositories.TeamShareRepository (#1709).
// Returns distinct non-personal source team IDs shared with targetTeamID within
// the same non-suspended organization (both "all teams" and "selected" shares),
// never including targetTeamID itself. When credentialOrgID is non-nil,
// targetTeamID must belong to that organization or no shared teams are returned.
func (r *TeamShareRepository) ListSharedSourceTeamIDs(
	ctx context.Context, targetTeamID string, credentialOrgID *string,
) ([]string, error) {
	var orgArg any
	if credentialOrgID != nil {
		orgArg = *credentialOrgID
	}
	rows, err := r.db.QueryContext(ctx, `
		SELECT DISTINCT ts.source_team_id::text
		FROM team_shares ts
		JOIN teams target_team ON target_team.id = $1::uuid
		JOIN organizations org ON org.id = target_team.organization_id
		JOIN teams source_team ON source_team.id = ts.source_team_id
		WHERE ts.organization_id = target_team.organization_id
		  AND org.status <> $2
		  AND ($3::uuid IS NULL OR target_team.organization_id = $3::uuid)
		  AND source_team.organization_id = target_team.organization_id
		  AND source_team.is_personal = FALSE
		  AND ts.source_team_id <> target_team.id
		  AND (ts.target_team_id = target_team.id OR ts.target_team_id IS NULL)
		ORDER BY ts.source_team_id::text ASC`,
		targetTeamID, models.OrganizationStatusSuspended, orgArg,
	)
	if err != nil {
		return nil, fmt.Errorf("failed to list shared source teams: %w", err)
	}
	defer func() {
		if closeErr := rows.Close(); closeErr != nil {
			slog.Error("Failed to close shared source team rows", "error", closeErr)
		}
	}()

	ids := []string{}
	for rows.Next() {
		var id string
		if scanErr := rows.Scan(&id); scanErr != nil {
			return nil, fmt.Errorf("failed to scan shared source team id: %w", scanErr)
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("error iterating shared source teams: %w", err)
	}
	return ids, nil
}

// ListSharedSourceTeams implements repositories.TeamShareRepository (#1711).
// Returns active, non-personal teams shared with targetTeamID within the same
// non-suspended organization (both "all teams" and "selected" shares),
// excluding targetTeamID itself, ordered by name then id.
func (r *TeamShareRepository) ListSharedSourceTeams(
	ctx context.Context, targetTeamID string, credentialOrgID *string,
) ([]models.SharedTeamRef, error) {
	var orgArg any
	if credentialOrgID != nil {
		orgArg = *credentialOrgID
	}
	rows, err := r.db.QueryContext(ctx, `
		SELECT DISTINCT source_team.id::text, source_team.name, source_team.slug
		FROM team_shares ts
		JOIN teams target_team ON target_team.id = $1::uuid
		JOIN organizations org ON org.id = target_team.organization_id
		JOIN teams source_team ON source_team.id = ts.source_team_id
		WHERE ts.organization_id = target_team.organization_id
		  AND org.status <> $2
		  AND ($3::uuid IS NULL OR target_team.organization_id = $3::uuid)
		  AND source_team.organization_id = target_team.organization_id
		  AND source_team.is_personal = FALSE
		  AND ts.source_team_id <> target_team.id
		  AND (ts.target_team_id = target_team.id OR ts.target_team_id IS NULL)
		ORDER BY source_team.name ASC, source_team.id::text ASC`,
		targetTeamID, models.OrganizationStatusSuspended, orgArg,
	)
	if err != nil {
		return nil, fmt.Errorf("failed to list shared source teams: %w", err)
	}
	defer func() {
		if closeErr := rows.Close(); closeErr != nil {
			slog.Error("Failed to close shared source team rows", "error", closeErr)
		}
	}()

	teams := make([]models.SharedTeamRef, 0)
	for rows.Next() {
		var ref models.SharedTeamRef
		if scanErr := rows.Scan(&ref.ID, &ref.Name, &ref.Slug); scanErr != nil {
			return nil, fmt.Errorf("failed to scan shared source team: %w", scanErr)
		}
		teams = append(teams, ref)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("error iterating shared source teams: %w", err)
	}
	return teams, nil
}

// Static queries for ListSharedWithUser (#1708). Both use the canonical
// member-exclusion and share-reader EXISTS predicates from sql.go, scoped to
// active organizations and active organization memberships.
const (
	listSharedTeamsCountQuery = `
		SELECT COUNT(*)
		FROM teams t
		JOIN organizations o ON o.id = t.organization_id AND o.status = 'active'
		JOIN organization_members om
		  ON om.organization_id = t.organization_id
		 AND om.user_id = $1
		 AND om.removed_at IS NULL
		WHERE ($2::uuid IS NULL OR t.organization_id = $2)
		  AND NOT EXISTS (SELECT 1 FROM team_members WHERE team_id = t.id AND user_id = $1)
		  AND EXISTS (
			SELECT 1 FROM team_shares ts
			JOIN teams st ON st.id = ts.source_team_id AND NOT st.is_personal
			JOIN organizations so ON so.id = ts.organization_id AND so.status <> 'suspended'
			JOIN team_members stm ON stm.organization_id = ts.organization_id
			  AND (ts.target_team_id IS NULL OR stm.team_id = ts.target_team_id)
			WHERE ts.source_team_id = t.id AND stm.user_id = $1
		  )`

	listSharedTeamsQuery = `
		SELECT t.id, t.organization_id, t.owner_id, t.name, t.slug, t.description, t.is_personal,
		       t.created_at, t.updated_at
		FROM teams t
		JOIN organizations o ON o.id = t.organization_id AND o.status = 'active'
		JOIN organization_members om
		  ON om.organization_id = t.organization_id
		 AND om.user_id = $1
		 AND om.removed_at IS NULL
		WHERE ($2::uuid IS NULL OR t.organization_id = $2)
		  AND NOT EXISTS (SELECT 1 FROM team_members WHERE team_id = t.id AND user_id = $1)
		  AND EXISTS (
			SELECT 1 FROM team_shares ts
			JOIN teams st ON st.id = ts.source_team_id AND NOT st.is_personal
			JOIN organizations so ON so.id = ts.organization_id AND so.status <> 'suspended'
			JOIN team_members stm ON stm.organization_id = ts.organization_id
			  AND (ts.target_team_id IS NULL OR stm.team_id = ts.target_team_id)
			WHERE ts.source_team_id = t.id AND stm.user_id = $1
		  )
		ORDER BY t.created_at DESC, t.id ASC
		LIMIT $3 OFFSET $4`
)

// ListSharedWithUser implements repositories.TeamShareRepository (#1708).
func (r *TeamShareRepository) ListSharedWithUser(
	ctx context.Context, userID, organizationID string, limit, offset int,
) ([]models.Team, int, error) {
	organization := nullableID(organizationID)

	var totalCount int
	if err := r.db.QueryRowContext(ctx, listSharedTeamsCountQuery, userID, organization).Scan(&totalCount); err != nil {
		return nil, 0, fmt.Errorf("failed to count shared teams: %w", err)
	}
	if totalCount == 0 || limit <= 0 {
		return []models.Team{}, totalCount, nil
	}

	teams, err := queryRows(ctx, r.db, "shared teams", scanSharedTeamRow,
		listSharedTeamsQuery, userID, organization, limit, offset)
	if err != nil {
		return nil, 0, err
	}
	return teams, totalCount, nil
}

func scanSharedTeamRow(rows *sql.Rows) (models.Team, error) {
	var team models.Team
	err := rows.Scan(
		&team.ID, &team.OrganizationID, &team.OwnerID, &team.Name, &team.Slug,
		&team.Description, &team.IsPersonal, &team.CreatedAt, &team.UpdatedAt,
	)
	return team, err
}

// Replace implements repositories.TeamShareRepository.
//
// Locks the organization and its teams in the same order as MoveTeam and the
// embedding switch-over repositories (organizations FOR NO KEY UPDATE, then
// teams ORDER BY id FOR KEY SHARE) so concurrent moves, team deletions, and
// embedding provider changes cannot race with validation.
func (r *TeamShareRepository) Replace(
	ctx context.Context, organizationID, teamID, actorUserID string,
	mode models.TeamSharingMode, targetTeamIDs []string,
) (*models.TeamSharingChange, error) {
	var change models.TeamSharingChange
	err := runInTx(ctx, r.db, "team sharing replace", func(tx *sql.Tx) error {
		var txErr error
		change, txErr = replaceTeamSharesTx(ctx, tx, organizationID, teamID, actorUserID, mode, targetTeamIDs)
		return txErr
	})
	if err != nil {
		return nil, err
	}
	return &change, nil
}

func replaceTeamSharesTx(
	ctx context.Context, tx *sql.Tx, organizationID, teamID, actorUserID string,
	mode models.TeamSharingMode, targetTeamIDs []string,
) (models.TeamSharingChange, error) {
	if err := lockOrganizationAndTeams(ctx, tx, organizationID); err != nil {
		return models.TeamSharingChange{}, err
	}
	sourceName, err := loadShareSourceTeam(ctx, tx, organizationID, teamID)
	if err != nil {
		return models.TeamSharingChange{}, err
	}
	normalizedTargets, err := validateShareTargets(ctx, tx, organizationID, teamID, mode, targetTeamIDs)
	if err != nil {
		return models.TeamSharingChange{}, err
	}
	if err = checkNoLegacyEmbeddingProviders(ctx, tx, organizationID, teamID, mode, normalizedTargets); err != nil {
		return models.TeamSharingChange{}, err
	}
	previous, err := readTeamSharing(ctx, tx, organizationID, teamID)
	if err != nil {
		return models.TeamSharingChange{}, err
	}
	current := models.TeamSharing{
		TeamID:        teamID,
		Mode:          mode,
		TargetTeamIDs: models.JSONArray[string](normalizedTargets),
	}
	changed := previous.Mode != current.Mode || !slices.Equal(previous.TargetTeamIDs, current.TargetTeamIDs)
	if changed {
		if err = writeTeamShares(ctx, tx, organizationID, teamID, actorUserID, mode, normalizedTargets); err != nil {
			return models.TeamSharingChange{}, err
		}
	}
	return models.TeamSharingChange{
		SourceTeamName: sourceName,
		Previous:       previous,
		Current:        current,
		Changed:        changed,
	}, nil
}

func loadShareSourceTeam(ctx context.Context, q rowQuerier, organizationID, teamID string) (string, error) {
	var name string
	var isPersonal bool
	err := q.QueryRowContext(ctx,
		`SELECT name, is_personal FROM teams WHERE id = $1 AND organization_id = $2`,
		teamID, organizationID,
	).Scan(&name, &isPersonal)
	if err != nil {
		return "", mapNoRows(fmt.Errorf("failed to look up source team for sharing: %w", err), repositories.ErrTeamNotFound)
	}
	if isPersonal {
		return "", repositories.ErrTeamSharePersonalSource
	}
	return name, nil
}

func validateShareTargets(
	ctx context.Context, q rowsQuerier, organizationID, teamID string,
	mode models.TeamSharingMode, targetTeamIDs []string,
) ([]string, error) {
	if mode != models.TeamSharingModeSelected {
		return []string{}, nil
	}
	if len(targetTeamIDs) == 0 {
		return nil, repositories.ErrTeamShareTargetsRequired
	}
	sorted := slices.Clone(targetTeamIDs)
	slices.Sort(sorted)
	sorted = slices.Compact(sorted)
	for _, targetID := range sorted {
		if targetID == teamID {
			return nil, repositories.ErrTeamShareSelfTarget
		}
	}
	rows, err := q.QueryContext(ctx,
		`SELECT id, is_personal FROM teams WHERE organization_id = $1 AND id = ANY($2::uuid[])`,
		organizationID, pq.Array(sorted),
	)
	if err != nil {
		return nil, fmt.Errorf("failed to validate target teams for sharing: %w", err)
	}
	defer func() {
		if closeErr := rows.Close(); closeErr != nil {
			slog.Error("Failed to close target team rows", "error", closeErr)
		}
	}()

	found := 0
	for rows.Next() {
		var id string
		var isPersonal bool
		if scanErr := rows.Scan(&id, &isPersonal); scanErr != nil {
			return nil, fmt.Errorf("failed to scan target team for sharing: %w", scanErr)
		}
		if isPersonal {
			return nil, repositories.ErrTeamSharePersonalTarget
		}
		found++
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("error iterating target teams for sharing: %w", err)
	}
	if found != len(sorted) {
		return nil, repositories.ErrTeamShareTargetNotFound
	}
	return sorted, nil
}

// checkNoLegacyEmbeddingProviders enforces the embedding switch-over gate (#1705):
// enabling or updating sharing (all or selected) is refused while the source
// team or any receiving team still has a legacy team-level embedding provider.
// Organizations on the organization embedding provider (#1756) and keyword-only
// organizations (no embedding provider configured) pass.
func checkNoLegacyEmbeddingProviders(
	ctx context.Context, q rowQuerier, organizationID, teamID string,
	mode models.TeamSharingMode, targetTeamIDs []string,
) error {
	if mode == models.TeamSharingModeOff {
		return nil
	}
	var hasLegacy bool
	var err error
	if mode == models.TeamSharingModeAll {
		err = q.QueryRowContext(ctx, `
			SELECT EXISTS (
				SELECT 1 FROM embedding_providers ep
				JOIN teams t ON t.id = ep.team_id
				WHERE t.organization_id = $1
			)`, organizationID).Scan(&hasLegacy)
	} else {
		participating := make([]string, 0, 1+len(targetTeamIDs))
		participating = append(participating, teamID)
		participating = append(participating, targetTeamIDs...)
		err = q.QueryRowContext(ctx, `
			SELECT EXISTS (
				SELECT 1 FROM embedding_providers ep
				WHERE ep.team_id = ANY($1::uuid[])
			)`, pq.Array(participating)).Scan(&hasLegacy)
	}
	if err != nil {
		return fmt.Errorf("failed to check legacy team embedding providers: %w", err)
	}
	if hasLegacy {
		return repositories.ErrTeamShareLegacyEmbeddingProvider
	}
	return nil
}

func readTeamSharing(ctx context.Context, q rowsQuerier, organizationID, teamID string) (models.TeamSharing, error) {
	rows, err := q.QueryContext(ctx, `
		SELECT target_team_id
		FROM team_shares
		WHERE organization_id = $1 AND source_team_id = $2
		ORDER BY target_team_id ASC NULLS FIRST`,
		organizationID, teamID,
	)
	if err != nil {
		return models.TeamSharing{}, fmt.Errorf("failed to read team shares: %w", err)
	}
	defer func() {
		if closeErr := rows.Close(); closeErr != nil {
			slog.Error("Failed to close team share rows", "error", closeErr)
		}
	}()

	sharing := models.TeamSharing{
		TeamID:        teamID,
		Mode:          models.TeamSharingModeOff,
		TargetTeamIDs: models.JSONArray[string]{},
	}
	for rows.Next() {
		var target sql.NullString
		if scanErr := rows.Scan(&target); scanErr != nil {
			return models.TeamSharing{}, fmt.Errorf("failed to scan team share row: %w", scanErr)
		}
		if !target.Valid {
			sharing.Mode = models.TeamSharingModeAll
			sharing.TargetTeamIDs = models.JSONArray[string]{}
			continue
		}
		if sharing.Mode != models.TeamSharingModeAll {
			sharing.Mode = models.TeamSharingModeSelected
			sharing.TargetTeamIDs = append(sharing.TargetTeamIDs, target.String)
		}
	}
	if err := rows.Err(); err != nil {
		return models.TeamSharing{}, fmt.Errorf("error iterating team share rows: %w", err)
	}
	return sharing, nil
}

func writeTeamShares(
	ctx context.Context, tx *sql.Tx, organizationID, teamID, actorUserID string,
	mode models.TeamSharingMode, targetTeamIDs []string,
) error {
	if _, err := tx.ExecContext(ctx,
		`DELETE FROM team_shares WHERE organization_id = $1 AND source_team_id = $2`,
		organizationID, teamID,
	); err != nil {
		return fmt.Errorf("failed to clear existing team shares: %w", err)
	}
	switch mode {
	case models.TeamSharingModeOff:
		return nil
	case models.TeamSharingModeAll:
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO team_shares (organization_id, source_team_id, target_team_id, created_by)
			VALUES ($1, $2, NULL, NULLIF($3, '')::uuid)`,
			organizationID, teamID, actorUserID,
		); err != nil {
			return fmt.Errorf("failed to insert organization-wide team share: %w", err)
		}
	case models.TeamSharingModeSelected:
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO team_shares (organization_id, source_team_id, target_team_id, created_by)
			SELECT $1, $2, target_id, NULLIF($4, '')::uuid
			FROM unnest($3::uuid[]) AS target_id`,
			organizationID, teamID, pq.Array(targetTeamIDs), actorUserID,
		); err != nil {
			return fmt.Errorf("failed to insert selected team shares: %w", err)
		}
	default:
		return fmt.Errorf("unsupported team sharing mode %q", mode)
	}
	return nil
}
