package models

import "time"

// SearchRequest is the request body for the team-scoped semantic search endpoint.
// Types use the plural resource names (prompts, artifacts, blueprints, memories);
// they are mapped to the singular embeddings entity_type values internally.
// ProjectID, when set, restricts results from the searching team to a single
// project across every type while shared teams remain searched in full.
// IncludeShared defaults to true when nil (omitted).
type SearchRequest struct {
	Query         string   `json:"query" validate:"required,max=1000"`
	Types         []string `json:"types" validate:"omitempty,dive,oneof=prompts artifacts blueprints memories"`
	ProjectID     string   `json:"project_id" validate:"omitempty,uuid"`
	IncludeShared *bool    `json:"include_shared,omitempty"`
	Page          int      `json:"page"`
	PerPage       int      `json:"per_page"`
}

// ShouldIncludeShared reports whether search should also query teams shared
// with the searching team in the same organization. Defaults to true when
// IncludeShared is omitted (nil).
func (r *SearchRequest) ShouldIncludeShared() bool {
	if r == nil || r.IncludeShared == nil {
		return true
	}
	return *r.IncludeShared
}

// SearchResultRow is a single semantic-search match returned by the repository.
// It carries the raw chunk content, owning team identity, and cosine distance
// so the service can derive the excerpt, shared flag, and relevance score.
type SearchResultRow struct {
	EntityType   string    `db:"entity_type"`
	EntityID     string    `db:"entity_id"`
	ChunkID      string    `db:"chunk_id"`
	Title        string    `db:"title"`
	Slug         string    `db:"slug"`
	TeamID       string    `db:"team_id"`
	TeamName     string    `db:"team_name"`
	TeamSlug     string    `db:"team_slug"`
	ProjectID    string    `db:"project_id"`
	ProjectName  string    `db:"project_name"`
	ChunkContent string    `db:"chunk_content"`
	SourceBody   string    `db:"source_body"`
	CreatedAt    time.Time `db:"created_at"`
	UpdatedAt    time.Time `db:"updated_at"`
	Distance     float64   `db:"distance"`
}

// SearchResultItem is a single relevance-ranked result in the search response.
// Slug carries the resource's own slug ("" for memories, which route by id).
// TeamID, TeamName, TeamSlug and Shared identify the resource's owning team
// and whether it was reached via an intra-organization team share (#1709).
// ProjectID is the parent project's UUID, used to build the artifact and blueprint
// detail routes (which are keyed by project UUID, not slug); ProjectName is the
// human-readable project label shown alongside each result. Every entity type
// belongs to exactly one project, so both project fields are always populated.
type SearchResultItem struct {
	Type        string    `json:"type"`
	ID          string    `json:"id"`
	Title       string    `json:"title"`
	Slug        string    `json:"slug"`
	TeamID      string    `json:"team_id"`
	TeamName    string    `json:"team_name"`
	TeamSlug    string    `json:"team_slug"`
	Shared      bool      `json:"shared"`
	ProjectID   string    `json:"project_id"`
	ProjectName string    `json:"project_name"`
	Excerpt     string    `json:"excerpt"`
	Score       float64   `json:"score"`
	ChunkID     string    `json:"chunk_id"`
	UpdatedAt   time.Time `json:"updated_at"`
}

// SearchResultsResponse is the paginated semantic-search response envelope.
type SearchResultsResponse struct {
	Results    JSONArray[SearchResultItem] `json:"results"`
	TotalCount int                         `json:"total_count"`
	Page       int                         `json:"page"`
	PerPage    int                         `json:"per_page"`
	TotalPages int                         `json:"total_pages"`
}

// SearchSummaryRequest is the input of the search summary (#1073). It carries
// the same filters as SearchRequest but no paging: the summary always reads the
// global top-N, so it cannot change meaning as the user pages.
type SearchSummaryRequest struct {
	Query         string   `json:"query"`
	Types         []string `json:"types"`
	ProjectID     string   `json:"project_id"`
	IncludeShared *bool    `json:"include_shared,omitempty"`
}

// SearchSummarySource is one document the summary was grounded in. Index is the
// 1-based number the summary cites it by; Truncated reports that only the
// beginning of the document reached the model. TeamID, TeamName, TeamSlug and
// Shared identify the document's owning team (#1709).
type SearchSummarySource struct {
	Index       int       `json:"index"`
	Type        string    `json:"type"`
	ID          string    `json:"id"`
	Title       string    `json:"title"`
	Slug        string    `json:"slug"`
	TeamID      string    `json:"team_id"`
	TeamName    string    `json:"team_name"`
	TeamSlug    string    `json:"team_slug"`
	Shared      bool      `json:"shared"`
	ProjectID   string    `json:"project_id"`
	ProjectName string    `json:"project_name"`
	UpdatedAt   time.Time `json:"updated_at"`
	Truncated   bool      `json:"truncated"`
}

// SearchSummary is a generated, cited answer to a search query. Sources lists
// exactly the documents the model was given, in citation order. Usage is nil
// when the provider reported none.
type SearchSummary struct {
	Summary     string                         `json:"summary"`
	Sources     JSONArray[SearchSummarySource] `json:"sources"`
	Model       string                         `json:"model"`
	ProviderID  string                         `json:"provider_id"`
	GeneratedAt time.Time                      `json:"generated_at"`
	Usage       *TokenUsage                    `json:"usage,omitempty"`
}
