package postgres

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"

	"github.com/Masterminds/squirrel"
	"github.com/lib/pq"

	"github.com/vibexp/vibexp/internal/database"
)

// Query construction rule for this package:
//
//	dynamic SQL  → squirrel (build through psql)
//	static SQL   → raw query strings (later: sqlc, see #1588)
//
// "Dynamic" means the WHERE/IN/ORDER BY/LIMIT shape varies with the inputs.
// Hand-assembling such SQL with fmt.Sprintf and manual $n counters is the
// exact bug class squirrel eliminates, so it is not allowed here. Static
// queries whose text never changes stay as plain strings.
//
// psql is the shared squirrel statement builder configured for PostgreSQL
// ($1, $2, ...) placeholders. lib/pq rejects the default `?` placeholders,
// so every dynamic query in this package must build through psql.
var psql = squirrel.StatementBuilder.PlaceholderFormat(squirrel.Dollar)

// Postgres error codes detected by the repositories in this package. The
// SQLSTATE string literals live only here; call sites go through
// uniqueViolation / isFKViolation / isCheckViolation. Untyped so they compare
// against pq.ErrorCode without naming that deprecated type.
const (
	uniqueViolationCode = "23505"
	fkViolationCode     = "23503"
	checkViolationCode  = "23514"
)

// uniqueViolation returns the underlying *pq.Error when err is a Postgres
// unique-constraint violation (SQLSTATE 23505), and nil otherwise, so call
// sites that need the violated constraint (Detail/Constraint) get it in the
// same check.
func uniqueViolation(err error) *pq.Error {
	var pqErr *pq.Error
	if errors.As(err, &pqErr) && pqErr.Code == uniqueViolationCode {
		return pqErr
	}
	return nil
}

// isCheckViolation reports whether err is a Postgres CHECK-constraint
// violation (SQLSTATE 23514).
func isCheckViolation(err error) bool {
	var pqErr *pq.Error
	return errors.As(err, &pqErr) && pqErr.Code == checkViolationCode
}

// isFKViolation reports whether err is a Postgres foreign-key-constraint
// violation (SQLSTATE 23503).
func isFKViolation(err error) bool {
	var pqErr *pq.Error
	return errors.As(err, &pqErr) && pqErr.Code == fkViolationCode
}

// isFKViolationOf reports whether err is a violation of the named foreign-key
// constraint, for statements that several constraints could reject.
func isFKViolationOf(err error, constraint string) bool {
	var pqErr *pq.Error
	return errors.As(err, &pqErr) && pqErr.Code == fkViolationCode && pqErr.Constraint == constraint
}

// deadlockCode is the SQLSTATE of a transaction Postgres ended to break a
// deadlock.
const deadlockCode = "40P01"

// retryOnDeadlock runs a transaction again when Postgres ended it to break a
// deadlock, up to three times in all. run must begin and end the transaction.
func retryOnDeadlock(run func() error) error {
	for attempt := 1; ; attempt++ {
		err := run()
		var pqErr *pq.Error
		if attempt == 3 || !errors.As(err, &pqErr) || pqErr.Code != deadlockCode {
			return err
		}
	}
}

// Team access-control predicates. These are the row-level tenant-isolation
// boundaries, and — since epic #220 decision D3 — they are ALL this package
// decides: whether the caller's ROLE permits an update or delete is decided in
// the service layer via internal/authz, so no query here filters on the role
// column; team_access_guardrail_test.go forbids that outright.
//
// There are two canonical forms:
//
//  1. Members-only (all writes and non-shared surfaces such as feeds, agents,
//     and analytics):
//
//     EXISTS (SELECT 1 FROM team_members WHERE team_id = <team> AND user_id = <user>)
//
//     Owning the team is not a second way in (#1746): an owner has a membership
//     row like everyone else, written together with the team. A private
//     workspace whose owner was removed from the organization keeps its
//     owner_id but has no membership row, and that is what makes it unreadable.
//
//  2. Member or share reader (#1707, epic #1703 — read queries ONLY for
//     prompts, blueprints, memories, artifacts, projects, and metadata
//     catalog): the members-only arm OR the share-reader arm:
//
//     EXISTS (SELECT 1 FROM team_shares ts
//       JOIN teams st ON st.id = ts.source_team_id AND NOT st.is_personal
//       JOIN organizations so ON so.id = ts.organization_id AND so.status <> 'suspended'
//       JOIN team_members stm ON stm.organization_id = ts.organization_id
//         AND (ts.target_team_id IS NULL OR stm.team_id = ts.target_team_id)
//       WHERE ts.source_team_id = <team> AND stm.user_id = <user>)
//
//     A share reader never satisfies a mutating statement (INSERT, UPDATE,
//     DELETE, or SELECT ... FOR UPDATE); team_access_guardrail_test.go pins
//     both canonical forms and fails if the share-reader form ever appears in a
//     mutating statement.
//
// All dynamic (squirrel-built) queries must build the predicate through the
// helpers below. The raw static-SQL copies of the same predicates across this
// package are not rewritten (see #1588 for the static-SQL story); the guardrail
// extracts every EXISTS-on-teams/team_members/team_shares subexpression from
// the package sources and asserts it matches the canonical forms.

// teamReadAccess returns the canonical members-only access predicate for a
// bound team ID: the user is a member of the team.
func teamReadAccess(teamID, userID string) squirrel.Sqlizer {
	return squirrel.Expr("EXISTS (SELECT 1 FROM team_members WHERE team_id = ? AND user_id = ?)", teamID, userID)
}

// teamRowReadAccess is teamReadAccess for queries that check membership per
// row: teamIDColumn is a column reference of the surrounding query (for example
// "a.team_id"), correlated into the EXISTS subquery instead of a bound
// team-ID parameter. teamIDColumn must be a compile-time constant column
// reference, never user input — it is interpolated into the SQL text.
func teamRowReadAccess(teamIDColumn, userID string) squirrel.Sqlizer {
	return squirrel.Expr(
		fmt.Sprintf("EXISTS (SELECT 1 FROM team_members tm WHERE tm.team_id = %s AND tm.user_id = ?)", teamIDColumn),
		userID,
	)
}

// teamShareReadAccess returns the canonical member-or-share-reader read
// predicate for a bound team ID (#1707). Use ONLY on read queries of shared
// team content surfaces — never on INSERT, UPDATE, or DELETE statements.
func teamShareReadAccess(teamID, userID string) squirrel.Sqlizer {
	return squirrel.Expr(
		"(EXISTS (SELECT 1 FROM team_members WHERE team_id = ? AND user_id = ?) OR "+
			"EXISTS (SELECT 1 FROM team_shares ts "+
			"JOIN teams st ON st.id = ts.source_team_id AND NOT st.is_personal "+
			"JOIN organizations so ON so.id = ts.organization_id AND so.status <> 'suspended' "+
			"JOIN team_members stm ON stm.organization_id = ts.organization_id "+
			"AND (ts.target_team_id IS NULL OR stm.team_id = ts.target_team_id) "+
			"WHERE ts.source_team_id = ? AND stm.user_id = ?))",
		teamID, userID, teamID, userID,
	)
}

// teamRowShareReadAccess is teamShareReadAccess for queries that check member
// or share-reader access per row (#1707): teamIDColumn must be a compile-time
// constant qualified column reference of the outer query (for example
// "mem.team_id"), never user input. Use ONLY on read queries — never on
// mutating statements.
func teamRowShareReadAccess(teamIDColumn, userID string) squirrel.Sqlizer {
	return squirrel.Expr(
		fmt.Sprintf(
			"(EXISTS (SELECT 1 FROM team_members tm WHERE tm.team_id = %s AND tm.user_id = ?) OR "+
				"EXISTS (SELECT 1 FROM team_shares ts "+
				"JOIN teams st ON st.id = ts.source_team_id AND NOT st.is_personal "+
				"JOIN organizations so ON so.id = ts.organization_id AND so.status <> 'suspended' "+
				"JOIN team_members stm ON stm.organization_id = ts.organization_id "+
				"AND (ts.target_team_id IS NULL OR stm.team_id = ts.target_team_id) "+
				"WHERE ts.source_team_id = %s AND stm.user_id = ?))",
			teamIDColumn, teamIDColumn,
		),
		userID, userID,
	)
}

// mapNoRows returns noRows when err is (or wraps) sql.ErrNoRows, and err
// unchanged otherwise. It exists so every repository maps "no rows" through
// one place instead of hand-writing the comparison (historically a mix of
// `err == sql.ErrNoRows` and `errors.Is`).
func mapNoRows(err, noRows error) error {
	if errors.Is(err, sql.ErrNoRows) {
		return noRows
	}
	return err
}

// closeAdminRows closes a result set, logging (never returning) a close failure
// — the same contract the rest of this repository uses.
func closeAdminRows(rows interface{ Close() error }, what string) {
	if err := rows.Close(); err != nil {
		slog.Error("Failed to close admin rows", "rows", what, "error", err)
	}
}

// queryAdminRows runs one read-only list query and scans every row with scan.
// Shared by the admin analytics and the instance auth settings repositories.
// The result is never nil, and each failure is wrapped with what the query
// reads (e.g. "growth series").
func queryAdminRows[T any](
	ctx context.Context, db *database.DB, what string, scan func(*sql.Rows) (T, error),
	query string, args ...any,
) ([]T, error) {
	return queryRows(ctx, db, what, scan, query, args...)
}

// rowsQuerier is the QueryContext half shared by *database.DB and *sql.Tx, so a
// list read can run on its own or inside the transaction that acts on it.
type rowsQuerier interface {
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
}

// queryRows is queryAdminRows over anything that can run a query, so the same
// loop serves a read made inside a transaction.
func queryRows[T any](
	ctx context.Context, q rowsQuerier, what string, scan func(*sql.Rows) (T, error),
	query string, args ...any,
) ([]T, error) {
	rows, err := q.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("failed to query %s: %w", what, err)
	}
	defer closeAdminRows(rows, what)

	out := make([]T, 0)
	for rows.Next() {
		item, scanErr := scan(rows)
		if scanErr != nil {
			return nil, fmt.Errorf("failed to scan %s row: %w", what, scanErr)
		}
		out = append(out, item)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("failed to iterate %s: %w", what, err)
	}
	return out, nil
}
