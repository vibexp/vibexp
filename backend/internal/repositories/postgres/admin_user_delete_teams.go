package postgres

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/vibexp/vibexp/internal/models"
	"github.com/vibexp/vibexp/internal/repositories"
)

// The shared teams of an account that an instance admin deletes (#1783).
//
// A team never ends as a side effect of deleting an account (#1912). Until
// #1783 the delete was refused while the user owned one, with a list of the
// teams, which told an instance admin the team names of an organization. Now
// the organization's own offboarding rule applies (#1746): the teams pass to
// another member, as when the organization removes the member itself. Nobody of
// the organization is acting here, so the new owner is chosen for it.

// accountOwnedTeamLocks lock the shared teams the user owns, and their
// organizations first, in the order every path locks them. They run before the
// user row is locked. A team given to the user after this is still passed on:
// passOwnedTeams reads the owner again.
var accountOwnedTeamLocks = []accountStatement{
	{"organizations of the owned teams", `
		SELECT 1 FROM organizations
		WHERE id IN (SELECT organization_id FROM teams WHERE owner_id = $1 AND NOT is_personal)
		ORDER BY id FOR NO KEY UPDATE`},
	{"owned teams", `SELECT 1 FROM teams WHERE owner_id = $1 AND NOT is_personal ORDER BY id FOR NO KEY UPDATE`},
}

// lockOwnedSharedTeams takes the accountOwnedTeamLocks on tx.
func lockOwnedSharedTeams(ctx context.Context, tx *sql.Tx, userID string) error {
	for _, lock := range accountOwnedTeamLocks {
		if _, err := tx.ExecContext(ctx, lock.query, userID); err != nil {
			return fmt.Errorf("failed to lock the %s of an account that ends: %w", lock.what, err)
		}
	}
	return nil
}

// passTeamsOfEndedAccount gives every shared team the user owns to another
// member of the team's organization, and returns what changed owner, per
// organization. It returns repositories.ErrNoOrganizationTeamOwner when one of
// those organizations has nobody to take its teams. The caller holds the locks
// of lockOwnedSharedTeams and the lock on the user row.
func passTeamsOfEndedAccount(ctx context.Context, tx *sql.Tx, userID string) ([]models.AccountTeamHandover, error) {
	organizationIDs, err := organizationsOfOwnedTeams(ctx, tx, userID)
	if err != nil {
		return nil, err
	}
	handovers := make([]models.AccountTeamHandover, 0, len(organizationIDs))
	for _, organizationID := range organizationIDs {
		newOwnerID, err := teamSuccessor(ctx, tx, organizationID, userID)
		if err != nil {
			return nil, err
		}
		if newOwnerID == "" {
			return nil, repositories.ErrNoOrganizationTeamOwner
		}
		teams, err := passOwnedTeams(ctx, tx, repositories.OrganizationMemberRemoval{
			OrganizationID: organizationID, UserID: userID, TeamOwnerID: newOwnerID,
		})
		if err != nil {
			return nil, err
		}
		if len(teams) > 0 {
			handovers = append(handovers, models.AccountTeamHandover{
				OrganizationID: organizationID, NewOwnerID: newOwnerID, Teams: teams,
			})
		}
	}
	return handovers, nil
}

// organizationsOfOwnedTeams returns the organizations in which the user owns a
// shared team, in a stable order.
func organizationsOfOwnedTeams(ctx context.Context, tx *sql.Tx, userID string) ([]string, error) {
	rows, err := tx.QueryContext(ctx, `
		SELECT DISTINCT organization_id FROM teams
		WHERE owner_id = $1 AND NOT is_personal
		ORDER BY organization_id`, userID)
	if err != nil {
		return nil, fmt.Errorf("failed to list the organizations of a user's teams: %w", err)
	}
	defer rows.Close() //nolint:errcheck

	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, fmt.Errorf("failed to scan the organization of a user's team: %w", err)
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("error iterating the organizations of a user's teams: %w", err)
	}
	return ids, nil
}

// teamSuccessor picks who takes the teams of userID in an organization: its
// longest-standing other owner, or else its longest-standing admin, among the
// members whose account is active. It returns "" when there is neither.
//
// The role is read as a column and compared here, never in SQL (decision D3).
// The members come oldest first, so the scan stops at the first owner. The
// organization's row is locked, which holds off anyone leaving it meanwhile.
func teamSuccessor(ctx context.Context, tx *sql.Tx, organizationID, userID string) (string, error) {
	rows, err := tx.QueryContext(ctx, `
		SELECT om.user_id, om.role
		FROM organization_members om
		JOIN users u ON u.id = om.user_id
		WHERE om.organization_id = $1 AND om.user_id <> $2 AND om.removed_at IS NULL AND u.status = $3
		ORDER BY om.created_at, om.user_id`, organizationID, userID, models.UserStatusActive)
	if err != nil {
		return "", fmt.Errorf("failed to list who can take the teams of a deleted account: %w", err)
	}
	defer rows.Close() //nolint:errcheck

	firstAdmin := ""
	for rows.Next() {
		var id string
		var role models.OrganizationRole
		if err := rows.Scan(&id, &role); err != nil {
			return "", fmt.Errorf("failed to scan who can take the teams of a deleted account: %w", err)
		}
		if role == models.OrganizationRoleOwner {
			return id, nil
		}
		if role == models.OrganizationRoleAdmin && firstAdmin == "" {
			firstAdmin = id
		}
	}
	if err := rows.Err(); err != nil {
		return "", fmt.Errorf("error iterating who can take the teams of a deleted account: %w", err)
	}
	return firstAdmin, nil
}
