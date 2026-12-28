package models

import "time"

// OrganizationFreshnessRule is a freshness rule owned by an organization
// (#1761, #1999). Without TeamID/ProjectID it applies to every project of every
// team; with TeamID only it applies to that shared team; with both it applies
// only to that project of that team.
type OrganizationFreshnessRule struct {
	ID             string
	OrganizationID string
	TeamID         *string
	TeamName       *string
	ProjectID      *string
	ProjectName    *string
	ResourceTypes  []string
	Mediums        []string
	ThresholdDays  int
	Enabled        bool
	CreatedAt      time.Time
	UpdatedAt      time.Time
}

// AppliesToTeam reports whether this organization rule applies to teamID.
func (r *OrganizationFreshnessRule) AppliesToTeam(teamID string) bool {
	return r.TeamID == nil || *r.TeamID == teamID
}

// ForTeam returns the rule as it applies to one team, preserving any project
// target.
func (r *OrganizationFreshnessRule) ForTeam(teamID string) *FreshnessRule {
	return &FreshnessRule{
		ID: r.ID, TeamID: teamID, ProjectID: r.ProjectID,
		ResourceTypes: r.ResourceTypes, Mediums: r.Mediums,
		ThresholdDays: r.ThresholdDays, Enabled: r.Enabled, CreatedAt: r.CreatedAt, UpdatedAt: r.UpdatedAt,
	}
}

// FreshnessRuleCopyWholeTeamTarget controls what target copied whole-team
// freshness rules receive on the organization (#1999).
type FreshnessRuleCopyWholeTeamTarget string

const (
	// FreshnessRuleCopyWholeTeamTargetSourceTeam scopes copied whole-team rules
	// to the source shared team only (default).
	FreshnessRuleCopyWholeTeamTargetSourceTeam FreshnessRuleCopyWholeTeamTarget = "source_team"
	// FreshnessRuleCopyWholeTeamTargetAllTeams makes copied whole-team rules
	// apply to all teams in the organization.
	FreshnessRuleCopyWholeTeamTargetAllTeams FreshnessRuleCopyWholeTeamTarget = "all_teams"
)

// FreshnessRuleCopyWholeTeamTargets is the complete set of valid
// FreshnessRuleCopyWholeTeamTarget values, pinned to the OpenAPI spec.
var FreshnessRuleCopyWholeTeamTargets = []string{
	string(FreshnessRuleCopyWholeTeamTargetSourceTeam),
	string(FreshnessRuleCopyWholeTeamTargetAllTeams),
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
