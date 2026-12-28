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

func TestNewOrganizationSettingAlreadyExistsError(t *testing.T) {
	err := NewOrganizationSettingAlreadyExistsError("search settings")

	assert.Equal(t, http.StatusConflict, err.Status)
	assert.Equal(t, "ORGANIZATION_SETTING_ALREADY_EXISTS", err.Code)
	assert.Equal(t, "Organization Setting Already Exists", err.Title)
	assert.Contains(t, err.Detail, "search settings")
	assert.Contains(t, err.Detail, "replace=true")
	assert.Equal(t, map[string]any{"setting": "search settings"}, err.Metadata)
}

func TestNewSourceTeamSettingNotFoundError(t *testing.T) {
	err := NewSourceTeamSettingNotFoundError("email provider")

	assert.Equal(t, http.StatusNotFound, err.Status)
	assert.Equal(t, "SOURCE_TEAM_SETTING_NOT_FOUND", err.Code)
	assert.Equal(t, "Source Team Setting Not Found", err.Title)
	assert.Contains(t, err.Detail, "email provider")
	assert.Equal(t, map[string]any{"setting": "email provider"}, err.Metadata)
}
