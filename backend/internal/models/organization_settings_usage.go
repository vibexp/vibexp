package models

// OrganizationSettingsTeamUsage reports, per setting group, whether an
// organization already holds its own value, whether the group has been
// switched to organization-only, which shared teams still store their own
// values, and how many private workspaces do (as a count only) (#1995).
//
// No field carries a secret, key, password, or private workspace identity.
type OrganizationSettingsTeamUsage struct {
	NothingLeftToMove bool                                    `json:"nothing_left_to_move"`
	ModelProviders    OrganizationSettingGroupUsage           `json:"model_providers"`
	Search            OrganizationSettingGroupUsage           `json:"search"`
	AISummary         OrganizationSettingGroupUsage           `json:"ai_summary"`
	Email             OrganizationSettingGroupUsage           `json:"email"`
	GitHub            OrganizationSettingGroupUsage           `json:"github"`
	Freshness         OrganizationSettingGroupUsage           `json:"freshness"`
	Statuses          OrganizationLegacyDefinitionsGroupUsage `json:"statuses"`
	ArtifactTypes     OrganizationLegacyDefinitionsGroupUsage `json:"artifact_types"`
}

// OrganizationSettingGroupUsage summarizes one switchable setting group.
type OrganizationSettingGroupUsage struct {
	OrganizationHasValue   bool                                    `json:"organization_has_value"`
	OrganizationHasDefault *bool                                   `json:"organization_has_default,omitempty"`
	Switched               bool                                    `json:"switched"`
	NothingLeftToMove      bool                                    `json:"nothing_left_to_move"`
	Teams                  JSONArray[OrganizationSettingTeamUsage] `json:"teams"`
	PrivateWorkspacesCount int                                     `json:"private_workspaces_count"`
}

// OrganizationSettingTeamUsage describes one shared team that still stores a
// value for a setting group.
type OrganizationSettingTeamUsage struct {
	TeamID      string `json:"team_id"`
	TeamName    string `json:"team_name"`
	InUse       bool   `json:"in_use"`
	ItemCount   int    `json:"item_count"`
	HasSettings *bool  `json:"has_settings,omitempty"`
}

// OrganizationLegacyDefinitionsGroupUsage summarizes legacy team statuses or
// artifact types in an organization.
type OrganizationLegacyDefinitionsGroupUsage struct {
	OrganizationHasValue   bool                                             `json:"organization_has_value"`
	NothingLeftToMove      bool                                             `json:"nothing_left_to_move"`
	Teams                  JSONArray[OrganizationLegacyDefinitionTeamUsage] `json:"teams"`
	PrivateWorkspacesCount int                                              `json:"private_workspaces_count"`
}

// OrganizationLegacyDefinitionTeamUsage summarizes one shared team's legacy
// statuses or artifact types and how many resources currently use them.
type OrganizationLegacyDefinitionTeamUsage struct {
	TeamID          string                                      `json:"team_id"`
	TeamName        string                                      `json:"team_name"`
	DefinitionCount int                                         `json:"definition_count"`
	ResourceCount   int                                         `json:"resource_count"`
	Definitions     JSONArray[OrganizationLegacyDefinitionItem] `json:"definitions"`
}

// OrganizationLegacyDefinitionItem describes one legacy status or artifact
// type owned by a shared team.
type OrganizationLegacyDefinitionItem struct {
	ID            string `json:"id"`
	ResourceType  string `json:"resource_type"`
	Slug          string `json:"slug"`
	Name          string `json:"name"`
	ResourceCount int    `json:"resource_count"`
}

// OrganizationSettingsUsageSnapshot is the raw database view read by
// OrganizationSettingsUsageRepository before the service applies the
// organization's override policy.
type OrganizationSettingsUsageSnapshot struct {
	OrgHasModelProviders   bool
	OrgHasDefaultModelProv bool
	OrgHasSearch           bool
	OrgHasAISummary        bool
	OrgHasEmail            bool
	OrgHasGitHub           bool
	OrgHasFreshness        bool
	OrgHasStatuses         bool
	OrgHasArtifactTypes    bool

	ModelProviderTeams []OrganizationSettingTeamUsage
	SearchTeams        []OrganizationSettingTeamUsage
	AISummaryTeams     []OrganizationSettingTeamUsage
	EmailTeams         []OrganizationSettingTeamUsage
	GitHubTeams        []OrganizationSettingTeamUsage
	FreshnessTeams     []OrganizationSettingTeamUsage
	StatusTeams        []OrganizationLegacyDefinitionTeamUsage
	ArtifactTypeTeams  []OrganizationLegacyDefinitionTeamUsage

	PrivateModelProviders int
	PrivateSearch         int
	PrivateAISummary      int
	PrivateEmail          int
	PrivateGitHub         int
	PrivateFreshness      int
	PrivateStatuses       int
	PrivateArtifactTypes  int
}
