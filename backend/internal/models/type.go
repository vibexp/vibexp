package models

import "time"

// Type is a resource-type-agnostic, team-customizable category (for example an
// artifact's "Work reports" / "Bug report"). System defaults are global rows
// (IsSystem true, no owner) visible to every team; a custom type belongs either
// to a team or to an organization, whose teams all inherit it (#1760). A slug is
// unique per owner and resource type. Where a team and its organization both have
// it (see repositories.OrganizationTypeRepository), the team's own row applies in
// that team.
type Type struct {
	ID             string    `json:"id" db:"id"`
	TeamID         string    `json:"team_id,omitempty" db:"team_id"`
	OrganizationID string    `json:"organization_id,omitempty" db:"organization_id"`
	ResourceType   string    `json:"resource_type" db:"resource_type"`
	Slug           string    `json:"slug" db:"slug"`
	Name           string    `json:"name" db:"name"`
	IsSystem       bool      `json:"is_system" db:"is_system"`
	CreatedBy      string    `json:"created_by,omitempty" db:"created_by"`
	CreatedAt      time.Time `json:"created_at" db:"created_at"`
	UpdatedAt      time.Time `json:"updated_at" db:"updated_at"`
}

// Source says who defined the type: VibeXP, the organization or the team.
func (t *Type) Source() DefinitionSource {
	switch {
	case t.IsSystem:
		return DefinitionSourceSystem
	case t.OrganizationID != "":
		return DefinitionSourceOrganization
	default:
		return DefinitionSourceTeam
	}
}
