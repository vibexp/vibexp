package services

import (
	"context"
	"errors"
	"fmt"
	"slices"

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
	// CreateRule and UpdateRule return ErrInvalidFreshnessRule for a bad rule
	// or invalid target (private workspace, foreign-org team, or mismatched project).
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
	// CopyRulesFromTeam copies a shared team's freshness rules to the
	// organization (#1999). Project-scoped rules keep their project target;
	// whole-team rules target source_team (default) or all_teams.
	CopyRulesFromTeam(
		ctx context.Context, userID, organizationID string, input CopyOrganizationFreshnessRulesInput,
	) ([]*models.OrganizationFreshnessRule, error)
}

// CopyOrganizationFreshnessRulesInput is the request for CopyRulesFromTeam (#1999).
type CopyOrganizationFreshnessRulesInput struct {
	SourceTeamID    string
	WholeTeamTarget models.FreshnessRuleCopyWholeTeamTarget
	RuleIDs         []string
}

// OrganizationFreshnessService implements OrganizationFreshnessServiceInterface.
type OrganizationFreshnessService struct {
	repo         repositories.OrganizationFreshnessRepository
	teams        repositories.TeamRepository
	teamSettings repositories.TeamFreshnessSettingsRepository
	teamRules    repositories.FreshnessRuleRepository
	settings     organizationProfile[models.FreshnessSettingsValues]
}

var _ OrganizationFreshnessServiceInterface = (*OrganizationFreshnessService)(nil)

// NewOrganizationFreshnessService creates the service; a nil recorder audits nothing.
func NewOrganizationFreshnessService(
	repo repositories.OrganizationFreshnessRepository,
	teamSettings repositories.TeamFreshnessSettingsRepository,
	teamRules repositories.FreshnessRuleRepository,
	teams repositories.TeamRepository,
	authorizer OrganizationAuthorizationServiceInterface,
	recorder audit.Recorder,
) *OrganizationFreshnessService {
	return &OrganizationFreshnessService{
		repo:         repo,
		teams:        teams,
		teamSettings: teamSettings,
		teamRules:    teamRules,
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
	src := copySource[models.FreshnessSettingsValues]{
		settingName: "freshness settings", teams: s.teams,
		load: func(ctx context.Context, teamID string) (*models.FreshnessSettingsValues, error) {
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
		transform: func(_ context.Context, _ *models.Team, values models.FreshnessSettingsValues) (
			models.FreshnessSettingsValues, map[string]any, error,
		) {
			if err := ValidateFreshnessSettings(values); err != nil {
				return values, nil, err
			}
			return values, nil, nil
		},
	}
	state, err := s.settings.copyFromTeam(ctx, userID, organizationID, input, src)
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
		return nil, mapOrganizationFreshnessRuleWriteError(err)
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
		return nil, mapOrganizationFreshnessRuleWriteError(err)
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

// CopyRulesFromTeam implements OrganizationFreshnessServiceInterface (#1999).
func (s *OrganizationFreshnessService) CopyRulesFromTeam(
	ctx context.Context, userID, organizationID string, input CopyOrganizationFreshnessRulesInput,
) ([]*models.OrganizationFreshnessRule, error) {
	sourceTeam, err := resolveCopySourceTeam(
		ctx, s.settings.authorizer, s.teams, userID, organizationID, input.SourceTeamID,
	)
	if err != nil {
		return nil, err
	}
	wholeTeamTarget, err := normalizeWholeTeamTarget(input.WholeTeamTarget)
	if err != nil {
		return nil, err
	}
	selected, err := s.selectSourceFreshnessRules(ctx, sourceTeam.ID, input.RuleIDs)
	if err != nil {
		return nil, err
	}

	toCreate := make([]*models.OrganizationFreshnessRule, 0, len(selected))
	for _, src := range selected {
		teamID := &sourceTeam.ID
		var projectID *string
		if src.ProjectID != nil {
			projectID = cloneStringPtr(src.ProjectID)
		} else if wholeTeamTarget == models.FreshnessRuleCopyWholeTeamTargetAllTeams {
			teamID = nil
		}
		rule := &models.OrganizationFreshnessRule{
			OrganizationID: organizationID,
			TeamID:         cloneStringPtr(teamID),
			ProjectID:      projectID,
			ResourceTypes:  slices.Clone(src.ResourceTypes),
			Mediums:        slices.Clone(src.Mediums),
			ThresholdDays:  src.ThresholdDays,
			Enabled:        src.Enabled,
		}
		toCreate = append(toCreate, rule)
	}

	if err = s.repo.CreateRules(ctx, organizationID, toCreate); err != nil {
		return nil, mapOrganizationFreshnessRuleWriteError(err)
	}

	copiedIDs := make([]string, 0, len(toCreate))
	for _, created := range toCreate {
		copiedIDs = append(copiedIDs, created.ID)
	}
	recordOrganizationSettingsCopy(ctx, s.settings.recorder, organizationSettingsCopyAudit{
		OrganizationID: organizationID,
		ActorID:        userID,
		Surface:        teamSettingsSurfaceFreshness,
		SourceTeam:     sourceTeam,
		ExtraDetails: map[string]any{
			"whole_team_target": string(wholeTeamTarget),
			"copied_count":      len(toCreate),
			"copied_rule_ids":   copiedIDs,
		},
	})
	return toCreate, nil
}

func normalizeWholeTeamTarget(
	raw models.FreshnessRuleCopyWholeTeamTarget,
) (models.FreshnessRuleCopyWholeTeamTarget, error) {
	switch raw {
	case "", models.FreshnessRuleCopyWholeTeamTargetSourceTeam:
		return models.FreshnessRuleCopyWholeTeamTargetSourceTeam, nil
	case models.FreshnessRuleCopyWholeTeamTargetAllTeams:
		return models.FreshnessRuleCopyWholeTeamTargetAllTeams, nil
	default:
		return "", fmt.Errorf("%w: whole_team_target must be source_team or all_teams", ErrInvalidFreshnessRule)
	}
}

func (s *OrganizationFreshnessService) selectSourceFreshnessRules(
	ctx context.Context, teamID string, requestedIDs []string,
) ([]*models.FreshnessRule, error) {
	all, err := s.teamRules.ListByTeam(ctx, teamID, false)
	if err != nil {
		return nil, fmt.Errorf("list source team freshness rules: %w", err)
	}
	if len(requestedIDs) == 0 {
		if len(all) == 0 {
			return nil, &SourceTeamSettingNotFoundError{Setting: "freshness rules"}
		}
		return all, nil
	}
	byID := make(map[string]*models.FreshnessRule, len(all))
	for _, r := range all {
		byID[r.ID] = r
	}
	seen := make(map[string]struct{}, len(requestedIDs))
	selected := make([]*models.FreshnessRule, 0, len(requestedIDs))
	for _, id := range requestedIDs {
		if _, dup := seen[id]; dup {
			continue
		}
		seen[id] = struct{}{}
		rule, ok := byID[id]
		if !ok {
			return nil, repositories.ErrFreshnessRuleNotFound
		}
		selected = append(selected, rule)
	}
	return selected, nil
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
	if input.ProjectID != nil && input.TeamID == nil {
		return nil, fmt.Errorf("%w: project_id requires team_id", ErrInvalidFreshnessRule)
	}
	return &models.OrganizationFreshnessRule{
		OrganizationID: organizationID,
		TeamID:         cloneStringPtr(input.TeamID),
		ProjectID:      cloneStringPtr(input.ProjectID),
		ResourceTypes:  input.ResourceTypes,
		Mediums:        input.Mediums,
		ThresholdDays:  input.ThresholdDays,
		Enabled:        input.Enabled,
	}, nil
}

func mapOrganizationFreshnessRuleWriteError(err error) error {
	switch {
	case errors.Is(err, repositories.ErrTeamNotFound):
		return fmt.Errorf("%w: team_id must be a shared team in this organization", ErrInvalidFreshnessRule)
	case errors.Is(err, repositories.ErrFreshnessRuleTargetProjectNotFound):
		return fmt.Errorf("%w: project_id does not belong to the target team", ErrInvalidFreshnessRule)
	default:
		return err
	}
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

// organizationFreshnessRuleAudit is the audited fields of an organization rule,
// including optional team_id and project_id targets, nil for no rule.
func organizationFreshnessRuleAudit(rule *models.OrganizationFreshnessRule) map[string]any {
	if rule == nil {
		return nil
	}
	values := freshnessRuleAuditValues(rule.ForTeam(""))
	values["team_id"] = optionalAuditString(rule.TeamID)
	return values
}
