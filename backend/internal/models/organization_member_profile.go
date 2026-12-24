package models

// OrganizationMemberTeam is a team of an organization a member is in, and their
// role there.
type OrganizationMemberTeam struct {
	ID   string
	Name string
	Role TeamMemberRole
}

// OrganizationMemberProfile is what an organization's administrators see of one
// member (#1772): the directory entry, their teams of this organization without
// their private workspace, and whether the account still has to be set up.
type OrganizationMemberProfile struct {
	Member     OrganizationMemberDetail
	Teams      []OrganizationMemberTeam
	NeedsSetup bool
}
