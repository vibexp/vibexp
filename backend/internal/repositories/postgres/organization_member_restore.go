package postgres

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/lib/pq"

	"github.com/vibexp/vibexp/internal/models"
	"github.com/vibexp/vibexp/internal/repositories"
)

// workspacePurgeLockID is the advisory lock that keeps replicas from purging
// the same workspaces at once (#1747). Like auditPurgeLockID it only has to be
// unique among the advisory lock ids this application uses.
const workspacePurgeLockID int64 = 0x7662_7773_7072_6772 // "vbwsprgr"

// inTx runs fn in a transaction and commits when it returns nil; what names the
// work in errors.
func (r *OrganizationRepository) inTx(ctx context.Context, what string, fn func(tx *sql.Tx) error) error {
	return runInTx(ctx, r.db, what, fn)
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
		restored.WorkspaceID, restored.WorkspaceCreated, err = restoreWorkspace(
			ctx, tx, restore.OrganizationID, restore.UserID, restore.Workspace, member.defaultOrganization)
		return err
	})
	if err != nil {
		return nil, err
	}
	return restored, nil
}

// restoreWorkspace gives a member who is back in the organization (restored,
// or invited again) their private workspace back, and returns its id and
// whether it was created. Without one, in the default organization it was
// transferred and they get a new one, drafted as workspace; anywhere else they
// never had one and the id is "". The organization must be locked.
func restoreWorkspace(
	ctx context.Context, tx *sql.Tx, organizationID, userID string, workspace models.Team, defaultOrganization bool,
) (workspaceID string, created bool, err error) {
	if workspaceID, err = lockPrivateWorkspace(ctx, tx, organizationID, userID); err != nil {
		return "", false, err
	}
	if workspaceID == "" && defaultOrganization {
		if workspaceID, err = createPrivateWorkspace(ctx, tx, organizationID, userID, workspace); err != nil {
			return "", false, err
		}
		created = true
	}
	if workspaceID == "" {
		return "", false, nil
	}
	if err := restoreWorkspaceAccess(ctx, tx, organizationID, userID); err != nil {
		return "", false, err
	}
	if err := defaultToWorkspace(ctx, tx, organizationID, userID, workspaceID); err != nil {
		return "", false, err
	}
	return workspaceID, created, nil
}

// createPrivateWorkspace gives a member whose workspace was transferred a new,
// empty one. restoreWorkspaceAccess then lets them in.
func createPrivateWorkspace(
	ctx context.Context, tx *sql.Tx, organizationID, userID string, workspace models.Team,
) (string, error) {
	var id string
	err := tx.QueryRowContext(ctx, `
		INSERT INTO teams (organization_id, owner_id, name, slug, description, is_personal, created_at, updated_at,
		                   organization_embedding_provider_id)
		VALUES ($1, $2, $3, $4, $5, true, now(), now(),
		        (SELECT ep.id FROM embedding_providers ep WHERE ep.organization_id = $1))
		RETURNING id`,
		organizationID, userID, workspace.Name, workspace.Slug, workspace.Description).Scan(&id)
	if err != nil {
		return "", fmt.Errorf("failed to create a private workspace: %w", err)
	}
	return id, nil
}

// defaultToWorkspace makes the workspace the default team of a member who is
// back in the organization where they have none.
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
		if team, err = getOrganizationTeam(ctx, tx, teamID); err != nil {
			return err
		}
		return insertTransferEvent(ctx, tx, transfer.Event, team)
	})
	if err != nil {
		return nil, err
	}
	return team, nil
}

// insertTransferEvent stores the audit event of a transfer with it, so that no
// workspace is ever shared without the event that hides its private past.
func insertTransferEvent(
	ctx context.Context, tx *sql.Tx, prepared *models.AuditEvent, team *models.OrganizationTeam,
) error {
	if prepared == nil {
		return errors.New("a workspace transfer needs its audit event")
	}
	event := *prepared // a transfer refused for its slug is tried again
	event.TeamID, event.TeamName = &team.ID, &team.Name
	event.ResourceID, event.ResourceName = &team.ID, &team.Name
	return insertAuditEvent(ctx, tx, &event)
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

// ListWorkspacesDueForPurge implements repositories.OrganizationRepository. It
// keys on removed_at, so a member invited back is never purged.
func (r *OrganizationRepository) ListWorkspacesDueForPurge(
	ctx context.Context, except []string, limit int,
) ([]models.PurgeDueWorkspace, error) {
	if except == nil {
		except = []string{}
	}
	rows, err := r.db.QueryContext(ctx, `
		SELECT om.organization_id, om.user_id, t.id, t.name
		FROM organization_members om
		JOIN teams t ON t.organization_id = om.organization_id AND t.owner_id = om.user_id AND t.is_personal
		WHERE om.removed_at IS NOT NULL AND om.purge_after <= now() AND NOT (t.id = ANY($1::uuid[]))
		ORDER BY om.purge_after, t.id
		LIMIT $2`, pq.Array(except), limit)
	if err != nil {
		return nil, fmt.Errorf("failed to list workspaces due for purge: %w", err)
	}
	defer rows.Close() //nolint:errcheck

	var due []models.PurgeDueWorkspace
	for rows.Next() {
		var w models.PurgeDueWorkspace
		if err := rows.Scan(&w.OrganizationID, &w.UserID, &w.TeamID, &w.TeamName); err != nil {
			return nil, fmt.Errorf("failed to scan a workspace due for purge: %w", err)
		}
		due = append(due, w)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("error iterating workspaces due for purge: %w", err)
	}
	return due, nil
}

// PurgeWorkspace implements repositories.OrganizationRepository. Deleting the
// team cascades to everything in it: resources, embeddings, attachment rows.
func (r *OrganizationRepository) PurgeWorkspace(
	ctx context.Context, workspace models.PurgeDueWorkspace, deleteObjects func(keys []string) error,
) (bool, error) {
	purged := false
	err := r.inTx(ctx, "purging a private workspace", func(tx *sql.Tx) error {
		due, err := lockDueWorkspace(ctx, tx, workspace)
		if err != nil || !due {
			return err
		}
		keys, err := attachmentObjectKeys(ctx, tx, workspace.TeamID)
		if err != nil {
			return err
		}
		if err := deleteObjects(keys); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM teams WHERE id = $1`, workspace.TeamID); err != nil {
			return fmt.Errorf("failed to delete a private workspace: %w", err)
		}
		purged = true
		return nil
	})
	if err != nil {
		return false, err
	}
	return purged, nil
}

// lockDueWorkspace locks the organization, the membership and the workspace,
// and reports whether the workspace is still the private one of a member whose
// retention has ended.
func lockDueWorkspace(ctx context.Context, tx *sql.Tx, workspace models.PurgeDueWorkspace) (bool, error) {
	var locked string
	err := tx.QueryRowContext(ctx, `SELECT id FROM organizations WHERE id = $1 FOR NO KEY UPDATE`,
		workspace.OrganizationID).Scan(&locked)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("failed to lock organization: %w", err)
	}
	err = tx.QueryRowContext(ctx, `
		SELECT om.user_id
		FROM organization_members om
		JOIN teams t ON t.organization_id = om.organization_id AND t.owner_id = om.user_id AND t.is_personal
		WHERE om.organization_id = $1 AND om.user_id = $2 AND t.id = $3
		  AND om.removed_at IS NOT NULL AND om.purge_after <= now()
		FOR NO KEY UPDATE OF om, t`,
		workspace.OrganizationID, workspace.UserID, workspace.TeamID).Scan(&locked)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("failed to lock a workspace due for purge: %w", err)
	}
	return true, nil
}

// attachmentObjectKeys returns the stored objects of the team's attachments.
func attachmentObjectKeys(ctx context.Context, tx *sql.Tx, teamID string) ([]string, error) {
	rows, err := tx.QueryContext(ctx, `SELECT gcs_object_key FROM attachments WHERE team_id = $1 ORDER BY id`, teamID)
	if err != nil {
		return nil, fmt.Errorf("failed to list the attachments of a workspace: %w", err)
	}
	return scanObjectKeys(rows)
}

// scanObjectKeys reads rows of one attachment object key, and closes them.
func scanObjectKeys(rows *sql.Rows) ([]string, error) {
	defer rows.Close() //nolint:errcheck

	var keys []string
	for rows.Next() {
		var key string
		if err := rows.Scan(&key); err != nil {
			return nil, fmt.Errorf("failed to scan an attachment key: %w", err)
		}
		keys = append(keys, key)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("error iterating attachment keys: %w", err)
	}
	return keys, nil
}

// TryWorkspacePurgeLock implements repositories.OrganizationRepository.
func (r *OrganizationRepository) TryWorkspacePurgeLock(ctx context.Context) (bool, func() error, error) {
	return tryAdvisoryLock(ctx, r.db, workspacePurgeLockID, "workspace purge")
}
