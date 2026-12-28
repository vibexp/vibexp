package errors

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestNewTeamOverrideNotAllowedError(t *testing.T) {
	err := NewTeamOverrideNotAllowedError("model_providers", "org-1")

	assert.Equal(t, http.StatusForbidden, err.Status)
	assert.Equal(t, "TEAM_OVERRIDE_NOT_ALLOWED", err.Code)
	assert.Equal(t, "Team Override Not Allowed", err.Title)
	// The detail names the group and the organization's settings, and so does
	// the metadata a client reads.
	assert.Contains(t, err.Detail, `"model_providers"`)
	assert.Contains(t, err.Detail, "organization's settings")
	assert.Equal(t, map[string]any{"setting_group": "model_providers", "organization_id": "org-1"}, err.Metadata)
}

func TestNewTeamOverrideSwitchIrreversibleError(t *testing.T) {
	err := NewTeamOverrideSwitchIrreversibleError([]string{"search", "email"})

	assert.Equal(t, http.StatusConflict, err.Status)
	assert.Equal(t, "TEAM_OVERRIDE_SWITCH_IRREVERSIBLE", err.Code)
	assert.Equal(t, "Team Override Switch Is One-Way", err.Title)
	assert.Contains(t, err.Detail, "one-way")
	assert.Contains(t, err.Detail, "search, email")
	assert.Equal(t, map[string]any{"setting_groups": []string{"search", "email"}}, err.Metadata)
}
