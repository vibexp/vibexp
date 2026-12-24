package models

import "time"

// TeamStatus is a custom status of a resource type, stored in `team_statuses`:
// one a team defined (epic #1263), or one an organization defined for all of its
// teams (#1760). Exactly one of TeamID and OrganizationID is set. Unlike Type
// there are no system rows: the system statuses stay in Go (SystemStatusesFor).
// A slug is unique per owner and resource type. Where a team and its
// organization both have it (see repositories.OrganizationStatusRepository), the
// team's own row applies in that team.
type TeamStatus struct {
	ID             string `json:"id" db:"id"`
	TeamID         string `json:"team_id,omitempty" db:"team_id"`
	OrganizationID string `json:"organization_id,omitempty" db:"organization_id"`
	// ResourceType is one of StatusResourceTypes (singular: "prompt", ...).
	ResourceType string `json:"resource_type" db:"resource_type"`
	// Slug is the value stored in the resource's status column.
	Slug string `json:"slug" db:"slug"`
	Name string `json:"name" db:"name"`
	// CreatedBy is nil once the creating user has been deleted (ON DELETE SET
	// NULL), or when the row was created without an actor.
	CreatedBy *string   `json:"created_by,omitempty" db:"created_by"`
	CreatedAt time.Time `json:"created_at" db:"created_at"`
	UpdatedAt time.Time `json:"updated_at" db:"updated_at"`
}

// Source says whether the team or its organization defined the status.
func (s *TeamStatus) Source() DefinitionSource {
	if s.OrganizationID != "" {
		return DefinitionSourceOrganization
	}
	return DefinitionSourceTeam
}
