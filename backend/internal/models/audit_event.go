package models

import (
	"encoding/json"
	"time"
)

// AuditActorType says who performed an audited operation.
type AuditActorType string

// Actor types of an audit event. They match the audit_events_actor_type_check
// constraint.
const (
	// AuditActorUser is a signed-in user, including an AI tool acting on a
	// user's API key or OAuth grant: the human owner is the actor.
	AuditActorUser AuditActorType = "user"
	// AuditActorSystem is the server itself: a scheduled job or a migration.
	AuditActorSystem AuditActorType = "system"
	// AuditActorAnonymous is an unauthenticated HTTP request, e.g. a failed
	// sign-in.
	AuditActorAnonymous AuditActorType = "anonymous"
)

// AuditSource is the channel an audited operation arrived through. The first
// four values are the resourceaccess.Source* vocabulary.
type AuditSource string

// Sources of an audit event. They match the audit_events_source_check
// constraint.
const (
	AuditSourceWeb    AuditSource = "web"
	AuditSourceCLI    AuditSource = "cli"
	AuditSourceMCP    AuditSource = "mcp"
	AuditSourceAPI    AuditSource = "api"
	AuditSourceSystem AuditSource = "system"
)

// AuditOutcome says how an audited operation ended.
type AuditOutcome string

// Outcomes of an audit event. They match the audit_events_outcome_check
// constraint.
const (
	AuditOutcomeSuccess AuditOutcome = "success"
	// AuditOutcomeDenied is an authorization denial.
	AuditOutcomeDenied AuditOutcome = "denied"
	// AuditOutcomeFailure is an attempt that failed for another reason, e.g. a
	// sign-in with a wrong password.
	AuditOutcomeFailure AuditOutcome = "failure"
)

// AuditOperation names an audited operation as a dotted <domain>.<verb>.
//
// The set is closed: AllAuditOperations lists every value, and the admin API
// publishes the same list as its operation enum, so the operation filter can be
// a dropdown. Adding an operation means adding its constant here and to
// AllAuditOperations.
type AuditOperation string

// Resource writes. Only the operations a resource type supports exist: memories
// cannot be locked, and feeds can neither move nor be locked. A move is a
// resource changing project; a project changing team is project.migrated.
const (
	AuditOpPromptCreate AuditOperation = "prompt.create"
	AuditOpPromptUpdate AuditOperation = "prompt.update"
	AuditOpPromptMove   AuditOperation = "prompt.move"
	AuditOpPromptDelete AuditOperation = "prompt.delete"
	AuditOpPromptLock   AuditOperation = "prompt.lock"
	AuditOpPromptUnlock AuditOperation = "prompt.unlock"

	AuditOpBlueprintCreate AuditOperation = "blueprint.create"
	AuditOpBlueprintUpdate AuditOperation = "blueprint.update"
	AuditOpBlueprintMove   AuditOperation = "blueprint.move"
	AuditOpBlueprintDelete AuditOperation = "blueprint.delete"
	AuditOpBlueprintLock   AuditOperation = "blueprint.lock"
	AuditOpBlueprintUnlock AuditOperation = "blueprint.unlock"

	AuditOpArtifactCreate AuditOperation = "artifact.create"
	AuditOpArtifactUpdate AuditOperation = "artifact.update"
	AuditOpArtifactMove   AuditOperation = "artifact.move"
	AuditOpArtifactDelete AuditOperation = "artifact.delete"
	AuditOpArtifactLock   AuditOperation = "artifact.lock"
	AuditOpArtifactUnlock AuditOperation = "artifact.unlock"

	AuditOpMemoryCreate AuditOperation = "memory.create"
	AuditOpMemoryUpdate AuditOperation = "memory.update"
	AuditOpMemoryMove   AuditOperation = "memory.move"
	AuditOpMemoryDelete AuditOperation = "memory.delete"

	AuditOpFeedCreate AuditOperation = "feed.create"
	AuditOpFeedUpdate AuditOperation = "feed.update"
	AuditOpFeedDelete AuditOperation = "feed.delete"

	AuditOpFeedItemCreate    AuditOperation = "feed_item.create"
	AuditOpFeedItemDelete    AuditOperation = "feed_item.delete"
	AuditOpFeedItemArchive   AuditOperation = "feed_item.archive"
	AuditOpFeedItemUnarchive AuditOperation = "feed_item.unarchive"

	AuditOpProjectCreate   AuditOperation = "project.create"
	AuditOpProjectUpdate   AuditOperation = "project.update"
	AuditOpProjectDelete   AuditOperation = "project.delete"
	AuditOpProjectMigrated AuditOperation = "project.migrated"
)

// Authentication and security. The auth.password.* operations are named
// AuditOpAuthLocalCredential* in Go: SonarCloud (go:S2068) treats any string
// constant whose name contains "password" as a hard-coded credential.
//
// #nosec G101 -- the api_key values are operation names, not credentials.
const (
	AuditOpAuthLogin                          AuditOperation = "auth.login"
	AuditOpAuthLoginFailed                    AuditOperation = "auth.login_failed"
	AuditOpAuthLogout                         AuditOperation = "auth.logout"
	AuditOpAuthSetupSessionStarted            AuditOperation = "auth.setup_session.started"
	AuditOpAuthSessionsRevoked                AuditOperation = "auth.sessions.revoked"
	AuditOpAuthSessionEndedByProvider         AuditOperation = "auth.session.ended_by_provider"
	AuditOpAuthAPIKeyCreated                  AuditOperation = "auth.api_key.created"
	AuditOpAuthAPIKeyRevoked                  AuditOperation = "auth.api_key.revoked"
	AuditOpAuthAPIAccessRevoked               AuditOperation = "auth.api_access.revoked"
	AuditOpAuthLocalCredentialSet             AuditOperation = "auth.password.set"
	AuditOpAuthLocalCredentialChanged         AuditOperation = "auth.password.changed"
	AuditOpAuthLocalCredentialRemoved         AuditOperation = "auth.password.removed"
	AuditOpAuthLocalCredentialResetRequested  AuditOperation = "auth.password.reset_requested"
	AuditOpAuthLocalCredentialResetLinkIssued AuditOperation = "auth.password.reset_link_issued"
	AuditOpAuthIdentityLinked                 AuditOperation = "auth.identity.linked"
	AuditOpAuthIdentityUnlinked               AuditOperation = "auth.identity.unlinked"
	AuditOpAuthMCPClientRegistered            AuditOperation = "auth.mcp_client.registered"
	AuditOpAuthMCPConsentGranted              AuditOperation = "auth.mcp_consent.granted"
	AuditOpAuthMCPConsentDenied               AuditOperation = "auth.mcp_consent.denied"
	// AuditOpAuthMCPGrantRevoked is reserved: there is no per-app grant
	// revocation yet, so nothing records it.
	AuditOpAuthMCPGrantRevoked AuditOperation = "auth.mcp_grant.revoked"
	// AuditOpAuthInstanceAdminPromoted and AuditOpAuthInstanceAdminDemoted are a
	// sign-in provider's role mapping making a user an instance admin or
	// removing that (#1644). Metadata: provider_slug, plus matched_value on a
	// promotion and reason on a demotion; a demotion or promotion by the
	// mapping itself also carries trigger, sign_in or refresh (#1648).
	AuditOpAuthInstanceAdminPromoted AuditOperation = "auth.instance_admin.promoted"
	AuditOpAuthInstanceAdminDemoted  AuditOperation = "auth.instance_admin.demoted"
)

// Team administration.
const (
	AuditOpTeamCreated              AuditOperation = "team.created"
	AuditOpTeamUpdated              AuditOperation = "team.updated"
	AuditOpTeamDeleted              AuditOperation = "team.deleted"
	AuditOpTeamInviteSent           AuditOperation = "team.invite.sent"
	AuditOpTeamInviteAccepted       AuditOperation = "team.invite.accepted"
	AuditOpTeamInviteRejected       AuditOperation = "team.invite.rejected"
	AuditOpTeamInviteRevoked        AuditOperation = "team.invite.revoked"
	AuditOpTeamMemberAdded          AuditOperation = "team.member.added"
	AuditOpTeamMemberRoleChanged    AuditOperation = "team.member.role_changed"
	AuditOpTeamMemberRemoved        AuditOperation = "team.member.removed"
	AuditOpTeamOwnershipTransferred AuditOperation = "team.ownership.transferred"
	// A team left for another organization, or came from one (#1784).
	AuditOpTeamMovedOut AuditOperation = "team.moved_out"
	AuditOpTeamMovedIn  AuditOperation = "team.moved_in"
	// AuditOpTeamSettingsUpdated is any team-scoped settings change (#1520):
	// search, AI summary, email/model/embedding providers, freshness, the
	// GitHub App, custom types and statuses. Its metadata names the surface.
	AuditOpTeamSettingsUpdated AuditOperation = "team.settings.updated"
)

// Organization administration.
const (
	// AuditOpOrganizationMemberRoleChanged is a member's organization role
	// changing (#1731). Its metadata names the organization and what caused it.
	AuditOpOrganizationMemberRoleChanged AuditOperation = "organization.member.role_changed"
	// AuditOpOrganizationMemberRemoved is a member removed (#1746). Its metadata
	// lists the teams that changed owner.
	AuditOpOrganizationMemberRemoved AuditOperation = "organization.member.removed"
	// AuditOpOrganizationMemberRestored is a removed member restored (#1747).
	AuditOpOrganizationMemberRestored AuditOperation = "organization.member.restored"
	// AuditOpOrganizationWorkspaceTransferred is a removed member's private
	// workspace turned into a team of the organization (#1747).
	AuditOpOrganizationWorkspaceTransferred AuditOperation = "organization.workspace.transferred"
	// AuditOpOrganizationWorkspacePurged is a removed member's private
	// workspace deleted after the retention. The system does it: no actor.
	AuditOpOrganizationWorkspacePurged AuditOperation = "organization.workspace.purged"
	// AuditOpOrganizationInviteSent is an invitation created or, with the
	// trigger "resend", sent again (#1740).
	AuditOpOrganizationInviteSent    AuditOperation = "organization.invite.sent"
	AuditOpOrganizationInviteRevoked AuditOperation = "organization.invite.revoked"
	// The invited person is the actor of these two (#1741).
	AuditOpOrganizationInviteAccepted AuditOperation = "organization.invite.accepted"
	AuditOpOrganizationInviteRejected AuditOperation = "organization.invite.rejected"
	// AuditOpOrganizationSettingsUpdated is any organization-level settings
	// change (#1753, epic #1727). Its metadata names the surface, as
	// team.settings.updated does.
	AuditOpOrganizationSettingsUpdated AuditOperation = "organization.settings.updated"
	// Teams moved onto the organization's embedding provider (#1756). Someone
	// starts it for one or more teams; the system completes or fails each.
	AuditOpOrganizationEmbeddingSwitchStarted   AuditOperation = "organization.embedding_switch.started"
	AuditOpOrganizationEmbeddingSwitchCompleted AuditOperation = "organization.embedding_switch.completed"
	AuditOpOrganizationEmbeddingSwitchFailed    AuditOperation = "organization.embedding_switch.failed"
	// AuditOpOrganizationTeamSharingUpdated is an organization admin changing
	// who a team is shared with (#1705). Metadata names mode and targets.
	AuditOpOrganizationTeamSharingUpdated AuditOperation = "organization.team.sharing_updated"
)

// Instance administration.
const (
	AuditOpInstanceSettingsUpdated AuditOperation = "instance.settings.updated"
	// AuditOpInstanceUserPurged is an account retired after 30 days without an
	// organization membership (#1748). The system does it: no actor, and no
	// organization.
	AuditOpInstanceUserPurged   AuditOperation = "instance.user.purged"
	AuditOpAdminUserCreated     AuditOperation = "admin.user.created"
	AuditOpAdminUserUpdated     AuditOperation = "admin.user.updated"
	AuditOpAdminUserSuspended   AuditOperation = "admin.user.suspended"
	AuditOpAdminUserUnsuspended AuditOperation = "admin.user.unsuspended"
	AuditOpAdminUserDeleted     AuditOperation = "admin.user.deleted"
	// An instance admin creating or renaming an organization (#1779). Both are
	// instance-level: they name the organization as the resource only.
	AuditOpAdminOrganizationCreated AuditOperation = "admin.organization.created"
	AuditOpAdminOrganizationUpdated AuditOperation = "admin.organization.updated"
	// An instance admin suspending, deleting or re-owning an organization
	// (#1780). Instance-level like the two above.
	AuditOpAdminOrganizationSuspended         AuditOperation = "admin.organization.suspended"
	AuditOpAdminOrganizationReactivated       AuditOperation = "admin.organization.reactivated"
	AuditOpAdminOrganizationDeletionScheduled AuditOperation = "admin.organization.deletion_scheduled"
	AuditOpAdminOrganizationDeletionCancelled AuditOperation = "admin.organization.deletion_cancelled"
	AuditOpAdminOrganizationOwnerAppointed    AuditOperation = "admin.organization.owner_appointed"
	AuditOpAdminTeamMoved                     AuditOperation = "admin.team.moved"
	// AuditOpInstanceOrganizationPurged is an organization deleted for good. The
	// system does it: no actor. The organization's own events are gone with it.
	AuditOpInstanceOrganizationPurged AuditOperation = "instance.organization.purged"
	// The same steps in the organization's own log, for its owners and admins.
	AuditOpOrganizationSuspended         AuditOperation = "organization.suspended"
	AuditOpOrganizationReactivated       AuditOperation = "organization.reactivated"
	AuditOpOrganizationDeletionScheduled AuditOperation = "organization.deletion_scheduled"
	AuditOpOrganizationDeletionCancelled AuditOperation = "organization.deletion_cancelled"
	// AuditOpAdminOrganizationDefaultChanged is an instance admin making another
	// organization the default (#2033). Instance-level only; its metadata names
	// the former and the new default.
	AuditOpAdminOrganizationDefaultChanged AuditOperation = "admin.organization.default_changed"
	// AuditOpOrganizationUpdated is an instance admin changing the organization's
	// slug (#2033), in the organization's own log. It names no other organization.
	AuditOpOrganizationUpdated AuditOperation = "organization.updated"
)

// Authorization and the audit log itself.
const (
	AuditOpAuthzDenied          AuditOperation = "authz.denied"
	AuditOpAuditExport          AuditOperation = "audit.export"
	AuditOpAuditSettingsUpdated AuditOperation = "audit.settings.updated"
)

// allAuditOperations is the closed vocabulary, in the order it is published.
var allAuditOperations = []AuditOperation{
	AuditOpPromptCreate, AuditOpPromptUpdate, AuditOpPromptMove,
	AuditOpPromptDelete, AuditOpPromptLock, AuditOpPromptUnlock,
	AuditOpBlueprintCreate, AuditOpBlueprintUpdate, AuditOpBlueprintMove,
	AuditOpBlueprintDelete, AuditOpBlueprintLock, AuditOpBlueprintUnlock,
	AuditOpArtifactCreate, AuditOpArtifactUpdate, AuditOpArtifactMove,
	AuditOpArtifactDelete, AuditOpArtifactLock, AuditOpArtifactUnlock,
	AuditOpMemoryCreate, AuditOpMemoryUpdate, AuditOpMemoryMove, AuditOpMemoryDelete,
	AuditOpFeedCreate, AuditOpFeedUpdate, AuditOpFeedDelete,
	AuditOpFeedItemCreate, AuditOpFeedItemDelete, AuditOpFeedItemArchive, AuditOpFeedItemUnarchive,
	AuditOpProjectCreate, AuditOpProjectUpdate, AuditOpProjectDelete, AuditOpProjectMigrated,

	AuditOpAuthLogin, AuditOpAuthLoginFailed, AuditOpAuthLogout,
	AuditOpAuthSetupSessionStarted, AuditOpAuthSessionsRevoked, AuditOpAuthSessionEndedByProvider,
	AuditOpAuthAPIKeyCreated, AuditOpAuthAPIKeyRevoked, AuditOpAuthAPIAccessRevoked,
	AuditOpAuthLocalCredentialSet, AuditOpAuthLocalCredentialChanged, AuditOpAuthLocalCredentialRemoved,
	AuditOpAuthLocalCredentialResetRequested, AuditOpAuthLocalCredentialResetLinkIssued,
	AuditOpAuthIdentityLinked, AuditOpAuthIdentityUnlinked,
	AuditOpAuthMCPClientRegistered, AuditOpAuthMCPConsentGranted,
	AuditOpAuthMCPConsentDenied, AuditOpAuthMCPGrantRevoked,
	AuditOpAuthInstanceAdminPromoted, AuditOpAuthInstanceAdminDemoted,

	AuditOpTeamCreated, AuditOpTeamUpdated, AuditOpTeamDeleted,
	AuditOpTeamInviteSent, AuditOpTeamInviteAccepted, AuditOpTeamInviteRejected, AuditOpTeamInviteRevoked,
	AuditOpTeamMemberAdded, AuditOpTeamMemberRoleChanged, AuditOpTeamMemberRemoved,
	AuditOpTeamOwnershipTransferred, AuditOpTeamMovedOut, AuditOpTeamMovedIn, AuditOpTeamSettingsUpdated,

	AuditOpOrganizationMemberRoleChanged, AuditOpOrganizationMemberRemoved,
	AuditOpOrganizationInviteSent, AuditOpOrganizationInviteRevoked,
	AuditOpOrganizationInviteAccepted, AuditOpOrganizationInviteRejected,
	AuditOpOrganizationMemberRestored, AuditOpOrganizationWorkspaceTransferred,
	AuditOpOrganizationWorkspacePurged, AuditOpOrganizationSettingsUpdated,
	AuditOpOrganizationEmbeddingSwitchStarted, AuditOpOrganizationEmbeddingSwitchCompleted,
	AuditOpOrganizationEmbeddingSwitchFailed, AuditOpOrganizationTeamSharingUpdated,

	AuditOpInstanceSettingsUpdated, AuditOpInstanceUserPurged,
	AuditOpAdminUserCreated, AuditOpAdminUserUpdated, AuditOpAdminUserSuspended,
	AuditOpAdminUserUnsuspended, AuditOpAdminUserDeleted,
	AuditOpAdminOrganizationCreated, AuditOpAdminOrganizationUpdated,
	AuditOpAdminOrganizationSuspended, AuditOpAdminOrganizationReactivated,
	AuditOpAdminOrganizationDeletionScheduled, AuditOpAdminOrganizationDeletionCancelled,
	AuditOpAdminOrganizationOwnerAppointed, AuditOpAdminTeamMoved, AuditOpInstanceOrganizationPurged,
	AuditOpOrganizationSuspended, AuditOpOrganizationReactivated,
	AuditOpOrganizationDeletionScheduled, AuditOpOrganizationDeletionCancelled,
	AuditOpAdminOrganizationDefaultChanged, AuditOpOrganizationUpdated,

	AuditOpAuthzDenied, AuditOpAuditExport, AuditOpAuditSettingsUpdated,
}

// AllAuditOperations returns every audit operation. The result is a fresh copy,
// so a caller may sort or modify it.
func AllAuditOperations() []AuditOperation {
	return append([]AuditOperation(nil), allAuditOperations...)
}

// IsValid reports whether o is one of AllAuditOperations.
func (o AuditOperation) IsValid() bool {
	for _, op := range allAuditOperations {
		if op == o {
			return true
		}
	}
	return false
}

// IsValid reports whether t is one of the AuditActor* values.
func (t AuditActorType) IsValid() bool {
	switch t {
	case AuditActorUser, AuditActorSystem, AuditActorAnonymous:
		return true
	}
	return false
}

// IsValid reports whether s is one of the AuditSource* values.
func (s AuditSource) IsValid() bool {
	switch s {
	case AuditSourceWeb, AuditSourceCLI, AuditSourceMCP, AuditSourceAPI, AuditSourceSystem:
		return true
	}
	return false
}

// IsValid reports whether o is one of the AuditOutcome* values.
func (o AuditOutcome) IsValid() bool {
	switch o {
	case AuditOutcomeSuccess, AuditOutcomeDenied, AuditOutcomeFailure:
		return true
	}
	return false
}

// Resource types of auth and security audit events. Resource writes use the
// resource's own type name (prompt, artifact, ...).
const (
	AuditResourceTypeUser        = "user"
	AuditResourceTypeAPIKey      = "api_key"
	AuditResourceTypeOAuthClient = "oauth_client"
	AuditResourceTypeTeam        = "team"
	AuditResourceTypeTeamMember  = "team_member"
	AuditResourceTypeInvitation  = "team_invitation"
	// AuditResourceTypeTeamSettings is a team.settings.updated event; the
	// resource name is the settings surface's label.
	AuditResourceTypeTeamSettings = "team_settings"
	AuditResourceTypeOrganization = "organization"
	// AuditResourceTypeOrganizationMember is a member of an organization; the
	// resource id is the user's.
	AuditResourceTypeOrganizationMember     = "organization_member"
	AuditResourceTypeOrganizationInvitation = "organization_invitation"
	// AuditResourceTypeOrganizationSettings is an organization.settings.updated
	// event; the resource name is the settings surface's label.
	AuditResourceTypeOrganizationSettings = "organization_settings"
)

// AuditEvent is one row of the instance audit log (audit_events).
//
// The ids carry no foreign key and the names are snapshots taken when the event
// was recorded, so a row stays readable after what it names is deleted.
type AuditEvent struct {
	ID          string
	CreatedAt   time.Time
	ActorUserID *string
	// ActorEmail is the actor's address at the time, or the attempted address
	// of a failed sign-in for an unknown account. Empty for a system actor.
	ActorEmail string
	ActorName  string
	ActorType  AuditActorType

	// OrganizationID is the organization the event belongs to, nil for an
	// instance-level event. An event with a team has the team's organization.
	OrganizationID *string

	TeamID      *string
	TeamName    *string
	ProjectID   *string
	ProjectName *string

	Operation AuditOperation

	ResourceType *string
	ResourceID   *string
	ResourceName *string

	Source        AuditSource
	AssistantName *string
	APIKeyID      *string
	APIKeyName    *string

	Outcome AuditOutcome

	// IP and UserAgent are nil when the instance does not capture client info.
	IP        *string
	UserAgent *string
	RequestID *string

	// Metadata is a JSON object, never null: '{}' when there is nothing to add.
	Metadata json.RawMessage
}

// AuditCursor is the keyset position of an audit event in the newest-first
// list: (created_at, id), the list's sort key.
type AuditCursor struct {
	CreatedAt time.Time
	ID        string
}

// AuditEventFilter narrows an audit log listing. Every set field must match
// (AND); a slice matches any of its values (IN); a nil field or an empty slice
// does not filter. OrganizationID is the exception: it always decides which log
// is read.
type AuditEventFilter struct {
	// OrganizationID selects that organization's log, which leaves out members'
	// private workspaces. Nil selects the instance's log, the events of no
	// organization and no team: a caller that forgets it never reads an
	// organization's.
	OrganizationID *string

	ActorUserID  *string
	TeamID       *string
	ProjectID    *string
	ResourceType *string

	Operations []AuditOperation
	Sources    []AuditSource
	Outcomes   []AuditOutcome

	// From is inclusive and To exclusive.
	From *time.Time
	To   *time.Time

	// Query is a case-insensitive substring of resource_name, actor_email or
	// ip. LIKE wildcards in it match literally.
	Query *string

	// Limit is the page size. The repository clamps it to 1..500.
	Limit int

	// After returns only the rows strictly older than this cursor in the list
	// order. Nil starts at the newest row.
	After *AuditCursor
}
