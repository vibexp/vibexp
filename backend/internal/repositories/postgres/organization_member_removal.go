package postgres

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"

	"github.com/lib/pq"

	"github.com/vibexp/vibexp/internal/models"
	"github.com/vibexp/vibexp/internal/repositories"
)

// RemoveMember implements repositories.OrganizationRepository.
//
// Everything that lets someone into an organization locks its row first, or
// locks the membership row it relies on, so nobody gets a team or a membership
// while they are being removed.
func (r *OrganizationRepository) RemoveMember(
	ctx context.Context, removal repositories.OrganizationMemberRemoval, check repositories.OrganizationRemovalCheck,
) (*models.RemovedOrganizationMember, error) {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("failed to begin removing an organization member: %w", err)
	}
	defer func() {
		if rollbackErr := tx.Rollback(); rollbackErr != nil && !errors.Is(rollbackErr, sql.ErrTxDone) {
			slog.Error("Failed to roll back an organization member removal", "error", rollbackErr)
		}
	}()

	removed, err := lockMemberForRemoval(ctx, tx, removal, check)
	if err != nil {
		return nil, err
	}
	if removed.RevokedInvitationIDs, err = revokeInvitationsOf(ctx, tx, removal, removed.Email); err != nil {
		return nil, err
	}
	if err = deletePromptShares(ctx, tx, removal); err != nil {
		return nil, err
	}
	if err = deleteTeamMemberships(ctx, tx, removal); err != nil {
		return nil, err
	}
	// After the memberships: a transfer to this person that was under way has
	// committed by now, and its team is found here.
	if removed.TransferredTeams, err = passOwnedTeams(ctx, tx, removal); err != nil {
		return nil, err
	}
	if err = markMemberRemoved(ctx, tx, removal, removed); err != nil {
		return nil, err
	}
	if err = endAPIAccess(ctx, tx, removal, removed); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("failed to commit organization member removal: %w", err)
	}
	return removed, nil
}

// lockMemberForRemoval locks the organization and the people involved, and runs
// check on what it finds.
func lockMemberForRemoval(
	ctx context.Context, tx *sql.Tx, removal repositories.OrganizationMemberRemoval,
	check repositories.OrganizationRemovalCheck,
) (*models.RemovedOrganizationMember, error) {
	var locked string
	err := tx.QueryRowContext(ctx, `SELECT id FROM organizations WHERE id = $1 FOR NO KEY UPDATE`,
		removal.OrganizationID).Scan(&locked)
	if err != nil {
		return nil, mapNoRows(fmt.Errorf("failed to lock organization: %w", err), repositories.ErrOrganizationNotFound)
	}
	if err = lockTeamsOf(ctx, tx, removal); err != nil {
		return nil, err
	}
	members, err := lockOrganizationMembers(ctx, tx, removal.OrganizationID,
		[]string{removal.ActorID, removal.UserID, removal.TeamOwnerID})
	if err != nil {
		return nil, err
	}
	owners, err := countOrganizationOwners(ctx, tx, removal.OrganizationID)
	if err != nil {
		return nil, err
	}

	current := make(map[string]models.OrganizationRole, len(members))
	var removed *models.RemovedOrganizationMember
	for _, member := range members {
		current[member.UserID] = member.OldRole
		if member.UserID == removal.UserID {
			removed = &models.RemovedOrganizationMember{
				OrganizationID: removal.OrganizationID, UserID: member.UserID, Email: member.Email, Role: member.OldRole,
			}
		}
	}
	if err := check(current, owners); err != nil {
		return nil, err
	}
	if removed == nil {
		return nil, repositories.ErrOrganizationMemberNotFound
	}
	return removed, nil
}

// lockTeamsOf locks the person's teams before anything that hangs off them. An
// ownership transfer locks in that order too, and so does deleting a team, which
// cascades to all of it and clears the team as the default of its members.
func lockTeamsOf(ctx context.Context, tx *sql.Tx, removal repositories.OrganizationMemberRemoval) error {
	_, err := tx.ExecContext(ctx, `
		SELECT id FROM teams
		WHERE organization_id = $1 AND (owner_id = $2 OR id IN (
			SELECT team_id FROM team_members WHERE organization_id = $1 AND user_id = $2
			UNION ALL
			SELECT default_team_id FROM organization_members WHERE organization_id = $1 AND user_id = $2))
		ORDER BY id FOR NO KEY UPDATE`, removal.OrganizationID, removal.UserID)
	if err != nil {
		return fmt.Errorf("failed to lock the teams of an organization member: %w", err)
	}
	return nil
}

// revokeInvitationsOf revokes the pending invitations to the organization, its
// teams and the person's private workspace, so only an invitation sent after
// the removal lets anyone back in.
func revokeInvitationsOf(
	ctx context.Context, tx *sql.Tx, removal repositories.OrganizationMemberRemoval, email string,
) ([]string, error) {
	var ids []string
	err := tx.QueryRowContext(ctx, `
		WITH organization_revoked AS (
			UPDATE organization_invitations SET status = $4, updated_at = now()
			WHERE organization_id = $1 AND lower(invitee_email) = $3 AND status = $5
			RETURNING id
		), team_revoked AS (
			UPDATE team_invitations i SET status = $4, updated_at = now()
			FROM teams t
			WHERE t.id = i.team_id AND t.organization_id = $1 AND i.status = $5
			  AND (lower(i.invitee_email) = $3 OR (t.is_personal AND t.owner_id = $2))
			RETURNING i.id
		)
		SELECT COALESCE(array_agg(id::text ORDER BY id), '{}')
		FROM (SELECT id FROM organization_revoked UNION ALL SELECT id FROM team_revoked) revoked`,
		removal.OrganizationID, removal.UserID, models.NormalizeEmail(email),
		models.InvitationStatusRevoked, models.InvitationStatusPending).Scan(pq.Array(&ids))
	if err != nil {
		return nil, fmt.Errorf("failed to revoke the invitations of an organization member: %w", err)
	}
	return ids, nil
}

// deletePromptShares ends the links the person made to prompts of shared
// teams: only they could have done so, and only as a member of the team.
func deletePromptShares(ctx context.Context, tx *sql.Tx, removal repositories.OrganizationMemberRemoval) error {
	_, err := tx.ExecContext(ctx, `
		DELETE FROM prompt_shares s
		USING prompts p, teams t
		WHERE p.id = s.prompt_id AND t.id = p.team_id
		  AND t.organization_id = $1 AND NOT t.is_personal AND s.created_by = $2`,
		removal.OrganizationID, removal.UserID)
	if err != nil {
		return fmt.Errorf("failed to end the prompt links of an organization member: %w", err)
	}
	return nil
}

// deleteTeamMemberships ends the person's access to every team, and everyone's
// access to their private workspace: membership is all that gives access.
func deleteTeamMemberships(ctx context.Context, tx *sql.Tx, removal repositories.OrganizationMemberRemoval) error {
	_, err := tx.ExecContext(ctx, `
		DELETE FROM team_members tm
		USING teams t
		WHERE t.id = tm.team_id AND t.organization_id = $1
		  AND (tm.user_id = $2 OR (t.is_personal AND t.owner_id = $2))`,
		removal.OrganizationID, removal.UserID)
	if err != nil {
		return fmt.Errorf("failed to delete the team memberships of an organization member: %w", err)
	}
	return nil
}

// passOwnedTeams gives the person's shared teams to removal.TeamOwnerID, who
// becomes a member of each with the owner role. Their private workspace stays
// theirs.
func passOwnedTeams(
	ctx context.Context, tx *sql.Tx, removal repositories.OrganizationMemberRemoval,
) ([]models.TransferredTeam, error) {
	rows, err := tx.QueryContext(ctx, `
		WITH passed AS (
			UPDATE teams SET owner_id = $3, updated_at = now()
			WHERE organization_id = $1 AND owner_id = $2 AND NOT is_personal
			RETURNING id, organization_id, name
		), new_owner AS (
			INSERT INTO team_members (team_id, organization_id, user_id, role)
			SELECT id, organization_id, $3, $4 FROM passed
			ON CONFLICT ON CONSTRAINT team_members_unique DO UPDATE
			SET (role, updated_at) = (EXCLUDED.role, now())
		)
		SELECT id, name FROM passed ORDER BY name, id`,
		removal.OrganizationID, removal.UserID, removal.TeamOwnerID, models.TeamMemberRoleOwner)
	if err != nil {
		return nil, fmt.Errorf("failed to pass on the teams of an organization member: %w", err)
	}
	defer rows.Close() //nolint:errcheck

	var teams []models.TransferredTeam
	for rows.Next() {
		var team models.TransferredTeam
		if err := rows.Scan(&team.ID, &team.Name); err != nil {
			return nil, fmt.Errorf("failed to scan a transferred team: %w", err)
		}
		teams = append(teams, team)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("error iterating transferred teams: %w", err)
	}
	return teams, nil
}

// markMemberRemoved ends the membership. A default team they can no longer open
// is replaced with their private workspace, which they get back when they are
// invited again.
func markMemberRemoved(
	ctx context.Context, tx *sql.Tx, removal repositories.OrganizationMemberRemoval,
	removed *models.RemovedOrganizationMember,
) error {
	_, err := tx.ExecContext(ctx, `
		UPDATE users SET default_team_id = workspace.id, updated_at = now()
		FROM teams workspace, teams current
		WHERE users.id = $2 AND current.id = users.default_team_id
		  AND current.organization_id = $1 AND NOT current.is_personal
		  AND workspace.organization_id = $1 AND workspace.owner_id = $2 AND workspace.is_personal`,
		removal.OrganizationID, removal.UserID)
	if err != nil {
		return fmt.Errorf("failed to reset the default team of an organization member: %w", err)
	}
	err = tx.QueryRowContext(ctx, `
		UPDATE organization_members
		SET removed_at = now(), purge_after = now() + make_interval(days => $3), updated_at = now(),
			default_team_id = (
				SELECT id FROM teams WHERE organization_id = $1 AND owner_id = $2 AND is_personal)
		WHERE organization_id = $1 AND user_id = $2
		RETURNING purge_after`,
		removal.OrganizationID, removal.UserID, removal.RetentionDays).Scan(&removed.PurgeAfter)
	if err != nil {
		return fmt.Errorf("failed to mark an organization member as removed: %w", err)
	}
	return nil
}

// endAPIAccess ends the person's API access to the organization.
func endAPIAccess(
	ctx context.Context, tx *sql.Tx, removal repositories.OrganizationMemberRemoval,
	removed *models.RemovedOrganizationMember,
) error {
	var err error
	if removed.DeletedAPIKeys, err = deleteAPIKeysOf(ctx, tx, removal); err != nil {
		return err
	}
	if err = deleteOAuthGrantsOf(ctx, tx, removal); err != nil {
		return err
	}
	removed.APIAccessRevoked, err = revokeAPIAccessWithoutOrganization(ctx, tx, removal.UserID)
	return err
}

// deleteAPIKeysOf deletes the person's API keys for the organization and returns
// how many there were. Their keys for other organizations keep working.
func deleteAPIKeysOf(
	ctx context.Context, tx *sql.Tx, removal repositories.OrganizationMemberRemoval,
) (int64, error) {
	result, err := tx.ExecContext(ctx, `DELETE FROM api_keys WHERE organization_id = $1 AND user_id = $2`,
		removal.OrganizationID, removal.UserID)
	if err != nil {
		return 0, fmt.Errorf("failed to delete the API keys of an organization member: %w", err)
	}
	deleted, err := result.RowsAffected()
	if err != nil {
		return 0, fmt.Errorf("failed to count the deleted API keys of an organization member: %w", err)
	}
	return deleted, nil
}

// deleteOAuthGrantsOf deletes the person's OAuth grants for the organization, so
// that none can be refreshed. The user id is passed twice because the OAuth
// tables store it as text.
func deleteOAuthGrantsOf(
	ctx context.Context, tx *sql.Tx, removal repositories.OrganizationMemberRemoval,
) error {
	_, err := tx.ExecContext(ctx, `
		WITH access_tokens AS (
			DELETE FROM oauth_access_tokens WHERE organization_id = $1 AND subject = $2
		), refresh_tokens AS (
			DELETE FROM oauth_refresh_tokens WHERE organization_id = $1 AND subject = $2
		), codes AS (
			DELETE FROM oauth_authorization_codes WHERE organization_id = $1 AND subject = $2
		)
		DELETE FROM oauth_pkce_sessions WHERE organization_id = $1 AND subject = $2`,
		removal.OrganizationID, removal.UserID)
	if err != nil {
		return fmt.Errorf("failed to delete the OAuth grants of an organization member: %w", err)
	}
	return nil
}

// revokeAPIAccessWithoutOrganization ends the person's API keys and tokens when
// no organization is left that they could reach with them.
func revokeAPIAccessWithoutOrganization(ctx context.Context, tx *sql.Tx, userID string) (bool, error) {
	var member bool
	err := tx.QueryRowContext(ctx,
		`SELECT EXISTS (SELECT 1 FROM organization_members WHERE user_id = $1 AND removed_at IS NULL)`, userID).
		Scan(&member)
	if err != nil {
		return false, fmt.Errorf("failed to look up other organizations of a removed member: %w", err)
	}
	if member {
		return false, nil
	}
	if _, err := revokeAPIAccess(ctx, tx, userID); err != nil {
		return false, err
	}
	return true, nil
}

// restoreWorkspaceAccess gives a returning member their private workspace back:
// removal deleted the membership that let them in. Everything that clears
// organization_members.removed_at must call it in the same transaction.
func restoreWorkspaceAccess(ctx context.Context, tx *sql.Tx, organizationID, userID string) error {
	_, err := tx.ExecContext(ctx, `
		INSERT INTO team_members (team_id, organization_id, user_id, role)
		SELECT id, organization_id, owner_id, $3 FROM teams
		WHERE organization_id = $1 AND owner_id = $2 AND is_personal
		ON CONFLICT ON CONSTRAINT team_members_unique DO NOTHING`,
		organizationID, userID, models.TeamMemberRoleOwner)
	if err != nil {
		return fmt.Errorf("failed to restore access to a private workspace: %w", err)
	}
	return nil
}

// guardOnlyOrganizationOwner returns ErrOnlyOrganizationOwner when deleting the
// account would leave an organization without an owner. tx is SERIALIZABLE, so
// it reads a snapshot that can be older than a lock it waited for. The
// organization lock holds off later role changes; locking the memberships makes
// Postgres abort when one changed after the snapshot.
func guardOnlyOrganizationOwner(ctx context.Context, tx *sql.Tx, userID string) error {
	rows, err := tx.QueryContext(ctx, `
		SELECT o.id, om.role
		FROM organizations o
		JOIN organization_members om ON om.organization_id = o.id
		WHERE om.user_id = $1 AND om.removed_at IS NULL
		ORDER BY o.id
		FOR NO KEY UPDATE OF o, om`, userID)
	if err != nil {
		return fmt.Errorf("failed to lock the organizations of a user: %w", err)
	}
	roles, err := scanRoles(rows)
	if err != nil {
		return err
	}
	for organizationID, role := range roles {
		if role != models.OrganizationRoleOwner {
			continue
		}
		rows, err := tx.QueryContext(ctx, `
			SELECT user_id, role FROM organization_members
			WHERE organization_id = $1 AND user_id <> $2 AND removed_at IS NULL
			ORDER BY user_id
			FOR SHARE`, organizationID, userID)
		if err != nil {
			return fmt.Errorf("failed to lock the members of an organization: %w", err)
		}
		others, err := scanRoles(rows)
		if err != nil {
			return err
		}
		if !hasOwner(others) {
			return repositories.ErrOnlyOrganizationOwner
		}
	}
	return nil
}

func hasOwner(roles map[string]models.OrganizationRole) bool {
	for _, role := range roles {
		if role == models.OrganizationRoleOwner {
			return true
		}
	}
	return false
}

// scanRoles reads rows of an id and an organization role, and closes them.
func scanRoles(rows *sql.Rows) (map[string]models.OrganizationRole, error) {
	defer rows.Close() //nolint:errcheck

	roles := map[string]models.OrganizationRole{}
	for rows.Next() {
		var id string
		var role models.OrganizationRole
		if err := rows.Scan(&id, &role); err != nil {
			return nil, fmt.Errorf("failed to scan an organization role: %w", err)
		}
		roles[id] = role
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("error iterating organization roles: %w", err)
	}
	return roles, nil
}
