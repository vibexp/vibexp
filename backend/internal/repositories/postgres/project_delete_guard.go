package postgres

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/lib/pq"

	"github.com/vibexp/vibexp/internal/repositories"
)

// foreignRecordsSQL lists the records in the projects $1 that belong to
// another team than their project, with their total. It names exactly the
// tables whose project_id is ON DELETE CASCADE and that hold what people wrote;
// feed items survive their project (ON DELETE SET NULL).
//
// $2 is the account being deleted, or NULL. What that user wrote and what is in
// the teams they own goes with the account wherever it sits, so it does not
// count.
var foreignRecordsSQL = fmt.Sprintf(`
	SELECT r.type, r.id, r.team_id, r.project_id, count(*) OVER ()
	  FROM projects p
	  JOIN (
		SELECT 'prompt' AS type, id, project_id, team_id, user_id FROM prompts WHERE project_id = ANY($1::uuid[])
		UNION ALL
		SELECT 'artifact', id, project_id, team_id, user_id FROM artifacts WHERE project_id = ANY($1::uuid[])
		UNION ALL
		SELECT 'blueprint', id, project_id, team_id, user_id FROM blueprints WHERE project_id = ANY($1::uuid[])
		UNION ALL
		SELECT 'memory', id, project_id, team_id, user_id FROM memories WHERE project_id = ANY($1::uuid[])
	  ) r ON r.project_id = p.id
	 WHERE r.team_id <> p.team_id
	   AND ($2::uuid IS NULL
	        OR (r.user_id <> $2::uuid
	            AND r.team_id NOT IN (SELECT id FROM teams WHERE owner_id = $2::uuid)))
	 ORDER BY r.type, r.id
	 LIMIT %d`, repositories.MaxForeignRecordsListed)

// The statements that lock the projects a delete would take along, in a fixed
// order. FOR UPDATE makes a write that stores one of these project ids wait
// (its foreign key check needs a key share lock on the project), so nothing can
// join a project between the check and the delete: afterwards the waiting write
// finds the project gone and fails.
const (
	lockTeamProjectsSQL = `SELECT id FROM projects WHERE team_id = $1 ORDER BY id FOR UPDATE`

	lockUserProjectsSQL = `
		SELECT id FROM projects
		 WHERE user_id = $1 OR team_id IN (SELECT id FROM teams WHERE owner_id = $1)
		 ORDER BY id FOR UPDATE`
)

// refuseForeignRecords returns a repositories.ForeignRecordsError when one of
// the projects holds a record of another team, which deleting the project would
// delete too. deletedUserID is set when the projects go with that account. The
// caller has locked the projects FOR UPDATE on tx. Every statement that removes
// projects, directly or through their team or creator, runs behind it on the
// same transaction.
func refuseForeignRecords(ctx context.Context, tx *sql.Tx, projectIDs []string, deletedUserID *string) error {
	if len(projectIDs) == 0 {
		return nil
	}

	rows, err := tx.QueryContext(ctx, foreignRecordsSQL, pq.Array(projectIDs), deletedUserID)
	if err != nil {
		return fmt.Errorf("failed to check projects for records of another team: %w", err)
	}
	defer rows.Close() //nolint:errcheck

	var foreign repositories.ForeignRecordsError
	for rows.Next() {
		var r repositories.ForeignRecord
		if err := rows.Scan(&r.Type, &r.ID, &r.TeamID, &r.ProjectID, &foreign.Count); err != nil {
			return fmt.Errorf("failed to scan a record of another team: %w", err)
		}
		foreign.Records = append(foreign.Records, r)
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("failed to check projects for records of another team: %w", err)
	}
	if foreign.Count > 0 {
		return &foreign
	}
	return nil
}

func lockProjects(ctx context.Context, tx *sql.Tx, lockSQL string, args ...any) ([]string, error) {
	rows, err := tx.QueryContext(ctx, lockSQL, args...)
	if err != nil {
		return nil, fmt.Errorf("failed to lock projects: %w", err)
	}
	defer rows.Close() //nolint:errcheck

	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, fmt.Errorf("failed to scan a locked project: %w", err)
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("failed to lock projects: %w", err)
	}
	return ids, nil
}

// guardTeamDelete locks the team and its projects for a delete of the team and
// refuses it while one of the projects holds a record of another team. An
// unknown team passes: the delete itself reports it. The team is locked first,
// so no project can be added to it in between.
func guardTeamDelete(ctx context.Context, tx *sql.Tx, teamID string) error {
	if _, err := tx.ExecContext(ctx, `SELECT 1 FROM teams WHERE id = $1 FOR UPDATE`, teamID); err != nil {
		return fmt.Errorf("failed to lock team: %w", err)
	}
	projectIDs, err := lockProjects(ctx, tx, lockTeamProjectsSQL, teamID)
	if err != nil {
		return err
	}
	return refuseForeignRecords(ctx, tx, projectIDs, nil)
}

// guardUserDelete is guardTeamDelete for the projects that go with an account:
// those it created and those of the teams it owns. Records that go with the
// account anyway do not block it. It runs in the SERIALIZABLE
// transaction of the delete, which fails rather than miss a concurrent write.
func guardUserDelete(ctx context.Context, tx *sql.Tx, userID string) error {
	// A team handed to someone else meanwhile survives, and its records must too:
	// with the row locked, such a handover makes this transaction fail instead.
	if _, err := tx.ExecContext(ctx,
		`SELECT 1 FROM teams WHERE owner_id = $1 ORDER BY id FOR UPDATE`, userID,
	); err != nil {
		return fmt.Errorf("failed to lock the user's teams: %w", err)
	}
	projectIDs, err := lockProjects(ctx, tx, lockUserProjectsSQL, userID)
	if err != nil {
		return err
	}
	return refuseForeignRecords(ctx, tx, projectIDs, &userID)
}
