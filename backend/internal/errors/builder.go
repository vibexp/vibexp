package errors

import (
	"fmt"
	"net/http"
	"strings"
	"time"
)

// NewValidationError creates a validation error with field-level errors
func NewValidationError(detail string, validationErrors []ValidationError) *APIError {
	return &APIError{
		Type:             typeURI(CodeValidationFailed),
		Title:            GetErrorTitle(CodeValidationFailed),
		Status:           http.StatusBadRequest,
		Detail:           detail,
		Code:             CodeValidationFailed,
		ValidationErrors: validationErrors,
	}
}

// NewAuthRequiredError creates an authentication required error
func NewAuthRequiredError(detail string) *APIError {
	return NewAPIError(CodeAuthRequired, GetErrorTitle(CodeAuthRequired), detail, http.StatusUnauthorized)
}

// NewAuthInvalidError creates an invalid authentication error
func NewAuthInvalidError(detail string) *APIError {
	return NewAPIError(CodeAuthInvalid, GetErrorTitle(CodeAuthInvalid), detail, http.StatusUnauthorized)
}

// NewForbiddenError creates a forbidden error
func NewForbiddenError(detail string) *APIError {
	return NewAPIError(CodeForbidden, GetErrorTitle(CodeForbidden), detail, http.StatusForbidden)
}

// NewAccessRestrictedError creates a 403 for a sign-in denied by the access
// allowlist, carrying the stable machine-readable code "access_restricted" the
// frontend branches on.
func NewAccessRestrictedError(detail string) *APIError {
	return NewAPIError(CodeAccessRestricted, GetErrorTitle(CodeAccessRestricted), detail, http.StatusForbidden)
}

// NewResourceNotFoundError creates a resource not found error
func NewResourceNotFoundError(resourceType, detail string) *APIError {
	if detail == "" {
		detail = resourceType + " not found"
	}
	return NewAPIError(CodeResourceNotFound, GetErrorTitle(CodeResourceNotFound), detail, http.StatusNotFound)
}

// NewResourceConflictError reports that the resource was changed by someone
// else at the same time and nothing was stored.
func NewResourceConflictError(resourceType, detail string) *APIError {
	if detail == "" {
		detail = resourceType + " was modified concurrently"
	}
	return NewAPIError(CodeResourceConflict, GetErrorTitle(CodeResourceConflict), detail, http.StatusConflict)
}

// NewResourceExistsError creates a resource already exists error
func NewResourceExistsError(resourceType, detail string) *APIError {
	if detail == "" {
		detail = resourceType + " already exists"
	}
	return NewAPIError(CodeResourceExists, GetErrorTitle(CodeResourceExists), detail, http.StatusConflict)
}

// NewResourceLockedError reports an attempt to lock a resource that already
// carries a lock (#1288). The existing lock is untouched.
func NewResourceLockedError(resourceType string) *APIError {
	return NewAPIError(
		CodeResourceLocked, GetErrorTitle(CodeResourceLocked),
		"This "+resourceType+" is already locked", http.StatusConflict,
	)
}

// NewResourceNotLockedError reports an attempt to unlock a resource that
// carries no lock (#1288).
func NewResourceNotLockedError(resourceType string) *APIError {
	return NewAPIError(
		CodeResourceNotLocked, GetErrorTitle(CodeResourceNotLocked),
		"This "+resourceType+" is not locked", http.StatusConflict,
	)
}

// ResourceWriteLock describes the lock that refused a write, for
// NewResourceWriteLockedError.
type ResourceWriteLock struct {
	// ResourceType is "prompt", "blueprint" or "artifact".
	ResourceType string
	// Field is the frozen field the update tried to change. Empty for a delete.
	Field string
	// LockedByID and LockedByName identify the member holding the lock.
	LockedByID   string
	LockedByName string
	// Comment is why the resource was locked.
	Comment string
}

// NewResourceWriteLockedError reports a delete, or an update changing a frozen
// field, refused because the resource is locked (#1289). The lock is carried in
// the problem's metadata so a client can say who locked the resource and why
// without parsing detail: resource_type, locked_by {user_id, display_name},
// comment, and field when an update was refused.
func NewResourceWriteLockedError(detail string, lock ResourceWriteLock) *APIError {
	err := NewAPIError(
		CodeResourceWriteLocked, GetErrorTitle(CodeResourceWriteLocked), detail, http.StatusLocked,
	)
	err.Metadata = map[string]any{
		"resource_type": lock.ResourceType,
		"locked_by": map[string]any{
			"user_id":      lock.LockedByID,
			"display_name": lock.LockedByName,
		},
		"comment": lock.Comment,
	}
	if lock.Field != "" {
		err.Metadata["field"] = lock.Field
	}
	return err
}

// LockedResource names one locked resource in a NewHasLockedResourcesError.
type LockedResource struct {
	// ResourceType is "prompt", "blueprint" or "artifact".
	ResourceType string `json:"resource_type"`
	ID           string `json:"id"`
	Slug         string `json:"slug"`
	// Title is the artifact or blueprint title, or the prompt name.
	Title string `json:"title"`
}

// NewHasLockedResourcesError reports an indirect delete or move refused
// because it would remove or rewrite locked resources (#1290). The resources
// are carried in the problem's metadata as locked_resources, so a client can
// list what has to be unlocked first without parsing detail. A nil slice is
// sent as an empty array, never null.
func NewHasLockedResourcesError(detail string, resources []LockedResource) *APIError {
	if resources == nil {
		resources = []LockedResource{}
	}
	err := NewAPIError(
		CodeHasLockedResources, GetErrorTitle(CodeHasLockedResources), detail, http.StatusLocked,
	)
	err.Metadata = map[string]any{"locked_resources": resources}
	return err
}

// NewHasLockedResourcesCountError is NewHasLockedResourcesError for a caller who
// may not see the locked resources (#1760): metadata carries locked_count and
// names none.
func NewHasLockedResourcesCountError(detail string, count int) *APIError {
	err := NewAPIError(
		CodeHasLockedResources, GetErrorTitle(CodeHasLockedResources), detail, http.StatusLocked,
	)
	err.Metadata = map[string]any{"locked_count": count}
	return err
}

// NewInternalError creates an internal server error
func NewInternalError(detail string) *APIError {
	if detail == "" {
		detail = "An internal error occurred"
	}
	return NewAPIError(CodeInternalError, GetErrorTitle(CodeInternalError), detail, http.StatusInternalServerError)
}

// NewBadRequestError creates a bad request error
func NewBadRequestError(detail string) *APIError {
	return NewAPIError(CodeBadRequest, GetErrorTitle(CodeBadRequest), detail, http.StatusBadRequest)
}

// NewIDPAuthError creates a 401 error for identity-provider authentication
// failures (token exchange failure, invalid OIDC response, etc.).
// Provider-agnostic — use this for any new IDP integration.
func NewIDPAuthError(detail string) *APIError {
	return NewAPIError(CodeIDPAuthFailed, GetErrorTitle(CodeIDPAuthFailed), detail, http.StatusUnauthorized)
}

// NewServiceUnavailableError creates a 503 Service Unavailable error.
// Use for transient failures (upstream IDP outage, downstream timeout)
// where the client should retry. Distinct from 500 which signals a bug.
func NewServiceUnavailableError(detail string) *APIError {
	return NewAPIError(
		CodeServiceUnavailable,
		GetErrorTitle(CodeServiceUnavailable),
		detail,
		http.StatusServiceUnavailable,
	)
}

// NewDatabaseError creates a database error
func NewDatabaseError(detail string) *APIError {
	if detail == "" {
		detail = "Database operation failed"
	}
	return NewAPIError(CodeDatabaseError, GetErrorTitle(CodeDatabaseError), detail, http.StatusInternalServerError)
}

// NewDuplicateMembersError creates an error for duplicate team members with email list
func NewDuplicateMembersError(duplicateEmails []string) *APIError {
	detail := fmt.Sprintf("Users already in team: %s", strings.Join(duplicateEmails, ", "))
	return &APIError{
		Type:            typeURI(CodeDuplicateMembers),
		Title:           GetErrorTitle(CodeDuplicateMembers),
		Status:          http.StatusConflict,
		Detail:          detail,
		Code:            CodeDuplicateMembers,
		Timestamp:       time.Now().UTC().Format(time.RFC3339),
		DuplicateEmails: duplicateEmails,
	}
}

// Embedding Provider Errors

// NewProviderNotFoundError creates an embedding provider not found error
func NewProviderNotFoundError(providerID string) *APIError {
	detail := "Embedding provider not found"
	if providerID != "" {
		detail = fmt.Sprintf("Embedding provider with ID '%s' not found", providerID)
	}
	return NewAPIError(CodeProviderNotFound, GetErrorTitle(CodeProviderNotFound), detail, http.StatusNotFound)
}

// NewProviderAlreadyExistsError creates an embedding provider already exists error
func NewProviderAlreadyExistsError(providerName string) *APIError {
	detail := "Embedding provider already exists"
	if providerName != "" {
		detail = fmt.Sprintf("Embedding provider '%s' already exists", providerName)
	}
	return NewAPIError(CodeProviderAlreadyExists, GetErrorTitle(CodeProviderAlreadyExists), detail, http.StatusConflict)
}

// NewGitHubAppNotConfiguredError reports that the team has no GitHub App. It is
// a 409 rather than a 404: the endpoint exists and the team is addressable, it
// is simply not in a state that can serve the request.
func NewGitHubAppNotConfiguredError() *APIError {
	return NewAPIError(
		CodeGitHubAppNotConfigured,
		GetErrorTitle(CodeGitHubAppNotConfigured),
		"This team has no GitHub App configured",
		http.StatusConflict,
	)
}

// NewGitHubAppAlreadyRegisteredError reports that another team or an
// organization already registered this App. A GitHub App has exactly one hook_url, so two owners
// sharing one would leave the second one's webhook dead.
func NewGitHubAppAlreadyRegisteredError() *APIError {
	return NewAPIError(
		CodeGitHubAppAlreadyRegistered,
		GetErrorTitle(CodeGitHubAppAlreadyRegistered),
		"This GitHub App is already registered by another team or organization",
		http.StatusConflict,
	)
}

// NewGitHubAppConfigExistsError reports that the team already has an App
// configured. One App per team is the design; edit the existing config instead.
func NewGitHubAppConfigExistsError() *APIError {
	return NewAPIError(
		CodeGitHubAppConfigExists,
		GetErrorTitle(CodeGitHubAppConfigExists),
		"This team already has a GitHub App configured",
		http.StatusConflict,
	)
}

// NewGitHubAppConfigConflictError reports a lost optimistic-lock race. Nothing
// was mutated; the caller should re-read and retry.
func NewGitHubAppConfigConflictError() *APIError {
	return NewAPIError(
		CodeGitHubAppConfigConflict,
		GetErrorTitle(CodeGitHubAppConfigConflict),
		"The GitHub App configuration was modified concurrently; reload and try again",
		http.StatusConflict,
	)
}

// NewProviderCreateFailedError creates an embedding provider creation failed error
func NewProviderCreateFailedError(detail string) *APIError {
	if detail == "" {
		detail = "Failed to create embedding provider"
	}
	return NewAPIError(
		CodeProviderCreateFailed,
		GetErrorTitle(CodeProviderCreateFailed),
		detail,
		http.StatusInternalServerError,
	)
}

// NewProviderUpdateFailedError creates an embedding provider update failed error
func NewProviderUpdateFailedError(detail string) *APIError {
	if detail == "" {
		detail = "Failed to update embedding provider"
	}
	return NewAPIError(
		CodeProviderUpdateFailed,
		GetErrorTitle(CodeProviderUpdateFailed),
		detail,
		http.StatusInternalServerError,
	)
}

// NewProviderDeleteFailedError creates an embedding provider deletion failed error
func NewProviderDeleteFailedError(detail string) *APIError {
	if detail == "" {
		detail = "Failed to delete embedding provider"
	}
	return NewAPIError(
		CodeProviderDeleteFailed,
		GetErrorTitle(CodeProviderDeleteFailed),
		detail,
		http.StatusInternalServerError,
	)
}

// NewProviderLastDeleteBlockedError creates an error for attempting to delete the last provider
func NewProviderLastDeleteBlockedError() *APIError {
	return NewAPIError(
		CodeProviderLastDeleteBlocked,
		GetErrorTitle(CodeProviderLastDeleteBlocked),
		"Cannot delete the last embedding provider. Please add another provider first.",
		http.StatusBadRequest,
	)
}

// NewProviderValidationError creates an embedding provider validation error with field-level errors
func NewProviderValidationError(detail string, validationErrors []ValidationError) *APIError {
	return &APIError{
		Type:             typeURI(CodeProviderValidationFailed),
		Title:            GetErrorTitle(CodeProviderValidationFailed),
		Status:           http.StatusBadRequest,
		Detail:           detail,
		Code:             CodeProviderValidationFailed,
		ValidationErrors: validationErrors,
		Timestamp:        time.Now().UTC().Format(time.RFC3339),
	}
}

// Model Provider Errors

// NewModelProviderNotFoundError creates a model provider not found error
func NewModelProviderNotFoundError(providerID string) *APIError {
	detail := "Model provider not found"
	if providerID != "" {
		detail = fmt.Sprintf("Model provider with ID '%s' not found", providerID)
	}
	return NewAPIError(
		CodeModelProviderNotFound,
		GetErrorTitle(CodeModelProviderNotFound),
		detail,
		http.StatusNotFound,
	)
}

// NewModelProviderAlreadyExistsError creates a model provider already exists error
func NewModelProviderAlreadyExistsError(providerName string) *APIError {
	detail := "Model provider already exists"
	if providerName != "" {
		detail = fmt.Sprintf("Model provider '%s' already exists", providerName)
	}
	return NewAPIError(
		CodeModelProviderAlreadyExists,
		GetErrorTitle(CodeModelProviderAlreadyExists),
		detail,
		http.StatusConflict,
	)
}

// NewModelProviderCreateFailedError creates a model provider creation failed error
func NewModelProviderCreateFailedError(detail string) *APIError {
	if detail == "" {
		detail = "Failed to create model provider"
	}
	return NewAPIError(
		CodeModelProviderCreateFailed,
		GetErrorTitle(CodeModelProviderCreateFailed),
		detail,
		http.StatusInternalServerError,
	)
}

// NewModelProviderUpdateFailedError creates a model provider update failed error
func NewModelProviderUpdateFailedError(detail string) *APIError {
	if detail == "" {
		detail = "Failed to update model provider"
	}
	return NewAPIError(
		CodeModelProviderUpdateFailed,
		GetErrorTitle(CodeModelProviderUpdateFailed),
		detail,
		http.StatusInternalServerError,
	)
}

// NewModelProviderDeleteFailedError creates a model provider deletion failed error
func NewModelProviderDeleteFailedError(detail string) *APIError {
	if detail == "" {
		detail = "Failed to delete model provider"
	}
	return NewAPIError(
		CodeModelProviderDeleteFailed,
		GetErrorTitle(CodeModelProviderDeleteFailed),
		detail,
		http.StatusInternalServerError,
	)
}

// NewModelProviderLastDeleteBlockedError creates an error for attempting to delete the last provider
func NewModelProviderLastDeleteBlockedError() *APIError {
	return NewAPIError(
		CodeModelProviderLastDeleteBlocked,
		GetErrorTitle(CodeModelProviderLastDeleteBlocked),
		"Cannot delete the last model provider. Please add another provider first.",
		http.StatusBadRequest,
	)
}

// NewModelProviderValidationError creates a model provider validation error with field-level errors
func NewModelProviderValidationError(detail string, validationErrors []ValidationError) *APIError {
	return &APIError{
		Type:             typeURI(CodeModelProviderValidationFailed),
		Title:            GetErrorTitle(CodeModelProviderValidationFailed),
		Status:           http.StatusBadRequest,
		Detail:           detail,
		Code:             CodeModelProviderValidationFailed,
		ValidationErrors: validationErrors,
		Timestamp:        time.Now().UTC().Format(time.RFC3339),
	}
}

// User Preferences Errors

// NewPreferencesUpdateFailedError creates a user preferences update failed error
func NewPreferencesUpdateFailedError(detail string) *APIError {
	if detail == "" {
		detail = "Failed to update user preferences"
	}
	return NewAPIError(
		CodePreferencesUpdateFailed,
		GetErrorTitle(CodePreferencesUpdateFailed),
		detail,
		http.StatusInternalServerError,
	)
}

// NewDateValidationError creates a date validation error with format example
func NewDateValidationError(fieldName, providedValue string) *APIError {
	detail := fmt.Sprintf(
		"Invalid '%s' date format. Expected YYYY-MM-DD format, got '%s'. Example: '2024-01-15'",
		fieldName,
		providedValue,
	)
	validationErrors := []ValidationError{
		{
			Field:      fieldName,
			Message:    fmt.Sprintf("Invalid date format, expected YYYY-MM-DD, got '%s'", providedValue),
			Code:       "INVALID_FORMAT",
			Constraint: "YYYY-MM-DD",
		},
	}
	return NewValidationError(detail, validationErrors)
}

// NewDateRangeError creates a date range validation error
func NewDateRangeError() *APIError {
	detail := "'from' date must be before 'to' date"
	validationErrors := []ValidationError{
		{
			Field:   "from",
			Message: "'from' date must be before 'to' date",
			Code:    "INVALID_RANGE",
		},
		{
			Field:   "to",
			Message: "'to' date must be after 'from' date",
			Code:    "INVALID_RANGE",
		},
	}
	return NewValidationError(detail, validationErrors)
}

// NewTeamEmailProviderNotConfiguredError reports that the team has no email
// provider of its own. It is a 409 rather than a 404: the endpoint exists and the
// team is addressable, it is simply not in a state that can serve the request.
//
// Note that GET never returns this — a team inheriting a provider is a
// valid state that GET describes rather than refuses.
func NewTeamEmailProviderNotConfiguredError() *APIError {
	return NewAPIError(
		CodeTeamEmailProviderNotConfigured,
		GetErrorTitle(CodeTeamEmailProviderNotConfigured),
		"This team has no email provider configured",
		http.StatusConflict,
	)
}

// NewTeamEmailProviderValidationError reports an invalid email provider
// configuration with the offending fields.
func NewTeamEmailProviderValidationError(detail string, validationErrors []ValidationError) *APIError {
	err := NewAPIError(
		CodeTeamEmailProviderValidationFailed,
		GetErrorTitle(CodeTeamEmailProviderValidationFailed),
		detail,
		http.StatusBadRequest,
	)
	err.ValidationErrors = validationErrors
	return err
}

// NewTeamEmailProviderUpdateFailedError reports that storing the configuration
// failed for a reason the caller cannot fix.
func NewTeamEmailProviderUpdateFailedError(detail string) *APIError {
	return NewAPIError(
		CodeTeamEmailProviderUpdateFailed,
		GetErrorTitle(CodeTeamEmailProviderUpdateFailed),
		detail,
		http.StatusInternalServerError,
	)
}

// NewTeamEmailProviderDeleteFailedError reports that removing the configuration
// failed for a reason the caller cannot fix.
func NewTeamEmailProviderDeleteFailedError(detail string) *APIError {
	return NewAPIError(
		CodeTeamEmailProviderDeleteFailed,
		GetErrorTitle(CodeTeamEmailProviderDeleteFailed),
		detail,
		http.StatusInternalServerError,
	)
}

// NewInstanceEmailProviderNotConfiguredError reports that the instance has no
// email provider stored. Like the team error it is a 409, not a 404: the
// endpoint exists, the instance is simply not in a state that can serve the
// request (#1189).
func NewInstanceEmailProviderNotConfiguredError() *APIError {
	return NewAPIError(
		CodeInstanceEmailProviderNotConfigured,
		GetErrorTitle(CodeInstanceEmailProviderNotConfigured),
		"The instance has no email provider configured",
		http.StatusConflict,
	)
}

// NewInstanceEmailProviderValidationError reports an invalid instance email
// provider configuration with the offending fields (#1189).
func NewInstanceEmailProviderValidationError(detail string, validationErrors []ValidationError) *APIError {
	err := NewAPIError(
		CodeInstanceEmailProviderValidationFailed,
		GetErrorTitle(CodeInstanceEmailProviderValidationFailed),
		detail,
		http.StatusBadRequest,
	)
	err.ValidationErrors = validationErrors
	return err
}

// NewOrganizationEmailProviderValidationError reports an invalid organization
// email provider configuration with the offending fields (#1758).
func NewOrganizationEmailProviderValidationError(detail string, validationErrors []ValidationError) *APIError {
	err := NewAPIError(
		CodeOrganizationEmailProviderValidationFailed,
		GetErrorTitle(CodeOrganizationEmailProviderValidationFailed),
		detail,
		http.StatusBadRequest,
	)
	err.ValidationErrors = validationErrors
	return err
}

// NewInstanceSettingsValidationError reports instance search or AI summary
// settings outside their bounds, with the offending fields (#1200).
func NewInstanceSettingsValidationError(detail string, validationErrors []ValidationError) *APIError {
	err := NewAPIError(
		CodeInstanceSettingsValidationFailed,
		GetErrorTitle(CodeInstanceSettingsValidationFailed),
		detail,
		http.StatusBadRequest,
	)
	err.ValidationErrors = validationErrors
	return err
}

// NewInstanceSettingsVersionConflictError reports that an instance settings
// save carried an expected_version that no longer matches the stored settings
// (#1200): someone else changed them since the caller read them.
func NewInstanceSettingsVersionConflictError() *APIError {
	return NewAPIError(
		CodeInstanceSettingsVersionConflict,
		GetErrorTitle(CodeInstanceSettingsVersionConflict),
		"The settings were changed since they were read; reload them and try again",
		http.StatusConflict,
	)
}

// Instance authentication settings errors (#1238)

// NewInstanceAuthProviderConflictError reports a sign-in provider that cannot
// be created because it collides with a stored one: its slug is taken, or a
// second google or github provider was sent.
func NewInstanceAuthProviderConflictError() *APIError {
	return NewAPIError(
		CodeInstanceAuthProviderConflict,
		GetErrorTitle(CodeInstanceAuthProviderConflict),
		"A provider with this slug already exists, or a second google or github provider was sent",
		http.StatusConflict,
	)
}

// NewLockoutRiskError reports an authentication settings change refused
// because it could lock sign-in out. reason is machine-readable and carried in
// the problem's metadata, so a client can explain the risk before re-sending
// the change with confirm_lockout_risk.
func NewLockoutRiskError(reason, detail string) *APIError {
	err := NewAPIError(CodeLockoutRisk, GetErrorTitle(CodeLockoutRisk), detail, http.StatusConflict)
	err.Metadata = map[string]any{"reason": reason}
	return err
}

// NewOrganizationMembersExistError reports invited addresses that already belong
// to members of the organization (#1740).
func NewOrganizationMembersExistError(emails []string) *APIError {
	apiErr := NewDuplicateMembersError(emails)
	apiErr.Detail = "Already members of this organization: " + strings.Join(emails, ", ")
	return apiErr
}

// NewInvitationNotPendingError reports a change to an organization invitation
// that was already accepted, rejected or revoked (#1740).
func NewInvitationNotPendingError() *APIError {
	return NewAPIError(CodeInvitationNotPending, GetErrorTitle(CodeInvitationNotPending),
		"The invitation was already accepted, rejected or revoked", http.StatusConflict)
}

// NewLastOrganizationOwnerError reports a role change that would leave an
// organization without an owner (#1739).
func NewLastOrganizationOwnerError() *APIError {
	return NewAPIError(CodeLastOrganizationOwner, GetErrorTitle(CodeLastOrganizationOwner),
		"An organization needs at least one owner. Make someone else an owner first.", http.StatusConflict)
}

// metadataOrganizationID names the organization in a problem's metadata.
const (
	metadataOrganizationID = "organization_id"
	metadataSetting        = "setting"
)

// NewTeamOverrideNotAllowedError reports a team settings write refused because
// settings are managed at the organization level and locked at team level
// (#1753, #1994). The group and the organization are carried in the problem's
// metadata (setting_group, organization_id), so a client can say what the
// organization manages without parsing detail.
func NewTeamOverrideNotAllowedError(settingGroup, organizationID string) *APIError {
	err := NewAPIError(CodeTeamOverrideNotAllowed, GetErrorTitle(CodeTeamOverrideNotAllowed),
		fmt.Sprintf("Team-level %q settings are locked. Manage %q in your organization's settings instead.",
			settingGroup, settingGroup),
		http.StatusForbidden)
	err.Metadata = map[string]any{"setting_group": settingGroup, metadataOrganizationID: organizationID}
	return err
}

// NewTeamOverrideSwitchIrreversibleError reports a team override policy update
// refused because one or more groups were already switched to the organization
// and cannot be turned back on (#1994).
func NewTeamOverrideSwitchIrreversibleError(groups []string) *APIError {
	err := NewAPIError(CodeTeamOverrideSwitchIrreversible, GetErrorTitle(CodeTeamOverrideSwitchIrreversible),
		fmt.Sprintf("Switching to organization settings is one-way; cannot turn team overrides back on for: %s.",
			strings.Join(groups, ", ")),
		http.StatusConflict)
	err.Metadata = map[string]any{"setting_groups": groups}
	return err
}

// NewOrganizationSettingAlreadyExistsError reports a copy-from-team request
// refused because the organization already has its own setting and replace was
// not requested (#1995).
func NewOrganizationSettingAlreadyExistsError(setting string) *APIError {
	err := NewAPIError(CodeOrganizationSettingAlreadyExists, GetErrorTitle(CodeOrganizationSettingAlreadyExists),
		fmt.Sprintf("The organization already has %s configured. Pass replace=true to overwrite it.", setting),
		http.StatusConflict)
	err.Metadata = map[string]any{metadataSetting: setting}
	return err
}

// NewSourceTeamSettingNotFoundError reports a copy-from-team request refused
// because the source shared team has no stored value for that setting (#1995).
func NewSourceTeamSettingNotFoundError(setting string) *APIError {
	err := NewAPIError(CodeSourceTeamSettingNotFound, GetErrorTitle(CodeSourceTeamSettingNotFound),
		fmt.Sprintf("The source team has no stored %s to copy.", setting),
		http.StatusNotFound)
	err.Metadata = map[string]any{metadataSetting: setting}
	return err
}

// Search summary errors (#1073)

// NewAISummaryError builds one of the classified search summary errors. The
// detail is fixed per code on purpose: a summary failure must never echo what
// the model provider said, which can name internal hosts (#464).
func NewAISummaryError(code string) *APIError {
	status, detail := aiSummaryErrorShape(code)
	return NewAPIError(code, GetErrorTitle(code), detail, status)
}

// aiSummaryErrorShape returns the status and client-facing detail for a search
// summary error code. An unknown code is an internal error.
func aiSummaryErrorShape(code string) (int, string) {
	switch code {
	case CodeAISummaryDisabled:
		return http.StatusConflict, "AI summaries are disabled for this team"
	case CodeAISummaryNoProvider:
		return http.StatusConflict, "This team has no model provider it can use for AI summaries"
	case CodeAISummaryNoResults:
		return http.StatusUnprocessableEntity, "The search returned no documents to summarize"
	case CodeAISummaryProviderUnreachable:
		return http.StatusBadGateway, "The model provider could not be reached"
	case CodeAISummaryUnauthorized:
		return http.StatusBadGateway, "The model provider rejected the configured credentials"
	case CodeAISummaryModelError:
		return http.StatusBadGateway, "The model provider rejected the summary request"
	case CodeAISummaryTimeout:
		return http.StatusGatewayTimeout, "The model provider did not answer in time"
	default:
		return http.StatusInternalServerError, "Failed to generate the summary"
	}
}
