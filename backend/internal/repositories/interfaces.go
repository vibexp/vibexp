// Package repositories defines the data-access contracts for the backend.
//
// Not-found contract: repositories signal "no row exists" via the exported
// Err*NotFound sentinel errors below (possibly wrapped with %w). Callers must
// detect the condition with errors.Is(err, repositories.ErrXNotFound) — never
// by matching on the error text. The handful of lookup methods that instead
// return an empty result for a missing row (e.g. (nil, nil)) document that
// behavior explicitly on the method's godoc.
package repositories

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/vibexp/vibexp/internal/models"
)

// LockedResourcesError refuses an indirect delete or move because it would
// remove or rewrite locked resources (issue #1290). Reason is one of
// ErrProjectHasLockedResources, ErrTypeUsedByLockedResource and
// ErrTeamStatusUsedByLockedResource, so callers can branch with errors.Is;
// handlers read Resources with errors.As to tell the caller what to unlock.
//
// It lives here rather than in services because the project migration service
// raises it too, and that package cannot import services (import cycle).
type LockedResourcesError struct {
	Reason error
	// Resources names the locked resources, at most
	// models.LockedResourceListLimit of them. It is never empty.
	Resources []models.LockedResourceRef
}

// Error implements the error interface.
func (e *LockedResourcesError) Error() string {
	return fmt.Sprintf("%v (%d listed)", e.Reason, len(e.Resources))
}

// Unwrap returns the reason sentinel.
func (e *LockedResourcesError) Unwrap() error {
	return e.Reason
}

// SlugUsedByTeamsError refuses an organization status or type because teams of
// the organization already have one with its slug (#1760). It names only teams an
// organization admin can see: private workspaces are never mentioned.
type SlugUsedByTeamsError struct {
	// TeamNames are the names of the teams, at most MaxSlugConflictTeams.
	TeamNames []string
	// TeamCount is how many teams there are.
	TeamCount int
}

// MaxSlugConflictTeams caps the names a SlugUsedByTeamsError carries.
const MaxSlugConflictTeams = 5

// Error implements the error interface.
func (e *SlugUsedByTeamsError) Error() string {
	return fmt.Sprintf("slug is used by %d team(s) of the organization", e.TeamCount)
}

// LockedResourcesCountError refuses to delete an organization status or type
// because locked resources carry it (#1760). It counts them and names none: an
// organization admin may delete a definition without being a member of the teams
// that use it, and so may not learn what those teams wrote.
type LockedResourcesCountError struct {
	// Reason is ErrTypeUsedByLockedResource or ErrTeamStatusUsedByLockedResource.
	Reason error
	Count  int
}

// Error implements the error interface.
func (e *LockedResourcesCountError) Error() string {
	return fmt.Sprintf("%v (%d resources)", e.Reason, e.Count)
}

// Unwrap returns the reason sentinel.
func (e *LockedResourcesCountError) Unwrap() error {
	return e.Reason
}

// Sentinel errors for repository operations
var (
	// ErrGitHubInstallationNotFound is returned when a GitHub installation is not found
	ErrGitHubInstallationNotFound = errors.New("GitHub installation not found")

	// ErrGitHubInstallationTaken is returned by GitHubInstallationRepository.Create
	// when the owner or the App already has this installation, because another
	// request stored it first.
	ErrGitHubInstallationTaken = errors.New("GitHub installation is already connected")

	// ErrGitHubAppConfigNotFound is returned by GitHubAppConfigRepository reads,
	// updates and deletes when no config matches the identifiers -- including
	// when the row exists but belongs to another team, which is deliberately
	// indistinguishable from "absent" so a foreign id cannot be probed.
	ErrGitHubAppConfigNotFound = errors.New("GitHub App configuration not found")

	// ErrGitHubAppAlreadyRegistered is returned by GitHubAppConfigRepository
	// Create/Update when the App id is already registered by another team
	// (unique_github_app_id). A GitHub App has exactly one hook_url, so sharing
	// one App across teams would leave the second team's webhook token dead;
	// callers surface this as a 409 rather than storing a broken integration.
	ErrGitHubAppAlreadyRegistered = errors.New("GitHub App is already registered by another team or organization")

	// ErrGitHubAppConfigVersionConflict is returned by
	// GitHubAppConfigRepository.Update when the supplied version no longer
	// matches the stored row (optimistic locking). Nothing is mutated; the
	// caller should re-read and retry.
	ErrGitHubAppConfigVersionConflict = errors.New("GitHub App configuration was modified concurrently")

	// ErrUserPreferencesVersionConflict is returned by
	// UserPreferencesRepository.ReplaceAdminSavedFilters when the supplied
	// version no longer matches the stored row (optimistic locking). Nothing is
	// mutated; the caller should re-read and retry.
	ErrUserPreferencesVersionConflict = errors.New("user preferences were modified concurrently")

	// ErrGitHubAppWebhookTokenTaken is returned by GitHubAppConfigRepository
	// Create/Update when the minted webhook token collides with an existing one
	// (idx_github_app_configs_webhook_token). With 32 bytes of crypto/rand this
	// is astronomically unlikely; it exists so the caller can re-mint and retry
	// instead of having to recognise a raw pq error by its message text.
	ErrGitHubAppWebhookTokenTaken = errors.New("GitHub App webhook token already in use")

	// ErrGitHubAppConfigOwnerTaken is returned by GitHubAppConfigRepository.Create
	// when the team or organization already has an App registered. One App per
	// owner is the design, so the caller should update the existing
	// config instead of creating a second one.
	ErrGitHubAppConfigOwnerTaken = errors.New("the owner already has a GitHub App configured")

	// ErrProjectNotFoundForRepo is returned when no project exists for a given repository
	ErrProjectNotFoundForRepo = errors.New("project not found for repository")

	// ErrUserNotFound is returned by UserRepository.GetByID (and similar lookups) when no
	// row exists for the given identifier. Callers can distinguish a genuine missing user
	// from a transient DB error by checking errors.Is(err, repositories.ErrUserNotFound).
	ErrUserNotFound = errors.New("user not found")
	// ErrUserEmailTaken is returned by UserRepository.Create when the email is
	// already registered. It maps the users_email_key unique violation into a
	// domain error, so callers can answer 409 without importing lib/pq or
	// re-checking with a second query that a concurrent insert could invalidate.
	ErrUserEmailTaken = errors.New("user email already registered")
	// ErrUserIdentityTaken is returned by UserIdentityRepository.Upsert when the
	// (provider, subject) pair already belongs to a different user.
	ErrUserIdentityTaken = errors.New("sign-in identity belongs to another user")
	// ErrUserIdentityNotFound is returned by
	// SignInMethodRepository.RemoveIdentity when the user has no such identity.
	ErrUserIdentityNotFound = errors.New("sign-in identity not found")
	// ErrLastSignInMethod is returned by SignInMethodRepository when the
	// removal would leave the account with no usable sign-in method.
	ErrLastSignInMethod = errors.New("the account's last usable sign-in method cannot be removed")

	// ErrProjectSlugExists is returned by ProjectRepository.Create when a project
	// with the same slug already exists in the team (Postgres unique violation 23505).
	// Callers can detect collisions with errors.Is(err, ErrProjectSlugExists).
	ErrProjectSlugExists = errors.New("project slug already exists")

	// ErrProjectGitURLExists is returned by ProjectRepository.Create/Update when a project
	// with the same git_url already exists in the team (Postgres unique violation 23505 on
	// idx_projects_team_id_git_url_unique). Callers detect it with errors.Is(err, ErrProjectGitURLExists).
	ErrProjectGitURLExists = errors.New("project git_url already exists")

	// ErrFeedItemNotFound is returned by FeedItemRepository.Delete when the feed
	// item does not exist in the specified team. Callers detect it with errors.Is.
	ErrFeedItemNotFound = errors.New("feed item not found")

	// ErrOrganizationInvitationNotFound is returned when the organization has no
	// invitation with the id.
	ErrOrganizationInvitationNotFound = errors.New("organization invitation not found")
	// ErrOrganizationInvitationNotPending is returned when the invitation was
	// already accepted, rejected or revoked.
	ErrOrganizationInvitationNotPending = errors.New("organization invitation is not pending")
	// ErrTeamMemberExists is returned by TeamMemberRepository.CreateAll
	// when a user is already a member of the team.
	// Nothing is written.
	ErrTeamMemberExists = errors.New("user is already a member of the team")

	// ErrActivityNotFound is returned by ActivityRepository lookups/deletes when no
	// activity row matches the given identifier.
	ErrActivityNotFound = errors.New("activity not found")

	// ErrAgentNotFound is returned by AgentRepository lookups/updates/deletes when no
	// agent row matches the given identifier for the user/team.
	ErrAgentNotFound = errors.New("agent not found")

	// ErrAgentNameConflict is returned by AgentRepository.Create/Update when the agent
	// name would collide with an existing agent for the same user. Callers detect it
	// with errors.Is; the message keeps the legacy "already exists for this user"
	// substring so any remaining strings.Contains check still matches through wrapping.
	ErrAgentNameConflict = errors.New("agent with name already exists for this user")

	// ErrAgentExecutionNotFound is returned by AgentExecutionRepository lookups/updates
	// when no execution row matches the given identifier for the user.
	ErrAgentExecutionNotFound = errors.New("agent execution not found")

	// ErrAgentExecutionEventNotFound is returned by AgentExecutionEventRepository.GetByID
	// when no event row matches the given identifier.
	ErrAgentExecutionEventNotFound = errors.New("event not found")

	// ErrConversationNotFound is returned by
	// AgentExecutionRepository.GetFirstExecutionInConversation when the user has no
	// execution of the agent in the given conversation.
	ErrConversationNotFound = errors.New("conversation not found")

	// ErrAPIKeyNotFound is returned by APIKeyRepository lookups/deletes when no API key
	// row matches the given hash/identifier.
	ErrAPIKeyNotFound = errors.New("API key not found")

	// ErrArtifactNotFound is returned by ArtifactRepository lookups/deletes when no
	// artifact row matches the given identifier for the user/team.
	ErrArtifactNotFound = errors.New("artifact not found")

	// ErrAttachmentNotFound is returned by AttachmentRepository lookups/deletes
	// when no attachment row matches the given identifier for the owner.
	ErrAttachmentNotFound = errors.New("attachment not found")

	// ErrAttachmentRelativePathConflict is returned by AttachmentRepository.Create
	// when the (owner_type, owner_id, relative_path) partial-unique index is
	// violated — the owner already has an attachment at that relative path (#338).
	ErrAttachmentRelativePathConflict = errors.New("attachment relative_path already exists for this owner")

	// ErrCommentNotFound is returned by CommentRepository lookups/updates/deletes
	// when no comment row matches the given identifier for the team.
	ErrCommentNotFound = errors.New("comment not found")

	// ErrRelationNotFound is returned by RelationRepository lookups/confirms/deletes
	// when no relation row matches the given identifier for the team.
	ErrRelationNotFound = errors.New("relation not found")

	// ErrFreshnessRuleNotFound is returned by FreshnessRuleRepository.Update
	// when no freshness rule row matches the given identifier for the team.
	ErrFreshnessRuleNotFound = errors.New("freshness rule not found")

	// ErrFreshnessRuleTargetProjectNotFound is returned when an organization
	// freshness rule names a project_id that does not belong to its target team (#1999).
	ErrFreshnessRuleTargetProjectNotFound = errors.New("freshness rule target project not found")

	// ErrUnsupportedLastAccessedResource is returned by
	// ResourceLastAccessedRepository.UpdateLastAccessed when the resource type
	// or the access source has no denormalized last-accessed column — accesses
	// to projects and agents are recorded but are not freshness-eligible. It is
	// an expected no-op rather than a failure, so callers should recognize it
	// and not treat it as an error worth alerting on.
	ErrUnsupportedLastAccessedResource = errors.New("resource type or source has no last-accessed column")

	// ErrUnsupportedFreshnessResource is returned by
	// FreshnessCandidateRepository.ListStaleCandidates when the query names a
	// resource type or medium it cannot evaluate. Unlike
	// ErrUnsupportedLastAccessedResource this is NOT an expected no-op: rule
	// input is validated in the service layer, so reaching it means a rule was
	// stored with a value the evaluator cannot honour, and silently skipping it
	// would under-report staleness with no signal.
	ErrUnsupportedFreshnessResource = errors.New("resource type or medium is not freshness-evaluable")

	// ErrBlueprintNotFound is returned by BlueprintRepository lookups/deletes when no
	// blueprint row matches the given identifier for the user/team.
	ErrBlueprintNotFound = errors.New("blueprint not found")

	// ErrBlueprintSlugTaken matches a BlueprintRepository write refused because
	// another blueprint of the team or the project has the slug.
	ErrBlueprintSlugTaken = errors.New("blueprint slug is taken")

	// ErrTypeNotFound is returned by TypeRepository lookups/deletes when no type
	// row matches the given identifier, or when a delete targets a row the caller
	// does not own (a system default or another team's type).
	ErrTypeNotFound = errors.New("type not found")

	// ErrTypeAlreadyExists is returned by TypeRepository.Create when a type with
	// the same (team_id, resource_type, slug) — or a colliding global default
	// slug — already exists.
	ErrTypeAlreadyExists = errors.New("type already exists")

	// ErrTeamStatusNotFound is returned by TeamStatusRepository lookups, renames
	// and deletes when no row matches the id within the given team -- which is
	// also the answer for another team's status.
	ErrTeamStatusNotFound = errors.New("team status not found")

	// ErrTeamStatusLimitReached is returned when an organization or team already
	// has the maximum number of custom statuses for a resource type (#2000).
	ErrTeamStatusLimitReached = errors.New("custom status limit reached for this resource type")

	// ErrDefinitionPromotionNameRequired is returned when multiple shared teams
	// define the same legacy slug with different display names and the caller
	// did not specify which display name to use (#2000).
	ErrDefinitionPromotionNameRequired = errors.New(
		"multiple teams use this slug with different names; specify a display name",
	)

	// ErrTeamStatusExists is returned by TeamStatusRepository.Create when the
	// team already has a status with the same (resource_type, slug).
	ErrTeamStatusExists = errors.New("team status already exists")

	// ErrTeamStatusInOrganization is returned by TeamStatusRepository.Create
	// when the team's organization defines the slug, which the team therefore
	// already has. It wraps ErrTeamStatusExists.
	ErrTeamStatusInOrganization = fmt.Errorf("defined by the organization: %w", ErrTeamStatusExists)

	// ErrTypeInOrganization is returned by TypeRepository.Create when the team's
	// organization defines the slug. It wraps ErrTypeAlreadyExists.
	ErrTypeInOrganization = fmt.Errorf("defined by the organization: %w", ErrTypeAlreadyExists)

	// ErrResourceAlreadyLocked is returned by SetLock on the prompt, blueprint
	// and artifact repositories when the resource already carries a lock. The
	// existing lock is left exactly as it was.
	ErrResourceAlreadyLocked = errors.New("resource is already locked")

	// ErrResourceNotLocked is returned by ClearLock on the prompt, blueprint and
	// artifact repositories when the resource carries no lock.
	ErrResourceNotLocked = errors.New("resource is not locked")

	// ErrProjectHasLockedResources is the reason of a LockedResourcesError
	// raised for a project that holds a locked prompt, blueprint or artifact:
	// deleting it would cascade the lock away, and migrating it rewrites
	// project_id (issue #1290).
	ErrProjectHasLockedResources = errors.New("project contains locked resources")

	// ErrTypeUsedByLockedResource is the reason of a LockedResourcesError
	// raised by TypeRepository.DeleteCustom when a locked artifact carries the
	// type: the delete would rewrite its frozen type field.
	ErrTypeUsedByLockedResource = errors.New("type is used by a locked resource")

	// ErrTeamStatusUsedByLockedResource is the reason of a LockedResourcesError
	// raised by TeamStatusRepository when a locked prompt, blueprint or
	// artifact carries the status: reassigning it would rewrite a frozen field.
	ErrTeamStatusUsedByLockedResource = errors.New("status is used by a locked resource")

	// ErrInvalidResourceLockEvent is returned by
	// ResourceLockEventRepository.Append for an event whose resource type is not
	// lockable or whose action is unknown.
	ErrInvalidResourceLockEvent = errors.New("invalid resource lock event")

	// ErrEmbeddingProviderNotFound is returned by EmbeddingProviderRepository
	// lookups and deletes when no provider row matches the given identifier.
	ErrEmbeddingProviderNotFound = errors.New("embedding provider not found")

	// ErrNoActiveEmbeddingProvider is returned by
	// EmbeddingProviderRepository.GetActiveProvider when no embedding provider is
	// configured at all. Callers treat it as "embedding disabled" rather than a
	// failure: entity writes still succeed and no embedding is generated.
	ErrNoActiveEmbeddingProvider = errors.New("no active embedding provider configured")

	// ErrModelProviderNotFound is returned by ModelProviderRepository
	// lookups/updates/deletes when no provider row matches the given identifier.
	ErrModelProviderNotFound = errors.New("model provider not found")

	// ErrModelProviderConflict is returned by ModelProviderRepository.Update
	// when the row is gone or was changed since the caller read it.
	ErrModelProviderConflict = errors.New("model provider not found or version mismatch")

	// ErrDefaultModelProviderNotFound is returned by
	// ModelProviderRepository.GetDefault and GetDefaultForOrganization when the
	// team or the organization has no default provider.
	ErrDefaultModelProviderNotFound = errors.New("no default model provider found")

	// ErrTeamEmailProviderNotFound is returned by TeamEmailProviderRepository
	// reads and deletes when the team has no email provider row. For reads this
	// is the ordinary case, not a fault: the team inherits its organization's
	// provider, or else the instance's.
	ErrTeamEmailProviderNotFound = errors.New("team email provider not found")

	// ErrOrganizationEmailProviderNotFound is returned by
	// OrganizationEmailProviderRepository when the organization has no provider
	// of its own and uses the instance's.
	ErrOrganizationEmailProviderNotFound = errors.New("organization email provider not found")

	// ErrInstanceEmailProviderNotFound is returned by
	// InstanceEmailProviderRepository.Get and Delete when no instance provider
	// row exists. For Get this is an ordinary state: the instance has no stored
	// email configuration (epic #1185).
	ErrInstanceEmailProviderNotFound = errors.New("instance email provider not found")

	// ErrInstanceSearchSettingsNotFound is returned by
	// InstanceSearchSettingsRepository.Get when no row exists. This is an
	// ordinary state, not a fault: the built-in defaults are in effect (#1197).
	ErrInstanceSearchSettingsNotFound = errors.New("instance search settings not found")

	// ErrInstanceAISummarySettingsNotFound is returned by
	// InstanceAISummarySettingsRepository.Get when no row exists. This is an
	// ordinary state, not a fault: the built-in defaults are in effect (#1197).
	ErrInstanceAISummarySettingsNotFound = errors.New("instance AI summary settings not found")

	// ErrInstanceSiteInfoNotFound is returned by InstanceSiteInfoRepository.Get
	// when no row exists. This is an ordinary state, not a fault: nothing is
	// configured (#1353).
	ErrInstanceSiteInfoNotFound = errors.New("instance site info not found")

	// ErrInstanceAuditSettingsNotFound is returned by
	// InstanceAuditSettingsRepository.Get when no row exists. This is an
	// ordinary state, not a fault: the built-in defaults are in effect (#1512).
	ErrInstanceAuditSettingsNotFound = errors.New("instance audit settings not found")

	// ErrInstanceSettingsVersionConflict is returned by an instance settings
	// repository's UpsertAudited when the caller's expected version does not
	// match the stored state: a positive version that is not the stored row's
	// (or with no row stored), or InstanceSettingsNoStoredVersion while a row
	// is stored. Nothing is written.
	ErrInstanceSettingsVersionConflict = errors.New("instance settings version conflict")

	// ErrInstanceSettingsAuditUnredacted is returned by
	// InstanceSettingsAuditRepository.Append when a before/after snapshot
	// carries a credential key ("secret" or "secret_encrypted") whose value is
	// anything but the "changed"/"unchanged" marker. Nothing is written: the
	// log must never hold a plaintext secret (#1187).
	ErrInstanceSettingsAuditUnredacted = errors.New("instance settings audit snapshot is not redacted")

	// ErrInstanceAuthProviderNotFound is returned by
	// InstanceAuthProviderRepository.Get, GetBySlug, Update and Delete when no
	// provider matches.
	ErrInstanceAuthProviderNotFound = errors.New("instance auth provider not found")

	// ErrInstanceAuthProviderConflict is returned by
	// InstanceAuthProviderRepository.Create when the slug is taken, or when a
	// google or github provider is already stored (at most one of each).
	ErrInstanceAuthProviderConflict = errors.New("instance auth provider conflicts with a stored provider")

	// ErrInstanceAuthProviderInvalid is returned by
	// InstanceAuthProviderRepository writes when the database rejects the row
	// on a CHECK (unknown type, malformed slug, issuer URL on a non-OIDC
	// provider or missing on an OIDC one). The validator runs first; this is
	// the storage backstop.
	ErrInstanceAuthProviderInvalid = errors.New("instance auth provider is invalid")

	// ErrInstanceAuthAllowlistNotFound is returned by
	// InstanceAuthAllowlistRepository.Get when no allowlist is stored. This is
	// an expected state (open access), not a failure.
	ErrInstanceAuthAllowlistNotFound = errors.New("instance auth allowlist not found")

	// ErrInstanceAuthPolicyNotFound is returned by
	// InstanceAuthPolicyRepository.Get when no policy is stored. This is an
	// expected state (the default policy applies), not a failure.
	ErrInstanceAuthPolicyNotFound = errors.New("instance auth policy not found")

	// ErrUserCredentialNotFound is returned by UserCredentialRepository when
	// the user has no password credential. This is an expected state (the user
	// signs in through a provider), not a failure.
	ErrUserCredentialNotFound = errors.New("user credential not found")

	// ErrUserCredentialUnavailable is returned by
	// UserCredentialRepository.BeginAttempt when the credential exists but may
	// not be used to sign in right now: it is disabled, or locked after failed
	// attempts. The attempt was not counted.
	ErrUserCredentialUnavailable = errors.New("user credential is locked or disabled")

	// ErrUserCredentialLocked and ErrUserCredentialDisabled are the two forms
	// of ErrUserCredentialUnavailable BeginAttempt returns: errors.Is matches
	// either against ErrUserCredentialUnavailable, and against itself for a
	// caller that records which it was.
	ErrUserCredentialLocked   = fmt.Errorf("%w: locked", ErrUserCredentialUnavailable)
	ErrUserCredentialDisabled = fmt.Errorf("%w: disabled", ErrUserCredentialUnavailable)

	// ErrAccountTokenNotFound is returned by AccountTokenRepository when no
	// link with the given token hash can be completed: it does not exist, has
	// expired or was already consumed. The three are deliberately one answer.
	ErrAccountTokenNotFound = errors.New("account token not found")
	// ErrAccountTokenTooRecent is returned by AccountTokenRepository.Replace
	// when the live link it was asked to replace is younger than the caller
	// allows. Nothing was changed.
	ErrAccountTokenTooRecent = errors.New("the account's live link was issued too recently")

	// ErrAccountNoLongerClaimable is returned by
	// AccountTokenRepository.ClearForClaim when, under the user's lock, the
	// account turns out to be verified or to have a sign-in identity after
	// all: something (an emailed link's completion, another sign-in) changed
	// it since the caller read it. Nothing was deleted (#1466).
	ErrAccountNoLongerClaimable = errors.New("the account is no longer claimable")

	// ErrInstanceAuthSetupNotFound is returned by InstanceAuthSetupRepository.Get
	// when no setup token was ever issued.
	ErrInstanceAuthSetupNotFound = errors.New("instance auth setup not found")

	// ErrInstanceAdminNotFound is returned by InstanceAdminRepository.Revoke
	// when the user holds no DB grant.
	ErrInstanceAdminNotFound = errors.New("instance admin grant not found")

	// ErrFeedNotFound is returned by FeedRepository lookups/updates/deletes when no
	// feed row matches the given identifier for the team.
	ErrFeedNotFound = errors.New("feed not found")

	// ErrFeedItemReplyNotFound is returned by FeedItemReplyRepository lookups when no
	// reply row matches the given identifier for the team.
	ErrFeedItemReplyNotFound = errors.New("feed item reply not found")

	// ErrHookSessionNotFound is returned by the Claude Code / Cursor IDE hook session
	// repositories when no session row matches the given identifier for the user. The
	// text deliberately does not reveal whether the session exists for another user.
	ErrHookSessionNotFound = errors.New("session not found or access denied")

	// ErrMemoryNotFound is returned by MemoryRepository lookups/updates/deletes when no
	// memory row matches the given identifier for the user/team.
	ErrMemoryNotFound = errors.New("memory not found")

	// ErrPromptNotFound is returned by PromptRepository (and the prompt gallery
	// repository) lookups/deletes when no prompt row matches the given identifier.
	ErrPromptNotFound = errors.New("prompt not found")

	// ErrPromptShareNotFound is returned by PromptShareRepository lookups/deletes when
	// no share row matches the given token/prompt.
	ErrPromptShareNotFound = errors.New("share not found")

	// ErrTeamNotFound is returned by TeamRepository lookups/updates/deletes when no
	// team row matches the given identifier. Distinct from services.ErrTeamNotFound,
	// which is the service-layer authorization-aware variant.
	ErrTeamNotFound = errors.New("team not found")
	// ErrTeamSlugTaken is returned by TeamRepository.Create and Update when
	// another team that is not personal has the slug in the same organization.
	ErrTeamSlugTaken = errors.New("team slug is already taken in the organization")

	// Refusals of AdminOrganizationRepository.MoveTeam (#1784, #1705).
	ErrTeamMoveDestinationNotFound   = errors.New("the destination organization does not exist")
	ErrTeamMoveOrganizationSuspended = errors.New("a team cannot be moved from or to a suspended organization")
	ErrTeamMovePrivateWorkspace      = errors.New("a private workspace cannot be moved")
	ErrTeamMoveHasActiveShares       = errors.New("a team with active shares cannot be moved")

	// Refusals of TeamShareRepository.Replace (#1705).
	ErrTeamSharePersonalSource          = errors.New("a personal workspace cannot be shared")
	ErrTeamSharePersonalTarget          = errors.New("a personal workspace cannot be a sharing target")
	ErrTeamShareSelfTarget              = errors.New("a team cannot be shared with itself")
	ErrTeamShareTargetsRequired         = errors.New("at least one target team is required when mode is selected")
	ErrTeamShareTargetNotFound          = errors.New("a target team was not found in this organization")
	ErrTeamShareLegacyEmbeddingProvider = errors.New("a participating team still uses a legacy team embedding provider")

	// ErrPersonalTeamExists is returned by TeamRepository.Create when the owner
	// already has a private workspace in the organization.
	ErrPersonalTeamExists = errors.New("the user already has a private workspace in the organization")

	// ErrTeamMemberNotFound is returned by TeamMemberRepository lookups/updates/deletes
	// when the user is not a member of the given team.
	ErrTeamMemberNotFound = errors.New("team member not found")

	// ErrOrganizationNotFound is returned by OrganizationRepository lookups when
	// no organization matches.
	ErrOrganizationNotFound = errors.New("organization not found")
	// ErrTeamOverrideReenableNotAllowed is wrapped by TeamOverrideReenableError
	// when ReplaceTeamOverridePolicy tries to turn a switched-off setting group
	// back on (#1994).
	ErrTeamOverrideReenableNotAllowed = errors.New("cannot turn a switched-off team override group back on")

	// ErrOrganizationSlugTaken is returned by AdminOrganizationRepository.Create
	// and Update when another organization of the instance has the slug.
	ErrOrganizationSlugTaken = errors.New("organization slug is already taken")

	// ErrOrganizationMemberNotFound is returned when the user has no active
	// membership in the organization. TeamMemberRepository.Create returns it for
	// a user who is not a member of the team's organization.
	ErrOrganizationMemberNotFound = errors.New("organization member not found")

	// ErrOrganizationMemberActive is returned when a removed member was expected
	// but the user is an active member (#1747).
	ErrOrganizationMemberActive = errors.New("organization member is active")

	// ErrOrganizationMemberPurgeDue is returned when a removed member's
	// retention has ended: their private workspace is deleted or about to be.
	ErrOrganizationMemberPurgeDue = errors.New("organization member was removed too long ago")

	// ErrOrganizationMemberAccountDeleted is returned when restoring a removed
	// member whose account has been deleted (#1979).
	ErrOrganizationMemberAccountDeleted = errors.New("organization member's account has been deleted")

	// ErrOrganizationWorkspaceTransferred is returned when a removed member has
	// no private workspace left to transfer.
	ErrOrganizationWorkspaceTransferred = errors.New("private workspace was already transferred")

	// ErrUserAlreadyDeleted is returned by AdminRepository.DeleteUserIfUnblocked
	// for an account that was deleted or retired before. Nothing was changed.
	ErrUserAlreadyDeleted = errors.New("user is already deleted")

	// ErrOnlyOrganizationOwner is returned by AdminRepository.DeleteUserIfUnblocked
	// when an organization would be left without an owner.
	ErrOnlyOrganizationOwner = errors.New("user is the only owner of an organization")

	// ErrNoOrganizationTeamOwner is returned by
	// AdminRepository.DeleteUserIfUnblocked when the user owns a shared team in
	// an organization that has no other owner or admin with an active account
	// to take it. Nothing was changed.
	ErrNoOrganizationTeamOwner = errors.New("no other owner or admin of the organization can take the user's teams")

	// ErrWebhookEventNotFound is returned by WebhookEventRepository.GetByID when no
	// webhook event row matches the given identifier.
	ErrWebhookEventNotFound = errors.New("webhook event not found")

	// ErrContentVersionNotFound is returned by ContentVersionRepository.GetByVersionNumber
	// when no version row matches the given (resource_type, resource_id, version_number).
	ErrContentVersionNotFound = errors.New("content version not found")

	// ErrOAuthClientNotFound is returned by OAuthClientRepository.GetByID when no
	// OAuth client row matches the given client_id.
	ErrOAuthClientNotFound = errors.New("oauth client not found")

	// ErrOAuthRequestNotFound is returned by OAuthRequestRepository.Get when no
	// row matches the given token/code signature.
	ErrOAuthRequestNotFound = errors.New("oauth request not found")

	// ErrOAuthSigningKeyNotFound is returned by OAuthSigningKeyRepository lookups
	// when no signing key matches (e.g. there is no active key yet).
	ErrOAuthSigningKeyNotFound = errors.New("oauth signing key not found")

	// ErrOAuthLoginSessionNotFound is returned by OAuthLoginSessionRepository.Get
	// when no (or an expired) login session matches the given id.
	ErrOAuthLoginSessionNotFound = errors.New("oauth login session not found")

	// ErrUserSessionNotFound is returned by UserSessionRepository when no
	// unexpired session row matches the given id hash.
	ErrUserSessionNotFound = errors.New("user session not found")
)

// OAuthClientRepository persists dynamically-registered OAuth 2.1 clients
// (RFC 7591) for the embedded Authorization Server (issue #31).
type OAuthClientRepository interface {
	Create(ctx context.Context, client *models.OAuthClient) error
	// GetByID returns the client or ErrOAuthClientNotFound.
	GetByID(ctx context.Context, clientID string) (*models.OAuthClient, error)
}

// OAuthRequestRepository persists fosite request sessions (authorization codes,
// access tokens, refresh tokens, or PKCE sessions). One implementation is bound
// to each backing table. Get returns the row even when inactive so the caller
// can distinguish invalidated/rotated tokens from missing ones; a missing row
// yields ErrOAuthRequestNotFound.
type OAuthRequestRepository interface {
	Create(ctx context.Context, req *models.OAuthRequest) error
	Get(ctx context.Context, signature string) (*models.OAuthRequest, error)
	Delete(ctx context.Context, signature string) error
	// Deactivate marks a single row inactive (authorization-code invalidation and
	// refresh-token rotation). Missing rows are a no-op.
	Deactivate(ctx context.Context, signature string) error
	// DeactivateByRequestID marks every row sharing a request id inactive
	// (refresh-token family revocation). Missing rows are a no-op.
	DeactivateByRequestID(ctx context.Context, requestID string) error
	// DeleteByRequestID removes every row sharing a request id (access-token
	// revocation). Missing rows are a no-op.
	DeleteByRequestID(ctx context.Context, requestID string) error
	// DeleteExpired purges rows whose expires_at is in the past (rows with a NULL
	// expires_at are left untouched); returns the number of rows removed.
	DeleteExpired(ctx context.Context) (int64, error)
}

// OAuthSigningKeyRepository persists the DB-backed JWT signing keys served via
// the JWKS endpoint, with at most one active key at a time.
type OAuthSigningKeyRepository interface {
	Create(ctx context.Context, key *models.OAuthSigningKey) error
	// GetActive returns the single active key or ErrOAuthSigningKeyNotFound.
	GetActive(ctx context.Context) (*models.OAuthSigningKey, error)
	// ListAll returns every key (active and retired) for building the JWKS.
	ListAll(ctx context.Context) ([]*models.OAuthSigningKey, error)
	// Activate atomically clears the active flag on all keys and sets it on kid,
	// stamping the previously-active key's rotated_at.
	Activate(ctx context.Context, kid string) error
	// DeleteRetiredBefore removes retired (inactive) keys whose rotated_at is at or
	// before cutoff. The active key is never removed. Callers pass a cutoff no
	// later than now minus the refresh-token TTL so no live token can still
	// reference a pruned key. Returns the number of keys removed.
	DeleteRetiredBefore(ctx context.Context, cutoff time.Time) (int64, error)
	// TryAdvisoryLock attempts a non-blocking, session-scoped Postgres advisory
	// lock that serializes signing-key rotation across instances. When acquired is
	// true the caller holds the lock and MUST call release exactly once to free it;
	// when false another instance holds it and release is a no-op.
	TryAdvisoryLock(ctx context.Context) (acquired bool, release func() error, err error)
}

// OAuthLoginSessionRepository persists the short-lived federated-login stash.
type OAuthLoginSessionRepository interface {
	Create(ctx context.Context, session *models.OAuthLoginSession) error
	// Get returns a non-expired session or ErrOAuthLoginSessionNotFound.
	Get(ctx context.Context, id string) (*models.OAuthLoginSession, error)
	// AttachUser records the resolved user id after the IdP callback succeeds.
	AttachUser(ctx context.Context, id, userID string) error
	Delete(ctx context.Context, id string) error
	// DeleteExpired purges sessions past their expiry; returns rows removed.
	DeleteExpired(ctx context.Context) (int64, error)
}

// UserSessionRepository persists the server-side rows of cookie sessions
// (#1646). Every method keys on the SHA-256 of the session id; the id itself is
// never stored.
type UserSessionRepository interface {
	Create(ctx context.Context, session *models.UserSession) error
	// GetByIDHash returns the unexpired session or ErrUserSessionNotFound.
	GetByIDHash(ctx context.Context, idHash []byte) (*models.UserSession, error)
	// UpdateTokens stores rotated tokens, their expiry and the session's new
	// expiry, and stamps last_refreshed_at. ErrUserSessionNotFound when no
	// unexpired row matches.
	UpdateTokens(ctx context.Context, session *models.UserSession) error
	// UpdateExpiry moves AccessExpiresAt and ExpiresAt (a sliding session's
	// extension). ErrUserSessionNotFound when no unexpired row matches.
	UpdateExpiry(ctx context.Context, idHash []byte, accessExpiresAt, expiresAt time.Time) error
	// Delete removes the row; deleting a row that does not exist is not an error.
	Delete(ctx context.Context, idHash []byte) error
	// DeleteReturning removes the row, expired or not, and returns its UserID,
	// Provider and RefreshTokenEnc as they were when it was removed, so a
	// sign-out revokes the refresh token the row held last (#1649); nil when
	// there was no row.
	DeleteReturning(ctx context.Context, idHash []byte) (*models.UserSession, error)
	// DeleteExpired purges rows past their expiry; returns rows removed.
	DeleteExpired(ctx context.Context) (int64, error)
	// DeleteOthersForUser removes every row of userID except the one of
	// keepIDHash (nil keeps none), expired rows included, and returns the
	// removed rows' Provider and RefreshTokenEnc so their refresh tokens can
	// be revoked (#1649).
	DeleteOthersForUser(ctx context.Context, userID string, keepIDHash []byte) ([]*models.UserSession, error)
	// RefreshLocked runs decide on the unexpired row of idHash while holding a
	// lock on that row (SELECT ... FOR UPDATE), and applies the decision in the
	// same transaction (#1647). Concurrent calls for one session, from any
	// replica, therefore run decide one at a time, each on the row the previous
	// one left. decide's error is returned after its decision is applied; an
	// error with a zero decision applies nothing. ErrUserSessionNotFound when no
	// unexpired row matches.
	RefreshLocked(ctx context.Context, idHash []byte, decide UserSessionRefreshFunc) error
}

// UserSessionRefresh is what a RefreshLocked callback decided about the locked
// session row. The zero value leaves the row as it is.
type UserSessionRefresh struct {
	// Update, when set, carries the rotated tokens and the new expiries
	// (AccessTokenEnc, RefreshTokenEnc, AccessExpiresAt, ExpiresAt) to store;
	// last_refreshed_at is stamped with them.
	Update *models.UserSession
	// Delete removes the row.
	Delete bool
}

// UserSessionRefreshFunc decides what to do with a locked session row.
type UserSessionRefreshFunc func(row *models.UserSession) (UserSessionRefresh, error)

// UserRepository defines the interface for user data access operations
type UserRepository interface {
	GetByID(ctx context.Context, userID string) (*models.User, error)
	// GetByEmail matches case-insensitively: the argument is normalized with
	// models.NormalizeEmail, the form every stored address is in.
	GetByEmail(ctx context.Context, email string) (*models.User, error)
	// GetByIDPSubject looks up the user who owns the (provider, subject)
	// sign-in identity in user_identities. The users.idp_* columns are not
	// consulted. A legacy Google subject is looked up under
	// models.LegacyGoogleIdentityProvider.
	GetByIDPSubject(ctx context.Context, provider, subject string) (*models.User, error)
	// Create inserts the user and, in the same statement, the sign-in
	// identities the row carries: (IDPProvider, IDPSubject) when both are set
	// and the legacy Google identity when GoogleID is set. The email is stored
	// normalized and user.Email is updated to the stored form.
	//
	// The user joins the default organization while the instance has no other.
	// With several they start in none, and join the one that invites them
	// (#1782).
	Create(ctx context.Context, user *models.User) error
	// CreateInDefaultOrganization is Create for the development login, which has
	// no invitation to follow: the user always joins the default organization.
	CreateInDefaultOrganization(ctx context.Context, user *models.User) error
	// CreateWithCredential is Create plus the account's password credential,
	// in the same statement (#1435). An account created with a password must
	// never be visible without it: a verified provider sign-in that claims an
	// unverified account removes the password it finds, and one that ran
	// between two separate writes would find none and leave the later one in
	// place. passwordHash is an encoded hash from the password hasher.
	CreateWithCredential(ctx context.Context, user *models.User, passwordHash string) error
	// Update stores the email normalized and updates user.Email to that form.
	Update(ctx context.Context, user *models.User) error
	// UpdateName sets the user's display name. Returns ErrUserNotFound when no
	// row matches.
	UpdateName(ctx context.Context, userID, name string) error
	MarkOnboardingCompleted(ctx context.Context, userID string) error
	// BumpSessionEpoch increments the user's session revocation counter and
	// returns the new value (#1428): every cookie session minted under an
	// earlier epoch stops authenticating. Returns ErrUserNotFound when no row
	// matches. API keys and MCP/OAuth tokens are not affected.
	BumpSessionEpoch(ctx context.Context, userID string) (int64, error)
	// GetNamesByIDs returns a map of userID → display name (or email when name is blank)
	// for the given set of IDs. Unknown IDs are silently omitted from the result.
	GetNamesByIDs(ctx context.Context, ids []string) (map[string]string, error)
	// DeleteByID removes a user row and its private workspace. It exists for
	// compensating rollback: account creation deletes the row it just inserted
	// when publishing `user.created` fails, so an unprovisioned account is never
	// left behind. It is NOT the admin-facing delete, which keeps the row; it
	// fails for a user that shared content or a shared team still points to.
	DeleteByID(ctx context.Context, userID string) error
}

// UserIdentityRepository stores the sign-in identities a user holds
// (user_identities). Looking a user up BY identity is
// UserRepository.GetByIDPSubject.
type UserIdentityRepository interface {
	// Upsert records that userID signed in with (provider, subject): it creates
	// the identity if the user does not hold it yet and stamps last_used_at
	// either way. Returns ErrUserIdentityTaken when the pair already belongs to
	// a different user.
	Upsert(ctx context.Context, userID, provider, subject string) error
	// ListByUserID returns the user's identities, oldest first.
	ListByUserID(ctx context.Context, userID string) ([]models.UserIdentity, error)
}

// UsableSignInMethods says which sign-in methods work on the instance right
// now. It is the caller's knowledge (the enabled providers, the policy); the
// repository only applies it to one account's rows.
type UsableSignInMethods struct {
	// Providers are the slugs of the identity providers that can sign in.
	Providers []string
	// PasswordLogin is whether password sign-in is switched on.
	PasswordLogin bool
}

// RemovePasswordOptions relaxes SignInMethodRepository.RemovePassword's
// refusals for an administrator (#1436). The owner's own removal sets neither.
type RemovePasswordOptions struct {
	// AllowLast removes the password even when it is the last way in.
	AllowLast bool
	// AllowDisabled removes a password an administrator disabled.
	AllowDisabled bool
}

// SignInMethodRepository removes an account's sign-in methods (#1437) without
// ever removing the last one that works.
//
// "Another usable method remains" is a check followed by a delete. Run
// separately, two removals sent together would each see the other's method
// still present and both succeed, leaving the account with no way in. Each
// method here therefore takes a per-user advisory lock, checks and deletes in
// ONE transaction on one connection.
type SignInMethodRepository interface {
	// RemovePassword deletes the user's password. It returns
	// ErrUserCredentialNotFound when there is none, ErrLastSignInMethod when
	// the user has no identity from one of usable.Providers (unless
	// opts.AllowLast), and ErrUserCredentialDisabled when an administrator
	// disabled the password (unless opts.AllowDisabled): deleting it would
	// clear the administrator's mark.
	RemovePassword(ctx context.Context, userID string, usable UsableSignInMethods, opts RemovePasswordOptions) error
	// RemoveIdentity deletes the identity with identityID when it belongs to
	// userID, and with it the user's legacy Google identity that has the same
	// subject (left behind, that alias would keep the same Google account able
	// to sign in). It returns the identity's provider slug.
	//
	// ErrUserIdentityNotFound: the user has no such identity (including when it
	// belongs to someone else, or is an internal row: the dev login or a legacy
	// Google alias). ErrLastSignInMethod: nothing usable would remain, where a
	// password counts only while usable.PasswordLogin is on and the credential
	// is not disabled, and another identity only when its provider is in
	// usable.Providers.
	//
	// It also records the removed (provider, subject) for the user, in the
	// same transaction (#1460), so that provider account is not linked to the
	// account by email again until the owner allows it (AllowIdentityAgain).
	RemoveIdentity(ctx context.Context, userID, identityID string, usable UsableSignInMethods) (provider string, err error)
	// ListDisconnected returns the identities the user disconnected and has
	// not allowed again, newest first.
	ListDisconnected(ctx context.Context, userID string) ([]models.DisconnectedIdentity, error)
	// AllowIdentityAgain deletes the record with id when it belongs to userID
	// and returns its provider slug; found is false when there was none.
	AllowIdentityAgain(ctx context.Context, userID, id string) (provider string, found bool, err error)
	// IsDisconnected reports whether the user disconnected this provider
	// account and has not allowed it again.
	IsDisconnected(ctx context.Context, userID, provider, subject string) (bool, error)
}

// APIAccessRepository revokes everything a user's non-browser access rests on
// (#1449). It is one operation on purpose: revoking only part of it leaves a
// way in.
type APIAccessRepository interface {
	// RevokeAll, atomically:
	//   - sets the user's bearer-token cut-off (users.api_tokens_valid_after) to
	//     now, so access tokens already issued stop authenticating;
	//   - deletes the user's API keys;
	//   - deletes the user's stored OAuth rows (access tokens, refresh tokens,
	//     authorization codes, PKCE sessions) and pending OAuth login sessions.
	//
	// It is safe to repeat: each call means "everything up to now". Returns
	// ErrUserNotFound when the user does not exist. Cookie sessions are not
	// affected; that is UserRepository.BumpSessionEpoch.
	RevokeAll(ctx context.Context, userID string) (*models.APIAccessRevocation, error)
}

// OrganizationRepository defines the interface for organization data access.
// Membership lookups see active memberships only (removed_at IS NULL).
type OrganizationRepository interface {
	// GetByID returns ErrOrganizationNotFound when no organization has the ID.
	GetByID(ctx context.Context, organizationID string) (*models.Organization, error)
	// GetDefault returns the instance's default organization.
	GetDefault(ctx context.Context) (*models.Organization, error)
	// ListForUser returns the organizations the user belongs to with the user's
	// role and default team in each, the default organization first. Never nil on success.
	ListForUser(ctx context.Context, userID string) ([]models.UserOrganization, error)
	// GetMember returns ErrOrganizationMemberNotFound when the user is not a
	// member of the organization.
	GetMember(ctx context.Context, organizationID, userID string) (*models.OrganizationMember, error)
	// SetMissingDefaultTeam makes the team the member's default one in the
	// organization when they have none, and changes nothing otherwise.
	SetMissingDefaultTeam(ctx context.Context, organizationID, userID, teamID string) error
	// SetLastOrganization remembers the organization as the one the user was
	// last in. Returns ErrOrganizationMemberNotFound when they are not an active
	// member of it or it is suspended.
	SetLastOrganization(ctx context.Context, organizationID, userID string) error
	// ListMembers returns the organization's members, oldest first. Never nil on
	// success.
	ListMembers(ctx context.Context, organizationID string) ([]models.OrganizationMember, error)
	// Count returns how many organizations the instance has.
	Count(ctx context.Context) (int, error)
	// ReplaceTeamOverridePolicy stores policy, normalized, as the organization's
	// team override policy and returns the policy it replaced (#1753, #1994).
	// Calls for one organization take turns under a row lock, so the returned
	// policy is the one that was overwritten and a concurrent request cannot
	// turn a switched-off group back on. Trying to turn any group from false to
	// true changes nothing and returns *TeamOverrideReenableError (wrapping
	// ErrTeamOverrideReenableNotAllowed). A change of the freshness group also
	// brings the freshness schedules of the organization's teams in line
	// (FreshnessScheduleRepository). Returns ErrOrganizationNotFound.
	ReplaceTeamOverridePolicy(
		ctx context.Context, organizationID string, policy models.TeamOverridePolicy,
	) (models.TeamOverridePolicy, error)
	// GetTeamOverridePolicyForTeam returns the organization the team belongs to
	// and that organization's team override policy. Returns ErrTeamNotFound.
	GetTeamOverridePolicyForTeam(ctx context.Context, teamID string) (*models.OrganizationTeamOverridePolicy, error)
	// AssignOwnersOnce makes each of userIDs an owner of the organization unless
	// it did so before, in one statement, and returns the members it assigned
	// now. Someone who is not a member, or who was assigned once and demoted
	// since, is left alone. Concurrent calls assign each member once.
	AssignOwnersOnce(
		ctx context.Context, organizationID string, userIDs []string,
	) ([]models.OrganizationRoleChange, error)
	// PromoteMemberToAdmin gives a plain member the admin role and leaves an
	// owner or admin unchanged; the result says which happened. Returns
	// ErrOrganizationMemberNotFound when the user is not a member.
	PromoteMemberToAdmin(ctx context.Context, organizationID, userID string) (*models.OrganizationRoleChange, error)
	// GetMemberDetail returns one directory entry, or
	// ErrOrganizationMemberNotFound.
	GetMemberDetail(ctx context.Context, organizationID, userID string) (*models.OrganizationMemberDetail, error)
	// ListMemberDetails returns a page of the member directory, by name, and how
	// many members match the filter. Never nil on success.
	ListMemberDetails(
		ctx context.Context, organizationID string, filter OrganizationMemberFilter,
	) ([]models.OrganizationMemberDetail, int, error)
	// UpdateMemberRoles writes the roles plan decides, in one transaction, and
	// returns those that changed. Calls for one organization take turns, so what
	// plan is told still holds when its decision is written.
	UpdateMemberRoles(
		ctx context.Context, organizationID string, userIDs []string, plan OrganizationRolePlan,
	) ([]models.OrganizationRoleChange, error)
	// RemoveMember removes someone from the organization in one transaction, once
	// check has agreed to it. They lose every team membership, the teams they own
	// pass to removal.TeamOwnerID, their pending invitations are revoked and their
	// links to prompts of shared teams end.
	// Nobody can open their private workspace, whose content is kept. Their API
	// keys for this organization are deleted; when they are in no other
	// organization, all their API access is revoked. Returns
	// ErrOrganizationNotFound or ErrOrganizationMemberNotFound.
	RemoveMember(
		ctx context.Context, removal OrganizationMemberRemoval, check OrganizationRemovalCheck,
	) (*models.RemovedOrganizationMember, error)
	// RestoreMember makes a removed member active again, with the role they had,
	// and gives them their private workspace back, or restore.Workspace when theirs
	// was transferred. Returns ErrOrganizationNotFound, ErrOrganizationMemberNotFound, ErrOrganizationMemberActive or
	// ErrOrganizationMemberPurgeDue, ErrOrganizationMemberAccountDeleted, and whatever check returns.
	RestoreMember(
		ctx context.Context, restore OrganizationMemberRestore, check OrganizationRemovedMemberCheck,
	) (*models.RestoredOrganizationMember, error)
	// TransferMemberWorkspace turns a removed member's private workspace into a
	// team of the organization owned by transfer.OwnerID. Returns the errors of
	// RestoreMember, ErrOrganizationWorkspaceTransferred and
	// ErrTeamSlugTaken.
	TransferMemberWorkspace(
		ctx context.Context, transfer OrganizationWorkspaceTransfer, check OrganizationRemovedMemberCheck,
	) (*models.OrganizationTeam, error)
	// ListWorkspacesDueForPurge returns up to limit private workspaces of
	// removed members whose retention has ended, leaving out the teams in except.
	ListWorkspacesDueForPurge(ctx context.Context, except []string, limit int) ([]models.PurgeDueWorkspace, error)
	// PurgeWorkspace deletes a workspace ListWorkspacesDueForPurge returned,
	// with everything in it, after deleteObjects has deleted the stored objects
	// of its attachments. It checks again, under the membership's lock, that the
	// workspace is still due, and returns false without deleting anything when
	// it is not: the person may have been invited back.
	PurgeWorkspace(
		ctx context.Context, workspace models.PurgeDueWorkspace, deleteObjects func(keys []string) error,
	) (purged bool, err error)
	// TryWorkspacePurgeLock takes the workspace purge's advisory lock without
	// waiting. When acquired is false another replica holds it.
	TryWorkspacePurgeLock(ctx context.Context) (acquired bool, release func() error, err error)
}

// AdminOrganizationRepository is what instance admins do with organizations as a
// whole (#1779).
type AdminOrganizationRepository interface {
	// Create stores org and the invitation of its first owner in one transaction
	// and fills in what the database generated. Returns ErrOrganizationSlugTaken.
	Create(ctx context.Context, org *models.Organization, owner *models.OrganizationInvitation) error
	// List returns a page of the organizations, the default one first and then by
	// name, and how many there are. Never nil on success.
	List(ctx context.Context, limit, offset int) ([]models.AdminOrganization, int, error)
	// Get returns ErrOrganizationNotFound when no organization has the ID.
	Get(ctx context.Context, organizationID string) (*models.AdminOrganization, error)
	// Update changes the name, the slug or both; a nil one keeps its value. It
	// returns the name and slug it replaced. Returns ErrOrganizationNotFound or
	// ErrOrganizationSlugTaken.
	Update(ctx context.Context, organizationID string, name, slug *string) (models.OrganizationIdentity, error)
	// SetDefault makes the organization the default in one transaction, which
	// it serializes with every other SetDefault. It locks the organization and
	// the current default, passes the organization's state to check and, when
	// check returns nil and the organization is not the default already, moves
	// the flag. An error of check is returned as is and nothing is stored.
	// Returns the ID of the default before, which is organizationID when nothing
	// changed. Returns ErrOrganizationNotFound.
	SetDefault(
		ctx context.Context, organizationID string, check func(models.OrganizationDefaultCandidate) error,
	) (previousDefaultID string, err error)
	// ChangeLifecycle locks the organization, passes its state to change and
	// stores the status and purge date of the state change returns. An error of
	// change is returned as is and nothing is stored. Returns the state before.
	ChangeLifecycle(
		ctx context.Context, organizationID string,
		change func(models.OrganizationLifecycle) (models.OrganizationLifecycle, error),
	) (*models.OrganizationLifecycle, error)
	// CreateOwnerInvitation stores the invitation of an owner and revokes the
	// pending invitations of the same address, expired ones included, which it
	// returns. Returns ErrOrganizationNotFound.
	CreateOwnerInvitation(
		ctx context.Context, organizationID string, owner *models.OrganizationInvitation,
	) (replaced []*models.OrganizationInvitation, err error)
	// MoveTeam moves a shared team with everything in it to another organization,
	// in one transaction. chooseOwner gets the members, those who joined first
	// first, and returns the owner; its error is returned as is and nothing is
	// moved. A dry run does the same and rolls it back. Returns
	// ErrOrganizationNotFound, ErrTeamNotFound, ErrTeamSlugTaken or an
	// ErrTeamMove error.
	MoveTeam(
		ctx context.Context, req models.TeamMoveRequest,
		chooseOwner func(members []models.TeamMoveMember) (ownerID string, err error),
	) (*models.TeamMove, error)
}

// TeamShareRepository manages intra-organization read-only team shares (#1705).
type TeamShareRepository interface {
	// GetForTeam returns the sharing configuration of a non-personal team in
	// organizationID. Returns ErrTeamNotFound when the team does not exist in
	// organizationID or is a personal workspace.
	GetForTeam(ctx context.Context, organizationID, teamID string) (*models.TeamSharing, error)

	// HasReadAccess reports whether userID has share-reader access to
	// sourceTeamID inside organizationID (#1706): sourceTeamID is non-personal,
	// organizationID is not suspended, userID is an active member of
	// organizationID, and a team_shares row matches either a team userID
	// belongs to or all teams (target_team_id IS NULL) while userID holds at
	// least one team_members row in organizationID.
	HasReadAccess(ctx context.Context, organizationID, sourceTeamID, userID string) (bool, error)

	// ListSharedWithUser returns a page of non-personal teams shared with userID
	// that userID is not already a member of, within active organizations,
	// newest first, along with the total count (#1708). A non-empty
	// organizationID scopes the result to that organization. When limit <= 0,
	// only the total count is returned.
	ListSharedWithUser(
		ctx context.Context, userID, organizationID string, limit, offset int,
	) ([]models.Team, int, error)

	// Replace replaces a team's sharing configuration inside one transaction.
	// Validates organization membership, non-personal constraints, self-target,
	// and the legacy team embedding provider switch-over gate.
	Replace(
		ctx context.Context, organizationID, teamID, actorUserID string,
		mode models.TeamSharingMode, targetTeamIDs []string,
	) (*models.TeamSharingChange, error)

	// ListSharedSourceTeamIDs returns the distinct IDs of active, non-personal
	// teams shared with targetTeamID within the same non-suspended organization
	// (both "all teams" and "selected" shares), excluding targetTeamID itself.
	// When credentialOrgID is non-nil, targetTeamID must belong to that
	// organization or an empty slice is returned (#1709).
	ListSharedSourceTeamIDs(
		ctx context.Context, targetTeamID string, credentialOrgID *string,
	) ([]string, error)

	// ListSharedSourceTeams returns the active, non-personal teams shared with
	// targetTeamID within the same non-suspended organization (both "all teams"
	// and "selected" shares), excluding targetTeamID itself, ordered by name
	// then id (#1711). When credentialOrgID is non-nil, targetTeamID must belong
	// to that organization or an empty slice is returned.
	ListSharedSourceTeams(
		ctx context.Context, targetTeamID string, credentialOrgID *string,
	) ([]models.SharedTeamRef, error)
}

// OrganizationPurgeRepository deletes the organizations whose scheduled deletion
// is due (#1780).
type OrganizationPurgeRepository interface {
	// TryOrganizationPurgeLock takes the organization purge's advisory lock
	// without waiting. When acquired is false another replica holds it.
	TryOrganizationPurgeLock(ctx context.Context) (acquired bool, release func() error, err error)
	// ListOrganizationsDueForPurge returns the due organizations, the longest
	// overdue first.
	ListOrganizationsDueForPurge(ctx context.Context) ([]models.PurgeDueOrganization, error)
	// PurgeNextTeam deletes one team or private workspace of a due organization
	// with everything in it, in one transaction. deleteObjects is called first,
	// with the keys of its stored objects, and an error of it keeps the team.
	// found is false when no team is left or the organization is not due.
	PurgeNextTeam(
		ctx context.Context, organizationID string, deleteObjects func(keys []string) error,
	) (found bool, err error)
	// PurgeOrganization deletes a due organization that has no team left, with
	// everything else that belongs to it. done is false when it is not due.
	PurgeOrganization(ctx context.Context, organizationID string) (done bool, err error)
}

// AccountPurgeRepository retires the accounts that have had no organization
// membership for 30 days (#1748). Repositories stay tenancy-only: the
// instance admin check is the service's.
type AccountPurgeRepository interface {
	// TryAccountPurgeLock takes the account purge's advisory lock without
	// waiting. When acquired is false another replica holds it.
	TryAccountPurgeLock(ctx context.Context) (acquired bool, release func() error, err error)
	// ListAccountsDueForPurge returns up to limit accounts whose memberships
	// are all removed with the latest purge date passed, leaving out retired
	// accounts, accounts holding an instance admin grant or provider-sourced
	// admin row, accounts that still own a private workspace, and the users in
	// except.
	ListAccountsDueForPurge(ctx context.Context, except []string, limit int) ([]models.PurgeDueAccount, error)
	// CountAccountsWithoutMembership counts the accounts, retired ones aside,
	// that have no organization membership at all. Every account was given one
	// by migration 025, so these are left alone and only reported.
	CountAccountsWithoutMembership(ctx context.Context) (int, error)
	// RetireAccount anonymises an account ListAccountsDueForPurge returned:
	// it deletes its identities, credentials, sessions, tokens, API keys, OAuth
	// grants, preferences, notifications and prompt share links, clears the
	// credentials of its agents, releases its resource locks, and
	// replaces its email, name and avatar, setting status 'deleted'. It checks
	// again, under the account's and its memberships' locks, that the account
	// is still due, and returns false without changing anything when it is
	// not: the person may have been invited back.
	RetireAccount(ctx context.Context, userID string) (retired bool, err error)
}

// OrganizationMemberRestore names who is restored and by whom. Workspace is the
// private workspace created when theirs was transferred.
type OrganizationMemberRestore struct {
	OrganizationID, ActorID, UserID string
	Workspace                       models.Team
}

// OrganizationWorkspaceTransfer names whose workspace becomes a team, by whom,
// who owns the team and its name and slug. Event is the audit event of the
// transfer. It is required: it marks when the workspace stopped being private,
// and the organization's audit log hides everything older. It is stored in the
// transfer's transaction, which fills in the team.
type OrganizationWorkspaceTransfer struct {
	OrganizationID, ActorID, UserID, OwnerID string
	Name, Slug                               string
	Event                                    *models.AuditEvent
}

// OrganizationRemovedMemberCheck decides whether a restore or a transfer may
// happen, from the current roles of the active members it names and the role
// the removed member had. An error is passed through and nothing is written.
type OrganizationRemovedMemberCheck func(
	current map[string]models.OrganizationRole, removedRole models.OrganizationRole,
) error

// OrganizationMemberRemoval names who is removed, by whom, who gets the teams
// they own, and for how many days what they left behind is kept.
type OrganizationMemberRemoval struct {
	OrganizationID, ActorID, UserID, TeamOwnerID string
	RetentionDays                                int
}

// OrganizationRemovalCheck decides whether a removal may happen, from the
// current roles of the people it names who are members and the number of owners.
// An error is passed through and nothing is written.
type OrganizationRemovalCheck func(current map[string]models.OrganizationRole, owners int) error

// OrganizationMemberFilter selects a page of an organization's members. Search
// matches a part of the name or email; empty matches everyone.
type OrganizationMemberFilter struct {
	Search        string
	Limit, Offset int
	// Removed lists the members removed whose retention has not ended instead
	// of the active ones (#1747).
	Removed bool
}

// OrganizationTeamFilter selects a page of an organization's teams. Search
// matches a part of the name; empty matches every team.
type OrganizationTeamFilter struct {
	Search        string
	Limit, Offset int
}

// OrganizationRolePlan decides role changes from the current role of each
// requested user who is a member and the number of owners. It returns the new
// role by user ID; an error is passed through and nothing is written.
type OrganizationRolePlan func(
	current map[string]models.OrganizationRole, owners int,
) (map[string]models.OrganizationRole, error)

// OrganizationInvitationRepository stores invitations to join an organization.
type OrganizationInvitationRepository interface {
	// CreateBatch stores the invitations in one transaction and returns those it
	// created, with their ids. An address that already has a pending, unexpired
	// invitation is left out. Expired ones of the addresses are revoked, so that
	// resending one cannot bring a second live link back, and returned as
	// replaced. Returns ErrOrganizationNotFound.
	CreateBatch(
		ctx context.Context, organizationID string, invitations []*models.OrganizationInvitation,
	) (created, replaced []*models.OrganizationInvitation, err error)
	// ListPending returns a page of the pending invitations, newest first,
	// expired ones included, and how many there are. Never nil on success.
	ListPending(
		ctx context.Context, organizationID string, limit, offset int,
	) ([]models.OrganizationInvitation, int, error)
	// GetPending returns a pending invitation, expired or not. Revoke and Extend
	// change one and return it as stored. All three return ErrOrganizationInvitationNotFound or
	// ErrOrganizationInvitationNotPending.
	GetPending(ctx context.Context, organizationID, invitationID string) (*models.OrganizationInvitation, error)
	Revoke(ctx context.Context, organizationID, invitationID string) (*models.OrganizationInvitation, error)
	Extend(
		ctx context.Context, organizationID, invitationID string, expiresAt time.Time,
	) (*models.OrganizationInvitation, error)
	// GetUsableByToken returns the pending, unexpired invitation behind a link.
	// Any other state, and a suspended organization, is ErrOrganizationInvitationNotFound, like an unknown token.
	GetUsableByToken(ctx context.Context, token string) (*models.OrganizationInvitation, error)
	// ListUsableByEmail returns the pending, unexpired invitations of an address,
	// newest first. Never nil on success.
	ListUsableByEmail(ctx context.Context, email string) ([]models.OrganizationInvitation, error)
	// Accept makes the user a member with the invited role and puts them in the
	// assigned teams, in one transaction, and makes this their last organization.
	// Someone who is already a member keeps a higher organization role and the
	// roles they have in teams. Someone new gets a private workspace drafted as
	// workspace, with a default project; a removed member is restored with the
	// one they had, or a new one when it was transferred. Returns
	// ErrOrganizationInvitationNotPending when the invitation was used,
	// withdrawn or has expired. The caller has checked that the invitation is
	// the user's.
	Accept(
		ctx context.Context, invitation *models.OrganizationInvitation, userID string, workspace models.Team,
	) (*models.OrganizationInvitationAcceptance, error)
	// Reject marks a pending, unexpired invitation as declined, or returns
	// ErrOrganizationInvitationNotPending.
	Reject(ctx context.Context, invitationID string) error
}

// TeamRepository defines the interface for team data access operations
type TeamRepository interface {
	// Create inserts the team into team.OrganizationID, which must be set, and
	// its owner as a team member with the owner role, in one statement. Returns
	// ErrOrganizationMemberNotFound, writing nothing, when the owner is not a
	// member of that organization, ErrTeamSlugTaken, and ErrPersonalTeamExists
	// for a second private workspace.
	Create(ctx context.Context, team *models.Team) error
	// GetPersonal returns the user's private workspace in the organization, or
	// ErrTeamNotFound.
	GetPersonal(ctx context.Context, organizationID, ownerID string) (*models.Team, error)
	GetByID(ctx context.Context, teamID string) (*models.Team, error)
	GetByOwnerID(ctx context.Context, ownerID string) (*models.Team, error)
	// ListByOrganization returns a page of the organization's teams, by name, and
	// how many match the filter. Private workspaces are left out. Each row's
	// CallerRole is callerID's role in that team, empty when they are not in
	// it. Never nil on success.
	ListByOrganization(
		ctx context.Context, organizationID, callerID string, filter OrganizationTeamFilter,
	) ([]models.OrganizationTeam, int, error)
	// IsSlugTaken reports whether a team that is not personal, other than
	// exceptTeamID (may be empty), has the slug in the organization.
	IsSlugTaken(ctx context.Context, organizationID, slug, exceptTeamID string) (bool, error)
	// GetNamesByIDs returns a map of teamID → team name for the given IDs.
	// Unknown IDs are silently omitted, which is how a caller learns a team has
	// been deleted. Not membership-filtered — see the implementation's doc.
	GetNamesByIDs(ctx context.Context, ids []string) (map[string]string, error)
	Update(ctx context.Context, team *models.Team) error
	// TransferOwnership moves team ownership from fromUserID to toUserID,
	// updating teams.owner_id and both team_members.role rows in ONE
	// transaction so the team always has exactly one owner. Returns
	// ErrTeamNotFound if fromUserID no longer owns the team, and
	// ErrTeamMemberNotFound if either user has no membership row.
	// Authorization is the caller's responsibility.
	TransferOwnership(ctx context.Context, teamID, fromUserID, toUserID string) error
	Delete(ctx context.Context, ownerID, teamID string) error
	ListByOwnerID(ctx context.Context, ownerID string, limit, offset int) ([]models.Team, int, error)
	// ListByUserID returns the teams the user belongs to, newest first, and how
	// many there are. A non-empty organizationID leaves out other organizations.
	ListByUserID(ctx context.Context, userID, organizationID string, limit, offset int) ([]models.Team, int, error)
	// ListAccessibleByUserID returns both the teams the user belongs to and teams
	// shared with them via intra-organization shares (#1710), deduplicated with
	// member teams ordered ahead of shared teams and each entry's Access set to
	// "member" or "shared". Suspended organizations are excluded. organizationID
	// as in ListByUserID.
	ListAccessibleByUserID(
		ctx context.Context, userID, organizationID string, limit, offset int,
	) ([]models.Team, int, error)
	// SearchTeams returns the teams the user can access (as a member or via an
	// intra-organization team share, #1710) that match a keyword query, most
	// relevant first, capped at limit. It runs the shared ranking ladder (exact
	// identifier -> strict FTS -> relaxed FTS -> trigram), stopping at the first
	// pass that matches, so scores are only comparable within one result set.
	// Access is enforced in the SQL on every pass, each hit's Access is set to
	// "member" or "shared", and suspended organizations are excluded. A blank
	// query returns no results rather than every team. organizationID as in
	// ListByUserID.
	SearchTeams(
		ctx context.Context, userID, organizationID, query string, limit int,
	) ([]models.TeamSearchResult, error)
	// ResolveByIdentifier resolves a team identifier — either a team UUID or a
	// team slug — to a single accessible team (member or intra-organization share
	// reader, #1710) in one query. Access is enforced in the SQL, returning
	// ErrTeamNotFound when the identifier matches no accessible team without
	// distinguishing "does not exist" from "no access".
	//
	// An ID match wins, then a member team over a shared team, then a
	// non-personal team over the caller's own personal team (which also answers
	// to PersonalTeamSlug after a rename). Someone else's personal team is never
	// found by slug. organizationID as in ListByUserID; it decides which team a
	// slug means when several organizations use it.
	ResolveByIdentifier(ctx context.Context, userID, organizationID, identifier string) (*models.Team, error)
	CountByOwnerID(ctx context.Context, ownerID string) (int, error)
	// GetTeamStats returns team-wide resource counts (projects, prompts, artifacts,
	// blueprints, memories, feed_items) for the team. Authorization is the caller's
	// responsibility; this aggregates purely by team_id.
	GetTeamStats(ctx context.Context, teamID string) (*models.TeamStatsResponse, error)
	// GetTeamResourceCreationMetrics returns sparse per-day creation counts per
	// resource type (prompts, artifacts, blueprints, memories, projects) for the
	// team, counting rows created at or after `since`. Days with no creations are
	// omitted (the caller zero-fills).
	GetTeamResourceCreationMetrics(
		ctx context.Context, teamID string, since time.Time,
	) ([]models.TeamResourceCreationCount, error)
	// GetTeamFeedCreationMetrics returns sparse per-day creation counts for feeds
	// (channels, by created_at) and feed_items (AI updates, by posted_at) for the
	// team, counting rows created at or after `since`. Days with no creations are
	// omitted (the caller zero-fills).
	GetTeamFeedCreationMetrics(
		ctx context.Context, teamID string, since time.Time,
	) ([]models.TeamFeedCreationCount, error)
}

// TeamMemberRepository defines the interface for team member data access operations
type TeamMemberRepository interface {
	// Create adds the member and fills its OrganizationID from the team. Returns
	// ErrOrganizationMemberNotFound, writing nothing, when the user is not a
	// member of the team's organization (or the team does not exist).
	Create(ctx context.Context, member *models.TeamMember) error
	// CreateAll adds all the members in one transaction and fills their ID,
	// OrganizationID and timestamps. On an error nobody is added:
	// ErrOrganizationMemberNotFound as for Create, ErrTeamMemberExists when
	// someone is in the team already.
	CreateAll(ctx context.Context, members []*models.TeamMember) error
	GetByTeamAndUser(ctx context.Context, teamID, userID string) (*models.TeamMember, error)
	GetByTeamID(ctx context.Context, teamID string) ([]models.TeamMember, error)
	GetByUserID(ctx context.Context, userID string) ([]models.TeamMember, error)
	UpdateRole(ctx context.Context, teamID, userID string, role models.TeamMemberRole) error
	Delete(ctx context.Context, teamID, userID string) error
}

// APIKeyRepository defines the interface for API key data access operations
type APIKeyRepository interface {
	// Create stores the key and sets its generated fields and
	// OrganizationName. Returns ErrOrganizationMemberNotFound when the user is
	// not a member of the key's organization.
	Create(ctx context.Context, apiKey *models.APIKey) error
	GetByUserID(ctx context.Context, userID string) ([]models.APIKey, error)
	GetByKeyHash(ctx context.Context, keyHash string) (*models.APIKey, error)
	Delete(ctx context.Context, userID, keyID string) error
	UpdateLastUsed(ctx context.Context, keyID string, lastUsedAt time.Time) error
	// New integration-related methods
	GetIntegrationsByAPIKeyID(ctx context.Context, apiKeyID string) ([]string, error)
	HasIntegrationPermission(ctx context.Context, apiKeyID, integrationCode string) (bool, error)
	GetValidIntegrationCodes(ctx context.Context) ([]string, error)
	// GetNamesByIDs returns a map of apiKeyID → name for the given IDs owned by userID.
	// Unknown or inaccessible IDs are omitted from the result.
	GetNamesByIDs(ctx context.Context, userID string, ids []string) (map[string]string, error)
}

// PromptRepository defines the interface for prompt data access operations
type PromptRepository interface {
	Create(ctx context.Context, prompt *models.Prompt) error
	GetByID(ctx context.Context, userID, teamID, promptID string) (*models.Prompt, error)
	GetBySlug(ctx context.Context, userID, teamID, slug string) (*models.Prompt, error)
	// GetByIDCrossTeam searches for a prompt across all user's teams
	GetByIDCrossTeam(ctx context.Context, userID, promptID string) (*models.Prompt, error)
	// GetBySlugInTeam looks a prompt up by slug within a team, whoever authored
	// it. Tenancy-only: the caller must already have checked team membership.
	GetBySlugInTeam(ctx context.Context, teamID, slug string) (*models.Prompt, error)
	List(ctx context.Context, userID string, filters PromptFilters) ([]models.Prompt, int, error)
	Update(ctx context.Context, prompt *models.Prompt) error
	Delete(ctx context.Context, userID, teamID, promptID string) error
	CountByStatus(ctx context.Context, userID, status string) (int, error)
	// GetLabels returns the distinct labels of a team's prompts, for a member.
	GetLabels(ctx context.Context, teamID, userID string) ([]string, error)
	// GetNamesByIDsCrossTeam returns a map of promptID → name for the given IDs owned by userID,
	// searching across all the user's teams. Unknown or inaccessible IDs are omitted.
	GetNamesByIDsCrossTeam(ctx context.Context, userID string, ids []string) (map[string]string, error)
	// SetLock locks the prompt for lockerID with the given comment. It is one
	// conditional UPDATE, so two concurrent calls cannot both succeed: the loser
	// gets ErrResourceAlreadyLocked and the winner's lock is untouched. A prompt
	// that does not exist in the team returns ErrPromptNotFound. Tenancy-only (no
	// role predicate, decision D3); it changes neither updated_at nor version,
	// because locking is not an edit.
	SetLock(ctx context.Context, teamID, promptID, lockerID, comment string) error
	// ClearLock unlocks the prompt. It returns ErrResourceNotLocked when the
	// prompt carries no lock and ErrPromptNotFound when it does not exist in the
	// team. Like SetLock it is tenancy-only and leaves updated_at and version
	// alone.
	ClearLock(ctx context.Context, teamID, promptID string) error
}

// PromptFilters represents filters for prompt queries
type PromptFilters struct {
	// Freshness narrows the list to stale resources when set to
	// postgres.FreshnessFilterStale (issue #735). Nil means no freshness
	// filtering, which must return exactly what it returned before the
	// filter existed.
	Freshness *string
	Status    string
	Search    string
	TeamID    string
	MCPExpose *bool
	IsShared  *bool
	Labels    []string
	ProjectID *string
	SortBy    string
	SortOrder string
	Page      int
	Limit     int

	// ExcludeStatuses drops prompts carrying any of the listed statuses. It is
	// how a caller asks for "every live prompt" (models.NonLiveStatusesFor)
	// without naming the statuses that are live, which a team can extend.
	// Empty means no exclusion.
	ExcludeStatuses []string

	// Locked narrows the list by lock state (issue #1286): true returns only
	// locked resources, false only unlocked ones. Nil means no lock filtering,
	// which must return exactly what it returned before the filter existed.
	Locked *bool
}

// PromptReferenceRepository defines the interface for prompt reference data access operations
type PromptReferenceRepository interface {
	// CreateBatch creates multiple prompt references
	CreateBatch(ctx context.Context, references []models.PromptReference) error
	// DeleteByPromptID deletes all references for a prompt
	DeleteByPromptID(ctx context.Context, promptID string) error
	// GetPromptsUsingPrompt returns prompts that reference the given prompt (used by)
	GetPromptsUsingPrompt(ctx context.Context, userID, promptID string) ([]models.PromptDependencyInfo, error)
	// GetPromptsUsedByPrompt returns prompts that are referenced by the given prompt (uses)
	GetPromptsUsedByPrompt(ctx context.Context, userID, promptID string) ([]models.PromptDependencyInfo, error)
	// HasDependents checks if a prompt is referenced by any other prompts
	HasDependents(ctx context.Context, promptID string) (bool, error)
}

// PromptShareRepository defines the interface for prompt share data access operations
type PromptShareRepository interface {
	Create(ctx context.Context, share *models.PromptShare) error
	GetByToken(ctx context.Context, token string) (*models.PromptShare, error)
	GetByPromptID(ctx context.Context, promptID string) (*models.PromptShare, error)
	// HasActiveShareInDependencyChain reports whether promptID or any same-team
	// prompt that transitively references promptID currently has an active,
	// unexpired prompt share link (#1712).
	HasActiveShareInDependencyChain(ctx context.Context, promptID string) (bool, error)
	Update(ctx context.Context, share *models.PromptShare) error
	Delete(ctx context.Context, shareID string) error
	IncrementAccessCount(ctx context.Context, shareID string) error
	AddAccessEmails(ctx context.Context, shareID string, emails []string) error
	RemoveAccessEmail(ctx context.Context, shareID, email string) error
	GetAccessEmails(ctx context.Context, shareID string) ([]string, error)
	HasAccess(ctx context.Context, shareID, email string) (bool, error)
}

// ProjectFilters represents filters for project queries
type ProjectFilters struct {
	Search string
	Page   int
	Limit  int
}

// ProjectInfo represents project information with context count
type ProjectInfo struct {
	ProjectID    string `json:"project_id"`
	ProjectName  string `json:"project_name"`
	ContextCount int    `json:"context_count"`
}

// ArtifactRepository defines the interface for artifact data access operations
type ArtifactRepository interface {
	Create(ctx context.Context, artifact *models.Artifact) error
	GetByID(ctx context.Context, userID, teamID, artifactID string) (*models.Artifact, error)
	GetByProjectIDAndSlug(ctx context.Context, userID, teamID, projectID, slug string) (*models.Artifact, error)
	// GetByIDCrossTeam searches for an artifact across all user's teams
	GetByIDCrossTeam(ctx context.Context, userID, artifactID string) (*models.Artifact, error)
	// GetByProjectIDAndSlugCrossTeam searches for an artifact across all user's teams
	GetByProjectIDAndSlugCrossTeam(ctx context.Context, userID, projectID, slug string) (*models.Artifact, error)
	// ListCrossTeam lists artifacts across all user's teams (no team_id filter, uses user_id ownership)
	ListCrossTeam(ctx context.Context, userID string, filters ArtifactFilters) ([]models.Artifact, int, error)
	List(ctx context.Context, userID string, filters ArtifactFilters) ([]models.Artifact, int, error)
	Update(ctx context.Context, artifact *models.Artifact) error
	Delete(ctx context.Context, userID, teamID, artifactID string) error
	GetStats(ctx context.Context, userID, teamID string) (*models.ArtifactStatsResponse, error)
	CountAll(ctx context.Context, userID string) (int, error)
	// GetNamesByIDsCrossTeam returns a map of artifactID → title for the given IDs owned by userID,
	// searching across all the user's teams. Unknown or inaccessible IDs are omitted.
	GetNamesByIDsCrossTeam(ctx context.Context, userID string, ids []string) (map[string]string, error)
	// SetLock locks the artifact for lockerID with the given comment. It is one
	// conditional UPDATE, so two concurrent calls cannot both succeed: the loser
	// gets ErrResourceAlreadyLocked and the winner's lock is untouched. A artifact
	// that does not exist in the team returns ErrArtifactNotFound. Tenancy-only (no
	// role predicate, decision D3); it changes neither updated_at nor version,
	// because locking is not an edit.
	SetLock(ctx context.Context, teamID, artifactID, lockerID, comment string) error
	// ClearLock unlocks the artifact. It returns ErrResourceNotLocked when the
	// artifact carries no lock and ErrArtifactNotFound when it does not exist in the
	// team. Like SetLock it is tenancy-only and leaves updated_at and version
	// alone.
	ClearLock(ctx context.Context, teamID, artifactID string) error
}

// ArtifactFilters represents filters for artifact queries
type ArtifactFilters struct {
	// Freshness narrows the list to stale resources when set to
	// postgres.FreshnessFilterStale (issue #735). Nil means no freshness
	// filtering, which must return exactly what it returned before the
	// filter existed.
	Freshness *string
	ProjectID *string
	Status    *string
	Type      *string
	TeamID    string
	Search    string
	SortBy    string
	SortOrder string
	// MetadataFilter is the JSONB containment filter behind the `metadata`
	// query parameter: keys ANDed, values within a key ORed.
	MetadataFilter MetadataFilter
	// Labels narrows the list to resources carrying at least one of these
	// labels (issue #910); empty means no label filtering.
	Labels []string
	Page   int
	Limit  int

	// Locked narrows the list by lock state (issue #1286): true returns only
	// locked resources, false only unlocked ones. Nil means no lock filtering,
	// which must return exactly what it returned before the filter existed.
	Locked *bool
}

// EmbeddingProviderRepository defines the interface for embedding provider data access operations
//
// A provider belongs to a team or to an organization (#1755). Team providers
// are legacy and read-only, so only the organization's can be written.
type EmbeddingProviderRepository interface {
	// GetByID and List return a team's own providers, never its organization's.
	GetByID(ctx context.Context, teamID, providerID string) (*models.EmbeddingProvider, error)
	List(ctx context.Context, teamID string, filters EmbeddingProviderFilters) ([]models.EmbeddingProvider, int, error)
	// GetActiveProvider resolves the embedding provider used to generate document
	// and query embeddings for a team: the team's own provider while it has one
	// (its default-flagged one, then its most recently updated one), otherwise its
	// organization's once the team has been switched to it. Returns
	// ErrNoActiveEmbeddingProvider when neither applies.
	GetActiveProvider(ctx context.Context, teamID string) (*models.EmbeddingProvider, error)
	// GetSwitchTarget returns the provider the team is moving to right now, nil
	// when it is not. Content written meanwhile is embedded with it too
	// (#1756).
	GetSwitchTarget(ctx context.Context, teamID string) (*models.EmbeddingProvider, error)
	// GetForOrganization returns the organization's provider, or
	// ErrEmbeddingProviderNotFound when it has none.
	GetForOrganization(ctx context.Context, organizationID string) (*models.EmbeddingProvider, error)
	// SaveForOrganization creates or replaces the organization's provider. build
	// receives the stored provider, nil when there is none, and returns the one to
	// store; it runs under a lock on the organization, so what it decides from the
	// stored provider still holds when the result is written. It returns the
	// provider that was replaced (nil on create) and the stored one. An error of
	// build is returned as is and nothing is stored. ErrOrganizationNotFound when
	// the organization does not exist.
	SaveForOrganization(ctx context.Context, organizationID string, build OrganizationEmbeddingProviderBuilder,
	) (previous, saved *models.EmbeddingProvider, err error)
	// DeleteForOrganization deletes the organization's provider and returns it, or
	// ErrEmbeddingProviderNotFound when it has none.
	DeleteForOrganization(ctx context.Context, organizationID string) (*models.EmbeddingProvider, error)
}

// OrganizationEmbeddingProviderBuilder returns the provider to store in place of
// stored, which is nil when the organization has none.
type OrganizationEmbeddingProviderBuilder func(stored *models.EmbeddingProvider) (*models.EmbeddingProvider, error)

// EmbeddingProviderFilters represents filters for embedding provider queries
type EmbeddingProviderFilters struct {
	ProviderType *string
	Page         int
	Limit        int
}

// ModelProviderRepository defines the interface for model provider data access
// operations. A team or an organization owns a provider (#1754). The methods
// taking a teamID see that team's own providers only, and the ForOrganization
// ones that organization's only, so an id of any other owner is not found.
type ModelProviderRepository interface {
	// Create and Update store the provider for the owner it names. When
	// IsDefault is set they clear the owner's previous default in the same
	// transaction.
	Create(ctx context.Context, provider *models.ModelProvider) error
	GetByID(ctx context.Context, teamID, providerID string) (*models.ModelProvider, error)
	List(ctx context.Context, teamID string, filters ModelProviderFilters) ([]models.ModelProvider, int, error)
	Update(ctx context.Context, provider *models.ModelProvider) error
	Delete(ctx context.Context, teamID, providerID string) error
	GetDefault(ctx context.Context, teamID string) (*models.ModelProvider, error)
	UnsetAllDefaults(ctx context.Context, teamID string) error
	Count(ctx context.Context, teamID string) (int, error)

	GetByIDForOrganization(ctx context.Context, organizationID, providerID string) (*models.ModelProvider, error)
	// ListForOrganization returns every provider of the organization, the
	// default first. Never nil.
	ListForOrganization(ctx context.Context, organizationID string) ([]models.ModelProvider, error)
	DeleteForOrganization(ctx context.Context, organizationID, providerID string) error
	GetDefaultForOrganization(ctx context.Context, organizationID string) (*models.ModelProvider, error)
	CountForOrganization(ctx context.Context, organizationID string) (int, error)
}

// ModelProviderFilters represents filters for model provider queries
type ModelProviderFilters struct {
	ProviderType *string
	Page         int
	Limit        int
}

// SubscriptionRepository was removed as part of subscription model simplification
// Subscription data is now stored directly in the User table

// ActivityRepository defines the interface for activity data access operations
type ActivityRepository interface {
	Create(ctx context.Context, activity *models.Activity) error
	// GetByID and GetStats cover one organization, or everything the user did
	// when organizationID is nil.
	GetByID(ctx context.Context, userID, activityID string, organizationID *string) (*models.Activity, error)
	List(ctx context.Context, filters ActivityFilters) (*models.ActivityListResponse, error)
	GetStats(ctx context.Context, userID string, organizationID *string) (*models.ActivityStatsResponse, error)
	Delete(ctx context.Context, activityID string) error
	// DeleteOlderThan deletes activity rows with created_at before the given cutoff time.
	// Returns the number of rows deleted.
	DeleteOlderThan(ctx context.Context, before time.Time) (int64, error)
}

// ResourceAccessRepository defines the interface for resource detail-access event data access operations.
type ResourceAccessRepository interface {
	// Create persists a new resource access event, populating the event's ID
	// and CreatedAt from the stored row. Callers denormalizing off the event
	// (see ResourceLastAccessedRepository) depend on CreatedAt being the
	// database's own timestamp, so both writes agree on one instant.
	Create(ctx context.Context, event *models.ResourceAccessEvent) error
	// GetUserKnowledgeLoop returns when the user's AI tools first read a
	// resource (resource_access_events) and first wrote one
	// (resource_write_events), counting only the AI-tool sources: cli, mcp
	// and api. Web reads and writes are ignored. A nil time means never.
	GetUserKnowledgeLoop(ctx context.Context, userID string) (models.KnowledgeLoop, error)
	// GetMetricsByResource returns daily access counts grouped by source for a specific resource
	// since the given time, ordered by date then source.
	GetMetricsByResource(
		ctx context.Context,
		teamID, resourceType, resourceID string,
		since time.Time,
	) ([]models.DailyAccessCount, error)
	// GetTeamMetrics returns daily access counts grouped by source across the whole
	// team (every resource) since the given time, ordered by date then source.
	GetTeamMetrics(
		ctx context.Context,
		teamID string,
		since time.Time,
	) ([]models.DailyAccessCount, error)
	// GetTopAccessedResources returns the team's most-accessed resources since the
	// given time, ranked by access count descending and capped at `limit`, with each
	// resource's display name resolved from its owning table. An empty or "all"
	// source aggregates across channels; a concrete source (web/cli/mcp/api)
	// restricts the ranking to access events from that channel.
	GetTopAccessedResources(
		ctx context.Context,
		teamID string,
		since time.Time,
		source string,
		limit int,
	) ([]models.TopAccessedResource, error)
	// DeleteOlderThan deletes resource access event rows with created_at before the given cutoff time.
	// Returns the number of rows deleted.
	DeleteOlderThan(ctx context.Context, before time.Time) (int64, error)
}

// InstanceSettingsAuditObserver is told about each instance settings change
// once it is durable (#1515): after the transaction that wrote the change and
// its instance_settings_audit entry commits, or straight after a standalone
// Append. A rolled-back change is never reported. The entry's snapshots are
// already redacted.
type InstanceSettingsAuditObserver interface {
	OnInstanceSettingsAudited(ctx context.Context, entry models.InstanceSettingsAuditEntry)
}

// InstanceSettingsAuditObservers reports each change to every observer, in
// order.
type InstanceSettingsAuditObservers []InstanceSettingsAuditObserver

// OnInstanceSettingsAudited implements InstanceSettingsAuditObserver.
func (o InstanceSettingsAuditObservers) OnInstanceSettingsAudited(
	ctx context.Context, entry models.InstanceSettingsAuditEntry,
) {
	for _, observer := range o {
		observer.OnInstanceSettingsAudited(ctx, entry)
	}
}

// Page-size bounds of AuditEventRepository.List.
const (
	// AuditEventListDefaultLimit is the page size of a filter with no Limit.
	AuditEventListDefaultLimit = 50
	// AuditEventListMaxLimit is the largest page List returns.
	AuditEventListMaxLimit = 500
)

// AuditEventRepository stores the instance audit log (#1511, epic #1510). The
// log is append-only: rows are inserted and, past retention, purged, and never
// updated. Every read is of one log, the instance's or one organization's (see
// AuditEventFilter.OrganizationID); authorization is the caller's job.
type AuditEventRepository interface {
	// Insert stores one event. An empty ID and a zero CreatedAt are generated
	// by the database; both are written back to e. Nil or empty Metadata is
	// stored as '{}'.
	Insert(ctx context.Context, e *models.AuditEvent) error
	// List returns one page of events matching f, newest first (ORDER BY
	// created_at DESC, id DESC), and the cursor of the next page; next is nil
	// when no rows follow. f.Limit is clamped to 1..AuditEventListMaxLimit,
	// with a non-positive Limit meaning AuditEventListDefaultLimit.
	List(ctx context.Context, f models.AuditEventFilter) (events []models.AuditEvent, next *models.AuditCursor, err error)
	// Count returns how many events match f's filters; f.Limit and f.After
	// are ignored. It sizes the admin CSV export (#1516).
	Count(ctx context.Context, f models.AuditEventFilter) (int, error)
	// PurgeOlderThan deletes every event with created_at < cutoff, in batches
	// of batchSize rows until none remain, and returns how many it deleted. A
	// non-positive batchSize is an error.
	PurgeOlderThan(ctx context.Context, cutoff time.Time, batchSize int) (int64, error)
}

// ResourceWriteEventRepository stores the append-only log of resource writes
// (#1392) and answers the per-channel questions the creation metrics ask of it.
// It is tenancy-only: every read is scoped to a team, and authorization is the
// caller's job.
type ResourceWriteEventRepository interface {
	// Create persists a write event, populating its ID and CreatedAt.
	Create(ctx context.Context, event *models.ResourceWriteEvent) error
	// GetTeamCreationCountsBySource returns, per resource type, how many of the
	// team's resources created at or after since arrived through each channel.
	// A resource with no create event is counted under "unknown", so the
	// sources of a type sum to that type's creation total.
	GetTeamCreationCountsBySource(
		ctx context.Context, teamID string, since time.Time,
	) ([]models.ResourceCreationSourceCount, error)
	// GetProjectCreationCountsBySource is GetTeamCreationCountsBySource for one
	// project of the team, identified by its slug.
	GetProjectCreationCountsBySource(
		ctx context.Context, teamID, projectSlug string, since time.Time,
	) ([]models.ResourceCreationSourceCount, error)
	// GetTeamWriteCountsBySource returns how many write events (creates and
	// updates) the team recorded per channel at or after since.
	GetTeamWriteCountsBySource(
		ctx context.Context, teamID string, since time.Time,
	) ([]models.ResourceWriteSourceCount, error)
	// GetProjectWriteCountsBySource is GetTeamWriteCountsBySource for one
	// project of the team, identified by its slug.
	GetProjectWriteCountsBySource(
		ctx context.Context, teamID, projectSlug string, since time.Time,
	) ([]models.ResourceWriteSourceCount, error)
	// GetTeamUnsourcedUpdateCount returns how many content changes the team's
	// prompts, artifacts, blueprints and memories saw at or after since that
	// carry no channel: version snapshots whose source is NULL. They are the
	// updates no write event exists for.
	GetTeamUnsourcedUpdateCount(ctx context.Context, teamID string, since time.Time) (int, error)
	// GetProjectUnsourcedUpdateCount is GetTeamUnsourcedUpdateCount for the
	// resources currently in one project of the team, identified by its slug.
	GetProjectUnsourcedUpdateCount(
		ctx context.Context, teamID, projectSlug string, since time.Time,
	) (int, error)
}

// ContentVersionRepository defines the data-access contract for the polymorphic
// content-version history. Snapshots are keyed by (resource_type, resource_id) so
// any resource type can be versioned without a schema change.
type ContentVersionRepository interface {
	// Create inserts a snapshot, computing the next version_number for
	// (resourceType, resourceID) in SQL, and back-fills the generated id,
	// version_number, and created_at on v.
	Create(ctx context.Context, v *models.ContentVersion) error
	// ListByResource returns versions for the resource newest-first.
	ListByResource(ctx context.Context, teamID, resourceType, resourceID string) ([]*models.ContentVersion, error)
	// GetByVersionNumber returns a single version, or ErrContentVersionNotFound when absent.
	GetByVersionNumber(
		ctx context.Context, teamID, resourceType, resourceID string, versionNumber int,
	) (*models.ContentVersion, error)
	// PruneToCap deletes all but the newest `keep` versions for the resource.
	PruneToCap(ctx context.Context, resourceType, resourceID string, keep int) error
}

// ActivityFilters represents filters for activity queries
type ActivityFilters struct {
	UserID *string
	// OrganizationID matches the organization stored on the activity. Activity
	// without one never matches.
	// It INCLUDES activity in members' private workspaces, so it may only narrow a
	// user's own activity: never feed a view for organization administrators.
	OrganizationID *string
	ActivityType   *string
	EntityType     *string
	EntityID       *string
	SessionID      *string
	Search         *string
	DateFrom       *string
	DateTo         *string
	Limit          int
	Offset         int
}

// OrganizationMemberInsightsRepository reads what an organization's
// administrators see of a member (#1772). It counts only the organization's
// teams, never a private workspace. It does not check the membership.
type OrganizationMemberInsightsRepository interface {
	// ListTeams returns the organization's teams the user is in, by name.
	ListTeams(ctx context.Context, organizationID, userID string) ([]models.OrganizationMemberTeam, error)
	// IsPendingSetup reports whether the account has no way to sign in yet, or
	// ErrUserNotFound.
	IsPendingSetup(ctx context.Context, userID string) (bool, error)
	// GetResourceCounts returns SPARSE (type, team, project) counts of the
	// resources the user authored in the organization; the caller pivots them.
	GetResourceCounts(ctx context.Context, organizationID, userID string) ([]models.AdminUserResourceCountRow, error)
	// GetCreationSeries returns SPARSE (type, bucket, count) rows of the
	// resources the user created in the organization in [from, to).
	GetCreationSeries(
		ctx context.Context, organizationID, userID string, from, to time.Time, granularity string,
	) ([]models.AdminGrowthCount, error)
	// GetAccessBySourceSeries returns SPARSE (bucket, source, count) rows of the
	// user's resource accesses in the organization in [from, to).
	GetAccessBySourceSeries(
		ctx context.Context, organizationID, userID string, from, to time.Time, granularity string,
	) ([]models.AdminSourcePoint, error)
}

// AgentRepository defines the interface for agent data access operations
type AgentRepository interface {
	Create(ctx context.Context, agent *models.Agent) error
	GetByID(ctx context.Context, userID, teamID, agentID string) (*models.Agent, error)
	List(ctx context.Context, userID string, filters AgentFilters) ([]models.Agent, int, error)
	Update(ctx context.Context, agent *models.Agent) error
	Delete(ctx context.Context, userID, teamID, agentID string) error
	GetStats(ctx context.Context, userID, teamID string) (*models.AgentStatsResponse, error)
	UpdateExecutionStats(ctx context.Context, agentID string, success bool, duration int) error
	// GetNamesByIDsCrossTeam returns a map of agentID → name for the given IDs visible to userID,
	// searching across all the user's teams. Unknown or inaccessible IDs are omitted.
	GetNamesByIDsCrossTeam(ctx context.Context, userID string, ids []string) (map[string]string, error)
}

// AgentFilters represents filters for agent queries
type AgentFilters struct {
	Status    string
	Search    string
	TeamID    string
	SortBy    string
	SortOrder string
	Page      int
	Limit     int
}

// AgentExecutionRepository defines the interface for agent execution data access operations
type AgentExecutionRepository interface {
	Create(ctx context.Context, execution *models.AgentExecution) error
	// GetByID returns the user's execution of an agent in the team. An execution
	// of another team's agent is ErrAgentExecutionNotFound, like an unknown one.
	GetByID(ctx context.Context, userID, teamID, executionID string) (*models.AgentExecution, error)
	// List returns the user's executions of the team's agents.
	List(ctx context.Context, userID, teamID string, filters AgentExecutionFilters,
	) ([]models.AgentExecution, int, error)
	Update(ctx context.Context, execution *models.AgentExecution) error
	UpdateTaskInfo(ctx context.Context, executionID, taskID, contextID, currentState string) error
	UpdateArtifacts(ctx context.Context, executionID string, artifacts []map[string]interface{}) error
	UpdateStatus(ctx context.Context, executionID, status string) error

	// Conversation-related methods
	// GetByConversationID returns the user's executions of the team's agents in
	// the conversation. A conversation of another team is empty, like an unknown one.
	GetByConversationID(ctx context.Context, userID, teamID, conversationID string, limit int, before *time.Time,
	) ([]models.AgentExecution, bool, int, error)
	// GetFirstExecutionInConversation returns the start of the user's
	// conversation with the agent. A conversation with another agent is
	// ErrConversationNotFound, like an unknown one.
	GetFirstExecutionInConversation(ctx context.Context, userID, agentID, conversationID string,
	) (*models.AgentExecution, error)
	UpdateConversationID(ctx context.Context, executionID, conversationID string) error
	ListConversations(ctx context.Context, userID, agentID string, page, limit int,
	) ([]models.ConversationSummary, int, error)
}

// AgentExecutionFilters represents filters for agent execution queries
type AgentExecutionFilters struct {
	AgentID  *string
	Status   *string
	DateFrom *string
	DateTo   *string
	Page     int
	Limit    int
}

// AgentExecutionEventRepository defines the interface for agent execution event data access operations
type AgentExecutionEventRepository interface {
	Create(ctx context.Context, event *models.AgentExecutionEvent) error
	GetByID(ctx context.Context, eventID string) (*models.AgentExecutionEvent, error)
	ListByExecutionID(ctx context.Context, executionID string, limit, offset int,
	) ([]models.AgentExecutionEvent, int, error)
	ListAfterSequence(ctx context.Context, executionID string, afterSequence int) ([]models.AgentExecutionEvent, error)
	GetLatestByExecutionID(ctx context.Context, executionID string) (*models.AgentExecutionEvent, error)
	CountByExecutionID(ctx context.Context, executionID string) (int, error)
}

// MemoryRepository defines the interface for memory data access operations
type MemoryRepository interface {
	Create(ctx context.Context, memory *models.Memory) error
	GetByID(ctx context.Context, userID, teamID, memoryID string) (*models.Memory, error)
	// GetByIDCrossTeam searches for a memory across all user's teams
	GetByIDCrossTeam(ctx context.Context, userID, memoryID string) (*models.Memory, error)
	List(ctx context.Context, userID string, filters MemoryFilters) ([]models.Memory, int, error)
	Update(ctx context.Context, memory *models.Memory) error
	Delete(ctx context.Context, userID, teamID, memoryID string) error
	CountAll(ctx context.Context, userID string) (int, error)
	// GetNamesByIDsCrossTeam returns a map of memoryID → truncated text for the given IDs visible to
	// userID, searching across all the user's teams. Unknown or inaccessible IDs are omitted.
	GetNamesByIDsCrossTeam(ctx context.Context, userID string, ids []string) (map[string]string, error)
}

// MemoryFilters represents filters for memory queries
type MemoryFilters struct {
	// Freshness narrows the list to stale resources when set to
	// postgres.FreshnessFilterStale (issue #735). Nil means no freshness
	// filtering, which must return exactly what it returned before the
	// filter existed.
	Freshness *string
	Search    string
	// MetadataFilter is the JSONB containment filter behind the `metadata`
	// query parameter: keys ANDed, values within a key ORed.
	MetadataFilter MetadataFilter
	Status         *string
	TeamID         string
	ProjectID      *string
	SortBy         string
	SortOrder      string
	// Labels narrows the list to resources carrying at least one of these
	// labels (issue #910); empty means no label filtering.
	Labels []string
	Page   int
	Limit  int
}

// EmbeddingRepository defines the interface for embedding data access operations
type EmbeddingRepository interface {
	Create(ctx context.Context, embedding *models.Embedding) error
	GetByEntity(ctx context.Context, userID, entityType, entityID string) ([]models.Embedding, error)
	FindSimilar(ctx context.Context, userID, entityType string, vector []float32, limit int,
	) ([]models.EmbeddingSimilarity, error)
	// FindSimilarInTeam returns up to limit nearest cross-type neighbors of the
	// resource (entityType, entityID) within teamID — the computed `similar`
	// read payload (#427). It excludes the resource itself and any embedding
	// whose source row has been deleted, and returns an empty slice (no error)
	// when the resource has no stored embedding yet (embedding-worker lag).
	FindSimilarInTeam(
		ctx context.Context, teamID, entityType, entityID string, limit int,
	) ([]models.SimilarResource, error)
	DeleteByEntity(ctx context.Context, entityType, entityID string) error
	// DeleteOtherModels deletes the entity's vectors of every model but
	// keepModelID; an empty keepModelID deletes all.
	DeleteOtherModels(ctx context.Context, entityType, entityID, keepModelID string) error
	// ReplaceForModel makes chunks the entity's only vectors of modelID and
	// leaves those of other models alone. With onlyIfMissing it writes nothing
	// when the entity has any, and returns false.
	ReplaceForModel(ctx context.Context, entityType, entityID, modelID string, chunks []*models.Embedding,
		onlyIfMissing bool) (bool, error)
	// DeleteByTeam removes every embedding owned by a team, returning the number of
	// rows deleted. Used to wipe a team's vectors before re-embedding when its
	// provider's model/endpoint changes (issue #79).
	DeleteByTeam(ctx context.Context, teamID string) (int64, error)
}

// Page is a limit/offset pagination window.
type Page struct {
	Limit  int
	Offset int
}

// SearchScope defines the teams, entity types, project filter and pagination
// window for a search repository query (#1709). TeamID is the searching team;
// SharedTeamIDs are teams shared read-only with TeamID in the same
// organization. When ProjectID is non-empty, it restricts TeamID only while
// SharedTeamIDs are always searched in full.
type SearchScope struct {
	TeamID        string
	SharedTeamIDs []string
	EntityTypes   []string
	ProjectID     string
	Page          Page
}

// SearchRepository defines the interface for cross-entity semantic search over embeddings.
type SearchRepository interface {
	// SearchSimilar returns the page of deduplicated embedding matches (one per
	// entity) across scope.TeamID and scope.SharedTeamIDs, ordered by ascending
	// cosine distance to vec (breaking ties with scope.TeamID first, then
	// entity_id), restricted to scope.EntityTypes and embedding modelID. When
	// scope.ProjectID is non-empty, only scope.TeamID is restricted to that
	// project; shared teams are searched in full. It also returns the total
	// number of distinct matching entities (ignoring scope.Page).
	SearchSimilar(
		ctx context.Context,
		scope SearchScope,
		vec []float32,
		modelID string,
	) ([]models.SearchResultRow, int, error)

	// SearchKeyword returns the page of source rows (one result per entity)
	// matching query via PostgreSQL full-text / trigram fallback search across
	// scope.TeamID and scope.SharedTeamIDs. Rows are restricted to
	// scope.EntityTypes (applying each type's status filter) and ordered by
	// relevance descending (breaking ties with scope.TeamID first, then
	// entity_id). When scope.ProjectID is non-empty, only scope.TeamID is
	// restricted to that project; shared teams are searched in full. The
	// returned SearchResultRow.Distance carries 1 - rank so callers derive Score
	// identically to SearchSimilar. It also returns the total number of matching
	// rows (ignoring scope.Page).
	SearchKeyword(
		ctx context.Context,
		scope SearchScope,
		query string,
	) ([]models.SearchResultRow, int, error)
}

// EmbeddingBackfillRepository enumerates every embeddable entity across all users
// and teams so the embedding pipeline can be re-run after a model/dimension change.
// It reads the source tables directly (rather than the user-scoped List methods,
// which require a per-user identity that a global backfill does not have) and
// returns only the fields needed to reconstruct each entity's `.created` event.
type EmbeddingBackfillRepository interface {
	// ListEntities returns up to limit entities of entityType ordered by created_at,
	// id (a stable total order so paging never skips or repeats a row), starting at
	// offset. entityType is one of the singular embeddable types
	// (prompt, artifact, memory, blueprint, feed_item); an unsupported type
	// returns an error. When missingOnly is true, only entities lacking an
	// embedding row for modelID are returned.
	ListEntities(
		ctx context.Context, entityType, modelID, teamID string, missingOnly bool, limit, offset int,
	) ([]models.BackfillEntity, error)
	// CountCoverage returns, per embeddable entity type, how many of a team's
	// entities exist (total) and how many have an embedding under modelID
	// (embedded), using the same "has an embedding for this model" predicate as the
	// missing-only backfill so the counts agree. An empty modelID reports 0 embedded
	// (nothing matches), so a team with no active provider reads as all-pending.
	CountCoverage(
		ctx context.Context, modelID, teamID string,
	) ([]models.EmbeddingCoverageCount, error)
}

// PromptGalleryRepository defines the interface for prompt gallery data access operations
type PromptGalleryRepository interface {
	GetCategories(ctx context.Context) ([]models.PromptGalleryCategory, error)
	List(ctx context.Context, filters PromptGalleryFilters) ([]models.PromptGalleryTemplate, int, error)
	GetByID(ctx context.Context, promptID string) (*models.PromptGalleryTemplate, error)
}

// PromptGalleryFilters represents filters for prompt gallery queries
type PromptGalleryFilters struct {
	Category string
	Search   string
	Tags     []string // Filter by tags (OR condition - matches any of the provided tags)
	Page     int
	Limit    int
}

// BackofficeRepository defines the interface for back office data access operations
type BackofficeRepository interface {
	GetUsageMetrics(ctx context.Context, fromDate, toDate *time.Time) ([]models.UsageMetricsRow, error)
	GetUserActivities(ctx context.Context) ([]models.UserActivityRow, error)
}

// AdminCountRange is an inclusive [Min, Max] bound on an aggregate count used
// by the admin list filters. A nil bound is open; the zero value filters nothing.
type AdminCountRange struct {
	Min *int64
	Max *int64
}

// AdminProjectFilters narrows and orders the instance-wide admin project
// listing. Nil pointer fields mean "no filter"; SortBy/SortOrder are allowlisted
// in the repository.
type AdminProjectFilters struct {
	Search *string
	TeamID *string
	// SharedInOrganizationID keeps the projects of this organization's teams,
	// without its personal workspaces (#1773).
	SharedInOrganizationID *string

	CreatedFrom *time.Time
	CreatedTo   *time.Time
	// OwnerEmail is a case-insensitive exact match on the project creator's
	// email (projects.user_id), not the owning team's owner.
	OwnerEmail *string

	// Inclusive count ranges over the five project-scoped types (#1143).
	PromptCount        AdminCountRange
	MemoryCount        AdminCountRange
	ArtifactCount      AdminCountRange
	BlueprintCount     AdminCountRange
	FeedItemCount      AdminCountRange
	TotalResourceCount AdminCountRange

	// Inclusive bounds on the most recent project-scoped resource creation;
	// a project with no resources never matches either bound.
	LastResourceCreatedFrom *time.Time
	LastResourceCreatedTo   *time.Time

	SortBy    string
	SortOrder string
	Page      int
	Limit     int
}

// AdminRepository defines instance-level administrative data access for the
// /api/v1/admin surface. Reads are instance-wide (unscoped), unlike the
// team/user-scoped repositories.
type AdminRepository interface {
	// GetInstanceCounts returns unscoped COUNT(*) totals for the top-level
	// entities (users, teams, prompts, artifacts, memories).
	GetInstanceCounts(ctx context.Context) (models.InstanceCounts, error)
	// CountTeamsWithSearchSettingsOverride returns how many teams store search
	// settings of their own (a team_search_settings row), in effect or not.
	// Unscoped, like GetInstanceCounts.
	CountTeamsWithSearchSettingsOverride(ctx context.Context) (int, error)
	// CountTeamsWithAISummarySettingsOverride returns how many teams store AI
	// summary settings of their own (a team_ai_summary_settings row).
	CountTeamsWithAISummarySettingsOverride(ctx context.Context) (int, error)
	// GetUserDetail returns one user with the organizations they are an active
	// member of, or (nil, nil) when no user with that id exists.
	GetUserDetail(ctx context.Context, id string) (*models.AdminUserDetail, error)
	// GetUserDetailByEmail is GetUserDetail for the user whose email is exactly
	// email, which the caller has normalised (models.NormalizeEmail). (nil, nil)
	// when no user has it.
	GetUserDetailByEmail(ctx context.Context, email string) (*models.AdminUserDetail, error)

	// GetExtendedCounts returns unscoped COUNT(*) totals for every top-level
	// entity (a superset of GetInstanceCounts).
	GetExtendedCounts(ctx context.Context) (models.AdminExtendedCounts, error)
	// GetEntityBreakdowns returns a GROUP BY per entity table that has a status
	// or type column, buckets ordered most frequent first.
	GetEntityBreakdowns(ctx context.Context) ([]models.AdminEntityBreakdown, error)
	// GetSystemHealth returns the database size plus per-table ESTIMATED row
	// counts (pg_stat_user_tables.n_live_tup, not an exact COUNT(*)).
	GetSystemHealth(ctx context.Context) (models.AdminSystemHealth, error)
	// GetGrowthSeries returns SPARSE (entity, bucket, count) rows for rows
	// created in [from, to); the caller pivots and gap-fills. granularity is
	// mapped to a date_trunc unit through an allowlist.
	GetGrowthSeries(
		ctx context.Context, from, to time.Time, granularity string,
	) ([]models.AdminGrowthCount, error)
	// GetSignInSeries returns SPARSE (bucket, count) rows of successful sign-ins
	// in [from, to); the caller gap-fills.
	GetSignInSeries(
		ctx context.Context, from, to time.Time, granularity string,
	) ([]models.AdminCountPoint, error)
	// GetAccessBySourceSeries returns SPARSE (bucket, source, count) rows in
	// [from, to); the caller gap-fills.
	GetAccessBySourceSeries(
		ctx context.Context, from, to time.Time, granularity string,
	) ([]models.AdminSourcePoint, error)
	// UpdateUserStatus sets a user's lifecycle status, reporting false when no
	// user with that id exists so the caller can 404 without a second query.
	UpdateUserStatus(ctx context.Context, id, status string) (bool, error)
	// UpdateUserName updates the only admin-editable user field. Reports false
	// when no user with that id exists or the account was deleted: a name must
	// not come back on a row that lost it. Identity fields are IdP-owned and are
	// deliberately not representable here.
	UpdateUserName(ctx context.Context, id, name string) (bool, error)
	// ListProjects returns a page of projects matching the filters with their team
	// and owner, plus the total count of the filtered set. filters.Page/Limit are
	// already clamped.
	ListProjects(
		ctx context.Context, filters AdminProjectFilters,
	) ([]models.AdminProjectListItem, int, error)
	// GetProjectDetail returns one project with its team, owner and per-type
	// resource counts, or (nil, nil) when no project with that id exists.
	GetProjectDetail(ctx context.Context, id string) (*models.AdminProjectDetail, error)

	// DeleteUserIfUnblocked ends a user's account. The user row stays, as
	// RetireAccount leaves it, so that what they created in shared teams stays
	// with a valid author. Besides what RetireAccount removes, their team
	// memberships and invitations go, their own activity list and agent runs
	// go, and each active organization membership is marked removed with a
	// 30-day purge_after so each organization's admins can transfer the frozen
	// private workspace before the workspace purge removes it (#1979).
	//
	// The shared teams they own do not end and do not stand in the way: as when
	// an organization removes a member, each passes to another member of its
	// organization, the longest-standing other owner with an active account, or
	// else the longest-standing such admin. The teams that changed owner are
	// returned per organization.
	//
	// Returns (handovers, true, nil) when deleted and (nil, false, nil) for an
	// unknown id. Refused, with nothing changed: ErrUserAlreadyDeleted for an
	// account that has ended before, ErrOnlyOrganizationOwner when an
	// organization would lose its only owner, and ErrNoOrganizationTeamOwner when
	// a team has nobody to pass to.
	DeleteUserIfUnblocked(ctx context.Context, id string) ([]models.AccountTeamHandover, bool, error)

	// ProjectTeamID returns a project's team; found is false for an unknown
	// project (#1145).
	ProjectTeamID(ctx context.Context, id string) (teamID string, found bool, err error)
	// GetProjectCreationSeries returns SPARSE (type, bucket, count) rows of the
	// resources created in a project in [from, to); the caller gap-fills.
	GetProjectCreationSeries(
		ctx context.Context, projectID string, from, to time.Time, granularity string,
	) ([]models.AdminGrowthCount, error)
	// GetProjectAccessBySourceSeries returns SPARSE (bucket, source, count) rows
	// of accesses to a project's current resources and to the project itself in
	// [from, to). teamID must be the project's own team.
	GetProjectAccessBySourceSeries(
		ctx context.Context, projectID, teamID string, from, to time.Time, granularity string,
	) ([]models.AdminSourcePoint, error)
}

// BlueprintRepository defines the interface for blueprint data access operations
type BlueprintRepository interface {
	Create(ctx context.Context, blueprint *models.Blueprint) error
	GetByID(ctx context.Context, userID, teamID, blueprintID string) (*models.Blueprint, error)
	// GetByIDCrossTeam searches for a blueprint across all user's teams
	GetByIDCrossTeam(ctx context.Context, userID, blueprintID string) (*models.Blueprint, error)
	GetByProjectIDAndSlug(ctx context.Context, userID, teamID, projectID, slug string) (*models.Blueprint, error)
	// GetByProjectIDAndPath resolves a blueprint by its canonical (project_id, path),
	// team-scoped by membership. Used by update-aware re-import (#341) to match a
	// source file to an existing blueprint before falling back to slug.
	GetByProjectIDAndPath(ctx context.Context, userID, teamID, projectID, path string) (*models.Blueprint, error)
	List(ctx context.Context, userID string, filters BlueprintFilters) ([]models.Blueprint, int, error)
	Update(ctx context.Context, blueprint *models.Blueprint) error
	// UpdateOnReimport refreshes an existing blueprint from a changed repo file:
	// content/raw/content_sha/metadata/title/description/path AND provenance
	// (source_*/imported_at). Unlike Update (which preserves provenance across a
	// user edit), re-import intentionally rewrites it (#341).
	UpdateOnReimport(ctx context.Context, blueprint *models.Blueprint) error
	// SetSourceRepositoryID records the GitHub repository id of an imported
	// blueprint that has none (#1962). It is no edit: the version and updated_at
	// stay, and an id that is already stored is never changed.
	SetSourceRepositoryID(ctx context.Context, teamID, blueprintID string, repositoryID int64) error
	Delete(ctx context.Context, userID, teamID, blueprintID string) error
	// GetStats covers the user's blueprints in one team. It returns a zero-valued
	// response — not an error — when there are none.
	GetStats(ctx context.Context, userID, teamID string) (*models.BlueprintStatsResponse, error)
	// GetNamesByIDsCrossTeam returns a map of blueprintID → title for the given IDs visible to userID,
	// searching across all the user's teams. Unknown or inaccessible IDs are omitted.
	GetNamesByIDsCrossTeam(ctx context.Context, userID string, ids []string) (map[string]string, error)
	// SetLock locks the blueprint for lockerID with the given comment. It is one
	// conditional UPDATE, so two concurrent calls cannot both succeed: the loser
	// gets ErrResourceAlreadyLocked and the winner's lock is untouched. A blueprint
	// that does not exist in the team returns ErrBlueprintNotFound. Tenancy-only (no
	// role predicate, decision D3); it changes neither updated_at nor version,
	// because locking is not an edit.
	SetLock(ctx context.Context, teamID, blueprintID, lockerID, comment string) error
	// ClearLock unlocks the blueprint. It returns ErrResourceNotLocked when the
	// blueprint carries no lock and ErrBlueprintNotFound when it does not exist in the
	// team. Like SetLock it is tenancy-only and leaves updated_at and version
	// alone.
	ClearLock(ctx context.Context, teamID, blueprintID string) error
}

// BlueprintFilters represents filters for blueprint queries
type BlueprintFilters struct {
	// Freshness narrows the list to stale resources when set to
	// postgres.FreshnessFilterStale (issue #735). Nil means no freshness
	// filtering, which must return exactly what it returned before the
	// filter existed.
	Freshness *string
	ProjectID *string
	Status    *string
	Type      *string
	Subtype   *string
	TeamID    string
	Search    string
	SortBy    string
	SortOrder string
	// MetadataFilter is the JSONB containment filter behind the `metadata`
	// query parameter: keys ANDed, values within a key ORed.
	MetadataFilter MetadataFilter
	// Labels narrows the list to resources carrying at least one of these
	// labels (issue #910); empty means no label filtering.
	Labels []string
	Page   int
	Limit  int

	// Locked narrows the list by lock state (issue #1286): true returns only
	// locked resources, false only unlocked ones. Nil means no lock filtering,
	// which must return exactly what it returned before the filter existed.
	Locked *bool
}

// UserPreferencesRepository defines the interface for user preferences data access operations
type UserPreferencesRepository interface {
	// GetByUserID returns (nil, nil) — not an error — when the user has no preferences row.
	GetByUserID(ctx context.Context, userID string) (*models.UserPreferences, error)
	// Upsert merges the typed preference keys into the stored document at the
	// top level, so keys the typed struct does not model (e.g. `admin`) survive.
	Upsert(ctx context.Context, prefs *models.UserPreferences) error
	// GetAdminSavedFilters returns the presets stored under
	// admin.saved_filters.<list> and the row version; (empty, 0, nil) when the
	// user has no preferences row.
	GetAdminSavedFilters(
		ctx context.Context, userID, list string,
	) ([]models.AdminSavedFilterPreset, int64, error)
	// ReplaceAdminSavedFilters replaces admin.saved_filters.<list> and nothing
	// else, returning the new version. expectedVersion 0 creates the row, seeded
	// with seed. A stale version returns ErrUserPreferencesVersionConflict.
	ReplaceAdminSavedFilters(
		ctx context.Context, userID, list string, presets []models.AdminSavedFilterPreset,
		seed models.Preferences, expectedVersion int64,
	) (int64, error)
}

// TeamSearchSettingsRepository defines the interface for per-team search
// ranking override data access operations.
//
// The override is whole-row: a team either has a complete profile stored or no
// row at all, in which case it inherits its organization's profile, or else the
// instance defaults.
type TeamSearchSettingsRepository interface {
	// Get returns (nil, nil) — not an error — when the team has no override
	// row, so callers can fall back to the inherited settings.
	Get(ctx context.Context, teamID string) (*models.TeamSearchSettings, error)
	Upsert(ctx context.Context, settings *models.TeamSearchSettings) error
	// Delete removes the team's override row. Deleting when no row exists is a
	// no-op, not an error.
	Delete(ctx context.Context, teamID string) error
}

// TeamAISummarySettingsRepository defines the interface for per-team AI summary
// override data access operations (#1071).
//
// The override is whole-row: a team either has a complete profile stored or no
// row at all, in which case it inherits its organization's profile, or else the
// instance defaults (instance_ai_summary_settings, or the built-in defaults
// when none is stored).
type TeamAISummarySettingsRepository interface {
	// Get returns (nil, nil) — not an error — when the team has no override
	// row, so callers can fall back to the inherited settings.
	Get(ctx context.Context, teamID string) (*models.TeamAISummarySettings, error)
	Upsert(ctx context.Context, settings *models.TeamAISummarySettings) error
	// Delete removes the team's override row. Deleting when no row exists is a
	// no-op, not an error.
	Delete(ctx context.Context, teamID string) error
}

// OrganizationSearchSettingsRepository stores the search ranking profile an
// organization's teams inherit (#1757): one complete row per organization, or none.
type OrganizationSearchSettingsRepository interface {
	// Get returns (nil, nil), not an error, when the organization has no row.
	Get(ctx context.Context, organizationID string) (*models.OrganizationSearchSettings, error)
	// Upsert replaces the whole row and sets the timestamps and Version.
	Upsert(ctx context.Context, settings *models.OrganizationSearchSettings) error
	// Delete is a no-op, not an error, when no row exists.
	Delete(ctx context.Context, organizationID string) error
}

// OrganizationAISummarySettingsRepository stores the AI summary profile an
// organization's teams inherit (#1757): one complete row per organization, or none.
type OrganizationAISummarySettingsRepository interface {
	// Get returns (nil, nil), not an error, when the organization has no row.
	Get(ctx context.Context, organizationID string) (*models.OrganizationAISummarySettings, error)
	// Upsert replaces the whole row and sets the timestamps and Version.
	Upsert(ctx context.Context, settings *models.OrganizationAISummarySettings) error
	// Delete is a no-op, not an error, when no row exists.
	Delete(ctx context.Context, organizationID string) error
}

// MetadataCatalogRepository enumerates the metadata keys and values in use
// across a team's artifacts, blueprints or memories (epic #519).
//
// Both lookups carry the same tenancy predicate as the corresponding list
// query, so the catalog can never surface a key or value that originates from
// a team the caller cannot read.
type MetadataCatalogRepository interface {
	// Keys returns the distinct metadata keys in ascending order.
	Keys(ctx context.Context, query MetadataCatalogQuery) (MetadataCatalogResult, error)
	// Values returns the distinct values stored under query.Key, in ascending
	// order, flattening array-valued metadata and skipping object-valued keys.
	Values(ctx context.Context, query MetadataCatalogQuery) (MetadataCatalogResult, error)
}

// ProjectRepository defines the interface for project data access operations
type ProjectRepository interface {
	Create(ctx context.Context, project *models.Project) error
	GetBySlug(ctx context.Context, teamID, userID, slug string) (*models.Project, error)
	GetByID(ctx context.Context, userID, projectID string) (*models.Project, error)
	GetByGitURL(ctx context.Context, teamID, userID, gitURL string) (*models.Project, error)
	List(ctx context.Context, userID string, filters ProjectListFilters) ([]models.Project, int, error)
	// SearchProjects returns projects matching a keyword query across every team
	// the user can access (as a member or via an intra-organization team share,
	// #1710) in active organizations — the query List cannot express, since it
	// requires a TeamID — optionally narrowed to one team. Same ranking ladder
	// and same score caveat as TeamRepository.SearchTeams; access is enforced
	// per row in the SQL, so a project in an unrelated team is unreachable on
	// every pass.
	SearchProjects(
		ctx context.Context, userID string, filters ProjectSearchFilters,
	) ([]models.ProjectSearchResult, error)
	Update(ctx context.Context, project *models.Project) error
	// Delete deletes the project with everything in it. It returns a
	// LockedResourcesError, and deletes nothing, while the project holds a locked
	// prompt, blueprint or artifact.
	Delete(ctx context.Context, teamID, userID, slug string) error
	CountByTeamID(ctx context.Context, teamID string) (int, error)
	// CountsByTeamIDs returns projectCount per team for the given team IDs in one
	// grouped query; teams with no projects are omitted, so a missing key is zero.
	// Tenancy-only by design — it counts by team_id and trusts the caller to pass
	// IDs the user may read.
	CountsByTeamIDs(ctx context.Context, teamIDs []string) (map[string]int, error)
	// ListByTeamID returns every project in the team, ordered by name. It is
	// tenancy-only by design: unlike List it takes no userID, because its
	// callers report on the team as a whole (membership having already been
	// established) and a per-user view would silently drop projects from a
	// team-wide total.
	ListByTeamID(ctx context.Context, teamID string) ([]models.Project, error)
	// ListLockedResourcesTx returns the locked prompts, blueprints and artifacts
	// of one project of the team, ordered by type then title and capped at
	// models.LockedResourceListLimit. Empty (never nil) when nothing in the
	// project is locked. Tenancy-only: team_id and project_id. It reads on tx,
	// for a caller that checks and then moves or deletes them in one transaction.
	ListLockedResourcesTx(
		ctx context.Context, tx *sql.Tx, teamID, projectID string,
	) ([]models.LockedResourceRef, error)
	// GetNamesByIDs returns a map of projectID → name for the given IDs owned by userID.
	// Unknown or inaccessible IDs are omitted from the result.
	GetNamesByIDs(ctx context.Context, userID string, ids []string) (map[string]string, error)
	// GetNameByIDForAudit returns the name of the project with the given id, or
	// "" when no such project exists. It is NOT membership-scoped and exists
	// only for the audit recorder's name snapshot (#1511), which is internal
	// bookkeeping read by instance admins, not a read on anyone's behalf. Do
	// not use it to serve a project to a user.
	GetNameByIDForAudit(ctx context.Context, projectID string) (string, error)
	// GetProjectStats returns resource counts (prompts, artifacts, blueprints, memories, feed_items)
	// for the project identified by teamID + slug. Returns ErrProjectNotFoundForRepo when the project
	// does not exist or is not accessible to userID.
	GetProjectStats(ctx context.Context, teamID, userID, projectSlug string) (*models.ProjectStatsResponse, error)
	// GetProjectResourceCreationMetrics returns sparse per-day creation counts per
	// resource type (prompts, artifacts, blueprints, memories) for the project
	// identified by teamID + slug, counting rows created at or after `since`. Days
	// with no creations are omitted (the caller zero-fills). Returns
	// ErrProjectNotFoundForRepo when the project does not exist or is inaccessible.
	GetProjectResourceCreationMetrics(
		ctx context.Context, teamID, userID, projectSlug string, since time.Time,
	) ([]models.ProjectResourceCreationCount, error)
	// ListGitURLToSlugByTeam returns a map of git_url → slug for every project in teamID
	// that has a non-empty git_url and is accessible to userID (team member).
	// Used to enrich the GitHub repositories list with the slug of any already-imported
	// project so the UI can link to the project instead of offering to import again.
	ListGitURLToSlugByTeam(ctx context.Context, teamID, userID string) (map[string]string, error)
}

// ProjectListFilters represents filters for project queries
// ProjectSearchFilters parameterizes ProjectRepository.SearchProjects. An empty
// TeamID means "every team the caller belongs to" — the cross-team search —
// rather than an error, which is the whole point of this path.
type ProjectSearchFilters struct {
	Query  string
	TeamID string
	// OrganizationID leaves out other organizations unless it is empty.
	OrganizationID string
	Limit          int
}

type ProjectListFilters struct {
	Search    string
	SortBy    string
	SortOrder string
	TeamID    string
	Page      int
	Limit     int
}

// WebhookEventRepository defines the interface for webhook event data access operations
type WebhookEventRepository interface {
	// IsProcessed checks if a webhook event has already been processed
	IsProcessed(ctx context.Context, eventID string) (bool, error)
	// MarkProcessed records a webhook event as processed
	MarkProcessed(ctx context.Context, eventID, eventType string, teamID *string) error
	// GetByEventID retrieves a webhook event by its event ID
	GetByEventID(ctx context.Context, eventID string) (*models.WebhookEvent, error)
}

// GitHubInstallationRepository defines the interface for GitHub installation data access operations
type GitHubInstallationRepository interface {
	Create(ctx context.Context, installation *models.GitHubInstallation) error
	GetByTeamID(ctx context.Context, teamID string) (*models.GitHubInstallation, error)
	// GetByOrganizationID returns the installation of an organization's App.
	GetByOrganizationID(ctx context.Context, organizationID string) (*models.GitHubInstallation, error)
	GetByInstallationID(ctx context.Context, installationID int64) (*models.GitHubInstallation, error)
	// GetByAppConfigAndInstallationID resolves an installation within ONE App.
	// installation_id is only unique per App since #477, so a webhook delivery
	// must be matched against the App it arrived for — otherwise a delivery for
	// team A could mutate team B's installation when the numeric ids collide.
	GetByAppConfigAndInstallationID(
		ctx context.Context, appConfigID string, installationID int64,
	) (*models.GitHubInstallation, error)
	Update(ctx context.Context, installation *models.GitHubInstallation) error
	// SetSuspended stores when GitHub suspended the installation, or nil when it is
	// active again. Like Delete it applies while the row still holds installationID.
	SetSuspended(ctx context.Context, id string, installationID int64, suspendedAt *time.Time) error
	// Delete removes the row with id while it still holds installationID. It
	// returns ErrGitHubInstallationNotFound when it does not.
	Delete(ctx context.Context, id string, installationID int64) error
}

// GitHubAppConfigRepository defines the data access operations for the GitHub App
// registration of a team (#477) or of an organization (#1759).
//
// Every method except GetByWebhookToken takes the owner and puts it in the WHERE
// clause: an under-scoped query here hands another owner's GitHub credentials
// out, so tenancy is enforced by construction rather than by the caller
// remembering to check. The repository stores whatever ciphertext it is handed
// and never encrypts or decrypts.
type GitHubAppConfigRepository interface {
	// Create inserts a config, filling ID/CreatedAt/UpdatedAt/Version on the
	// passed struct. Returns ErrGitHubAppConfigOwnerTaken when the owner already
	// has one, and ErrGitHubAppAlreadyRegistered when the App id is taken.
	Create(ctx context.Context, config *models.GitHubAppConfig) error
	// GetByTeamID returns the team's config, or ErrGitHubAppConfigNotFound.
	GetByTeamID(ctx context.Context, teamID string) (*models.GitHubAppConfig, error)
	// GetByOrganizationID returns the organization's config, or
	// ErrGitHubAppConfigNotFound.
	GetByOrganizationID(ctx context.Context, organizationID string) (*models.GitHubAppConfig, error)
	// GetByID returns the config only when it belongs to teamID; a foreign id
	// yields ErrGitHubAppConfigNotFound, never the row.
	GetByID(ctx context.Context, teamID, configID string) (*models.GitHubAppConfig, error)
	// Update applies an optimistic-locked update keyed on
	// (id, owner, version), refreshing UpdatedAt/Version on success. Returns
	// ErrGitHubAppConfigVersionConflict when the version is stale or the config
	// does not belong to its owner, and ErrGitHubAppAlreadyRegistered on an App-id
	// collision.
	Update(ctx context.Context, config *models.GitHubAppConfig) error
	// Delete removes the owner's config by id, cascading to its installations.
	// Returns ErrGitHubAppConfigNotFound when nothing matched.
	Delete(ctx context.Context, owner models.GitHubAppOwner, configID string) error
	// GetByWebhookToken resolves a config from the opaque token embedded in its
	// webhook URL. This is the ONE deliberately unscoped read: the public
	// webhook route has no owner context until this lookup supplies it. Returns
	// ErrGitHubAppConfigNotFound for an unknown token.
	GetByWebhookToken(ctx context.Context, token string) (*models.GitHubAppConfig, error)
	// MoveTeamAppToOrganization atomically transfers teamID's GitHub App config
	// and its connected installation (if any) to organizationID in one
	// transaction (#1998). Returns ErrGitHubAppConfigNotFound if teamID has no
	// App, and ErrGitHubAppConfigOwnerTaken if organizationID already owns one.
	MoveTeamAppToOrganization(
		ctx context.Context, teamID, organizationID string,
	) (*models.GitHubAppConfig, *models.GitHubInstallation, error)
	// ListMigrationAffectedProjects returns projects with a git_url on shared
	// teams (excluding excludeTeamID when non-empty) that have their own GitHub
	// App or installation, plus the total number of shared teams in
	// organizationID (#1998). Private workspaces are excluded.
	ListMigrationAffectedProjects(
		ctx context.Context, organizationID, excludeTeamID string,
	) ([]models.GitHubMigrationAffectedProject, int, error)
}

// TeamEmailProviderRepository defines the data access operations for a team's
// own outbound email provider (#501, epic #499).
//
// The table holds at most one row per team, so every method is keyed on teamID
// rather than a row id — there is no provider to address independently of its
// team, and an under-scoped query here would hand another team's mail
// credentials out. The repository stores whatever ciphertext it is handed and
// never encrypts or decrypts.
type TeamEmailProviderRepository interface {
	// GetByTeamID returns the team's provider, or ErrTeamEmailProviderNotFound
	// when the team has none — which means "inherits a provider", not "broken".
	GetByTeamID(ctx context.Context, teamID string) (*models.TeamEmailProvider, error)
	// Upsert creates or replaces the team's provider in one statement, keyed on
	// team_id, bumping Version and refreshing ID/CreatedAt/UpdatedAt on the
	// passed struct. Calling it twice for a team updates in place; it can never
	// produce a second row.
	Upsert(ctx context.Context, provider *models.TeamEmailProvider) error
	// Delete removes the team's provider, reverting it to the inherited
	// one. Returns ErrTeamEmailProviderNotFound when there was nothing to
	// delete.
	Delete(ctx context.Context, teamID string) error
	// RecordSendResult stamps the outcome of one send attempt: last_success_at
	// when sendErr is nil, otherwise last_error and last_error_at. It writes
	// only those health columns and deliberately does NOT bump Version, so it
	// can never clobber a concurrent configuration change. A success does not
	// clear the previous error — current health is derived by comparing the two
	// timestamps (see models.TeamEmailProvider.IsHealthy), which keeps the last
	// failure readable after recovery.
	RecordSendResult(ctx context.Context, teamID string, sendErr error, at time.Time) error
}

// OrganizationEmailProviderRepository stores the outbound email provider of an
// organization (#1758), at most one each. It stores the ciphertext it is given
// and never encrypts or decrypts.
type OrganizationEmailProviderRepository interface {
	// Get returns the organization's provider, or
	// ErrOrganizationEmailProviderNotFound when it uses the instance's.
	Get(ctx context.Context, organizationID string) (*models.OrganizationEmailProvider, error)
	// Upsert creates or replaces the provider and refreshes CreatedAt, UpdatedAt
	// and Version on the passed struct. It keeps the delivery health.
	Upsert(ctx context.Context, provider *models.OrganizationEmailProvider) error
	// Delete removes the provider. ErrOrganizationEmailProviderNotFound means
	// there was none.
	Delete(ctx context.Context, organizationID string) error
	// RecordSendResult stamps one send attempt, like
	// TeamEmailProviderRepository.RecordSendResult. A missing row is no error.
	RecordSendResult(ctx context.Context, organizationID string, sendErr error, at time.Time) error
}

// InstanceEmailProviderRepository defines the data access operations for the
// instance's own outbound email provider (#1186, epic #1185).
//
// The table is a database-enforced singleton, so no method takes a key: there is
// one row or none. The scope is the instance, so there are no team predicates,
// and the repository stores whatever ciphertext it is handed and never encrypts
// or decrypts.
type InstanceEmailProviderRepository interface {
	// Get returns the instance provider, or ErrInstanceEmailProviderNotFound
	// when none is stored.
	Get(ctx context.Context) (*models.InstanceEmailProvider, error)
	// Upsert creates or replaces the instance provider in one statement,
	// bumping Version and refreshing CreatedAt/UpdatedAt/Version on the passed
	// struct. It never touches the health columns, so reconfiguring keeps the
	// delivery history that explains why it was reconfigured.
	Upsert(ctx context.Context, provider *models.InstanceEmailProvider) error
	// InsertIfAbsent stores the provider only when no row exists (ON CONFLICT
	// DO NOTHING) and reports whether it did. An existing row is left
	// untouched, which makes it safe for several replicas booting at once.
	InsertIfAbsent(ctx context.Context, provider *models.InstanceEmailProvider) (inserted bool, err error)
	// Delete removes the instance provider. Returns
	// ErrInstanceEmailProviderNotFound when there was nothing to delete.
	Delete(ctx context.Context) error
	// RecordSuccess stamps last_success_at. Like RecordError it writes only the
	// health columns, never bumps Version, does not clear the previous error,
	// and is a silent no-op when no row exists.
	RecordSuccess(ctx context.Context, at time.Time) error
	// RecordError stamps last_error and last_error_at. See RecordSuccess.
	RecordError(ctx context.Context, sendErr error, at time.Time) error
}

// InstanceSettingsNoStoredVersion is the expectedVersion an instance settings
// UpsertAudited takes to mean "nothing is stored yet" (#1220): the write
// succeeds only while no row exists, which makes the first save a
// compare-and-set like every later one. Stored versions start at 1, so it can
// never name a row.
const InstanceSettingsNoStoredVersion int64 = 0

// InstanceSettingsVersionConflicts is the compare-and-set rule every instance
// settings UpsertAudited applies. expected is the caller's version; stored is
// the row's version as read under the lock (nil: no row). The three cases:
//
//   - nil: last-write-wins, never a conflict.
//   - InstanceSettingsNoStoredVersion: the caller expects no row, so a stored
//     one is a conflict.
//   - positive: must equal the stored version; no row stored is a conflict.
//
// A negative value names no state at all and always conflicts. In-memory test
// repositories call this too, so they cannot drift from the real rule.
func InstanceSettingsVersionConflicts(expected, stored *int64) bool {
	if expected == nil {
		return false
	}
	if *expected == InstanceSettingsNoStoredVersion {
		return stored != nil
	}
	return stored == nil || *stored != *expected
}

// InstanceSearchSettingsRepository defines the data access operations for the
// instance's search ranking defaults (#1197, epic #1196).
//
// The table is a database-enforced singleton, so no method takes a key: there is
// one row or none. The scope is the instance, so there are no team or role
// predicates; authorization is the caller's concern. Unlike
// TeamSearchSettingsRepository.Get, which returns (nil, nil) on a miss, Get
// here returns ErrInstanceSearchSettingsNotFound.
type InstanceSearchSettingsRepository interface {
	// Get returns the stored defaults, or ErrInstanceSearchSettingsNotFound
	// when none are stored.
	Get(ctx context.Context) (*models.InstanceSearchSettings, error)
	// Upsert creates or replaces the defaults in one statement, bumping
	// Version and refreshing CreatedAt/UpdatedAt/Version on the passed struct.
	Upsert(ctx context.Context, settings *models.InstanceSearchSettings) error
	// InsertIfAbsent stores the defaults only when no row exists (ON CONFLICT
	// DO NOTHING) and reports whether it did. An existing row is left
	// untouched, which makes it safe for several replicas booting at once.
	InsertIfAbsent(ctx context.Context, settings *models.InstanceSearchSettings) (inserted bool, err error)
	// Delete removes the stored defaults, reverting to the built-in ones. It
	// is a no-op, not an error, when no row exists.
	Delete(ctx context.Context) error
	// UpsertAudited is Upsert plus one instance_settings_audit entry, written
	// in the same transaction: the change and its audit record land together
	// or not at all. The transaction first takes a table-level write lock, so
	// concurrent audited writes are serialized even while no row exists; the
	// current row is then read and handed to audit as before (nil when none was
	// stored); after is settings as written. An audit error rolls the upsert
	// back.
	//
	// A non-nil expectedVersion makes the write a compare-and-set against the
	// row read under the lock: a positive value must equal the stored version
	// (no row stored is a mismatch), and InstanceSettingsNoStoredVersion
	// requires that no row is stored. Otherwise it returns
	// ErrInstanceSettingsVersionConflict and writes nothing. nil is
	// last-write-wins.
	UpsertAudited(
		ctx context.Context, settings *models.InstanceSearchSettings, expectedVersion *int64,
		audit InstanceSearchSettingsAuditFunc,
	) error
	// DeleteAudited is Delete plus one instance_settings_audit entry, in the
	// same transaction. It reports whether a row was deleted; when none was
	// stored it writes nothing and audit is not called.
	DeleteAudited(ctx context.Context, audit InstanceSearchSettingsAuditFunc) (deleted bool, err error)
	// InsertIfAbsentAudited is InsertIfAbsent plus one instance_settings_audit
	// entry (audit is called with before = nil), for the boot-time config.yaml
	// import (#1201). It is a locked transaction rather than ON CONFLICT DO
	// NOTHING because the audit entry must be atomic with the row: the table
	// lock serializes concurrent replicas, so exactly one of them writes the row
	// and its entry. It reports whether it wrote; with a row already stored it
	// writes nothing and audit is not called.
	InsertIfAbsentAudited(
		ctx context.Context, settings *models.InstanceSearchSettings, audit InstanceSearchSettingsAuditFunc,
	) (inserted bool, err error)
}

// InstanceSearchSettingsAuditFunc builds the audit entry for one change to the
// instance search defaults. before is the row read inside the change's
// transaction (nil when none was stored); after is the row as written (nil for a
// delete). Building the redacted snapshot is the caller's job; the repository
// only persists what it returns.
type InstanceSearchSettingsAuditFunc func(
	before, after *models.InstanceSearchSettings,
) (*models.InstanceSettingsAuditEntry, error)

// InstanceSiteInfoRepository defines the data access operations for the
// instance's company branding (#1353, epic #1352).
//
// It has the same singleton contract as InstanceSearchSettingsRepository: no
// method takes a key, there are no team or role predicates, and Get returns
// ErrInstanceSiteInfoNotFound on a miss. Every write is audited, and there is
// no insert-if-absent: these values have no config.yaml source to import.
type InstanceSiteInfoRepository interface {
	// Get returns the stored site info, or ErrInstanceSiteInfoNotFound when
	// none is stored.
	Get(ctx context.Context) (*models.InstanceSiteInfo, error)
	// UpsertAudited creates or replaces the site info and appends one
	// instance_settings_audit entry, in one transaction, bumping Version and
	// refreshing CreatedAt/UpdatedAt/Version on the passed struct. A
	// table-level write lock serializes audited writers; before is the row
	// read under it (nil when none was stored), and an audit error rolls the
	// upsert back.
	//
	// A non-nil expectedVersion makes the write a compare-and-set against the
	// row read under the lock, by the InstanceSettingsVersionConflicts rule;
	// a mismatch returns ErrInstanceSettingsVersionConflict and writes
	// nothing. nil is last-write-wins.
	UpsertAudited(
		ctx context.Context, info *models.InstanceSiteInfo, expectedVersion *int64,
		audit InstanceSiteInfoAuditFunc,
	) error
	// DeleteAudited removes the site info and appends one
	// instance_settings_audit entry, in one transaction. It reports whether a
	// row was deleted; when none was stored it writes nothing and audit is not
	// called.
	DeleteAudited(ctx context.Context, audit InstanceSiteInfoAuditFunc) (deleted bool, err error)
}

// InstanceSiteInfoAuditFunc builds the audit entry for one change to the
// instance site info. before is the row read inside the change's transaction
// (nil when none was stored); after is the row as written (nil for a delete).
type InstanceSiteInfoAuditFunc func(
	before, after *models.InstanceSiteInfo,
) (*models.InstanceSettingsAuditEntry, error)

// InstanceAuditSettingsRepository defines the data access operations for the
// instance's audit-log settings (#1512, epic #1510).
//
// It has the same singleton contract as InstanceSiteInfoRepository: no method
// takes a key, there are no team or role predicates, Get returns
// ErrInstanceAuditSettingsNotFound on a miss, and every write is audited.
type InstanceAuditSettingsRepository interface {
	// Get returns the stored settings, or ErrInstanceAuditSettingsNotFound
	// when none are stored.
	Get(ctx context.Context) (*models.InstanceAuditSettings, error)
	// UpsertAudited creates or replaces the settings and appends one
	// instance_settings_audit entry, in one transaction, bumping Version and
	// refreshing CreatedAt/UpdatedAt/Version on the passed struct. A
	// table-level write lock serializes audited writers; before is the row
	// read under it (nil when none was stored), and an audit error rolls the
	// upsert back.
	//
	// A non-nil expectedVersion makes the write a compare-and-set against the
	// row read under the lock, by the InstanceSettingsVersionConflicts rule;
	// a mismatch returns ErrInstanceSettingsVersionConflict and writes
	// nothing. nil is last-write-wins.
	UpsertAudited(
		ctx context.Context, settings *models.InstanceAuditSettings, expectedVersion *int64,
		audit InstanceAuditSettingsAuditFunc,
	) error
	// DeleteAudited removes the settings and appends one
	// instance_settings_audit entry, in one transaction. It reports whether a
	// row was deleted; when none was stored it writes nothing and audit is not
	// called.
	DeleteAudited(ctx context.Context, audit InstanceAuditSettingsAuditFunc) (deleted bool, err error)
	// TryPurgeLock attempts the non-blocking, session-scoped Postgres advisory
	// lock that lets only one replica run the audit retention purge at a
	// time. The lock lives on one pinned connection. When acquired is true
	// the caller holds it and MUST call release exactly once; when false
	// another session holds it and release is a no-op.
	TryPurgeLock(ctx context.Context) (acquired bool, release func() error, err error)
}

// InstanceAuditSettingsAuditFunc builds the audit entry for one change to the
// instance audit-log settings. before is the row read inside the change's
// transaction (nil when none was stored); after is the row as written (nil for
// a delete).
type InstanceAuditSettingsAuditFunc func(
	before, after *models.InstanceAuditSettings,
) (*models.InstanceSettingsAuditEntry, error)

// InstanceAISummarySettingsRepository defines the data access operations for
// the instance's AI summary defaults and budgets (#1197, epic #1196). It has
// the same singleton contract as InstanceSearchSettingsRepository. Unlike
// TeamAISummarySettingsRepository.Get, which returns (nil, nil) on a miss, Get
// here returns ErrInstanceAISummarySettingsNotFound.
type InstanceAISummarySettingsRepository interface {
	// Get returns the stored settings, or ErrInstanceAISummarySettingsNotFound
	// when none are stored.
	Get(ctx context.Context) (*models.InstanceAISummarySettings, error)
	// Upsert creates or replaces the settings in one statement, bumping
	// Version and refreshing CreatedAt/UpdatedAt/Version on the passed struct.
	Upsert(ctx context.Context, settings *models.InstanceAISummarySettings) error
	// InsertIfAbsent stores the settings only when no row exists (ON CONFLICT
	// DO NOTHING) and reports whether it did. An existing row is left
	// untouched.
	InsertIfAbsent(ctx context.Context, settings *models.InstanceAISummarySettings) (inserted bool, err error)
	// Delete removes the stored settings, reverting to the built-in ones. It
	// is a no-op, not an error, when no row exists.
	Delete(ctx context.Context) error
	// UpsertAudited is Upsert plus one instance_settings_audit entry, written
	// in the same transaction, with the same contract as
	// InstanceSearchSettingsRepository.UpsertAudited: a table-level write lock
	// serializes audited writers, before is the row read under it (nil when
	// none was stored), an audit error rolls the upsert back, and a non-nil
	// expectedVersion is compared under the lock, InstanceSettingsNoStoredVersion
	// included (ErrInstanceSettingsVersionConflict on a mismatch).
	UpsertAudited(
		ctx context.Context, settings *models.InstanceAISummarySettings, expectedVersion *int64,
		audit InstanceAISummarySettingsAuditFunc,
	) error
	// DeleteAudited is Delete plus one instance_settings_audit entry, in the
	// same transaction. It reports whether a row was deleted; when none was
	// stored it writes nothing and audit is not called.
	DeleteAudited(ctx context.Context, audit InstanceAISummarySettingsAuditFunc) (deleted bool, err error)
	// InsertIfAbsentAudited is InsertIfAbsent plus one instance_settings_audit
	// entry, in one locked transaction, with the same contract as
	// InstanceSearchSettingsRepository.InsertIfAbsentAudited (#1201).
	InsertIfAbsentAudited(
		ctx context.Context, settings *models.InstanceAISummarySettings, audit InstanceAISummarySettingsAuditFunc,
	) (inserted bool, err error)
}

// InstanceAISummarySettingsAuditFunc builds the audit entry for one change to
// the instance AI summary settings. before is the row read inside the change's
// transaction (nil when none was stored); after is the row as written (nil for
// a delete).
type InstanceAISummarySettingsAuditFunc func(
	before, after *models.InstanceAISummarySettings,
) (*models.InstanceSettingsAuditEntry, error)

// InstanceAuthProviderRepository defines the data access operations for the
// instance's DB-managed sign-in identity providers (#1231, epic #1230).
//
// The scope is the instance, so there are no team or role predicates. The
// repository stores whatever client-secret ciphertext it is handed and never
// encrypts, decrypts or returns plaintext.
//
// Every write runs in one transaction that serializes on the shared auth
// settings version row, appends one instance_settings_audit entry
// (models.InstanceSettingAuthProviders, client secret rendered only as
// changed/unchanged), and bumps the shared version: the change, its audit
// entry and the bump land together or not at all. A non-nil expectedVersion
// makes a write a compare-and-set against the shared version
// (ErrInstanceSettingsVersionConflict on a mismatch); nil is last-write-wins.
// actorUserID is recorded as the provider's updated_by and the audit actor; on
// every write, one naming no user returns ErrUserNotFound and writes nothing.
type InstanceAuthProviderRepository interface {
	// List returns every provider ordered by sort_order, then slug.
	List(ctx context.Context) ([]*models.InstanceAuthProvider, error)
	// Get returns one provider by id, or ErrInstanceAuthProviderNotFound.
	Get(ctx context.Context, id string) (*models.InstanceAuthProvider, error)
	// GetBySlug returns one provider by slug, or ErrInstanceAuthProviderNotFound.
	GetBySlug(ctx context.Context, slug string) (*models.InstanceAuthProvider, error)
	// Create stores a new provider and populates ID/CreatedAt/UpdatedAt on the
	// passed struct. A taken slug or a second google/github provider returns
	// ErrInstanceAuthProviderConflict.
	Create(ctx context.Context, provider *models.InstanceAuthProvider, actorUserID *string, expectedVersion *int64) error
	// Update replaces the mutable fields (display name, enabled, sort order,
	// client id, client secret ciphertext, issuer URL) of the provider with
	// provider.ID. Slug and type are immutable and never written. Returns
	// ErrInstanceAuthProviderNotFound when no such provider exists.
	Update(ctx context.Context, provider *models.InstanceAuthProvider, actorUserID *string, expectedVersion *int64) error
	// Delete removes the provider with id. Returns
	// ErrInstanceAuthProviderNotFound when no such provider exists.
	Delete(ctx context.Context, id string, actorUserID *string, expectedVersion *int64) error
	// InsertIfEmpty stores providers for the boot-time config.yaml import
	// (#1232) only when no provider is stored at all, and reports whether it
	// did. The set is all-or-nothing: every provider, one import audit entry
	// each (no actor), and a single version bump land in one transaction, so a
	// crash or a rejected row can never leave a partial set that a later boot
	// would refuse to complete. Concurrent callers serialize on the version lock
	// and only the first inserts. An empty set writes nothing.
	InsertIfEmpty(ctx context.Context, providers []*models.InstanceAuthProvider) (inserted bool, err error)
}

// InstanceAuthAllowlistRepository defines the data access operations for the
// instance's sign-in access allowlist (#1231). The table is a
// database-enforced singleton. No row stored, and a stored row with both lists
// empty, both mean open access (models.InstanceAuthAllowlist.IsOpenAccess).
//
// Every write appends one instance_settings_audit entry
// (models.InstanceSettingAuthAllowlist) and bumps the shared auth settings
// version in the same transaction.
type InstanceAuthAllowlistRepository interface {
	// Get returns the stored allowlist, or ErrInstanceAuthAllowlistNotFound
	// when none is stored.
	Get(ctx context.Context) (*models.InstanceAuthAllowlist, error)
	// UpsertAudited creates or replaces the allowlist (an actorUserID naming no
	// user returns ErrUserNotFound), refreshing
	// CreatedAt/UpdatedAt/Version on the passed struct. A non-nil
	// expectedVersion is compared with the allowlist row's own version under
	// the lock: a positive value must equal it (no row stored is a mismatch),
	// and InstanceSettingsNoStoredVersion requires that no row is stored.
	// Otherwise it returns ErrInstanceSettingsVersionConflict and writes
	// nothing.
	UpsertAudited(
		ctx context.Context, allowlist *models.InstanceAuthAllowlist, actorUserID *string, expectedVersion *int64,
	) error
	// DeleteAudited removes the allowlist, reverting to open access, and
	// reports whether a row was deleted. With none stored it writes nothing.
	// An actorUserID naming no user returns ErrUserNotFound.
	DeleteAudited(ctx context.Context, actorUserID *string) (deleted bool, err error)
	// InsertIfAbsent stores the allowlist for the boot-time config.yaml import
	// (audited as an import with no actor) only when none is stored, and
	// reports whether it did.
	InsertIfAbsent(ctx context.Context, allowlist *models.InstanceAuthAllowlist) (inserted bool, err error)
	// CountUsersOutside counts the active (non-suspended) users a candidate
	// allowlist of normalized domains and emails would not admit, and returns
	// up to sampleLimit of their emails in alphabetical order. Users whose
	// email is in exemptEmails (normalized) are never counted. It reads the
	// users table only and stores nothing.
	CountUsersOutside(
		ctx context.Context, domains, emails, exemptEmails []string, sampleLimit int,
	) (count int, sample []string, err error)
	// CountUsersOutsideByOrganization counts the active (non-suspended,
	// non-retired) users a candidate allowlist would not admit and groups
	// active organization memberships among them by organization (#1969). It
	// returns no email addresses and stores nothing.
	CountUsersOutsideByOrganization(
		ctx context.Context, domains, emails, exemptEmails []string,
	) (total int, byOrg []models.AllowlistOrganizationImpact, err error)
}

// InstanceAuthPolicyRepository stores the instance authentication policy
// (#1429): the password login switch and the registration mode. The table is a
// database-enforced singleton. No row stored means the default policy
// (models.DefaultInstanceAuthPolicy).
//
// Every write appends one instance_settings_audit entry
// (models.InstanceSettingAuthPolicy) and bumps the shared auth settings version
// in the same transaction.
type InstanceAuthPolicyRepository interface {
	// Get returns the stored policy, or ErrInstanceAuthPolicyNotFound when none
	// is stored.
	Get(ctx context.Context) (*models.InstanceAuthPolicy, error)
	// UpsertAudited creates or replaces the policy (an actorUserID naming no
	// user returns ErrUserNotFound), refreshing CreatedAt/UpdatedAt/Version on
	// the passed struct. A non-nil expectedVersion is compared with the policy
	// row's own version under the lock: a positive value must equal it (no row
	// stored is a mismatch), and InstanceSettingsNoStoredVersion requires that
	// no row is stored. Otherwise it returns ErrInstanceSettingsVersionConflict
	// and writes nothing.
	UpsertAudited(
		ctx context.Context, policy *models.InstanceAuthPolicy, actorUserID *string, expectedVersion *int64,
	) error
}

// UserCredentialRepository stores users' password credentials (#1431): the
// argon2id hash and the per-account sign-in throttle. It never sees a password,
// only hashes made by internal/auth/password.
type UserCredentialRepository interface {
	// Get returns the user's credential, or ErrUserCredentialNotFound when the
	// user has no password.
	Get(ctx context.Context, userID string) (*models.UserCredential, error)
	// Upsert sets the user's password hash, creating the credential when there
	// is none. It is a fresh start for the credential: the failure count, any
	// lock and a disabled mark are cleared. An unknown user returns
	// ErrUserNotFound.
	Upsert(ctx context.Context, userID, passwordHash string) error
	// ReplaceUnlessDisabled is Upsert for the owner's own change: it stores
	// the hash the same way, except that a password an administrator disabled
	// is left untouched and ErrUserCredentialDisabled is returned. The check
	// and the write are one statement, so a disable that lands while the owner
	// is changing the password is never undone by that change.
	ReplaceUnlessDisabled(ctx context.Context, userID, passwordHash string) error
	// UpdateHash replaces the hash, and nothing else, only while the stored
	// hash still equals currentHash. It is for re-hashing a password that was
	// just verified against currentHash under newer parameters, so it must not
	// touch the throttle, and it must not overwrite a password that was changed
	// in the meantime: it reports false, and writes nothing, when the stored
	// hash is no longer currentHash or the user has no credential.
	UpdateHash(ctx context.Context, userID, currentHash, newHash string) (updated bool, err error)
	// BeginAttempt admits one sign-in attempt and counts it BEFORE the password
	// is checked. In one statement it refuses a credential that is disabled
	// (ErrUserCredentialDisabled) or whose lock is still running at now
	// (ErrUserCredentialLocked); both are ErrUserCredentialUnavailable and write
	// nothing. Otherwise it increments the failure count, locks the
	// credential from the lockout's threshold on (until now plus the lock the
	// schedule gives for the new count) and returns the credential as stored.
	//
	// Counting first is what makes the throttle hold under concurrency: of any
	// number of attempts arriving together, only as many as the schedule allows
	// are admitted, because each admission is serialized on the row and the
	// ones after the threshold find the lock already set. A caller whose
	// password turns out to be correct undoes the count with RecordSuccess.
	//
	// A user with no credential returns ErrUserCredentialNotFound.
	BeginAttempt(
		ctx context.Context, userID string, now time.Time, lockout models.PasswordLockout,
	) (*models.UserCredential, error)
	// RecordSuccess clears the failure count and any lock after a successful
	// sign-in. A user with no credential is not an error.
	RecordSuccess(ctx context.Context, userID string) error
	// Delete removes the user's credential and reports whether there was one.
	Delete(ctx context.Context, userID string) (deleted bool, err error)
	// CountUsableForAdmins counts the instance admins who could sign in with a
	// password if password login is on (#1438): accounts that are not
	// suspended, whose credential is not disabled, and that are an instance
	// admin either by rootEmails (the lower-case auth.instance_admins
	// addresses) or by a stored grant. A lock from failed attempts does not
	// count against an account: it ends by itself.
	CountUsableForAdmins(ctx context.Context, rootEmails []string) (int, error)
	// CountPasswordOnly counts the accounts whose only sign-in method is a
	// password: a credential, and no identity from an identity provider. The
	// dev-login identity is not a method outside local development and is
	// ignored.
	CountPasswordOnly(ctx context.Context) (int, error)
}

// AccountLinkCompletion is what completing a one-time account link stores.
type AccountLinkCompletion struct {
	// TokenHash identifies the link.
	TokenHash []byte
	// Now is the time the link must still be live at, and the time recorded.
	Now time.Time
	// PasswordHash is the encoded hash of the new password, made by
	// internal/auth/password. The repository never sees the password.
	PasswordHash string
	// Name is the display name to set; empty leaves the name as it is.
	Name string
}

// CompletedAccountLink is the result of AccountTokenRepository.Complete: the
// consumed link and the user fields the completion changed, as stored.
type CompletedAccountLink struct {
	Token           *models.AccountToken
	SessionEpoch    int64
	Name            string
	EmailVerifiedAt *time.Time
	UpdatedAt       time.Time
	Version         int64
}

// ClearedAccountClaim is the result of AccountTokenRepository.ClearForClaim.
type ClearedAccountClaim struct {
	// Links is how many one-time links were deleted.
	Links int64
	// HadPassword reports whether a password was deleted.
	HadPassword bool
	// SessionEpoch is the user's session epoch after the bump.
	SessionEpoch int64
}

// DisabledAccountPassword is the result of AccountTokenRepository
// .DisablePassword.
type DisabledAccountPassword struct {
	// HadPassword reports whether there was a password to disable.
	HadPassword bool
	// Links is how many live one-time links were deleted.
	Links int64
	// SessionEpoch is the user's session epoch after the bump.
	SessionEpoch int64
}

// AccountTokenRepository stores one-time account links (#1432) by the SHA-256
// of their token. It never sees a token.
type AccountTokenRepository interface {
	// Replace stores token as the user's one live link of its purpose AND
	// delivery: in one transaction it deletes the user's previous live link of
	// that purpose and delivery, if any, and inserts token, filling its ID and
	// CreatedAt. An unknown user returns ErrUserNotFound.
	//
	// A token with CreatedBy set (an administrator's link) deletes every live
	// link of its purpose instead, whatever the delivery (#1490), so a link an
	// administrator re-issues always ends the earlier ones. The owner's own
	// request (no CreatedBy) leaves a link of the other delivery alone.
	//
	// With a positive unlessIssuedWithin it first checks, in the same
	// transaction and under the user's lock, whether the live link it would
	// replace was issued less than that long ago; if so it changes nothing
	// and returns ErrAccountTokenTooRecent. That is how a caller spaces out
	// the links it emails: of any number of simultaneous requests, one is
	// stored and the rest are refused. The age is measured on the database's
	// clock.
	//
	// A link with no CreatedBy (a forgot-password request, or one an organization
	// administrator asked for, #1772)
	// for a user whose password an administrator disabled is refused with
	// ErrUserCredentialDisabled, under the same lock: completing it would lift
	// the administrator's mark.
	Replace(ctx context.Context, token *models.AccountToken, unlessIssuedWithin time.Duration) error
	// GetLive returns the link with this token hash when it can still be
	// completed at now, or ErrAccountTokenNotFound: unknown, expired and
	// consumed are one answer.
	GetLive(ctx context.Context, tokenHash []byte, now time.Time) (*models.AccountToken, error)
	// Complete completes the link with this token hash in ONE transaction: it
	// marks the link consumed, deletes every other live link of the same user
	// (whatever its purpose or delivery), stores the password hash as the
	// user's credential, ends the user's sessions by bumping the session epoch,
	// marks the email verified when the link was emailed and it was not
	// verified yet, and sets the display name when one is given. Either all of
	// it is stored or none of it.
	//
	// It matches only a link still live at Now; anything else, including a
	// link whose user was deleted, is ErrAccountTokenNotFound and writes
	// nothing. It holds the user's sign-in method lock throughout, so it cannot
	// interleave with ClearForClaim, with Replace, or with another completion
	// for the same user: of any number of requests completing links of one
	// user, the same link or different ones, exactly one succeeds.
	Complete(ctx context.Context, completion AccountLinkCompletion) (*CompletedAccountLink, error)
	// ClearForClaim removes, in one transaction under the same lock, what the
	// holder of a one-time link could have set up on an account that a verified
	// sign-in is about to claim: every link of the user, the user's password,
	// and (by bumping the session epoch) every session. It is idempotent. An
	// unknown user returns ErrUserNotFound.
	//
	// It decides under that lock whether the account can still be claimed: an
	// account whose email is verified or that has a sign-in identity returns
	// ErrAccountNoLongerClaimable and nothing is deleted.
	ClearForClaim(ctx context.Context, userID string) (*ClearedAccountClaim, error)
	// DisablePassword is an administrator's "invalidate now" (#1436): in one
	// transaction under the same lock it marks the user's password disabled
	// (when there is one and it is not already), deletes every live link of
	// the user and ends every session by bumping the session epoch. Completing
	// a link issued afterwards stores a new password and clears the mark. An
	// unknown user returns ErrUserNotFound.
	DisablePassword(ctx context.Context, userID string) (*DisabledAccountPassword, error)
	// Delete removes the link with this token hash, live or not, and reports
	// whether there was one. It is for withdrawing a link that could not be
	// delivered.
	Delete(ctx context.Context, tokenHash []byte) (deleted bool, err error)
	// DeleteDead deletes every link that is consumed or expired at now and
	// returns how many it removed.
	DeleteDead(ctx context.Context, now time.Time) (int64, error)
}

// InstanceAuthSettingsVersionRepository reads the shared change counter every
// provider and allowlist write bumps (#1231). It is the cheap cache key of the
// provider and allowlist resolvers.
type InstanceAuthSettingsVersionRepository interface {
	// Get returns the current version.
	Get(ctx context.Context) (int64, error)
}

// InstanceAuthSetupRepository defines the data access operations for the
// first-run authentication setup state (#1236). The table is a
// database-enforced singleton holding the setup token's hash, never the token.
//
// Every write appends one instance_settings_audit entry
// (models.InstanceSettingAuthSetup) in the same transaction, and writers are
// serialized on a table lock, so concurrent replicas agree on one token. Setup
// state is not part of the provider or allowlist caches, so no write bumps the
// shared auth settings version.
type InstanceAuthSetupRepository interface {
	// Get returns the stored setup state, or ErrInstanceAuthSetupNotFound when
	// no token was ever issued.
	Get(ctx context.Context) (*models.InstanceAuthSetup, error)
	// MintIfAbsentOrExpired stores tokenHash, expiring at expiresAt, unless the
	// row already holds a token that is still exchangeable at now (stored, not
	// consumed, not expired). It returns the row as stored after the call and
	// whether tokenHash was the one stored. Of several concurrent callers
	// exactly one mints; the rest see its row with minted = false, which is
	// what keeps a second replica from invalidating the first one's token.
	MintIfAbsentOrExpired(
		ctx context.Context, tokenHash []byte, expiresAt, now time.Time,
	) (setup *models.InstanceAuthSetup, minted bool, err error)
	// ForceMint stores tokenHash unconditionally, replacing any outstanding
	// token, marks the setup re-armed and clears a previous consumption. Every
	// setup session issued before it stops validating.
	ForceMint(ctx context.Context, tokenHash []byte, expiresAt time.Time) (*models.InstanceAuthSetup, error)
	// MintReplacing stores tokenHash unconditionally, like ForceMint, but does
	// not re-arm: the setup state keeps whatever re-armed flag it had. It is the
	// recovery-mode boot mint (#1237), where setup mode must end when the flag
	// is removed rather than outlive it. Every setup session issued before it
	// stops validating.
	MintReplacing(ctx context.Context, tokenHash []byte, expiresAt time.Time) (*models.InstanceAuthSetup, error)
	// Consume ends setup on behalf of userID: it drops the token hash, records
	// the consumption, clears the re-armed flag and invalidates every
	// outstanding setup session. It reports false, writing nothing, when there
	// is no row or it is already consumed. An unknown userID returns
	// ErrUserNotFound.
	Consume(ctx context.Context, userID string) (bool, error)
}

// InstanceAdminRepository defines the data access operations for DB-granted
// instance admins (#1231). Grants and revokes are audited
// (models.InstanceSettingInstanceAdmins) in the same transaction; they do not
// bump the auth settings version, because admins are resolved per request by
// user id and no provider or allowlist cache depends on them.
type InstanceAdminRepository interface {
	// List returns every grant, oldest first.
	List(ctx context.Context) ([]*models.InstanceAdminGrant, error)
	// IsGranted reports whether userID holds a DB grant.
	IsGranted(ctx context.Context, userID string) (bool, error)
	// Grant makes userID an instance admin and reports whether it was newly
	// granted. Granting an existing admin is a no-op that writes no audit entry.
	// Returns ErrUserNotFound when userID (or grantedBy) names no user.
	Grant(ctx context.Context, userID string, grantedBy *string) (granted bool, err error)
	// Revoke removes userID's grant. Returns ErrInstanceAdminNotFound when the
	// user holds none, and ErrUserNotFound when actorUserID names no user.
	Revoke(ctx context.Context, userID string, actorUserID *string) error
}

// InstanceProviderAdminRepository defines the data access operations for
// provider-sourced instance admins (#1644): one row per (user, provider) whose
// last sign-in or session refresh (#1648) through the provider matched its
// role mapping. Only the role mapping writes it. Rows of a disabled provider, or of one whose mapping was
// cleared, are kept but every read below leaves them out: they grant nothing.
type InstanceProviderAdminRepository interface {
	// Upsert records userID as an admin of providerID with the matched value
	// and reports whether the row is new (false when it was refreshed).
	Upsert(ctx context.Context, userID, providerID, matchedValue string) (inserted bool, err error)
	// Delete removes userID's row of providerID and reports whether one existed.
	Delete(ctx context.Context, userID, providerID string) (deleted bool, err error)
	// DeleteByProvider removes every row of providerID and returns the user ids
	// it removed.
	DeleteByProvider(ctx context.Context, providerID string) ([]string, error)
	// UserIDsByProvider returns the user ids of every row of providerID, live
	// or not: the rows a delete of the provider will cascade to.
	UserIDsByProvider(ctx context.Context, providerID string) ([]string, error)
	// IsProviderAdmin reports whether userID holds a row of an enabled, mapped
	// provider.
	IsProviderAdmin(ctx context.Context, userID string) (bool, error)
	// List returns every row of an enabled, mapped provider, with its slug.
	List(ctx context.Context) ([]*models.InstanceProviderAdmin, error)
	// ListByUser returns userID's rows of the enabled, mapped providers.
	ListByUser(ctx context.Context, userID string) ([]*models.InstanceProviderAdmin, error)
}

// FeedRepository defines the interface for feed data access operations
type FeedRepository interface {
	Create(ctx context.Context, feed *models.Feed) error
	GetByID(ctx context.Context, userID, teamID, feedID string) (*models.Feed, error)
	List(ctx context.Context, userID string, filters FeedFilters) ([]models.Feed, int, error)
	// ListWithLastPost returns feeds enriched with the MAX(posted_at) of their feed items.
	// It is used exclusively by the MCP list-feeds tool to avoid N+1 queries.
	ListWithLastPost(ctx context.Context, userID string, filters FeedFilters) ([]models.FeedWithLastPost, error)
	Update(ctx context.Context, feed *models.Feed) error
	Delete(ctx context.Context, userID, teamID, feedID string) error
	// CountAll counts all feeds accessible to the user across all their teams.
	CountAll(ctx context.Context, userID string) (int, error)
}

// FeedFilters represents filters for feed queries
type FeedFilters struct {
	TeamID string
	Search string
	Page   int
	Limit  int
}

// FeedItemRepository defines the interface for feed item data access operations
type FeedItemRepository interface {
	Create(ctx context.Context, item *models.FeedItem) error
	GetByID(ctx context.Context, userID, teamID, itemID string) (*models.FeedItem, error)
	// GetByIDForPoster retrieves a feed item by ID scoped to the posting user
	// (posted_by_user_id). It mirrors how the embedding pipeline keys feed item
	// embeddings, so it is used to validate embedding payloads for the poster.
	GetByIDForPoster(ctx context.Context, posterUserID, itemID string) (*models.FeedItem, error)
	List(ctx context.Context, userID string, filters FeedItemFilters) ([]models.FeedItem, int, error)
	Archive(ctx context.Context, userID, teamID, itemID string) error
	Unarchive(ctx context.Context, userID, teamID, itemID string) error
	Delete(ctx context.Context, userID, teamID, itemID string) error
	// CountAll counts all feed items (including archived) accessible to the user across all their teams.
	CountAll(ctx context.Context, userID string) (int, error)
}

// FeedItemReplyPoster identifies a reply and the user who posted it. It is used to
// remove each reply's embedding row (keyed by its poster) when a feed item is
// hard-deleted, since the DB cascade removes the reply rows but not their embeddings.
type FeedItemReplyPoster struct {
	ReplyID        string
	PostedByUserID string
}

// FeedItemFilters represents filters for feed item queries
type FeedItemFilters struct {
	TeamID          string
	FeedID          *string
	ProjectID       *string
	AIAssistantName *string
	Archived        *bool // nil = default (active only), true = archived only, false = active only
	Search          string
	Page            int
	Limit           int
}

// FeedItemReplyRepository defines the interface for feed item reply data access operations
type FeedItemReplyRepository interface {
	CreateReply(ctx context.Context, reply *models.FeedItemReply) (*models.FeedItemReply, error)
	GetReply(ctx context.Context, userID, teamID, replyID string) (*models.FeedItemReply, error)
	// GetReplyForPoster retrieves a reply by ID scoped to the posting user
	// (posted_by_user_id). It mirrors how the embedding pipeline keys reply
	// embeddings, so it is used to validate embedding payloads for the poster.
	GetReplyForPoster(ctx context.Context, posterUserID, replyID string) (*models.FeedItemReply, error)
	ListReplies(ctx context.Context, teamID, feedItemID string, page, limit int) ([]models.FeedItemReply, int, error)
	// ListReplyPostersByItemID returns the (reply_id, posted_by_user_id) pairs for every
	// reply on feedItemID, scoped to teamID. Used to clean up each reply's embedding row
	// (keyed by its poster) before a feed item is hard-deleted.
	ListReplyPostersByItemID(ctx context.Context, teamID, feedItemID string) ([]FeedItemReplyPoster, error)
	CountRepliesByItemIDs(ctx context.Context, teamID string, itemIDs []string) (map[string]int, error)
	// CountAll counts all feed item replies accessible to the user across all their teams.
	CountAll(ctx context.Context, userID string) (int, error)
}

// NotificationListFilters controls pagination and filtering for notification queries
type NotificationListFilters struct {
	UnreadOnly bool
	// OrganizationID limits the list to notifications of that organization's
	// teams; nil is no limit.
	OrganizationID *string
	Limit          int
	Offset         int
}

// NotificationRepository defines the interface for notification data access operations
type NotificationRepository interface {
	// Insert persists a notification. When DedupeKey is set the INSERT uses
	// ON CONFLICT (recipient_user_id, dedupe_key) DO NOTHING so a second call
	// with the same key returns nil without inserting a duplicate row.
	Insert(ctx context.Context, n *models.Notification) error
	ListForUser(ctx context.Context, userID string, f NotificationListFilters) ([]*models.Notification, error)
	// GetByIDsForUser returns the notifications matching ids that belong to userID.
	// The recipient_user_id filter is defence-in-depth: it ensures a future bug that
	// enqueues user B's notification ID for user A cannot leak B's content to A's digest.
	GetByIDsForUser(ctx context.Context, userID string, ids []string) ([]*models.Notification, error)
	// GetUnreadCount, MarkRead and MarkAllRead cover the notifications of one
	// organization's teams, or all of the user's when organizationID is nil.
	GetUnreadCount(ctx context.Context, userID string, organizationID *string) (int, error)
	MarkRead(ctx context.Context, userID, notifID string, organizationID *string) error
	MarkAllRead(ctx context.Context, userID string, organizationID *string) error
	DeleteOlderThan(ctx context.Context, before time.Time) (int64, error)
}

// NotificationDeliveryRepository defines the interface for notification delivery records
type NotificationDeliveryRepository interface {
	Insert(ctx context.Context, d *models.NotificationDelivery) error
}

// NotificationDigestQueueRepository defines the interface for the digest delivery queue
type NotificationDigestQueueRepository interface {
	Enqueue(ctx context.Context, userID, notifID string, scheduledFor time.Time) error
	// FetchPending returns all rows whose scheduled_for is before the given time and sent_at is NULL.
	FetchPending(ctx context.Context, before time.Time) ([]*models.NotificationDigestQueueRow, error)
	// MarkSent sets sent_at = sentAt for the given row IDs that have not yet been marked sent.
	// Passing an explicit sentAt makes the operation deterministic and testable.
	// The WHERE clause guards against overwriting an already-set sent_at in a race.
	MarkSent(ctx context.Context, ids []string, sentAt time.Time) error
	// TryAdvisoryLock attempts to acquire a session-level PostgreSQL advisory lock
	// identified by key. Returns (true, nil) when acquired, (false, nil) when already
	// held by another session (caller should skip the job gracefully), or (false, err)
	// on a database error. Call ReleaseAdvisoryLock when the critical section is done.
	TryAdvisoryLock(ctx context.Context, key int64) (bool, error)
	// ReleaseAdvisoryLock releases a previously acquired session-level advisory lock.
	ReleaseAdvisoryLock(ctx context.Context, key int64) error
}

// AttachmentRepository persists generic, polymorphic file-attachment metadata
// keyed by (owner_type, owner_id). The binary itself lives in object storage;
// this repository owns only the metadata rows. owner_id has no DB foreign key
// (it is polymorphic, cf. embeddings), so owner cleanup is performed in app code.
type AttachmentRepository interface {
	// Create inserts an attachment row, populating its ID and CreatedAt from the
	// persisted row on return.
	Create(ctx context.Context, attachment *models.Attachment) error
	// GetByID returns the attachment with the given id scoped to (ownerType,
	// ownerID); it returns ErrAttachmentNotFound when no such row exists so a
	// caller cannot reach another owner's attachment by id.
	GetByID(ctx context.Context, ownerType, ownerID, id string) (*models.Attachment, error)
	// GetByIDInTeam returns the attachment with the given id scoped to teamID
	// only (its owner is read from the stored row). Used by the universal
	// attachments endpoint, where item operations are keyed by the attachment's
	// own id and the caller does not supply the owner. Returns
	// ErrAttachmentNotFound when no such row exists in the team.
	GetByIDInTeam(ctx context.Context, teamID, id string) (*models.Attachment, error)
	// ListByOwner returns all attachments for (ownerType, ownerID), newest first.
	ListByOwner(ctx context.Context, ownerType, ownerID string) ([]models.Attachment, error)
	// SumSizeByOwner returns the total size_bytes of all attachments for
	// (ownerType, ownerID), used to enforce the per-owner cumulative size limit.
	SumSizeByOwner(ctx context.Context, ownerType, ownerID string) (int64, error)
	// Delete removes the attachment with the given id scoped to (ownerType,
	// ownerID); it returns ErrAttachmentNotFound when no row was deleted.
	Delete(ctx context.Context, ownerType, ownerID, id string) error
	// DeleteByOwner removes every attachment for (ownerType, ownerID) and returns
	// the deleted rows so the caller can delete the corresponding objects from
	// storage.
	DeleteByOwner(ctx context.Context, ownerType, ownerID string) ([]models.Attachment, error)
}

// CommentRepository persists team-visible resource comments, keyed by the
// polymorphic (resource_type, resource_id) pair. resource_id has no DB foreign
// key (it spans four resource tables), so a resource's comments are removed in
// app code (DeleteByResource) when the resource is deleted. Every query is
// scoped by team_id (tenancy only, no role predicates — decision D3); the
// own-vs-any and author-only decisions live in the service layer.
type CommentRepository interface {
	// Create inserts a comment row, populating its ID, CreatedAt and UpdatedAt
	// from the persisted row on return.
	Create(ctx context.Context, comment *models.Comment) error
	// GetByID returns the comment with the given id scoped to teamID; it returns
	// ErrCommentNotFound when no such row exists in the team.
	GetByID(ctx context.Context, teamID, id string) (*models.Comment, error)
	// ListByResource returns a page of comments for (resourceType, resourceID)
	// within teamID, newest-first, together with the total count.
	ListByResource(
		ctx context.Context, teamID, resourceType, resourceID string, page, limit int,
	) ([]models.Comment, int, error)
	// ListRecentByTeam returns up to limit comments across the team ordered by
	// latest activity (GREATEST(created_at, updated_at) DESC), each enriched with
	// its resource's resolved title and link fields. Comments whose resource has
	// been deleted are omitted.
	ListRecentByTeam(ctx context.Context, teamID string, limit int) ([]models.CommentActivity, error)
	// UpdateContent sets the content (and updated_at) of the comment with the
	// given id in teamID, returning the updated row. It returns ErrCommentNotFound
	// when no such row exists. Author enforcement is done in the service layer.
	UpdateContent(ctx context.Context, teamID, id, content string) (*models.Comment, error)
	// Delete removes the comment with the given id scoped to teamID; it returns
	// ErrCommentNotFound when no row was deleted.
	Delete(ctx context.Context, teamID, id string) error
	// DeleteByResource removes every comment for (resourceType, resourceID) within
	// teamID. Used by the resource-delete cascade; a zero count is not an error.
	DeleteByResource(ctx context.Context, teamID, resourceType, resourceID string) (int64, error)
	// DeleteByUser removes every comment authored by userID within teamID. Used by
	// the team-member-removal cascade; a zero count is not an error.
	DeleteByUser(ctx context.Context, teamID, userID string) (int64, error)
	// ResourceExists reports whether a resource of resourceType with resourceID
	// exists in teamID, used to reject a comment on a non-existent/foreign resource.
	ResourceExists(ctx context.Context, teamID, resourceType, resourceID string) (bool, error)
}

// RelationRepository persists typed, directed edges between the four resource
// types, keyed by the polymorphic (from_type, from_id) and (to_type, to_id)
// endpoints. Neither *_id carries a DB foreign key (each spans four resource
// tables), so a resource's edges are removed in app code (DeleteByResource)
// when it is deleted. Every query is scoped by team_id (tenancy only, no role
// predicates — decision D3); the own-vs-any and confirm decisions live in the
// service layer.
type RelationRepository interface {
	// Create inserts an edge idempotently: on a duplicate of the unique
	// (team_id, from_type, from_id, relation_type, to_type, to_id) tuple it is a
	// no-op that returns the pre-existing row. The returned Relation is always
	// the persisted row (new or existing), with ID/timestamps populated; the
	// bool reports whether a new row was inserted (true) or the edge already
	// existed (false) — the REST layer maps it to 201 vs 200.
	Create(ctx context.Context, relation *models.Relation) (*models.Relation, bool, error)
	// GetByID returns the relation with the given id scoped to teamID; it returns
	// ErrRelationNotFound when no such row exists in the team.
	GetByID(ctx context.Context, teamID, id string) (*models.Relation, error)
	// ListByResource returns a page of the relations touching (resourceType,
	// resourceID) in teamID — both directions (the resource as subject or as
	// object) — newest-first, each enriched with the OTHER endpoint's resolved
	// title/link fields, together with the total count.
	ListByResource(
		ctx context.Context, teamID, resourceType, resourceID string, page, limit int,
	) ([]models.RelatedResource, int, error)
	// Confirm flips a suggested edge to confirmed and records confirmedBy,
	// returning the updated row. It only affects a row still in the suggested
	// state; it returns ErrRelationNotFound when no such suggested row exists
	// (already confirmed rows are left untouched — the service pre-checks to give
	// a distinct already-confirmed error).
	Confirm(ctx context.Context, teamID, id, confirmedBy string) (*models.Relation, error)
	// Delete removes the relation with the given id scoped to teamID; it returns
	// ErrRelationNotFound when no row was deleted.
	Delete(ctx context.Context, teamID, id string) error
	// DeleteByResource removes every edge in teamID where (resourceType,
	// resourceID) appears on EITHER endpoint. Used by the resource-delete
	// cascade; a zero count is not an error.
	DeleteByResource(ctx context.Context, teamID, resourceType, resourceID string) (int64, error)
	// ResourceProjectID returns the project_id of the resource of resourceType
	// with resourceID in teamID, and whether it exists. It doubles as the
	// endpoint existence check and the same-project comparand for relation
	// creation.
	ResourceProjectID(
		ctx context.Context, teamID, resourceType, resourceID string,
	) (projectID string, exists bool, err error)
	// FindSeedCandidates returns similar (entity, entity) pairs within teamID —
	// a cosine self-join over the embeddings table (same model, distinct
	// entities, both of a relatable type) with distance below maxDistance,
	// nearest first, capped at limit. Used by the one-shot relation seed
	// backfill (#426); the service types each pair via the constraint matrix.
	FindSeedCandidates(
		ctx context.Context, teamID string, maxDistance float64, limit int,
	) ([]models.RelationSeedCandidate, error)
}

// TeamStatusChange is what a custom-status write did, as its transaction saw
// it. It is the input of a TeamStatusAuditBuilder.
type TeamStatusChange struct {
	// Status is the row as the write left it: the inserted row, the renamed
	// row, or the row a delete removed.
	Status *models.TeamStatus
	// PreviousName is the name a rename replaced, read under the row lock in
	// the same transaction as the update. Empty for a create or a delete.
	PreviousName string
	// ReassignedCount is how many resources a delete moved. Zero otherwise.
	ReassignedCount int
}

// TeamStatusAuditBuilder turns a custom-status write into the team settings
// audit entry to store with it. The repository calls it INSIDE the write's
// transaction, after the change and before the commit, so it must be pure: no
// I/O and no use of the caller's database handle (it would run outside the
// transaction and could wait on the very locks the transaction holds). An error
// from it, or a nil entry, rolls the change back.
type TeamStatusAuditBuilder func(change TeamStatusChange) (*models.TeamSettingsAudit, error)

// TeamStatusRepository persists a team's custom resource statuses (table
// `team_statuses`, epic #1263). Every row belongs to one team and every method
// is scoped by teamID, so another team's status is indistinguishable from a
// missing one. It knows nothing of the system statuses, which live in Go
// (models.SystemStatusesFor); composing the two is the catalog service's job.
//
// The three writes (Create, UpdateName, DeleteAndReassign) each take a
// TeamStatusAuditBuilder and store the entry it builds in the same transaction
// as the change (#1333): the change and its `team_settings_audit` row commit
// together or not at all, so a failure of either leaves nothing behind and the
// request can simply be retried. The builder is required; a nil one is refused
// before anything is written.
type TeamStatusRepository interface {
	// Create inserts a custom status and its audit entry, populating the
	// status's ID, CreatedAt and UpdatedAt from the persisted row once both are
	// committed; on any error status is left as it was passed. It returns
	// ErrTeamStatusExists when the team already has that (resource_type, slug),
	// and ErrTeamStatusInOrganization when its organization does; the second
	// check also holds against a concurrent OrganizationStatusRepository.Create.
	Create(ctx context.Context, status *models.TeamStatus, audit TeamStatusAuditBuilder) error
	// GetByID returns the team's status with the given id, or
	// ErrTeamStatusNotFound.
	GetByID(ctx context.Context, teamID, id string) (*models.TeamStatus, error)
	// List returns the custom statuses the team can use for resourceType: its
	// organization's, then its own, each ordered by name then slug. A slug both
	// have is listed once, as the team's own. The result is never nil.
	List(ctx context.Context, teamID, resourceType string) ([]models.TeamStatus, error)
	// Count returns how many custom statuses the team itself has for
	// resourceType, not counting its organization's.
	Count(ctx context.Context, teamID, resourceType string) (int, error)
	// UpdateName renames the team's status with the given id, stores the audit
	// entry and returns the updated row. The slug is immutable: resources
	// reference it. The name being replaced is read under a row lock in the
	// same transaction and handed to audit as PreviousName, so two concurrent
	// renames each record the name they actually replaced. It returns
	// ErrTeamStatusNotFound when no row matched.
	UpdateName(
		ctx context.Context, teamID, id, name string, audit TeamStatusAuditBuilder,
	) (*models.TeamStatus, error)
	// UsageCounts returns, per status slug, how many of the team's resources of
	// resourceType carry it. It counts every status in use, system and custom
	// alike, and omits a slug no resource carries; the result is never nil.
	// resourceType must be one of models.StatusResourceTypes.
	UsageCounts(ctx context.Context, teamID, resourceType string) (map[string]int, error)
	// DeleteAndReassign is the only way to remove a status: a delete that left
	// resources on a slug the catalog no longer lists is not offered. It
	// removes the team's status with the given id and, in the
	// same transaction, moves every resource of that team and the status's
	// resource type that carries its slug to defaultStatus and stores the audit
	// entry (audit receives the count as ReassignedCount). It returns the
	// deleted row and the number of resources moved, or ErrTeamStatusNotFound,
	// in which case nothing changed. The moved resources keep their updated_at:
	// a status disappearing is not an edit of the resource. While a locked
	// prompt, blueprint or artifact carries the slug nothing changes and it
	// returns a LockedResourcesError whose reason is
	// ErrTeamStatusUsedByLockedResource: status is a frozen field. When the
	// team's organization defines the slug too, it stays valid in the team, so
	// only the row goes and no resource moves.
	DeleteAndReassign(
		ctx context.Context, teamID, id, defaultStatus string, audit TeamStatusAuditBuilder,
	) (*models.TeamStatus, int, error)
	// ConfirmSlug reports whether the team can still use the custom status slug
	// for resourceType, its own or its organization's, and takes a key-share lock
	// on the row to find out. A
	// DeleteAndReassign of that status that has deleted the row but not yet
	// committed holds a conflicting lock, so ConfirmSlug waits for it and then
	// answers false. That makes it the check to run AFTER a resource write
	// stored the slug (#1332): either it answers before the delete took the
	// row, and the delete's reassignment then sees the committed write, or it
	// answers false and the caller repairs the resource with ReassignResource.
	// The lock only has to be acquired, not held, so it needs no transaction.
	// The wait lasts until the delete's transaction ends and nothing here
	// bounds it: the caller must pass a ctx with a deadline.
	ConfirmSlug(ctx context.Context, teamID, resourceType, slug string) (bool, error)
	// ReassignResource moves one resource of the team from fromSlug to
	// toStatus: DeleteAndReassign's reassignment for a single row it ran too
	// early to see. A resource that no longer carries fromSlug is left alone,
	// which is not an error -- something else already moved it. Unlike the
	// bulk reassignment it lets a memory's updated_at move: the row was written
	// an instant ago. resourceType must be one of models.StatusResourceTypes.
	// A locked resource is not moved either: when the row still carries
	// fromSlug and is locked it returns a LockedResourcesError whose reason is
	// ErrTeamStatusUsedByLockedResource, the rule DeleteAndReassign applies.
	ReassignResource(
		ctx context.Context, teamID, resourceType, resourceID, fromSlug, toStatus string,
	) error
}

// OrganizationStatusRepository persists the custom statuses an organization
// defines for all of its teams (#1760). The rows live in `team_statuses` beside
// the teams' own, and every method is scoped by organizationID.
//
// A slug is refused when it exists at the other level, with one exception: a
// private workspace does not stop its organization from taking a slug, because
// an organization admin can neither see nor change what is in one. Both rows
// then stay. A team with a row of its own keeps using that one, so nothing here
// counts or moves that team's resources for the slug. This holds for any team
// with its own row, since a private workspace can later become a normal team.
type OrganizationStatusRepository interface {
	// Create inserts a status, populating its ID, CreatedAt and UpdatedAt. It
	// returns ErrTeamStatusExists when the organization already has that
	// (resource_type, slug), a *SlugUsedByTeamsError when normal teams of the
	// organization do -- also against a concurrent TeamStatusRepository.Create --
	// and ErrOrganizationNotFound.
	Create(ctx context.Context, status *models.TeamStatus) error
	// GetByID returns the organization's status, or ErrTeamStatusNotFound.
	GetByID(ctx context.Context, organizationID, id string) (*models.TeamStatus, error)
	// List returns the organization's statuses for resourceType, ordered by name
	// then slug. The result is never nil.
	List(ctx context.Context, organizationID, resourceType string) ([]models.TeamStatus, error)
	// UpdateName renames a status and returns the row and the name it replaced,
	// or ErrTeamStatusNotFound. The slug is immutable.
	UpdateName(ctx context.Context, organizationID, id, name string) (TeamStatusChange, error)
	// UsageCounts is TeamStatusRepository.UsageCounts over every team of the
	// organization.
	UsageCounts(ctx context.Context, organizationID, resourceType string) (map[string]int, error)
	// DeleteAndReassign is TeamStatusRepository.DeleteAndReassign over every team
	// of the organization, in one transaction. While a locked resource would have
	// to move it changes nothing and returns a *LockedResourcesCountError.
	DeleteAndReassign(ctx context.Context, organizationID, id, defaultStatus string) (TeamStatusChange, error)
	// PreviewPromote returns the shared teams and resource counts affected by
	// promoting (resourceType, slug) to the organization (#2000). Private
	// workspaces are excluded. Returns ErrTeamStatusExists if the organization
	// already defines the slug, or ErrTeamStatusNotFound if no shared team does.
	PreviewPromote(
		ctx context.Context, organizationID, resourceType, slug string,
	) (*models.PromoteOrganizationDefinitionPreview, error)
	// Promote creates the organization status and removes every shared team's
	// row for (resourceType, slug) in one transaction (#2000). Private workspaces
	// keep their own rows, and no resource row is updated. When status.Name is
	// empty, it uses the single shared name or returns
	// ErrDefinitionPromotionNameRequired if teams disagree. Enforces
	// maxCustomStatuses atomically under the organization lock.
	Promote(
		ctx context.Context, status *models.TeamStatus, maxCustomStatuses int,
	) (*models.OrganizationStatusPromotionResult, error)
}

// OrganizationTypeRepository persists the custom types an organization defines
// for all of its teams (#1760), in `types` beside the teams' own. The rules for a
// slug that exists at both levels are those of OrganizationStatusRepository.
type OrganizationTypeRepository interface {
	// Create inserts a type, populating its ID, CreatedAt and UpdatedAt. It
	// returns ErrTypeAlreadyExists when a system type or the organization already
	// has that (resource_type, slug), a *SlugUsedByTeamsError when normal teams of
	// the organization do -- also against a concurrent TypeRepository.Create --
	// and ErrOrganizationNotFound.
	Create(ctx context.Context, t *models.Type) error
	// List returns the system types of resourceType, then the organization's.
	List(ctx context.Context, organizationID, resourceType string) ([]models.Type, error)
	// DeleteCustom is TypeRepository.DeleteCustom over every team of the
	// organization. It returns the deleted type and how many resources moved to
	// fallbackSlug, ErrTypeNotFound, or a *LockedResourcesCountError.
	DeleteCustom(ctx context.Context, organizationID, id, fallbackSlug string) (*models.Type, int, error)
	// PreviewPromote returns the shared teams and resource counts affected by
	// promoting (resourceType, slug) to the organization (#2000). Private
	// workspaces are excluded. Returns ErrTypeAlreadyExists if a system type or
	// the organization already defines the slug, or ErrTypeNotFound if no shared
	// team does.
	PreviewPromote(
		ctx context.Context, organizationID, resourceType, slug string,
	) (*models.PromoteOrganizationDefinitionPreview, error)
	// Promote creates the organization type and removes every shared team's row
	// for (resourceType, slug) in one transaction (#2000). Private workspaces
	// keep their own rows, and no artifact row is updated. When t.Name is empty,
	// it uses the single shared name or returns
	// ErrDefinitionPromotionNameRequired if teams disagree.
	Promote(ctx context.Context, t *models.Type) (*models.OrganizationTypePromotionResult, error)
}

// TypeRepository persists the resource-type-agnostic, team-customizable type
// taxonomy (table `types`). System defaults are global rows (is_system true, no
// owner) visible to every team; custom types belong to a team, or to an
// organization and so to all of its teams (OrganizationTypeRepository). Lookups
// and lists union the three. A slug that a team and its organization both have
// resolves to the team's own row.
type TypeRepository interface {
	// Create inserts a custom (non-system) type row of a team, populating its ID,
	// CreatedAt and UpdatedAt from the persisted row on return. It returns
	// ErrTypeAlreadyExists when the (team_id, resource_type, slug) already
	// exists, and ErrTypeInOrganization when the team's organization has it; the
	// second check also holds against a concurrent
	// OrganizationTypeRepository.Create.
	Create(ctx context.Context, t *models.Type) error
	// GetBySlug returns the type matching (resourceType, slug) that is visible to
	// teamID: a global system default, one of its organization's or one of the
	// team's own. It returns ErrTypeNotFound when no such type exists.
	GetBySlug(ctx context.Context, teamID, resourceType, slug string) (*models.Type, error)
	// List returns every type visible to teamID for resourceType: the global
	// system defaults, then its organization's types, then its own.
	List(ctx context.Context, teamID, resourceType string) ([]models.Type, error)
	// DeleteCustom removes the custom type with the given id, scoped to teamID and
	// is_system = false, and atomically reassigns any resource rows that
	// reference its slug to fallbackSlug (artifacts only today). It returns
	// ErrTypeNotFound when no deletable row matched (missing, system default, or
	// another team's), leaving all rows untouched. While a locked artifact
	// carries the type it changes nothing and returns a LockedResourcesError
	// whose reason is ErrTypeUsedByLockedResource: type is a frozen field. When
	// the team's organization defines the slug too, it stays valid in the team,
	// so only the row goes and no resource moves.
	DeleteCustom(ctx context.Context, teamID, id, fallbackSlug string) error
}

// ScheduleRepository persists per-team recurring-job schedules for the
// in-process scheduler (table `schedules`, epic #725). Tenancy-only: every
// operation is scoped by team_id, with no role predicates (authz decision
// D3).
type ScheduleRepository interface {
	// Upsert creates the schedule for (TeamID, JobType) or updates the existing
	// row's interval and next run time, populating the model's ID, CreatedAt and
	// UpdatedAt from the persisted row on return. Relies on the
	// (team_id, job_type) unique constraint.
	Upsert(ctx context.Context, s *models.Schedule) error
	// ListDue returns schedules whose next_run_at is at or before the database
	// clock (now()), ordered by next_run_at ascending (most overdue first),
	// capped at limit. Due-ness is computed by the database so all replicas
	// agree on what is due regardless of app-server clock skew.
	//
	// A schedule that ran less than interval_seconds ago is held back even when
	// next_run_at says it is due -- the run-spacing floor (#767), which stops a
	// caller that resets next_run_at on every write from running a schedule far
	// more often than its interval. A schedule that has never run
	// (last_run_at IS NULL) is exempt, so a newly provisioned one still fires on
	// the next tick.
	ListDue(ctx context.Context, limit int) ([]*models.Schedule, error)
	// MarkRun records a run of the schedule with the given id against the
	// database clock: sets last_run_at = now() and atomically advances
	// next_run_at to now() + interval_seconds. Advancing from the run time (not
	// the old next_run_at) skips runs missed during downtime instead of
	// catching them up. It is an error when no schedule has the given id.
	MarkRun(ctx context.Context, id string) error
	// Delete removes the schedule for (teamID, jobType). It is not an error
	// when no such schedule exists.
	Delete(ctx context.Context, teamID, jobType string) error
}

// ResourceFreshnessRepository persists system-owned staleness state, one row
// per resource (table `resource_freshness`, epic #726). A row exists only
// while the resource is stale, so "clear" is a delete and the audit log is
// what preserves history. Tenancy-only: no role predicates (authz decision
// D3).
type ResourceFreshnessRepository interface {
	// Upsert marks the resource stale, or refreshes the state of an already
	// stale one, keyed on (ResourceType, ResourceID). Since is preserved from
	// the existing row on conflict, so it keeps meaning "first marked at" for
	// a resource that stays stale across evaluations; the model is populated
	// from the persisted row on return.
	//
	// It reports whether a row was actually INSERTED, as opposed to updated on
	// conflict. A caller cannot infer that from state it read earlier: a
	// concurrent clear between the read and this call turns what looked like
	// an update into an insert, and only the database knows (#771).
	Upsert(ctx context.Context, f *models.ResourceFreshness) (bool, error)
	// GetByResource returns the freshness state of one resource, or
	// (nil, nil) -- not an error -- when the resource is not stale.
	GetByResource(ctx context.Context, resourceType, resourceID string) (*models.ResourceFreshness, error)
	// List returns a team's stale resources, newest-stale first, together with
	// the total row count matching the filters (ignoring limit/offset) for
	// pagination.
	List(ctx context.Context, filters models.ResourceFreshnessFilters) ([]*models.ResourceFreshness, int, error)
	// ListAllByTeam returns every freshness row of a team, unpaginated and in
	// no particular order. It exists for rule evaluation, which reconciles the
	// team's whole stale set in one pass and therefore needs the complete
	// stored state rather than a page of it.
	ListAllByTeam(ctx context.Context, teamID string) ([]*models.ResourceFreshness, error)
	// DeleteByResource clears the freshness state of one resource, reporting
	// whether a row was actually removed. Clearing a resource that is not
	// stale is a no-op, not an error.
	DeleteByResource(ctx context.Context, resourceType, resourceID string) (bool, error)
	// CountStaleByType returns how many resources are stale per resource type
	// in the team, SPARSE: a type with nothing stale is absent. The caller
	// zero-fills, because it — not the database — knows the full type set.
	CountStaleByType(ctx context.Context, teamID string) ([]models.FreshnessBucketCount, error)
	// CountStaleByProject returns the same grouped by project id, sparse.
	CountStaleByProject(ctx context.Context, teamID string) ([]models.FreshnessBucketCount, error)
	// CountStaleByRule returns the same grouped by matching rule id, sparse.
	// A resource matched by several rules contributes to each of them, because
	// staleness is a union across rules.
	CountStaleByRule(ctx context.Context, teamID string) ([]models.FreshnessBucketCount, error)
	// ListByResources returns the freshness rows for the given resources of one
	// type, keyed by resource id. Ids that are not stale are simply absent from
	// the map -- absence IS freshness, since a row exists only while stale.
	//
	// It exists so a list endpoint can attach freshness to a whole page with
	// ONE indexed query instead of widening four resource list queries with a
	// join (which would have to be mirrored in each of their separate count
	// queries to keep pagination totals correct).
	ListByResources(
		ctx context.Context, resourceType string, resourceIDs []string,
	) (map[string]*models.ResourceFreshness, error)
	// CountStale returns how many DISTINCT resources are stale in the team --
	// not the sum of any of the groupings above, which double-count a resource
	// matched by more than one rule.
	CountStale(ctx context.Context, teamID string) (int, error)
	// RemoveRule strips ruleID from every row's matched_rule_ids and then
	// deletes the rows left matching no rule at all. This is the cleanup a
	// rule deletion must perform: matched_rule_ids carries no foreign key (one
	// would cascade-delete freshness rows), so without it the state would
	// retain ids of rules that no longer exist. It returns the number of rows
	// deleted for having no remaining match.
	RemoveRule(ctx context.Context, ruleID string) (int64, error)
}

// ResourceLastAccessedRepository maintains the per-medium last-accessed
// columns denormalized onto the four resource tables in migration 013 (epic
// #726). It exists so freshness evaluation is an indexed column compare rather
// than an aggregate over `resource_access_events`, whose rows are pruned on a
// retention TTL and so cannot answer a threshold longer than that window.
//
// This is a write-only seam on the asynchronous access path; reads of the
// columns belong to whoever evaluates the rules.
type ResourceLastAccessedRepository interface {
	// UpdateLastAccessed advances the resource's column for the given access
	// source to `at`. The write is monotonic — a late-arriving event can never
	// move the value backwards — and deliberately leaves `updated_at` alone, so
	// a read never looks like an edit.
	//
	// It returns ErrUnsupportedLastAccessedResource, without touching the
	// database, when the resource type or source has no column; that is the
	// expected outcome for project and agent accesses, not a failure.
	UpdateLastAccessed(ctx context.Context, resourceType, resourceID, source string, at time.Time) error
}

// FreshnessRuleRepository persists per-team freshness rules (table
// `freshness_rules`, epic #726). Tenancy-only: every operation is scoped by
// team_id, with no role predicates (authz decision D3) -- authorization
// happens in the service layer.
type FreshnessRuleRepository interface {
	// Create inserts the rule, populating ID, CreatedAt and UpdatedAt from the
	// persisted row on return.
	Create(ctx context.Context, rule *models.FreshnessRule) error
	// GetByID returns one rule scoped to its team, or (nil, nil) -- not an
	// error -- when no such rule exists in that team.
	GetByID(ctx context.Context, teamID, ruleID string) (*models.FreshnessRule, error)
	// ListByTeam returns the team's rules, oldest first. When enabledOnly is
	// true only enabled rules are returned, which is what rule evaluation
	// loads.
	ListByTeam(ctx context.Context, teamID string, enabledOnly bool) ([]*models.FreshnessRule, error)
	// Update replaces the mutable fields of the rule identified by
	// (rule.TeamID, rule.ID), refreshing UpdatedAt from the persisted row. It
	// returns ErrFreshnessRuleNotFound when no row matched.
	Update(ctx context.Context, rule *models.FreshnessRule) error
	// Delete removes the rule, reporting whether a row was actually removed.
	// Callers must also run ResourceFreshnessRepository.RemoveRule so no
	// freshness state keeps referencing the deleted rule.
	Delete(ctx context.Context, teamID, ruleID string) (bool, error)
}

// TeamFreshnessSettingsRepository persists the per-team freshness settings
// singleton (table `team_freshness_settings`, epic #726). The override is
// whole-row: a team either has a complete profile stored or no row at all, in
// which case it inherits the defaults (models.DefaultTeamFreshnessSettings).
type TeamFreshnessSettingsRepository interface {
	// Get returns (nil, nil) -- not an error -- when the team has no settings
	// row, so callers can fall back to the defaults.
	Get(ctx context.Context, teamID string) (*models.TeamFreshnessSettings, error)
	// Upsert writes the whole row and increments its version, populating
	// CreatedAt, UpdatedAt and Version from the persisted row on return. Like
	// team_search_settings, the write is unconditional: Version is a monotonic
	// counter for callers to compare, not a compare-and-swap performed here.
	Upsert(ctx context.Context, settings *models.TeamFreshnessSettings) error
	// Delete removes the team's settings row, reverting it to the defaults.
	// Deleting when no row exists is a no-op, not an error.
	Delete(ctx context.Context, teamID string) error
}

// FreshnessScheduleRepository keeps the `freshness_evaluate` schedules in line
// with the freshness configuration. It is the only writer of those rows apart
// from the scheduler's MarkRun, and one statement decides for one team and for
// all of them.
//
// A team has a schedule while it or its organization has any rule, enabled or
// not and in effect or not, or while one of its resources is still marked stale:
// only an evaluation run clears the marks of a rule that no longer applies. The
// interval is the team's, if its organization allows team overrides, else the
// organization's, else the built-in default.
//
// A sync never moves a next run further away. When it makes several teams due it
// spreads their next runs, because the scheduler runs jobs one at a time and
// would otherwise hold up every other team's.
type FreshnessScheduleRepository interface {
	// SyncTeam aligns one team's schedule and makes it due now. The scheduler's
	// run-spacing floor (ScheduleRepository.ListDue) still applies.
	SyncTeam(ctx context.Context, teamID string) error
	// SyncAll repairs every team's schedule: it creates missing ones, corrects
	// intervals and removes those no longer needed. A schedule that is right is
	// left alone, so running this on a timer never makes a team due again (#767).
	// It returns how many rows it wrote and removed.
	SyncAll(ctx context.Context) (written, removed int64, err error)
}

// OrganizationFreshnessRepository stores the freshness settings and rules an
// organization's teams inherit (#1761).
//
// Every write locks the organization first and brings the schedules of all its
// teams in line in the same transaction, with the guarantees of
// FreshnessScheduleRepository.SyncTeam. A write returns ErrOrganizationNotFound
// for an unknown organization.
type OrganizationFreshnessRepository interface {
	// GetSettings returns (nil, nil) when the organization stores none.
	GetSettings(ctx context.Context, organizationID string) (*models.FreshnessSettingsValues, error)
	// SaveSettings replaces the whole row.
	SaveSettings(ctx context.Context, organizationID string, values models.FreshnessSettingsValues) error
	// DeleteSettings is a no-op when there is no row.
	DeleteSettings(ctx context.Context, organizationID string) error

	// ListRules returns the organization's rules, oldest first, never nil.
	ListRules(ctx context.Context, organizationID string) ([]*models.OrganizationFreshnessRule, error)
	// CreateRule inserts the rule and fills in ID and the timestamps.
	CreateRule(ctx context.Context, rule *models.OrganizationFreshnessRule) error
	// CreateRules inserts several organization rules in one transaction and
	// syncs freshness schedules once (#1999).
	CreateRules(ctx context.Context, organizationID string, rules []*models.OrganizationFreshnessRule) error
	// UpdateRule replaces the mutable fields of (rule.OrganizationID, rule.ID),
	// refreshes the timestamps, and returns the rule as it was before. It returns
	// ErrFreshnessRuleNotFound when the organization has no such rule.
	UpdateRule(
		ctx context.Context, rule *models.OrganizationFreshnessRule,
	) (previous *models.OrganizationFreshnessRule, err error)
	// DeleteRule removes the rule and its id from the freshness state of every
	// team, and returns the rule as it was. A resource no other rule matched is
	// not stale any more. It returns ErrFreshnessRuleNotFound like UpdateRule.
	DeleteRule(ctx context.Context, organizationID, ruleID string) (*models.OrganizationFreshnessRule, error)
}

// OrganizationSettingsUsageRepository reports, per setting group, whether an
// organization already has its own setting, which shared teams still store
// theirs, and how many private workspaces do (as a count only) (#1995).
type OrganizationSettingsUsageRepository interface {
	// GetSnapshot returns the raw presence flags, shared-team lists, and
	// private-workspace counts for organizationID.
	GetSnapshot(ctx context.Context, organizationID string) (*models.OrganizationSettingsUsageSnapshot, error)
}

// FreshnessCandidateRepository answers "which resources does this rule
// currently consider stale" against the four resource tables (issue #732).
//
// It is separate from ResourceFreshnessRepository on purpose: that repository
// owns the system-owned state table, while this one only READS the resource
// tables to derive candidates. Keeping them apart is what stops the state
// repository from acquiring knowledge of the resource schemas.
type FreshnessCandidateRepository interface {
	// ListStaleCandidates returns the resources matching the query's scope
	// whose most recent touch -- the later of the resource's own updated_at
	// and its selected per-medium last-accessed columns -- is older than the
	// threshold. A resource never accessed through any selected medium falls
	// back to updated_at, so "never accessed" is eligible rather than exempt.
	//
	// ONE call returns the WHOLE match set, up to Query.Limit. There is no
	// cursor: Limit is a guard-rail, so a caller that gets exactly Limit rows
	// back has matched at least that many and cannot read the remainder (#862).
	// A caller that means to drain MUST therefore state its own Limit and
	// compare against it -- omitting it substitutes an implementation default,
	// which the caller cannot recognise in the row count and so cannot tell
	// apart from a complete answer.
	// Results are UNORDERED -- callers fold them into a set -- because the only
	// orderable key is a random uuid, and ordering on it is what made the old
	// paged form walk the heap at random.
	ListStaleCandidates(ctx context.Context, query models.FreshnessCandidateQuery) ([]models.FreshnessCandidate, error)
}

// FreshnessAuditRepository appends to and reads the freshness mark/clear log
// (table `resource_freshness_audit`, epic #726). The log is append-only:
// there is deliberately no update or delete, and rows disappear only with
// their team.
type FreshnessAuditRepository interface {
	// Create appends one entry, populating ID and CreatedAt from the
	// persisted row on return.
	Create(ctx context.Context, entry *models.ResourceFreshnessAudit) error
	// ListByTeam returns a team's audit entries newest first, together with
	// the total entry count for pagination. Ordering breaks created_at ties on
	// id so pagination is stable: a single rule run writes one transaction
	// timestamp to every row it marks.
	ListByTeam(ctx context.Context, teamID string, limit, offset int) ([]*models.ResourceFreshnessAudit, int, error)
	// CountTransitionsByDay returns how many resources were marked and cleared
	// per UTC day at or after `since`, SPARSE: a day with no activity is
	// absent, and the caller zero-fills the series. The date is rendered as
	// text in the exact YYYY-MM-DD layout the series keys use, so the two
	// align without any parsing.
	CountTransitionsByDay(
		ctx context.Context, teamID string, since time.Time,
	) ([]models.FreshnessTransitionCount, error)
	// ListStaleResourcesMissingMark returns the team's LIVE freshness rows
	// whose newest audit entry is not a `marked` -- either it is a `cleared`,
	// or the resource has no entry at all.
	//
	// Such a row is one whose `marked` audit write did not land: the mark and
	// its audit entry are two separate statements by design (see the freshness
	// package doc), so a failure between them leaves the row in place with the
	// log contradicting it. No re-run repairs that on its own, because the
	// row's presence makes every later upsert an UPDATE rather than an INSERT
	// (#796). Callers write the missing entry for what this returns.
	//
	// It deliberately joins the state table rather than reading the log alone:
	// scoping to live rows is what bounds the answer to the team's stale set
	// instead of every resource it has ever audited, and it is what lets "no
	// entry at all" be answered here rather than inferred from an absence.
	ListStaleResourcesMissingMark(ctx context.Context, teamID string) ([]models.FreshnessResourceRef, error)
}

// TeamSettingsAuditRepository appends to and reads a team's settings audit log
// (table `team_settings_audit`, epic #827). Like FreshnessAuditRepository the
// log is append-only: there is deliberately no update and no delete, and rows
// disappear only with their team.
//
// Reads are tenancy-scoped and carry no role predicate (authz decision D3);
// who may read a team's audit is the calling service's decision, not this
// layer's.
type TeamSettingsAuditRepository interface {
	// Append records one settings event, populating ID, Detail and
	// CreatedAt from the persisted row on return.
	Append(ctx context.Context, entry *models.TeamSettingsAudit) error
	// ListByTeam returns a team's audit entries newest first, together with the
	// total entry count for pagination. Ordering breaks created_at ties on id so
	// pagination is stable: `now()` is transaction-start time, so one copy
	// action writing several entries stamps them all identically.
	//
	// A limit of zero or less means "no limit"; a negative offset is clamped to
	// zero.
	ListByTeam(ctx context.Context, teamID string, limit, offset int) ([]*models.TeamSettingsAudit, int, error)
}

// ResourceLockEventRepository appends to and reads the lock history of
// prompts, blueprints and artifacts (table `resource_lock_events`, epic
// #1285). The log is append-only: there is deliberately no update and no
// delete, and rows disappear only with their team. It outlives the resource it
// describes, like TeamSettingsAuditRepository's log outlives its subject.
//
// Reads are tenancy-scoped and carry no role predicate (authz decision D3).
type ResourceLockEventRepository interface {
	// Append records one lock or unlock event, populating ID and CreatedAt from
	// the persisted row. It returns ErrInvalidResourceLockEvent when the
	// resource type is not lockable or the action is unknown; neither is
	// enforced by a CHECK.
	Append(ctx context.Context, event *models.ResourceLockEvent) error
	// ListByResource returns one resource's events newest first, with each
	// actor's display name resolved. Ordering breaks created_at ties on id, so
	// it is stable. A limit of zero or less means "no limit". The result is
	// never nil.
	ListByResource(
		ctx context.Context, teamID, resourceType, resourceID string, limit int,
	) ([]*models.ResourceLockEvent, error)
}

// InstanceSettingsAuditRepository appends to and reads the instance-level
// settings log (table `instance_settings_audit`, #1187, epic #1185). The log is
// append-only: there is deliberately no update and no delete.
//
// The scope is the instance, so there is no tenancy predicate, and there is no
// role predicate either (authz decision D3): only instance admins may read or
// write this log, and enforcing that is the calling service's job.
type InstanceSettingsAuditRepository interface {
	// Append records one entry, populating ID and CreatedAt from the persisted
	// row on return. It rejects a before/after snapshot that carries a
	// credential with ErrInstanceSettingsAuditUnredacted, before any query.
	Append(ctx context.Context, entry *models.InstanceSettingsAuditEntry) error
	// List returns up to limit entries for one setting, newest first (ties
	// broken by id), strictly after cursor when one is given; a nil cursor is
	// the first page. The returned cursor positions the next page and is nil
	// when there are no more entries. A limit of zero or less means the default
	// page size, and a limit above the maximum is clamped to it.
	List(
		ctx context.Context, setting string, limit int, cursor *models.InstanceSettingsAuditCursor,
	) ([]*models.InstanceSettingsAuditEntry, *models.InstanceSettingsAuditCursor, error)
}

// EmbeddingJobRepository is the durable, leased queue of outstanding embedding
// work (issue #820). It is the system of record the dispatcher's in-memory
// executors used to be: a job survives the process, and a worker that dies
// mid-flight leaves an expired lease rather than a lost entity.
//
// The lifecycle is Enqueue -> Claim -> (Ack | Release | Fail). Claim treats an
// expired lease as claimable, so restart recovery is the ordinary claim query
// rather than a boot-time sweep, and attempts is incremented at claim time so a
// job whose worker keeps dying is still bounded.
type EmbeddingJobRepository interface {
	// Extend renews the lease of a claimed job. It returns false when the claim is
	// over, for example because newer text was enqueued. attempts is the job's
	// count from that claim: it tells the claim from a later one by the same
	// worker.
	Extend(ctx context.Context, id, workerID string, attempts int, lease time.Duration) (bool, error)
	// Enqueue durably records one unit of embedding work and returns the stored
	// row. A re-enqueue of an entity that already has an OUTSTANDING job
	// (pending or claimed) coalesces onto that row and refreshes its payload,
	// so the newest content wins instead of the same entity queueing twice.
	//
	// Coalescing onto a CLAIMED row deliberately clears claimed_by and returns
	// the job to pending: the in-flight worker is embedding stale text, and
	// because Ack/Release/Fail all match on the claim, that worker's terminal
	// write finds no row and the refreshed job is simply run again. Re-embedding
	// is idempotent (delete-then-insert per entity), so the duplicate run is
	// wasted work, never wrong data.
	Enqueue(ctx context.Context, job *models.EmbeddingJob) error
	// Claim leases up to limit claimable jobs for workerID, oldest first, and
	// returns them in their claimed state. A job is claimable when it is pending
	// or its lease has expired, its available_at has passed, and it is still
	// under maxAttempts. Claiming increments attempts and sets the lease to
	// expire lease from the DATABASE clock, so replicas agree without app-clock
	// skew.
	//
	// Concurrent claimers never receive the same job: the row selection is
	// FOR UPDATE SKIP LOCKED, which is also what stops two workers serializing
	// behind each other.
	Claim(
		ctx context.Context, workerID string, limit int, lease time.Duration, maxAttempts int,
	) ([]*models.EmbeddingJob, error)
	// Ack marks a claimed job done. It matches on claimed_by and on attempts, the
	// job's count from that claim, so a worker whose job was re-enqueued (or whose
	// lease was stolen after expiring) acks nothing and the job stays outstanding,
	// even when the same worker has claimed it again since. It reports whether a
	// row matched.
	Ack(ctx context.Context, id, workerID string, attempts int) (bool, error)
	// Release returns a claimed job to pending after a retryable failure,
	// recording lastErr and holding it back for backoff before it may be
	// claimed again -- without which a job that fails fast would be re-claimed
	// on every poll. It matches on the claim like Ack and reports whether a row
	// matched.
	Release(
		ctx context.Context, id, workerID string, attempts int, lastErr string, backoff time.Duration,
	) (bool, error)
	// Fail marks a claimed job terminally failed, for an error an identical
	// retry cannot fix. It matches on the claim like Ack and reports whether a
	// row matched.
	Fail(ctx context.Context, id, workerID string, attempts int, lastErr string) (bool, error)
	// FailExhausted terminally fails every outstanding job that has used up
	// maxAttempts and is not currently under a live lease -- the poison-pill
	// guard. Without it such a job would be skipped by Claim (which filters on
	// the attempt bound) and sit outstanding forever, blocking the entity's
	// coalescing index. It returns how many rows it retired.
	FailExhausted(ctx context.Context, maxAttempts int) (int64, error)
	// CountByState returns the number of jobs in each state, sparse: a state
	// with no rows is absent. It exists for operator-facing reporting and for
	// tests that must assert the queue is drained.
	CountByState(ctx context.Context) (map[string]int64, error)
}

// EmbeddingSwitchRepository stores the moves of teams onto their organization's
// embedding provider (#1756). A worker claims one under a lease; every method
// that takes a workerID does nothing and returns false once the claim is lost,
// be it to another worker or because the switch was dropped.
type EmbeddingSwitchRepository interface {
	// ListTeams returns every team of the provider's organization, private
	// workspaces included, by name.
	ListTeams(ctx context.Context, provider *models.EmbeddingProvider) ([]models.EmbeddingSwitchTeam, error)
	// GetForTeam returns where one team stands, nil when its organization has no
	// embedding provider or the team does not exist.
	GetForTeam(ctx context.Context, teamID string) (*models.TeamEmbeddingSwitchOver, error)
	// Start queues the startable teams among teamIDs, or all of them when it is
	// nil, and returns them with the provider they move to.
	// ErrOrganizationNotFound, ErrEmbeddingProviderNotFound, or ErrTeamNotFound
	// for an id that is no team of the organization or is a private workspace;
	// nothing is queued then.
	Start(ctx context.Context, organizationID, requestedBy string, teamIDs []string,
	) (*models.EmbeddingProvider, []models.EmbeddingSwitchTeam, error)
	// Claim leases the next switch, nil when there is none: one whose lease
	// expired, or a pending one of an organization with none running.
	Claim(ctx context.Context, workerID string, lease time.Duration) (*models.EmbeddingSwitch, error)
	Renew(ctx context.Context, teamID, workerID string, lease time.Duration, counts models.EmbeddingSwitchCounts,
	) (bool, error)
	Fail(ctx context.Context, teamID, workerID string, reason models.EmbeddingSwitchFailure,
		counts models.EmbeddingSwitchCounts) (bool, error)
	// Complete puts the team on the provider, and deletes its own provider and
	// its vectors of other models, all at once.
	Complete(ctx context.Context, claimed *models.EmbeddingSwitch, workerID string, counts models.EmbeddingSwitchCounts,
	) (bool, error)
}

// KnowledgePulseRepository reads the team's recent knowledge activity for the
// Knowledge Pulse view: one ListSince per source table, a graph
// snapshot and today's counts. Every query filters on team_id. ListSince
// methods return rows strictly after since, oldest first, at most limit.
type KnowledgePulseRepository interface {
	ListReadsSince(ctx context.Context, teamID string, since time.Time, limit int) ([]models.PulseReadEvent, error)
	ListWritesSince(ctx context.Context, teamID string, since time.Time, limit int) ([]models.PulseWriteEvent, error)
	ListLinksSince(ctx context.Context, teamID string, since time.Time, limit int) ([]models.PulseLinkEvent, error)
	ListFeedPostsSince(ctx context.Context, teamID string, since time.Time, limit int) ([]models.PulseFeedEvent, error)
	// GetSnapshot returns at most nodeLimit nodes ranked by degree, then by
	// reads and writes since activitySince; the edges between them; and the
	// distinct actors active since activitySince.
	GetSnapshot(
		ctx context.Context, teamID string, activitySince time.Time, nodeLimit int,
	) (*models.PulseSnapshotRaw, error)
	// GetDayStats counts reads, writes, links, supersedes links and updates to
	// related resources at or after dayStart.
	GetDayStats(ctx context.Context, teamID string, dayStart time.Time) (models.PulseDayStats, error)
}
