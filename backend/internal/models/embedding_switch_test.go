package models

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestEmbeddingSwitchTeam_Startable(t *testing.T) {
	status := func(s EmbeddingSwitchStatus) *EmbeddingSwitchStatus { return &s }
	skipped := EmbeddingSwitchCounts{Skipped: 2}
	for name, tt := range map[string]struct {
		team        EmbeddingSwitchTeam
		all, byName bool
	}{
		"not switched":                   {EmbeddingSwitchTeam{}, true, true},
		"switched":                       {EmbeddingSwitchTeam{Switched: true}, false, false},
		"switched, something is missing": {EmbeddingSwitchTeam{Switched: true, Missing: 1}, true, true},
		"only skipped documents missing": {EmbeddingSwitchTeam{Switched: true, Missing: 2, Counts: skipped, Status: status(EmbeddingSwitchDone)}, false, true},
		"switched, then a refill failed": {EmbeddingSwitchTeam{Switched: true, Missing: 2, Counts: skipped, Status: status(EmbeddingSwitchFailed)}, true, true},
		"waiting":                        {EmbeddingSwitchTeam{Status: status(EmbeddingSwitchPending)}, false, false},
		"running":                        {EmbeddingSwitchTeam{Status: status(EmbeddingSwitchRunning)}, false, false},
		"failed":                         {EmbeddingSwitchTeam{Status: status(EmbeddingSwitchFailed)}, true, true},
	} {
		t.Run(name, func(t *testing.T) {
			assert.Equal(t, tt.all, tt.team.Startable())
			assert.Equal(t, tt.byName, tt.team.StartableByName())
		})
	}
}
