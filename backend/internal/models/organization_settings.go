package models

import (
	"bytes"
	"encoding/json"
	"fmt"
)

// OrganizationSettingGroup names a group of organization-owned settings that a
// team may be allowed to override (#1753, epic #1727). The values are stored
// as keys of organizations.allow_team_overrides and published by the API.
//
// Embedding is deliberately not a group: it is organization-only, so that all
// of an organization's vectors come from one model.
type OrganizationSettingGroup string

const (
	// OrganizationSettingGroupModelProviders is the model (LLM) providers.
	OrganizationSettingGroupModelProviders OrganizationSettingGroup = "model_providers"
	// OrganizationSettingGroupSearch is the search ranking profile.
	OrganizationSettingGroupSearch OrganizationSettingGroup = "search"
	// OrganizationSettingGroupAISummary is the AI summary of search results.
	OrganizationSettingGroupAISummary OrganizationSettingGroup = "ai_summary"
	// OrganizationSettingGroupEmail is the email provider.
	OrganizationSettingGroupEmail OrganizationSettingGroup = "email"
	// OrganizationSettingGroupGitHub is the GitHub App.
	OrganizationSettingGroupGitHub OrganizationSettingGroup = "github"
	// OrganizationSettingGroupFreshness is the freshness settings and rules.
	OrganizationSettingGroupFreshness OrganizationSettingGroup = "freshness"

	// Non-switchable legacy setting groups: they are not keys of
	// organizations.allow_team_overrides (so they stay out of
	// allOrganizationSettingGroups), and are named here for TeamOverrideChecker
	// refusals when a team tries to create or change them (#1994).
	//
	// OrganizationSettingGroupStatuses is custom resource statuses.
	OrganizationSettingGroupStatuses OrganizationSettingGroup = "statuses"
	// OrganizationSettingGroupArtifactTypes is custom artifact types.
	OrganizationSettingGroupArtifactTypes OrganizationSettingGroup = "artifact_types"
)

// allOrganizationSettingGroups is the closed list, in the order it is published.
//
// Adding a group leaves it off for every organization, the default one
// included, until a migration turns it on there.
var allOrganizationSettingGroups = []OrganizationSettingGroup{
	OrganizationSettingGroupModelProviders,
	OrganizationSettingGroupSearch,
	OrganizationSettingGroupAISummary,
	OrganizationSettingGroupEmail,
	OrganizationSettingGroupGitHub,
	OrganizationSettingGroupFreshness,
}

// AllOrganizationSettingGroups returns every setting group. The result is a
// fresh copy.
func AllOrganizationSettingGroups() []OrganizationSettingGroup {
	return append([]OrganizationSettingGroup(nil), allOrganizationSettingGroups...)
}

// IsValid reports whether g is one of AllOrganizationSettingGroups.
func (g OrganizationSettingGroup) IsValid() bool {
	for _, group := range allOrganizationSettingGroups {
		if group == g {
			return true
		}
	}
	return false
}

// TeamOverridePolicy says, per setting group, whether the teams of an
// organization may override the organization's settings. A group that is
// missing is not overridable, and so is every group of a nil policy.
type TeamOverridePolicy map[OrganizationSettingGroup]bool

// Allows reports whether teams may override group. It is false for a group
// outside the vocabulary.
func (p TeamOverridePolicy) Allows(group OrganizationSettingGroup) bool {
	return p[group]
}

// Normalized returns a policy holding exactly the known groups, each with its
// value in p. It is what gets stored and compared.
func (p TeamOverridePolicy) Normalized() TeamOverridePolicy {
	out := make(TeamOverridePolicy, len(allOrganizationSettingGroups))
	for _, group := range allOrganizationSettingGroups {
		out[group] = p[group]
	}
	return out
}

// ChangedGroups returns the groups whose value differs between p and next, in
// the published order. Never nil.
func (p TeamOverridePolicy) ChangedGroups(next TeamOverridePolicy) []OrganizationSettingGroup {
	changed := make([]OrganizationSettingGroup, 0)
	for _, group := range allOrganizationSettingGroups {
		if p[group] != next[group] {
			changed = append(changed, group)
		}
	}
	return changed
}

// ReenabledGroups returns the groups that are off in p and on in next, in the
// published order. Never nil. Switching a group off is one-way (#1994), so any
// non-empty result is a disallowed transition.
func (p TeamOverridePolicy) ReenabledGroups(next TeamOverridePolicy) []OrganizationSettingGroup {
	reenabled := make([]OrganizationSettingGroup, 0)
	for _, group := range allOrganizationSettingGroups {
		if !p[group] && next[group] {
			reenabled = append(reenabled, group)
		}
	}
	return reenabled
}

// ParseTeamOverridePolicy reads organizations.allow_team_overrides. An empty
// value and an empty object mean that nothing is overridable. A key outside the
// vocabulary is dropped, and a value that is not the boolean true counts as
// false, so nothing but an explicit true ever allows an override. Anything that
// is not a JSON object is an error.
func ParseTeamOverridePolicy(raw json.RawMessage) (TeamOverridePolicy, error) {
	policy := TeamOverridePolicy{}.Normalized()
	if len(bytes.TrimSpace(raw)) == 0 {
		return policy, nil
	}
	var stored map[string]any
	if err := json.Unmarshal(raw, &stored); err != nil {
		return policy, fmt.Errorf("team override policy is not a JSON object: %w", err)
	}
	if stored == nil {
		return policy, fmt.Errorf("team override policy is not a JSON object: got null")
	}
	for _, group := range allOrganizationSettingGroups {
		if allowed, ok := stored[string(group)].(bool); ok {
			policy[group] = allowed
		}
	}
	return policy, nil
}

// OrganizationTeamOverridePolicy is a team override policy together with the
// organization it belongs to.
type OrganizationTeamOverridePolicy struct {
	OrganizationID string
	// PrivateWorkspace says that the team is somebody's private workspace.
	PrivateWorkspace bool
	Policy           TeamOverridePolicy
}

// SettingSource names the tier a resolved setting value comes from.
type SettingSource string

const (
	// SettingSourceTeam is the team's own value.
	SettingSourceTeam SettingSource = "team"
	// SettingSourceOrganization is the value of the team's organization.
	SettingSourceOrganization SettingSource = "organization"
	// SettingSourceInstance is the instance default.
	SettingSourceInstance SettingSource = "instance"
	// SettingSourceBuiltIn is the value compiled into the server.
	SettingSourceBuiltIn SettingSource = "built_in"
)

// SettingTiers says which tiers hold a value for one setting of one team.
// There is no field for the built-in value: it always exists.
type SettingTiers struct {
	Team, Organization, Instance bool
}

// ResolveSettingSource is the one place the precedence of organization-owned
// settings is written down: the team's value when the organization lets teams
// override the group, then the organization's, then the instance default, then
// the built-in value. A team value the policy does not allow is ignored, not an
// error, so turning an override off takes effect without deleting anything.
func ResolveSettingSource(
	policy TeamOverridePolicy, group OrganizationSettingGroup, tiers SettingTiers,
) SettingSource {
	switch {
	case tiers.Team && policy.Allows(group):
		return SettingSourceTeam
	case tiers.Organization:
		return SettingSourceOrganization
	case tiers.Instance:
		return SettingSourceInstance
	default:
		return SettingSourceBuiltIn
	}
}

// AISummaryProviderMapping reports how a copied team AI summary setting's
// model_provider_id was resolved for the organization (#1996).
type AISummaryProviderMapping string

const (
	// AISummaryProviderMappingUnchanged means the source setting had no
	// explicit provider (uses default) or already pointed at an organization
	// provider.
	AISummaryProviderMappingUnchanged AISummaryProviderMapping = "unchanged"
	// AISummaryProviderMappingMapped means the source team's provider was
	// matched to an organization provider with the same type, URL, and name.
	AISummaryProviderMappingMapped AISummaryProviderMapping = "mapped"
	// AISummaryProviderMappingFellBackToDefault means the source team named a
	// provider the organization does not have a copy of, so the copied setting
	// uses the organization's default provider (model_provider_id = nil).
	AISummaryProviderMappingFellBackToDefault AISummaryProviderMapping = "fell_back_to_default"
)

// CopyOrganizationAISummarySettingsResult is the result of copying a team's AI
// summary settings to its organization (#1996).
type CopyOrganizationAISummarySettingsResult struct {
	Settings           *OrganizationAISummarySettingsView
	ProviderMapping    AISummaryProviderMapping
	SourceProviderName *string
	MappedProviderID   *string
}

// SkippedModelProviderReason explains why a team model provider was reported in
// skipped instead of being duplicated during copy-from-team (#1997).
type SkippedModelProviderReason string

const (
	// SkippedModelProviderReasonAlreadyExists means the organization already
	// owns a model provider with the same type, normalized base URL, and name.
	SkippedModelProviderReasonAlreadyExists SkippedModelProviderReason = "already_exists"
)

// SkippedModelProviderCopy describes one team model provider that was not
// duplicated during copy-from-team (#1997).
type SkippedModelProviderCopy struct {
	SourceProviderID   string
	ExistingProviderID string
	Name               string
	Reason             SkippedModelProviderReason
}

// CopyOrganizationModelProvidersResult is the outcome of copying model
// providers from a shared team to its organization (#1997).
type CopyOrganizationModelProvidersResult struct {
	Copied   []ModelProviderResponse
	Replaced []ModelProviderResponse
	Skipped  []SkippedModelProviderCopy
}

// GitHubMigrationRepository is one repository exposed to shared teams by an
// organization GitHub App (#1998).
type GitHubMigrationRepository struct {
	ID       int64
	Name     string
	FullName string
	HTMLURL  string
	Private  bool
}

// GitHubMigrationAffectedProject is a project on another shared team linked
// through that team's own GitHub App, which stops applying at the switch (#1998).
type GitHubMigrationAffectedProject struct {
	ProjectID   string
	ProjectName string
	ProjectSlug string
	TeamID      string
	TeamName    string
	GitURL      string
}

// OrganizationGitHubMigrationPreview describes what moving a team's GitHub App
// or switching to organization-level GitHub settings exposes and affects (#1998).
type OrganizationGitHubMigrationPreview struct {
	OrganizationHasApp      bool
	AppID                   string
	AppSlug                 string
	Installed               bool
	AccountLogin            string
	SharedTeamsCount        int
	Repositories            []GitHubMigrationRepository
	RepositoriesUnavailable bool
	AffectedProjects        []GitHubMigrationAffectedProject
}

// MoveOrganizationGitHubAppResult is the outcome of atomically moving a shared
// team's GitHub App and installation to its organization (#1998).
type MoveOrganizationGitHubAppResult struct {
	App          *GitHubAppConfigResponse
	Installation *GitHubInstallationStatus
}
