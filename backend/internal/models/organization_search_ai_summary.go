package models

import "time"

// OrganizationSearchSettings is an organization's stored search ranking
// profile, which its teams inherit (#1757).
type OrganizationSearchSettings struct {
	OrganizationID string
	Values         TeamSearchSettingsValues
	CreatedAt      time.Time
	UpdatedAt      time.Time
	Version        int64
}

// OrganizationAISummarySettings is an organization's stored AI summary profile,
// which its teams inherit (#1757). Values.ModelProviderID names a model
// provider of the organization itself, never one of a team.
type OrganizationAISummarySettings struct {
	OrganizationID string
	Values         TeamAISummarySettingsValues
	CreatedAt      time.Time
	UpdatedAt      time.Time
	Version        int64
}

// OrganizationSearchSettingsView is the search ranking profile in effect for an
// organization: its own (SettingSourceOrganization) or the instance defaults
// (SettingSourceInstance).
type OrganizationSearchSettingsView struct {
	Source           SettingSource
	Values           TeamSearchSettingsValues
	InstanceDefaults TeamSearchSettingsValues
}

// OrganizationAISummarySettingsView is the AI summary profile in effect for an
// organization, in the shape of OrganizationSearchSettingsView.
type OrganizationAISummarySettingsView struct {
	Source           SettingSource
	Values           TeamAISummarySettingsValues
	InstanceDefaults TeamAISummarySettingsValues
}
