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

// errTeamMoveDryRun rolls a finished move back.
var errTeamMoveDryRun = errors.New("dry run")

// teamMoveRun is one move inside its transaction.
type teamMoveRun struct {
	tx  *sql.Tx
	req models.TeamMoveRequest
	// from and to are the policies of the organizations, nil for an unknown one.
	from, to models.TeamOverridePolicy
	// oldProviderID is the organization provider the team was switched to.
	oldProviderID *string
	move          models.TeamMove
}

// MoveTeam implements repositories.AdminOrganizationRepository.
//
// The locks on both organizations hold off everything that takes them first:
// member removals, accepted invitations, changed definitions, embedding switches
// and purges. The lock on the team holds off every row that references it, so a
// member or a resource is added either before the move reads them or after it.
func (r *AdminOrganizationRepository) MoveTeam(
	ctx context.Context, req models.TeamMoveRequest, chooseOwner func([]models.TeamMoveMember) (string, error),
) (*models.TeamMove, error) {
	run := &teamMoveRun{req: req}
	err := runInTx(ctx, r.db, "a team's move", func(tx *sql.Tx) error {
		run.tx = tx
		return run.execute(ctx, chooseOwner)
	})
	if err != nil && !errors.Is(err, errTeamMoveDryRun) {
		return nil, err
	}
	return &run.move, nil
}

func (m *teamMoveRun) execute(
	ctx context.Context, chooseOwner func([]models.TeamMoveMember) (string, error),
) error {
	for _, step := range []func(context.Context) error{
		m.lock,
		m.checkNoActiveShares,
		m.deleteTargetedOrganizationFreshnessRules,
		func(ctx context.Context) error { return m.moveMembers(ctx, chooseOwner) },
		m.endAccess,
		m.copyDefinitions,
		m.settings,
		m.countOldCredentials,
		m.search,
	} {
		if err := step(ctx); err != nil {
			return err
		}
	}
	if m.req.DryRun {
		return errTeamMoveDryRun
	}
	return nil
}

// lock locks the organizations and then the team.
func (m *teamMoveRun) lock(ctx context.Context) error {
	if err := m.lockOrganizations(ctx); err != nil {
		return err
	}
	var personal bool
	err := m.tx.QueryRowContext(ctx, `
		SELECT name, slug, owner_id, is_personal, organization_embedding_provider_id
		FROM teams WHERE id = $1 AND organization_id = $2 FOR UPDATE`, m.req.TeamID, m.req.FromOrganizationID).
		Scan(&m.move.TeamName, &m.move.TeamSlug, &m.move.PreviousOwnerID, &personal, &m.oldProviderID)
	if err != nil {
		return mapNoRows(fmt.Errorf("failed to lock a team to move: %w", err), repositories.ErrTeamNotFound)
	}
	if personal {
		return repositories.ErrTeamMovePrivateWorkspace
	}
	if m.req.Slug != "" {
		m.move.TeamSlug = m.req.Slug
	}
	return nil
}

// checkNoActiveShares refuses to move a team that participates in any active
// team share (as source or target) until those shares are removed (#1705).
func (m *teamMoveRun) checkNoActiveShares(ctx context.Context) error {
	var hasShares bool
	err := m.tx.QueryRowContext(ctx, `
		SELECT EXISTS (
			SELECT 1 FROM team_shares
			WHERE source_team_id = $1 OR target_team_id = $1
		)`, m.req.TeamID).Scan(&hasShares)
	if err != nil {
		return fmt.Errorf("failed to check active shares of a team to move: %w", err)
	}
	if hasShares {
		return repositories.ErrTeamMoveHasActiveShares
	}
	return nil
}

// lockOrganizations takes the locks in one order for every move, so two of them
// cannot deadlock.
func (m *teamMoveRun) lockOrganizations(ctx context.Context) error {
	rows, err := m.tx.QueryContext(ctx, `
		SELECT id, name, status, allow_team_overrides FROM organizations
		WHERE id = ANY($1) ORDER BY id FOR NO KEY UPDATE`,
		pq.Array([]string{m.req.FromOrganizationID, m.req.ToOrganizationID}))
	if err != nil {
		return fmt.Errorf("failed to lock the organizations of a team move: %w", err)
	}
	defer rows.Close() //nolint:errcheck
	suspended := false
	for rows.Next() {
		status, scanErr := m.scanOrganization(rows)
		if scanErr != nil {
			return scanErr
		}
		suspended = suspended || status != models.OrganizationStatusActive
	}
	if err = rows.Err(); err != nil {
		return fmt.Errorf("error iterating the organizations of a team move: %w", err)
	}
	switch {
	case m.from == nil:
		return repositories.ErrOrganizationNotFound
	case m.to == nil:
		return repositories.ErrTeamMoveDestinationNotFound
	case suspended:
		return repositories.ErrTeamMoveOrganizationSuspended
	}
	return nil
}

func (m *teamMoveRun) scanOrganization(rows *sql.Rows) (models.OrganizationStatus, error) {
	var id, name string
	var status models.OrganizationStatus
	var raw []byte
	if err := rows.Scan(&id, &name, &status, &raw); err != nil {
		return "", fmt.Errorf("failed to scan an organization of a team move: %w", err)
	}
	policy, err := models.ParseTeamOverridePolicy(raw)
	if err != nil {
		return "", err
	}
	if id == m.req.FromOrganizationID {
		m.move.FromOrganizationName, m.from = name, policy.Normalized()
	} else {
		m.move.ToOrganizationName, m.to = name, policy.Normalized()
	}
	return status, nil
}

// moveMembers moves the team and those of its members who are in the
// destination, and ends the other memberships.
func (m *teamMoveRun) moveMembers(
	ctx context.Context, chooseOwner func([]models.TeamMoveMember) (string, error),
) error {
	err := m.readMembers(ctx)
	if err != nil {
		return err
	}
	if m.move.OwnerID, err = chooseOwner(m.move.Members); err != nil {
		return err
	}
	for i := range m.move.Members {
		if m.move.Members[i].UserID == m.move.OwnerID {
			m.move.Members[i].Role = models.TeamMemberRoleOwner
		}
	}
	// One statement, because team_members references the team together with its
	// organization, which is checked when the statement ends.
	_, err = m.tx.ExecContext(ctx, `
		WITH moved AS (
			UPDATE teams SET organization_id = $2, owner_id = $3, slug = $4,
				organization_embedding_provider_id = NULL, updated_at = now()
			WHERE id = $1
		), left_behind AS (
			DELETE FROM team_members WHERE team_id = $1 AND user_id = ANY($5::uuid[])
		)
		UPDATE team_members
		SET (organization_id, role, updated_at) = ($2, CASE WHEN user_id = $3 THEN $6 ELSE role END, now())
		WHERE team_id = $1 AND NOT user_id = ANY($5::uuid[])`,
		m.req.TeamID, m.req.ToOrganizationID, m.move.OwnerID, m.move.TeamSlug, pq.Array(m.leaving()),
		models.TeamMemberRoleOwner)
	if isTeamSlugTaken(err) {
		return repositories.ErrTeamSlugTaken
	}
	if err != nil {
		return fmt.Errorf("failed to move a team: %w", err)
	}
	return nil
}

func (m *teamMoveRun) readMembers(ctx context.Context) error {
	rows, err := m.tx.QueryContext(ctx, `
		SELECT tm.user_id, u.email, u.name, tm.role, tm.created_at, om.user_id IS NOT NULL
		FROM team_members tm
		JOIN users u ON u.id = tm.user_id
		LEFT JOIN organization_members om
			ON om.organization_id = $2 AND om.user_id = tm.user_id AND om.removed_at IS NULL
		WHERE tm.team_id = $1
		ORDER BY tm.created_at, tm.user_id`, m.req.TeamID, m.req.ToOrganizationID)
	if err != nil {
		return fmt.Errorf("failed to list the members of a team to move: %w", err)
	}
	defer rows.Close() //nolint:errcheck
	for rows.Next() {
		var member models.TeamMoveMember
		if err := rows.Scan(&member.UserID, &member.Email, &member.Name, &member.Role, &member.JoinedAt,
			&member.Stays); err != nil {
			return fmt.Errorf("failed to scan a member of a team to move: %w", err)
		}
		m.move.Members = append(m.move.Members, member)
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("error iterating the members of a team to move: %w", err)
	}
	return nil
}

func (m *teamMoveRun) leaving() []string {
	ids := make([]string, 0)
	for _, member := range m.move.Members {
		if !member.Stays {
			ids = append(ids, member.UserID)
		}
	}
	return ids
}

// endAccess ends what leads to the team from the old organization.
func (m *teamMoveRun) endAccess(ctx context.Context) error {
	// Cross-team relations referencing teams in the source organization must
	// not survive the move across organizations (#1711). Both directions are
	// cleaned up: outgoing links owned by the moved team to another team, and
	// links from another team in the source organization targeting the moved team.
	if _, err := m.tx.ExecContext(ctx, `
		DELETE FROM resource_relations
		WHERE (team_id = $1 AND target_team_id IS NOT NULL)
		   OR target_team_id = $1`,
		m.req.TeamID); err != nil {
		return fmt.Errorf("failed to remove cross-team relations of a moved team: %w", err)
	}
	// Cross-team prompt references involving the moved team must not survive
	// the move across organizations (#1712). Both directions are deleted while
	// keeping same-team references intact.
	if _, err := m.tx.ExecContext(ctx, `
		DELETE FROM prompt_references pr
		USING prompts src, prompts dst
		WHERE pr.prompt_id = src.id
		  AND pr.referenced_prompt_id = dst.id
		  AND src.team_id <> dst.team_id
		  AND (src.team_id = $1 OR dst.team_id = $1)`,
		m.req.TeamID); err != nil {
		return fmt.Errorf("failed to remove cross-team prompt references of a moved team: %w", err)
	}
	// As when a member is removed from an organization (deletePromptShares).
	_, err := m.tx.ExecContext(ctx, `
		DELETE FROM prompt_shares s USING prompts p
		WHERE p.id = s.prompt_id AND p.team_id = $1 AND s.created_by = ANY($2::uuid[])`,
		m.req.TeamID, pq.Array(m.leaving()))
	if err != nil {
		return fmt.Errorf("failed to end the prompt links of a moved team: %w", err)
	}
	// The default team there becomes the person's private workspace.
	_, err = m.tx.ExecContext(ctx, `
		UPDATE organization_members om SET updated_at = now(), default_team_id = (
			SELECT t.id FROM teams t
			WHERE t.organization_id = om.organization_id AND t.owner_id = om.user_id AND t.is_personal)
		WHERE om.organization_id = $1 AND om.default_team_id = $2`, m.req.FromOrganizationID, m.req.TeamID)
	if err != nil {
		return fmt.Errorf("failed to replace a moved team as default team: %w", err)
	}
	result, err := m.tx.ExecContext(ctx, `
		UPDATE organization_invitations SET updated_at = now(), team_assignments = (
			SELECT COALESCE(jsonb_agg(a.value ORDER BY a.ordinality), '[]')
			FROM jsonb_array_elements(team_assignments) WITH ORDINALITY a
			WHERE a.value ->> 'team_id' <> $2)
		WHERE organization_id = $1 AND status = $3
			AND team_assignments @> jsonb_build_array(jsonb_build_object('team_id', $2::text))`,
		m.req.FromOrganizationID, m.req.TeamID, models.InvitationStatusPending)
	if err != nil {
		return fmt.Errorf("failed to take a moved team out of invitations: %w", err)
	}
	changed, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("failed to count the invitations a moved team was in: %w", err)
	}
	m.move.InvitationsChanged = int(changed)
	return nil
}

// Both copy what the team's resources use of the old organization's ($2)
// definitions, unless the team or the destination ($3) defines the slug.
const (
	copyMovedTeamStatusesSQL = `
		WITH used AS (
			SELECT 'prompt' AS resource_type, status FROM prompts WHERE team_id = $1
			UNION SELECT 'artifact', status FROM artifacts WHERE team_id = $1
			UNION SELECT 'blueprint', status FROM blueprints WHERE team_id = $1
			UNION SELECT 'memory', status FROM memories WHERE team_id = $1
		)
		INSERT INTO team_statuses (team_id, resource_type, slug, name, created_by)
		SELECT $1, s.resource_type, s.slug, s.name, s.created_by
		FROM team_statuses s
		JOIN used ON used.resource_type = s.resource_type AND used.status = s.slug
		WHERE s.organization_id = $2 AND NOT EXISTS (
			SELECT 1 FROM team_statuses d
			WHERE d.resource_type = s.resource_type AND d.slug = s.slug
				AND (d.team_id = $1 OR d.organization_id = $3))
		RETURNING resource_type, slug, name`

	copyMovedTeamTypesSQL = `
		INSERT INTO types (team_id, resource_type, slug, name, is_system, created_by)
		SELECT $1, y.resource_type, y.slug, y.name, false, y.created_by
		FROM types y
		WHERE y.organization_id = $2 AND y.resource_type = 'artifacts'
			AND EXISTS (SELECT 1 FROM artifacts a WHERE a.team_id = $1 AND a.type = y.slug)
			AND NOT EXISTS (
				SELECT 1 FROM types d
				WHERE d.resource_type = y.resource_type AND d.slug = y.slug
					AND (d.team_id = $1 OR d.organization_id = $3))
		RETURNING resource_type, slug, name`
)

// copyDefinitions lets the resources keep their statuses and types.
func (m *teamMoveRun) copyDefinitions(ctx context.Context) (err error) {
	if m.move.Statuses, err = m.copyInto(ctx, copyMovedTeamStatusesSQL); err != nil {
		return err
	}
	m.move.Types, err = m.copyInto(ctx, copyMovedTeamTypesSQL)
	return err
}

func (m *teamMoveRun) copyInto(ctx context.Context, query string) ([]models.TeamMoveDefinition, error) {
	rows, err := m.tx.QueryContext(ctx, query, m.req.TeamID, m.req.FromOrganizationID, m.req.ToOrganizationID)
	if err != nil {
		return nil, fmt.Errorf("failed to copy definitions to a moved team: %w", err)
	}
	defer rows.Close() //nolint:errcheck
	var copied []models.TeamMoveDefinition
	for rows.Next() {
		var d models.TeamMoveDefinition
		if err := rows.Scan(&d.ResourceType, &d.Slug, &d.Name); err != nil {
			return nil, fmt.Errorf("failed to scan a copied definition: %w", err)
		}
		copied = append(copied, d)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("error iterating copied definitions: %w", err)
	}
	return copied, nil
}

// settings ends the use of the old organization's model providers, reports the
// team's own settings the destination does not allow, and reschedules the
// freshness evaluation, whose interval and rules may come from the organization.
func (m *teamMoveRun) settings(ctx context.Context) error {
	result, err := m.tx.ExecContext(ctx, `
		UPDATE team_ai_summary_settings s SET model_provider_id = NULL, version = version + 1, updated_at = now()
		WHERE s.team_id = $1 AND EXISTS (
			SELECT 1 FROM model_providers p WHERE p.id = s.model_provider_id AND p.organization_id = $2)`,
		m.req.TeamID, m.req.FromOrganizationID)
	if err != nil {
		return fmt.Errorf("failed to clear the model provider of a moved team: %w", err)
	}
	cleared, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("failed to clear the model provider of a moved team: %w", err)
	}
	m.move.AISummaryProviderCleared = cleared > 0

	var providers, search, summary, email, github, freshness bool
	err = m.tx.QueryRowContext(ctx, `
		SELECT EXISTS (SELECT 1 FROM model_providers WHERE team_id = $1),
			EXISTS (SELECT 1 FROM team_search_settings WHERE team_id = $1),
			EXISTS (SELECT 1 FROM team_ai_summary_settings WHERE team_id = $1),
			EXISTS (SELECT 1 FROM team_email_providers WHERE team_id = $1),
			EXISTS (SELECT 1 FROM github_app_configs WHERE team_id = $1),
			EXISTS (SELECT 1 FROM team_freshness_settings WHERE team_id = $1)
				OR EXISTS (SELECT 1 FROM freshness_rules WHERE team_id = $1)`, m.req.TeamID).
		Scan(&providers, &search, &summary, &email, &github, &freshness)
	if err != nil {
		return fmt.Errorf("failed to read the settings of a moved team: %w", err)
	}
	own := map[models.OrganizationSettingGroup]bool{
		models.OrganizationSettingGroupModelProviders: providers,
		models.OrganizationSettingGroupSearch:         search,
		models.OrganizationSettingGroupAISummary:      summary,
		models.OrganizationSettingGroupEmail:          email,
		models.OrganizationSettingGroupGitHub:         github,
		models.OrganizationSettingGroupFreshness:      freshness,
	}
	for _, group := range models.AllOrganizationSettingGroups() {
		if own[group] && m.from.Allows(group) && !m.to.Allows(group) {
			m.move.SettingsInactive = append(m.move.SettingsInactive, group)
		}
	}
	_, _, err = freshnessScheduleSync{teamID: &m.req.TeamID, makeDue: true}.run(ctx, m.tx)
	return err
}

// deleteTargetedOrganizationFreshnessRules removes organization freshness rules
// in the source organization that targeted the moved team (or one of its
// projects), along with any stale references to them (#1999).
func (m *teamMoveRun) deleteTargetedOrganizationFreshnessRules(ctx context.Context) error {
	deletedIDs, err := m.collectDeletedTargetedOrgRules(ctx)
	if err != nil {
		return err
	}
	for _, ruleID := range deletedIDs {
		if _, err = removeFreshnessRule(ctx, m.tx, ruleID); err != nil {
			return fmt.Errorf("failed to strip deleted organization freshness rule %s: %w", ruleID, err)
		}
	}
	return nil
}

func (m *teamMoveRun) collectDeletedTargetedOrgRules(ctx context.Context) (deletedIDs []string, err error) {
	rows, err := m.tx.QueryContext(ctx, `
		DELETE FROM organization_freshness_rules
		WHERE organization_id = $1 AND team_id = $2
		RETURNING id`, m.req.FromOrganizationID, m.req.TeamID)
	if err != nil {
		return nil, fmt.Errorf("failed to delete targeted organization freshness rules for moved team: %w", err)
	}
	defer func() {
		if closeErr := rows.Close(); closeErr != nil && err == nil {
			err = fmt.Errorf("failed to close deleted organization freshness rule rows: %w", closeErr)
		}
	}()
	for rows.Next() {
		var ruleID string
		if scanErr := rows.Scan(&ruleID); scanErr != nil {
			return nil, fmt.Errorf("failed to scan deleted organization freshness rule id: %w", scanErr)
		}
		deletedIDs = append(deletedIDs, ruleID)
	}
	if err = rows.Err(); err != nil {
		return nil, fmt.Errorf("error iterating deleted organization freshness rules: %w", err)
	}
	return deletedIDs, nil
}

func (m *teamMoveRun) countOldCredentials(ctx context.Context) error {
	err := m.tx.QueryRowContext(ctx, `
		SELECT count(*) FROM team_members tm
		WHERE tm.team_id = $1 AND (
			EXISTS (SELECT 1 FROM api_keys k WHERE k.organization_id = $2 AND k.user_id = tm.user_id)
			OR EXISTS (
				SELECT 1 FROM oauth_refresh_tokens r
				WHERE r.organization_id = $2 AND r.subject = tm.user_id::text AND r.active AND r.expires_at > now()))`,
		m.req.TeamID, m.req.FromOrganizationID).Scan(&m.move.MembersWithOldCredentials)
	if err != nil {
		return fmt.Errorf("failed to count the credentials of a moved team: %w", err)
	}
	return nil
}

// search moves the team onto the destination's embedding provider. A team with
// a provider of its own keeps using that one. Embeddings of a model that is not
// used any more are deleted: kept, they would be out of date when a later
// provider brings the same model back.
func (m *teamMoveRun) search(ctx context.Context) error {
	if _, err := m.tx.ExecContext(ctx, `DELETE FROM embedding_switches WHERE team_id = $1`, m.req.TeamID); err != nil {
		return fmt.Errorf("failed to end the embedding switch of a moved team: %w", err)
	}
	var ownProvider, sameModel bool
	provider, err := getOrganizationEmbeddingProvider(ctx, m.tx, m.req.ToOrganizationID)
	if err != nil && !errors.Is(err, repositories.ErrEmbeddingProviderNotFound) {
		return err
	}
	model := ""
	if provider != nil {
		model = provider.Model
	}
	err = m.tx.QueryRowContext(ctx, `
		SELECT EXISTS (SELECT 1 FROM embedding_providers WHERE team_id = $1),
			EXISTS (SELECT 1 FROM embedding_providers WHERE id = $2 AND organization_id = $3 AND model = $4)`,
		m.req.TeamID, m.oldProviderID, m.req.FromOrganizationID, model).Scan(&ownProvider, &sameModel)
	if err != nil {
		return fmt.Errorf("failed to read the embedding provider of a moved team: %w", err)
	}
	if ownProvider {
		m.move.Search = models.TeamMoveSearchUnchanged
		return nil
	}
	if sameModel {
		m.move.Search = models.TeamMoveSearchUnchanged
		_, err = m.tx.ExecContext(ctx,
			`UPDATE teams SET organization_embedding_provider_id = $2 WHERE id = $1`, m.req.TeamID, provider.ID)
		if err != nil {
			return fmt.Errorf("failed to set the embedding provider of a moved team: %w", err)
		}
		return nil
	}
	if _, err = m.tx.ExecContext(ctx, `DELETE FROM embeddings WHERE team_id = $1`, m.req.TeamID); err != nil {
		return fmt.Errorf("failed to delete the embeddings of a moved team: %w", err)
	}
	if provider == nil {
		m.move.Search = models.TeamMoveSearchKeywordOnly
		return nil
	}
	m.move.Search = models.TeamMoveSearchReembedding
	return insertSwitches(ctx, m.tx, provider, m.req.RequestedBy, []models.EmbeddingSwitchTeam{{TeamID: m.req.TeamID}})
}
