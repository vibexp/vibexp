package models

import "time"

// OrganizationFreshnessRule is a freshness rule an organization's teams inherit
// (#1761). Its fields mean what those of FreshnessRule mean. It has no project,
// because projects belong to teams.
type OrganizationFreshnessRule struct {
	ID             string
	OrganizationID string
	ResourceTypes  []string
	Mediums        []string
	ThresholdDays  int
	Enabled        bool
	CreatedAt      time.Time
	UpdatedAt      time.Time
}

// ForTeam returns the rule as it applies to one team: to all of its projects.
func (r *OrganizationFreshnessRule) ForTeam(teamID string) *FreshnessRule {
	return &FreshnessRule{
		ID: r.ID, TeamID: teamID, ResourceTypes: r.ResourceTypes, Mediums: r.Mediums,
		ThresholdDays: r.ThresholdDays, Enabled: r.Enabled, CreatedAt: r.CreatedAt, UpdatedAt: r.UpdatedAt,
	}
}

// OrganizationFreshnessSettingsView is the freshness settings an organization's
// teams inherit: its own (SettingSourceOrganization) or the built-in defaults
// (SettingSourceInstance).
type OrganizationFreshnessSettingsView struct {
	Source   SettingSource
	Values   FreshnessSettingsValues
	Defaults FreshnessSettingsValues
}

// TeamFreshnessRulesView is a team's own rules, those of its organization, and
// which of the two lists applies. The lists are never combined.
type TeamFreshnessRulesView struct {
	TeamID string
	// Source is SettingSourceTeam, SettingSourceOrganization, or
	// SettingSourceInstance when no rule applies.
	Source              SettingSource
	Rules               []*FreshnessRule
	OrganizationRules   []*OrganizationFreshnessRule
	TeamOverrideAllowed bool
}

// InEffect returns the list Source names, disabled rules included.
func (v *TeamFreshnessRulesView) InEffect() []*FreshnessRule {
	switch v.Source {
	case SettingSourceTeam:
		return v.Rules
	case SettingSourceOrganization:
		rules := make([]*FreshnessRule, 0, len(v.OrganizationRules))
		for _, rule := range v.OrganizationRules {
			rules = append(rules, rule.ForTeam(v.TeamID))
		}
		return rules
	default:
		return []*FreshnessRule{}
	}
}
