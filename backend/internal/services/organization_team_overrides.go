package services

import (
	"context"
	"errors"
	"fmt"
	"log/slog"

	"github.com/vibexp/vibexp/internal/authz"
	"github.com/vibexp/vibexp/internal/models"
	"github.com/vibexp/vibexp/internal/repositories"
	"github.com/vibexp/vibexp/internal/services/audit"
)

// Team override policy (#1753, epic #1727): per setting group, whether the
// teams of an organization may override the organization's settings.
//
// The policy is one of two things every organization-owned setting needs. The
// other is the precedence itself, models.ResolveSettingSource. A setting
// service asks TeamOverrideChecker before a team write and when it resolves a
// value, so the rule is written once and not per setting.

// ErrTeamOverrideNotAllowed is wrapped by the error a team settings write gets
// when the team's organization does not let teams override that setting group.
var ErrTeamOverrideNotAllowed = errors.New("the organization does not allow teams to override this setting")

// TeamOverrideRefusedError is that error. It names the group and the
// organization, so the API can say what the organization manages.
type TeamOverrideRefusedError struct {
	Group          models.OrganizationSettingGroup
	OrganizationID string
}

// Error implements error.
func (e *TeamOverrideRefusedError) Error() string {
	return fmt.Sprintf("organization %s does not allow teams to override %q settings", e.OrganizationID, e.Group)
}

// Unwrap makes errors.Is(err, ErrTeamOverrideNotAllowed) hold.
func (e *TeamOverrideRefusedError) Unwrap() error {
	return ErrTeamOverrideNotAllowed
}

// TeamOverrideChecker is what a setting service needs from the policy.
type TeamOverrideChecker interface {
	// ForTeam returns the organization of the team and its policy, for a
	// resolver to pass to models.ResolveSettingSource. It returns the
	// repository's ErrTeamNotFound for a team that does not exist.
	ForTeam(ctx context.Context, teamID string) (*models.OrganizationTeamOverridePolicy, error)
	// AuthorizeTeamWrite returns nil when the team's organization lets teams
	// override group, and a *TeamOverrideRefusedError when it does not. It is
	// about the organization's rule only: the caller's own permission in the
	// team is checked separately, by AuthorizationService. A policy that
	// cannot be read is an error, never a yes.
	AuthorizeTeamWrite(ctx context.Context, teamID string, group models.OrganizationSettingGroup) error
}

// TeamOverridePolicyServiceInterface reads and changes an organization's team
// override policy, and answers setting services about it.
type TeamOverridePolicyServiceInterface interface {
	TeamOverrideChecker
	// Get returns the organization's policy. It needs org.settings.update, and
	// returns the errors of OrganizationAuthorizationServiceInterface.Authorize.
	Get(ctx context.Context, userID, organizationID string) (models.TeamOverridePolicy, error)
	// Update replaces the organization's policy and returns the stored one.
	// Same permission and errors as Get. It records one audit event when at
	// least one group changed, and none when the policy stays as it was.
	Update(
		ctx context.Context, userID, organizationID string, policy models.TeamOverridePolicy,
	) (models.TeamOverridePolicy, error)
}

// Metadata of the organization.settings.updated event a policy change records.
// The keys are those of team.settings.updated.
const (
	organizationSettingsSurfaceTeamOverrides = "team_overrides"
	organizationSettingsLabelTeamOverrides   = "Team override policy"
)

// TeamOverridePolicyService implements TeamOverridePolicyServiceInterface.
type TeamOverridePolicyService struct {
	organizations repositories.OrganizationRepository
	authz         OrganizationAuthorizationServiceInterface
	audit         audit.Recorder
	logger        *slog.Logger
}

var _ TeamOverridePolicyServiceInterface = (*TeamOverridePolicyService)(nil)

// NewTeamOverridePolicyService creates the service; a nil recorder audits nothing.
func NewTeamOverridePolicyService(
	organizations repositories.OrganizationRepository, authorizer OrganizationAuthorizationServiceInterface,
	recorder audit.Recorder, logger *slog.Logger,
) *TeamOverridePolicyService {
	return &TeamOverridePolicyService{
		organizations: organizations, authz: authorizer, audit: recorder, logger: logger,
	}
}

// Get implements TeamOverridePolicyServiceInterface.
func (s *TeamOverridePolicyService) Get(
	ctx context.Context, userID, organizationID string,
) (models.TeamOverridePolicy, error) {
	if err := s.authz.Can(ctx, userID, organizationID, authz.OrganizationSettingsUpdate); err != nil {
		return nil, err
	}
	organization, err := s.organizations.GetByID(ctx, organizationID)
	if errors.Is(err, repositories.ErrOrganizationNotFound) {
		return nil, ErrOrganizationNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("get organization: %w", err)
	}
	return models.ParseTeamOverridePolicy(organization.AllowTeamOverrides)
}

// Update implements TeamOverridePolicyServiceInterface.
func (s *TeamOverridePolicyService) Update(
	ctx context.Context, userID, organizationID string, policy models.TeamOverridePolicy,
) (models.TeamOverridePolicy, error) {
	if err := s.authz.Can(ctx, userID, organizationID, authz.OrganizationSettingsUpdate); err != nil {
		return nil, err
	}
	next := policy.Normalized()
	previous, err := s.organizations.ReplaceTeamOverridePolicy(ctx, organizationID, next)
	if errors.Is(err, repositories.ErrOrganizationNotFound) {
		return nil, ErrOrganizationNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("replace team override policy: %w", err)
	}
	if len(previous.ChangedGroups(next)) > 0 {
		s.recordChange(ctx, userID, organizationID, previous, next)
	}
	return next, nil
}

// recordChange records the change after it committed; it never fails the caller.
// The metadata has the shape of team.settings.updated: the surface, the action,
// the changed groups and old and new for each of them.
func (s *TeamOverridePolicyService) recordChange(
	ctx context.Context, userID, organizationID string, previous, next models.TeamOverridePolicy,
) {
	metadata := teamSettingsChangeMetadata(teamSettingsChange{
		Surface: organizationSettingsSurfaceTeamOverrides,
		Action:  teamSettingsActionUpdate,
		Before:  teamOverrideAuditFields(previous),
		After:   teamOverrideAuditFields(next),
	})
	s.logger.Info("Team override policy changed", "organization_id", organizationID, "user_id", userID,
		teamSettingsMetaChangedFields, metadata[teamSettingsMetaChangedFields])
	audit.SafeRecord(ctx, s.audit, audit.Event{
		Operation:      models.AuditOpOrganizationSettingsUpdated,
		Actor:          auditActorID(userID),
		OrganizationID: organizationID,
		ResourceType:   models.AuditResourceTypeOrganizationSettings,
		ResourceName:   organizationSettingsLabelTeamOverrides,
		Metadata:       metadata,
	})
}

// teamOverrideAuditFields is the policy as audit fields: every group by name.
func teamOverrideAuditFields(policy models.TeamOverridePolicy) map[string]any {
	fields := make(map[string]any, len(policy))
	for _, group := range models.AllOrganizationSettingGroups() {
		fields[string(group)] = policy.Allows(group)
	}
	return fields
}

// ForTeam implements TeamOverrideChecker.
func (s *TeamOverridePolicyService) ForTeam(
	ctx context.Context, teamID string,
) (*models.OrganizationTeamOverridePolicy, error) {
	return s.organizations.GetTeamOverridePolicyForTeam(ctx, teamID)
}

// AuthorizeTeamWrite implements TeamOverrideChecker.
func (s *TeamOverridePolicyService) AuthorizeTeamWrite(
	ctx context.Context, teamID string, group models.OrganizationSettingGroup,
) error {
	scope, err := s.ForTeam(ctx, teamID)
	if err != nil {
		return fmt.Errorf("resolve the team override policy: %w", err)
	}
	if !scope.Policy.Allows(group) {
		return &TeamOverrideRefusedError{Group: group, OrganizationID: scope.OrganizationID}
	}
	return nil
}
