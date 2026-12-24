package postgres

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"

	"github.com/vibexp/vibexp/internal/database"
	"github.com/vibexp/vibexp/internal/repositories"
)

// What the custom statuses and custom types of an organization share (#1760).
//
// Whether a slug is free depends on rows of two owners, the organization and its
// teams, which no unique index can cover. So every write that adds or removes a
// definition first locks the organization row and reads the other level only
// afterwards, in a statement of its own that sees what the previous holder of
// the lock committed:
//
//   - an organization write takes FOR NO KEY UPDATE, so it waits for every team
//     write of the organization and they wait for it;
//   - a team write takes FOR SHARE, so teams do not wait for each other.
//
// The lock comes before any lock on a definition. Deleting a user takes them in
// that order too (the organizations, then created_by here), so the reverse could
// deadlock with it.
//
// Neither lock conflicts with the FOR KEY SHARE that inserting a team or a member
// takes on the organization.
const (
	lockOrganizationDefinitionsSQL = `
		SELECT id FROM organizations WHERE id = $1 FOR NO KEY UPDATE`

	lockTeamOrganizationDefinitionsSQL = `
		SELECT id FROM organizations
		 WHERE id = (SELECT organization_id FROM teams WHERE id = $1)
		   FOR SHARE`
)

// lockOrganizationDefinitions starts an organization write, or returns
// ErrOrganizationNotFound.
func lockOrganizationDefinitions(ctx context.Context, tx *sql.Tx, organizationID string) error {
	var id string
	err := tx.QueryRowContext(ctx, lockOrganizationDefinitionsSQL, organizationID).Scan(&id)
	if err != nil {
		return mapNoRows(
			fmt.Errorf("failed to lock organization: %w", err), repositories.ErrOrganizationNotFound)
	}
	return nil
}

// lockOrganizationOfTeam starts a team write: it locks the team's organization
// and returns its id, or notFound for a team that does not exist.
func lockOrganizationOfTeam(ctx context.Context, tx *sql.Tx, teamID string, notFound error) (string, error) {
	var organizationID string
	err := tx.QueryRowContext(ctx, lockTeamOrganizationDefinitionsSQL, teamID).Scan(&organizationID)
	if err != nil {
		return "", mapNoRows(fmt.Errorf("failed to lock the organization of a team: %w", err), notFound)
	}
	return organizationID, nil
}

// organizationDefines reports whether the organization, which the caller has
// locked, defines slug for resourceType. existsSQL takes the three in that order.
func organizationDefines(
	ctx context.Context, tx *sql.Tx, existsSQL, organizationID, resourceType, slug string,
) (bool, error) {
	var defined bool
	if err := tx.QueryRowContext(ctx, existsSQL, organizationID, resourceType, slug).Scan(&defined); err != nil {
		return false, fmt.Errorf("failed to look up the slug in the organization: %w", err)
	}
	return defined, nil
}

// refuseIfUsedByTeams returns a SlugUsedByTeamsError when normal teams of the
// organization define the slug. teamsSQL takes the organization, the resource
// type, the slug and the name limit, and returns each name with the total count.
func refuseIfUsedByTeams(
	ctx context.Context, tx *sql.Tx, teamsSQL, organizationID, resourceType, slug string,
) error {
	conflict := &repositories.SlugUsedByTeamsError{}
	names, err := queryRows(ctx, tx, "teams using a slug",
		func(rows *sql.Rows) (string, error) {
			var name string
			err := rows.Scan(&name, &conflict.TeamCount)
			return name, err
		},
		teamsSQL, organizationID, resourceType, slug, repositories.MaxSlugConflictTeams)
	if err != nil {
		return err
	}
	if len(names) == 0 {
		return nil
	}
	conflict.TeamNames = names
	return conflict
}

// refuseIfLockedCount returns a LockedResourcesCountError carrying reason when
// countSQL counts at least one locked resource.
func refuseIfLockedCount(ctx context.Context, tx *sql.Tx, reason error, countSQL string, args ...any) error {
	var count int
	if err := tx.QueryRowContext(ctx, countSQL, args...).Scan(&count); err != nil {
		return fmt.Errorf("failed to count locked resources: %w", err)
	}
	if count > 0 {
		return &repositories.LockedResourcesCountError{Reason: reason, Count: count}
	}
	return nil
}

// execCount runs a write and returns how many rows it changed.
func execCount(ctx context.Context, tx *sql.Tx, query string, args ...any) (int, error) {
	result, err := tx.ExecContext(ctx, query, args...)
	if err != nil {
		return 0, err
	}
	changed, err := result.RowsAffected()
	return int(changed), err
}

// runInTx runs change in a transaction and commits it. what names the
// write in error messages.
func runInTx(ctx context.Context, db *database.DB, what string, change func(tx *sql.Tx) error) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("failed to begin %s: %w", what, err)
	}
	defer func() {
		if rbErr := tx.Rollback(); rbErr != nil && !errors.Is(rbErr, sql.ErrTxDone) {
			slog.Error("Failed to roll back "+what, "error", rbErr)
		}
	}()
	if err := change(tx); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("failed to commit %s: %w", what, err)
	}
	return nil
}
