package postgres

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"

	"github.com/vibexp/vibexp/internal/models"
	"github.com/vibexp/vibexp/internal/repositories"
)

const freshnessGroup = models.OrganizationSettingGroupFreshness

// ReplaceTeamOverridePolicy implements repositories.OrganizationRepository.
// The organization row is locked first, so two replacements take turns, each
// sees the policy the other committed, and turning a switched-off group back on
// is refused atomically (#1994). A change of the freshness group changes which
// rules and interval apply to the teams, so their schedules follow it.
func (r *OrganizationRepository) ReplaceTeamOverridePolicy(
	ctx context.Context, organizationID string, policy models.TeamOverridePolicy,
) (models.TeamOverridePolicy, error) {
	normalized := policy.Normalized()
	stored, err := json.Marshal(normalized)
	if err != nil {
		return nil, fmt.Errorf("failed to encode team override policy: %w", err)
	}

	var previous models.TeamOverridePolicy
	err = r.inTx(ctx, "team override policy update", func(tx *sql.Tx) error {
		var txErr error
		previous, txErr = swapTeamOverridePolicy(ctx, tx, organizationID, normalized, stored)
		if txErr != nil || previous.Allows(freshnessGroup) == normalized.Allows(freshnessGroup) {
			return txErr
		}
		if txErr = lockOrganizationTeams(ctx, tx, organizationID); txErr != nil {
			return txErr
		}
		return syncOrganizationFreshnessSchedules(ctx, tx, organizationID)
	})
	if err != nil {
		return nil, err
	}
	return previous, nil
}

// swapTeamOverridePolicy locks the organization, verifies that no switched-off
// group is being turned back on, stores the encoded policy and returns the
// policy that was there.
func swapTeamOverridePolicy(
	ctx context.Context, tx *sql.Tx, organizationID string, next models.TeamOverridePolicy, stored []byte,
) (models.TeamOverridePolicy, error) {
	var raw json.RawMessage
	err := tx.QueryRowContext(ctx,
		`SELECT allow_team_overrides FROM organizations WHERE id = $1 FOR NO KEY UPDATE`, organizationID).Scan(&raw)
	if err != nil {
		return nil, mapNoRows(
			fmt.Errorf("failed to lock organization: %w", err), repositories.ErrOrganizationNotFound)
	}
	previous, err := models.ParseTeamOverridePolicy(raw)
	if err != nil {
		return nil, err
	}
	if reenabled := previous.ReenabledGroups(next); len(reenabled) > 0 {
		return nil, &repositories.TeamOverrideReenableError{Groups: reenabled}
	}
	_, err = tx.ExecContext(ctx,
		`UPDATE organizations SET allow_team_overrides = $2, updated_at = CURRENT_TIMESTAMP WHERE id = $1`,
		organizationID, stored)
	if err != nil {
		return nil, fmt.Errorf("failed to store team override policy: %w", err)
	}
	return previous, nil
}

// GetTeamOverridePolicyForTeam implements repositories.OrganizationRepository.
func (r *OrganizationRepository) GetTeamOverridePolicyForTeam(
	ctx context.Context, teamID string,
) (*models.OrganizationTeamOverridePolicy, error) {
	var (
		out models.OrganizationTeamOverridePolicy
		raw json.RawMessage
	)
	err := r.db.QueryRowContext(ctx,
		`SELECT o.id, o.allow_team_overrides, t.is_personal
		FROM teams t
		JOIN organizations o ON o.id = t.organization_id
		WHERE t.id = $1`, teamID).Scan(&out.OrganizationID, &raw, &out.PrivateWorkspace)
	if err != nil {
		return nil, mapNoRows(
			fmt.Errorf("failed to get the team override policy of a team: %w", err), repositories.ErrTeamNotFound)
	}
	if out.Policy, err = models.ParseTeamOverridePolicy(raw); err != nil {
		return nil, err
	}
	return &out, nil
}
