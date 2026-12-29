package models

import "time"

// AdminOrganization is an organization as instance admins see it (#1779): who
// owns it and how much it holds, but no member list and no team names.
type AdminOrganization struct {
	Organization
	// PurgeAfter is when it is deleted for good; nil when no deletion is
	// scheduled (#1780).
	PurgeAfter *time.Time
	Owners     []AdminOrganizationOwner
	// PendingOwnerInvitations are the unanswered ones, expired ones included.
	PendingOwnerInvitations []AdminOrganizationPendingOwner
	Usage                   AdminOrganizationUsage
}

// AdminOrganizationPendingOwner is an address invited as an owner.
type AdminOrganizationPendingOwner struct {
	Email     string
	ExpiresAt time.Time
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

// OrganizationLifecycle is what suspending and deleting an organization
// changes, and what decides whether that is allowed (#1780).
type OrganizationLifecycle struct {
	Name       string
	Status     OrganizationStatus
	IsDefault  bool
	PurgeAfter *time.Time
	// Now is the database's time, which the purge goes by too.
	Now time.Time
}

// OrganizationDefaultCandidate is what decides whether an organization can
// become the default (#2033): its lifecycle state and the roles of its active
// members.
type OrganizationDefaultCandidate struct {
	OrganizationLifecycle
	ActiveMemberRoles []OrganizationRole
}

// OrganizationIdentity is an organization's name and slug.
type OrganizationIdentity struct {
	Name, Slug string
}

// PurgeDueOrganization is an organization whose deletion is due.
type PurgeDueOrganization struct {
	ID   string
	Name string
	Slug string
}
