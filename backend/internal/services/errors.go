package services

import (
	"errors"
	"fmt"
	"strings"

	"github.com/vibexp/vibexp/internal/models"
)

// Team Authorization Errors

// ErrTeamNotFound is returned when the requested team does not exist.
var ErrTeamNotFound = errors.New("team not found")

// ErrCannotRemoveTeamOwner is returned when a removal targets the team owner.
// The owner is removable only by deleting the team or transferring ownership
// first; without this an admin could remove the one role above them.
var ErrCannotRemoveTeamOwner = errors.New("cannot remove team owner")

// ErrCannotChangeOwnerRole is returned when a role change targets the team
// owner. Ownership moves only through TransferOwnership.
var ErrCannotChangeOwnerRole = errors.New("cannot change the role of the team owner")

// ErrInvalidMemberRole is returned when a role change requests a role other
// than member or admin — notably owner, which would mint a second owner.
var ErrInvalidMemberRole = errors.New("role must be either member or admin")

// ErrAlreadyTeamOwner is returned when ownership is transferred to the user who
// already owns the team, which would be a no-op demoting the owner to admin.
var ErrAlreadyTeamOwner = errors.New("user already owns this team")

// ErrPermissionDenied is returned when a user's role in a team does not grant
// the permission required for the attempted action. Handlers map it to an RFC
// 9457 FORBIDDEN 403 via errors.NewForbiddenError. Non-membership is reported
// as a denial too, so the error never distinguishes "not a member" from "role
// too low" to a caller.
var ErrPermissionDenied = errors.New("permission denied")

// Relation Errors

// ErrRelationInvalidType is returned when a relation's object (to) type does
// not satisfy the type its relation_type requires (RelationTypeMatrix): e.g. a
// governed-by whose object is not a blueprint, or a supersedes across types.
var ErrRelationInvalidType = errors.New("relation object type not allowed for this relation type")

// ErrRelationSelfLink is returned when a relation's two endpoints are the same
// resource (same type and id); a resource cannot relate to itself.
var ErrRelationSelfLink = errors.New("a resource cannot relate to itself")

// ErrRelationCrossProject is returned when a relation's two endpoints live in
// different projects; relations are within a single project.
var ErrRelationCrossProject = errors.New("relation endpoints must be in the same project")

// ErrRelationResourceNotFound is returned when a relation endpoint does not
// exist in the team (missing or foreign resource).
var ErrRelationResourceNotFound = errors.New("relation resource not found")

// ErrRelationAlreadyConfirmed is returned when confirming a relation that is
// already in the confirmed state.
var ErrRelationAlreadyConfirmed = errors.New("relation is already confirmed")

// Embedding Provider Errors

// ErrProviderNotFound is returned when an embedding provider is not found
var ErrProviderNotFound = errors.New("embedding provider not found")

// ErrProviderAlreadyExists is returned when trying to create a provider that already exists
var ErrProviderAlreadyExists = errors.New("embedding provider already exists")

// ErrLastProviderDelete is returned when trying to delete the last embedding provider
var ErrLastProviderDelete = errors.New("cannot delete the last embedding provider")

// Model Provider Errors

// ErrModelProviderNotFound is returned when a model provider is not found
var ErrModelProviderNotFound = errors.New("model provider not found")

// ErrGitHubAppNotConfigured is returned when a team has no GitHub App
// registered. Callers surface it as a 409: the request is well-formed, the team
// is simply not in a state where it can be served.
var ErrGitHubAppNotConfigured = errors.New("team has no GitHub App configured")

// ErrGitHubAppAlreadyRegistered is returned when the App id belongs to another
// team. A GitHub App has exactly one hook_url, so sharing one across teams would
// leave the second team's webhook permanently dead — hence a 409 rather than a
// silently broken integration.
var ErrGitHubAppAlreadyRegistered = errors.New("GitHub App is already registered by another team")

// ErrGitHubAppConfigExists is returned when the team already has an App. One App
// per team is the design; the caller should edit the existing config instead.
var ErrGitHubAppConfigExists = errors.New("team already has a GitHub App configured")

// ErrGitHubAppConfigConflict is returned when an optimistic-locked update loses
// to a concurrent write. Nothing was mutated; re-read and retry.
var ErrGitHubAppConfigConflict = errors.New("GitHub App configuration was modified concurrently")

// ErrModelProviderAlreadyExists is returned when trying to create a model provider that already exists
var ErrModelProviderAlreadyExists = errors.New("model provider already exists")

// ErrModelProviderConflict is returned when a model provider, or the choice of
// the default one, was changed by someone else at the same time. Nothing was
// stored; re-read and retry.
var ErrModelProviderConflict = errors.New("model provider was modified concurrently")

// ErrModelProviderKeyRequired is returned when an organization's provider would
// send its stored API key to another base_url or provider_type than the one the
// key was entered for (#1754).
var ErrModelProviderKeyRequired = errors.New(
	"api_key is required when base_url or provider_type differs from the stored provider")

// ErrLastModelProviderDelete is returned when trying to delete the last model provider
var ErrLastModelProviderDelete = errors.New("cannot delete the last model provider")

// DuplicateMembersError represents an error when trying to invite members who are already in the team
type DuplicateMembersError struct {
	DuplicateEmails []string
}

// Error implements the error interface
func (e *DuplicateMembersError) Error() string {
	if len(e.DuplicateEmails) == 1 {
		return fmt.Sprintf("User %s is already in the team", e.DuplicateEmails[0])
	}
	return fmt.Sprintf("Users already in team: %s", fmt.Sprintf("%v", e.DuplicateEmails))
}

// NewDuplicateMembersError creates a new DuplicateMembersError
func NewDuplicateMembersError(emails []string) *DuplicateMembersError {
	return &DuplicateMembersError{
		DuplicateEmails: emails,
	}
}

// InviteesNotAllowedError is returned by InviteMembers when the access allowlist
// is active and does not admit some of the invited addresses (#1434). Such an
// invitation could never be accepted, so the whole request is refused before
// anything is created and every rejected address is named.
type InviteesNotAllowedError struct {
	Emails []string
}

// Error implements the error interface
func (e *InviteesNotAllowedError) Error() string {
	return fmt.Sprintf("not permitted by the access allowlist: %s", strings.Join(e.Emails, ", "))
}

// PersonalWorkspaceError is returned when attempting to invite members to a personal workspace
type PersonalWorkspaceError struct {
	TeamID string
}

// Error implements the error interface
func (e *PersonalWorkspaceError) Error() string {
	return "cannot invite members to personal workspace - upgrade to a team plan to enable collaboration"
}

// NewPersonalWorkspaceError creates a new PersonalWorkspaceError
func NewPersonalWorkspaceError(teamID string) *PersonalWorkspaceError {
	return &PersonalWorkspaceError{TeamID: teamID}
}

// TeamHasMembersError is returned when attempting to delete a team with multiple members
type TeamHasMembersError struct {
	TeamID      string
	MemberCount int
}

// Error implements the error interface
func (e *TeamHasMembersError) Error() string {
	return fmt.Sprintf("cannot delete team with active members. Remove all %d members first", e.MemberCount)
}

// NewTeamHasMembersError creates a new TeamHasMembersError
func NewTeamHasMembersError(teamID string, memberCount int) *TeamHasMembersError {
	return &TeamHasMembersError{
		TeamID:      teamID,
		MemberCount: memberCount,
	}
}

// CannotDeletePersonalWorkspaceError is returned when attempting to delete a personal workspace
type CannotDeletePersonalWorkspaceError struct {
	TeamID string
}

// Error implements the error interface
func (e *CannotDeletePersonalWorkspaceError) Error() string {
	return "cannot delete personal workspace"
}

// NewCannotDeletePersonalWorkspaceError creates a new CannotDeletePersonalWorkspaceError
func NewCannotDeletePersonalWorkspaceError(teamID string) *CannotDeletePersonalWorkspaceError {
	return &CannotDeletePersonalWorkspaceError{TeamID: teamID}
}

// InvitationNotFoundError is returned when an invitation cannot be found by token.
type InvitationNotFoundError struct {
	Token string
}

// Error implements the error interface
func (e *InvitationNotFoundError) Error() string {
	return "invitation not found"
}

// NewInvitationNotFoundError creates a new InvitationNotFoundError
func NewInvitationNotFoundError(token string) *InvitationNotFoundError {
	return &InvitationNotFoundError{Token: token}
}

// InvitationExpiredError is returned when an invitation is past its expiry timestamp.
type InvitationExpiredError struct {
	ID string
}

// Error implements the error interface
func (e *InvitationExpiredError) Error() string {
	return "invitation has expired"
}

// NewInvitationExpiredError creates a new InvitationExpiredError
func NewInvitationExpiredError(id string) *InvitationExpiredError {
	return &InvitationExpiredError{ID: id}
}

// InvitationStateError is returned when an invitation is in a non-pending state
// (accepted, rejected, or revoked) and therefore cannot be acted on.
type InvitationStateError struct {
	ID     string
	Status models.InvitationStatus
}

// Error implements the error interface
func (e *InvitationStateError) Error() string {
	switch e.Status {
	case models.InvitationStatusAccepted:
		return "invitation has already been accepted"
	case models.InvitationStatusRejected:
		return "invitation has been rejected"
	case models.InvitationStatusRevoked:
		return "invitation has been revoked"
	default:
		return fmt.Sprintf("invitation is in state %q", string(e.Status))
	}
}

// NewInvitationStateError creates a new InvitationStateError
func NewInvitationStateError(id string, status models.InvitationStatus) *InvitationStateError {
	return &InvitationStateError{ID: id, Status: status}
}

// CannotDeleteLastProjectError is returned when attempting to delete the last project in a team
type CannotDeleteLastProjectError struct {
	TeamID      string
	ProjectSlug string
}

// Error implements the error interface
func (e *CannotDeleteLastProjectError) Error() string {
	return fmt.Sprintf("cannot delete project '%s': teams must have at least one project", e.ProjectSlug)
}

// NewCannotDeleteLastProjectError creates a new CannotDeleteLastProjectError
func NewCannotDeleteLastProjectError(teamID, projectSlug string) *CannotDeleteLastProjectError {
	return &CannotDeleteLastProjectError{
		TeamID:      teamID,
		ProjectSlug: projectSlug,
	}
}

// Team Email Provider Errors

// ErrEncryptionUnavailable is returned when a team email provider operation needs
// the encryption service but it is not configured (Security.EncryptionKey unset,
// so ProvideEncryptionService returned nil). Fail closed: storing a credential in
// plaintext, or sending with one that cannot be decrypted, is worse than refusing.
var ErrEncryptionUnavailable = errors.New("encryption service is not configured")

// LLM completion Errors
//
// The six sentinels below are the COMPLETE classification of a completion
// failure (#1069). LLMService maps every provider fault onto exactly one of them
// and logs the provider's own words server-side, so every consumer branches
// identically and none of them ever sees a raw provider body (#464).

// ErrNoModelProvider is returned when the team has nothing to complete with:
// no provider of the team or its organization by the requested id, or no default
// at either. It is deliberately NOT a fallback signal: the organization's
// default was already considered, and spending credits on a model nobody chose
// is worse than failing.
var ErrNoModelProvider = errors.New("no model provider available for this team")

// ErrProviderUnreachable is returned when the request never got an answer: a
// transport failure, a destination the SSRF guard refused, or a 5xx.
var ErrProviderUnreachable = errors.New("model provider is unreachable")

// ErrProviderUnauthorized is returned when the provider rejected the stored
// credential (401/403). The stored key is stale or wrong; retrying will not help.
var ErrProviderUnauthorized = errors.New("model provider rejected the credentials")

// ErrModelRejected is returned when the provider understood the request and
// refused it (404 on an unknown model, and every other 4xx that is not an auth or
// context-window failure).
var ErrModelRejected = errors.New("model provider rejected the request")

// ErrContextTooLarge is returned when the prompt exceeds the model's context
// window. OpenAI-compatible servers report this as an ordinary 400, so it is
// recognised from the response body rather than the status alone.
var ErrContextTooLarge = errors.New("completion request exceeds the model's context window")

// ErrCompletionTimeout is returned when the completion ran out of time — the
// per-request deadline, the client timeout, or a 408/504 from the provider.
var ErrCompletionTimeout = errors.New("completion timed out")

// Search summary Errors (#1073)

// ErrAISummaryDisabled is returned when AI summaries are switched off for the
// team — by its own settings, or by the instance default it inherits.
var ErrAISummaryDisabled = errors.New("AI summaries are disabled for this team")

// ErrAISummaryNoResults is returned when the search found no documents, so there
// is nothing to ground a summary in. Asking the model anyway would invite an
// answer from its own training data, which is exactly what grounding prevents.
var ErrAISummaryNoResults = errors.New("the search returned no documents to summarize")

// ErrTeamEmailProviderValidation matches any TeamEmailProviderValidationError via
// errors.Is, so handlers can detect "this is a 400 with field details" without
// depending on the concrete type.
var ErrTeamEmailProviderValidation = errors.New("team email provider configuration is invalid")

// FieldError names one invalid request field and why. Services are HTTP-agnostic,
// so this carries the detail a handler needs to build an RFC 9457 validation
// response without the services package importing internal/errors.
type FieldError struct {
	Field   string
	Message string
}

// TeamEmailProviderValidationError reports one or more invalid fields in a team
// email provider request. It is returned before any repository or network access,
// so a rejected configuration is never partially applied.
type TeamEmailProviderValidationError struct {
	Fields []FieldError
}

// Error implements the error interface.
func (e *TeamEmailProviderValidationError) Error() string {
	if len(e.Fields) == 0 {
		return ErrTeamEmailProviderValidation.Error()
	}
	parts := make([]string, 0, len(e.Fields))
	for _, field := range e.Fields {
		parts = append(parts, field.Field+" "+field.Message)
	}
	return ErrTeamEmailProviderValidation.Error() + ": " + strings.Join(parts, "; ")
}

// Is reports this error as ErrTeamEmailProviderValidation so callers can match
// the category with errors.Is.
func (e *TeamEmailProviderValidationError) Is(target error) bool {
	return target == ErrTeamEmailProviderValidation
}

// Resource Lock Errors

// ResourceLockedError is returned when a write is refused because the resource
// is locked (epic #1285): any delete, and any update that changes a frozen
// field. Handlers map it to a 423 with errors.NewResourceWriteLockedError; the
// MCP tools print Error() as is, so the message names the locker and carries
// the lock comment.
type ResourceLockedError struct {
	// ResourceType is the RelationResourceType* value of the locked resource.
	ResourceType string
	// Field is the frozen field the update tried to change, by its JSON name.
	// It is empty for a delete.
	Field string
	// LockedBy and LockedByName identify the member holding the lock.
	LockedBy     string
	LockedByName string
	// Comment is why the resource was locked, as given by the locker.
	Comment string
}

// Error implements the error interface.
func (e *ResourceLockedError) Error() string {
	action := "cannot delete"
	if e.Field != "" {
		action = "cannot change " + e.Field
	}
	locker := e.LockedByName
	if locker == "" {
		locker = "another member"
	}
	msg := fmt.Sprintf("%s: this %s is locked by %s", action, e.ResourceType, locker)
	if e.Comment != "" {
		msg += fmt.Sprintf(": %q", e.Comment)
	}
	return msg
}
