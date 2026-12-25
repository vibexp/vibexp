package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	apierrors "github.com/vibexp/vibexp/internal/errors"
	"github.com/vibexp/vibexp/internal/models"
)

// TestParseTeamMemberRole_ValidRoles tests role parsing
func TestParseTeamMemberRole_ValidRoles(t *testing.T) {
	tests := []struct {
		name        string
		roleStr     string
		expected    models.TeamMemberRole
		expectError bool
	}{
		{
			name:        "Member role",
			roleStr:     "member",
			expected:    models.TeamMemberRoleMember,
			expectError: false,
		},
		{
			name:        "Admin role",
			roleStr:     "admin",
			expected:    models.TeamMemberRoleAdmin,
			expectError: false,
		},
		{
			name:        "Invalid role",
			roleStr:     "owner",
			expected:    "",
			expectError: true,
		},
		{
			name:        "Empty role",
			roleStr:     "",
			expected:    "",
			expectError: true,
		},
		{
			name:        "Uppercase role",
			roleStr:     "MEMBER",
			expected:    "",
			expectError: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			role, err := parseTeamMemberRole(tt.roleStr)
			if tt.expectError {
				assert.Error(t, err)
			} else {
				assert.NoError(t, err)
				assert.Equal(t, tt.expected, role)
			}
		})
	}
}

// Invited addresses the access allowlist does not admit: a validation error
// with one field-level entry per address, so the form can say which to remove
// (#1434).
func TestInviteesNotAllowedAPIError(t *testing.T) {
	rr := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/v1/teams/t/invitations", nil)

	apierrors.WriteJSONError(rr, req, inviteesNotAllowedAPIError(
		[]string{"mallory@elsewhere.test", "eve@elsewhere.test"}))

	require.Equal(t, http.StatusBadRequest, rr.Code, rr.Body.String())
	var body struct {
		Code             string `json:"code"`
		Detail           string `json:"detail"`
		ValidationErrors []struct {
			Field, Message, Code string
		} `json:"validation_errors"`
	}
	require.NoError(t, json.Unmarshal(rr.Body.Bytes(), &body))
	assert.Contains(t, body.Detail, "No invitations were sent")
	assert.Contains(t, body.Detail, "mallory@elsewhere.test")
	assert.Contains(t, body.Detail, "eve@elsewhere.test")
	require.Len(t, body.ValidationErrors, 2)
	for i, email := range []string{"mallory@elsewhere.test", "eve@elsewhere.test"} {
		assert.Equal(t, "emails", body.ValidationErrors[i].Field)
		assert.Equal(t, codeEmailNotAllowed, body.ValidationErrors[i].Code)
		assert.Contains(t, body.ValidationErrors[i].Message, email)
	}
}
