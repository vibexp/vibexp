package postgres

import (
	"context"
	"database/sql"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/lib/pq"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/vibexp/vibexp/internal/database"
	"github.com/vibexp/vibexp/internal/models"
	"github.com/vibexp/vibexp/internal/repositories"
)

func setupSearchTest(t *testing.T) (*SearchRepository, sqlmock.Sqlmock, *sql.DB) {
	mockDB, mock, err := sqlmock.New()
	require.NoError(t, err)

	db := &database.DB{DB: mockDB}
	repo := NewSearchRepository(db)

	return repo.(*SearchRepository), mock, mockDB
}

type buildBranchCase struct {
	name           string
	entityType     string
	mustContain    []string
	mustNotContain []string
}

func buildBranchCases() []buildBranchCase {
	// Every branch derives the team/project metadata uniformly and accepts the
	// optional searching-team-only project filter ($5), so these fragments are
	// common to all entity types.
	commonProjectFragments := []string{
		"src.team_id::text AS team_id",
		"tm.name AS team_name",
		"tm.slug AS team_slug",
		"CASE WHEN src.team_id = $2::uuid THEN 0 ELSE 1 END AS team_priority",
		"JOIN teams tm ON tm.id = src.team_id",
		"src.project_id::text AS project_id",
		"COALESCE(proj.name, '') AS project_name",
		"LEFT JOIN projects proj ON src.project_id = proj.id",
		"($5::uuid IS NULL OR src.team_id <> $2::uuid OR src.project_id = $5::uuid)",
		// created_at is projected on every branch so the service can re-rank by recency.
		"src.created_at AS created_at",
		"src.updated_at AS updated_at",
	}
	return []buildBranchCase{
		{
			name:       "prompt branch excludes draft status",
			entityType: "prompt",
			mustContain: append([]string{
				"e.entity_type = 'prompt'",
				"e.team_id = ANY($3::uuid[])",
				"e.model_id = $4",
				"src.status <> 'draft'",
				"JOIN prompts src ON e.entity_id = src.id AND src.team_id = e.team_id",
				"src.name AS title",
				"src.body AS source_body",
				"src.slug AS slug",
			}, commonProjectFragments...),
		},
		{
			name:       "artifact branch excludes draft and archived status",
			entityType: "artifact",
			mustContain: append([]string{
				"src.status NOT IN ('draft', 'archived')",
				"JOIN artifacts src ON e.entity_id = src.id AND src.team_id = e.team_id",
				"src.title AS title",
				"src.content AS source_body",
				"src.slug AS slug",
			}, commonProjectFragments...),
		},
		{
			name:       "blueprint branch excludes expired status",
			entityType: "blueprint",
			mustContain: append([]string{
				"src.status <> 'expired'",
				"JOIN blueprints src ON e.entity_id = src.id AND src.team_id = e.team_id",
				"src.slug AS slug",
			}, commonProjectFragments...),
		},
		{
			name:       "memory branch excludes draft and archived status",
			entityType: "memory",
			mustContain: append([]string{
				"src.status NOT IN ('draft', 'archived')",
				"JOIN memories src ON e.entity_id = src.id AND src.team_id = e.team_id",
				// Labelled by the shared title-else-excerpt rule, not the matched
				// LEFT(text, 100) expression the indexes mirror.
				memoryDisplayNameExpr("src") + " AS title",
				"src.text AS source_body",
				// Memory routes by id, so its own slug is an empty literal.
				"'' AS slug",
			}, commonProjectFragments...),
		},
	}
}

func TestBuildBranch_AppliesVisibilityAndScoping(t *testing.T) {
	for _, tt := range buildBranchCases() {
		t.Run(tt.name, func(t *testing.T) {
			sqlText := buildBranch(tt.entityType, entitySources[tt.entityType])
			for _, fragment := range tt.mustContain {
				assert.Contains(t, sqlText, fragment)
			}
			for _, fragment := range tt.mustNotContain {
				assert.NotContains(t, sqlText, fragment)
			}
		})
	}

	memoryBranch := buildBranch("memory", entitySources["memory"])
	assert.Contains(t, memoryBranch, "src.status NOT IN ('draft', 'archived')")
}

func TestBuildUnion_OrdersAndCountsBranches(t *testing.T) {
	union, err := buildUnion([]string{"memory", "prompt"})
	require.NoError(t, err)

	// Deterministic order: prompt before memory regardless of request order.
	promptIdx := indexOf(union, "e.entity_type = 'prompt'")
	memoryIdx := indexOf(union, "e.entity_type = 'memory'")
	assert.GreaterOrEqual(t, promptIdx, 0)
	assert.GreaterOrEqual(t, memoryIdx, 0)
	assert.Less(t, promptIdx, memoryIdx)
	assert.Equal(t, 1, countOccurrences(union, "UNION ALL"))

	_, err = buildUnion(nil)
	assert.Error(t, err)
}

func TestBuildCountUnion_OmitsDistanceAndRenumbersArgs(t *testing.T) {
	union, err := buildCountUnion([]string{"prompt", "memory"})
	require.NoError(t, err)

	// The count path must never run the cosine-distance operator per row, and it
	// binds searching team ($1), team_ids ($2), model_id ($3) and project_id ($4)
	// — not the query vector — so the highest positional arg is $4.
	assert.NotContains(t, union, "<=>")
	assert.NotContains(t, union, "$5")
	assert.Contains(t, union, "e.team_id = ANY($2::uuid[])")
	assert.Contains(t, union, "e.model_id = $3")
	assert.Contains(t, union, "($4::uuid IS NULL OR src.team_id <> $1::uuid OR src.project_id = $4::uuid)")
	// Each branch projects the entity key so the enclosing count query can COUNT(*)
	// over DISTINCT entities and match the deduplicated page.
	assert.Contains(t, union, "'prompt' AS entity_type")
	assert.Contains(t, union, "e.entity_id AS entity_id")
	// Scoping/visibility filters still apply.
	assert.Contains(t, union, "e.entity_type = 'prompt'")
	assert.Contains(t, union, "src.status <> 'draft'")

	_, err = buildCountUnion(nil)
	assert.Error(t, err)
}

//nolint:funlen // Test function with comprehensive scenarios
func TestSearchRepository_SearchSimilar(t *testing.T) {
	repo, mock, mockDB := setupSearchTest(t)
	defer func() {
		if closeErr := mockDB.Close(); closeErr != nil {
			t.Logf("Failed to close mock DB: %v", closeErr)
		}
	}()

	ctx := context.Background()
	now := time.Now()
	vec := make([]float32, 384)
	teamID := "550e8400-e29b-41d4-a716-446655440000"
	modelID := "all-MiniLM-L6-v2"
	resultCols := []string{
		"entity_type", "entity_id", "chunk_id", "title", "slug",
		"team_id", "team_name", "team_slug",
		"project_id", "project_name",
		"chunk_content", "source_body", "created_at", "updated_at", "distance",
	}

	t.Run("returns page and total with filters applied", func(t *testing.T) {
		// The count query counts DISTINCT entities (not chunks) so total_count matches
		// the deduplicated page.
		mock.ExpectQuery(`SELECT COUNT\(\*\) FROM \(SELECT DISTINCT entity_type, entity_id FROM \(`).
			WithArgs(teamID, pq.Array([]string{teamID}), modelID, nil).
			WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(2))

		resultRows := sqlmock.NewRows(resultCols).
			AddRow("prompt", "p-1", "c-1", "Title 1", "prompt-slug",
				teamID, "Product", "product", "proj-1",
				"Project One", "chunk 1", "body 1", now, now, 0.13).
			AddRow("artifact", "a-1", "c-2", "Title 2", "artifact-slug",
				teamID, "Product", "product", "proj-2",
				"Project Two", "chunk 2", "body 2", now, now, 0.42)

		// The page query keeps only the best chunk per entity (ROW_NUMBER rank 1) and
		// carries team metadata, slug, project_id, project_name and created_at.
		// team_priority then entity_id break ties deterministically.
		mock.ExpectQuery(`ROW_NUMBER\(\) OVER \(PARTITION BY entity_type, entity_id ORDER BY distance ASC, chunk_id ASC\).*WHERE dedup_rank = 1.*ORDER BY distance ASC, team_priority ASC, entity_id ASC LIMIT \$6 OFFSET \$7`).
			WithArgs(sqlmock.AnyArg(), teamID, pq.Array([]string{teamID}), modelID, nil, 10, 0).
			WillReturnRows(resultRows)

		rows, total, err := repo.SearchSimilar(ctx, repositories.SearchScope{
			TeamID: teamID, EntityTypes: []string{"prompt", "artifact"}, Page: repositories.Page{Limit: 10, Offset: 0},
		}, vec, modelID)

		require.NoError(t, err)
		assert.Equal(t, 2, total)
		require.Len(t, rows, 2)
		assert.Equal(t, "prompt", rows[0].EntityType)
		assert.Equal(t, "prompt-slug", rows[0].Slug)
		assert.Equal(t, teamID, rows[0].TeamID)
		assert.Equal(t, "Product", rows[0].TeamName)
		assert.Equal(t, "product", rows[0].TeamSlug)
		assert.Equal(t, "proj-1", rows[0].ProjectID)
		assert.Equal(t, "Project One", rows[0].ProjectName)
		assert.InDelta(t, 0.13, rows[0].Distance, 0.0001)
		assert.Equal(t, now, rows[0].CreatedAt)
		assert.Equal(t, "artifact-slug", rows[1].Slug)
		assert.Equal(t, "proj-2", rows[1].ProjectID)
		assert.Equal(t, "Project Two", rows[1].ProjectName)
		assert.NoError(t, mock.ExpectationsWereMet())
	})

	t.Run("threads project filter and shared teams into count and page queries", func(t *testing.T) {
		projectID := "11111111-2222-3333-4444-555555555555"
		sharedTeamID := "99999999-8888-7777-6666-555555555555"
		// Duplicates and empty entries in SharedTeamIDs are deduplicated cleanly.
		expectedTeams := pq.Array([]string{teamID, sharedTeamID})

		mock.ExpectQuery(`SELECT COUNT\(\*\) FROM \(`).
			WithArgs(teamID, expectedTeams, modelID, projectID).
			WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(1))

		resultRows := sqlmock.NewRows(resultCols).
			AddRow("artifact", "a-1", "c-1", "Title", "art-slug",
				sharedTeamID, "Platform", "platform", projectID, "Scoped Project", "chunk", "body", now, now, 0.2)

		mock.ExpectQuery(`WHERE dedup_rank = 1.*ORDER BY distance ASC, team_priority ASC, entity_id ASC LIMIT \$6 OFFSET \$7`).
			WithArgs(sqlmock.AnyArg(), teamID, expectedTeams, modelID, projectID, 10, 0).
			WillReturnRows(resultRows)

		rows, total, err := repo.SearchSimilar(ctx, repositories.SearchScope{
			TeamID: teamID, SharedTeamIDs: []string{teamID, sharedTeamID, sharedTeamID, ""},
			EntityTypes: []string{"artifact"}, ProjectID: projectID, Page: repositories.Page{Limit: 10, Offset: 0},
		}, vec, modelID)

		require.NoError(t, err)
		assert.Equal(t, 1, total)
		require.Len(t, rows, 1)
		assert.Equal(t, sharedTeamID, rows[0].TeamID)
		assert.Equal(t, "Platform", rows[0].TeamName)
		assert.Equal(t, projectID, rows[0].ProjectID)
		assert.NoError(t, mock.ExpectationsWereMet())
	})

	t.Run("short-circuits when count is zero", func(t *testing.T) {
		mock.ExpectQuery(`SELECT COUNT\(\*\) FROM \(`).
			WithArgs(teamID, pq.Array([]string{teamID}), modelID, nil).
			WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(0))

		rows, total, err := repo.SearchSimilar(ctx, repositories.SearchScope{
			TeamID: teamID, EntityTypes: []string{"prompt"}, Page: repositories.Page{Limit: 10, Offset: 0},
		}, vec, modelID)

		require.NoError(t, err)
		assert.Equal(t, 0, total)
		assert.Empty(t, rows)
		assert.NoError(t, mock.ExpectationsWereMet())
	})

	t.Run("propagates count query error", func(t *testing.T) {
		mock.ExpectQuery(`SELECT COUNT\(\*\) FROM \(`).
			WithArgs(teamID, pq.Array([]string{teamID}), modelID, nil).
			WillReturnError(sql.ErrConnDone)

		_, _, err := repo.SearchSimilar(ctx, repositories.SearchScope{
			TeamID: teamID, EntityTypes: []string{"prompt"}, Page: repositories.Page{Limit: 10, Offset: 0},
		}, vec, modelID)

		assert.Error(t, err)
		assert.NoError(t, mock.ExpectationsWereMet())
	})

	t.Run("propagates page query error", func(t *testing.T) {
		mock.ExpectQuery(`SELECT COUNT\(\*\) FROM \(`).
			WithArgs(teamID, pq.Array([]string{teamID}), modelID, nil).
			WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(1))
		mock.ExpectQuery(`WHERE dedup_rank = 1.*ORDER BY distance ASC, team_priority ASC, entity_id ASC LIMIT \$6 OFFSET \$7`).
			WithArgs(sqlmock.AnyArg(), teamID, pq.Array([]string{teamID}), modelID, nil, 10, 0).
			WillReturnError(sql.ErrConnDone)

		_, _, err := repo.SearchSimilar(ctx, repositories.SearchScope{
			TeamID: teamID, EntityTypes: []string{"prompt"}, Page: repositories.Page{Limit: 10, Offset: 0},
		}, vec, modelID)

		assert.Error(t, err)
		assert.NoError(t, mock.ExpectationsWereMet())
	})

	t.Run("returns content from any member of the queried team", func(t *testing.T) {
		const memberAItem, memberBItem = "p-member-a", "p-member-b"
		mock.ExpectQuery(`SELECT COUNT\(\*\) FROM \(`).
			WithArgs(teamID, pq.Array([]string{teamID}), modelID, nil).
			WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(2))

		resultRows := sqlmock.NewRows(resultCols).
			AddRow("prompt", memberAItem, "c-1", "By Member A", "slug-a",
				teamID, "Product", "product", "proj-1",
				"Project One", "chunk a", "body a", now, now, 0.11).
			AddRow("prompt", memberBItem, "c-2", "By Member B", "slug-b",
				teamID, "Product", "product", "proj-1",
				"Project One", "chunk b", "body b", now, now, 0.22)

		mock.ExpectQuery(`WHERE e.entity_type = 'prompt' AND e.team_id = ANY\(\$3::uuid\[\]\)`).
			WithArgs(sqlmock.AnyArg(), teamID, pq.Array([]string{teamID}), modelID, nil, 10, 0).
			WillReturnRows(resultRows)

		rows, total, err := repo.SearchSimilar(ctx, repositories.SearchScope{
			TeamID: teamID, EntityTypes: []string{"prompt"}, Page: repositories.Page{Limit: 10, Offset: 0},
		}, vec, modelID)

		require.NoError(t, err)
		assert.Equal(t, 2, total)
		require.Len(t, rows, 2)
		assert.Equal(t, memberAItem, rows[0].EntityID)
		assert.Equal(t, memberBItem, rows[1].EntityID)
		assert.NoError(t, mock.ExpectationsWereMet())
	})

	t.Run("returns nothing for a non-member team", func(t *testing.T) {
		const otherTeamID = "99999999-8888-7777-6666-555555555555"
		mock.ExpectQuery(`SELECT COUNT\(\*\) FROM \(`).
			WithArgs(otherTeamID, pq.Array([]string{otherTeamID}), modelID, nil).
			WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(0))

		rows, total, err := repo.SearchSimilar(ctx, repositories.SearchScope{
			TeamID: otherTeamID, EntityTypes: []string{"prompt"}, Page: repositories.Page{Limit: 10, Offset: 0},
		}, vec, modelID)

		require.NoError(t, err)
		assert.Equal(t, 0, total)
		assert.Empty(t, rows)
		assert.NoError(t, mock.ExpectationsWereMet())
	})
}

func TestBuildKeywordBranch_AppliesFTSVisibilityAndScoping(t *testing.T) {
	// Common fragments every keyword branch must carry: full-text match on the
	// combined title+body tsvector using the strict websearch_to_tsquery, ts_rank
	// scoring (mapped into distance), source table read directly (no embeddings
	// join), team scope on the source row, and the optional project filter. Args
	// are $1=query, $2=team_id, $3=project_id.
	commonFragments := []string{
		"websearch_to_tsquery('english', $1)",
		"@@ ",
		"ts_rank(",
		"1 - ts_rank(",
		"AS distance",
		"WHERE src.team_id = ANY($3::uuid[])",
		"($4::uuid IS NULL OR src.team_id <> $2::uuid OR src.project_id = $4::uuid)",
		"src.team_id::text AS team_id",
		"tm.name AS team_name",
		"tm.slug AS team_slug",
		"CASE WHEN src.team_id = $2::uuid THEN 0 ELSE 1 END AS team_priority",
		"JOIN teams tm ON tm.id = src.team_id",
		"src.project_id::text AS project_id",
		"COALESCE(proj.name, '') AS project_name",
		"LEFT JOIN projects proj ON src.project_id = proj.id",
		"src.id AS entity_id",
		"src.id AS chunk_id",
		"'' AS chunk_content",
		"src.created_at AS created_at",
		"src.updated_at AS updated_at",
	}

	cases := []struct {
		name           string
		entityType     string
		mustContain    []string
		mustNotContain []string
	}{
		{
			name:       "prompt branch excludes draft status and matches name+body",
			entityType: "prompt",
			mustContain: append([]string{
				"src.status <> 'draft'",
				"FROM prompts src",
				"src.name AS title",
				"src.body AS source_body",
				"src.slug AS slug",
				"to_tsvector('english', coalesce(src.name, '') || ' ' || coalesce(src.body, ''))",
			}, commonFragments...),
			// The keyword path reads source tables, never the embeddings table.
			mustNotContain: []string{"FROM embeddings", "<=>", "e.model_id"},
		},
		{
			name:       "artifact branch excludes draft and archived status and matches title+content",
			entityType: "artifact",
			mustContain: append([]string{
				"src.status NOT IN ('draft', 'archived')",
				"FROM artifacts src",
				"src.title AS title",
				"src.content AS source_body",
				"to_tsvector('english', coalesce(src.title, '') || ' ' || coalesce(src.content, ''))",
			}, commonFragments...),
			mustNotContain: []string{"FROM embeddings", "<=>"},
		},
		{
			name:       "blueprint branch excludes expired status",
			entityType: "blueprint",
			mustContain: append([]string{
				"src.status <> 'expired'",
				"FROM blueprints src",
			}, commonFragments...),
			mustNotContain: []string{"FROM embeddings", "<=>"},
		},
		{
			name:       "memory branch excludes draft and archived status",
			entityType: "memory",
			mustContain: append([]string{
				"src.status NOT IN ('draft', 'archived')",
				"FROM memories src",
				// Labelled by the shared title-else-excerpt rule, not the matched
				// LEFT(text, 100) expression the indexes mirror.
				memoryDisplayNameExpr("src") + " AS title",
				"src.text AS source_body",
				"'' AS slug",
			}, commonFragments...),
			mustNotContain: []string{"FROM embeddings"},
		},
	}

	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			sqlText := buildKeywordBranch(tt.entityType, entitySources[tt.entityType], keywordStrictTSQuery)
			for _, fragment := range tt.mustContain {
				assert.Contains(t, sqlText, fragment)
			}
			for _, fragment := range tt.mustNotContain {
				assert.NotContains(t, sqlText, fragment)
			}
			// The strict branch must not carry the AND->OR relaxation or the old
			// plainto_tsquery: those belong only to the relaxed fallback pass.
			assert.NotContains(t, sqlText, "plainto_tsquery")
			// Anchored on the rewrite itself: the memory branch's display title
			// legitimately uses regexp_replace(.
			assert.NotContains(t, sqlText, "replace(websearch_to_tsquery")
		})
	}
}

// TestBuildKeywordBranch_RelaxedRewritesToOrSemantics proves the relaxed pass
// reuses the identical tsvector, ts_rank and scoping but swaps in the OR-rewrite
// tsquery expression (both in the ranking term and the @@ match), so a multi-word
// query matches on ANY lexeme rather than ALL of them.
func TestBuildKeywordBranch_RelaxedRewritesToOrSemantics(t *testing.T) {
	sqlText := buildKeywordBranch("prompt", entitySources["prompt"], keywordRelaxedTSQuery)

	// The relaxed tsquery ORs the sanitised lexemes; it is used in BOTH the ts_rank
	// score and the @@ match so ranking and filtering stay consistent.
	assert.Contains(t, sqlText, "replace(websearch_to_tsquery('english', $1)::text, '&', '|')::tsquery")
	assert.Equal(t, 2, countOccurrences(sqlText,
		"replace(websearch_to_tsquery('english', $1)::text, '&', '|')::tsquery"))
	// Same tsvector expression as the strict branch keeps the FTS GIN index usable,
	// and the distance mapping is unchanged.
	assert.Contains(t, sqlText, "to_tsvector('english', coalesce(src.name, '') || ' ' || coalesce(src.body, ''))")
	assert.Contains(t, sqlText, "1 - ts_rank(")
	assert.NotContains(t, sqlText, "plainto_tsquery")
}

func TestBuildKeywordCountUnion_OmitsRankAndBindsFourArgs(t *testing.T) {
	union, err := buildKeywordCountUnion([]string{"prompt", "memory"}, keywordStrictTSQuery)
	require.NoError(t, err)

	// The count path must not compute ts_rank per row and binds query ($1),
	// searching team_id ($2), team_ids ($3) and project_id ($4) — no LIMIT/OFFSET args.
	assert.NotContains(t, union, "ts_rank")
	assert.NotContains(t, union, "$5")
	assert.Contains(t, union, "websearch_to_tsquery('english', $1)")
	assert.NotContains(t, union, "plainto_tsquery")
	assert.Contains(t, union, "WHERE src.team_id = ANY($3::uuid[])")
	assert.Contains(t, union, "($4::uuid IS NULL OR src.team_id <> $2::uuid OR src.project_id = $4::uuid)")
	// Visibility filters still apply, and prompt precedes memory deterministically.
	assert.Contains(t, union, "src.status <> 'draft'")
	assert.Less(t, indexOf(union, "FROM prompts src"), indexOf(union, "FROM memories src"))
	assert.Equal(t, 1, countOccurrences(union, "UNION ALL"))

	// The relaxed count union carries the OR-rewrite tsquery instead.
	relaxed, err := buildKeywordCountUnion([]string{"prompt"}, keywordRelaxedTSQuery)
	require.NoError(t, err)
	assert.Contains(t, relaxed, "replace(websearch_to_tsquery('english', $1)::text, '&', '|')::tsquery")

	_, err = buildKeywordCountUnion(nil, keywordStrictTSQuery)
	assert.Error(t, err)
}

func TestBuildKeywordTrgmBranch_MatchesTitleOnly(t *testing.T) {
	commonFragments := []string{
		"1 - word_similarity($1, coalesce(src.name, '')) AS distance",
		"coalesce(src.name, '') %> $1",
		"AS distance",
		"WHERE src.team_id = ANY($3::uuid[])",
		"($4::uuid IS NULL OR src.team_id <> $2::uuid OR src.project_id = $4::uuid)",
		"src.status <> 'draft'",
		"FROM prompts src",
		"JOIN teams tm ON tm.id = src.team_id",
		"src.name AS title",
		"'' AS chunk_content",
		"LEFT JOIN projects proj ON src.project_id = proj.id",
	}

	sqlText := buildKeywordTrgmBranch("prompt", entitySources["prompt"])
	for _, fragment := range commonFragments {
		assert.Contains(t, sqlText, fragment)
	}
	// Title-only: the body is not part of the trigram match, and none of the FTS
	// machinery (tsvector/ts_rank/tsquery) or the embeddings join appears.
	assert.NotContains(t, sqlText, "src.body %>")
	assert.NotContains(t, sqlText, "to_tsvector")
	assert.NotContains(t, sqlText, "ts_rank")
	assert.NotContains(t, sqlText, "websearch_to_tsquery")
	assert.NotContains(t, sqlText, "FROM embeddings")

	// Memories match on their LEFT(text, 100) title expression, never the full body.
	memoryText := buildKeywordTrgmBranch("memory", entitySources["memory"])
	assert.Contains(t, memoryText, "coalesce(LEFT(src.text, 100), '') %> $1")
	assert.Contains(t, memoryText, "1 - word_similarity($1, coalesce(LEFT(src.text, 100), ''))")
}

func TestBuildKeywordTrgmCountUnion_OmitsScoreAndBindsFourArgs(t *testing.T) {
	union, err := buildKeywordTrgmCountUnion([]string{"prompt", "memory"})
	require.NoError(t, err)

	assert.NotContains(t, union, "word_similarity")
	assert.NotContains(t, union, "$5")
	assert.Contains(t, union, "coalesce(src.name, '') %> $1")
	assert.Contains(t, union, "coalesce(LEFT(src.text, 100), '') %> $1")
	assert.Contains(t, union, "WHERE src.team_id = ANY($3::uuid[])")
	assert.Contains(t, union, "($4::uuid IS NULL OR src.team_id <> $2::uuid OR src.project_id = $4::uuid)")
	assert.Less(t, indexOf(union, "FROM prompts src"), indexOf(union, "FROM memories src"))
	assert.Equal(t, 1, countOccurrences(union, "UNION ALL"))

	_, err = buildKeywordTrgmCountUnion(nil)
	assert.Error(t, err)
}

//nolint:funlen // Test function with comprehensive scenarios
func TestSearchRepository_SearchKeyword(t *testing.T) {
	repo, mock, mockDB := setupSearchTest(t)
	defer func() {
		if closeErr := mockDB.Close(); closeErr != nil {
			t.Logf("Failed to close mock DB: %v", closeErr)
		}
	}()

	ctx := context.Background()
	now := time.Now()
	teamID := "550e8400-e29b-41d4-a716-446655440000"
	query := "hello world"

	resultCols := []string{
		"entity_type", "entity_id", "chunk_id", "title", "slug",
		"team_id", "team_name", "team_slug",
		"project_id", "project_name",
		"chunk_content", "source_body", "created_at", "updated_at", "distance",
	}

	t.Run("returns ts_rank-ordered page and total with filters applied", func(t *testing.T) {
		mock.ExpectQuery(`SELECT COUNT\(\*\) FROM \(`).
			WithArgs(query, teamID, pq.Array([]string{teamID}), nil).
			WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(2))

		resultRows := sqlmock.NewRows(resultCols).
			AddRow("prompt", "p-1", "p-1", "Title 1", "prompt-slug",
				teamID, "Product", "product", "proj-1",
				"Project One", "", "body 1", now, now, 0.13).
			AddRow("artifact", "a-1", "a-1", "Title 2", "artifact-slug",
				teamID, "Product", "product", "proj-2",
				"Project Two", "", "body 2", now, now, 0.42)

		mock.ExpectQuery(`source_body, created_at, updated_at, distance .*ORDER BY distance ASC, team_priority ASC, entity_id ASC LIMIT \$5 OFFSET \$6`).
			WithArgs(query, teamID, pq.Array([]string{teamID}), nil, 10, 0).
			WillReturnRows(resultRows)

		rows, total, err := repo.SearchKeyword(ctx, repositories.SearchScope{
			TeamID: teamID, EntityTypes: []string{"prompt", "artifact"}, Page: repositories.Page{Limit: 10, Offset: 0},
		}, query)

		require.NoError(t, err)
		assert.Equal(t, 2, total)
		require.Len(t, rows, 2)
		assert.Equal(t, "prompt", rows[0].EntityType)
		assert.Equal(t, "prompt-slug", rows[0].Slug)
		assert.Equal(t, teamID, rows[0].TeamID)
		assert.InDelta(t, 0.13, rows[0].Distance, 0.0001)
		assert.NoError(t, mock.ExpectationsWereMet())
	})

	t.Run("threads project filter into count and page queries", func(t *testing.T) {
		projectID := "11111111-2222-3333-4444-555555555555"
		mock.ExpectQuery(`SELECT COUNT\(\*\) FROM \(`).
			WithArgs(query, teamID, pq.Array([]string{teamID}), projectID).
			WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(1))

		resultRows := sqlmock.NewRows(resultCols).
			AddRow("artifact", "a-1", "a-1", "Title", "art-slug",
				teamID, "Product", "product", projectID, "Scoped Project", "", "body", now, now, 0.2)

		mock.ExpectQuery(`ORDER BY distance ASC, team_priority ASC, entity_id ASC LIMIT \$5 OFFSET \$6`).
			WithArgs(query, teamID, pq.Array([]string{teamID}), projectID, 10, 0).
			WillReturnRows(resultRows)

		rows, total, err := repo.SearchKeyword(ctx, repositories.SearchScope{
			TeamID: teamID, EntityTypes: []string{"artifact"}, ProjectID: projectID, Page: repositories.Page{Limit: 10, Offset: 0},
		}, query)

		require.NoError(t, err)
		assert.Equal(t, 1, total)
		require.Len(t, rows, 1)
		assert.Equal(t, projectID, rows[0].ProjectID)
		assert.NoError(t, mock.ExpectationsWereMet())
	})

	t.Run("returns empty when all three passes count zero", func(t *testing.T) {
		mock.ExpectQuery(`SELECT COUNT\(\*\) FROM \(`).
			WithArgs(query, teamID, pq.Array([]string{teamID}), nil).
			WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(0))
		mock.ExpectQuery(`replace\(websearch_to_tsquery\('english', \$1\)::text, '&', '\|'\)::tsquery`).
			WithArgs(query, teamID, pq.Array([]string{teamID}), nil).
			WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(0))

		mock.ExpectBegin()
		mock.ExpectExec(`set_config\('pg_trgm.word_similarity_threshold', \$1, true\)`).
			WithArgs("0.3").
			WillReturnResult(sqlmock.NewResult(0, 0))
		mock.ExpectQuery(`%> \$1`).
			WithArgs(query, teamID, pq.Array([]string{teamID}), nil).
			WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(0))
		mock.ExpectRollback()

		rows, total, err := repo.SearchKeyword(ctx, repositories.SearchScope{
			TeamID: teamID, EntityTypes: []string{"prompt"}, Page: repositories.Page{Limit: 10, Offset: 0},
		}, query)

		require.NoError(t, err)
		assert.Equal(t, 0, total)
		assert.Empty(t, rows)
		assert.NoError(t, mock.ExpectationsWereMet())
	})

	t.Run("falls back to the pg_trgm title pass when both full-text passes find nothing", func(t *testing.T) {
		mock.ExpectQuery(`SELECT COUNT\(\*\) FROM \(`).
			WithArgs(query, teamID, pq.Array([]string{teamID}), nil).
			WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(0))
		mock.ExpectQuery(`replace\(websearch_to_tsquery\('english', \$1\)::text, '&', '\|'\)::tsquery`).
			WithArgs(query, teamID, pq.Array([]string{teamID}), nil).
			WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(0))

		mock.ExpectBegin()
		mock.ExpectExec(`set_config\('pg_trgm.word_similarity_threshold', \$1, true\)`).
			WithArgs("0.3").
			WillReturnResult(sqlmock.NewResult(0, 0))
		mock.ExpectQuery(`%> \$1`).
			WithArgs(query, teamID, pq.Array([]string{teamID}), nil).
			WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(1))

		resultRows := sqlmock.NewRows(resultCols).
			AddRow("prompt", "p-trgm", "p-trgm", "widget guide", "prompt-slug",
				teamID, "Product", "product", "proj-1",
				"Project One", "", "body", now, now, 0.55)
		mock.ExpectQuery(`word_similarity\(\$1,.*%> \$1.*ORDER BY distance ASC, team_priority ASC, entity_id ASC LIMIT \$5 OFFSET \$6`).
			WithArgs(query, teamID, pq.Array([]string{teamID}), nil, 10, 0).
			WillReturnRows(resultRows)
		mock.ExpectRollback()

		rows, total, err := repo.SearchKeyword(ctx, repositories.SearchScope{
			TeamID: teamID, EntityTypes: []string{"prompt"}, Page: repositories.Page{Limit: 10, Offset: 0},
		}, query)

		require.NoError(t, err)
		assert.Equal(t, 1, total)
		require.Len(t, rows, 1)
		assert.Equal(t, "p-trgm", rows[0].EntityID)
		assert.NoError(t, mock.ExpectationsWereMet())
	})

	t.Run("falls back to the relaxed OR pass when the strict pass finds nothing", func(t *testing.T) {
		mock.ExpectQuery(`SELECT COUNT\(\*\) FROM \(`).
			WithArgs(query, teamID, pq.Array([]string{teamID}), nil).
			WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(0))
		mock.ExpectQuery(`replace\(websearch_to_tsquery\('english', \$1\)::text, '&', '\|'\)::tsquery`).
			WithArgs(query, teamID, pq.Array([]string{teamID}), nil).
			WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(1))

		resultRows := sqlmock.NewRows(resultCols).
			AddRow("prompt", "p-9", "p-9", "Relaxed hit", "prompt-slug",
				teamID, "Product", "product", "proj-1",
				"Project One", "", "body", now, now, 0.6)
		mock.ExpectQuery(`replace\(websearch_to_tsquery.*ORDER BY distance ASC, team_priority ASC, entity_id ASC LIMIT \$5 OFFSET \$6`).
			WithArgs(query, teamID, pq.Array([]string{teamID}), nil, 10, 0).
			WillReturnRows(resultRows)

		rows, total, err := repo.SearchKeyword(ctx, repositories.SearchScope{
			TeamID: teamID, EntityTypes: []string{"prompt"}, Page: repositories.Page{Limit: 10, Offset: 0},
		}, query)

		require.NoError(t, err)
		assert.Equal(t, 1, total)
		require.Len(t, rows, 1)
		assert.Equal(t, "p-9", rows[0].EntityID)
		assert.NoError(t, mock.ExpectationsWereMet())
	})

	t.Run("propagates page query error", func(t *testing.T) {
		mock.ExpectQuery(`SELECT COUNT\(\*\) FROM \(`).
			WithArgs(query, teamID, pq.Array([]string{teamID}), nil).
			WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(1))
		mock.ExpectQuery(`ORDER BY distance ASC, team_priority ASC, entity_id ASC LIMIT \$5 OFFSET \$6`).
			WithArgs(query, teamID, pq.Array([]string{teamID}), nil, 10, 0).
			WillReturnError(sql.ErrConnDone)

		_, _, err := repo.SearchKeyword(ctx, repositories.SearchScope{
			TeamID: teamID, EntityTypes: []string{"prompt"}, Page: repositories.Page{Limit: 10, Offset: 0},
		}, query)

		assert.Error(t, err)
		assert.NoError(t, mock.ExpectationsWereMet())
	})
}

func indexOf(haystack, needle string) int {
	loc := regexp.MustCompile(regexp.QuoteMeta(needle)).FindStringIndex(haystack)
	if loc == nil {
		return -1
	}
	return loc[0]
}

func countOccurrences(haystack, needle string) int {
	return len(regexp.MustCompile(regexp.QuoteMeta(needle)).FindAllStringIndex(haystack, -1))
}

// TestEntitySourceStatusFilters_AreLiveDenylists pins the status predicate of
// every search source to the non-live set of its resource type (#1267): a
// denylist, so a team's custom statuses are searchable, and derived from the
// models package, so SQL and models.IsLiveStatus cannot disagree.
func TestEntitySourceStatusFilters_AreLiveDenylists(t *testing.T) {
	want := map[string]string{
		"prompt":    "src.status <> 'draft'",
		"artifact":  "src.status NOT IN ('draft', 'archived')",
		"blueprint": "src.status <> 'expired'",
		"memory":    "src.status NOT IN ('draft', 'archived')",
	}
	require.Len(t, entitySources, len(want))

	for entityType, filter := range want {
		src := entitySources[entityType]
		assert.Equal(t, filter, src.statusFilter, entityType)

		// Every denied value is a non-live status of that type, and every
		// non-live status of that type is denied.
		for _, status := range models.NonLiveStatusesFor(entityType) {
			assert.Contains(t, src.statusFilter, "'"+status+"'", entityType)
		}
		assert.Equal(t,
			len(models.NonLiveStatusesFor(entityType)), strings.Count(src.statusFilter, "'")/2, entityType)

		// All six branch builders read the same predicate.
		for name, sqlText := range map[string]string{
			"semantic":       buildBranch(entityType, src),
			"semantic count": buildCountBranch(entityType, src),
			"fts":            buildKeywordBranch(entityType, src, keywordStrictTSQuery),
			"fts count":      buildKeywordCountBranch(src, keywordStrictTSQuery),
			"trgm":           buildKeywordTrgmBranch(entityType, src),
			"trgm count":     buildKeywordTrgmCountBranch(src),
		} {
			assert.Contains(t, sqlText, " AND "+filter, "%s %s", entityType, name)
			assert.NotContains(t, sqlText, "src.status = ", "%s %s", entityType, name)
		}
	}
}

func TestSrcLiveStatusFilter_NoStatusCatalogMeansNoFilter(t *testing.T) {
	assert.Empty(t, srcLiveStatusFilter("feed_item"))
}
