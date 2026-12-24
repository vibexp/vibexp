package services

import (
	"context"
	"log/slog"
	"time"

	"github.com/vibexp/vibexp/internal/models"
	"github.com/vibexp/vibexp/internal/repositories"
)

// HalfLifeFromDays converts a half-life expressed in days into a Duration. It
// is the single definition of that conversion, shared by the instance defaults
// and by per-team overrides (both resolved per request), so the two can never
// interpret the same number differently.
//
// Callers are expected to have validated the input against
// models.MaxSearchRankHalfLifeDays, which keeps the result clear of int64
// nanosecond overflow.
func HalfLifeFromDays(days float64) time.Duration {
	return time.Duration(days * float64(24*time.Hour))
}

// SearchSettingsResolver resolves the ranking configuration that applies to a
// team's searches.
//
// Resolve deliberately returns no error: resolution failures fall back to the
// instance defaults rather than failing the search (see
// TeamSearchSettingsResolver.Resolve).
type SearchSettingsResolver interface {
	Resolve(ctx context.Context, teamID string) SearchRankingConfig
}

// TeamSearchSettingsResolver resolves the ranking profile in effect for a team.
// The precedence is team row (when the organization allows overrides) →
// organization row → instance row → built-in defaults; the last two are the
// InstanceSearchSettingsResolver's job.
//
// It performs three or four lookups by key per search (the instance singleton,
// the team's organization with its override policy, the team row and, without
// one, the organization row). That is deliberate: there is NO caching here. A TTL cache would
// mean "I changed the setting and search didn't change" in a multi-replica
// deployment — a worse failure than the cost it saves, given the lookups ride
// alongside a pgvector similarity scan that dominates the request. The
// interface leaves room to add caching if profiling ever justifies it; please
// do not add it speculatively.
type TeamSearchSettingsResolver struct {
	tiers    settingTiers[models.TeamSearchSettingsValues]
	instance InstanceSearchSettingsResolver
	logger   *slog.Logger
}

var _ SearchSettingsResolver = (*TeamSearchSettingsResolver)(nil)

// NewTeamSearchSettingsResolver creates a resolver over the team settings
// repository. instance supplies the instance defaults, returned whenever neither
// the team nor its organization has a profile that applies.
func NewTeamSearchSettingsResolver(
	repo repositories.TeamSearchSettingsRepository,
	organizations repositories.OrganizationSearchSettingsRepository,
	overrides TeamOverrideChecker,
	instance InstanceSearchSettingsResolver,
	logger *slog.Logger,
) *TeamSearchSettingsResolver {
	return &TeamSearchSettingsResolver{
		tiers: searchSettingTiers(repo, organizations, overrides), instance: instance, logger: logger,
	}
}

// Resolve returns the ranking config for teamID.
//
// It FAILS OPEN: a tier that cannot be read logs at warn and the next one
// applies, down to the instance defaults (and the instance resolver fails open
// to the built-in defaults in turn). The search query hits the same database
// moments later, so a genuine outage still surfaces as a failed search; a
// transient blip reading a settings row must not turn a working search into a 500.
func (r *TeamSearchSettingsResolver) Resolve(ctx context.Context, teamID string) SearchRankingConfig {
	instance := r.instance.Resolve(ctx)
	values := r.tiers.resolveOpen(ctx, r.logger, teamID, instance.TeamValues()).Values
	return SearchRankingConfig{
		Enabled:         values.RecencyRankingEnabled,
		WeightRelevance: values.RankWeightRelevance,
		WeightCreated:   values.RankWeightCreated,
		WeightUpdated:   values.RankWeightUpdated,
		HalfLife:        HalfLifeFromDays(values.RankHalfLifeDays),
		// CandidateCap is ALWAYS the instance value, never the team's or the
		// organization's. It bounds how many rows are pulled from Postgres and
		// sorted in memory on every ranked query, so letting one team raise it
		// would let that team degrade the whole instance. This is a
		// cost/isolation boundary, not a default — the other two tables
		// deliberately have no column for it.
		CandidateCap: instance.RankCandidateCap,
	}
}
