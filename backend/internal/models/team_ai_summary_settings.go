package models

import "time"

// TeamAISummarySettings is a team's override of the instance AI summary
// defaults (InstanceAISummarySettings, or the built-in defaults when none are
// stored).
//
// The override is whole-row, never per-field: a team either owns this complete
// profile or has no row at all and inherits its organization's profile, or else
// every instance default. That is the same contract TeamSearchSettings carries,
// and for the same reason — blending a team's TopN with the instance's Style
// would make "what is in effect" depend on which columns happened to be
// written.
//
// There are deliberately no context-budget fields (per-document chars, total
// context chars, request timeout): those size the context the server assembles
// per request, so they stay instance-only and a team cannot raise them.
type TeamAISummarySettings struct {
	TeamID string `json:"team_id" db:"team_id"`
	// Enabled is an explicit on/off, independent of whether the team has a
	// usable model provider configured.
	Enabled bool `json:"enabled" db:"enabled"`
	// ModelProviderID selects a model provider of the team or its organization.
	// Empty means "use the default provider", the team's or else the
	// organization's — which is also what the column becomes
	// when the referenced provider is deleted (ON DELETE SET NULL).
	ModelProviderID *string `json:"model_provider_id" db:"model_provider_id"`
	// TopN is how many documents are fed to the summariser. It is bounded
	// above by the hard limit MaxAISummaryTopN.
	TopN            int       `json:"top_n" db:"top_n"`
	Style           string    `json:"style" db:"style"`
	MaxOutputTokens int       `json:"max_output_tokens" db:"max_output_tokens"`
	CreatedAt       time.Time `json:"created_at" db:"created_at"`
	UpdatedAt       time.Time `json:"updated_at" db:"updated_at"`
	Version         int64     `json:"version" db:"version"`
}

// Provenance of the AI summary settings in effect for a team.
const (
	// TeamAISummarySettingsSourceInstance means neither the team nor its
	// organization has a profile that applies, so the team inherits the instance
	// defaults (the instance settings, or the built-in defaults when none are
	// stored).
	TeamAISummarySettingsSourceInstance = "instance"
	// TeamAISummarySettingsSourceTeam means the team has stored its own profile.
	TeamAISummarySettingsSourceTeam = "team"
	// TeamAISummarySettingsSourceOrganization means the team inherits the profile
	// of its organization.
	TeamAISummarySettingsSourceOrganization = "organization"
)

// The closed set of summary styles. It is mirrored by the CHECK constraints on
// team_ai_summary_settings.style and instance_ai_summary_settings.style —
// adding a style means changing all three.
const (
	// AISummaryStyleConcise asks for the shortest useful answer.
	AISummaryStyleConcise = "concise"
	// AISummaryStyleBalanced is the default: a few sentences of substance.
	AISummaryStyleBalanced = "balanced"
	// AISummaryStyleDetailed asks for the fullest answer the token budget allows.
	AISummaryStyleDetailed = "detailed"
)

// AISummaryStyles lists every valid style, in increasing order of length. It is
// the single definition shared by config validation and the settings service,
// so the two can never disagree on what is acceptable.
var AISummaryStyles = []string{
	AISummaryStyleConcise,
	AISummaryStyleBalanced,
	AISummaryStyleDetailed,
}

// IsValidAISummaryStyle reports whether s is one of AISummaryStyles.
func IsValidAISummaryStyle(s string) bool {
	for _, style := range AISummaryStyles {
		if s == style {
			return true
		}
	}
	return false
}

// TeamAISummarySettingsValues is a complete summary profile, without the storage
// metadata (team id, timestamps, version) carried by TeamAISummarySettings. It
// is what clients send on an update and what the API echoes back.
type TeamAISummarySettingsValues struct {
	Enabled         bool    `json:"enabled"`
	ModelProviderID *string `json:"model_provider_id"`
	TopN            int     `json:"top_n"`
	Style           string  `json:"style"`
	MaxOutputTokens int     `json:"max_output_tokens"`
}

// TeamAISummarySettingsView is the read model for a team's AI summary settings:
// the effective values plus everything a client needs to render the whole
// settings surface from one response — where the values came from, the defaults
// a reset would restore, and the hard limits on TopN and MaxOutputTokens.
type TeamAISummarySettingsView struct {
	// Source is one of the TeamAISummarySettingsSource constants.
	Source           string
	Values           TeamAISummarySettingsValues
	InstanceDefaults TeamAISummarySettingsValues
	// OrganizationDefaults is the profile of the team's organization, nil when
	// it stores none. A reset lands there, or else on InstanceDefaults.
	OrganizationDefaults *TeamAISummarySettingsValues
	// TeamOverrideAllowed says whether the organization lets its teams have a
	// profile of their own.
	TeamOverrideAllowed bool
	// MaxTopN is the hard limit MaxAISummaryTopN on Values.TopN. It is
	// deprecated on the wire (#1199) and kept only for client compatibility:
	// no instance setting narrows it any more.
	MaxTopN int
	// MaxOutputTokensCeiling is the hard limit MaxAISummaryOutputTokens on
	// Values.MaxOutputTokens, deprecated for the same reason as MaxTopN.
	MaxOutputTokensCeiling int
	// Available reports whether the team has at least one model provider row
	// (existence, not health) — AI summaries cannot run without one regardless
	// of Values.Enabled.
	Available bool
}

// AISummaryAvailability tells a client whether an AI Summary can be generated
// for a team's search results (#1074). It rides on the REST search response so
// the SPA can decide whether to render the summary section without a second
// round-trip; the MCP and CLI search surfaces never carry it.
type AISummaryAvailability struct {
	// Available reports that the team has at least one model provider row.
	Available bool `json:"available"`
	// Enabled reports that the team has not turned the feature off.
	Enabled bool `json:"enabled"`
}
