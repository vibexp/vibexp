package models

import (
	"time"
)

// UserBasicInfo is a safe, minimal DTO that exposes only non-sensitive user
// fields over the MCP protocol. Sensitive fields (GoogleID, IDPProvider,
// IDPSubject, Version) are intentionally excluded.
type UserBasicInfo struct {
	ID        string  `json:"id"`
	Email     string  `json:"email"`
	Name      string  `json:"name"`
	AvatarURL *string `json:"avatar_url,omitempty"`
	// DefaultTeamID is the user's default team in Organization.
	DefaultTeamID       *string   `json:"default_team_id,omitempty"`
	OnboardingCompleted bool      `json:"onboarding_completed"`
	CreatedAt           time.Time `json:"created_at"`
	// Organization is the one the connection is bound to.
	Organization *UserBasicOrganization `json:"organization,omitempty"`
}

// UserBasicOrganization names an organization in UserBasicInfo.
type UserBasicOrganization struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Slug string `json:"slug"`
}

// NewUserBasicInfo copies the safe subset of fields from u into a new
// UserBasicInfo. Sensitive fields are never copied.
func NewUserBasicInfo(u *User) *UserBasicInfo {
	return &UserBasicInfo{
		ID:                  u.ID,
		Email:               u.Email,
		Name:                u.Name,
		AvatarURL:           u.AvatarURL,
		OnboardingCompleted: u.OnboardingCompleted,
		CreatedAt:           u.CreatedAt,
	}
}

type User struct {
	ID          string  `json:"id" db:"id"`
	GoogleID    *string `json:"google_id,omitempty" db:"google_id"`
	IDPProvider *string `json:"idp_provider,omitempty" db:"idp_provider"`
	IDPSubject  *string `json:"idp_subject,omitempty" db:"idp_subject"`
	Email       string  `json:"email" db:"email"`
	// EmailVerifiedAt is when a sign-in provider first reported the current
	// Email as verified; it restarts when the email changes and is nil when
	// no provider has verified it. Not part of any API response.
	EmailVerifiedAt *time.Time `json:"-" db:"email_verified_at"`
	Name            string     `json:"name" db:"name"`
	AvatarURL       *string    `json:"avatar_url" db:"avatar_url"`
	// LastOrganizationID is the organization the user was last in. They may have
	// left it since: LastOrganization resolves it.
	LastOrganizationID *string `json:"-" db:"last_organization_id"`
	// DefaultTeamID is not stored: the default team belongs to the membership
	// (OrganizationMember). Responses that carry a user fill it, for clients that
	// do not read the one of the organization yet (#1781, deprecated).
	DefaultTeamID         *string    `json:"default_team_id,omitempty"`
	Status                string     `json:"status" db:"status"`
	OnboardingCompleted   bool       `json:"onboarding_completed" db:"onboarding_completed"`
	OnboardingCompletedAt *time.Time `json:"onboarding_completed_at,omitempty" db:"onboarding_completed_at"`
	CreatedAt             time.Time  `json:"created_at" db:"created_at"`
	UpdatedAt             time.Time  `json:"updated_at" db:"updated_at"`
	Version               int64      `json:"version" db:"version"`
	// SessionEpoch is the per-user session revocation counter (#1428). A cookie
	// session is valid only while the epoch it was minted under equals this
	// value. It is server-side state and is never serialized.
	SessionEpoch int64 `json:"-" db:"session_epoch"`
	// APITokensValidAfter is the bearer-token cut-off (#1449): an access token
	// issued before it does not authenticate. Nil when the user's API access
	// was never revoked. Server-side state, never serialized.
	APITokensValidAfter *time.Time `json:"-" db:"api_tokens_valid_after"`
}

// APIAccessRevocation is what revoking all of a user's API access removed.
type APIAccessRevocation struct {
	// TokensValidAfter is the new bearer-token cut-off of the user.
	TokensValidAfter time.Time
	// APIKeys is the number of API keys deleted.
	APIKeys int64
	// OAuthGrants is the number of stored OAuth rows deleted: access tokens,
	// refresh tokens, authorization codes, PKCE sessions and pending login
	// sessions.
	OAuthGrants int64
}

// CurrentUserResponse is the GET /api/v1/auth/me payload: the authenticated
// User plus session-relative flags. It embeds *User so every User field is
// inlined into the JSON, matching the CurrentUser schema (allOf[User, ...]).
// IsInstanceAdmin (root OR DB-granted admin) and IsRootInstanceAdmin (named in
// auth.instance_admins) are resolved per request by
// services.InstanceAdminResolver rather than stored on the domain model.
type CurrentUserResponse struct {
	*User
	IsInstanceAdmin     bool          `json:"is_instance_admin"`
	IsRootInstanceAdmin bool          `json:"is_root_instance_admin"`
	KnowledgeLoop       KnowledgeLoop `json:"knowledge_loop"`
	// LastOrganizationID is the one of Organizations to take the user to, nil when
	// there is none.
	LastOrganizationID *string `json:"last_organization_id"`
	// Organizations are the ones the user belongs to, the default one first.
	Organizations JSONArray[CurrentUserOrganization] `json:"organizations"`
}

// CurrentUserOrganization is an organization as /auth/me lists it.
type CurrentUserOrganization struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Slug string `json:"slug"`
	// Status is suspended when nobody can open the organization's teams.
	Status OrganizationStatus `json:"status"`
	Role   OrganizationRole   `json:"role"`
	// Permissions is what Role grants, empty for a plain member.
	Permissions JSONArray[string] `json:"permissions"`
	// DefaultTeamID is the team the user lands on in the organization.
	DefaultTeamID *string `json:"default_team_id"`
}

// KnowledgeLoop records when the user's AI tools first read from and first
// wrote back to VibeXP (spec schema KnowledgeLoop). Only AI-tool sources count
// (CLI, MCP, REST API); a nil time means it has not happened yet.
type KnowledgeLoop struct {
	FirstReadAt  *time.Time `json:"first_read_at"`
	FirstWriteAt *time.Time `json:"first_write_at"`
}

type GoogleUserInfo struct {
	ID            string `json:"id"`
	Email         string `json:"email"`
	VerifiedEmail bool   `json:"verified_email"`
	Name          string `json:"name"`
	GivenName     string `json:"given_name"`
	FamilyName    string `json:"family_name"`
	Picture       string `json:"picture"`
}

type ErrorResponse struct {
	Error   string `json:"error"`
	Message string `json:"message"`
}

type UserOnboardingProgress struct {
	User                                *User      `json:"user"`
	HasApiKeys                          bool       `json:"has_api_keys"`
	HasPrompts                          bool       `json:"has_prompts"`
	HasArtifacts                        bool       `json:"has_artifacts"`
	HasActiveSubscription               bool       `json:"has_active_subscription"`
	HasClaudeCodeIntegration            bool       `json:"has_claude_code_integration"`
	HasMemories                         bool       `json:"has_memories"`
	ClaudeCodeIntegrationLastAccessedAt *time.Time `json:"claude_code_integration_last_accessed_at,omitempty"`
}

// User account lifecycle states (users.status, #454). A suspended user is
// rejected at every authentication entry point — existing sessions, API keys
// and OAuth/MCP tokens all stop working immediately, not at expiry.
//
// Suspension is instance-local: it does not disable the account at the upstream
// identity provider.
//
// A deleted account was retired by the account purge (#1748): it had no
// organization membership for 30 days, so its personal data was removed and the
// row kept, as "Deleted user", only so the content it wrote keeps its author.
// It is refused wherever a suspended account is.
const (
	UserStatusActive    = "active"
	UserStatusSuspended = "suspended"
	UserStatusDeleted   = "deleted"
)

// IsSuspended reports whether the account is blocked from authenticating:
// suspended, or deleted (retired). Anything else is treated as active, so a row
// written before the status column existed (or by a future migration that adds
// a new non-blocking state) fails OPEN for authentication rather than locking
// users out.
func (u *User) IsSuspended() bool {
	return IsBlockedUserStatus(u.Status)
}

// IsBlockedUserStatus reports whether an account with status may not
// authenticate: it is suspended or deleted (retired).
func IsBlockedUserStatus(status string) bool {
	return status == UserStatusSuspended || status == UserStatusDeleted
}

// PurgeDueAccount is an account due to be retired (#1748): every organization
// membership it has is removed and the latest purge date has passed. Email,
// EmailVerifiedAt and Status are what an instance admin check needs.
type PurgeDueAccount struct {
	UserID          string
	Email           string
	EmailVerifiedAt *time.Time
	Status          string
	PurgeAfter      time.Time
}

// User returns the account as a User, for the instance admin check.
func (a PurgeDueAccount) User() *User {
	return &User{ID: a.UserID, Email: a.Email, EmailVerifiedAt: a.EmailVerifiedAt, Status: a.Status}
}
