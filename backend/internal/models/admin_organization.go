package models

// AdminOrganization is an organization as instance admins see it (#1779): who
// owns it and how much it holds, but no member list and no team names.
type AdminOrganization struct {
	Organization
	Owners []AdminOrganizationOwner
	Usage  AdminOrganizationUsage
}

// AdminOrganizationOwner is an active member with the owner role.
type AdminOrganizationOwner struct {
	UserID string
	Email  string
	Name   string
}

// AdminOrganizationUsage counts what an organization holds.
type AdminOrganizationUsage struct {
	// Members are the active ones.
	Members int64
	// Teams leaves out private workspaces; the counts below include what is in
	// them.
	Teams           int64
	Projects        int64
	Resources       int64
	AttachmentBytes int64
}

// AdminOrganizationList is a page of organizations.
type AdminOrganizationList struct {
	Organizations []AdminOrganization
	TotalCount    int
	Page          int
	PerPage       int
}
