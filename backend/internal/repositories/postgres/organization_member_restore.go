package postgres

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"

	"github.com/vibexp/vibexp/internal/models"
	"github.com/vibexp/vibexp/internal/repositories"
)

// inTx runs fn in a transaction and commits when it returns nil; what names the
// work in errors.
func (r *OrganizationRepository) inTx(ctx context.Context, what string, fn func(tx *sql.Tx) error) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("failed to begin %s: %w", what, err)
	}
	defer func() {
		if rollbackErr := tx.Rollback(); rollbackErr != nil && !errors.Is(rollbackErr, sql.ErrTxDone) {
			slog.Error("Failed to roll back "+what, "error", rollbackErr)
		}
	}()
	if err := fn(tx); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("failed to commit %s: %w", what, err)
	}
	return nil
}

// removedMember is a removed member, as lockRemovedMember found them.
// defaultOrganization tells whether their organization is the default one, the
// only one where every account has a private workspace.
type removedMember struct {
	email               string
	role                models.OrganizationRole
	defaultOrganization bool
}

// lockRemovedMember locks the organization, the removed member and the active
// members named in actorIDs, in that order, and runs check on what it finds.
// The organization comes first, as in RemoveMember and invitation acceptance,
// so a restore, a transfer, a purge and a re-invitation take turns.
func lockRemovedMember(
	ctx context.Context, tx *sql.Tx, organizationID, userID string, actorIDs []string,
	check repositories.OrganizationRemovedMemberCheck,
) (*removedMember, error) {
	var member removedMember
	err := tx.QueryRowContext(ctx, `SELECT is_default FROM organizations WHERE id = $1 FOR NO KEY UPDATE`,
		organizationID).Scan(&member.defaultOrganization)
	if err != nil {
		return nil, mapNoRows(fmt.Errorf("failed to lock organization: %w", err), repositories.ErrOrganizationNotFound)
	}

	var removed, retained bool
	err = tx.QueryRowContext(ctx, `
		SELECT u.email, om.role, om.removed_at IS NOT NULL, COALESCE(om.purge_after > now(), false)
		FROM organization_members om
		JOIN users u ON u.id = om.user_id
		WHERE om.organization_id = $1 AND om.user_id = $2
		FOR NO KEY UPDATE OF om`, organizationID, userID).Scan(&member.email, &member.role, &removed, &retained)
	if err != nil {
		return nil, mapNoRows(fmt.Errorf("failed to lock a removed organization member: %w", err),
			repositories.ErrOrganizationMemberNotFound)
	}

	actors, err := lockOrganizationMembers(ctx, tx, organizationID, actorIDs)
	if err != nil {
		return nil, err
	}
	current := make(map[string]models.OrganizationRole, len(actors))
	for _, actor := range actors {
		current[actor.UserID] = actor.OldRole
	}
	// The caller's permission first: someone who may not act learns nothing
	// about the person's state.
	if err := check(current, member.role); err != nil {
		return nil, err
	}
	switch {
	case !removed:
		return nil, repositories.ErrOrganizationMemberActive
	case !retained:
		return nil, repositories.ErrOrganizationMemberPurgeDue
	}
	return &member, nil
}

// lockPrivateWorkspace locks the person's private workspace in the
// organization and returns its id, or "" when they have none.
func lockPrivateWorkspace(ctx context.Context, tx *sql.Tx, organizationID, userID string) (string, error) {
	var id string
	err := tx.QueryRowContext(ctx, `
		SELECT id FROM teams WHERE organization_id = $1 AND owner_id = $2 AND is_personal
		FOR NO KEY UPDATE`, organizationID, userID).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("failed to lock a private workspace: %w", err)
	}
	return id, nil
}

// RestoreMember implements repositories.OrganizationRepository.
func (r *OrganizationRepository) RestoreMember(
	ctx context.Context, restore repositories.OrganizationMemberRestore, check repositories.OrganizationRemovedMemberCheck,
) (*models.RestoredOrganizationMember, error) {
	var restored *models.RestoredOrganizationMember
	err := r.inTx(ctx, "restoring an organization member", func(tx *sql.Tx) error {
		member, err := lockRemovedMember(ctx, tx, restore.OrganizationID, restore.UserID,
			[]string{restore.ActorID}, check)
		if err != nil {
			return err
		}
		restored = &models.RestoredOrganizationMember{Email: member.email, Role: member.role}
		_, err = tx.ExecContext(ctx, `
			UPDATE organization_members SET removed_at = NULL, purge_after = NULL, updated_at = now()
			WHERE organization_id = $1 AND user_id = $2`, restore.OrganizationID, restore.UserID)
		if err != nil {
			return fmt.Errorf("failed to restore an organization member: %w", err)
		}
		return restoreWorkspace(ctx, tx, restore, member.defaultOrganization, restored)
	})
	if err != nil {
		return nil, err
	}
	return restored, nil
}

// restoreWorkspace gives a restored member their private workspace back and
// records it in restored. Without one, in the default organization it was
// transferred and they get a new one; anywhere else they never had one.
func restoreWorkspace(
	ctx context.Context, tx *sql.Tx, restore repositories.OrganizationMemberRestore, defaultOrganization bool,
	restored *models.RestoredOrganizationMember,
) error {
	var err error
	if restored.WorkspaceID, err = lockPrivateWorkspace(ctx, tx, restore.OrganizationID, restore.UserID); err != nil {
		return err
	}
	if restored.WorkspaceID == "" && defaultOrganization {
		if restored.WorkspaceID, err = createPrivateWorkspace(ctx, tx, restore); err != nil {
			return err
		}
		restored.WorkspaceCreated = true
	}
	if restored.WorkspaceID == "" {
		return nil
	}
	if err := restoreWorkspaceAccess(ctx, tx, restore.OrganizationID, restore.UserID); err != nil {
		return err
	}
	return defaultToWorkspace(ctx, tx, restore.OrganizationID, restore.UserID, restored.WorkspaceID)
}

// createPrivateWorkspace gives a restored member whose workspace was
// transferred a new, empty one. restoreWorkspaceAccess then lets them in.
func createPrivateWorkspace(
	ctx context.Context, tx *sql.Tx, restore repositories.OrganizationMemberRestore,
) (string, error) {
	var id string
	err := tx.QueryRowContext(ctx, `
		INSERT INTO teams (organization_id, owner_id, name, slug, description, is_personal, created_at, updated_at)
		VALUES ($1, $2, $3, $4, $5, true, now(), now())
		RETURNING id`,
		restore.OrganizationID, restore.UserID, restore.Workspace.Name, restore.Workspace.Slug,
		restore.Workspace.Description).Scan(&id)
	if err != nil {
		return "", fmt.Errorf("failed to create a private workspace: %w", err)
	}
	return id, nil
}

// defaultToWorkspace makes the workspace the default team of a restored member
// where they have none.
func defaultToWorkspace(ctx context.Context, tx *sql.Tx, organizationID, userID, workspaceID string) error {
	_, err := tx.ExecContext(ctx, `
		UPDATE organization_members SET default_team_id = $3, updated_at = now()
		WHERE organization_id = $1 AND user_id = $2 AND default_team_id IS NULL`,
		organizationID, userID, workspaceID)
	if err != nil {
		return fmt.Errorf("failed to set the default team of a restored member: %w", err)
	}
	_, err = tx.ExecContext(ctx, `
		UPDATE users SET default_team_id = $2, updated_at = now()
		WHERE id = $1 AND default_team_id IS NULL`, userID, workspaceID)
	if err != nil {
		return fmt.Errorf("failed to set the default team of a restored user: %w", err)
	}
	return nil
}

// TransferMemberWorkspace implements repositories.OrganizationRepository. The
// workspace is converted in place, so everything that hangs off the team comes
// along unchanged.
func (r *OrganizationRepository) TransferMemberWorkspace(
	ctx context.Context, transfer repositories.OrganizationWorkspaceTransfer,
	check repositories.OrganizationRemovedMemberCheck,
) (*models.OrganizationTeam, error) {
	var team *models.OrganizationTeam
	err := r.inTx(ctx, "transferring a private workspace", func(tx *sql.Tx) error {
		member, err := lockRemovedMember(ctx, tx, transfer.OrganizationID, transfer.UserID,
			[]string{transfer.ActorID, transfer.OwnerID}, check)
		if err != nil {
			return err
		}
		teamID, err := lockPrivateWorkspace(ctx, tx, transfer.OrganizationID, transfer.UserID)
		if err != nil {
			return err
		}
		switch {
		case teamID != "":
		case member.defaultOrganization:
			return repositories.ErrOrganizationWorkspaceTransferred
		default:
			return repositories.ErrOrganizationMemberHasNoWorkspace
		}
		if err = convertWorkspace(ctx, tx, teamID, transfer); err != nil {
			return err
		}
		team, err = getOrganizationTeam(ctx, tx, teamID)
		return err
	})
	if err != nil {
		return nil, err
	}
	return team, nil
}

// convertWorkspace makes the workspace a shared team that only its new owner is
// in, ends the removed person's links to its prompts, and stops it being
// anyone's default team.
func convertWorkspace(
	ctx context.Context, tx *sql.Tx, teamID string, transfer repositories.OrganizationWorkspaceTransfer,
) error {
	_, err := tx.ExecContext(ctx, `
		UPDATE teams SET is_personal = false, owner_id = $2, name = $3, slug = $4, description = '', updated_at = now()
		WHERE id = $1`, teamID, transfer.OwnerID, transfer.Name, transfer.Slug)
	if isTeamSlugTaken(err) {
		return repositories.ErrTeamSlugTaken
	}
	if err != nil {
		return fmt.Errorf("failed to convert a private workspace: %w", err)
	}
	// The links the removed person made to its prompts end, as removal ended
	// those to the other shared teams.
	_, err = tx.ExecContext(ctx, `
		DELETE FROM prompt_shares s USING prompts p
		WHERE p.id = s.prompt_id AND p.team_id = $1 AND s.created_by = $2`, teamID, transfer.UserID)
	if err != nil {
		return fmt.Errorf("failed to end the prompt links of a transferred workspace: %w", err)
	}
	// Removal took everyone out of the workspace already; this makes sure.
	if _, err = tx.ExecContext(ctx, `DELETE FROM team_members WHERE team_id = $1`, teamID); err != nil {
		return fmt.Errorf("failed to empty a transferred workspace: %w", err)
	}
	_, err = tx.ExecContext(ctx, `
		INSERT INTO team_members (team_id, organization_id, user_id, role) VALUES ($1, $2, $3, $4)`,
		teamID, transfer.OrganizationID, transfer.OwnerID, models.TeamMemberRoleOwner)
	if err != nil {
		return fmt.Errorf("failed to set the owner of a transferred workspace: %w", err)
	}
	_, err = tx.ExecContext(ctx, `
		UPDATE organization_members SET default_team_id = NULL, updated_at = now()
		WHERE organization_id = $1 AND user_id = $2 AND default_team_id = $3`,
		transfer.OrganizationID, transfer.UserID, teamID)
	if err != nil {
		return fmt.Errorf("failed to clear the default team of a removed member: %w", err)
	}
	_, err = tx.ExecContext(ctx, `
		UPDATE users SET default_team_id = NULL, updated_at = now()
		WHERE id = $1 AND default_team_id = $2`, transfer.UserID, teamID)
	if err != nil {
		return fmt.Errorf("failed to clear the default team of a removed user: %w", err)
	}
	return nil
}

// getOrganizationTeam reads a team as the organization's team list shows it.
func getOrganizationTeam(ctx context.Context, tx *sql.Tx, teamID string) (*models.OrganizationTeam, error) {
	var team models.OrganizationTeam
	err := tx.QueryRowContext(ctx, `
		SELECT t.id, t.name, t.slug, t.description, t.owner_id, u.name, u.email, t.created_at,
			(SELECT count(*) FROM team_members tm WHERE tm.team_id = t.id)
		FROM teams t
		JOIN users u ON u.id = t.owner_id
		WHERE t.id = $1`, teamID).Scan(&team.ID, &team.Name, &team.Slug, &team.Description,
		&team.OwnerID, &team.OwnerName, &team.OwnerEmail, &team.CreatedAt, &team.MemberCount)
	if err != nil {
		return nil, fmt.Errorf("failed to read a transferred workspace: %w", err)
	}
	return &team, nil
}
