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

// ErrInvalidSearchSettings is returned when a submitted ranking profile is
// degenerate. Handlers map it to 400.
var ErrInvalidSearchSettings = errors.New("invalid search settings")

// TeamSearchSettingsServiceInterface is the team-level search settings surface.
type TeamSearchSettingsServiceInterface interface {
	// Get returns the settings in effect for the team, reporting whether they
	// come from the team, its organization or the instance. Readable
	// by any team member, so it takes no permission check of its own — team
	// membership is enforced by the tenancy middleware.
	Get(ctx context.Context, teamID string) (*models.TeamSearchSettingsView, error)
	// Update stores a complete replacement profile for the team. Requires
	// authz.TeamSettingsUpdate; returns an ErrInvalidSearchSettings-wrapped
	// error for a degenerate profile, and a *TeamOverrideRefusedError when the
	// organization does not let its teams override the group.
	Update(
		ctx context.Context, userID, teamID string, values models.TeamSearchSettingsValues,
	) (*models.TeamSearchSettingsView, error)
	// Reset drops the team's profile so it inherits again. Requires
	// authz.TeamSettingsUpdate, whatever the override policy says. Resetting a
	// team with no profile is a no-op, not an error.
	Reset(ctx context.Context, userID, teamID string) error
}

// TeamSearchSettingsService implements TeamSearchSettingsServiceInterface.
//
// instance reads the instance ranking defaults per call. They are both the
// last fallback (after the organization's profile) and the `instance_defaults`
// reported on every read, so a client can preview a reset without a second
// request. Get and Update read them through the fail-closed
// InstanceSearchSettingsReader.Get: an unreadable instance row is returned as
// an error rather than reported as the built-in defaults.
type TeamSearchSettingsService struct {
	repo     repositories.TeamSearchSettingsRepository
	tiers    settingTiers[models.TeamSearchSettingsValues]
	authz    AuthorizationServiceInterface
	instance InstanceSearchSettingsReader
	logger   *slog.Logger
	teamSettingsAuditor
}

// TeamSearchSettingsServiceOption customizes a TeamSearchSettingsService.
type TeamSearchSettingsServiceOption func(*TeamSearchSettingsService)

// WithTeamSearchSettingsAuditRecorder records changes in the instance audit
// log (#1520).
func WithTeamSearchSettingsAuditRecorder(recorder audit.Recorder) TeamSearchSettingsServiceOption {
	return func(s *TeamSearchSettingsService) { s.recorder = recorder }
}

var _ TeamSearchSettingsServiceInterface = (*TeamSearchSettingsService)(nil)

// NewTeamSearchSettingsService creates a new TeamSearchSettingsService.
func NewTeamSearchSettingsService(
	repo repositories.TeamSearchSettingsRepository,
	organizations repositories.OrganizationSearchSettingsRepository,
	overrides TeamOverrideChecker,
	authzService AuthorizationServiceInterface,
	instance InstanceSearchSettingsReader,
	logger *slog.Logger,
	opts ...TeamSearchSettingsServiceOption,
) *TeamSearchSettingsService {
	s := &TeamSearchSettingsService{
		repo:     repo,
		tiers:    searchSettingTiers(repo, organizations, overrides),
		authz:    authzService,
		instance: instance,
		logger:   logger,
	}
	for _, opt := range opts {
		opt(s)
	}
	return s
}

// view assembles the response shape. The caller reads the instance defaults
// once per request, so every field comes from the same snapshot.
func (s *TeamSearchSettingsService) view(
	own *models.TeamSearchSettingsValues, from inheritedTier[models.TeamSearchSettingsValues],
	instance models.InstanceSearchSettingsValues,
) *models.TeamSearchSettingsView {
	effective := s.tiers.pick(own, from, instance.TeamValues())
	return &models.TeamSearchSettingsView{
		Source:               string(effective.Source),
		Values:               effective.Values,
		InstanceDefaults:     instance.TeamValues(),
		OrganizationDefaults: from.Organization,
		TeamOverrideAllowed:  from.OverrideAllowed,
		// Instance-owned and never team-configurable: it bounds per-query cost
		// for the whole deployment.
		RankCandidateCap: instance.RankCandidateCap,
	}
}

// Get implements TeamSearchSettingsServiceInterface.
func (s *TeamSearchSettingsService) Get(
	ctx context.Context, teamID string,
) (*models.TeamSearchSettingsView, error) {
	from, err := s.tiers.inherited(ctx, teamID)
	if err != nil {
		return nil, fmt.Errorf("TeamSearchSettingsService.Get: %w", err)
	}
	own, err := s.tiers.own(ctx, teamID, from)
	if err != nil {
		return nil, fmt.Errorf("TeamSearchSettingsService.Get: %w", err)
	}
	instance, err := s.instance.Get(ctx)
	if err != nil {
		return nil, fmt.Errorf("TeamSearchSettingsService.Get: reading instance defaults: %w", err)
	}
	return s.view(own, from, instance.Values), nil
}

// Update implements TeamSearchSettingsServiceInterface.
func (s *TeamSearchSettingsService) Update(
	ctx context.Context, userID, teamID string, values models.TeamSearchSettingsValues,
) (*models.TeamSearchSettingsView, error) {
	if err := s.authz.Can(ctx, userID, teamID, authz.TeamSettingsUpdate); err != nil {
		return nil, err
	}
	if err := authorizeTeamOverride(ctx, s.tiers.overrides, teamID, models.OrganizationSettingGroupSearch); err != nil {
		return nil, err
	}
	if err := ValidateSearchSettings(values); err != nil {
		return nil, err
	}

	stored := &models.TeamSearchSettings{
		TeamID:                teamID,
		RecencyRankingEnabled: values.RecencyRankingEnabled,
		RankWeightRelevance:   values.RankWeightRelevance,
		RankWeightCreated:     values.RankWeightCreated,
		RankWeightUpdated:     values.RankWeightUpdated,
		RankHalfLifeDays:      values.RankHalfLifeDays,
	}
	before, beforeSource := s.storedOrInheritedAudit(ctx, teamID)
	if err := s.repo.Upsert(ctx, stored); err != nil {
		return nil, fmt.Errorf("TeamSearchSettingsService.Update: %w", err)
	}
	s.record(ctx, teamSettingsChange{
		TeamID: teamID, ActorID: userID, Surface: teamSettingsSurfaceSearch, Action: teamSettingsActionUpdate,
		Before: before, BeforeSource: beforeSource, After: searchSettingsAuditValues(values),
	})

	// Read after the write, and fail closed: the profile is stored, but a
	// response reporting guessed defaults would be wrong. The PUT is a full
	// replacement, so a caller can retry it safely.
	from, err := s.tiers.inherited(ctx, teamID)
	if err != nil {
		return nil, fmt.Errorf("TeamSearchSettingsService.Update: %w", err)
	}
	instance, err := s.instance.Get(ctx)
	if err != nil {
		return nil, fmt.Errorf("TeamSearchSettingsService.Update: reading instance defaults: %w", err)
	}
	return s.view(&values, from, instance.Values), nil
}

// Reset implements TeamSearchSettingsServiceInterface.
func (s *TeamSearchSettingsService) Reset(ctx context.Context, userID, teamID string) error {
	if err := s.authz.Can(ctx, userID, teamID, authz.TeamSettingsUpdate); err != nil {
		return err
	}
	before, beforeSource := s.storedOrInheritedAudit(ctx, teamID)
	if err := s.repo.Delete(ctx, teamID); err != nil {
		return fmt.Errorf("TeamSearchSettingsService.Reset: %w", err)
	}
	after, afterSource := s.inheritedAudit(ctx, teamID)
	s.record(ctx, teamSettingsChange{
		TeamID: teamID, ActorID: userID, Surface: teamSettingsSurfaceSearch, Action: teamSettingsActionReset,
		Before: before, BeforeSource: beforeSource, After: after, AfterSource: afterSource,
	})
	return nil
}

// storedOrInheritedAudit reads the values a write replaces, for the audit
// event's old side: the team's own row, whether or not it is in effect, or else
// what the team inherits, with the marker of its source (#1551). It is nil when
// nothing is recorded or a read fails: a missing old value must not fail the write.
func (s *TeamSearchSettingsService) storedOrInheritedAudit(
	ctx context.Context, teamID string,
) (values map[string]any, source string) {
	if !s.enabled() {
		return nil, ""
	}
	own, err := s.tiers.team(ctx, teamID)
	if err != nil {
		s.logger.WarnContext(ctx, "reading team settings for the audit log", "team_id", teamID, "error", err)
		return nil, ""
	}
	if own == nil {
		return s.inheritedAudit(ctx, teamID)
	}
	return searchSettingsAuditValues(*own), ""
}

// inheritedAudit is what a team without a row inherits, as audit values; nil
// when nothing is recorded or a read fails.
func (s *TeamSearchSettingsService) inheritedAudit(
	ctx context.Context, teamID string,
) (values map[string]any, source string) {
	if !s.enabled() {
		return nil, ""
	}
	values, source, err := s.tiers.inheritedAudit(ctx, teamID, s.instanceValues, searchSettingsAuditValues)
	if err != nil {
		s.logger.WarnContext(ctx, "reading inherited settings for the audit log", "team_id", teamID, "error", err)
		return nil, ""
	}
	return values, source
}

func (s *TeamSearchSettingsService) instanceValues(ctx context.Context) (models.TeamSearchSettingsValues, error) {
	view, err := s.instance.Get(ctx)
	if err != nil {
		return models.TeamSearchSettingsValues{}, err
	}
	return view.Values.TeamValues(), nil
}

// searchSettingsAuditValues is the audited field allowlist of a search
// profile. None of it is secret.
func searchSettingsAuditValues(values models.TeamSearchSettingsValues) map[string]any {
	return map[string]any{
		"recency_ranking_enabled": values.RecencyRankingEnabled,
		"rank_weight_relevance":   values.RankWeightRelevance,
		"rank_weight_created":     values.RankWeightCreated,
		"rank_weight_updated":     values.RankWeightUpdated,
		"rank_half_life_days":     values.RankHalfLifeDays,
	}
}

// valuesFromStored projects a persisted row onto the wire profile.
func valuesFromStored(stored *models.TeamSearchSettings) models.TeamSearchSettingsValues {
	return models.TeamSearchSettingsValues{
		RecencyRankingEnabled: stored.RecencyRankingEnabled,
		RankWeightRelevance:   stored.RankWeightRelevance,
		RankWeightCreated:     stored.RankWeightCreated,
		RankWeightUpdated:     stored.RankWeightUpdated,
		RankHalfLifeDays:      stored.RankHalfLifeDays,
	}
}

// ValidateSearchSettings rejects a degenerate team ranking profile. The
// team_search_settings CHECK constraints enforce the same bounds in the
// database, so this is the friendly-error layer over a guarantee the schema
// already makes.
func ValidateSearchSettings(v models.TeamSearchSettingsValues) error {
	return validateSearchRankingWeightsAndHalfLife(v)
}

// validateSearchRankingWeightsAndHalfLife holds the rules every ranking profile
// shares, team and instance alike: non-negative weights that are not all zero,
// and a half-life in (0, models.MaxSearchRankHalfLifeDays]. It mirrors
// config.validateSearchRankingConfig bound for bound and reuses its message
// wording, so operators reading startup errors and API clients reading a 400
// see one vocabulary.
func validateSearchRankingWeightsAndHalfLife(v models.TeamSearchSettingsValues) error {
	weights := []float64{v.RankWeightRelevance, v.RankWeightCreated, v.RankWeightUpdated}
	weightFields := []string{"rank_weight_relevance", "rank_weight_created", "rank_weight_updated"}
	var sum float64
	var negative []string
	for i, w := range weights {
		if w < 0 {
			negative = append(negative, weightFields[i])
		}
		sum += w
	}
	if len(negative) > 0 {
		return fmt.Errorf("%w: %w", ErrInvalidSearchSettings, settingsFieldError(negative,
			"rank_weight_* must be non-negative, got %v", weights))
	}
	if sum == 0 {
		return fmt.Errorf("%w: %w", ErrInvalidSearchSettings, settingsInvalidValueError(weightFields,
			"rank_weight_* must not all be zero"))
	}
	if v.RankHalfLifeDays <= 0 {
		return fmt.Errorf("%w: %w", ErrInvalidSearchSettings, settingsFieldError(
			[]string{"rank_half_life_days"}, "rank_half_life_days must be positive, got %v", v.RankHalfLifeDays))
	}
	if v.RankHalfLifeDays > models.MaxSearchRankHalfLifeDays {
		return fmt.Errorf("%w: %w", ErrInvalidSearchSettings, settingsFieldError(
			[]string{"rank_half_life_days"}, "rank_half_life_days must be <= %d, got %v",
			models.MaxSearchRankHalfLifeDays, v.RankHalfLifeDays))
	}
	return nil
}
