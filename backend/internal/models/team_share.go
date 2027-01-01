package models

// TeamSharingMode describes who a team is shared with inside its organization (#1705).
type TeamSharingMode string

// Sharing modes of a team.
const (
	TeamSharingModeOff      TeamSharingMode = "off"
	TeamSharingModeAll      TeamSharingMode = "all"
	TeamSharingModeSelected TeamSharingMode = "selected"
)

// IsValid reports whether m is one of the documented team sharing modes.
func (m TeamSharingMode) IsValid() bool {
	switch m {
	case TeamSharingModeOff, TeamSharingModeAll, TeamSharingModeSelected:
		return true
	}
	return false
}

// TeamSharing is a team's intra-organization sharing configuration.
type TeamSharing struct {
	TeamID        string
	Mode          TeamSharingMode
	TargetTeamIDs JSONArray[string]
}

// TeamSharingSummary is the read-only sharing summary exposed on Team detail
// responses for members and managers (#1706).
type TeamSharingSummary struct {
	Mode        TeamSharingMode `json:"mode"`
	TargetCount int             `json:"target_count"`
}

// TeamSharingChange describes the result of replacing a team's sharing
// configuration, including the previous state so callers can decide whether to
// record an audit event.
type TeamSharingChange struct {
	SourceTeamName string
	Previous       TeamSharing
	Current        TeamSharing
	Changed        bool
}
