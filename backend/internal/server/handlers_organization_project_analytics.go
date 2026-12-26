package server

import (
	"time"

	"github.com/vibexp/vibexp/internal/models"
	organizationsgen "github.com/vibexp/vibexp/internal/server/gen/organizations"
	"github.com/vibexp/vibexp/internal/services"
)

// Converters for a project's analytics and configuration (#1145), as an
// organization's administrators see them (#1773). No response carries a
// resource title, slug or body.

func toGenAdminProjectCreationMetrics(
	metrics *models.AdminProjectCreationMetrics,
) organizationsgen.AdminProjectResourceCreationMetrics {
	series := make([]organizationsgen.AdminProjectCreationPoint, 0, len(metrics.Series))
	for _, p := range metrics.Series {
		series = append(series, organizationsgen.AdminProjectCreationPoint{
			Bucket:     p.Bucket,
			Prompts:    p.Prompts,
			Memories:   p.Memories,
			Artifacts:  p.Artifacts,
			Blueprints: p.Blueprints,
			FeedItems:  p.FeedItems,
		})
	}
	return organizationsgen.AdminProjectResourceCreationMetrics{
		From:        metrics.From,
		To:          metrics.To,
		Granularity: organizationsgen.AdminProjectResourceCreationMetricsGranularity(metrics.Granularity),
		Series:      series,
	}
}

func (o *organizationsStrictServer) toGenAdminProjectAccessMetrics(
	metrics *models.AdminProjectAccessMetrics,
) organizationsgen.AdminProjectAccessMetrics {
	return organizationsgen.AdminProjectAccessMetrics{
		From:               metrics.From,
		To:                 metrics.To,
		Granularity:        organizationsgen.AdminProjectAccessMetricsGranularity(metrics.Granularity),
		AccessBySource:     toGenAdminSourcePoints(metrics.AccessBySource),
		EarliestRetainedAt: o.s.accessEventsEarliestRetainedAt(),
	}
}

func toGenAdminProjectConfig(cfg *models.AdminProjectConfig) (organizationsgen.AdminProjectConfig, error) {
	projectRules, err := toGenAdminFreshnessRules(cfg.ProjectRules)
	if err != nil {
		return organizationsgen.AdminProjectConfig{}, err
	}
	teamWideRules, err := toGenAdminFreshnessRules(cfg.TeamWideRules)
	if err != nil {
		return organizationsgen.AdminProjectConfig{}, err
	}
	return organizationsgen.AdminProjectConfig{ProjectRules: projectRules, TeamWideRules: teamWideRules}, nil
}

// accessEventsEarliestRetainedAt is the oldest access event retention keeps,
// computed as the dashboard's data window computes it.
func (s *Server) accessEventsEarliestRetainedAt() time.Time {
	retention := s.config.Retention
	return services.AdminDataWindowFor(time.Now(), retention.ActivityDays, retention.AccessEventDays).
		AccessBySourceEarliestRetainedAt
}

// toGenAdminSourcePoints converts a per-source series. The result is
// make(...,0) so an empty series serializes as `[]`.
func toGenAdminSourcePoints(points []models.AdminSourcePoint) []organizationsgen.AdminSourcePoint {
	out := make([]organizationsgen.AdminSourcePoint, 0, len(points))
	for _, p := range points {
		out = append(out, organizationsgen.AdminSourcePoint{Bucket: p.Bucket, Source: p.Source, Count: p.Count})
	}
	return out
}
