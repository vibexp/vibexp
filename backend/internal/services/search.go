package services

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"time"

	"github.com/vibexp/vibexp/internal/contextkeys"
	"github.com/vibexp/vibexp/internal/models"
	"github.com/vibexp/vibexp/internal/repositories"
)

// searchExcerptMaxLen bounds the length of a result excerpt in runes.
const searchExcerptMaxLen = 500

// pluralToSingular maps the request's plural resource type to the singular
// embeddings entity_type value.
var pluralToSingular = map[string]string{
	"prompts":    "prompt",
	"artifacts":  "artifact",
	"blueprints": "blueprint",
	"memories":   "memory",
}

// allEntityTypes is the singular entity_type set used when the request omits types.
var allEntityTypes = []string{"prompt", "artifact", "blueprint", "memory"}

// SearchService implements Searcher.
type SearchService struct {
	repo     repositories.SearchRepository
	shares   repositories.TeamShareRepository
	embedder QueryEmbedder
	logger   *slog.Logger
	settings SearchSettingsResolver
	// now returns the reference time for recency decay; overridable in tests.
	now func() time.Time
}

var (
	_ Searcher               = (*SearchService)(nil)
	_ SourceDocumentSearcher = (*SearchService)(nil)
)

// NewSearchService creates a new SearchService. shares resolves teams shared
// with the searching team in the same non-suspended organization (#1709).
// settings resolves the ranking config that applies to the searching team, so
// ordering is per-team rather than fixed for the process; when the resolved
// config is disabled the service preserves the historical relevance-only
// ordering. The model used to filter stored embeddings comes from the query
// embedder per request (the team's active provider — the organization's
// embedding provider whenever teams are shared), so query and document vectors
// stay comparable in one pass.
func NewSearchService(
	repo repositories.SearchRepository,
	shares repositories.TeamShareRepository,
	embedder QueryEmbedder,
	logger *slog.Logger,
	settings SearchSettingsResolver,
) *SearchService {
	return &SearchService{
		repo:     repo,
		shares:   shares,
		embedder: embedder,
		logger:   logger,
		settings: settings,
		now:      time.Now,
	}
}

// Search embeds the query and runs semantic (vector) search across the
// searching team and (unless disabled or non-member read-only) teams shared
// with it in the same organization; when no embedding provider is configured it
// falls back to keyword (full-text) search over the source tables across the
// same team set, so search still works out-of-the-box. Either way it fetches
// matches, orders them (relevance-only or recency-blended depending on the
// ranking config), and maps the requested page to the response DTO.
func (s *SearchService) Search(
	ctx context.Context,
	teamID string,
	req *models.SearchRequest,
) (*models.SearchResultsResponse, error) {
	pageRows, total, err := s.searchRows(ctx, teamID, req)
	if err != nil {
		return nil, err
	}

	items := make([]models.SearchResultItem, 0, len(pageRows))
	for i := range pageRows {
		items = append(items, mapRowToItem(&pageRows[i], teamID))
	}

	return &models.SearchResultsResponse{
		Results:    items,
		TotalCount: total,
		Page:       req.Page,
		PerPage:    req.PerPage,
		TotalPages: totalPages(total, req.PerPage),
	}, nil
}

// SearchRows implements SourceDocumentSearcher: the same search as Search —
// same tenancy, filters, ranking and keyword fallback — but returning the
// requested page as repository rows, which carry each match's full SourceBody
// rather than a 500-character excerpt. It exists so the search summary (#1073)
// reads the documents search ranked without a second, divergent query path.
func (s *SearchService) SearchRows(
	ctx context.Context,
	teamID string,
	req *models.SearchRequest,
) ([]models.SearchResultRow, error) {
	rows, _, err := s.searchRows(ctx, teamID, req)
	return rows, err
}

// searchRows is the single choke point behind Search and SearchRows: it resolves
// shared teams (unless disabled or searching directly inside a shared team as a
// non-member), embeds the query once (or falls back to keyword search), resolves
// the searching team's ranking and returns the requested page of rows plus the
// paginable match count.
func (s *SearchService) searchRows(
	ctx context.Context,
	teamID string,
	req *models.SearchRequest,
) ([]models.SearchResultRow, int, error) {
	entityTypes := resolveEntityTypes(req.Types)

	sharedTeamIDs, err := s.resolveSharedTeamIDs(ctx, teamID, req)
	if err != nil {
		return nil, 0, err
	}

	vector, model, err := s.embedder.EmbedQuery(ctx, teamID, req.Query)
	keyword := errors.Is(err, ErrNoEmbeddingProvider)
	if err != nil && !keyword {
		return nil, 0, fmt.Errorf("SearchService.Search: failed to embed query: %w", err)
	}

	// Resolved once per search for the searching team, after the embedding step
	// so a failed embed does not cost a settings lookup. Every ordering decision
	// below uses this value rather than any process-wide config.
	ranking := s.settings.Resolve(ctx, teamID)

	pageRows, total, err := s.fetchPage(ctx, FetchPageParams{
		TeamID:        teamID,
		SharedTeamIDs: sharedTeamIDs,
		Vector:        vector,
		Model:         model,
		Keyword:       keyword,
		EntityTypes:   entityTypes,
		Req:           req,
		Ranking:       ranking,
	})
	if err != nil {
		return nil, 0, err
	}

	if total == 0 {
		// No matches can mean a genuinely empty result or, in semantic mode, that no
		// embeddings exist for the configured model (e.g. the embedding model id
		// changed). Log the mode and enough context to tell these apart without
		// warning-level noise.
		mode := "semantic"
		if keyword {
			mode = "keyword"
		}
		s.logger.With(
			"team_id", teamID,
			"shared_team_count", len(sharedTeamIDs),
			"model_id", model,
			"entity_types", entityTypes,
			"mode", mode,
		).
			Debug("search returned no results")
	}

	return pageRows, total, nil
}

// resolveSharedTeamIDs determines which teams are expanded alongside teamID.
// Expansion is skipped when include_shared is false, when no share repository
// is configured, or when the caller was admitted to teamID without membership
// (e.g., as a share reader once #1706 lands) so searching directly inside a
// shared team never transitively chains to other teams shared with it (#1709).
func (s *SearchService) resolveSharedTeamIDs(
	ctx context.Context,
	teamID string,
	req *models.SearchRequest,
) ([]string, error) {
	if !req.ShouldIncludeShared() || s.shares == nil {
		return nil, nil
	}
	if access, ok := TeamAccessForTeam(ctx, teamID); ok && !access.IsMember() {
		return nil, nil
	}
	sharedIDs, err := s.shares.ListSharedSourceTeamIDs(
		ctx, teamID, contextkeys.CredentialOrganizationFilter(ctx),
	)
	if err != nil {
		return nil, fmt.Errorf("SearchService.Search: failed to resolve shared teams: %w", err)
	}
	return sharedIDs, nil
}

// FetchPageParams carries the already-resolved inputs of one page fetch.
// Bundling them keeps the signature stable as filtering and ranking inputs grow,
// and removes the chance of transposing two same-typed arguments (go:S107).
// ctx stays a separate first parameter, per Go convention.
//
// Ranking is the caller's already-resolved per-team config, passed in rather
// than read from the service so a single search cannot straddle two profiles.
type FetchPageParams struct {
	TeamID        string
	SharedTeamIDs []string
	Vector        []float32
	Model         string
	Keyword       bool
	EntityTypes   []string
	Req           *models.SearchRequest
	Ranking       SearchRankingConfig
}

// fetchPage returns the rows for the requested page plus the full match count.
// With recency ranking disabled it asks the repository for exactly the page
// (relevance order). With it enabled it pulls a relevance-ordered candidate pool,
// re-ranks by the blended score in memory, and slices out the page. The Keyword
// flag selects the full-text fallback (SearchKeyword) over semantic search
// (SearchSimilar); both return the same SearchResultRow shape, so the ranking and
// pagination logic below is identical for either path.
func (s *SearchService) fetchPage(
	ctx context.Context,
	p FetchPageParams,
) ([]models.SearchResultRow, int, error) {
	req := p.Req
	ranking := p.Ranking
	offset := (req.Page - 1) * req.PerPage

	fetch := func(limit, offset int) ([]models.SearchResultRow, int, error) {
		scope := repositories.SearchScope{
			TeamID:        p.TeamID,
			SharedTeamIDs: p.SharedTeamIDs,
			EntityTypes:   p.EntityTypes,
			ProjectID:     req.ProjectID,
			Page:          repositories.Page{Limit: limit, Offset: offset},
		}
		if p.Keyword {
			return s.repo.SearchKeyword(ctx, scope, req.Query)
		}
		return s.repo.SearchSimilar(ctx, scope, p.Vector, p.Model)
	}

	if !ranking.Enabled {
		rows, total, err := fetch(req.PerPage, offset)
		if err != nil {
			return nil, 0, fmt.Errorf("SearchService.Search: %w", err)
		}
		return rows, total, nil
	}

	candidates, total, err := fetch(ranking.CandidateCap, 0)
	if err != nil {
		return nil, 0, fmt.Errorf("SearchService.Search: %w", err)
	}

	ranked := rankCandidates(candidates, ranking, s.now(), p.TeamID)

	// Only the candidate pool is re-ranked and therefore paginable; report the
	// paginable count rather than the full match count so TotalCount/TotalPages
	// stay consistent with the rows actually reachable via pagination (otherwise
	// a page past the pool would be empty while TotalPages still claimed more).
	// total >= len(candidates) always, since the pool is capped at CandidateCap.
	pageableTotal := total
	if len(candidates) < pageableTotal {
		pageableTotal = len(candidates)
	}
	return paginateRows(ranked, offset, req.PerPage), pageableTotal, nil
}

// resolveEntityTypes maps the requested plural types to singular entity types,
// defaulting to all four when the request omits them. Unknown values are skipped
// (handler-level validation rejects them before reaching the service).
func resolveEntityTypes(requested []string) []string {
	if len(requested) == 0 {
		return allEntityTypes
	}
	resolved := make([]string, 0, len(requested))
	for _, t := range requested {
		if singular, ok := pluralToSingular[t]; ok {
			resolved = append(resolved, singular)
		}
	}
	if len(resolved) == 0 {
		return allEntityTypes
	}
	return resolved
}

// mapRowToItem builds a response item from a repository row, deriving the
// excerpt, source-team metadata, shared flag, and clamped relevance score.
func mapRowToItem(row *models.SearchResultRow, searchingTeamID string) models.SearchResultItem {
	excerptSource := row.ChunkContent
	if excerptSource == "" {
		excerptSource = row.SourceBody
	}
	excerpt, _ := truncateExcerpt(excerptSource, searchExcerptMaxLen)

	return models.SearchResultItem{
		Type:        row.EntityType,
		ID:          row.EntityID,
		Title:       row.Title,
		Slug:        row.Slug,
		TeamID:      row.TeamID,
		TeamName:    row.TeamName,
		TeamSlug:    row.TeamSlug,
		Shared:      row.TeamID != "" && !sameTeamID(row.TeamID, searchingTeamID),
		ProjectID:   row.ProjectID,
		ProjectName: row.ProjectName,
		Excerpt:     excerpt,
		Score:       clampScore(1 - row.Distance),
		ChunkID:     row.ChunkID,
		UpdatedAt:   row.UpdatedAt,
	}
}

// truncateExcerpt truncates s to at most maxLen runes, appending "..." if truncated.
func truncateExcerpt(s string, maxLen int) (string, bool) {
	runes := []rune(s)
	if len(runes) <= maxLen {
		return s, false
	}
	return string(runes[:maxLen]) + "...", true
}

// clampScore constrains score to [0,1].
func clampScore(score float64) float64 {
	return math.Max(0, math.Min(1, score))
}

// totalPages computes ceil(total/perPage), returning 0 when there are no results.
func totalPages(total, perPage int) int {
	if total == 0 || perPage <= 0 {
		return 0
	}
	return (total + perPage - 1) / perPage
}
