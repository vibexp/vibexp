package services

import (
	"context"
	"fmt"

	"github.com/vibexp/vibexp/internal/models"
	"github.com/vibexp/vibexp/internal/repositories"
)

// FreshnessResolver decides which freshness settings and which rules apply to a
// team (#1761). Settings and rules resolve separately. For both, the team's own
// apply if its organization allows overrides, else the organization's, else the
// built-in defaults, which have no rules. A team with one rule of its own,
// enabled or not, gets none of the organization's.
//
// It FAILS CLOSED: a tier that cannot be read is an error. A guess would make an
// evaluation run clear or mark resources by rules that do not apply.
type FreshnessResolver struct {
	settings      settingTiers[models.FreshnessSettingsValues]
	rules         repositories.FreshnessRuleRepository
	organizations repositories.OrganizationFreshnessRepository
}

// NewFreshnessResolver creates the resolver.
func NewFreshnessResolver(
	settings repositories.TeamFreshnessSettingsRepository, rules repositories.FreshnessRuleRepository,
	organizations repositories.OrganizationFreshnessRepository, overrides TeamOverrideChecker,
) *FreshnessResolver {
	return &FreshnessResolver{
		settings: settingTiers[models.FreshnessSettingsValues]{
			group: models.OrganizationSettingGroupFreshness, overrides: overrides,
			team: func(ctx context.Context, teamID string) (*models.FreshnessSettingsValues, error) {
				row, err := settings.Get(ctx, teamID)
				if err != nil || row == nil {
					return nil, err
				}
				return &models.FreshnessSettingsValues{
					IntervalSeconds: row.IntervalSeconds, ReversibilityEnabled: row.ReversibilityEnabled,
				}, nil
			},
			organization: organizations.GetSettings,
		},
		rules:         rules,
		organizations: organizations,
	}
}

// Settings returns the settings in effect for the team, and their source.
func (r *FreshnessResolver) Settings(ctx context.Context, teamID string) (*models.TeamFreshnessSettingsView, error) {
	from, err := r.settings.inherited(ctx, teamID)
	if err != nil {
		return nil, err
	}
	own, err := r.settings.own(ctx, teamID, from)
	if err != nil {
		return nil, err
	}
	defaults := models.DefaultFreshnessSettingsValues()
	effective := r.settings.pick(own, from, defaults)
	return &models.TeamFreshnessSettingsView{
		Source: effective.Source, Values: effective.Values, Defaults: defaults,
		OrganizationDefaults: from.Organization, TeamOverrideAllowed: from.OverrideAllowed,
	}, nil
}

// ReversibilityEnabled returns that one setting.
func (r *FreshnessResolver) ReversibilityEnabled(ctx context.Context, teamID string) (bool, error) {
	view, err := r.Settings(ctx, teamID)
	if err != nil {
		return false, err
	}
	return view.Values.ReversibilityEnabled, nil
}

// Rules returns the rules of the team and of its organization, and which of the
// two lists applies.
func (r *FreshnessResolver) Rules(ctx context.Context, teamID string) (*models.TeamFreshnessRulesView, error) {
	scope, err := r.settings.policy(ctx, teamID)
	if err != nil {
		return nil, err
	}
	own, err := r.rules.ListByTeam(ctx, teamID, false)
	if err != nil {
		return nil, fmt.Errorf("read the team's freshness rules: %w", err)
	}
	allOrgRules, err := r.organizations.ListRules(ctx, scope.OrganizationID)
	if err != nil {
		return nil, fmt.Errorf("read the organization's freshness rules: %w", err)
	}
	inherited := make([]*models.OrganizationFreshnessRule, 0, len(allOrgRules))
	for _, rule := range allOrgRules {
		if rule.AppliesToTeam(teamID) {
			inherited = append(inherited, rule)
		}
	}
	group := models.OrganizationSettingGroupFreshness
	return &models.TeamFreshnessRulesView{
		TeamID: teamID,
		Source: models.ResolveSettingSource(scope.Policy, group, models.SettingTiers{
			Team: len(own) > 0, Organization: len(inherited) > 0, Instance: true,
		}),
		Rules:               own,
		OrganizationRules:   inherited,
		TeamOverrideAllowed: scope.Policy.Allows(group),
	}, nil
}

// EnabledRules returns the enabled rules among those that apply to the team.
func (r *FreshnessResolver) EnabledRules(ctx context.Context, teamID string) ([]*models.FreshnessRule, error) {
	view, err := r.Rules(ctx, teamID)
	if err != nil {
		return nil, err
	}
	enabled := make([]*models.FreshnessRule, 0)
	for _, rule := range view.InEffect() {
		if rule.Enabled {
			enabled = append(enabled, rule)
		}
	}
	return enabled, nil
}

// authorizeOverride refuses a team's write while its organization does not let
// teams override freshness.
func (r *FreshnessResolver) authorizeOverride(ctx context.Context, teamID string) error {
	return authorizeTeamOverride(ctx, r.settings.overrides, teamID, models.OrganizationSettingGroupFreshness)
}
