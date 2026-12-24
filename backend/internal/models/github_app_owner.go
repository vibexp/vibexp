package models

// GitHubAppOwner is who a GitHub App registration and its installation belong
// to: a team or an organization, never both (#1759). An App and the
// installation used with it always have the same owner. The zero value is no
// owner.
type GitHubAppOwner struct {
	TeamID         string
	OrganizationID string
}

// TeamGitHubAppOwner is the owner of a team's own App.
func TeamGitHubAppOwner(teamID string) GitHubAppOwner {
	return GitHubAppOwner{TeamID: teamID}
}

// OrganizationGitHubAppOwner is the owner of an organization's App.
func OrganizationGitHubAppOwner(organizationID string) GitHubAppOwner {
	return GitHubAppOwner{OrganizationID: organizationID}
}

// IsOrganization reports whether an organization is the owner.
func (o GitHubAppOwner) IsOrganization() bool { return o.OrganizationID != "" }

// IsZero reports whether there is no owner.
func (o GitHubAppOwner) IsZero() bool { return o == GitHubAppOwner{} }

// LogAttrs names the owner in a log line.
func (o GitHubAppOwner) LogAttrs() []any {
	if o.IsOrganization() {
		return []any{"organization_id", o.OrganizationID}
	}
	return []any{"team_id", o.TeamID}
}

// TeamGitHubApp says whose GitHub App a team uses, and why.
type TeamGitHubApp struct {
	// Owner is the owner of the App in effect, zero when the team has none.
	Owner GitHubAppOwner
	// TeamOverrideAllowed says whether the organization lets its teams use an
	// App of their own.
	TeamOverrideAllowed bool
	// InheritsOrganizationApp is false for a private workspace, which never
	// uses its organization's App.
	InheritsOrganizationApp bool
}

// Source names the tier of the App in effect, "" when there is none.
func (a TeamGitHubApp) Source() SettingSource {
	switch {
	case a.Owner.IsZero():
		return ""
	case a.Owner.IsOrganization():
		return SettingSourceOrganization
	default:
		return SettingSourceTeam
	}
}
