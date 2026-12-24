package services

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"

	"github.com/vibexp/vibexp/internal/authz"
	"github.com/vibexp/vibexp/internal/models"
	"github.com/vibexp/vibexp/internal/repositories"
	"github.com/vibexp/vibexp/internal/services/audit"
)

// ErrInvalidFreshnessRule is returned when a rule definition is rejected by
// validation. Handlers map it to 400.
var ErrInvalidFreshnessRule = errors.New("invalid freshness rule")

// ErrInvalidFreshnessSettings is returned when freshness settings are rejected
// by validation. Handlers map it to 400.
var ErrInvalidFreshnessSettings = errors.New("invalid freshness settings")

// freshnessRuleResourceTypes and freshnessRuleMediums are the value sets the
// API accepts. They are validated here rather than by database CHECK
// constraints (see migration 013) so widening either is not a migration; they
// must stay in step with the enums in schemas/freshness.yaml, which
// TestSpecEnumsMatchServiceAllowlists enforces (#774).
//
// Note mediums deliberately excludes "api": accesses from generic API clients
// are recorded, but are not offered as rule criteria.
var (
	freshnessRuleResourceTypes = []string{"artifact", "prompt", "blueprint", "memory"}
	freshnessRuleMediums       = []string{"web", "cli", "mcp"}
)

// Upper bounds on the two numeric dimensions, mirroring the schema's `maximum`
// so an out-of-range value is a clean 400 rather than a column overflow the
// database reports as a 500. They also keep both values provably inside the
// int32 the wire format and the columns use.
const (
	// MaxFreshnessThresholdDays is 100 years, mirroring the search-settings
	// half-life cap; past it a rule can never fire.
	MaxFreshnessThresholdDays = 36500
	// MaxFreshnessIntervalSeconds is 365 days; a longer evaluation interval is
	// indistinguishable from disabling evaluation.
	MaxFreshnessIntervalSeconds = 31536000
)

// FreshnessRuleInput is the mutable definition of a rule, shared by create and
// update. A nil ProjectID means "every project in the team"; an empty Mediums
// means "any medium".
type FreshnessRuleInput struct {
	ProjectID     *string
	ResourceTypes []string
	Mediums       []string
	ThresholdDays int
	Enabled       bool
}

// FreshnessServiceInterface manages a team's freshness rules and settings.
//
// Reads take no permission check: the tenancy middleware has already
// established team membership, and every member may see the team's policy.
// Every write authorizes authz.TeamSettingsUpdate — the same permission the
// other settings surfaces use, so no new permission constant enters the
// published `permissions` enum.
type FreshnessServiceInterface interface {
	// ListRules returns the team's rules, those of its organization and which of
	// the two lists applies, each oldest first and never nil.
	ListRules(ctx context.Context, teamID string) (*models.TeamFreshnessRulesView, error)
	// CreateRule validates and stores a new rule. CreateRule, UpdateRule and
	// UpdateSettings return a *TeamOverrideRefusedError when the organization does
	// not let its teams override freshness.
	CreateRule(ctx context.Context, userID, teamID string, input FreshnessRuleInput) (*models.FreshnessRule, error)
	// UpdateRule replaces a rule in full. It returns
	// repositories.ErrFreshnessRuleNotFound when the team has no such rule.
	UpdateRule(ctx context.Context, userID, teamID, ruleID string, input FreshnessRuleInput) (*models.FreshnessRule, error)
	// DeleteRule removes a rule and strips it from any freshness state that
	// matched it. It returns repositories.ErrFreshnessRuleNotFound when the
	// team has no such rule. The organization's rules apply once the last one is
	// gone. It works whatever the override policy says, and so does ResetSettings.
	DeleteRule(ctx context.Context, userID, teamID, ruleID string) error
	// GetSettings returns the team's effective settings with their provenance
	// and the defaults a reset would restore.
	GetSettings(ctx context.Context, teamID string) (*models.TeamFreshnessSettingsView, error)
	// UpdateSettings validates and stores the team's settings, returning the
	// resulting view.
	UpdateSettings(
		ctx context.Context, userID, teamID string, values models.FreshnessSettingsValues,
	) (*models.TeamFreshnessSettingsView, error)
	// ResetSettings removes the team's stored settings so it inherits again.
	// Resetting a team that has none is a no-op, not an error.
	ResetSettings(ctx context.Context, userID, teamID string) error

	// The five reads below back the analytics charts and the audit tab (#734).
	// Like the other reads here they take no userID and perform no permission
	// check: the tenancy middleware has established membership, and every
	// member may see what the engine did.

	// GetOverTimeMetrics returns the daily marked/cleared flows and the
	// reconstructed stale level over the window, zero-filled.
	GetOverTimeMetrics(ctx context.Context, teamID string, rangeDays int) (*models.FreshnessOverTimeMetrics, error)
	// GetByTypeMetrics returns current stale counts for all four resource
	// types, including the types with nothing stale.
	GetByTypeMetrics(ctx context.Context, teamID string) (*models.FreshnessTypeMetrics, error)
	// GetByProjectMetrics returns current stale counts for every project in
	// the team, including projects with nothing stale.
	GetByProjectMetrics(ctx context.Context, teamID string) (*models.FreshnessProjectMetrics, error)
	// GetByRuleMetrics returns how many resources each rule that applies to the
	// team currently marks, including rules matching nothing.
	GetByRuleMetrics(ctx context.Context, teamID string) (*models.FreshnessRuleMetrics, error)
	// ListAudit returns one page of the team's audit log, newest first.
	ListAudit(ctx context.Context, teamID string, page, limit int) (*models.FreshnessAuditPage, error)

	// GetResourceFreshness returns one resource's freshness state, or nil when
	// it is fresh or belongs to another team (#735).
	GetResourceFreshness(
		ctx context.Context, teamID, resourceType, resourceID string,
	) (*models.ResourceFreshnessState, error)
	// ListResourceFreshness returns the freshness state of a page of resources
	// keyed by resource id, in one query. Fresh resources are absent.
	ListResourceFreshness(
		ctx context.Context, teamID, resourceType string, resourceIDs []string,
	) (map[string]*models.ResourceFreshnessState, error)

	// ReconcileSchedules repairs the `freshness_evaluate` schedules of all teams
	// (#768). It is NOT an API
	// operation: the scheduler's reconcile loop is the only caller, so it
	// takes no userID and authorizes nothing, like the evaluator the same loop
	// drives. It satisfies scheduler.Reconciler.
	ReconcileSchedules(ctx context.Context) error
}

// FreshnessService implements FreshnessServiceInterface.
type FreshnessService struct {
	rules     repositories.FreshnessRuleRepository
	freshness repositories.ResourceFreshnessRepository
	settings  repositories.TeamFreshnessSettingsRepository
	audit     repositories.FreshnessAuditRepository
	schedules repositories.FreshnessScheduleRepository
	resolver  *FreshnessResolver
	projects  repositories.ProjectRepository
	authz     AuthorizationServiceInterface
	logger    *slog.Logger
	teamSettingsAuditor
}

var _ FreshnessServiceInterface = (*FreshnessService)(nil)

// FreshnessServiceDeps groups the dependencies injected into FreshnessService.
type FreshnessServiceDeps struct {
	Rules     repositories.FreshnessRuleRepository
	Freshness repositories.ResourceFreshnessRepository
	Settings  repositories.TeamFreshnessSettingsRepository
	Audit     repositories.FreshnessAuditRepository
	Schedules repositories.FreshnessScheduleRepository
	Resolver  *FreshnessResolver
	Projects  repositories.ProjectRepository
	Authz     AuthorizationServiceInterface
	Logger    *slog.Logger
	// AuditRecorder, when set, records rule and settings changes in the
	// instance audit log (#1520).
	AuditRecorder audit.Recorder
}

// freshnessAuditRuleID names the rule in the audit event of a rule change.
const freshnessAuditRuleID = "rule_id"

// NewFreshnessService creates a new FreshnessService.
func NewFreshnessService(deps FreshnessServiceDeps) *FreshnessService {
	return &FreshnessService{
		rules:               deps.Rules,
		freshness:           deps.Freshness,
		settings:            deps.Settings,
		audit:               deps.Audit,
		schedules:           deps.Schedules,
		resolver:            deps.Resolver,
		projects:            deps.Projects,
		authz:               deps.Authz,
		logger:              deps.Logger,
		teamSettingsAuditor: teamSettingsAuditor{recorder: deps.AuditRecorder},
	}
}

// ListRules implements FreshnessServiceInterface.
func (s *FreshnessService) ListRules(ctx context.Context, teamID string) (*models.TeamFreshnessRulesView, error) {
	view, err := s.resolver.Rules(ctx, teamID)
	if err != nil {
		return nil, fmt.Errorf("FreshnessService.ListRules: %w", err)
	}
	return view, nil
}

// authorizeOverride checks the permission and the organization's policy for a
// write that gives the team rules or settings of its own.
func (s *FreshnessService) authorizeOverride(ctx context.Context, userID, teamID string) error {
	if err := s.authz.Can(ctx, userID, teamID, authz.TeamSettingsUpdate); err != nil {
		return err
	}
	return s.resolver.authorizeOverride(ctx, teamID)
}

// CreateRule validates and stores a new rule.
func (s *FreshnessService) CreateRule(
	ctx context.Context, userID, teamID string, input FreshnessRuleInput,
) (*models.FreshnessRule, error) {
	if err := s.authorizeOverride(ctx, userID, teamID); err != nil {
		return nil, err
	}
	if err := s.validateRule(ctx, userID, teamID, input); err != nil {
		return nil, err
	}

	rule := &models.FreshnessRule{
		TeamID:        teamID,
		ProjectID:     input.ProjectID,
		ResourceTypes: input.ResourceTypes,
		Mediums:       input.Mediums,
		ThresholdDays: input.ThresholdDays,
		Enabled:       input.Enabled,
	}
	if err := s.rules.Create(ctx, rule); err != nil {
		return nil, fmt.Errorf("FreshnessService.CreateRule: %w", err)
	}
	s.recordRuleChange(ctx, userID, teamID, rule.ID, teamSettingsActionCreate, nil, rule)
	s.syncSchedule(ctx, teamID)
	return rule, nil
}

// UpdateRule replaces a rule in full.
func (s *FreshnessService) UpdateRule(
	ctx context.Context, userID, teamID, ruleID string, input FreshnessRuleInput,
) (*models.FreshnessRule, error) {
	if err := s.authorizeOverride(ctx, userID, teamID); err != nil {
		return nil, err
	}
	if err := s.validateRule(ctx, userID, teamID, input); err != nil {
		return nil, err
	}

	rule := &models.FreshnessRule{
		ID:            ruleID,
		TeamID:        teamID,
		ProjectID:     input.ProjectID,
		ResourceTypes: input.ResourceTypes,
		Mediums:       input.Mediums,
		ThresholdDays: input.ThresholdDays,
		Enabled:       input.Enabled,
	}
	var before *models.FreshnessRule
	if s.enabled() {
		// Old values for the audit event only; a failed read must not block
		// the update.
		stored, err := s.rules.GetByID(ctx, teamID, ruleID)
		if err != nil {
			s.logger.WarnContext(ctx, "reading a freshness rule for the audit log", "rule_id", ruleID, "error", err)
		}
		before = stored
	}
	if err := s.rules.Update(ctx, rule); err != nil {
		if errors.Is(err, repositories.ErrFreshnessRuleNotFound) {
			return nil, err
		}
		return nil, fmt.Errorf("FreshnessService.UpdateRule: %w", err)
	}
	s.recordRuleChange(ctx, userID, teamID, ruleID, teamSettingsActionUpdate, before, rule)
	s.syncSchedule(ctx, teamID)
	return rule, nil
}

// DeleteRule removes a rule and the references to it held by freshness state.
//
// The strip runs BEFORE the delete deliberately. If the strip succeeds and the
// delete then fails, the rule still exists and the next evaluation run simply
// re-marks what it matches — self-healing. The opposite order fails the other
// way: a deleted rule whose ids were never stripped leaves freshness rows
// pointing at a rule that no longer exists, with nothing to repair them.
func (s *FreshnessService) DeleteRule(ctx context.Context, userID, teamID, ruleID string) error {
	if err := s.authz.Can(ctx, userID, teamID, authz.TeamSettingsUpdate); err != nil {
		return err
	}

	// Scoped by team, so another team's rule id is indistinguishable from a
	// missing one and cannot be probed for existence.
	existing, err := s.rules.GetByID(ctx, teamID, ruleID)
	if err != nil {
		return fmt.Errorf("FreshnessService.DeleteRule: %w", err)
	}
	if existing == nil {
		return repositories.ErrFreshnessRuleNotFound
	}

	if _, err = s.freshness.RemoveRule(ctx, ruleID); err != nil {
		return fmt.Errorf("FreshnessService.DeleteRule: %w", err)
	}

	deleted, err := s.rules.Delete(ctx, teamID, ruleID)
	if err != nil {
		return fmt.Errorf("FreshnessService.DeleteRule: %w", err)
	}
	if !deleted {
		// Lost a race with a concurrent delete; the caller's intent still holds.
		return repositories.ErrFreshnessRuleNotFound
	}
	s.recordRuleChange(ctx, userID, teamID, ruleID, teamSettingsActionDelete, existing, nil)
	s.syncSchedule(ctx, teamID)
	return nil
}

// recordRuleChange records a rule write in the instance audit log. A nil side
// does not exist.
func (s *FreshnessService) recordRuleChange(
	ctx context.Context, userID, teamID, ruleID, action string, before, after *models.FreshnessRule,
) {
	s.record(ctx, teamSettingsChange{
		TeamID: teamID, ActorID: userID, Surface: teamSettingsSurfaceFreshness, Action: action,
		Before: freshnessRuleAuditValues(before), After: freshnessRuleAuditValues(after),
		Details: map[string]any{freshnessAuditRuleID: ruleID},
	})
}

// freshnessRuleAuditValues is the audited field allowlist of a rule, nil for
// no rule. The type and medium lists are joined into one value each.
func freshnessRuleAuditValues(rule *models.FreshnessRule) map[string]any {
	if rule == nil {
		return nil
	}
	return map[string]any{
		"project_id":     optionalAuditString(rule.ProjectID),
		"resource_types": strings.Join(rule.ResourceTypes, ", "),
		"mediums":        strings.Join(rule.Mediums, ", "),
		"threshold_days": rule.ThresholdDays,
		"enabled":        rule.Enabled,
	}
}

// freshnessSettingsAuditValues is the audited field allowlist of the settings.
func freshnessSettingsAuditValues(values models.FreshnessSettingsValues) map[string]any {
	return map[string]any{
		"interval_seconds":      values.IntervalSeconds,
		"reversibility_enabled": values.ReversibilityEnabled,
	}
}

// storedOrInheritedAudit reads the settings a write replaces, for the audit
// event's old side: the team's own row, whether or not it is in effect, or else
// what the team inherits, with the marker of its source (#1551). It is nil when
// nothing is recorded or a read fails: a missing old value must not fail the write.
func (s *FreshnessService) storedOrInheritedAudit(
	ctx context.Context, teamID string,
) (values map[string]any, source string) {
	if !s.enabled() {
		return nil, ""
	}
	own, err := s.resolver.settings.team(ctx, teamID)
	if err != nil {
		s.logger.WarnContext(ctx, "reading team freshness settings for the audit log", "team_id", teamID, "error", err)
		return nil, ""
	}
	if own == nil {
		return s.inheritedAudit(ctx, teamID)
	}
	return freshnessSettingsAuditValues(*own), ""
}

// inheritedAudit is what a team without settings inherits, as audit values; nil
// when nothing is recorded or a read fails.
func (s *FreshnessService) inheritedAudit(
	ctx context.Context, teamID string,
) (values map[string]any, source string) {
	if !s.enabled() {
		return nil, ""
	}
	values, source, err := s.resolver.settings.inheritedAudit(
		ctx, teamID, builtInFreshnessSettings, freshnessSettingsAuditValues)
	if err != nil {
		s.logger.WarnContext(ctx, "reading inherited freshness settings for the audit log",
			"team_id", teamID, "error", err)
		return nil, ""
	}
	return values, source
}

// builtInFreshnessSettings is the last tier: freshness has no instance settings.
func builtInFreshnessSettings(context.Context) (models.FreshnessSettingsValues, error) {
	return models.DefaultFreshnessSettingsValues(), nil
}

// GetSettings returns the team's effective settings and their provenance.
func (s *FreshnessService) GetSettings(
	ctx context.Context, teamID string,
) (*models.TeamFreshnessSettingsView, error) {
	view, err := s.resolver.Settings(ctx, teamID)
	if err != nil {
		return nil, fmt.Errorf("FreshnessService.GetSettings: %w", err)
	}
	return view, nil
}

// UpdateSettings validates and stores the team's settings.
func (s *FreshnessService) UpdateSettings(
	ctx context.Context, userID, teamID string, values models.FreshnessSettingsValues,
) (*models.TeamFreshnessSettingsView, error) {
	if err := s.authorizeOverride(ctx, userID, teamID); err != nil {
		return nil, err
	}
	if err := ValidateFreshnessSettings(values); err != nil {
		return nil, err
	}

	stored := &models.TeamFreshnessSettings{
		TeamID:               teamID,
		IntervalSeconds:      values.IntervalSeconds,
		ReversibilityEnabled: values.ReversibilityEnabled,
	}
	before, beforeSource := s.storedOrInheritedAudit(ctx, teamID)
	if err := s.settings.Upsert(ctx, stored); err != nil {
		return nil, fmt.Errorf("FreshnessService.UpdateSettings: %w", err)
	}
	s.record(ctx, teamSettingsChange{
		TeamID: teamID, ActorID: userID, Surface: teamSettingsSurfaceFreshness, Action: teamSettingsActionUpdate,
		Before: before, BeforeSource: beforeSource, After: freshnessSettingsAuditValues(values),
	})
	s.syncSchedule(ctx, teamID)
	// Read after the write, and fail closed: the settings are stored, but a
	// response with a guessed source would be wrong. A retry is safe.
	view, err := s.resolver.Settings(ctx, teamID)
	if err != nil {
		return nil, fmt.Errorf("FreshnessService.UpdateSettings: %w", err)
	}
	return view, nil
}

// ResetSettings drops the team's stored settings so it inherits again. The
// organization's override policy does not matter here, nor for DeleteRule.
func (s *FreshnessService) ResetSettings(ctx context.Context, userID, teamID string) error {
	if err := s.authz.Can(ctx, userID, teamID, authz.TeamSettingsUpdate); err != nil {
		return err
	}
	before, beforeSource := s.storedOrInheritedAudit(ctx, teamID)
	if err := s.settings.Delete(ctx, teamID); err != nil {
		return fmt.Errorf("FreshnessService.ResetSettings: %w", err)
	}
	after, afterSource := s.inheritedAudit(ctx, teamID)
	s.record(ctx, teamSettingsChange{
		TeamID: teamID, ActorID: userID, Surface: teamSettingsSurfaceFreshness, Action: teamSettingsActionReset,
		Before: before, BeforeSource: beforeSource, After: after, AfterSource: afterSource,
	})
	s.syncSchedule(ctx, teamID)
	return nil
}

// syncSchedule makes the team due after a change of its rules or settings, or
// removes its schedule when nothing is left to evaluate; the conditions are on
// repositories.FreshnessScheduleRepository. The scheduler's timing comes from the
// `schedules` table only, so without this a change has no effect until the next
// regular run.
//
// Failure is logged, not returned. The caller's write has already succeeded and
// is the user-visible outcome; failing it because the schedule could not be
// touched would report a successful rule change as an error. ReconcileSchedules
// repairs what is left behind.
func (s *FreshnessService) syncSchedule(ctx context.Context, teamID string) {
	if err := s.schedules.SyncTeam(ctx, teamID); err != nil {
		s.logger.Error("Failed to sync freshness evaluation schedule",
			"team_id", teamID, "job_type", models.JobTypeFreshnessEvaluate, "error", err)
	}
}

// ReconcileSchedules repairs the `freshness_evaluate` schedules that are missing,
// wrong or no longer needed: after a failed syncSchedule (#768), for a new team
// that inherits its organization's rules, and for a team that moved to another
// organization. Schedules that are right are not touched, so the sweep never
// makes a healthy team due again (#767).
//
// System-invoked (the scheduler's reconcile loop), so there is no user to
// authorize: it takes no userID and performs no permission check, exactly as
// the freshness evaluator the scheduler drives does. It writes nothing the rules
// that apply to a team do not already entitle it to.
func (s *FreshnessService) ReconcileSchedules(ctx context.Context) error {
	written, removed, err := s.schedules.SyncAll(ctx)
	if err != nil {
		return fmt.Errorf("FreshnessService.ReconcileSchedules: %w", err)
	}
	if written > 0 || removed > 0 {
		s.logger.Info("Reconciled freshness evaluation schedules",
			"job_type", models.JobTypeFreshnessEvaluate, "written", written, "removed", removed)
	}
	return nil
}

// validateRule rejects a rule definition, including a project outside the team.
func (s *FreshnessService) validateRule(
	ctx context.Context, userID, teamID string, input FreshnessRuleInput,
) error {
	if err := ValidateFreshnessRuleInput(input); err != nil {
		return err
	}
	if input.ProjectID == nil {
		return nil
	}

	// The schema has a plain FK to projects(id) with no team predicate, so
	// without this check a rule could scope itself to another team's project.
	project, err := s.projects.GetByID(ctx, userID, *input.ProjectID)

	// A missing project is the caller's mistake; anything else is ours. Folding
	// the two together would report a database outage as "your project_id is
	// wrong" — a 400 the caller can never satisfy, with the real cause invisible.
	if err != nil && !errors.Is(err, repositories.ErrProjectNotFoundForRepo) {
		return fmt.Errorf("FreshnessService.validateRule: %w", err)
	}
	if err != nil || project == nil || project.TeamID != teamID {
		return fmt.Errorf("%w: project_id does not belong to this team", ErrInvalidFreshnessRule)
	}
	return nil
}

// ValidateFreshnessRuleInput is the pure rule validator, shared by create and
// update so both reject identically.
func ValidateFreshnessRuleInput(input FreshnessRuleInput) error {
	if input.ThresholdDays <= 0 {
		return fmt.Errorf("%w: threshold_days must be greater than 0", ErrInvalidFreshnessRule)
	}
	if input.ThresholdDays > MaxFreshnessThresholdDays {
		return fmt.Errorf(
			"%w: threshold_days must be at most %d", ErrInvalidFreshnessRule, MaxFreshnessThresholdDays)
	}
	if len(input.ResourceTypes) == 0 {
		return fmt.Errorf("%w: resource_types must not be empty", ErrInvalidFreshnessRule)
	}
	for _, resourceType := range input.ResourceTypes {
		if !slices.Contains(freshnessRuleResourceTypes, resourceType) {
			return fmt.Errorf(
				"%w: resource_types contains unsupported value %q", ErrInvalidFreshnessRule, resourceType)
		}
	}
	for _, medium := range input.Mediums {
		if !slices.Contains(freshnessRuleMediums, medium) {
			return fmt.Errorf("%w: mediums contains unsupported value %q", ErrInvalidFreshnessRule, medium)
		}
	}
	return nil
}

// ValidateFreshnessSettings is the pure settings validator. The floor mirrors
// the CHECK constraint on team_freshness_settings, so a rejected value never
// reaches the database as a constraint violation.
func ValidateFreshnessSettings(values models.FreshnessSettingsValues) error {
	if values.IntervalSeconds < models.MinFreshnessIntervalSeconds {
		return fmt.Errorf(
			"%w: interval_seconds must be at least %d seconds (one hour)",
			ErrInvalidFreshnessSettings, models.MinFreshnessIntervalSeconds,
		)
	}
	if values.IntervalSeconds > MaxFreshnessIntervalSeconds {
		return fmt.Errorf(
			"%w: interval_seconds must be at most %d seconds (365 days)",
			ErrInvalidFreshnessSettings, MaxFreshnessIntervalSeconds,
		)
	}
	return nil
}
