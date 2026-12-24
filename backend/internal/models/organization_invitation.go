package models

import "time"

// OrganizationInvitation is an invitation by email to join an organization.
type OrganizationInvitation struct {
	ID             string
	OrganizationID string
	InviterID      string
	// InviteeEmail is stored normalized (NormalizeEmail).
	InviteeEmail    string
	Role            OrganizationRole
	TeamAssignments []OrganizationTeamAssignment
	// Token is the secret in the invitation link. Never log or audit it.
	Token     string
	Status    InvitationStatus
	ExpiresAt time.Time
	CreatedAt time.Time
	UpdatedAt time.Time
}

// OrganizationTeamAssignment is a team the invitee joins on acceptance, and the
// role they get there. The JSON form is what the database stores.
type OrganizationTeamAssignment struct {
	TeamID string         `json:"team_id"`
	Role   TeamMemberRole `json:"role"`
}

// OrganizationInvitationAcceptance is what accepting an invitation changed.
type OrganizationInvitationAcceptance struct {
	// Teams are the assigned teams the person now belongs to, in the order they
	// were assigned. A team deleted since the invitation was made is left out.
	Teams []OrganizationInvitationTeam
	// RoleChange is set when an existing member's organization role was raised.
	RoleChange *OrganizationRoleChange
	// Workspace is the private workspace given back to someone who was removed
	// from the organization and joined it again, nil otherwise. WorkspaceCreated
	// is true when it is a new one because theirs had been transferred.
	Workspace        *OrganizationInvitationTeam
	WorkspaceCreated bool
}

// OrganizationInvitationTeam is a team joined through an invitation.
type OrganizationInvitationTeam struct {
	ID   string
	Name string
}
