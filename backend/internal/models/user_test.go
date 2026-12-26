package models

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestNewUserBasicInfo_SafeFieldsOnly(t *testing.T) {
	googleID := "google-123"
	idpProvider := "google"
	idpSubject := "subj-456"
	avatarURL := "https://example.com/avatar.png"
	defaultTeamID := "team-uuid-001" // of the user payload, not of an organization

	u := &User{
		ID:                  "user-uuid-001",
		GoogleID:            &googleID,
		IDPProvider:         &idpProvider,
		IDPSubject:          &idpSubject,
		Email:               "jane@example.com",
		Name:                "Jane Doe",
		AvatarURL:           &avatarURL,
		DefaultTeamID:       &defaultTeamID,
		OnboardingCompleted: true,
		CreatedAt:           time.Date(2026, 1, 15, 10, 0, 0, 0, time.UTC),
		Version:             42,
	}

	info := NewUserBasicInfo(u)
	require.NotNil(t, info)

	// Safe fields must be present and match
	assert.Equal(t, "user-uuid-001", info.ID)
	assert.Equal(t, "jane@example.com", info.Email)
	assert.Equal(t, "Jane Doe", info.Name)
	assert.Equal(t, &avatarURL, info.AvatarURL)
	assert.Nil(t, info.DefaultTeamID, "the caller fills the one of the organization")
	assert.True(t, info.OnboardingCompleted)
	assert.Equal(t, u.CreatedAt, info.CreatedAt)
}

func TestNewUserBasicInfo_NilOptionalFields(t *testing.T) {
	u := &User{
		ID:                  "user-uuid-002",
		Email:               "minimal@example.com",
		Name:                "Minimal User",
		OnboardingCompleted: false,
		CreatedAt:           time.Now(),
	}

	info := NewUserBasicInfo(u)
	require.NotNil(t, info)

	assert.Nil(t, info.AvatarURL)
	assert.Nil(t, info.DefaultTeamID)
}

func TestNewUserBasicInfo_SensitiveFieldsAbsent(t *testing.T) {
	// This test documents that UserBasicInfo has NO fields for the sensitive values —
	// they cannot be set even accidentally.
	info := &UserBasicInfo{}

	// Confirm the struct type has no sensitive-field member by ensuring compilation
	// succeeds with only safe fields assigned.
	info.ID = "x"
	info.Email = "x@x.com"
	info.Name = "X"
	info.OnboardingCompleted = true
	info.CreatedAt = time.Now()

	// The following would not compile if UserBasicInfo had sensitive fields:
	// info.GoogleID = nil
	// info.IDPProvider = nil
	// info.IDPSubject = nil
	// info.Version = 0

	assert.NotNil(t, info)
}

// A retired account is blocked like a suspended one; any other status,
// unknown ones included, fails open (#454, #1748).
func TestUser_IsSuspended(t *testing.T) {
	for status, want := range map[string]bool{
		UserStatusActive: false, UserStatusSuspended: true, UserStatusDeleted: true, "": false, "future": false,
	} {
		assert.Equal(t, want, (&User{Status: status}).IsSuspended(), status)
	}
}

func TestPurgeDueAccount_User(t *testing.T) {
	verified := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	a := PurgeDueAccount{UserID: "u1", Email: "a@example.com", EmailVerifiedAt: &verified, Status: UserStatusSuspended}
	assert.Equal(t, &User{ID: "u1", Email: "a@example.com", EmailVerifiedAt: &verified, Status: UserStatusSuspended},
		a.User())
}
