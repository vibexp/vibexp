package services

import (
	"context"
	"errors"
	"fmt"
	"log/slog"

	"github.com/vibexp/vibexp/internal/models"
	"github.com/vibexp/vibexp/internal/repositories"
)

// settingTiers reads the team and organization rows of one setting group whose
// override is a whole row (#1757). V is the profile a row holds. The instance
// tier always has a value, so callers pass it in.
type settingTiers[V any] struct {
	group     models.OrganizationSettingGroup
	overrides TeamOverrideChecker
	// team and organization return nil when nothing is stored.
	team, organization func(ctx context.Context, id string) (*V, error)
}

// inheritedTier is what a team gets from its organization for one group.
type inheritedTier[V any] struct {
	// OverrideAllowed says whether the team may have a row of its own.
	OverrideAllowed bool
	// Organization is the organization's row, nil when it has none.
	Organization *V
}

// effectiveSetting is the row in effect for a team and the tier it comes from.
type effectiveSetting[V any] struct {
	Source models.SettingSource
	Values V
}

func (t settingTiers[V]) policy(ctx context.Context, teamID string) (*models.OrganizationTeamOverridePolicy, error) {
	if t.overrides == nil {
		return nil, errors.New("team override policy is not configured")
	}
	scope, err := t.overrides.ForTeam(ctx, teamID)
	if err != nil {
		return nil, fmt.Errorf("resolve the team override policy: %w", err)
	}
	return scope, nil
}

// inherited reads the policy and the organization's row.
func (t settingTiers[V]) inherited(ctx context.Context, teamID string) (inheritedTier[V], error) {
	scope, err := t.policy(ctx, teamID)
	if err != nil {
		return inheritedTier[V]{}, err
	}
	row, err := t.organization(ctx, scope.OrganizationID)
	if err != nil {
		return inheritedTier[V]{}, fmt.Errorf("read the organization's settings: %w", err)
	}
	return inheritedTier[V]{OverrideAllowed: scope.Policy.Allows(t.group), Organization: row}, nil
}

// own reads the team's row, or nil without a read when it may not have one.
func (t settingTiers[V]) own(ctx context.Context, teamID string, from inheritedTier[V]) (*V, error) {
	if !from.OverrideAllowed {
		return nil, nil
	}
	row, err := t.team(ctx, teamID)
	if err != nil {
		return nil, fmt.Errorf("read the team's settings: %w", err)
	}
	return row, nil
}

// pick applies the precedence of models.ResolveSettingSource to rows that were
// read already.
func (t settingTiers[V]) pick(own *V, from inheritedTier[V], instance V) effectiveSetting[V] {
	policy := models.TeamOverridePolicy{t.group: from.OverrideAllowed}
	source := models.ResolveSettingSource(policy, t.group, models.SettingTiers{
		Team: own != nil, Organization: from.Organization != nil, Instance: true,
	})
	switch source {
	case models.SettingSourceTeam:
		return effectiveSetting[V]{Source: source, Values: *own}
	case models.SettingSourceOrganization:
		return effectiveSetting[V]{Source: source, Values: *from.Organization}
	default:
		return effectiveSetting[V]{Source: models.SettingSourceInstance, Values: instance}
	}
}

// resolveOpen returns the row in effect and FAILS OPEN: a tier that cannot be
// read is logged and skipped. Without the policy neither the organization nor
// the right to override is known, so that failure yields the instance values;
// a team row is never used on a guess.
func (t settingTiers[V]) resolveOpen(
	ctx context.Context, logger *slog.Logger, teamID string, instance V,
) effectiveSetting[V] {
	warn := func(msg string, err error) {
		logger.With("team_id", teamID, "setting_group", string(t.group), "error", err).Warn(msg)
	}
	scope, err := t.policy(ctx, teamID)
	if err != nil {
		warn("failed to read the team override policy; falling back to instance defaults", err)
		return t.pick(nil, inheritedTier[V]{}, instance)
	}
	from := inheritedTier[V]{OverrideAllowed: scope.Policy.Allows(t.group)}
	var own *V
	if from.OverrideAllowed {
		if own, err = t.team(ctx, teamID); err != nil {
			warn("failed to read the team's settings; falling back to the inherited ones", err)
			own = nil
		}
	}
	if own == nil {
		if from.Organization, err = t.organization(ctx, scope.OrganizationID); err != nil {
			warn("failed to read the organization's settings; falling back to instance defaults", err)
			from.Organization = nil
		}
	}
	return t.pick(own, from, instance)
}

// inheritedAudit returns the values a team without a row gets, as audit values,
// and the marker of where they come from.
func (t settingTiers[V]) inheritedAudit(
	ctx context.Context, teamID string, instance func(context.Context) (V, error), audited func(V) map[string]any,
) (values map[string]any, source string, err error) {
	from, err := t.inherited(ctx, teamID)
	if err != nil {
		return nil, "", err
	}
	if from.Organization != nil {
		return audited(*from.Organization), teamSettingsSourceOrganizationDefault, nil
	}
	defaults, err := instance(ctx)
	if err != nil {
		return nil, "", fmt.Errorf("read the instance defaults: %w", err)
	}
	return audited(defaults), teamSettingsSourceInstanceDefault, nil
}

// authorizeTeamOverride refuses a team's write while its organization does not
// let teams override group. A missing or unreadable policy is an error.
func authorizeTeamOverride(
	ctx context.Context, overrides TeamOverrideChecker, teamID string, group models.OrganizationSettingGroup,
) error {
	if overrides == nil {
		return errors.New("team override policy is not configured")
	}
	return overrides.AuthorizeTeamWrite(ctx, teamID, group)
}

func searchSettingTiers(
	teams repositories.TeamSearchSettingsRepository, organizations repositories.OrganizationSearchSettingsRepository,
	overrides TeamOverrideChecker,
) settingTiers[models.TeamSearchSettingsValues] {
	return settingTiers[models.TeamSearchSettingsValues]{
		group: models.OrganizationSettingGroupSearch, overrides: overrides,
		team: func(ctx context.Context, teamID string) (*models.TeamSearchSettingsValues, error) {
			row, err := teams.Get(ctx, teamID)
			if err != nil || row == nil {
				return nil, err
			}
			values := valuesFromStored(row)
			return &values, nil
		},
		organization: func(ctx context.Context, organizationID string) (*models.TeamSearchSettingsValues, error) {
			row, err := organizations.Get(ctx, organizationID)
			if err != nil || row == nil {
				return nil, err
			}
			return &row.Values, nil
		},
	}
}

func aiSummarySettingTiers(
	teams repositories.TeamAISummarySettingsRepository,
	organizations repositories.OrganizationAISummarySettingsRepository, overrides TeamOverrideChecker,
) settingTiers[models.TeamAISummarySettingsValues] {
	return settingTiers[models.TeamAISummarySettingsValues]{
		group: models.OrganizationSettingGroupAISummary, overrides: overrides,
		team: func(ctx context.Context, teamID string) (*models.TeamAISummarySettingsValues, error) {
			row, err := teams.Get(ctx, teamID)
			if err != nil || row == nil {
				return nil, err
			}
			values := aiSummaryValuesFromStored(row)
			return &values, nil
		},
		organization: func(ctx context.Context, organizationID string) (*models.TeamAISummarySettingsValues, error) {
			row, err := organizations.Get(ctx, organizationID)
			if err != nil || row == nil {
				return nil, err
			}
			return &row.Values, nil
		},
	}
}
