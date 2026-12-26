package models

import "time"

// TeamMoveRequest moves a shared team to another organization (#1784).
type TeamMoveRequest struct {
	TeamID             string
	FromOrganizationID string
	ToOrganizationID   string
	// Slug replaces the team's slug, "" keeps it.
	Slug string
	// RequestedBy is the instance admin.
	RequestedBy string
	// DryRun undoes everything and only reports it.
	DryRun bool
}

// TeamMoveMember is a member of a team that is moved.
type TeamMoveMember struct {
	UserID, Email, Name string
	Role                TeamMemberRole
	JoinedAt            time.Time
	// Stays is whether the person is an active member of the destination.
	Stays bool
}

// TeamMoveDefinition is a custom status or type that was copied to the team.
type TeamMoveDefinition struct {
	ResourceType, Slug, Name string
}

// TeamMoveSearch is what a move does to a team's semantic search.
type TeamMoveSearch string

const (
	// TeamMoveSearchUnchanged: the team's embeddings stay usable.
	TeamMoveSearchUnchanged TeamMoveSearch = "unchanged"
	// TeamMoveSearchReembedding: keyword search until the team is re-embedded.
	TeamMoveSearchReembedding TeamMoveSearch = "re_embedding"
	// TeamMoveSearchKeywordOnly: the destination has no embedding provider.
	TeamMoveSearchKeywordOnly TeamMoveSearch = "keyword_only"
)

// TeamMove is what a move changed, or would change.
type TeamMove struct {
	TeamName, TeamSlug       string
	FromOrganizationName     string
	ToOrganizationName       string
	PreviousOwnerID, OwnerID string
	// Members have the roles they have afterwards, those who lose access the
	// ones they had.
	Members          []TeamMoveMember
	Statuses, Types  []TeamMoveDefinition
	SettingsInactive []OrganizationSettingGroup
	// AISummaryProviderCleared: the team's AI summaries used a model provider of
	// the old organization.
	AISummaryProviderCleared bool
	// InvitationsChanged counts pending invitations that no longer assign the team.
	InvitationsChanged int
	// MembersWithOldCredentials counts those who stay and hold an API key or an
	// MCP connection of the old organization, which does not reach the team.
	MembersWithOldCredentials int
	Search                    TeamMoveSearch
}
