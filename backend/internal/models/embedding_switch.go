package models

// EmbeddingSwitchStatus is how far a team's move onto its organization's
// embedding provider is (#1756).
type EmbeddingSwitchStatus string

const (
	// EmbeddingSwitchNotStarted is reported for a team that was never asked to
	// switch; it is not stored.
	EmbeddingSwitchNotStarted EmbeddingSwitchStatus = "not_started"

	EmbeddingSwitchPending EmbeddingSwitchStatus = "pending"
	EmbeddingSwitchRunning EmbeddingSwitchStatus = "running"
	EmbeddingSwitchDone    EmbeddingSwitchStatus = "done"
	EmbeddingSwitchFailed  EmbeddingSwitchStatus = "failed"
)

// EmbeddingSwitchFailure says why a switch failed, in terms that reveal nothing
// of what the provider answered.
type EmbeddingSwitchFailure string

const (
	// EmbeddingSwitchProviderRejected: the provider refused the requests.
	EmbeddingSwitchProviderRejected EmbeddingSwitchFailure = "provider_rejected"
	// EmbeddingSwitchProviderUnavailable: it did not answer, or not with usable
	// embeddings.
	EmbeddingSwitchProviderUnavailable EmbeddingSwitchFailure = "provider_unavailable"
	EmbeddingSwitchInternalError       EmbeddingSwitchFailure = "internal_error"
)

// EmbeddingSwitch is one claimed switch.
type EmbeddingSwitch struct {
	TeamID         string
	OrganizationID string
	ProviderID     string
	ModelID        string
	// Embedded is what earlier claims have done, when this one resumes.
	Embedded int
	// IsPersonal marks a private workspace.
	IsPersonal bool
}

// EmbeddingSwitchCounts is what a switch has done so far. Skipped items were
// rejected by the provider for their content, or are empty.
type EmbeddingSwitchCounts struct {
	Embedded int
	Skipped  int
}

// EmbeddingSwitchTeam is where one team stands with respect to its
// organization's embedding provider.
type EmbeddingSwitchTeam struct {
	TeamID     string
	Name       string
	IsPersonal bool
	// Switched reports that the team already searches with the provider.
	Switched bool
	// LegacyModel is the model of the team's own provider, nil without one.
	LegacyModel *string
	// Status is nil for a team that was never asked to switch.
	Status        *EmbeddingSwitchStatus
	FailureReason *EmbeddingSwitchFailure
	Counts        EmbeddingSwitchCounts
	// Documents counts the team's embeddable items, Missing those without a
	// vector of the organization's model.
	Documents int
	Missing   int
}

// InProgress reports whether the switch waits or runs.
func (t *EmbeddingSwitchTeam) InProgress() bool {
	return t.Status != nil && (*t.Status == EmbeddingSwitchPending || *t.Status == EmbeddingSwitchRunning)
}

// Startable reports whether a start of all teams includes this one. Items that
// were skipped would only be skipped again, unless the whole switch failed.
func (t *EmbeddingSwitchTeam) Startable() bool {
	failed := t.Status != nil && *t.Status == EmbeddingSwitchFailed
	return t.StartableByName() && (!t.Switched || failed || t.Missing > t.Counts.Skipped)
}

// StartableByName reports whether a start that names the team does something: it
// also tries skipped items again, for example after the provider was changed.
func (t *EmbeddingSwitchTeam) StartableByName() bool {
	return !t.InProgress() && (!t.Switched || t.Missing > 0)
}

// TeamEmbeddingSwitchOver is what a team's members see of its move onto the
// organization's embedding provider.
type TeamEmbeddingSwitchOver struct {
	// Model is the model of the organization's provider.
	Model         string                `json:"model"`
	Switched      bool                  `json:"is_switched"`
	Status        EmbeddingSwitchStatus `json:"status"`
	EmbeddedCount int                   `json:"embedded_count"`
}

// EmbeddingSwitchOver is where an organization stands in moving its teams onto
// its embedding provider.
type EmbeddingSwitchOver struct {
	ProviderID string
	ModelID    string
	// Teams leaves out the private workspaces, which are only counted.
	Teams             []EmbeddingSwitchTeam
	PrivateWorkspaces EmbeddingSwitchWorkspaces
}

// EmbeddingSwitchWorkspaces sums up the private workspaces. One can be both
// switched and in progress, when it gets embeddings that were missing.
type EmbeddingSwitchWorkspaces struct {
	Total      int
	Switched   int
	InProgress int
	Failed     int
	Startable  int
	Documents  int
	Missing    int
}

// NewEmbeddingSwitchOver separates the private workspaces from the teams.
func NewEmbeddingSwitchOver(provider *EmbeddingProvider, teams []EmbeddingSwitchTeam) *EmbeddingSwitchOver {
	over := &EmbeddingSwitchOver{
		ProviderID: provider.ID, ModelID: provider.Model, Teams: make([]EmbeddingSwitchTeam, 0, len(teams)),
	}
	for i := range teams {
		if teams[i].IsPersonal {
			over.PrivateWorkspaces.add(&teams[i])
		} else {
			over.Teams = append(over.Teams, teams[i])
		}
	}
	return over
}

func (w *EmbeddingSwitchWorkspaces) add(team *EmbeddingSwitchTeam) {
	w.Total++
	w.Documents += team.Documents
	w.Missing += team.Missing
	if team.Switched {
		w.Switched++
	}
	if team.InProgress() {
		w.InProgress++
	}
	if team.Status != nil && *team.Status == EmbeddingSwitchFailed {
		w.Failed++
	}
	if team.Startable() {
		w.Startable++
	}
}
