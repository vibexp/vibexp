package services

import (
	"context"

	"github.com/vibexp/vibexp/internal/models"
	"github.com/vibexp/vibexp/internal/repositories"
	"github.com/vibexp/vibexp/internal/services/audit"
)

// OrganizationFreshnessServiceInterface manages the freshness settings and rules
// an organization's teams inherit (#1761).
//
// Every method needs org.settings.update and returns the errors of
// OrganizationAuthorizationServiceInterface.Authorize. Every change writes one
// organization.settings.updated audit event and reaches the teams with their next
// evaluation run, which starts soon but not at the same moment for all of them.
type OrganizationFreshnessServiceInterface interface {
	GetSettings(ctx context.Context, userID, organizationID string) (*models.OrganizationFreshnessSettingsView, error)
	// UpdateSettings replaces the settings as a whole. Values out of range are
	// ErrInvalidFreshnessSettings.
	UpdateSettings(
		ctx context.Context, userID, organizationID string, values models.FreshnessSettingsValues,
	) (*models.OrganizationFreshnessSettingsView, error)
	// ResetSettings removes the settings, so the built-in defaults apply. It is a
	// no-op when there are none.
	ResetSettings(ctx context.Context, userID, organizationID string) error
	// CopySettingsFromTeam copies a shared team's stored freshness settings
	// (interval and reversibility, not rules) into the organization (#1996).
	CopySettingsFromTeam(
		ctx context.Context, userID, organizationID string, input OrganizationSettingsCopyInput,
	) (*models.OrganizationFreshnessSettingsView, error)

	// ListRules returns the rules, oldest first, never nil.
	ListRules(ctx context.Context, userID, organizationID string) ([]*models.OrganizationFreshnessRule, error)
	// CreateRule and UpdateRule return ErrInvalidFreshnessRule for a bad rule. They
	// ignore input.ProjectID: a rule covers every project of every team.
	CreateRule(
		ctx context.Context, userID, organizationID string, input FreshnessRuleInput,
	) (*models.OrganizationFreshnessRule, error)
	// UpdateRule replaces the rule as a whole. It and DeleteRule return
	// repositories.ErrFreshnessRuleNotFound when the organization has no such rule.
	UpdateRule(
		ctx context.Context, userID, organizationID, ruleID string, input FreshnessRuleInput,
	) (*models.OrganizationFreshnessRule, error)
	// DeleteRule also removes the rule from the freshness state of every team.
	DeleteRule(ctx context.Context, userID, organizationID, ruleID string) error
}

// OrganizationFreshnessService implements OrganizationFreshnessServiceInterface.
type OrganizationFreshnessService struct {
	repo         repositories.OrganizationFreshnessRepository
	teams        repositories.TeamRepository
	teamSettings repositories.TeamFreshnessSettingsRepository
	settings     organizationProfile[models.FreshnessSettingsValues]
}

var _ OrganizationFreshnessServiceInterface = (*OrganizationFreshnessService)(nil)

// NewOrganizationFreshnessService creates the service; a nil recorder audits nothing.
func NewOrganizationFreshnessService(
	repo repositories.OrganizationFreshnessRepository,
	teamSettings repositories.TeamFreshnessSettingsRepository,
	teams repositories.TeamRepository,
	authorizer OrganizationAuthorizationServiceInterface,
	recorder audit.Recorder,
) *OrganizationFreshnessService {
	return &OrganizationFreshnessService{
		repo:         repo,
		teams:        teams,
		teamSettings: teamSettings,
		settings: organizationProfile[models.FreshnessSettingsValues]{
			authorizer: authorizer, recorder: recorder,
			surface: teamSettingsSurfaceFreshness, audited: freshnessSettingsAuditValues,
			load: repo.GetSettings, store: repo.SaveSettings, remove: repo.DeleteSettings,
			instance: builtInFreshnessSettings,
		},
	}
}

func organizationFreshnessView(
	state organizationProfileState[models.FreshnessSettingsValues],
) *models.OrganizationFreshnessSettingsView {
	return &models.OrganizationFreshnessSettingsView{
		Source: state.Source, Values: state.Values, Defaults: state.InstanceDefaults,
	}
}

// GetSettings implements OrganizationFreshnessServiceInterface.
func (s *OrganizationFreshnessService) GetSettings(
	ctx context.Context, userID, organizationID string,
) (*models.OrganizationFreshnessSettingsView, error) {
	if err := s.settings.authorize(ctx, userID, organizationID); err != nil {
		return nil, err
	}
	state, err := s.settings.read(ctx, organizationID)
	if err != nil {
		return nil, err
	}
	return organizationFreshnessView(state), nil
}

// UpdateSettings implements OrganizationFreshnessServiceInterface.
func (s *OrganizationFreshnessService) UpdateSettings(
	ctx context.Context, userID, organizationID string, values models.FreshnessSettingsValues,
) (*models.OrganizationFreshnessSettingsView, error) {
	if err := s.settings.authorize(ctx, userID, organizationID); err != nil {
		return nil, err
	}
	if err := ValidateFreshnessSettings(values); err != nil {
		return nil, err
	}
	state, err := s.settings.replace(ctx, userID, organizationID, values)
	if err != nil {
		return nil, err
	}
	return organizationFreshnessView(state), nil
}

// ResetSettings implements OrganizationFreshnessServiceInterface.
func (s *OrganizationFreshnessService) ResetSettings(ctx context.Context, userID, organizationID string) error {
	return s.settings.reset(ctx, userID, organizationID)
}

// CopySettingsFromTeam implements OrganizationFreshnessServiceInterface.
func (s *OrganizationFreshnessService) CopySettingsFromTeam(
	ctx context.Context, userID, organizationID string, input OrganizationSettingsCopyInput,
) (*models.OrganizationFreshnessSettingsView, error) {
	state, err := s.settings.copyFromTeam(
		ctx, userID, organizationID, input, "freshness settings", s.teams,
		func(ctx context.Context, teamID string) (*models.FreshnessSettingsValues, error) {
			row, err := s.teamSettings.Get(ctx, teamID)
			if err != nil || row == nil {
				return nil, err
			}
			v := models.FreshnessSettingsValues{
				IntervalSeconds:      row.IntervalSeconds,
				ReversibilityEnabled: row.ReversibilityEnabled,
			}
			return &v, nil
		},
		func(_ context.Context, _ *models.Team, values models.FreshnessSettingsValues) (
			models.FreshnessSettingsValues, map[string]any, error,
		) {
			if err := ValidateFreshnessSettings(values); err != nil {
				return values, nil, err
			}
			return values, nil, nil
		},
	)
	if err != nil {
		return nil, err
	}
	return organizationFreshnessView(state), nil
}

// ListRules implements OrganizationFreshnessServiceInterface.
func (s *OrganizationFreshnessService) ListRules(
	ctx context.Context, userID, organizationID string,
) ([]*models.OrganizationFreshnessRule, error) {
	if err := s.settings.authorize(ctx, userID, organizationID); err != nil {
		return nil, err
	}
	return s.repo.ListRules(ctx, organizationID)
}

// CreateRule implements OrganizationFreshnessServiceInterface.
func (s *OrganizationFreshnessService) CreateRule(
	ctx context.Context, userID, organizationID string, input FreshnessRuleInput,
) (*models.OrganizationFreshnessRule, error) {
	rule, err := s.authorizedRule(ctx, userID, organizationID, input)
	if err != nil {
		return nil, err
	}
	if err := s.repo.CreateRule(ctx, rule); err != nil {
		return nil, err
	}
	s.recordRuleChange(ctx, userID, teamSettingsActionCreate, nil, rule)
	return rule, nil
}

// UpdateRule implements OrganizationFreshnessServiceInterface.
func (s *OrganizationFreshnessService) UpdateRule(
	ctx context.Context, userID, organizationID, ruleID string, input FreshnessRuleInput,
) (*models.OrganizationFreshnessRule, error) {
	rule, err := s.authorizedRule(ctx, userID, organizationID, input)
	if err != nil {
		return nil, err
	}
	rule.ID = ruleID
	previous, err := s.repo.UpdateRule(ctx, rule)
	if err != nil {
		return nil, err
	}
	s.recordRuleChange(ctx, userID, teamSettingsActionUpdate, previous, rule)
	return rule, nil
}

// DeleteRule implements OrganizationFreshnessServiceInterface.
func (s *OrganizationFreshnessService) DeleteRule(ctx context.Context, userID, organizationID, ruleID string) error {
	if err := s.settings.authorize(ctx, userID, organizationID); err != nil {
		return err
	}
	deleted, err := s.repo.DeleteRule(ctx, organizationID, ruleID)
	if err != nil {
		return err
	}
	s.recordRuleChange(ctx, userID, teamSettingsActionDelete, deleted, nil)
	return nil
}

// authorizedRule checks the permission, validates input and builds the rule.
func (s *OrganizationFreshnessService) authorizedRule(
	ctx context.Context, userID, organizationID string, input FreshnessRuleInput,
) (*models.OrganizationFreshnessRule, error) {
	if err := s.settings.authorize(ctx, userID, organizationID); err != nil {
		return nil, err
	}
	if err := ValidateFreshnessRuleInput(input); err != nil {
		return nil, err
	}
	return &models.OrganizationFreshnessRule{
		OrganizationID: organizationID, ResourceTypes: input.ResourceTypes, Mediums: input.Mediums,
		ThresholdDays: input.ThresholdDays, Enabled: input.Enabled,
	}, nil
}

// recordRuleChange records a rule write after it committed; a nil side does not exist.
func (s *OrganizationFreshnessService) recordRuleChange(
	ctx context.Context, userID, action string, before, after *models.OrganizationFreshnessRule,
) {
	subject := after
	if subject == nil {
		subject = before
	}
	s.settings.record(ctx, subject.OrganizationID, teamSettingsChange{
		ActorID: userID, Action: action,
		Before: organizationFreshnessRuleAudit(before), After: organizationFreshnessRuleAudit(after),
		Details: map[string]any{freshnessAuditRuleID: subject.ID},
	})
}

// organizationFreshnessRuleAudit is the audited fields of a team rule without the
// project, nil for no rule.
func organizationFreshnessRuleAudit(rule *models.OrganizationFreshnessRule) map[string]any {
	if rule == nil {
		return nil
	}
	values := freshnessRuleAuditValues(rule.ForTeam(""))
	delete(values, "project_id")
	return values
}
