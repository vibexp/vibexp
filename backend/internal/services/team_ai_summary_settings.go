package services

import (
	"context"
	"errors"
	"fmt"
	"log/slog"

	"github.com/vibexp/vibexp/internal/authz"
	"github.com/vibexp/vibexp/internal/logging"
	"github.com/vibexp/vibexp/internal/models"
	"github.com/vibexp/vibexp/internal/repositories"
	"github.com/vibexp/vibexp/internal/services/audit"
)

// ErrInvalidAISummarySettings is returned when a submitted summary profile is
// outside the hard limits (models.MaxAISummaryTopN,
// models.MaxAISummaryOutputTokens) or names an unknown style or another team's
// model provider. Handlers map it to 400.
var ErrInvalidAISummarySettings = errors.New("invalid AI summary settings")

// TeamAISummarySettingsServiceInterface is the team-level AI summary settings
// surface: the settings API's read and its two writes.
//
// It deliberately does NOT carry Resolve. The fail-open read lives on
// AISummarySettingsResolver instead, so a handler typed against this interface
// physically cannot serve the settings API from it — the same structural split
// team_search_settings uses (SearchSettingsResolver is its own interface, and
// TeamSearchSettingsServiceInterface has no Resolve). A doc comment would not
// have stopped the mistake; the type system does.
type TeamAISummarySettingsServiceInterface interface {
	// Get returns the settings in effect for the team and REPORTS A FAILED
	// READ. Readable by any team member, so it takes no permission check of its
	// own — team membership is enforced by the tenancy middleware.
	Get(ctx context.Context, teamID string) (*models.TeamAISummarySettingsView, error)
	// Update stores a complete replacement profile for the team. Requires
	// authz.TeamSettingsUpdate; returns an ErrInvalidAISummarySettings-wrapped
	// error for a profile outside the hard limits, or for a
	// model_provider_id that belongs neither to the team nor to its organization,
	// and a *TeamOverrideRefusedError when the organization does not let its
	// teams override the group.
	Update(
		ctx context.Context, userID, teamID string, values models.TeamAISummarySettingsValues,
	) (*models.TeamAISummarySettingsView, error)
	// Reset drops the team's profile so it inherits again. Requires
	// authz.TeamSettingsUpdate, whatever the override policy says. Resetting a
	// team with no profile is a no-op, not an error.
	Reset(ctx context.Context, userID, teamID string) error
}

// AISummarySettingsResolver resolves the AI summary settings that apply to a
// team, for the summary generator (#1073).
//
// Resolve FAILS OPEN — see TeamAISummarySettingsService.Resolve. That is the
// whole reason this is a separate interface from
// TeamAISummarySettingsServiceInterface: the settings API must report a failed
// read, and the only reliable way to keep it from reading through the
// degrading path is to keep that path off the interface it holds.
type AISummarySettingsResolver interface {
	Resolve(ctx context.Context, teamID string) (*models.TeamAISummarySettingsView, error)
}

// AISummaryAvailabilityResolver reports whether an AI Summary can be generated
// for a team, for the REST search response (#1074).
//
// Availability FAILS OPEN towards "not available" — see
// TeamAISummarySettingsService.Availability. It has no error return on purpose:
// its caller is the search handler, and a search must never fail because this
// lookup did.
type AISummaryAvailabilityResolver interface {
	Availability(ctx context.Context, teamID string) models.AISummaryAvailability
}

// TeamAISummarySettingsService implements TeamAISummarySettingsServiceInterface,
// AISummarySettingsResolver and AISummaryAvailabilityResolver.
//
// instance reads the instance AI summary defaults per call (#1199). They are
// both the last fallback (after the organization's profile) and the instance_defaults
// reported on every read, so a client can preview a reset without a second
// request, and a change to them applies on the next call without a restart.
// Resolve and Availability read them fail-open (instance.Resolve); Get and the
// Update response read them fail-closed (instance.Get), for the same reason the
// team row is read that way there.
type TeamAISummarySettingsService struct {
	repo repositories.TeamAISummarySettingsRepository
	// providers resolves a submitted model_provider_id within the team and its
	// organization, which is the only tenancy check on that column: the FK
	// references model_providers(id) alone and therefore proves existence, not
	// ownership.
	providers *ModelProviderResolver
	tiers     settingTiers[models.TeamAISummarySettingsValues]
	authz     AuthorizationServiceInterface
	instance  InstanceAISummarySettingsReader
	logger    *slog.Logger
	teamSettingsAuditor
}

// TeamAISummarySettingsServiceOption customizes a TeamAISummarySettingsService.
type TeamAISummarySettingsServiceOption func(*TeamAISummarySettingsService)

// WithTeamAISummarySettingsLogger sets the logger the fail-open reads warn
// through; without it the service uses the default logger.
func WithTeamAISummarySettingsLogger(logger *slog.Logger) TeamAISummarySettingsServiceOption {
	return func(s *TeamAISummarySettingsService) { s.logger = logger }
}

// WithTeamAISummarySettingsAuditRecorder records changes in the instance audit
// log (#1520).
func WithTeamAISummarySettingsAuditRecorder(recorder audit.Recorder) TeamAISummarySettingsServiceOption {
	return func(s *TeamAISummarySettingsService) { s.recorder = recorder }
}

var (
	_ TeamAISummarySettingsServiceInterface = (*TeamAISummarySettingsService)(nil)
	_ AISummarySettingsResolver             = (*TeamAISummarySettingsService)(nil)
	_ AISummaryAvailabilityResolver         = (*TeamAISummarySettingsService)(nil)
)

// NewTeamAISummarySettingsService creates a new TeamAISummarySettingsService.
func NewTeamAISummarySettingsService(
	repo repositories.TeamAISummarySettingsRepository,
	organizations repositories.OrganizationAISummarySettingsRepository,
	overrides TeamOverrideChecker,
	providers *ModelProviderResolver,
	authzService AuthorizationServiceInterface,
	instance InstanceAISummarySettingsReader,
	opts ...TeamAISummarySettingsServiceOption,
) *TeamAISummarySettingsService {
	s := &TeamAISummarySettingsService{
		repo:      repo,
		providers: providers,
		tiers:     aiSummarySettingTiers(repo, organizations, overrides),
		authz:     authzService,
		instance:  instance,
	}
	for _, opt := range opts {
		opt(s)
	}
	if s.logger == nil {
		s.logger = logging.New(logging.Config{})
	}
	return s
}

// teamAISummarySettingsView assembles the response shape from the effective
// profile, what the team inherits, the instance defaults and the team's current
// AI summary availability. The caller resolves the instance defaults once per
// request, so every field of one response comes from the same snapshot.
func teamAISummarySettingsView(
	effective effectiveSetting[models.TeamAISummarySettingsValues],
	from inheritedTier[models.TeamAISummarySettingsValues],
	instance models.InstanceAISummarySettingsValues, available bool,
) *models.TeamAISummarySettingsView {
	return &models.TeamAISummarySettingsView{
		Source:               string(effective.Source),
		Values:               effective.Values,
		InstanceDefaults:     instance.TeamValues(),
		OrganizationDefaults: from.Organization,
		TeamOverrideAllowed:  from.OverrideAllowed,
		// Deprecated on the wire (#1199): both report the hard code limits,
		// which are all that bound a team now.
		MaxTopN:                models.MaxAISummaryTopN,
		MaxOutputTokensCeiling: models.MaxAISummaryOutputTokens,
		Available:              available,
	}
}

// availability reports whether the team has at least one model provider row it
// can use, its own or its organization's (D9 — existence, not health). AI summaries cannot run without one
// regardless of Values.Enabled, so callers surface it alongside the profile
// rather than making a client infer it from a separate request.
func (s *TeamAISummarySettingsService) availability(ctx context.Context, teamID string) (bool, error) {
	return s.providers.Available(ctx, teamID)
}

// availabilityOrFalse is availability's fail-open counterpart, for Resolve:
// a provider-count outage degrades the reported availability rather than
// failing the summary request that asked for it.
func (s *TeamAISummarySettingsService) availabilityOrFalse(ctx context.Context, teamID string) bool {
	available, err := s.availability(ctx, teamID)
	if err != nil {
		s.logger.With("team_id", teamID, "error", err).
			Warn("failed to look up the team's model providers; reporting AI summary unavailable")
		return false
	}
	return available
}

// Get implements TeamAISummarySettingsServiceInterface.
//
// Unlike Resolve it does NOT fail open: the caller is asking what the settings
// ARE, and answering "the instance defaults" during a database outage would
// report a guess as fact — and, through the settings UI, invite an admin to
// save those defaults over a profile they cannot currently see. That covers
// the instance defaults too: a failed instance read is an error here, never the
// built-in defaults.
func (s *TeamAISummarySettingsService) Get(
	ctx context.Context, teamID string,
) (*models.TeamAISummarySettingsView, error) {
	from, err := s.tiers.inherited(ctx, teamID)
	if err != nil {
		return nil, fmt.Errorf("TeamAISummarySettingsService.Get: %w", err)
	}
	own, err := s.tiers.own(ctx, teamID, from)
	if err != nil {
		return nil, fmt.Errorf("TeamAISummarySettingsService.Get: %w", err)
	}
	available, err := s.availability(ctx, teamID)
	if err != nil {
		return nil, fmt.Errorf("TeamAISummarySettingsService.Get: %w", err)
	}
	instance, err := s.instance.Get(ctx)
	if err != nil {
		return nil, fmt.Errorf("TeamAISummarySettingsService.Get: reading instance defaults: %w", err)
	}
	return teamAISummarySettingsView(
		s.tiers.pick(own, from, instance.Values.TeamValues()), from, instance.Values, available), nil
}

// Resolve implements AISummarySettingsResolver.
//
// It FAILS OPEN: a tier that cannot be read logs at warn and the next one
// applies, down to the instance defaults (and the instance resolver fails open
// to the built-in defaults in turn). Summarisation is a tuning surface over work
// the caller is doing anyway, so a blip reading one settings row must degrade the
// tuning rather than fail the request that asked for the summary.
//
// The view carries the effective profile only: OrganizationDefaults and
// TeamOverrideAllowed describe a settings page and stay unset here.
//
// The error in the signature is therefore ALWAYS nil today. It is part of the
// read shape issue #1071 specifies, shared with Get so a caller can move
// between the two without reshaping its call site — and it leaves room for a
// future non-repository failure here. Callers that must not mask an outage
// (the settings API, #1072) read through Get; they cannot reach this method at
// all, because it is not on the interface they hold.
func (s *TeamAISummarySettingsService) Resolve(
	ctx context.Context, teamID string,
) (*models.TeamAISummarySettingsView, error) {
	instance := s.instance.Resolve(ctx)
	effective := s.tiers.resolveOpen(ctx, s.logger, teamID, instance.TeamValues())
	return teamAISummarySettingsView(effective, inheritedTier[models.TeamAISummarySettingsValues]{}, instance,
		s.availabilityOrFalse(ctx, teamID)), nil
}

// Availability implements AISummaryAvailabilityResolver.
//
// Available means the team has at least one model provider it can use; Enabled means
// the team's effective settings (via the fail-open Resolve) have the feature
// on. Either lookup failing degrades to available=false — logged at warn —
// rather than an error: this is a UI affordance flag on a search response, and
// hiding the affordance for one request is the right cost of a blip.
func (s *TeamAISummarySettingsService) Availability(
	ctx context.Context, teamID string,
) models.AISummaryAvailability {
	view, err := s.Resolve(ctx, teamID)
	if err != nil {
		s.logger.With("team_id", teamID, "error", err).
			Warn("failed to resolve AI summary settings; reporting AI summary as unavailable")
		return models.AISummaryAvailability{}
	}

	// Resolve has already looked the providers up, and logged a failure.
	return models.AISummaryAvailability{
		Available: view.Available,
		Enabled:   view.Values.Enabled,
	}
}

// Update implements TeamAISummarySettingsServiceInterface.
func (s *TeamAISummarySettingsService) Update(
	ctx context.Context, userID, teamID string, values models.TeamAISummarySettingsValues,
) (*models.TeamAISummarySettingsView, error) {
	if err := s.authz.Can(ctx, userID, teamID, authz.TeamSettingsUpdate); err != nil {
		return nil, err
	}
	if err := authorizeTeamOverride(ctx, s.tiers.overrides, teamID, models.OrganizationSettingGroupAISummary); err != nil {
		return nil, err
	}
	if err := ValidateAISummarySettings(values); err != nil {
		return nil, err
	}
	if err := s.requireOwnedProvider(ctx, teamID, values.ModelProviderID); err != nil {
		return nil, err
	}

	stored := &models.TeamAISummarySettings{
		TeamID:          teamID,
		Enabled:         values.Enabled,
		ModelProviderID: values.ModelProviderID,
		TopN:            values.TopN,
		Style:           values.Style,
		MaxOutputTokens: values.MaxOutputTokens,
	}
	before, beforeSource := s.storedOrInheritedAudit(ctx, teamID)
	if err := s.repo.Upsert(ctx, stored); err != nil {
		return nil, fmt.Errorf("TeamAISummarySettingsService.Update: %w", err)
	}
	s.record(ctx, teamSettingsChange{
		TeamID: teamID, ActorID: userID, Surface: teamSettingsSurfaceAISummary, Action: teamSettingsActionUpdate,
		Before: before, BeforeSource: beforeSource, After: aiSummarySettingsAuditValues(values),
	})
	from, err := s.tiers.inherited(ctx, teamID)
	if err != nil {
		return nil, fmt.Errorf("TeamAISummarySettingsService.Update: %w", err)
	}
	available, err := s.availability(ctx, teamID)
	if err != nil {
		return nil, fmt.Errorf("TeamAISummarySettingsService.Update: %w", err)
	}
	instance, err := s.instance.Get(ctx)
	if err != nil {
		return nil, fmt.Errorf("TeamAISummarySettingsService.Update: reading instance defaults: %w", err)
	}

	return teamAISummarySettingsView(
		s.tiers.pick(&values, from, instance.Values.TeamValues()), from, instance.Values, available), nil
}

// Reset implements TeamAISummarySettingsServiceInterface.
func (s *TeamAISummarySettingsService) Reset(ctx context.Context, userID, teamID string) error {
	if err := s.authz.Can(ctx, userID, teamID, authz.TeamSettingsUpdate); err != nil {
		return err
	}
	before, beforeSource := s.storedOrInheritedAudit(ctx, teamID)
	if err := s.repo.Delete(ctx, teamID); err != nil {
		return fmt.Errorf("TeamAISummarySettingsService.Reset: %w", err)
	}
	after, afterSource := s.inheritedAudit(ctx, teamID)
	s.record(ctx, teamSettingsChange{
		TeamID: teamID, ActorID: userID, Surface: teamSettingsSurfaceAISummary, Action: teamSettingsActionReset,
		Before: before, BeforeSource: beforeSource, After: after, AfterSource: afterSource,
	})
	return nil
}

// storedOrInheritedAudit reads the values a write replaces, for the audit
// event's old side: the team's own row, whether or not it is in effect, or else
// what the team inherits, with the marker of its source (#1551). It is nil when
// nothing is recorded or a read fails: a missing old value must not fail the write.
func (s *TeamAISummarySettingsService) storedOrInheritedAudit(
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
	return aiSummarySettingsAuditValues(*own), ""
}

// inheritedAudit is what a team without a row inherits, as audit values; nil
// when nothing is recorded or a read fails.
func (s *TeamAISummarySettingsService) inheritedAudit(
	ctx context.Context, teamID string,
) (values map[string]any, source string) {
	if !s.enabled() {
		return nil, ""
	}
	values, source, err := s.tiers.inheritedAudit(ctx, teamID, s.instanceValues, aiSummarySettingsAuditValues)
	if err != nil {
		s.logger.WarnContext(ctx, "reading inherited settings for the audit log", "team_id", teamID, "error", err)
		return nil, ""
	}
	return values, source
}

func (s *TeamAISummarySettingsService) instanceValues(ctx context.Context) (models.TeamAISummarySettingsValues, error) {
	view, err := s.instance.Get(ctx)
	if err != nil {
		return models.TeamAISummarySettingsValues{}, err
	}
	return view.Values.TeamValues(), nil
}

// aiSummarySettingsAuditValues is the audited field allowlist of the AI
// summary settings. None of it is secret.
func aiSummarySettingsAuditValues(values models.TeamAISummarySettingsValues) map[string]any {
	return map[string]any{
		"enabled":           values.Enabled,
		"model_provider_id": optionalAuditString(values.ModelProviderID),
		"top_n":             values.TopN,
		"style":             values.Style,
		"max_output_tokens": values.MaxOutputTokens,
	}
}

// requireOwnedProvider rejects a model_provider_id that belongs neither to
// teamID nor to its organization.
//
// The column's foreign key is REFERENCES model_providers(id) — it proves the
// provider EXISTS, not that it belongs to this team — so without this check a
// team admin could point their summaries at another team's provider row and,
// through the generator (#1073), at that team's base_url and encrypted API key.
// Every query in ModelProviderRepository is scoped to one owner for the same
// reason; this is that scope applied to the one place a provider id arrives from
// a client. A nil id is the "use the default provider" value and needs no lookup.
func (s *TeamAISummarySettingsService) requireOwnedProvider(
	ctx context.Context, teamID string, providerID *string,
) error {
	if providerID == nil {
		return nil
	}
	if _, err := s.providers.OwnedByTeamOrOrganization(ctx, teamID, *providerID); err != nil {
		if errors.Is(err, repositories.ErrModelProviderNotFound) {
			return fmt.Errorf("%w: model_provider_id %q is not a model provider of this team or its organization",
				ErrInvalidAISummarySettings, *providerID)
		}
		return fmt.Errorf("TeamAISummarySettingsService.Update: resolving model provider: %w", err)
	}
	return nil
}

// aiSummaryValuesFromStored projects a persisted row onto the wire profile.
func aiSummaryValuesFromStored(stored *models.TeamAISummarySettings) models.TeamAISummarySettingsValues {
	return models.TeamAISummarySettingsValues{
		Enabled:         stored.Enabled,
		ModelProviderID: stored.ModelProviderID,
		TopN:            stored.TopN,
		Style:           stored.Style,
		MaxOutputTokens: stored.MaxOutputTokens,
	}
}

// ValidateAISummarySettings rejects a team summary profile outside the hard
// limits, mirroring the team_ai_summary_settings CHECK constraints so an
// operator reading a 400 and a developer reading a constraint violation see one
// vocabulary.
//
// Since #1199 the only bounds are the code constants models.MaxAISummaryTopN and
// models.MaxAISummaryOutputTokens: no instance setting narrows what a team may
// choose (epic #1196, decision 3), because summaries run on the team's own
// model provider. Unlike top_n, the output-token bound has no team storage
// CHECK (#1085).
func ValidateAISummarySettings(v models.TeamAISummarySettingsValues) error {
	if err := validateAISummaryProfileBounds(v); err != nil {
		return fmt.Errorf("%w: %w", ErrInvalidAISummarySettings, err)
	}
	return nil
}

// validateAISummaryProfileBounds holds the rules every summary profile shares,
// team and instance alike: top_n in [1, models.MaxAISummaryTopN],
// max_output_tokens in [1, models.MaxAISummaryOutputTokens] and a known style.
// It returns an unwrapped *SettingsFieldError; each caller wraps its own
// sentinel.
func validateAISummaryProfileBounds(v models.TeamAISummarySettingsValues) error {
	if v.TopN < 1 || v.TopN > models.MaxAISummaryTopN {
		return settingsFieldError([]string{"top_n"},
			"top_n must be between 1 and %d, got %d", models.MaxAISummaryTopN, v.TopN)
	}
	if v.MaxOutputTokens < 1 || v.MaxOutputTokens > models.MaxAISummaryOutputTokens {
		return settingsFieldError([]string{"max_output_tokens"}, "max_output_tokens must be between 1 and %d, got %d",
			models.MaxAISummaryOutputTokens, v.MaxOutputTokens)
	}
	if !models.IsValidAISummaryStyle(v.Style) {
		return settingsInvalidValueError([]string{"style"},
			"style must be one of %v, got %q", models.AISummaryStyles, v.Style)
	}
	return nil
}
