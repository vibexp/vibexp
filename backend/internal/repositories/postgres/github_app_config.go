package postgres

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"strings"

	"github.com/vibexp/vibexp/internal/database"
	"github.com/vibexp/vibexp/internal/models"
	"github.com/vibexp/vibexp/internal/repositories"
)

// GitHubAppConfigRepository implements repositories.GitHubAppConfigRepository for PostgreSQL.
type GitHubAppConfigRepository struct {
	db *database.DB
}

// NewGitHubAppConfigRepository creates a new GitHubAppConfigRepository.
func NewGitHubAppConfigRepository(db *database.DB) repositories.GitHubAppConfigRepository {
	return &GitHubAppConfigRepository{db: db}
}

// githubAppConfigColumns is the full projection, shared by every read so a
// column added to one query can never be forgotten in another.
const githubAppConfigColumns = `id, COALESCE(team_id::text, ''), COALESCE(organization_id::text, ''),
	user_id, app_id, app_slug, client_id,
	private_key_encrypted, client_secret_encrypted, webhook_secret_encrypted,
	webhook_token, created_at, updated_at, version`

const getGitHubAppConfigByOrganizationQuery = `SELECT ` + githubAppConfigColumns + `
	FROM github_app_configs
	WHERE organization_id = $1`

// scanGitHubAppConfig reads one row in githubAppConfigColumns order.
func scanGitHubAppConfig(row rowScanner) (*models.GitHubAppConfig, error) {
	var config models.GitHubAppConfig
	err := row.Scan(
		&config.ID, &config.TeamID, &config.OrganizationID, &config.UserID, &config.AppID, &config.AppSlug,
		&config.ClientID, &config.PrivateKeyEncrypted, &config.ClientSecretEncrypted,
		&config.WebhookSecretEncrypted, &config.WebhookToken,
		&config.CreatedAt, &config.UpdatedAt, &config.Version,
	)
	if err != nil {
		return nil, err
	}
	return &config, nil
}

// mapGitHubAppConfigUniqueViolation translates a Postgres unique violation into
// the matching domain sentinel. It dispatches on the CONSTRAINT NAME, not on the
// message text, so a Postgres locale or wording change cannot silently reroute a
// 409 into a 500.
func mapGitHubAppConfigUniqueViolation(err error) error {
	pqErr := uniqueViolation(err)
	if pqErr == nil {
		return err
	}

	switch {
	case strings.Contains(pqErr.Constraint, "unique_github_app_id"):
		return repositories.ErrGitHubAppAlreadyRegistered
	case strings.Contains(pqErr.Constraint, "unique_team_github_app"),
		strings.Contains(pqErr.Constraint, "unique_organization_github_app"):
		return repositories.ErrGitHubAppConfigOwnerTaken
	case strings.Contains(pqErr.Constraint, "idx_github_app_configs_webhook_token"):
		return repositories.ErrGitHubAppWebhookTokenTaken
	default:
		return err
	}
}

// Create inserts a new GitHub App config for its owner.
func (r *GitHubAppConfigRepository) Create(ctx context.Context, config *models.GitHubAppConfig) error {
	query := `
		INSERT INTO github_app_configs
		(team_id, user_id, app_id, app_slug, client_id,
		private_key_encrypted, client_secret_encrypted, webhook_secret_encrypted, webhook_token, organization_id)
		VALUES (NULLIF($1, '')::uuid, $2, $3, $4, $5, $6, $7, $8, $9, NULLIF($10, '')::uuid)
		RETURNING id, created_at, updated_at, version
	`

	err := r.db.QueryRowContext(ctx, query,
		config.TeamID, config.UserID, config.AppID, config.AppSlug, config.ClientID,
		config.PrivateKeyEncrypted, config.ClientSecretEncrypted,
		config.WebhookSecretEncrypted, config.WebhookToken, config.OrganizationID,
	).Scan(&config.ID, &config.CreatedAt, &config.UpdatedAt, &config.Version)

	if err != nil {
		if mapped := mapGitHubAppConfigUniqueViolation(err); mapped != err {
			return mapped
		}
		return fmt.Errorf("failed to create GitHub App config: %w", err)
	}

	return nil
}

// GetByTeamID retrieves the GitHub App config registered by a team.
func (r *GitHubAppConfigRepository) GetByTeamID(
	ctx context.Context, teamID string,
) (*models.GitHubAppConfig, error) {
	query := `SELECT ` + githubAppConfigColumns + `
		FROM github_app_configs
		WHERE team_id = $1`

	config, err := scanGitHubAppConfig(r.db.QueryRowContext(ctx, query, teamID))
	if err != nil {
		return nil, mapNoRows(
			fmt.Errorf("failed to get GitHub App config by team: %w", err),
			repositories.ErrGitHubAppConfigNotFound,
		)
	}

	return config, nil
}

// GetByOrganizationID retrieves the GitHub App config of an organization.
func (r *GitHubAppConfigRepository) GetByOrganizationID(
	ctx context.Context, organizationID string,
) (*models.GitHubAppConfig, error) {
	config, err := scanGitHubAppConfig(
		r.db.QueryRowContext(ctx, getGitHubAppConfigByOrganizationQuery, organizationID))
	if err != nil {
		return nil, mapNoRows(
			fmt.Errorf("failed to get GitHub App config by organization: %w", err),
			repositories.ErrGitHubAppConfigNotFound,
		)
	}

	return config, nil
}

// GetByID retrieves a GitHub App config by its ID, scoped to the owning team.
func (r *GitHubAppConfigRepository) GetByID(
	ctx context.Context, teamID, configID string,
) (*models.GitHubAppConfig, error) {
	query := `SELECT ` + githubAppConfigColumns + `
		FROM github_app_configs
		WHERE id = $1 AND team_id = $2`

	config, err := scanGitHubAppConfig(r.db.QueryRowContext(ctx, query, configID, teamID))
	if err != nil {
		return nil, mapNoRows(
			fmt.Errorf("failed to get GitHub App config by ID: %w", err),
			repositories.ErrGitHubAppConfigNotFound,
		)
	}

	return config, nil
}

// GetByWebhookToken resolves a GitHub App config from the opaque token embedded
// in its webhook URL.
//
// This is the only read in this repository without an owner predicate, and
// deliberately so: GitHub posts deliveries to a public route that carries no
// team context, so the token IS the owner resolution. The unique index on
// webhook_token makes the lookup exact, and the token is 32 bytes of
// crypto/rand, so it is not guessable.
func (r *GitHubAppConfigRepository) GetByWebhookToken(
	ctx context.Context, token string,
) (*models.GitHubAppConfig, error) {
	query := `SELECT ` + githubAppConfigColumns + `
		FROM github_app_configs
		WHERE webhook_token = $1`

	config, err := scanGitHubAppConfig(r.db.QueryRowContext(ctx, query, token))
	if err != nil {
		return nil, mapNoRows(
			fmt.Errorf("failed to get GitHub App config by webhook token: %w", err),
			repositories.ErrGitHubAppConfigNotFound,
		)
	}

	return config, nil
}

// Update applies an optimistic-locked update to the GitHub App config of its
// owner.
//
// The version predicate collapses three failure modes into one conflict
// sentinel -- stale version, wrong owner, missing row -- because none of them
// should tell the caller anything about a config they may not own.
func (r *GitHubAppConfigRepository) Update(ctx context.Context, config *models.GitHubAppConfig) error {
	query := `
		UPDATE github_app_configs
		SET app_id = $4, app_slug = $5, client_id = $6,
		private_key_encrypted = $7, client_secret_encrypted = $8,
		webhook_secret_encrypted = $9, webhook_token = $10,
		updated_at = CURRENT_TIMESTAMP, version = version + 1
		WHERE id = $1 AND version = $3
		AND team_id IS NOT DISTINCT FROM NULLIF($2, '')::uuid
		AND organization_id IS NOT DISTINCT FROM NULLIF($11, '')::uuid
		RETURNING updated_at, version
	`

	err := r.db.QueryRowContext(ctx, query,
		config.ID, config.TeamID, config.Version,
		config.AppID, config.AppSlug, config.ClientID,
		config.PrivateKeyEncrypted, config.ClientSecretEncrypted,
		config.WebhookSecretEncrypted, config.WebhookToken, config.OrganizationID,
	).Scan(&config.UpdatedAt, &config.Version)

	if err != nil {
		if mapped := mapGitHubAppConfigUniqueViolation(err); mapped != err {
			return mapped
		}
		return mapNoRows(
			fmt.Errorf("failed to update GitHub App config: %w", err),
			repositories.ErrGitHubAppConfigVersionConflict,
		)
	}

	return nil
}

// Delete removes the GitHub App config of owner. The FK from github_installations
// is ON DELETE CASCADE, so this also disconnects every installation made
// through the App.
func (r *GitHubAppConfigRepository) Delete(
	ctx context.Context, owner models.GitHubAppOwner, configID string,
) error {
	query := `DELETE FROM github_app_configs
		WHERE id = $1
		AND team_id IS NOT DISTINCT FROM NULLIF($2, '')::uuid
		AND organization_id IS NOT DISTINCT FROM NULLIF($3, '')::uuid`

	result, err := r.db.ExecContext(ctx, query, configID, owner.TeamID, owner.OrganizationID)
	if err != nil {
		return fmt.Errorf("failed to delete GitHub App config: %w", err)
	}

	rowsAffected, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("failed to get rows affected: %w", err)
	}

	if rowsAffected == 0 {
		return repositories.ErrGitHubAppConfigNotFound
	}

	return nil
}

const (
	lockMoveSourceTeamQuery = `
		SELECT 1
		  FROM teams
		 WHERE id = $1 AND organization_id = $2 AND NOT is_personal
		   FOR KEY SHARE`

	// Spelled out as plain string literals (no + concatenation) so static
	// analysis (go:S2077) does not treat compile-time SQL constants as dynamic SQL.
	moveTeamGitHubAppConfigQuery = `
		UPDATE github_app_configs
		SET team_id = NULL,
			organization_id = $2,
			user_id = NULL,
			updated_at = CURRENT_TIMESTAMP,
			version = version + 1
		WHERE team_id = $1
		RETURNING id, COALESCE(team_id::text, ''), COALESCE(organization_id::text, ''),
			user_id, app_id, app_slug, client_id,
			private_key_encrypted, client_secret_encrypted, webhook_secret_encrypted,
			webhook_token, created_at, updated_at, version`

	moveTeamGitHubInstallationQuery = `
		UPDATE github_installations
		SET team_id = NULL,
			organization_id = $2,
			updated_at = NOW()
		WHERE app_config_id = $1 AND team_id = $3
		RETURNING id, COALESCE(team_id::text, ''),
			COALESCE(organization_id::text, ''), app_config_id, installation_id, account_login,
			account_type, target_type, encrypted_access_token, token_expires_at, permissions, events,
			suspended_at, created_at, updated_at`

	listGitHubMigrationAffectedProjectsQuery = `
		SELECT p.id, p.name, p.slug, t.id, t.name, p.git_url
		  FROM projects p
		  JOIN teams t ON t.id = p.team_id
		 WHERE t.organization_id = $1
		   AND NOT t.is_personal
		   AND ($2 = '' OR t.id::text <> $2)
		   AND TRIM(COALESCE(p.git_url, '')) <> ''
		   AND (EXISTS (SELECT 1 FROM github_app_configs g WHERE g.team_id = t.id)
		     OR EXISTS (SELECT 1 FROM github_installations gi WHERE gi.team_id = t.id))
		 ORDER BY t.name ASC, p.name ASC, p.id ASC`

	countOrganizationSharedTeamsQuery = `
		SELECT COUNT(*)::int
		  FROM teams
		 WHERE organization_id = $1 AND NOT is_personal`
)

// MoveTeamAppToOrganization implements repositories.GitHubAppConfigRepository (#1998).
func (r *GitHubAppConfigRepository) MoveTeamAppToOrganization(
	ctx context.Context, teamID, organizationID string,
) (*models.GitHubAppConfig, *models.GitHubInstallation, error) {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, nil, fmt.Errorf("begin move GitHub App transaction: %w", err)
	}
	defer func() {
		if rbErr := tx.Rollback(); rbErr != nil && !errors.Is(rbErr, sql.ErrTxDone) {
			slog.Error("failed to rollback move GitHub App transaction", "error", rbErr)
		}
	}()

	var ok int
	if err = tx.QueryRowContext(ctx, lockMoveSourceTeamQuery, teamID, organizationID).Scan(&ok); err != nil {
		return nil, nil, mapNoRows(
			fmt.Errorf("verify source team tenancy for GitHub App move: %w", err),
			repositories.ErrTeamNotFound,
		)
	}

	movedConfig, err := scanGitHubAppConfig(tx.QueryRowContext(ctx, moveTeamGitHubAppConfigQuery, teamID, organizationID))
	if err != nil {
		if mapped := mapGitHubAppConfigUniqueViolation(err); mapped != err {
			return nil, nil, mapped
		}
		return nil, nil, mapNoRows(
			fmt.Errorf("move team GitHub App config to organization: %w", err),
			repositories.ErrGitHubAppConfigNotFound,
		)
	}

	movedInst, err := scanInstallation(
		tx.QueryRowContext(ctx, moveTeamGitHubInstallationQuery, movedConfig.ID, organizationID, teamID))
	if err != nil {
		if errors.Is(err, repositories.ErrGitHubInstallationNotFound) {
			movedInst = nil
		} else if pqErr := uniqueViolation(err); pqErr != nil &&
			strings.Contains(pqErr.Constraint, "unique_organization_installation") {
			return nil, nil, repositories.ErrGitHubAppConfigOwnerTaken
		} else {
			return nil, nil, fmt.Errorf("move team GitHub installation to organization: %w", err)
		}
	}

	if err = tx.Commit(); err != nil {
		return nil, nil, fmt.Errorf("commit move GitHub App transaction: %w", err)
	}
	return movedConfig, movedInst, nil
}

// ListMigrationAffectedProjects implements repositories.GitHubAppConfigRepository (#1998).
func (r *GitHubAppConfigRepository) ListMigrationAffectedProjects(
	ctx context.Context, organizationID, excludeTeamID string,
) (projects []models.GitHubMigrationAffectedProject, sharedTeamsCount int, err error) {
	if err = r.db.QueryRowContext(ctx, countOrganizationSharedTeamsQuery, organizationID).
		Scan(&sharedTeamsCount); err != nil {
		return nil, 0, fmt.Errorf("count shared teams for GitHub migration preview: %w", err)
	}

	rows, err := r.db.QueryContext(ctx, listGitHubMigrationAffectedProjectsQuery, organizationID, excludeTeamID)
	if err != nil {
		return nil, 0, fmt.Errorf("list GitHub migration affected projects: %w", err)
	}
	defer func() {
		if closeErr := rows.Close(); closeErr != nil && err == nil {
			err = fmt.Errorf("close GitHub migration affected projects rows: %w", closeErr)
		}
	}()

	projects = make([]models.GitHubMigrationAffectedProject, 0)
	for rows.Next() {
		var p models.GitHubMigrationAffectedProject
		if scanErr := rows.Scan(
			&p.ProjectID, &p.ProjectName, &p.ProjectSlug, &p.TeamID, &p.TeamName, &p.GitURL,
		); scanErr != nil {
			return nil, 0, fmt.Errorf("scan GitHub migration affected project: %w", scanErr)
		}
		projects = append(projects, p)
	}
	if err = rows.Err(); err != nil {
		return nil, 0, fmt.Errorf("iterate GitHub migration affected projects: %w", err)
	}
	return projects, sharedTeamsCount, nil
}
