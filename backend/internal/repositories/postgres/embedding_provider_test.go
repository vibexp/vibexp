package postgres

import (
	"context"
	"database/sql"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/vibexp/vibexp/internal/database"
	"github.com/vibexp/vibexp/internal/repositories"
)

func setupEmbeddingProviderTest(t *testing.T) (*EmbeddingProviderRepository, sqlmock.Sqlmock, *sql.DB) {
	mockDB, mock, err := sqlmock.New()
	require.NoError(t, err)

	db := &database.DB{DB: mockDB}
	repo := NewEmbeddingProviderRepository(db).(*EmbeddingProviderRepository)

	return repo, mock, mockDB
}

// embeddingProviderListColumns mirrors the columns selected by List
// (no version column).
var embeddingProviderListColumns = []string{
	"id", "user_id", "team_id", "name", "provider_type", "model", "chunk_size",
	"chunk_overlap", "concurrency", "batch_size", "request_timeout_seconds", "query_prefix",
	"document_prefix", "is_default", "base_url", "api_key_encrypted", "configuration",
	"created_at", "updated_at",
}

//nolint:funlen // table-driven test with multiple test cases
func TestEmbeddingProviderRepository_List(t *testing.T) {
	repo, mock, mockDB := setupEmbeddingProviderTest(t)
	defer func() {
		if closeErr := mockDB.Close(); closeErr != nil {
			t.Logf("Failed to close mock DB: %v", closeErr)
		}
	}()

	ctx := contextWithLogger()
	now := time.Now()
	openAI := "openai"
	empty := ""

	tests := []struct {
		name        string
		userID      string
		filters     repositories.EmbeddingProviderFilters
		setupMock   func()
		expectErr   bool
		expectCount int
		expectTotal int
	}{
		{
			name:   "unfiltered list binds only user_id and orders by default",
			userID: "user-123",
			filters: repositories.EmbeddingProviderFilters{
				Page:  1,
				Limit: 10,
			},
			setupMock: func() {
				countRows := sqlmock.NewRows([]string{"count"}).AddRow(2)
				mock.ExpectQuery(`SELECT COUNT\(\*\) FROM embedding_providers WHERE \(team_id = \$1\)`).
					WithArgs("user-123").
					WillReturnRows(countRows)

				rows := sqlmock.NewRows(embeddingProviderListColumns).
					AddRow("p1", "user-123", nil, "Default", "openai", "m", 1000, 200, 1, 32, 30, nil, nil, true, nil, "enc", "{}", now, now).
					AddRow("p2", "user-123", nil, "Other", "ollama", "m", 1000, 200, 1, 32, 30, nil, nil, false, nil, "enc", "{}", now, now)

				// LIMIT/OFFSET are inlined literals by squirrel, so they are NOT bound args.
				// The baseline scenario pins the exact 19-column projection (no version)
				// so projection drift fails loudly as this template is copied to other repos.
				mock.ExpectQuery(
					`SELECT id, user_id, team_id, name, provider_type, model, chunk_size, ` +
						`chunk_overlap, concurrency, batch_size, request_timeout_seconds, query_prefix, document_prefix, is_default, ` +
						`base_url, api_key_encrypted, configuration, created_at, updated_at ` +
						`FROM embedding_providers WHERE \(team_id = \$1\) ` +
						`ORDER BY is_default DESC, created_at DESC LIMIT 10 OFFSET 0`,
				).
					WithArgs("user-123").
					WillReturnRows(rows)
			},
			expectErr:   false,
			expectCount: 2,
			expectTotal: 2,
		},
		{
			name:   "provider_type filter binds user_id and provider_type",
			userID: "user-123",
			filters: repositories.EmbeddingProviderFilters{
				ProviderType: &openAI,
				Page:         1,
				Limit:        10,
			},
			setupMock: func() {
				countRows := sqlmock.NewRows([]string{"count"}).AddRow(1)
				mock.ExpectQuery(
					`SELECT COUNT\(\*\) FROM embedding_providers WHERE \(team_id = \$1 AND provider_type = \$2\)`,
				).
					WithArgs("user-123", "openai").
					WillReturnRows(countRows)

				rows := sqlmock.NewRows(embeddingProviderListColumns).
					AddRow("p1", "user-123", nil, "Default", "openai", "m", 1000, 200, 1, 32, 30, nil, nil, true, nil, "enc", "{}", now, now)

				mock.ExpectQuery(
					`SELECT .+ FROM embedding_providers `+
						`WHERE \(team_id = \$1 AND provider_type = \$2\) `+
						`ORDER BY is_default DESC, created_at DESC LIMIT 10 OFFSET 0`,
				).
					WithArgs("user-123", "openai").
					WillReturnRows(rows)
			},
			expectErr:   false,
			expectCount: 1,
			expectTotal: 1,
		},
		{
			name:   "empty provider_type is treated as no filter",
			userID: "user-123",
			filters: repositories.EmbeddingProviderFilters{
				ProviderType: &empty,
				Page:         1,
				Limit:        10,
			},
			setupMock: func() {
				countRows := sqlmock.NewRows([]string{"count"}).AddRow(0)
				mock.ExpectQuery(`SELECT COUNT\(\*\) FROM embedding_providers WHERE \(team_id = \$1\)`).
					WithArgs("user-123").
					WillReturnRows(countRows)

				rows := sqlmock.NewRows(embeddingProviderListColumns)
				mock.ExpectQuery(`SELECT .+ FROM embedding_providers WHERE \(team_id = \$1\)`).
					WithArgs("user-123").
					WillReturnRows(rows)
			},
			expectErr:   false,
			expectCount: 0,
			expectTotal: 0,
		},
		{
			name:   "pagination computes offset from page and limit",
			userID: "user-123",
			filters: repositories.EmbeddingProviderFilters{
				Page:  3,
				Limit: 5,
			},
			setupMock: func() {
				countRows := sqlmock.NewRows([]string{"count"}).AddRow(20)
				mock.ExpectQuery(`SELECT COUNT\(\*\) FROM embedding_providers WHERE \(team_id = \$1\)`).
					WithArgs("user-123").
					WillReturnRows(countRows)

				rows := sqlmock.NewRows(embeddingProviderListColumns).
					AddRow("p11", "user-123", nil, "Eleven", "openai", "m", 1000, 200, 1, 32, 30, nil, nil, false, nil, "enc", "{}", now, now)

				// offset = (3-1)*5 = 10
				mock.ExpectQuery(
					`SELECT .+ FROM embedding_providers WHERE \(team_id = \$1\) ` +
						`ORDER BY is_default DESC, created_at DESC LIMIT 5 OFFSET 10`,
				).
					WithArgs("user-123").
					WillReturnRows(rows)
			},
			expectErr:   false,
			expectCount: 1,
			expectTotal: 20,
		},
		{
			name:   "non-positive page and limit clamp to LIMIT 0 OFFSET 0",
			userID: "user-123",
			filters: repositories.EmbeddingProviderFilters{
				Page:  0,
				Limit: -5,
			},
			setupMock: func() {
				countRows := sqlmock.NewRows([]string{"count"}).AddRow(3)
				mock.ExpectQuery(`SELECT COUNT\(\*\) FROM embedding_providers WHERE \(team_id = \$1\)`).
					WithArgs("user-123").
					WillReturnRows(countRows)

				rows := sqlmock.NewRows(embeddingProviderListColumns)
				// Negative inputs must clamp to zero, never wrap to huge uint64 values.
				mock.ExpectQuery(
					`SELECT .+ FROM embedding_providers WHERE \(team_id = \$1\) ` +
						`ORDER BY is_default DESC, created_at DESC LIMIT 0 OFFSET 0`,
				).
					WithArgs("user-123").
					WillReturnRows(rows)
			},
			expectErr:   false,
			expectCount: 0,
			expectTotal: 3,
		},
		{
			name:   "empty result returns non-nil empty slice",
			userID: "user-empty",
			filters: repositories.EmbeddingProviderFilters{
				Page:  1,
				Limit: 10,
			},
			setupMock: func() {
				countRows := sqlmock.NewRows([]string{"count"}).AddRow(0)
				mock.ExpectQuery(`SELECT COUNT\(\*\) FROM embedding_providers WHERE \(team_id = \$1\)`).
					WithArgs("user-empty").
					WillReturnRows(countRows)

				rows := sqlmock.NewRows(embeddingProviderListColumns)
				mock.ExpectQuery(`SELECT .+ FROM embedding_providers WHERE \(team_id = \$1\)`).
					WithArgs("user-empty").
					WillReturnRows(rows)
			},
			expectErr:   false,
			expectCount: 0,
			expectTotal: 0,
		},
		{
			name:   "count query error propagates wrapped",
			userID: "user-err",
			filters: repositories.EmbeddingProviderFilters{
				Page:  1,
				Limit: 10,
			},
			setupMock: func() {
				mock.ExpectQuery(`SELECT COUNT\(\*\) FROM embedding_providers`).
					WithArgs("user-err").
					WillReturnError(sql.ErrConnDone)
			},
			expectErr:   true,
			expectCount: 0,
			expectTotal: 0,
		},
		{
			name:   "list query error propagates wrapped",
			userID: "user-123",
			filters: repositories.EmbeddingProviderFilters{
				Page:  1,
				Limit: 10,
			},
			setupMock: func() {
				countRows := sqlmock.NewRows([]string{"count"}).AddRow(1)
				mock.ExpectQuery(`SELECT COUNT\(\*\) FROM embedding_providers`).
					WithArgs("user-123").
					WillReturnRows(countRows)

				mock.ExpectQuery(`SELECT .+ FROM embedding_providers`).
					WithArgs("user-123").
					WillReturnError(sql.ErrConnDone)
			},
			expectErr:   true,
			expectCount: 0,
			expectTotal: 0,
		},
		{
			name:   "scan error propagates wrapped",
			userID: "user-123",
			filters: repositories.EmbeddingProviderFilters{
				Page:  1,
				Limit: 10,
			},
			setupMock: func() {
				countRows := sqlmock.NewRows([]string{"count"}).AddRow(1)
				mock.ExpectQuery(`SELECT COUNT\(\*\) FROM embedding_providers`).
					WithArgs("user-123").
					WillReturnRows(countRows)

				// One fewer column than the scan expects forces a scan error.
				badRows := sqlmock.NewRows([]string{"id"}).AddRow("p1")
				mock.ExpectQuery(`SELECT .+ FROM embedding_providers`).
					WithArgs("user-123").
					WillReturnRows(badRows)
			},
			expectErr:   true,
			expectCount: 0,
			expectTotal: 0,
		},
		{
			name:   "row iteration error propagates wrapped",
			userID: "user-123",
			filters: repositories.EmbeddingProviderFilters{
				Page:  1,
				Limit: 10,
			},
			setupMock: func() {
				countRows := sqlmock.NewRows([]string{"count"}).AddRow(1)
				mock.ExpectQuery(`SELECT COUNT\(\*\) FROM embedding_providers`).
					WithArgs("user-123").
					WillReturnRows(countRows)

				rows := sqlmock.NewRows(embeddingProviderListColumns).
					AddRow("p1", "user-123", nil, "Default", "openai", "m", 1000, 200, 1, 32, 30, nil, nil, true, nil, "enc", "{}", now, now).
					RowError(0, sql.ErrConnDone)
				mock.ExpectQuery(`SELECT .+ FROM embedding_providers`).
					WithArgs("user-123").
					WillReturnRows(rows)
			},
			expectErr:   true,
			expectCount: 0,
			expectTotal: 0,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tt.setupMock()

			providers, total, err := repo.List(ctx, tt.userID, tt.filters)

			if tt.expectErr {
				assert.Error(t, err)
				assert.Nil(t, providers)
				assert.Zero(t, total)
			} else {
				assert.NoError(t, err)
				assert.NotNil(t, providers, "List must return a non-nil empty slice, never nil")
				assert.Len(t, providers, tt.expectCount)
				assert.Equal(t, tt.expectTotal, total)
			}

			assert.NoError(t, mock.ExpectationsWereMet())
		})
	}
}

// testCipherText is an opaque ciphertext blob: the repository must round-trip
// it verbatim — encryption/decryption is the service layer's job.
const testCipherText = "vault:v1:c2VjcmV0LWNpcGhlcg=="

// embProviderTestTime is the fixed timestamp used by the CRUD tests below.
var embProviderTestTime = time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)

// embProviderFullColumnsTest mirrors embeddingProviderColumns, the projection of
// every single-row read.
var embProviderFullColumnsTest = []string{
	"id", "user_id", "team_id", "organization_id", "name", "provider_type", "model", "chunk_size",
	"chunk_overlap", "concurrency", "batch_size", "request_timeout_seconds", "query_prefix",
	"document_prefix", "is_default", "base_url", "api_key_encrypted", "configuration",
	"created_at", "updated_at", "version",
}

// embProviderFullRow returns one full provider row of a team.
func embProviderFullRow() *sqlmock.Rows {
	return sqlmock.NewRows(embProviderFullColumnsTest).
		AddRow("prov-1", "user-1", "team-1", nil, "Primary", "openai", "text-embedding-3-small",
			1000, 200, 2, 8, 120, nil, nil, true, nil, testCipherText, "{}",
			embProviderTestTime, embProviderTestTime, int64(3))
}

// providerOpScenario drives one embedding provider repository call.
type providerOpScenario struct {
	name    string
	setup   func(mock sqlmock.Sqlmock)
	wantIs  error
	wantSub string
}

func runProviderGetByIDScenario(t *testing.T, sc providerOpScenario) {
	repo, mock, mockDB := setupEmbeddingProviderTest(t)
	registerMockDBClose(t, mockDB)
	sc.setup(mock)

	provider, err := repo.GetByID(context.Background(), "team-1", "prov-1")

	assertWantRepoErr(t, err, sc.wantIs, sc.wantSub)
	if err == nil {
		assert.Equal(t, "prov-1", provider.ID)
		assert.Equal(t, int64(3), provider.Version)
		assert.True(t, provider.IsDefault)
		require.NotNil(t, provider.APIKeyEncrypted)
		assert.Equal(t, testCipherText, *provider.APIKeyEncrypted)
	}
	assert.NoError(t, mock.ExpectationsWereMet())
}

func TestEmbeddingProviderRepository_GetByID(t *testing.T) {
	const getRE = `SELECT .+, version FROM embedding_providers WHERE id = \$1 AND team_id = \$2`

	scenarios := []providerOpScenario{
		{
			name: "found returns the provider including version",
			setup: func(mock sqlmock.Sqlmock) {
				mock.ExpectQuery(getRE).WithArgs("prov-1", "team-1").WillReturnRows(embProviderFullRow())
			},
		},
		{
			name: "no rows maps to the not-found sentinel",
			setup: func(mock sqlmock.Sqlmock) {
				mock.ExpectQuery(getRE).WithArgs("prov-1", "team-1").WillReturnError(sql.ErrNoRows)
			},
			wantIs: repositories.ErrEmbeddingProviderNotFound,
		},
		{
			name: "driver error is wrapped, not the sentinel",
			setup: func(mock sqlmock.Sqlmock) {
				mock.ExpectQuery(getRE).WithArgs("prov-1", "team-1").WillReturnError(sql.ErrConnDone)
			},
			wantSub: "failed to get embedding provider by ID",
		},
	}

	for _, sc := range scenarios {
		t.Run(sc.name, func(t *testing.T) { runProviderGetByIDScenario(t, sc) })
	}
}

func runProviderGetActiveScenario(t *testing.T, sc providerOpScenario) {
	repo, mock, mockDB := setupEmbeddingProviderTest(t)
	registerMockDBClose(t, mockDB)
	sc.setup(mock)

	provider, err := repo.GetActiveProvider(context.Background(), "team-1")

	assertWantRepoErr(t, err, sc.wantIs, sc.wantSub)
	if err == nil {
		assert.Equal(t, "prov-1", provider.ID)
		assert.Equal(t, int64(3), provider.Version)
	}
	assert.NoError(t, mock.ExpectationsWereMet())
}

func TestEmbeddingProviderRepository_GetActiveProvider(t *testing.T) {
	// The ordering IS the resolution contract: the team's own providers before the
	// organization's, then default-flagged, then most recently updated.
	const getActiveRE = `SELECT .+ FROM embedding_providers\s+WHERE team_id = \$1\s+` +
		`OR \(id, organization_id\) = \(\s+SELECT t.organization_embedding_provider_id, t.organization_id ` +
		`FROM teams t WHERE t.id = \$1\s+\)\s+` +
		`ORDER BY \(team_id IS NOT NULL\) DESC, is_default DESC, updated_at DESC\s+LIMIT 1`

	scenarios := []providerOpScenario{
		{
			name: "resolves the first row",
			setup: func(mock sqlmock.Sqlmock) {
				mock.ExpectQuery(getActiveRE).WithArgs("team-1").WillReturnRows(embProviderFullRow())
			},
		},
		{
			name: "no rows maps to the no-active-provider sentinel",
			setup: func(mock sqlmock.Sqlmock) {
				mock.ExpectQuery(getActiveRE).WithArgs("team-1").WillReturnError(sql.ErrNoRows)
			},
			wantIs: repositories.ErrNoActiveEmbeddingProvider,
		},
		{
			name: "driver error is wrapped, not the sentinel",
			setup: func(mock sqlmock.Sqlmock) {
				mock.ExpectQuery(getActiveRE).WithArgs("team-1").WillReturnError(sql.ErrConnDone)
			},
			wantSub: "failed to get active embedding provider",
		},
	}

	for _, sc := range scenarios {
		t.Run(sc.name, func(t *testing.T) { runProviderGetActiveScenario(t, sc) })
	}
}

// A type missing from the statement would switch a team that still has content,
// and hide that content from its search.
func TestSwitchTeamsWithoutContentSQL_CoversEveryEmbeddedType(t *testing.T) {
	for _, entityType := range coverageEntityTypes {
		q := backfillQueries[entityType]
		assert.Contains(t, switchTeamsWithoutContentSQL,
			"EXISTS (SELECT 1 FROM "+q.from+" WHERE "+q.teamCol+" = teams.id)", entityType)
	}
}
