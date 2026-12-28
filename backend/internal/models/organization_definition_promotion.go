package models

// PromoteDefinitionAffectedTeam describes one shared team whose legacy status
// or artifact type row will be replaced by an organization definition (#2000).
// Private workspaces never appear here.
type PromoteDefinitionAffectedTeam struct {
	TeamID        string
	TeamName      string
	DefinitionID  string
	CurrentName   string
	ResourceCount int
}

// PromoteOrganizationDefinitionPreview summarizes the teams and resources
// affected by promoting a legacy team status or artifact type slug (#2000).
type PromoteOrganizationDefinitionPreview struct {
	ResourceType       string
	Slug               string
	SuggestedName      string
	HasNameConflict    bool
	DistinctNames      JSONArray[string]
	TotalResourceCount int
	AffectedTeams      JSONArray[PromoteDefinitionAffectedTeam]
}

// OrganizationStatusPromotionResult is the committed outcome of promoting a
// legacy team status to the organization (#2000).
type OrganizationStatusPromotionResult struct {
	Status                *TeamStatus
	PromotedTeamsCount    int
	PromotedTeamIDs       []string
	PromotedTeamNames     []string
	AffectedResourceCount int
}

// OrganizationTypePromotionResult is the committed outcome of promoting a
// legacy team artifact type to the organization (#2000).
type OrganizationTypePromotionResult struct {
	Type                  *Type
	PromotedTeamsCount    int
	PromotedTeamIDs       []string
	PromotedTeamNames     []string
	AffectedResourceCount int
}
