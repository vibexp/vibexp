package models

// DefinitionSource names who defined a status or a type a team can use (#1760).
type DefinitionSource string

const (
	// DefinitionSourceSystem is built into VibeXP and the same for every team.
	DefinitionSourceSystem DefinitionSource = "system"
	// DefinitionSourceOrganization is defined by the team's organization, which
	// every team of that organization inherits.
	DefinitionSourceOrganization DefinitionSource = "organization"
	// DefinitionSourceTeam is defined by the team itself.
	DefinitionSourceTeam DefinitionSource = "team"
)

// AllDefinitionSources lists every source, in the order a catalog lists them.
func AllDefinitionSources() []DefinitionSource {
	return []DefinitionSource{DefinitionSourceSystem, DefinitionSourceOrganization, DefinitionSourceTeam}
}
