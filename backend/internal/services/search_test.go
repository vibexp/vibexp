package services_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"log/slog"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/vibexp/vibexp/internal/contextkeys"
	"github.com/vibexp/vibexp/internal/models"
	"github.com/vibexp/vibexp/internal/repositories"
	repomocks "github.com/vibexp/vibexp/internal/repositories/mocks"
	"github.com/vibexp/vibexp/internal/services"
	svcmocks "github.com/vibexp/vibexp/internal/services/mocks"
)

const testTeamID = "550e8400-e29b-41d4-a716-446655440000"

// testEmbeddingModel is the model id the test SearchService is built with; the
// service must pass it through as the SearchSimilar model_id arg.
const testEmbeddingModel = "gemini-embedding-001"

func newTestSearchService(t *testing.T) (
	*services.SearchService, *repomocks.MockSearchRepository, *svcmocks.MockQueryEmbedder,
) {
	// Ranking disabled preserves the historical relevance-only path that these
	// tests assert against.
	return newTestSearchServiceWithRanking(t, services.SearchRankingConfig{})
}

func newTestSearchServiceWithRanking(t *testing.T, ranking services.SearchRankingConfig) (
	*services.SearchService, *repomocks.MockSearchRepository, *svcmocks.MockQueryEmbedder,
) {
	return newTestSearchServiceWithResolver(t, staticRanking{cfg: ranking})
}

func newTestSearchServiceWithResolver(t *testing.T, settings services.SearchSettingsResolver) (
	*services.SearchService, *repomocks.MockSearchRepository, *svcmocks.MockQueryEmbedder,
) {
	svc, repo, shares, embedder := newTestSearchServiceWithShares(t, settings)
	shares.EXPECT().ListSharedSourceTeamIDs(mock.Anything, mock.Anything, mock.Anything).
		Return([]string(nil), nil).Maybe()
	return svc, repo, embedder
}

func newTestSearchServiceWithShares(t *testing.T, settings services.SearchSettingsResolver) (
	*services.SearchService, *repomocks.MockSearchRepository, *repomocks.MockTeamShareRepository, *svcmocks.MockQueryEmbedder,
) {
	repo := repomocks.NewMockSearchRepository(t)
	shares := repomocks.NewMockTeamShareRepository(t)
	embedder := svcmocks.NewMockQueryEmbedder(t)
	logger := slog.New(slog.DiscardHandler)
	return services.NewSearchService(repo, shares, embedder, logger, settings), repo, shares, embedder
}

func scopeFor(
	entityTypes []string, projectID string, page repositories.Page, shared ...string,
) repositories.SearchScope {
	return repositories.SearchScope{
		TeamID:        testTeamID,
		SharedTeamIDs: shared,
		EntityTypes:   entityTypes,
		ProjectID:     projectID,
		Page:          page,
	}
}

// staticRanking resolves the same config for every team — the pre-#490
// behaviour, which the bulk of this file's tests still assert against.
type staticRanking struct{ cfg services.SearchRankingConfig }

func (r staticRanking) Resolve(context.Context, string) services.SearchRankingConfig { return r.cfg }

// perTeamRanking resolves a different config per team, standing in for two
// teams with different stored profiles.
type perTeamRanking struct {
	byTeam   map[string]services.SearchRankingConfig
	fallback services.SearchRankingConfig
}

func (r perTeamRanking) Resolve(_ context.Context, teamID string) services.SearchRankingConfig {
	if cfg, ok := r.byTeam[teamID]; ok {
		return cfg
	}
	return r.fallback
}

func validVector() []float32 {
	return make([]float32, 384)
}

func TestSearchService_Search_DefaultsToAllTypes(t *testing.T) {
	svc, repo, embedder := newTestSearchService(t)
	vec := validVector()

	embedder.EXPECT().EmbedQuery(mock.Anything, testTeamID, "hello").Return(vec, testEmbeddingModel, nil)
	repo.EXPECT().
		SearchSimilar(mock.Anything,
			scopeFor([]string{"prompt", "artifact", "blueprint", "memory"}, "", repositories.Page{Limit: 10, Offset: 0}),
			vec, testEmbeddingModel).
		Return([]models.SearchResultRow{}, 0, nil)

	resp, err := svc.Search(context.Background(), testTeamID, &models.SearchRequest{
		Query: "hello", Page: 1, PerPage: 10,
	})

	require.NoError(t, err)
	assert.Equal(t, 0, resp.TotalCount)
	assert.Equal(t, 0, resp.TotalPages)
	assert.Empty(t, resp.Results)
}

func TestSearchService_Search_MapsPluralToSingular(t *testing.T) {
	svc, repo, embedder := newTestSearchService(t)
	vec := validVector()

	embedder.EXPECT().EmbedQuery(mock.Anything, testTeamID, "q").Return(vec, testEmbeddingModel, nil)
	// Service preserves the request order when mapping plural -> singular;
	// the repository enforces deterministic SQL ordering independently.
	repo.EXPECT().
		SearchSimilar(mock.Anything,
			scopeFor([]string{"memory", "prompt"}, "", repositories.Page{Limit: 10, Offset: 0}),
			vec, testEmbeddingModel).
		Return([]models.SearchResultRow{}, 0, nil)

	_, err := svc.Search(context.Background(), testTeamID, &models.SearchRequest{
		Query: "q", Types: []string{"memories", "prompts"}, Page: 1, PerPage: 10,
	})

	require.NoError(t, err)
}

func TestSearchService_Search_PassesProjectFilter(t *testing.T) {
	svc, repo, embedder := newTestSearchService(t)
	vec := validVector()
	projectID := "7c9e6679-7425-40de-944b-e07fc1f90ae7"

	embedder.EXPECT().EmbedQuery(mock.Anything, testTeamID, "q").Return(vec, testEmbeddingModel, nil)
	// The request's project_id must be threaded verbatim into the repository call.
	repo.EXPECT().
		SearchSimilar(mock.Anything,
			scopeFor([]string{"prompt", "artifact", "blueprint", "memory"}, projectID, repositories.Page{Limit: 10, Offset: 0}),
			vec, testEmbeddingModel).
		Return([]models.SearchResultRow{}, 0, nil)

	_, err := svc.Search(context.Background(), testTeamID, &models.SearchRequest{
		Query: "q", ProjectID: projectID, Page: 1, PerPage: 10,
	})

	require.NoError(t, err)
}

//nolint:funlen // Table-driven test with multiple mapping scenarios
func TestSearchService_Search_MapsRows(t *testing.T) {
	updatedAt := time.Now()
	longChunk := strings.Repeat("a", 600)

	tests := []struct {
		name            string
		row             models.SearchResultRow
		wantExcerpt     string
		wantScore       float64
		wantSlug        string
		wantProjectID   string
		wantProjectName string
	}{
		{
			name: "prompt carries its own slug and the parent project",
			row: models.SearchResultRow{
				EntityType: "prompt", EntityID: "p-1", ChunkID: "c-1",
				Title: "T", Slug: "my-prompt", ProjectID: "proj-1", ProjectName: "Project One",
				ChunkContent: "chunk text", SourceBody: "body", Distance: 0.2, UpdatedAt: updatedAt,
			},
			wantExcerpt:     "chunk text",
			wantScore:       0.8,
			wantSlug:        "my-prompt",
			wantProjectID:   "proj-1",
			wantProjectName: "Project One",
		},
		{
			name: "memory has empty slug but still carries the parent project",
			row: models.SearchResultRow{
				EntityType: "memory", EntityID: "m-1", ChunkID: "c-2",
				Title: "M", Slug: "", ProjectID: "proj-2", ProjectName: "Project Two",
				ChunkContent: "", SourceBody: "fallback body", Distance: 0.0, UpdatedAt: updatedAt,
			},
			wantExcerpt:     "fallback body",
			wantScore:       1.0,
			wantSlug:        "",
			wantProjectID:   "proj-2",
			wantProjectName: "Project Two",
		},
		{
			name: "artifact carries slug, project id and project name",
			row: models.SearchResultRow{
				EntityType: "artifact", EntityID: "a-1", ChunkID: "c-3",
				Title: "A", Slug: "my-artifact", ProjectID: "proj-3", ProjectName: "My Project",
				ChunkContent: "x", SourceBody: "y", Distance: 1.5, UpdatedAt: updatedAt,
			},
			wantExcerpt:     "x",
			wantScore:       0.0,
			wantSlug:        "my-artifact",
			wantProjectID:   "proj-3",
			wantProjectName: "My Project",
		},
		{
			name: "blueprint carries slug and project, truncates excerpt",
			row: models.SearchResultRow{
				EntityType: "blueprint", EntityID: "b-1", ChunkID: "c-4",
				Title: "B", Slug: "my-blueprint", ProjectID: "proj-3", ProjectName: "My Project",
				ChunkContent: longChunk, SourceBody: "", Distance: 0.5, UpdatedAt: updatedAt,
			},
			wantExcerpt:     strings.Repeat("a", 500) + "...",
			wantScore:       0.5,
			wantSlug:        "my-blueprint",
			wantProjectID:   "proj-3",
			wantProjectName: "My Project",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			svc, repo, embedder := newTestSearchService(t)
			vec := validVector()
			embedder.EXPECT().EmbedQuery(mock.Anything, testTeamID, "q").Return(vec, testEmbeddingModel, nil)
			repo.EXPECT().
				SearchSimilar(mock.Anything,
					mock.MatchedBy(func(s repositories.SearchScope) bool {
						return s.TeamID == testTeamID && s.ProjectID == "" && s.Page == repositories.Page{Limit: 10, Offset: 0}
					}),
					vec, testEmbeddingModel).
				Return([]models.SearchResultRow{tt.row}, 1, nil)

			resp, err := svc.Search(context.Background(), testTeamID, &models.SearchRequest{
				Query: "q", Page: 1, PerPage: 10,
			})

			require.NoError(t, err)
			require.Len(t, resp.Results, 1)
			item := resp.Results[0]
			assert.Equal(t, tt.row.EntityType, item.Type)
			assert.Equal(t, tt.row.EntityID, item.ID)
			assert.Equal(t, tt.row.ChunkID, item.ChunkID)
			assert.Equal(t, tt.wantExcerpt, item.Excerpt)
			assert.InDelta(t, tt.wantScore, item.Score, 0.0001)
			assert.Equal(t, tt.wantSlug, item.Slug)
			assert.Equal(t, tt.wantProjectID, item.ProjectID)
			assert.Equal(t, tt.wantProjectName, item.ProjectName)
		})
	}
}

func TestSearchService_Search_TotalPagesAndOffset(t *testing.T) {
	svc, repo, embedder := newTestSearchService(t)
	vec := validVector()

	embedder.EXPECT().EmbedQuery(mock.Anything, testTeamID, "q").Return(vec, testEmbeddingModel, nil)
	// Page 2, per_page 10 -> offset (2-1)*10 = 10.
	repo.EXPECT().
		SearchSimilar(mock.Anything,
			mock.MatchedBy(func(s repositories.SearchScope) bool {
				return s.TeamID == testTeamID && s.ProjectID == "" && s.Page == repositories.Page{Limit: 10, Offset: 10}
			}),
			vec, testEmbeddingModel).
		Return([]models.SearchResultRow{}, 42, nil)

	resp, err := svc.Search(context.Background(), testTeamID, &models.SearchRequest{
		Query: "q", Page: 2, PerPage: 10,
	})

	require.NoError(t, err)
	assert.Equal(t, 42, resp.TotalCount)
	assert.Equal(t, 5, resp.TotalPages) // ceil(42/10)
	assert.Equal(t, 2, resp.Page)
	assert.Equal(t, 10, resp.PerPage)
}

func TestSearchService_Search_EmbedderError(t *testing.T) {
	svc, _, embedder := newTestSearchService(t)
	embedder.EXPECT().EmbedQuery(mock.Anything, testTeamID, "q").Return(nil, "", errors.New("ai down"))

	_, err := svc.Search(context.Background(), testTeamID, &models.SearchRequest{
		Query: "q", Page: 1, PerPage: 10,
	})

	assert.Error(t, err)
	assert.Contains(t, err.Error(), "failed to embed query")
}

func TestSearchService_Search_RepoError(t *testing.T) {
	svc, repo, embedder := newTestSearchService(t)
	vec := validVector()
	embedder.EXPECT().EmbedQuery(mock.Anything, testTeamID, "q").Return(vec, testEmbeddingModel, nil)
	repo.EXPECT().
		SearchSimilar(mock.Anything,
			mock.MatchedBy(func(s repositories.SearchScope) bool {
				return s.TeamID == testTeamID && s.ProjectID == "" && s.Page == repositories.Page{Limit: 10, Offset: 0}
			}),
			vec, testEmbeddingModel).
		Return(nil, 0, errors.New("db error"))

	_, err := svc.Search(context.Background(), testTeamID, &models.SearchRequest{
		Query: "q", Page: 1, PerPage: 10,
	})

	assert.Error(t, err)
}

func enabledRanking() services.SearchRankingConfig {
	return services.SearchRankingConfig{
		Enabled:         true,
		WeightRelevance: 0.5,
		WeightCreated:   0.3,
		WeightUpdated:   0.2,
		HalfLife:        90 * 24 * time.Hour,
		CandidateCap:    200,
	}
}

func TestSearchService_Search_RankingDisabled_FetchesExactPage(t *testing.T) {
	// With ranking off, the service must request exactly the page (per_page/offset)
	// and preserve the repository's distance order — no candidate-cap fetch.
	svc, repo, embedder := newTestSearchService(t)
	vec := validVector()

	embedder.EXPECT().EmbedQuery(mock.Anything, testTeamID, "q").Return(vec, testEmbeddingModel, nil)
	repo.EXPECT().
		SearchSimilar(mock.Anything,
			mock.MatchedBy(func(s repositories.SearchScope) bool {
				return s.TeamID == testTeamID && s.ProjectID == "" && s.Page == repositories.Page{Limit: 10, Offset: 10}
			}),
			vec, testEmbeddingModel).
		Return([]models.SearchResultRow{
			{EntityType: "prompt", EntityID: "p-1", ChunkID: "c-1", Distance: 0.1},
			{EntityType: "prompt", EntityID: "p-2", ChunkID: "c-2", Distance: 0.2},
		}, 25, nil)

	resp, err := svc.Search(context.Background(), testTeamID, &models.SearchRequest{
		Query: "q", Page: 2, PerPage: 10,
	})

	require.NoError(t, err)
	assert.Equal(t, 25, resp.TotalCount)
	require.Len(t, resp.Results, 2)
	assert.Equal(t, "c-1", resp.Results[0].ChunkID)
	assert.Equal(t, "c-2", resp.Results[1].ChunkID)
}

func TestSearchService_Search_RankingEnabled_PullsCandidateCapAndReRanks(t *testing.T) {
	svc, repo, embedder := newTestSearchServiceWithRanking(t, enabledRanking())
	now := time.Date(2026, 5, 26, 0, 0, 0, 0, time.UTC)
	svc.SetClockForTest(func() time.Time { return now })
	vec := validVector()

	stale := now.Add(-360 * 24 * time.Hour) // ~4 half-lives => recency ~0.0625
	// Repo returns rows in ascending-distance order. After re-ranking, the fresher
	// row overtakes the slightly-closer-but-stale row, so the final order differs
	// from the distance order. This proves re-ranking actually runs.
	// c-stale: 0.5*0.70 + 0.5*~0.0625 ~= 0.381
	// c-fresh: 0.5*0.60 + 0.5*1.0      = 0.800
	candidates := []models.SearchResultRow{
		{
			EntityType: "prompt",
			EntityID:   "p-stale",
			ChunkID:    "c-stale",
			Distance:   0.30,
			CreatedAt:  stale,
			UpdatedAt:  stale,
		},
		{EntityType: "prompt", EntityID: "p-fresh", ChunkID: "c-fresh", Distance: 0.40, CreatedAt: now, UpdatedAt: now},
	}

	embedder.EXPECT().EmbedQuery(mock.Anything, testTeamID, "q").Return(vec, testEmbeddingModel, nil)
	// Ranking on: candidate cap (200) with offset 0, regardless of page size.
	repo.EXPECT().
		SearchSimilar(mock.Anything,
			mock.MatchedBy(func(s repositories.SearchScope) bool {
				return s.TeamID == testTeamID && s.ProjectID == "" && s.Page == repositories.Page{Limit: 200, Offset: 0}
			}),
			vec, testEmbeddingModel).
		Return(candidates, 2, nil)

	resp, err := svc.Search(context.Background(), testTeamID, &models.SearchRequest{
		Query: "q", Page: 1, PerPage: 10,
	})

	require.NoError(t, err)
	assert.Equal(t, 2, resp.TotalCount)
	require.Len(t, resp.Results, 2)
	// Re-ranked: fresher row first despite its larger distance.
	assert.Equal(t, "c-fresh", resp.Results[0].ChunkID)
	assert.Equal(t, "c-stale", resp.Results[1].ChunkID)
	// Score stays pure relevance (clampScore(1-distance)), unchanged by ranking.
	assert.InDelta(t, 0.60, resp.Results[0].Score, 0.0001)
	assert.InDelta(t, 0.70, resp.Results[1].Score, 0.0001)
}

func TestSearchService_Search_RankingEnabled_PaginatesReRankedPool(t *testing.T) {
	svc, repo, embedder := newTestSearchServiceWithRanking(t, enabledRanking())
	now := time.Date(2026, 5, 26, 0, 0, 0, 0, time.UTC)
	svc.SetClockForTest(func() time.Time { return now })
	vec := validVector()

	day := 24 * time.Hour
	mkRow := func(id string, ageDays int) models.SearchResultRow {
		created := now.Add(-time.Duration(ageDays) * day)
		return models.SearchResultRow{
			EntityType: "prompt", EntityID: id, ChunkID: id,
			Distance: 0.3, CreatedAt: created, UpdatedAt: now,
		}
	}
	// Four equally relevant candidates differing only by created_at; newest first
	// after re-rank. Page 2 (per_page 2) must return the two oldest.
	candidates := []models.SearchResultRow{
		mkRow("c1", 3), mkRow("c2", 1), mkRow("c3", 2), mkRow("c4", 0),
	}
	// Re-ranked newest-first: c4 (0d), c2 (-1d), c3 (-2d), c1 (-3d).

	embedder.EXPECT().EmbedQuery(mock.Anything, testTeamID, "q").Return(vec, testEmbeddingModel, nil)
	repo.EXPECT().
		SearchSimilar(mock.Anything,
			mock.MatchedBy(func(s repositories.SearchScope) bool {
				return s.TeamID == testTeamID && s.ProjectID == "" && s.Page == repositories.Page{Limit: 200, Offset: 0}
			}),
			vec, testEmbeddingModel).
		Return(candidates, 4, nil)

	resp, err := svc.Search(context.Background(), testTeamID, &models.SearchRequest{
		Query: "q", Page: 2, PerPage: 2,
	})

	require.NoError(t, err)
	assert.Equal(t, 4, resp.TotalCount)
	assert.Equal(t, 2, resp.TotalPages)
	require.Len(t, resp.Results, 2)
	assert.Equal(t, "c3", resp.Results[0].ChunkID)
	assert.Equal(t, "c1", resp.Results[1].ChunkID)
}

func TestSearchService_Search_RankingEnabled_OffsetBeyondPoolReturnsEmpty(t *testing.T) {
	svc, repo, embedder := newTestSearchServiceWithRanking(t, enabledRanking())
	svc.SetClockForTest(time.Now)
	vec := validVector()

	embedder.EXPECT().EmbedQuery(mock.Anything, testTeamID, "q").Return(vec, testEmbeddingModel, nil)
	repo.EXPECT().
		SearchSimilar(mock.Anything,
			mock.MatchedBy(func(s repositories.SearchScope) bool {
				return s.TeamID == testTeamID && s.ProjectID == "" && s.Page == repositories.Page{Limit: 200, Offset: 0}
			}),
			vec, testEmbeddingModel).
		Return([]models.SearchResultRow{
			{EntityType: "prompt", EntityID: "p-1", ChunkID: "c-1", Distance: 0.1},
		}, 1, nil)

	// Page 5 with per_page 10 -> offset 40, beyond the single-row pool.
	resp, err := svc.Search(context.Background(), testTeamID, &models.SearchRequest{
		Query: "q", Page: 5, PerPage: 10,
	})

	require.NoError(t, err)
	assert.Equal(t, 1, resp.TotalCount) // pool size (equals the full match count here)
	assert.Empty(t, resp.Results)
}

func TestSearchService_Search_RankingEnabled_TotalCountCappedToPool(t *testing.T) {
	// When more rows match than the candidate cap, only the re-ranked pool is
	// paginable, so TotalCount/TotalPages report the pool size rather than the full
	// match count — keeping pagination metadata consistent with the reachable rows.
	cfg := enabledRanking()
	cfg.CandidateCap = 3
	svc, repo, embedder := newTestSearchServiceWithRanking(t, cfg)
	svc.SetClockForTest(time.Now)
	vec := validVector()

	embedder.EXPECT().EmbedQuery(mock.Anything, testTeamID, "q").Return(vec, testEmbeddingModel, nil)
	// Pool capped at 3, but 100 rows match overall.
	repo.EXPECT().
		SearchSimilar(mock.Anything,
			mock.MatchedBy(func(s repositories.SearchScope) bool {
				return s.TeamID == testTeamID && s.ProjectID == "" && s.Page == repositories.Page{Limit: 3, Offset: 0}
			}),
			vec, testEmbeddingModel).
		Return([]models.SearchResultRow{
			{EntityType: "prompt", EntityID: "p-1", ChunkID: "c-1", Distance: 0.1},
			{EntityType: "prompt", EntityID: "p-2", ChunkID: "c-2", Distance: 0.2},
			{EntityType: "prompt", EntityID: "p-3", ChunkID: "c-3", Distance: 0.3},
		}, 100, nil)

	resp, err := svc.Search(context.Background(), testTeamID, &models.SearchRequest{
		Query: "q", Page: 1, PerPage: 2,
	})

	require.NoError(t, err)
	assert.Equal(t, 3, resp.TotalCount) // capped to the candidate pool, not 100
	assert.Equal(t, 2, resp.TotalPages) // ceil(3/2)
	require.Len(t, resp.Results, 2)
}

func TestSearchService_Search_RankingEnabled_RepoError(t *testing.T) {
	svc, repo, embedder := newTestSearchServiceWithRanking(t, enabledRanking())
	vec := validVector()
	embedder.EXPECT().EmbedQuery(mock.Anything, testTeamID, "q").Return(vec, testEmbeddingModel, nil)
	repo.EXPECT().
		SearchSimilar(mock.Anything,
			mock.MatchedBy(func(s repositories.SearchScope) bool {
				return s.TeamID == testTeamID && s.ProjectID == "" && s.Page == repositories.Page{Limit: 200, Offset: 0}
			}),
			vec, testEmbeddingModel).
		Return(nil, 0, errors.New("db error"))

	_, err := svc.Search(context.Background(), testTeamID, &models.SearchRequest{
		Query: "q", Page: 1, PerPage: 10,
	})

	assert.Error(t, err)
}

// When the embedder reports no provider (ErrNoEmbeddingProvider), the service must
// fall back to the keyword path: SearchKeyword is called with the raw query (not a
// vector), and SearchSimilar is never invoked. Using NewMockSearchRepository(t),
// an unexpected SearchSimilar call would fail the test.
func TestSearchService_Search_NoProvider_FallsBackToKeyword(t *testing.T) {
	svc, repo, embedder := newTestSearchService(t)
	now := time.Now()

	embedder.EXPECT().EmbedQuery(mock.Anything, testTeamID, "hello world").Return(nil, "", services.ErrNoEmbeddingProvider)
	repo.EXPECT().
		SearchKeyword(mock.Anything,
			scopeFor([]string{"prompt", "artifact", "blueprint", "memory"}, "", repositories.Page{Limit: 10, Offset: 0}),
			"hello world").
		Return([]models.SearchResultRow{
			{
				EntityType: "prompt", EntityID: "p-1", ChunkID: "p-1",
				Title: "T", Slug: "my-prompt", ProjectID: "proj-1", ProjectName: "Project One",
				ChunkContent: "", SourceBody: "hello world body", Distance: 0.4, UpdatedAt: now,
			},
		}, 1, nil)

	resp, err := svc.Search(context.Background(), testTeamID, &models.SearchRequest{
		Query: "hello world", Page: 1, PerPage: 10,
	})

	require.NoError(t, err)
	require.Len(t, resp.Results, 1)
	assert.Equal(t, 1, resp.TotalCount)
	assert.Equal(t, "p-1", resp.Results[0].ID)
	// Score is derived from the row's Distance (1 - ts_rank) exactly as the semantic
	// path does, so keyword scores share the SearchResultItem contract.
	assert.InDelta(t, 0.6, resp.Results[0].Score, 0.0001)
	assert.Equal(t, "hello world body", resp.Results[0].Excerpt)
}

// The keyword path must thread the query, project filter and pagination offset into
// SearchKeyword verbatim, just as the semantic path does for SearchSimilar.
func TestSearchService_Search_NoProvider_ThreadsProjectAndPagination(t *testing.T) {
	svc, repo, embedder := newTestSearchService(t)
	projectID := "7c9e6679-7425-40de-944b-e07fc1f90ae7"

	embedder.EXPECT().EmbedQuery(mock.Anything, testTeamID, "q").Return(nil, "", services.ErrNoEmbeddingProvider)
	// Page 2, per_page 10 -> offset 10; project_id threaded through; types preserved.
	repo.EXPECT().
		SearchKeyword(mock.Anything,
			scopeFor([]string{"memory", "prompt"}, projectID, repositories.Page{Limit: 10, Offset: 10}),
			"q").
		Return([]models.SearchResultRow{}, 42, nil)

	resp, err := svc.Search(context.Background(), testTeamID, &models.SearchRequest{
		Query: "q", Types: []string{"memories", "prompts"}, ProjectID: projectID, Page: 2, PerPage: 10,
	})

	require.NoError(t, err)
	assert.Equal(t, 42, resp.TotalCount)
	assert.Equal(t, 5, resp.TotalPages)
}

// A non-sentinel embedder error must still fail the request (no silent fallback).
func TestSearchService_Search_EmbedderError_DoesNotFallBack(t *testing.T) {
	svc, _, embedder := newTestSearchService(t)
	embedder.EXPECT().EmbedQuery(mock.Anything, testTeamID, "q").Return(nil, "", errors.New("ai down"))

	_, err := svc.Search(context.Background(), testTeamID, &models.SearchRequest{
		Query: "q", Page: 1, PerPage: 10,
	})

	require.Error(t, err)
	assert.Contains(t, err.Error(), "failed to embed query")
}

// The keyword fallback participates in recency re-ranking identically to semantic
// search: with ranking enabled it pulls the candidate cap (offset 0) via
// SearchKeyword and re-orders by the blended score.
func TestSearchService_Search_NoProvider_RankingEnabledReRanks(t *testing.T) {
	svc, repo, embedder := newTestSearchServiceWithRanking(t, enabledRanking())
	now := time.Date(2026, 5, 26, 0, 0, 0, 0, time.UTC)
	svc.SetClockForTest(func() time.Time { return now })

	stale := now.Add(-360 * 24 * time.Hour)
	candidates := []models.SearchResultRow{
		{EntityType: "prompt", EntityID: "p-stale", ChunkID: "c-stale", Distance: 0.30, CreatedAt: stale, UpdatedAt: stale},
		{EntityType: "prompt", EntityID: "p-fresh", ChunkID: "c-fresh", Distance: 0.40, CreatedAt: now, UpdatedAt: now},
	}

	embedder.EXPECT().EmbedQuery(mock.Anything, testTeamID, "q").Return(nil, "", services.ErrNoEmbeddingProvider)
	repo.EXPECT().
		SearchKeyword(mock.Anything,
			mock.MatchedBy(func(s repositories.SearchScope) bool {
				return s.TeamID == testTeamID && s.ProjectID == "" && s.Page == repositories.Page{Limit: 200, Offset: 0}
			}),
			"q").
		Return(candidates, 2, nil)

	resp, err := svc.Search(context.Background(), testTeamID, &models.SearchRequest{
		Query: "q", Page: 1, PerPage: 10,
	})

	require.NoError(t, err)
	require.Len(t, resp.Results, 2)
	// Fresher row overtakes the slightly-more-relevant but stale row after re-ranking.
	assert.Equal(t, "c-fresh", resp.Results[0].ChunkID)
	assert.Equal(t, "c-stale", resp.Results[1].ChunkID)
}

// testTeamIDB is a second team, used to prove two teams get different ordering.
const testTeamIDB = "660e8400-e29b-41d4-a716-446655440001"

// twoTeamCandidates is one corpus: a stale-but-closer row and a fresh-but-farther
// row. Which one wins is decided entirely by the ranking profile applied.
func twoTeamCandidates(now time.Time) []models.SearchResultRow {
	stale := now.Add(-360 * 24 * time.Hour)
	return []models.SearchResultRow{
		{EntityType: "prompt", EntityID: "p-stale", ChunkID: "c-stale", Distance: 0.30, CreatedAt: stale, UpdatedAt: stale},
		{EntityType: "prompt", EntityID: "p-fresh", ChunkID: "c-fresh", Distance: 0.40, CreatedAt: now, UpdatedAt: now},
	}
}

// TestSearchService_Search_PerTeamProfilesChangeOrdering is the test that proves
// the feature: same query, same corpus, two teams with different stored
// profiles, different result ordering.
func TestSearchService_Search_PerTeamProfilesChangeOrdering(t *testing.T) {
	relevanceOnly := enabledRanking()
	relevanceOnly.WeightRelevance, relevanceOnly.WeightCreated, relevanceOnly.WeightUpdated = 1, 0, 0

	recencyOnly := enabledRanking()
	recencyOnly.WeightRelevance, recencyOnly.WeightCreated, recencyOnly.WeightUpdated = 0, 1, 0

	svc, repo, embedder := newTestSearchServiceWithResolver(t, perTeamRanking{
		byTeam: map[string]services.SearchRankingConfig{
			testTeamID:  relevanceOnly,
			testTeamIDB: recencyOnly,
		},
	})
	now := time.Date(2026, 5, 26, 0, 0, 0, 0, time.UTC)
	svc.SetClockForTest(func() time.Time { return now })
	vec := validVector()
	candidates := twoTeamCandidates(now)

	for _, teamID := range []string{testTeamID, testTeamIDB} {
		tid := teamID
		embedder.EXPECT().EmbedQuery(mock.Anything, tid, "q").Return(vec, testEmbeddingModel, nil)
		repo.EXPECT().
			SearchSimilar(mock.Anything,
				mock.MatchedBy(func(s repositories.SearchScope) bool {
					return s.TeamID == tid && s.ProjectID == "" && s.Page == repositories.Page{Limit: 200, Offset: 0}
				}),
				vec, testEmbeddingModel).
			Return(candidates, 2, nil)
	}

	search := func(teamID string) []string {
		resp, err := svc.Search(context.Background(), teamID, &models.SearchRequest{
			Query: "q", Page: 1, PerPage: 10,
		})
		require.NoError(t, err)
		ids := make([]string, 0, len(resp.Results))
		for _, r := range resp.Results {
			ids = append(ids, r.ChunkID)
		}
		return ids
	}

	relevanceTeam := search(testTeamID)
	recencyTeam := search(testTeamIDB)

	assert.Equal(t, []string{"c-stale", "c-fresh"}, relevanceTeam,
		"a relevance-only profile must order by distance")
	assert.Equal(t, []string{"c-fresh", "c-stale"}, recencyTeam,
		"a recency-only profile must put the fresher row first")
	assert.NotEqual(t, relevanceTeam, recencyTeam,
		"two teams with different profiles must not share an ordering")
}

// TestSearchService_Search_TeamWithoutOverrideMatchesInstanceDefaults is the
// no-regression guard for existing deployments: a team with no stored row must
// rank exactly as the instance defaults do. It drives the REAL resolver over a
// repository reporting the (nil, nil) miss, so the fallback path is exercised
// end to end rather than stubbed.
func TestSearchService_Search_TeamWithoutOverrideMatchesInstanceDefaults(t *testing.T) {
	settingsRepo := repomocks.NewMockTeamSearchSettingsRepository(t)
	settingsRepo.EXPECT().Get(mock.Anything, testTeamID).Return(nil, nil)
	instance := svcmocks.NewMockInstanceSearchSettingsResolver(t)
	instance.EXPECT().Resolve(mock.Anything).Return(models.InstanceSearchSettingsValues{
		RecencyRankingEnabled: true,
		RankWeightRelevance:   0.5,
		RankWeightCreated:     0.3,
		RankWeightUpdated:     0.2,
		RankHalfLifeDays:      90,
		RankCandidateCap:      200,
	})
	resolver := services.NewTeamSearchSettingsResolver(
		settingsRepo, services.StubOrganizationSearch{}, services.StubOverrides(true), instance, slog.New(slog.DiscardHandler))

	svc, repo, embedder := newTestSearchServiceWithResolver(t, resolver)
	now := time.Date(2026, 5, 26, 0, 0, 0, 0, time.UTC)
	svc.SetClockForTest(func() time.Time { return now })
	vec := validVector()

	embedder.EXPECT().EmbedQuery(mock.Anything, testTeamID, "q").Return(vec, testEmbeddingModel, nil)
	repo.EXPECT().
		SearchSimilar(mock.Anything,
			mock.MatchedBy(func(s repositories.SearchScope) bool {
				return s.TeamID == testTeamID && s.ProjectID == "" && s.Page == repositories.Page{Limit: 200, Offset: 0}
			}),
			vec, testEmbeddingModel).
		Return(twoTeamCandidates(now), 2, nil)

	resp, err := svc.Search(context.Background(), testTeamID, &models.SearchRequest{
		Query: "q", Page: 1, PerPage: 10,
	})

	require.NoError(t, err)
	require.Len(t, resp.Results, 2)
	// Identical to TestSearchService_Search_RankingEnabled_PullsCandidateCapAndReRanks,
	// which uses the same profile as a frozen config: the refactor changed where the
	// config comes from, not what it does.
	assert.Equal(t, "c-fresh", resp.Results[0].ChunkID)
	assert.Equal(t, "c-stale", resp.Results[1].ChunkID)
}

// TestSearchService_SearchRows_ReturnsFullSourceBodies pins that SearchRows is
// the same search as Search — same page arithmetic, filters and repository call
// — but hands back the rows, whose SourceBody is the whole document rather than
// the 500-rune excerpt Search derives from it (#1073).
func TestSearchService_SearchRows_ReturnsFullSourceBodies(t *testing.T) {
	svc, repo, embedder := newTestSearchService(t)
	vec := validVector()
	longBody := strings.Repeat("x", 2000)
	projectID := "7c9e6679-7425-40de-944b-e07fc1f90ae7"

	embedder.EXPECT().EmbedQuery(mock.Anything, testTeamID, "q").Return(vec, testEmbeddingModel, nil)
	repo.EXPECT().
		SearchSimilar(mock.Anything,
			scopeFor([]string{"memory"}, projectID, repositories.Page{Limit: 3, Offset: 0}),
			vec, testEmbeddingModel).
		Return([]models.SearchResultRow{{EntityType: "memory", EntityID: "m1", SourceBody: longBody}}, 1, nil)

	rows, err := svc.SearchRows(context.Background(), testTeamID, &models.SearchRequest{
		Query: "q", Types: []string{"memories"}, ProjectID: projectID, Page: 1, PerPage: 3,
	})

	require.NoError(t, err)
	require.Len(t, rows, 1)
	assert.Equal(t, longBody, rows[0].SourceBody)
}

// TestSearchService_SearchRows_UsesTheKeywordFallback pins that SearchRows
// inherits the keyword-FTS fallback, so the summary works without an embedding
// provider (decision D8).
func TestSearchService_SearchRows_UsesTheKeywordFallback(t *testing.T) {
	svc, repo, embedder := newTestSearchService(t)

	embedder.EXPECT().EmbedQuery(mock.Anything, testTeamID, "q").Return(nil, "", services.ErrNoEmbeddingProvider)
	repo.EXPECT().
		SearchKeyword(mock.Anything,
			scopeFor([]string{"prompt", "artifact", "blueprint", "memory"}, "", repositories.Page{Limit: 5, Offset: 0}),
			"q").
		Return([]models.SearchResultRow{{EntityType: "prompt", EntityID: "p1", SourceBody: "body"}}, 1, nil)

	rows, err := svc.SearchRows(context.Background(), testTeamID, &models.SearchRequest{
		Query: "q", Page: 1, PerPage: 5,
	})

	require.NoError(t, err)
	require.Len(t, rows, 1)
	assert.Equal(t, "body", rows[0].SourceBody)
}

func TestSearchService_SearchRows_PropagatesEmbedFailure(t *testing.T) {
	svc, _, embedder := newTestSearchService(t)

	embedder.EXPECT().EmbedQuery(mock.Anything, testTeamID, "q").Return(nil, "", errors.New("boom"))

	_, err := svc.SearchRows(context.Background(), testTeamID, &models.SearchRequest{
		Query: "q", Page: 1, PerPage: 5,
	})

	require.Error(t, err)
}

func TestSearchService_Search_ExpandsSharedTeamsAndLabelsResults(t *testing.T) {
	const sharedTeamID = "99999999-9999-4999-8999-999999999999"
	svc, repo, shares, embedder := newTestSearchServiceWithShares(t, staticRanking{})
	vec := validVector()
	now := time.Now()
	orgID := "11111111-1111-4111-8111-111111111111"
	ctx := contextkeys.WithCredentialOrganization(context.Background(), orgID)

	shares.EXPECT().ListSharedSourceTeamIDs(mock.Anything, testTeamID, &orgID).
		Return([]string{sharedTeamID}, nil).Once()
	// Single query embedding for searching team + shared teams in one pass.
	embedder.EXPECT().EmbedQuery(mock.Anything, testTeamID, "standards").
		Return(vec, testEmbeddingModel, nil).Once()
	repo.EXPECT().
		SearchSimilar(mock.Anything,
			scopeFor([]string{"prompt", "artifact", "blueprint", "memory"}, "",
				repositories.Page{Limit: 10, Offset: 0}, sharedTeamID),
			vec, testEmbeddingModel).
		Return([]models.SearchResultRow{
			{
				EntityType: "prompt", EntityID: "p-own", ChunkID: "c-1", Title: "Own", Slug: "own",
				TeamID: testTeamID, TeamName: "Product", TeamSlug: "product",
				ProjectID: "proj-1", ProjectName: "App", ChunkContent: "own text", Distance: 0.2, UpdatedAt: now,
			},
			{
				EntityType: "blueprint", EntityID: "b-shared", ChunkID: "c-2", Title: "Org Guide", Slug: "org-guide",
				TeamID: sharedTeamID, TeamName: "Platform", TeamSlug: "platform",
				ProjectID: "proj-2", ProjectName: "Standards", ChunkContent: "shared text", Distance: 0.2, UpdatedAt: now,
			},
		}, 2, nil).Once()

	resp, err := svc.Search(ctx, testTeamID, &models.SearchRequest{Query: "standards", Page: 1, PerPage: 10})
	require.NoError(t, err)
	require.Len(t, resp.Results, 2)

	assert.Equal(t, testTeamID, resp.Results[0].TeamID)
	assert.Equal(t, "Product", resp.Results[0].TeamName)
	assert.Equal(t, "product", resp.Results[0].TeamSlug)
	assert.False(t, resp.Results[0].Shared)

	assert.Equal(t, sharedTeamID, resp.Results[1].TeamID)
	assert.Equal(t, "Platform", resp.Results[1].TeamName)
	assert.Equal(t, "platform", resp.Results[1].TeamSlug)
	assert.True(t, resp.Results[1].Shared)
}

func TestSearchService_Search_IncludeSharedFalseSkipsExpansion(t *testing.T) {
	svc, repo, _, embedder := newTestSearchServiceWithShares(t, staticRanking{})
	vec := validVector()
	includeShared := false

	// shares.ListSharedSourceTeamIDs must NOT be called at all.
	embedder.EXPECT().EmbedQuery(mock.Anything, testTeamID, "q").Return(vec, testEmbeddingModel, nil).Once()
	repo.EXPECT().
		SearchSimilar(mock.Anything,
			scopeFor([]string{"prompt", "artifact", "blueprint", "memory"}, "",
				repositories.Page{Limit: 10, Offset: 0}),
			vec, testEmbeddingModel).
		Return([]models.SearchResultRow{}, 0, nil).Once()

	resp, err := svc.Search(context.Background(), testTeamID, &models.SearchRequest{
		Query: "q", IncludeShared: &includeShared, Page: 1, PerPage: 10,
	})
	require.NoError(t, err)
	assert.Empty(t, resp.Results)
}

func TestSearchService_Search_DirectSearchInsideSharedTeamDoesNotChainTransitively(t *testing.T) {
	const (
		uppercaseTeamID    = "550E8400-E29B-41D4-A716-446655440000"
		unhyphenatedTeamID = "550e8400e29b41d4a716446655440000"
	)
	for name, ctxTeamID := range map[string]string{
		"canonical":    testTeamID,
		"uppercase":    uppercaseTeamID,
		"unhyphenated": unhyphenatedTeamID,
	} {
		t.Run(name, func(t *testing.T) {
			svc, repo, _, embedder := newTestSearchServiceWithShares(t, staticRanking{})
			vec := validVector()
			includeShared := true

			// Non-member access on ctx (even with non-canonical UUID encoding from a
			// raw path param) must never expand shared teams when the service receives
			// the canonical UUID.
			ctx := services.WithTeamAccess(context.Background(), services.TeamAccess{
				UserID: "user-1", TeamID: ctxTeamID, Level: services.TeamAccessLevel("shared"),
			})

			embedder.EXPECT().EmbedQuery(mock.Anything, testTeamID, "q").Return(vec, testEmbeddingModel, nil).Once()
			repo.EXPECT().
				SearchSimilar(mock.Anything,
					scopeFor([]string{"prompt", "artifact", "blueprint", "memory"}, "",
						repositories.Page{Limit: 10, Offset: 0}),
					vec, testEmbeddingModel).
				Return([]models.SearchResultRow{}, 0, nil).Once()

			_, err := svc.Search(ctx, testTeamID, &models.SearchRequest{
				Query: "q", IncludeShared: &includeShared, Page: 1, PerPage: 10,
			})
			require.NoError(t, err)
		})
	}
}

func TestSearchService_Search_NonCanonicalSearchingTeamIDLabelsOwnRowsNotShared(t *testing.T) {
	const (
		uppercaseTeamID = "550E8400-E29B-41D4-A716-446655440000"
		sharedTeamID    = "99999999-9999-4999-8999-999999999999"
	)
	svc, repo, shares, embedder := newTestSearchServiceWithShares(t, staticRanking{})
	vec := validVector()

	shares.EXPECT().ListSharedSourceTeamIDs(mock.Anything, uppercaseTeamID, (*string)(nil)).
		Return([]string{sharedTeamID}, nil).Once()
	embedder.EXPECT().EmbedQuery(mock.Anything, uppercaseTeamID, "q").
		Return(vec, testEmbeddingModel, nil).Once()
	repo.EXPECT().
		SearchSimilar(mock.Anything, mock.Anything, vec, testEmbeddingModel).
		Return([]models.SearchResultRow{
			{EntityType: "prompt", EntityID: "p-own", ChunkID: "c-1", TeamID: testTeamID, TeamName: "Product", TeamSlug: "product"},
			{EntityType: "prompt", EntityID: "p-shared", ChunkID: "c-2", TeamID: sharedTeamID, TeamName: "Platform", TeamSlug: "platform"},
		}, 2, nil).Once()

	resp, err := svc.Search(context.Background(), uppercaseTeamID, &models.SearchRequest{Query: "q", Page: 1, PerPage: 10})
	require.NoError(t, err)
	require.Len(t, resp.Results, 2)
	assert.False(t, resp.Results[0].Shared)
	assert.True(t, resp.Results[1].Shared)
}

func TestSearchService_Search_SharedTeamsWorkWithKeywordFallback(t *testing.T) {
	const sharedTeamID = "99999999-9999-4999-8999-999999999999"
	svc, repo, shares, embedder := newTestSearchServiceWithShares(t, staticRanking{})

	shares.EXPECT().ListSharedSourceTeamIDs(mock.Anything, testTeamID, (*string)(nil)).
		Return([]string{sharedTeamID}, nil).Once()
	embedder.EXPECT().EmbedQuery(mock.Anything, testTeamID, "runbook").
		Return(nil, "", services.ErrNoEmbeddingProvider).Once()
	repo.EXPECT().
		SearchKeyword(mock.Anything,
			scopeFor([]string{"prompt", "artifact", "blueprint", "memory"}, "",
				repositories.Page{Limit: 10, Offset: 0}, sharedTeamID),
			"runbook").
		Return([]models.SearchResultRow{{
			EntityType: "artifact", EntityID: "a-1", ChunkID: "a-1", Title: "Org Runbook", Slug: "org-runbook",
			TeamID: sharedTeamID, TeamName: "Platform", TeamSlug: "platform",
			ProjectID: "proj-1", ProjectName: "Ops", SourceBody: "runbook content", Distance: 0.3,
		}}, 1, nil).Once()

	resp, err := svc.Search(context.Background(), testTeamID, &models.SearchRequest{
		Query: "runbook", Page: 1, PerPage: 10,
	})
	require.NoError(t, err)
	require.Len(t, resp.Results, 1)
	assert.Equal(t, sharedTeamID, resp.Results[0].TeamID)
	assert.True(t, resp.Results[0].Shared)
}

func TestSearchService_Search_ShareResolutionErrorFailsClosed(t *testing.T) {
	svc, _, shares, _ := newTestSearchServiceWithShares(t, staticRanking{})

	shares.EXPECT().ListSharedSourceTeamIDs(mock.Anything, testTeamID, (*string)(nil)).
		Return(nil, errors.New("shares db down")).Once()

	_, err := svc.Search(context.Background(), testTeamID, &models.SearchRequest{
		Query: "q", Page: 1, PerPage: 10,
	})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "failed to resolve shared teams")
}
