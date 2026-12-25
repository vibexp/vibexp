package models

// InvitationStatus represents the status of an organization invitation
type InvitationStatus string

const (
	// InvitationStatusPending represents a pending invitation
	InvitationStatusPending InvitationStatus = "pending"
	// InvitationStatusAccepted represents an accepted invitation
	InvitationStatusAccepted InvitationStatus = "accepted"
	// InvitationStatusRejected represents a rejected invitation
	InvitationStatusRejected InvitationStatus = "rejected"
	// InvitationStatusRevoked represents a revoked invitation
	InvitationStatusRevoked InvitationStatus = "revoked"
)

// IsValid checks if the status is a valid InvitationStatus
func (s InvitationStatus) IsValid() bool {
	switch s {
	case InvitationStatusPending, InvitationStatusAccepted, InvitationStatusRejected, InvitationStatusRevoked:
		return true
	default:
		return false
	}
}

// String returns the string representation of the status
func (s InvitationStatus) String() string {
	return string(s)
}

// InviterInfo represents information about the user who sent the invitation
type InviterInfo struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Email string `json:"email"`
}

// InvitationResponse is an organization invitation as its invitee sees it. The
// team fields repeat the first assigned team, for clients that only know those.
type InvitationResponse struct {
	ID string `json:"id"`
	// Token is the opaque invitation token used to build the accept URL. It is
	// populated on the pending and get-by-token responses.
	Token            string           `json:"token,omitempty"`
	TeamID           string           `json:"team_id"`
	TeamName         string           `json:"team_name"`
	InviteeEmail     string           `json:"invitee_email"`
	Role             string           `json:"role"`
	Status           string           `json:"status"`
	ExpiresAt        string           `json:"expires_at"`
	CreatedAt        string           `json:"created_at"`
	InvitedBy        *InviterInfo     `json:"invited_by,omitempty"`
	OrganizationID   string           `json:"organization_id,omitempty"`
	OrganizationName string           `json:"organization_name,omitempty"`
	Teams            []InvitationTeam `json:"teams,omitempty"`
}

// InvitationTeam is a team an organization invitation assigns.
type InvitationTeam struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// PendingInvitationsListResponse represents the response for listing pending invitations
type PendingInvitationsListResponse struct {
	Invitations JSONArray[InvitationResponse] `json:"invitations"`
	TotalCount  int                           `json:"total_count"`
	Page        int                           `json:"page"`
	PageSize    int                           `json:"page_size"`
}

// InvitationDetailsResponse wraps a single invitation for the GET /api/v1/invitations/{token} endpoint.
type InvitationDetailsResponse struct {
	Invitation InvitationResponse `json:"invitation"`
}

// AcceptInvitationResponse represents the response for accepting a team invitation
type AcceptInvitationResponse struct {
	TeamID           string           `json:"team_id"`
	TeamName         string           `json:"team_name"`
	Message          string           `json:"message"`
	OrganizationID   string           `json:"organization_id,omitempty"`
	OrganizationName string           `json:"organization_name,omitempty"`
	Teams            []InvitationTeam `json:"teams,omitempty"`
}
