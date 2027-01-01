package models

import "time"

// PersonalTeamSlug is the slug personal teams are created with. No other team
// can have it, so it always means the caller's own personal team.
const PersonalTeamSlug = "private-workspace"

// MaxTeamSlugLength is the width of teams.slug.
const MaxTeamSlugLength = 50

// Team represents a team in the system
type Team struct {
	ID string `json:"id" db:"id"`
	// OrganizationID is the organization the team belongs to.
	OrganizationID string `json:"organization_id" db:"organization_id"`
	OwnerID        string `json:"owner_id" db:"owner_id"`
	Name           string `json:"name" db:"name"`
	Slug           string `json:"slug" db:"slug"`
	Description    string `json:"description" db:"description"`
	IsPersonal     bool   `json:"is_personal" db:"is_personal"`

	// Role is the requesting user's role in this team. Not stored in DB,
	// populated at runtime. Empty for a pure share reader.
	Role string `json:"role"`
	// Access describes how the requesting user accesses this team: member,
	// shared, manager, or manager_shared (#1706). Not stored in DB, populated
	// at runtime.
	Access string `json:"access,omitempty"`
	// Permissions is what Role grants, per the authz matrix — computed at
	// runtime, never stored. It is a *required* response field, so it uses
	// JSONArray to serialize as [] rather than null (#125 Layer C). Always set
	// it via the team service alongside Role so the two cannot disagree (#224).
	Permissions JSONArray[string] `json:"permissions"`
	// Sharing is the read-only intra-organization sharing summary for this team,
	// populated on single-team detail reads for members and managers (#1706).
	Sharing *TeamSharingSummary `json:"sharing,omitempty"`
	// MemberCount is the number of members in this team. Not stored in DB,
	// populated at runtime.
	MemberCount int `json:"member_count"`

	CreatedAt time.Time `json:"created_at" db:"created_at"`
	UpdatedAt time.Time `json:"updated_at" db:"updated_at"`
}

// TeamStatsResponse holds team-wide resource counts for the team analytics page.
// All counts reflect items that belong to the team regardless of their status.
type TeamStatsResponse struct {
	TotalProjects   int `json:"total_projects"`
	TotalPrompts    int `json:"total_prompts"`
	TotalArtifacts  int `json:"total_artifacts"`
	TotalBlueprints int `json:"total_blueprints"`
	TotalMemories   int `json:"total_memories"`
	TotalFeedItems  int `json:"total_feed_items"`
}

// TeamResourceCreationCount is a sparse per-day creation count for a single
// resource type within a team, as returned by the repository before the handler
// zero-fills it into a continuous daily series. ResourceType is one of:
// "prompts", "artifacts", "blueprints", "memories", "projects". Date is a
// YYYY-MM-DD string.
type TeamResourceCreationCount struct {
	Date         string
	ResourceType string
	Count        int
}

// TeamFeedCreationCount is a sparse per-day creation count for a single feed
// entity kind within a team, as returned by the repository before the handler
// zero-fills it into a continuous daily series. EntityType is one of "feeds"
// (channels) or "feed_items" (AI updates posted). Date is a YYYY-MM-DD string.
type TeamFeedCreationCount struct {
	Date       string
	EntityType string
	Count      int
}

// CreateTeamRequest represents the request body for creating a team
type CreateTeamRequest struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	// OrganizationID may be empty for a member of exactly one organization.
	OrganizationID string `json:"organization_id"`
	// OwnerID is empty for a team the creator owns.
	OwnerID string `json:"owner_id"`
}

// OrganizationTeam is a team as its organization's team list shows it.
type OrganizationTeam struct {
	ID, Name, Slug, Description    string
	OwnerID, OwnerName, OwnerEmail string
	MemberCount                    int
	CreatedAt                      time.Time
	// CallerRole is the requesting user's role in the team, empty when they
	// are not in it.
	CallerRole TeamMemberRole
	// Permissions is what the requesting user may do in the team, expanded
	// from CallerRole by the service.
	Permissions []string
}

// UpdateTeamRequest represents the request body for updating a team
type UpdateTeamRequest struct {
	Name        *string `json:"name,omitempty"`
	Description *string `json:"description,omitempty"`
}

// TeamListResponse represents the response for listing teams
type TeamListResponse struct {
	Teams      JSONArray[Team] `json:"teams"`
	TotalCount int             `json:"total_count"`
	Page       int             `json:"page"`
	PageSize   int             `json:"page_size"`
}

// TeamMemberDetail represents detailed information about a team member
// including user information and invitation status
type TeamMemberDetail struct {
	UserID           string  `json:"user_id"`
	Email            string  `json:"email"`
	Name             string  `json:"name"`
	Role             string  `json:"role"`
	JoinedAt         string  `json:"joined_at"`
	InvitationStatus *string `json:"invitation_status,omitempty"` // "pending" or "accepted"
}

// TeamMembersListResponse represents the response for listing team members
type TeamMembersListResponse struct {
	Members    JSONArray[TeamMemberDetail] `json:"members"`
	TotalCount int                         `json:"total_count"`
	Page       int                         `json:"page"`
	PageSize   int                         `json:"page_size"`
}

// TeamSearchResult is a team matched by keyword search, carrying the relevance
// score the ranking ladder assigned it. See ProjectSearchResult for how the
// score should (and should not) be compared.
type TeamSearchResult struct {
	Team
	Score float64 `json:"score"`
}
