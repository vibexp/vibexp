package models

import (
	"time"
)

// EmailNotificationPreferences contains email notification settings
type EmailNotificationPreferences struct {
	PlatformAnnouncement bool `json:"platform_announcement"`
	AccountSecurity      bool `json:"account_security"`
	NewFeature           bool `json:"new_feature"`
	MarketingPromotional bool `json:"marketing_promotional"`
}

// NotificationTypePreference controls per-type delivery for each channel.
// Email values: "instant" | "digest" | "none"
type NotificationTypePreference struct {
	InApp bool   `json:"in_app"`
	Email string `json:"email"`
}

// NotificationChannelPreferences controls global channel on/off switches
type NotificationChannelPreferences struct {
	InApp bool `json:"in_app"`
	Email bool `json:"email"`
}

// NotificationPreferences aggregates channel and per-type preferences
type NotificationPreferences struct {
	Channels NotificationChannelPreferences        `json:"channels"`
	Types    map[string]NotificationTypePreference `json:"types"`
}

// Preferences contains all user preference categories
type Preferences struct {
	EmailNotification EmailNotificationPreferences `json:"email_notification"`
	Notifications     NotificationPreferences      `json:"notifications"`
}

// UserPreferences represents the user preferences entity stored in the database
type UserPreferences struct {
	ID          string      `json:"id" db:"id"`
	UserID      string      `json:"user_id" db:"user_id"`
	Preferences Preferences `json:"preferences" db:"preferences"`
	CreatedAt   time.Time   `json:"created_at" db:"created_at"`
	UpdatedAt   time.Time   `json:"updated_at" db:"updated_at"`
	Version     int64       `json:"version" db:"version"`
}

// UpdatePreferencesRequest represents the request to update user preferences
type UpdatePreferencesRequest struct {
	EmailNotification *EmailNotificationPreferences `json:"email_notification,omitempty"`
	Notifications     *NotificationPreferences      `json:"notifications,omitempty"`
}

// PreferencesResponse represents the API response for user preferences
type PreferencesResponse struct {
	Preferences Preferences `json:"preferences"`
	UpdatedAt   time.Time   `json:"updated_at"`
}

// NotificationTypeTeamMembershipCreated tells someone they were added to a team.
const NotificationTypeTeamMembershipCreated = "team.membership.created"

// DefaultNotificationPreferences returns sensible default notification preferences
func DefaultNotificationPreferences() NotificationPreferences {
	return NotificationPreferences{
		Channels: NotificationChannelPreferences{
			InApp: true,
			Email: true,
		},
		Types: map[string]NotificationTypePreference{
			"feed.item.created": {
				InApp: true,
				Email: "digest",
			},
			"feed.reply.created": {
				InApp: true,
				Email: "instant",
			},
			"team.invitation": {
				InApp: true,
				Email: "instant",
			},
			NotificationTypeTeamMembershipCreated: {
				InApp: true,
				Email: "none",
			},
		},
	}
}

// DefaultPreferences returns the default preferences for a new user
func DefaultPreferences() Preferences {
	return Preferences{
		EmailNotification: EmailNotificationPreferences{
			PlatformAnnouncement: true,
			AccountSecurity:      true,
			NewFeature:           true,
			MarketingPromotional: false,
		},
		Notifications: DefaultNotificationPreferences(),
	}
}

// Admin saved filter presets (#1147). They live in the admin's own
// preferences document under admin.saved_filters.<list>, outside the typed
// Preferences struct, so the user-facing /preferences payload never shows them.
const (
	// AdminSavedFilterListAudit is the instance audit log (#1516), the only
	// list the instance administration has since the users, teams and projects
	// lists were removed (#1783). Presets stored for those stay in the document
	// and are no longer read.
	AdminSavedFilterListAudit = "audit"

	// MaxAdminSavedFilterPresets caps the presets one admin may keep per list.
	MaxAdminSavedFilterPresets = 20
)

// AdminSavedFilterPreset is one named filter preset of an admin list. Query is
// the list's URL filter state (param → value); the server stores it opaquely.
type AdminSavedFilterPreset struct {
	ID    string            `json:"id"`
	Name  string            `json:"name"`
	Query map[string]string `json:"query"`
}
