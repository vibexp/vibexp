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
