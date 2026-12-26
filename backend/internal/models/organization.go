package models

import (
	"encoding/json"
	"time"
)

// OrganizationStatus is the lifecycle state of an organization.
type OrganizationStatus string

const (
	// OrganizationStatusActive is the normal state.
	OrganizationStatusActive OrganizationStatus = "active"
	// OrganizationStatusSuspended blocks access to every team of the organization.
	OrganizationStatusSuspended OrganizationStatus = "suspended"
)

// OrganizationRole is a user's role in an organization. It is separate from the
// role the user has in any of the organization's teams (TeamMemberRole).
type OrganizationRole string

const (
	// OrganizationRoleOwner is the highest organization role.
	OrganizationRoleOwner OrganizationRole = "owner"
	// OrganizationRoleAdmin administers the organization.
	OrganizationRoleAdmin OrganizationRole = "admin"
	// OrganizationRoleMember belongs to the organization without administering it.
	OrganizationRoleMember OrganizationRole = "member"
)

// Above reports whether r is a higher role than other: member, admin, owner.
func (r OrganizationRole) Above(other OrganizationRole) bool {
	return r.rank() > other.rank()
}

func (r OrganizationRole) rank() int {
	switch r {
	case OrganizationRoleOwner:
		return 3
	case OrganizationRoleAdmin:
		return 2
	case OrganizationRoleMember:
		return 1
	}
	return 0
}

// Organization is the tenancy level above teams. Every team belongs to exactly
// one. One organization is the default (IsDefault); an instance admin can create
// more (#1779).
type Organization struct {
	ID        string             `json:"id" db:"id"`
	Name      string             `json:"name" db:"name"`
	Slug      string             `json:"slug" db:"slug"`
	Status    OrganizationStatus `json:"status" db:"status"`
	IsDefault bool               `json:"is_default" db:"is_default"`
	// AllowTeamOverrides records which organization-owned settings a team may
	// override, as a JSON object keyed by setting name.
	AllowTeamOverrides json.RawMessage `json:"allow_team_overrides" db:"allow_team_overrides"`
	// CreatedBy is nil for the organization the migration created. It has no
	// foreign key, so the user may no longer exist.
	CreatedBy *string   `json:"created_by" db:"created_by"`
	CreatedAt time.Time `json:"created_at" db:"created_at"`
	UpdatedAt time.Time `json:"updated_at" db:"updated_at"`
}

// OrganizationMember is a user's membership in an organization.
type OrganizationMember struct {
	OrganizationID string           `json:"organization_id" db:"organization_id"`
	UserID         string           `json:"user_id" db:"user_id"`
	Role           OrganizationRole `json:"role" db:"role"`
	DefaultTeamID  *string          `json:"default_team_id" db:"default_team_id"`
	// RemovedAt is set when the member was removed. The repository's lookups
	// return active memberships only.
	RemovedAt  *time.Time `json:"removed_at" db:"removed_at"`
	PurgeAfter *time.Time `json:"purge_after" db:"purge_after"`
	CreatedAt  time.Time  `json:"created_at" db:"created_at"`
	UpdatedAt  time.Time  `json:"updated_at" db:"updated_at"`
	// OrganizationStatus is filled by GetMember only. A membership of a suspended
	// organization gives no access (#1780).
	OrganizationStatus OrganizationStatus `json:"-" db:"-"`
}

// OrganizationMemberDetail is a member as the directory lists them.
type OrganizationMemberDetail struct {
	UserID    string
	Email     string
	Name      string
	AvatarURL *string
	Role      OrganizationRole
	// TeamCount leaves out private workspaces.
	TeamCount int
	JoinedAt  time.Time
	// RemovedAt and PurgeAfter are set for a removed member only.
	RemovedAt, PurgeAfter *time.Time
}

// UserOrganization is an organization together with the role one user has in it.
type UserOrganization struct {
	Organization
	Role OrganizationRole `json:"role"`
	// DefaultTeamID is the team the user lands on in the organization.
	DefaultTeamID *string `json:"default_team_id"`
}

// LastOrganization returns the one of organizations to take a user to who was
// last in lastID: that one, or the first when it is not there or is suspended. It
// is nil when there is none.
func LastOrganization(organizations []UserOrganization, lastID *string) *UserOrganization {
	var last *UserOrganization
	for i := range organizations {
		o := &organizations[i]
		if o.Status == OrganizationStatusSuspended {
			continue
		}
		if lastID != nil && o.ID == *lastID {
			return o
		}
		if last == nil {
			last = o
		}
	}
	if last == nil && len(organizations) > 0 {
		return &organizations[0]
	}
	return last
}

// OrganizationRoleChange is one member's role before and after a write.
type OrganizationRoleChange struct {
	OrganizationID string
	UserID         string
	Email          string
	OldRole        OrganizationRole
	NewRole        OrganizationRole
}

// Changed reports whether the write changed the role.
func (c OrganizationRoleChange) Changed() bool { return c.OldRole != c.NewRole }

// RemovedOrganizationMember is what removing a member did.
type RemovedOrganizationMember struct {
	OrganizationID string
	UserID         string
	Email          string
	// Role is the role they had.
	Role             OrganizationRole
	TransferredTeams []TransferredTeam
	// RevokedInvitationIDs are the pending invitations it revoked.
	RevokedInvitationIDs []string
	// DeletedAPIKeys counts their API keys for this organization.
	DeletedAPIKeys int64
	// APIAccessRevoked reports that they are in no other organization, so
	// everything else that authenticates them outside the browser ended too.
	APIAccessRevoked bool
	PurgeAfter       time.Time
}

// TransferredTeam is a team that changed owner. It is written to the audit log.
type TransferredTeam struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// AccountTeamHandover is the shared teams of one organization that got a new
// owner because their owner's account was deleted (#1783). It goes to that
// organization's audit log, and to nobody who administers only the instance.
type AccountTeamHandover struct {
	OrganizationID string
	// NewOwnerID is the member of the organization the teams passed to.
	NewOwnerID string
	Teams      []TransferredTeam
}

// RestoredOrganizationMember is what restoring a removed member did (#1747).
type RestoredOrganizationMember struct {
	Email string
	Role  OrganizationRole
	// WorkspaceID is their private workspace, empty when they have none in the
	// organization (only the default one gives every account one).
	// WorkspaceCreated is true when it
	// is a new one because theirs had been transferred.
	WorkspaceID      string
	WorkspaceCreated bool
}

// PurgeDueWorkspace is the private workspace of a removed member whose
// retention has ended.
type PurgeDueWorkspace struct {
	OrganizationID, UserID, TeamID, TeamName string
}
