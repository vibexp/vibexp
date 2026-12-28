package services

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"strings"

	"github.com/vibexp/vibexp/internal/authz"
	"github.com/vibexp/vibexp/internal/models"
	"github.com/vibexp/vibexp/internal/repositories"
	"github.com/vibexp/vibexp/internal/services/audit"
)

// Shared copy-from-team pattern for organization settings (#1995, #1996-#2000).
//
// Every copy operation accepts source_team_id and replace, requires
// org.settings.update, refuses a private workspace or a team of another
// organization identically to an unknown team, refuses overwriting an existing
// organization value unless replace is true, and writes one
// organization.settings.updated audit event naming the source team (with no
// secrets).

var (
	// ErrOrganizationCopySourceTeamNotFound is returned when source_team_id is
	// unknown, is a private workspace, or belongs to another organization.
	ErrOrganizationCopySourceTeamNotFound = errors.New("source team not found in organization")
	// ErrOrganizationSettingAlreadyExists is wrapped by
	// OrganizationSettingAlreadyExistsError when the organization already holds
	// a value and replace was not requested.
	ErrOrganizationSettingAlreadyExists = errors.New("organization setting already exists")
	// ErrSourceTeamSettingNotFound is wrapped by SourceTeamSettingNotFoundError
	// when the source shared team has no stored value for the setting.
	ErrSourceTeamSettingNotFound = errors.New("source team has no stored setting")
)

// OrganizationSettingAlreadyExistsError names the setting that already exists
// on the organization when replace is false.
type OrganizationSettingAlreadyExistsError struct {
	Setting string
}

// Error implements error.
func (e *OrganizationSettingAlreadyExistsError) Error() string {
	return fmt.Sprintf("organization already has %s configured; pass replace=true to overwrite", e.Setting)
}

// Unwrap makes errors.Is(err, ErrOrganizationSettingAlreadyExists) hold.
func (e *OrganizationSettingAlreadyExistsError) Unwrap() error {
	return ErrOrganizationSettingAlreadyExists
}

// SourceTeamSettingNotFoundError names the setting that the source team does
// not have stored.
type SourceTeamSettingNotFoundError struct {
	Setting string
}

// Error implements error.
func (e *SourceTeamSettingNotFoundError) Error() string {
	return fmt.Sprintf("source team has no stored %s to copy", e.Setting)
}

// Unwrap makes errors.Is(err, ErrSourceTeamSettingNotFound) hold.
func (e *SourceTeamSettingNotFoundError) Unwrap() error {
	return ErrSourceTeamSettingNotFound
}

// OrganizationSettingsCopyInput is the common request shape for copying a
// team-level setting to the organization.
type OrganizationSettingsCopyInput struct {
	SourceTeamID string
	Replace      bool
}

// Metadata keys added to organization.settings.updated events for copies.
const (
	orgSettingsCopyMetaSourceTeamID   = "source_team_id"
	orgSettingsCopyMetaSourceTeamName = "source_team_name"
	orgSettingsCopyMetaReplaced       = "replaced"
)

// resolveCopySourceTeam authorizes org.settings.update on organizationID and
// returns sourceTeamID only when it is a shared team of organizationID. A
// private workspace, a team of another organization, and an unknown ID all
// return ErrOrganizationCopySourceTeamNotFound.
func resolveCopySourceTeam(
	ctx context.Context,
	authorizer OrganizationAuthorizationServiceInterface,
	teams repositories.TeamRepository,
	userID, organizationID, sourceTeamID string,
) (*models.Team, error) {
	if err := authorizer.Can(ctx, userID, organizationID, authz.OrganizationSettingsUpdate); err != nil {
		return nil, err
	}
	if sourceTeamID == "" {
		return nil, ErrOrganizationCopySourceTeamNotFound
	}
	team, err := teams.GetByID(ctx, sourceTeamID)
	if errors.Is(err, repositories.ErrTeamNotFound) {
		return nil, ErrOrganizationCopySourceTeamNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("load copy source team: %w", err)
	}
	if team == nil || team.IsPersonal || team.OrganizationID != organizationID {
		return nil, ErrOrganizationCopySourceTeamNotFound
	}
	return team, nil
}

// requireReplaceIfExists refuses overwriting an existing organization setting
// unless replace is true.
func requireReplaceIfExists(exists, replace bool, setting string) error {
	if exists && !replace {
		return &OrganizationSettingAlreadyExistsError{Setting: setting}
	}
	return nil
}

// organizationSettingsCopyAudit describes the audit event of one copy-from-team
// operation. Callers pass only non-secret fields in Before/After and list any
// secret field names in Withheld.
type organizationSettingsCopyAudit struct {
	OrganizationID string
	ActorID        string
	Surface        string
	SourceTeam     *models.Team
	Replaced       bool
	Before         map[string]any
	BeforeSource   string
	After          map[string]any
	Withheld       []string
	ExtraDetails   map[string]any
}

// recordOrganizationSettingsCopy records one organization.settings.updated
// audit event with action "copy" and the source team's ID and name.
func recordOrganizationSettingsCopy(
	ctx context.Context, recorder audit.Recorder, entry organizationSettingsCopyAudit,
) {
	details := map[string]any{
		orgSettingsCopyMetaReplaced: entry.Replaced,
	}
	if entry.SourceTeam != nil {
		details[orgSettingsCopyMetaSourceTeamID] = entry.SourceTeam.ID
		details[orgSettingsCopyMetaSourceTeamName] = entry.SourceTeam.Name
	}
	maps.Copy(details, entry.ExtraDetails)

	label := teamSettingsSurfaceLabels[entry.Surface]
	if label == "" {
		label = entry.Surface
	}
	recordOrganizationSettingsChange(ctx, recorder, entry.OrganizationID, label, teamSettingsChange{
		ActorID:      entry.ActorID,
		Surface:      entry.Surface,
		Action:       teamSettingsActionCopy,
		Before:       entry.Before,
		BeforeSource: entry.BeforeSource,
		After:        entry.After,
		Withheld:     entry.Withheld,
		Details:      details,
	})
}

// sameModelProviderIdentity reports whether two model providers represent the
// same endpoint and display name (provider_type, normalized base_url, name)
// (#1996, #1997).
func sameModelProviderIdentity(a, b *models.ModelProvider) bool {
	if a == nil || b == nil {
		return false
	}
	return strings.EqualFold(strings.TrimSpace(a.ProviderType), strings.TrimSpace(b.ProviderType)) &&
		normalizeProviderBaseURL(a.BaseURL) == normalizeProviderBaseURL(b.BaseURL) &&
		strings.TrimSpace(a.Name) == strings.TrimSpace(b.Name)
}

func normalizeProviderBaseURL(raw *string) string {
	if raw == nil {
		return ""
	}
	return strings.TrimRight(strings.TrimSpace(*raw), "/")
}
