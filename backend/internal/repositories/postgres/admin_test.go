package postgres

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/vibexp/vibexp/internal/database"
	"github.com/vibexp/vibexp/internal/models"
	"github.com/vibexp/vibexp/internal/repositories"
)

func newAdminRepoMock(t *testing.T) (*AdminRepository, sqlmock.Sqlmock, *sql.DB) {
	mockDB, mock, err := sqlmock.New()
	require.NoError(t, err)
	repo := &AdminRepository{db: &database.DB{DB: mockDB}}
	return repo, mock, mockDB
}

func TestAdminRepository_GetInstanceCounts(t *testing.T) {
	mockDB, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer func() {
		if closeErr := mockDB.Close(); closeErr != nil {
			t.Logf("failed to close mock DB: %v", closeErr)
		}
	}()

	repo := NewAdminRepository(&database.DB{DB: mockDB})

	rows := sqlmock.NewRows([]string{"users", "teams", "prompts", "artifacts", "memories"}).
		AddRow(42, 12, 340, 128, 512)
	mock.ExpectQuery(`SELECT`).WillReturnRows(rows)

	counts, err := repo.GetInstanceCounts(context.Background())
	require.NoError(t, err)
	assert.Equal(t, int64(42), counts.Users)
	assert.Equal(t, int64(12), counts.Teams)
	assert.Equal(t, int64(340), counts.Prompts)
	assert.Equal(t, int64(128), counts.Artifacts)
	assert.Equal(t, int64(512), counts.Memories)
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestAdminRepository_GetInstanceCounts_QueryError(t *testing.T) {
	mockDB, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer func() {
		if closeErr := mockDB.Close(); closeErr != nil {
			t.Logf("failed to close mock DB: %v", closeErr)
		}
	}()

	repo := NewAdminRepository(&database.DB{DB: mockDB})
	mock.ExpectQuery(`SELECT`).WillReturnError(errors.New("boom"))

	_, err = repo.GetInstanceCounts(context.Background())
	require.Error(t, err)
	require.NoError(t, mock.ExpectationsWereMet())
}

// TestAdminRepository_CountTeamsWithSettingsOverride: each count reads its own
// team settings table, unscoped, and wraps a query failure.
func TestAdminRepository_CountTeamsWithSettingsOverride(t *testing.T) {
	cases := []struct {
		name  string
		table string
		count func(r *AdminRepository) (int, error)
	}{
		{"search", "team_search_settings", func(r *AdminRepository) (int, error) {
			return r.CountTeamsWithSearchSettingsOverride(context.Background())
		}},
		{"ai summary", "team_ai_summary_settings", func(r *AdminRepository) (int, error) {
			return r.CountTeamsWithAISummarySettingsOverride(context.Background())
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			repo, mock, mockDB := newAdminRepoMock(t)
			t.Cleanup(func() { mock.ExpectClose(); assert.NoError(t, mockDB.Close()) })
			mock.ExpectQuery(`SELECT COUNT\(\*\) FROM ` + tc.table + `$`).
				WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(4))
			mock.ExpectQuery(`SELECT COUNT\(\*\) FROM ` + tc.table + `$`).
				WillReturnError(errors.New("boom"))

			n, err := tc.count(repo)
			require.NoError(t, err)
			assert.Equal(t, 4, n)

			_, err = tc.count(repo)
			require.ErrorContains(t, err, "boom")
			require.NoError(t, mock.ExpectationsWereMet())
		})
	}
}

// defaultAdminUserFilters is an unfiltered first page — the shape every existing
// caller produced before #452 added filtering.
func defaultAdminUserFilters() repositories.AdminUserFilters {
	return repositories.AdminUserFilters{Page: 1, Limit: 20}
}

// defaultAdminTeamFilters is an unfiltered first page.
func defaultAdminTeamFilters() repositories.AdminTeamFilters {
	return repositories.AdminTeamFilters{Page: 1, Limit: 20}
}

// adminUserListFromRE matches the shared aggregate FROM of the admin user count
// and page queries: users plus the thirteen 1:1 LEFT JOINed stats CTEs (the
// last two are the sign-in state, #1436).
const adminUserListFromRE = `FROM users u LEFT JOIN tc ON tc.user_id = u.id .*LEFT JOIN att ON att.user_id = u.id ` +
	`LEFT JOIN si ON si.user_id = u.id LEFT JOIN cr ON cr.user_id = u.id`

// adminUserCountRE matches the unfiltered admin user count query.
const adminUserCountRE = `^WITH .* SELECT COUNT\(\*\) ` + adminUserListFromRE + `$`

// adminUserLastResourceAt is the last_resource_created_at of adminUserRows' u1.
var adminUserLastResourceAt = time.Date(2026, 9, 1, 12, 0, 0, 0, time.UTC)

func adminUserRows() *sqlmock.Rows {
	return sqlmock.NewRows([]string{
		"id", "email", "name", "idp_provider", "status", "created_at", "team_count", "project_count",
		"prompt_count", "memory_count", "artifact_count", "blueprint_count", "agent_count",
		"feed_count", "feed_item_count", "comment_count", "attachment_count", "total_resource_count",
		"last_resource_created_at",
		"has_password", "password_disabled", "identity_methods", "pending_setup",
	}).
		AddRow("u1", "a@example.com", "A", "oidc", "active", time.Now(), 2, 3,
			1, 2, 3, 4, 5, 6, 7, 8, 9, 45, adminUserLastResourceAt, true, false, "{github,oidc}", false).
		AddRow("u2", "b@example.com", "B", nil, "suspended", time.Now(), 0, 0,
			0, 0, 0, 0, 0, 0, 0, 0, 0, 0, nil, false, false, "{}", true)
}

// adminTeamListFromRE matches the shared FROM of the admin team count and page
// queries: teams, the inner owner join, the fifteen 1:1 LEFT JOINed stats CTEs
// and the four settings singletons.
const adminTeamListFromRE = `FROM teams t JOIN users u ON u.id = t.owner_id LEFT JOIN mc ON mc.team_id = t.id ` +
	`.*LEFT JOIN fr ON fr.team_id = t.id LEFT JOIN team_ai_summary_settings ais ON ais.team_id = t.id ` +
	`.*LEFT JOIN team_search_settings tss ON tss.team_id = t.id`

func adminTeamRows() *sqlmock.Rows {
	return sqlmock.NewRows([]string{
		"id", "name", "slug", "is_personal", "created_at",
		"owner_id", "owner_email", "owner_name", "member_count", "owner_count", "admin_count", "project_count",
		"prompt_count", "memory_count", "artifact_count", "blueprint_count", "agent_count",
		"feed_count", "feed_item_count", "comment_count", "attachment_count", "total_resource_count",
		"embedding_configured", "llm_configured", "ai_summary_enabled", "email_configured",
		"github_configured", "search_settings_customized", "freshness_enabled",
	}).
		AddRow("t1", "Acme", "acme", false, time.Now(), "o1", "o@example.com", "Owner", 3, 1, 2, 4,
			1, 2, 3, 4, 5, 6, 7, 8, 9, 45, true, false, true, false, true, false, true).
		AddRow("t2", "Beta", "beta", true, time.Now(), "o1", "o@example.com", "Owner", 0, 0, 0, 0,
			0, 0, 0, 0, 0, 0, 0, 0, 0, 0, false, true, false, true, false, true, false)
}

// TestAdminRepository_ListUsers is the no-filter regression case: the unfiltered
// call must still count every user, page newest-first, and bind only LIMIT/OFFSET.
func TestAdminRepository_ListUsers(t *testing.T) {
	repo, mock, mockDB := newAdminRepoMock(t)
	defer func() {
		if closeErr := mockDB.Close(); closeErr != nil {
			t.Logf("failed to close mock DB: %v", closeErr)
		}
	}()

	mock.ExpectQuery(adminUserCountRE).
		WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(2))
	mock.ExpectQuery(`ORDER BY u.created_at DESC, u.id LIMIT 20 OFFSET 0`).
		WillReturnRows(adminUserRows())

	users, total, err := repo.ListUsers(context.Background(), defaultAdminUserFilters())
	require.NoError(t, err)
	assert.Equal(t, 2, total)
	require.Len(t, users, 2)
	assert.Equal(t, int64(2), users[0].TeamCount)
	require.NotNil(t, users[0].IDPProvider)
	assert.Nil(t, users[1].IDPProvider)
	require.NoError(t, mock.ExpectationsWereMet())
}

// TestAdminRepository_ListUsers_ScansAggregates proves every aggregate column
// lands in its model field, including a NULL last_resource_created_at for a
// user with no resources.
func TestAdminRepository_ListUsers_ScansAggregates(t *testing.T) {
	repo, mock, mockDB := newAdminRepoMock(t)
	defer func() {
		if closeErr := mockDB.Close(); closeErr != nil {
			t.Logf("failed to close mock DB: %v", closeErr)
		}
	}()

	mock.ExpectQuery(adminUserCountRE).
		WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(2))
	mock.ExpectQuery(`AS pending_setup ` + adminUserListFromRE + ` ORDER BY`).
		WillReturnRows(adminUserRows())

	users, _, err := repo.ListUsers(context.Background(), defaultAdminUserFilters())
	require.NoError(t, err)
	require.Len(t, users, 2)
	assert.Equal(t, int64(3), users[0].ProjectCount)
	assert.Equal(t, models.AdminResourceCounts{
		Prompts: 1, Memories: 2, Artifacts: 3, Blueprints: 4, Agents: 5,
		Feeds: 6, FeedItems: 7, Comments: 8, Attachments: 9, Total: 45,
	}, users[0].ResourceCounts)
	require.NotNil(t, users[0].LastResourceCreatedAt)
	assert.True(t, adminUserLastResourceAt.Equal(*users[0].LastResourceCreatedAt))
	assert.Equal(t, models.AdminResourceCounts{}, users[1].ResourceCounts)
	assert.Nil(t, users[1].LastResourceCreatedAt)
	require.NoError(t, mock.ExpectationsWereMet())
}

// TestAdminRepository_ListUsers_AggregateFilters covers the count ranges and the
// last-resource-created range (#1133): each becomes an inclusive WHERE
// predicate on its fixed aggregate expression (never HAVING), and the count and
// page queries carry the same predicates and arguments.
func TestAdminRepository_ListUsers_AggregateFilters(t *testing.T) {
	one, five := int64(1), int64(5)
	from := time.Date(2026, 9, 1, 0, 0, 0, 0, time.UTC)
	to := time.Date(2026, 9, 8, 0, 0, 0, 0, time.UTC)
	search := "alice"
	rng := repositories.AdminCountRange{Min: &one, Max: &five}

	tests := []struct {
		name     string
		filters  repositories.AdminUserFilters
		wantSQL  string
		wantArgs []driver.Value
	}{
		{"team_count", repositories.AdminUserFilters{TeamCount: rng}, `COALESCE\(tc.n, 0\) >= \$1 AND COALESCE\(tc.n, 0\) <= \$2`, []driver.Value{one, five}},
		{"project_count min only", repositories.AdminUserFilters{ProjectCount: repositories.AdminCountRange{Min: &one}}, `COALESCE\(pj.n, 0\) >= \$1`, []driver.Value{one}},
		{"prompt_count max only", repositories.AdminUserFilters{PromptCount: repositories.AdminCountRange{Max: &five}}, `COALESCE\(pr.n, 0\) <= \$1`, []driver.Value{five}},
		{"memory_count", repositories.AdminUserFilters{MemoryCount: rng}, `COALESCE\(me.n, 0\) >= \$1 AND COALESCE\(me.n, 0\) <= \$2`, []driver.Value{one, five}},
		{"artifact_count", repositories.AdminUserFilters{ArtifactCount: rng}, `COALESCE\(ar.n, 0\) >= \$1 AND COALESCE\(ar.n, 0\) <= \$2`, []driver.Value{one, five}},
		{"blueprint_count", repositories.AdminUserFilters{BlueprintCount: rng}, `COALESCE\(bp.n, 0\) >= \$1 AND COALESCE\(bp.n, 0\) <= \$2`, []driver.Value{one, five}},
		{"agent_count", repositories.AdminUserFilters{AgentCount: rng}, `COALESCE\(ag.n, 0\) >= \$1 AND COALESCE\(ag.n, 0\) <= \$2`, []driver.Value{one, five}},
		{"feed_count", repositories.AdminUserFilters{FeedCount: rng}, `COALESCE\(fd.n, 0\) >= \$1 AND COALESCE\(fd.n, 0\) <= \$2`, []driver.Value{one, five}},
		{"feed_item_count", repositories.AdminUserFilters{FeedItemCount: rng}, `COALESCE\(fi.n, 0\) >= \$1 AND COALESCE\(fi.n, 0\) <= \$2`, []driver.Value{one, five}},
		{"comment_count", repositories.AdminUserFilters{CommentCount: rng}, `COALESCE\(cm.n, 0\) >= \$1 AND COALESCE\(cm.n, 0\) <= \$2`, []driver.Value{one, five}},
		{"attachment_count", repositories.AdminUserFilters{AttachmentCount: rng}, `COALESCE\(att.n, 0\) >= \$1 AND COALESCE\(att.n, 0\) <= \$2`, []driver.Value{one, five}},
		{"total_resource_count", repositories.AdminUserFilters{TotalResourceCount: repositories.AdminCountRange{Min: &five}}, `\(COALESCE\(pr.n, 0\) \+ .*COALESCE\(att.n, 0\)\) >= \$1`, []driver.Value{five}},
		{"last_resource_created range", repositories.AdminUserFilters{LastResourceCreatedFrom: &from, LastResourceCreatedTo: &to}, `GREATEST\(pr.last_at, .*att.last_at\) >= \$1 AND GREATEST\(pr.last_at, .*att.last_at\) <= \$2`, []driver.Value{from, to}},
		{
			name: "mixed with a users predicate",
			filters: repositories.AdminUserFilters{
				Search: &search, PromptCount: repositories.AdminCountRange{Min: &one}, LastResourceCreatedFrom: &from,
			},
			wantSQL:  `\(u.email ILIKE \$1 OR u.name ILIKE \$2\) AND COALESCE\(pr.n, 0\) >= \$3 AND GREATEST\(.*\) >= \$4`,
			wantArgs: []driver.Value{"%alice%", "%alice%", one, from},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			repo, mock, mockDB := newAdminRepoMock(t)
			defer func() {
				if closeErr := mockDB.Close(); closeErr != nil {
					t.Logf("failed to close mock DB: %v", closeErr)
				}
			}()

			tc.filters.Page, tc.filters.Limit = 1, 20
			mock.ExpectQuery(`SELECT COUNT\(\*\) ` + adminUserListFromRE + ` WHERE \(` + tc.wantSQL + `\)$`).
				WithArgs(tc.wantArgs...).
				WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(1))
			mock.ExpectQuery(`AS pending_setup ` + adminUserListFromRE + ` WHERE \(` + tc.wantSQL + `\) ORDER BY`).
				WithArgs(tc.wantArgs...).
				WillReturnRows(adminUserRows())

			_, total, err := repo.ListUsers(context.Background(), tc.filters)
			require.NoError(t, err)
			assert.Equal(t, 1, total)
			assert.NotContains(t, buildAdminUserWhereSQL(t, tc.filters), "HAVING")
			require.NoError(t, mock.ExpectationsWereMet())
		})
	}
}

// buildAdminUserWhereSQL renders the shared WHERE for inspection.
func buildAdminUserWhereSQL(t *testing.T, filters repositories.AdminUserFilters) string {
	t.Helper()
	sqlText, _, err := buildAdminUserWhere(filters).ToSql()
	require.NoError(t, err)
	return sqlText
}

// TestAdminRepository_ListUsers_Filters covers each user filter individually and
// all of them combined, asserting the count and page queries receive the SAME
// bound arguments — the invariant that keeps the envelope from diverging.
func TestAdminRepository_ListUsers_Filters(t *testing.T) {
	from := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	to := time.Date(2026, 6, 30, 0, 0, 0, 0, time.UTC)
	search := "alice"
	idp := "google"

	tests := []struct {
		name     string
		filters  repositories.AdminUserFilters
		wantSQL  string
		wantArgs []driver.Value
	}{
		{
			name:     "search matches email or name",
			filters:  repositories.AdminUserFilters{Search: &search, Page: 1, Limit: 20},
			wantSQL:  `\(u.email ILIKE \$1 OR u.name ILIKE \$2\)`,
			wantArgs: []driver.Value{"%alice%", "%alice%"},
		},
		{
			name:     "idp_provider is an exact match",
			filters:  repositories.AdminUserFilters{IDPProvider: &idp, Page: 1, Limit: 20},
			wantSQL:  `u.idp_provider = \$1`,
			wantArgs: []driver.Value{"google"},
		},
		{
			name:     "created_from is inclusive",
			filters:  repositories.AdminUserFilters{CreatedFrom: &from, Page: 1, Limit: 20},
			wantSQL:  `u.created_at >= \$1`,
			wantArgs: []driver.Value{from},
		},
		{
			name:     "created_to is inclusive",
			filters:  repositories.AdminUserFilters{CreatedTo: &to, Page: 1, Limit: 20},
			wantSQL:  `u.created_at <= \$1`,
			wantArgs: []driver.Value{to},
		},
		{
			name: "all filters combine with AND",
			filters: repositories.AdminUserFilters{
				Search: &search, IDPProvider: &idp, CreatedFrom: &from, CreatedTo: &to,
				Page: 1, Limit: 20,
			},
			wantSQL: `\(u.email ILIKE \$1 OR u.name ILIKE \$2\) AND u.idp_provider = \$3 ` +
				`AND u.created_at >= \$4 AND u.created_at <= \$5`,
			wantArgs: []driver.Value{"%alice%", "%alice%", "google", from, to},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			repo, mock, mockDB := newAdminRepoMock(t)
			defer func() {
				if closeErr := mockDB.Close(); closeErr != nil {
					t.Logf("failed to close mock DB: %v", closeErr)
				}
			}()

			// The count query and the page query must carry identical WHERE args.
			mock.ExpectQuery(`SELECT COUNT\(\*\) ` + adminUserListFromRE + ` WHERE \(` + tc.wantSQL + `\)$`).
				WithArgs(tc.wantArgs...).
				WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(1))
			mock.ExpectQuery(`AS pending_setup ` + adminUserListFromRE + ` WHERE \(` + tc.wantSQL + `\) ORDER BY`).
				WithArgs(tc.wantArgs...).
				WillReturnRows(adminUserRows())

			_, total, err := repo.ListUsers(context.Background(), tc.filters)
			require.NoError(t, err)
			assert.Equal(t, 1, total)
			require.NoError(t, mock.ExpectationsWereMet())
		})
	}
}

// TestAdminRepository_ListUsers_Sorting asserts the ORDER BY allowlist: every
// accepted enum maps to a fixed column, and an injection-shaped or unknown
// sort_by falls back to the default instead of reaching the query text.
func TestAdminRepository_ListUsers_Sorting(t *testing.T) {
	tests := []struct {
		name      string
		sortBy    string
		sortOrder string
		want      string
	}{
		{"default", "", "", "u.created_at DESC, u.id"},
		{"email asc", "email", "asc", "u.email ASC, u.id"},
		{"name desc", "name", "desc", "u.name DESC, u.id"},
		{"created_at asc", "created_at", "asc", "u.created_at ASC, u.id"},
		{"team_count uses the aggregate", "team_count", "desc", "COALESCE(tc.n, 0) DESC, u.id"},
		{"project_count asc", "project_count", "asc", "COALESCE(pj.n, 0) ASC, u.id"},
		{"prompt_count", "prompt_count", "desc", "COALESCE(pr.n, 0) DESC, u.id"},
		{"memory_count", "memory_count", "asc", "COALESCE(me.n, 0) ASC, u.id"},
		{"artifact_count", "artifact_count", "desc", "COALESCE(ar.n, 0) DESC, u.id"},
		{"blueprint_count", "blueprint_count", "asc", "COALESCE(bp.n, 0) ASC, u.id"},
		{"agent_count", "agent_count", "desc", "COALESCE(ag.n, 0) DESC, u.id"},
		{"feed_count", "feed_count", "asc", "COALESCE(fd.n, 0) ASC, u.id"},
		{"feed_item_count", "feed_item_count", "desc", "COALESCE(fi.n, 0) DESC, u.id"},
		{"comment_count", "comment_count", "asc", "COALESCE(cm.n, 0) ASC, u.id"},
		{"attachment_count", "attachment_count", "desc", "COALESCE(att.n, 0) DESC, u.id"},
		{"total_resource_count", "total_resource_count", "desc", colUserTotalResourceCount + " DESC, u.id"},
		{
			name:      "last_resource_created_at keeps no-resource users last ascending",
			sortBy:    "last_resource_created_at",
			sortOrder: "asc",
			want:      colUserLastResourceCreatedAt + " ASC NULLS LAST, u.id",
		},
		{
			name:      "last_resource_created_at keeps no-resource users last descending",
			sortBy:    "last_resource_created_at",
			sortOrder: "desc",
			want:      colUserLastResourceCreatedAt + " DESC NULLS LAST, u.id",
		},
		{"unknown sort_by falls back", "totally_unknown", "asc", "u.created_at ASC, u.id"},
		{
			name:      "injection-shaped sort_by never reaches SQL",
			sortBy:    "u.id; DROP TABLE users--",
			sortOrder: "asc",
			want:      "u.created_at ASC, u.id",
		},
		{"unknown sort_order defaults to DESC", "email", "sideways", "u.email DESC, u.id"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := buildAdminUserOrderBy(repositories.AdminUserFilters{
				SortBy: tc.sortBy, SortOrder: tc.sortOrder, Page: 1, Limit: 20,
			})
			assert.Equal(t, tc.want, got)
			assert.NotContains(t, got, "DROP TABLE")
		})
	}
}

// TestAdminRepository_ListUsers_Paging checks the OFFSET math for a later page.
func TestAdminRepository_ListUsers_Paging(t *testing.T) {
	repo, mock, mockDB := newAdminRepoMock(t)
	defer func() {
		if closeErr := mockDB.Close(); closeErr != nil {
			t.Logf("failed to close mock DB: %v", closeErr)
		}
	}()

	mock.ExpectQuery(adminUserCountRE).
		WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(45))
	mock.ExpectQuery(`LIMIT 20 OFFSET 40`).WillReturnRows(adminUserRows())

	_, total, err := repo.ListUsers(context.Background(), repositories.AdminUserFilters{Page: 3, Limit: 20})
	require.NoError(t, err)
	assert.Equal(t, 45, total)
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestAdminRepository_GetUserDetail_Found(t *testing.T) {
	verifiedAt := time.Date(2026, 10, 1, 0, 0, 0, 0, time.UTC)
	repo, mock, mockDB := newAdminRepoMock(t)
	defer func() {
		if closeErr := mockDB.Close(); closeErr != nil {
			t.Logf("failed to close mock DB: %v", closeErr)
		}
	}()

	mock.ExpectQuery(`FROM users u .*WHERE u.id = \$1`).
		WithArgs("u1").
		WillReturnRows(sqlmock.NewRows([]string{
			"id", "email", "name", "idp_provider", "status", "created_at", "email_verified_at",
			"has_password", "password_disabled", "identity_methods", "pending_setup",
		}).
			AddRow("u1", "a@example.com", "A", "oidc", "suspended", time.Now(), verifiedAt, true, true, "{oidc}", false))
	mock.ExpectQuery(`FROM team_members tm`).
		WithArgs("u1").
		WillReturnRows(sqlmock.NewRows([]string{"id", "name", "role"}).
			AddRow("t1", "Acme", "owner"))

	detail, err := repo.GetUserDetail(context.Background(), "u1")
	require.NoError(t, err)
	require.NotNil(t, detail)
	assert.Equal(t, "u1", detail.ID)
	assert.Equal(t, "suspended", detail.Status, "status must be scanned, not left zero")
	require.NotNil(t, detail.EmailVerifiedAt, "email_verified_at must be scanned: root admin protection reads it (#1467)")
	assert.True(t, verifiedAt.Equal(*detail.EmailVerifiedAt))
	require.Len(t, detail.Memberships, 1)
	assert.Equal(t, "owner", detail.Memberships[0].Role)
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestAdminRepository_GetUserDetail_NotFound(t *testing.T) {
	repo, mock, mockDB := newAdminRepoMock(t)
	defer func() {
		if closeErr := mockDB.Close(); closeErr != nil {
			t.Logf("failed to close mock DB: %v", closeErr)
		}
	}()

	mock.ExpectQuery(`FROM users u .*WHERE u.id = \$1`).
		WithArgs("missing").
		WillReturnError(sql.ErrNoRows)

	detail, err := repo.GetUserDetail(context.Background(), "missing")
	require.NoError(t, err)
	assert.Nil(t, detail)
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestAdminRepository_ListUsers_CountError(t *testing.T) {
	repo, mock, mockDB := newAdminRepoMock(t)
	defer func() {
		if closeErr := mockDB.Close(); closeErr != nil {
			t.Logf("failed to close mock DB: %v", closeErr)
		}
	}()

	mock.ExpectQuery(`SELECT COUNT\(\*\) FROM users`).WillReturnError(errors.New("boom"))

	_, _, err := repo.ListUsers(context.Background(), defaultAdminUserFilters())
	require.Error(t, err)
}

func TestAdminRepository_ListUsers_QueryError(t *testing.T) {
	repo, mock, mockDB := newAdminRepoMock(t)
	defer func() {
		if closeErr := mockDB.Close(); closeErr != nil {
			t.Logf("failed to close mock DB: %v", closeErr)
		}
	}()

	mock.ExpectQuery(`SELECT COUNT\(\*\) FROM users`).
		WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(2))
	mock.ExpectQuery(`AS last_resource_created_at`).WillReturnError(errors.New("boom"))

	_, _, err := repo.ListUsers(context.Background(), defaultAdminUserFilters())
	require.Error(t, err)
}

func TestAdminRepository_GetUserDetail_QueryError(t *testing.T) {
	repo, mock, mockDB := newAdminRepoMock(t)
	defer func() {
		if closeErr := mockDB.Close(); closeErr != nil {
			t.Logf("failed to close mock DB: %v", closeErr)
		}
	}()

	mock.ExpectQuery(`FROM users u .*WHERE u.id = \$1`).WithArgs("u1").WillReturnError(errors.New("boom"))

	_, err := repo.GetUserDetail(context.Background(), "u1")
	require.Error(t, err)
}

func TestAdminRepository_GetUserDetail_MembershipError(t *testing.T) {
	repo, mock, mockDB := newAdminRepoMock(t)
	defer func() {
		if closeErr := mockDB.Close(); closeErr != nil {
			t.Logf("failed to close mock DB: %v", closeErr)
		}
	}()

	mock.ExpectQuery(`FROM users u .*WHERE u.id = \$1`).WithArgs("u1").
		WillReturnRows(sqlmock.NewRows([]string{
			"id", "email", "name", "idp_provider", "status", "created_at", "email_verified_at",
			"has_password", "password_disabled", "identity_methods", "pending_setup",
		}).
			AddRow("u1", "a@example.com", "A", nil, "active", time.Now(), nil, false, false, "{}", true))
	mock.ExpectQuery(`FROM team_members tm`).WithArgs("u1").WillReturnError(errors.New("boom"))

	_, err := repo.GetUserDetail(context.Background(), "u1")
	require.Error(t, err)
}

// TestAdminRepository_ListTeams is the no-filter regression case, and also pins
// every payload field to its scan position.
func TestAdminRepository_ListTeams(t *testing.T) {
	repo, mock, mockDB := newAdminRepoMock(t)
	defer func() {
		if closeErr := mockDB.Close(); closeErr != nil {
			t.Logf("failed to close mock DB: %v", closeErr)
		}
	}()

	mock.ExpectQuery(`^WITH mc AS .* SELECT COUNT\(\*\) ` + adminTeamListFromRE + `$`).
		WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(2))
	mock.ExpectQuery(`ORDER BY t.created_at DESC, t.id LIMIT 20 OFFSET 0`).
		WillReturnRows(adminTeamRows())

	teams, total, err := repo.ListTeams(context.Background(), defaultAdminTeamFilters())
	require.NoError(t, err)
	assert.Equal(t, 2, total)
	require.Len(t, teams, 2)
	assert.Equal(t, "Owner", teams[0].Owner.Name)
	assert.Equal(t, int64(3), teams[0].MemberCount)
	assert.Equal(t, int64(1), teams[0].OwnerCount)
	assert.Equal(t, int64(2), teams[0].AdminCount)
	assert.Equal(t, int64(4), teams[0].ProjectCount)
	assert.Equal(t, models.AdminResourceCounts{
		Prompts: 1, Memories: 2, Artifacts: 3, Blueprints: 4, Agents: 5,
		Feeds: 6, FeedItems: 7, Comments: 8, Attachments: 9, Total: 45,
	}, teams[0].ResourceCounts)
	assert.Equal(t, models.AdminTeamConfiguration{
		EmbeddingConfigured: true, AISummaryEnabled: true, GitHubConfigured: true, FreshnessEnabled: true,
	}, teams[0].Configuration)
	assert.Equal(t, models.AdminTeamConfiguration{
		LLMConfigured: true, EmailConfigured: true, SearchSettingsCustomized: true,
	}, teams[1].Configuration)
	assert.Equal(t, "acme", teams[0].Slug)
	assert.False(t, teams[0].IsPersonal)
	assert.True(t, teams[1].IsPersonal)
	require.NoError(t, mock.ExpectationsWereMet())
}

// TestAdminRepository_ListTeams_Filters covers each team filter individually and
// combined, asserting count and page queries bind identical WHERE args.
func TestAdminRepository_ListTeams_Filters(t *testing.T) {
	from := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	to := time.Date(2026, 6, 30, 0, 0, 0, 0, time.UTC)
	search := "acme"
	ownerEmail := "Owner@Example.com"
	personal := true
	shared := false
	one, five := int64(1), int64(5)
	rng := repositories.AdminCountRange{Min: &one, Max: &five}

	tests := []struct {
		name     string
		filters  repositories.AdminTeamFilters
		wantSQL  string
		wantArgs []driver.Value
	}{
		{
			name:     "search matches name, slug or owner email",
			filters:  repositories.AdminTeamFilters{Search: &search},
			wantSQL:  `\(t.name ILIKE \$1 OR t.slug ILIKE \$2 OR u.email ILIKE \$3\)`,
			wantArgs: []driver.Value{"%acme%", "%acme%", "%acme%"},
		},
		{"is_personal true narrows to personal workspaces", repositories.AdminTeamFilters{IsPersonal: &personal}, `t.is_personal = \$1`, []driver.Value{true}},
		{"is_personal false narrows to shared workspaces", repositories.AdminTeamFilters{IsPersonal: &shared}, `t.is_personal = \$1`, []driver.Value{false}},
		{"created_from is inclusive", repositories.AdminTeamFilters{CreatedFrom: &from}, `t.created_at >= \$1`, []driver.Value{from}},
		{"created_to is inclusive", repositories.AdminTeamFilters{CreatedTo: &to}, `t.created_at <= \$1`, []driver.Value{to}},
		{"owner_email is a case-insensitive exact match", repositories.AdminTeamFilters{OwnerEmail: &ownerEmail}, `lower\(u.email\) = lower\(\$1\)`, []driver.Value{ownerEmail}},
		{"member_count", repositories.AdminTeamFilters{MemberCount: rng}, `COALESCE\(mc.n, 0\) >= \$1 AND COALESCE\(mc.n, 0\) <= \$2`, []driver.Value{one, five}},
		{"owner_count", repositories.AdminTeamFilters{OwnerCount: rng}, `COALESCE\(mc.owners, 0\) >= \$1 AND COALESCE\(mc.owners, 0\) <= \$2`, []driver.Value{one, five}},
		{"admin_count min only", repositories.AdminTeamFilters{AdminCount: repositories.AdminCountRange{Min: &one}}, `COALESCE\(mc.admins, 0\) >= \$1`, []driver.Value{one}},
		{"project_count max only", repositories.AdminTeamFilters{ProjectCount: repositories.AdminCountRange{Max: &five}}, `COALESCE\(pj.n, 0\) <= \$1`, []driver.Value{five}},
		{"prompt_count", repositories.AdminTeamFilters{PromptCount: rng}, `COALESCE\(pr.n, 0\) >= \$1 AND COALESCE\(pr.n, 0\) <= \$2`, []driver.Value{one, five}},
		{"memory_count", repositories.AdminTeamFilters{MemoryCount: rng}, `COALESCE\(me.n, 0\) >= \$1 AND COALESCE\(me.n, 0\) <= \$2`, []driver.Value{one, five}},
		{"artifact_count", repositories.AdminTeamFilters{ArtifactCount: rng}, `COALESCE\(ar.n, 0\) >= \$1 AND COALESCE\(ar.n, 0\) <= \$2`, []driver.Value{one, five}},
		{"blueprint_count", repositories.AdminTeamFilters{BlueprintCount: rng}, `COALESCE\(bp.n, 0\) >= \$1 AND COALESCE\(bp.n, 0\) <= \$2`, []driver.Value{one, five}},
		{"agent_count", repositories.AdminTeamFilters{AgentCount: rng}, `COALESCE\(ag.n, 0\) >= \$1 AND COALESCE\(ag.n, 0\) <= \$2`, []driver.Value{one, five}},
		{"feed_count", repositories.AdminTeamFilters{FeedCount: rng}, `COALESCE\(fd.n, 0\) >= \$1 AND COALESCE\(fd.n, 0\) <= \$2`, []driver.Value{one, five}},
		{"feed_item_count", repositories.AdminTeamFilters{FeedItemCount: rng}, `COALESCE\(fi.n, 0\) >= \$1 AND COALESCE\(fi.n, 0\) <= \$2`, []driver.Value{one, five}},
		{"comment_count", repositories.AdminTeamFilters{CommentCount: rng}, `COALESCE\(cm.n, 0\) >= \$1 AND COALESCE\(cm.n, 0\) <= \$2`, []driver.Value{one, five}},
		{"attachment_count", repositories.AdminTeamFilters{AttachmentCount: rng}, `COALESCE\(att.n, 0\) >= \$1 AND COALESCE\(att.n, 0\) <= \$2`, []driver.Value{one, five}},
		{"total_resource_count", repositories.AdminTeamFilters{TotalResourceCount: repositories.AdminCountRange{Min: &five}}, `\(COALESCE\(pr.n, 0\) \+ .*COALESCE\(att.n, 0\)\) >= \$1`, []driver.Value{five}},
		{"embedding_configured true", repositories.AdminTeamFilters{EmbeddingConfigured: &personal}, `\(ep.team_id IS NOT NULL\) = \$1`, []driver.Value{true}},
		{"llm_configured false", repositories.AdminTeamFilters{LLMConfigured: &shared}, `\(mp.team_id IS NOT NULL\) = \$1`, []driver.Value{false}},
		{"ai_summary_enabled", repositories.AdminTeamFilters{AISummaryEnabled: &personal}, `COALESCE\(ais.enabled, false\) = \$1`, []driver.Value{true}},
		{"email_configured", repositories.AdminTeamFilters{EmailConfigured: &personal}, `\(tep.team_id IS NOT NULL\) = \$1`, []driver.Value{true}},
		{"github_configured", repositories.AdminTeamFilters{GitHubConfigured: &shared}, `\(gac.team_id IS NOT NULL OR gi.team_id IS NOT NULL\) = \$1`, []driver.Value{false}},
		{"search_settings_customized", repositories.AdminTeamFilters{SearchSettingsCustomized: &personal}, `\(tss.team_id IS NOT NULL\) = \$1`, []driver.Value{true}},
		{"freshness_enabled", repositories.AdminTeamFilters{FreshnessEnabled: &shared}, `\(fr.team_id IS NOT NULL\) = \$1`, []driver.Value{false}},
		{
			name: "all filters combine with AND",
			filters: repositories.AdminTeamFilters{
				Search: &search, IsPersonal: &shared, CreatedFrom: &from, CreatedTo: &to, OwnerEmail: &ownerEmail,
				MemberCount: repositories.AdminCountRange{Min: &one}, EmbeddingConfigured: &shared,
			},
			wantSQL: `\(t.name ILIKE \$1 OR t.slug ILIKE \$2 OR u.email ILIKE \$3\) ` +
				`AND t.is_personal = \$4 AND t.created_at >= \$5 AND t.created_at <= \$6 ` +
				`AND lower\(u.email\) = lower\(\$7\) AND COALESCE\(mc.n, 0\) >= \$8 ` +
				`AND \(ep.team_id IS NOT NULL\) = \$9`,
			wantArgs: []driver.Value{"%acme%", "%acme%", "%acme%", false, from, to, ownerEmail, one, false},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			repo, mock, mockDB := newAdminRepoMock(t)
			defer func() {
				if closeErr := mockDB.Close(); closeErr != nil {
					t.Logf("failed to close mock DB: %v", closeErr)
				}
			}()

			tc.filters.Page, tc.filters.Limit = 1, 20
			mock.ExpectQuery(`SELECT COUNT\(\*\) ` + adminTeamListFromRE + ` WHERE \(` + tc.wantSQL + `\)$`).
				WithArgs(tc.wantArgs...).
				WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(1))
			mock.ExpectQuery(`AS freshness_enabled ` + adminTeamListFromRE + ` WHERE \(` + tc.wantSQL + `\) ORDER BY`).
				WithArgs(tc.wantArgs...).
				WillReturnRows(adminTeamRows())

			_, total, err := repo.ListTeams(context.Background(), tc.filters)
			require.NoError(t, err)
			assert.Equal(t, 1, total)
			require.NoError(t, mock.ExpectationsWereMet())
		})
	}
}

// TestAdminRepository_ListTeams_UnsetTriStatesAddNothing pins "absent = any":
// with no filter set the shared WHERE is empty, so no tri-state narrows.
func TestAdminRepository_ListTeams_UnsetTriStatesAddNothing(t *testing.T) {
	assert.Empty(t, buildAdminTeamWhere(defaultAdminTeamFilters()))
	empty := ""
	assert.Empty(t, buildAdminTeamWhere(repositories.AdminTeamFilters{OwnerEmail: &empty}))
}

// TestAdminRepository_ListTeams_Sorting asserts the team ORDER BY allowlist.
func TestAdminRepository_ListTeams_Sorting(t *testing.T) {
	tests := []struct {
		name      string
		sortBy    string
		sortOrder string
		want      string
	}{
		{"default", "", "", "t.created_at DESC, t.id"},
		{"name asc", "name", "asc", "t.name ASC, t.id"},
		{"created_at asc", "created_at", "asc", "t.created_at ASC, t.id"},
		{"member_count uses the aggregate", "member_count", "desc", "COALESCE(mc.n, 0) DESC, t.id"},
		{"owner_count", "owner_count", "asc", "COALESCE(mc.owners, 0) ASC, t.id"},
		{"admin_count", "admin_count", "desc", "COALESCE(mc.admins, 0) DESC, t.id"},
		{"project_count", "project_count", "desc", "COALESCE(pj.n, 0) DESC, t.id"},
		{"prompt_count", "prompt_count", "desc", "COALESCE(pr.n, 0) DESC, t.id"},
		{"memory_count", "memory_count", "desc", "COALESCE(me.n, 0) DESC, t.id"},
		{"artifact_count", "artifact_count", "desc", "COALESCE(ar.n, 0) DESC, t.id"},
		{"blueprint_count", "blueprint_count", "desc", "COALESCE(bp.n, 0) DESC, t.id"},
		{"agent_count", "agent_count", "desc", "COALESCE(ag.n, 0) DESC, t.id"},
		{"feed_count", "feed_count", "desc", "COALESCE(fd.n, 0) DESC, t.id"},
		{"feed_item_count", "feed_item_count", "desc", "COALESCE(fi.n, 0) DESC, t.id"},
		{"comment_count", "comment_count", "desc", "COALESCE(cm.n, 0) DESC, t.id"},
		{"attachment_count", "attachment_count", "desc", "COALESCE(att.n, 0) DESC, t.id"},
		{"total_resource_count", "total_resource_count", "desc", colTeamTotalResourceCount + " DESC, t.id"},
		{"unknown sort_by falls back", "owner", "asc", "t.created_at ASC, t.id"},
		{
			name:      "injection-shaped sort_by never reaches SQL",
			sortBy:    "t.id; DROP TABLE teams--",
			sortOrder: "desc",
			want:      "t.created_at DESC, t.id",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := buildAdminTeamOrderBy(repositories.AdminTeamFilters{
				SortBy: tc.sortBy, SortOrder: tc.sortOrder, Page: 1, Limit: 20,
			})
			assert.Equal(t, tc.want, got)
			assert.NotContains(t, got, "DROP TABLE")
		})
	}
}

func TestAdminRepository_ListTeams_CountError(t *testing.T) {
	repo, mock, mockDB := newAdminRepoMock(t)
	defer func() {
		if closeErr := mockDB.Close(); closeErr != nil {
			t.Logf("failed to close mock DB: %v", closeErr)
		}
	}()

	mock.ExpectQuery(`SELECT COUNT\(\*\) FROM teams`).WillReturnError(errors.New("boom"))
	_, _, err := repo.ListTeams(context.Background(), defaultAdminTeamFilters())
	require.Error(t, err)
}

func TestAdminRepository_ListTeams_QueryError(t *testing.T) {
	repo, mock, mockDB := newAdminRepoMock(t)
	defer func() {
		if closeErr := mockDB.Close(); closeErr != nil {
			t.Logf("failed to close mock DB: %v", closeErr)
		}
	}()

	mock.ExpectQuery(`SELECT COUNT\(\*\) FROM teams`).
		WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(1))
	mock.ExpectQuery(`AS freshness_enabled FROM teams t`).WillReturnError(errors.New("boom"))
	_, _, err := repo.ListTeams(context.Background(), defaultAdminTeamFilters())
	require.Error(t, err)
}

func TestAdminRepository_GetTeamDetail_Found(t *testing.T) {
	repo, mock, mockDB := newAdminRepoMock(t)
	defer func() {
		if closeErr := mockDB.Close(); closeErr != nil {
			t.Logf("failed to close mock DB: %v", closeErr)
		}
	}()

	mock.ExpectQuery(`FROM teams t JOIN users u ON u.id = t.owner_id WHERE t.id = \$1`).
		WithArgs("t1").
		WillReturnRows(sqlmock.NewRows([]string{
			"id", "name", "slug", "is_personal", "created_at", "owner_id", "owner_email", "owner_name",
		}).
			AddRow("t1", "Acme", "acme", false, time.Now(), "o1", "o@example.com", "Owner"))
	mock.ExpectQuery(`FROM team_members tm`).
		WithArgs("t1").
		WillReturnRows(sqlmock.NewRows([]string{"id", "email", "name", "role", "created_at"}).
			AddRow("u1", "m@example.com", "M", "member", time.Now()))

	detail, err := repo.GetTeamDetail(context.Background(), "t1")
	require.NoError(t, err)
	require.NotNil(t, detail)
	assert.Equal(t, "Acme", detail.Name)
	assert.Equal(t, "Owner", detail.Owner.Name)
	require.Len(t, detail.Members, 1)
	assert.Equal(t, "member", detail.Members[0].Role)
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestAdminRepository_GetTeamDetail_NotFound(t *testing.T) {
	repo, mock, mockDB := newAdminRepoMock(t)
	defer func() {
		if closeErr := mockDB.Close(); closeErr != nil {
			t.Logf("failed to close mock DB: %v", closeErr)
		}
	}()

	mock.ExpectQuery(`FROM teams t JOIN users u ON u.id = t.owner_id WHERE t.id = \$1`).
		WithArgs("missing").WillReturnError(sql.ErrNoRows)

	detail, err := repo.GetTeamDetail(context.Background(), "missing")
	require.NoError(t, err)
	assert.Nil(t, detail)
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestAdminRepository_GetTeamDetail_MembersError(t *testing.T) {
	repo, mock, mockDB := newAdminRepoMock(t)
	defer func() {
		if closeErr := mockDB.Close(); closeErr != nil {
			t.Logf("failed to close mock DB: %v", closeErr)
		}
	}()

	mock.ExpectQuery(`FROM teams t JOIN users u ON u.id = t.owner_id WHERE t.id = \$1`).
		WithArgs("t1").
		WillReturnRows(sqlmock.NewRows([]string{
			"id", "name", "slug", "is_personal", "created_at", "owner_id", "owner_email", "owner_name",
		}).
			AddRow("t1", "Acme", "acme", false, time.Now(), "o1", "o@example.com", "Owner"))
	mock.ExpectQuery(`FROM team_members tm`).WithArgs("t1").WillReturnError(errors.New("boom"))

	_, err := repo.GetTeamDetail(context.Background(), "t1")
	require.Error(t, err)
}

// TestAdminRepository_ListUsers_StatusFilter covers #454's status filter on the
// shared WHERE, including that it combines with the other filters.
func TestAdminRepository_ListUsers_StatusFilter(t *testing.T) {
	suspended := "suspended"
	search := "alice"

	tests := []struct {
		name     string
		filters  repositories.AdminUserFilters
		wantSQL  string
		wantArgs []driver.Value
	}{
		{
			name:     "status alone",
			filters:  repositories.AdminUserFilters{Status: &suspended, Page: 1, Limit: 20},
			wantSQL:  `u.status = \$1`,
			wantArgs: []driver.Value{"suspended"},
		},
		{
			name: "status combines with search",
			filters: repositories.AdminUserFilters{
				Search: &search, Status: &suspended, Page: 1, Limit: 20,
			},
			wantSQL:  `\(u.email ILIKE \$1 OR u.name ILIKE \$2\) AND u.status = \$3`,
			wantArgs: []driver.Value{"%alice%", "%alice%", "suspended"},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			repo, mock, mockDB := newAdminRepoMock(t)
			defer func() {
				if closeErr := mockDB.Close(); closeErr != nil {
					t.Logf("failed to close mock DB: %v", closeErr)
				}
			}()

			mock.ExpectQuery(`SELECT COUNT\(\*\) ` + adminUserListFromRE + ` WHERE \(` + tc.wantSQL + `\)$`).
				WithArgs(tc.wantArgs...).
				WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(1))
			mock.ExpectQuery(`AS pending_setup ` + adminUserListFromRE + ` WHERE \(` + tc.wantSQL + `\) ORDER BY`).
				WithArgs(tc.wantArgs...).
				WillReturnRows(adminUserRows())

			_, total, err := repo.ListUsers(context.Background(), tc.filters)
			require.NoError(t, err)
			assert.Equal(t, 1, total)
			require.NoError(t, mock.ExpectationsWereMet())
		})
	}
}

// TestAdminRepository_ListUsers_ScansStatus proves the column is actually read
// into the model — a missing scan would leave every status empty and silently
// break the admin UI's suspended badge.
func TestAdminRepository_ListUsers_ScansStatus(t *testing.T) {
	repo, mock, mockDB := newAdminRepoMock(t)
	defer func() {
		if closeErr := mockDB.Close(); closeErr != nil {
			t.Logf("failed to close mock DB: %v", closeErr)
		}
	}()

	mock.ExpectQuery(adminUserCountRE).
		WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(2))
	mock.ExpectQuery(`u.status`).WillReturnRows(adminUserRows())

	users, _, err := repo.ListUsers(context.Background(), defaultAdminUserFilters())
	require.NoError(t, err)
	require.Len(t, users, 2)
	assert.Equal(t, "active", users[0].Status)
	assert.Equal(t, "suspended", users[1].Status)
}

// TestAdminRepository_UpdateUserStatus covers the write, including that a
// no-match reports false so the caller 404s instead of pretending it worked.
func TestAdminRepository_UpdateUserStatus(t *testing.T) {
	tests := []struct {
		name       string
		result     driver.Result
		execErr    error
		wantOK     bool
		wantErr    bool
		wantStatus string
	}{
		{name: "suspends", result: sqlmock.NewResult(0, 1), wantOK: true, wantStatus: "suspended"},
		{name: "no such user", result: sqlmock.NewResult(0, 0), wantOK: false, wantStatus: "suspended"},
		{name: "exec fails", execErr: errors.New("boom"), wantErr: true, wantStatus: "active"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			repo, mock, mockDB := newAdminRepoMock(t)
			defer func() {
				if closeErr := mockDB.Close(); closeErr != nil {
					t.Logf("failed to close mock DB: %v", closeErr)
				}
			}()

			exp := mock.ExpectExec(`UPDATE users SET status = \$1, updated_at = NOW\(\) WHERE id = \$2`).
				WithArgs(tc.wantStatus, "u1")
			if tc.execErr != nil {
				exp.WillReturnError(tc.execErr)
			} else {
				exp.WillReturnResult(tc.result)
			}

			ok, err := repo.UpdateUserStatus(context.Background(), "u1", tc.wantStatus)
			if tc.wantErr {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tc.wantOK, ok)
			require.NoError(t, mock.ExpectationsWereMet())
		})
	}
}

// TestAdminRepository_DeleteUserIfUnblocked_RefusesAndDeletesNothing is the
// single most important repository test in this epic. The delete must NOT run
// when the blocker query returns rows: teams_owner_id_fkey is ON DELETE CASCADE
// and 19 constraints cascade from teams, so deleting the user would destroy the
// blocking teams and every other member's data in them.
//
// No ExpectExec is registered, so an executed DELETE fails the test.
func TestAdminRepository_DeleteUserIfUnblocked_RefusesAndDeletesNothing(t *testing.T) {
	repo, mock, mockDB := newAdminRepoMock(t)
	defer func() {
		if closeErr := mockDB.Close(); closeErr != nil {
			t.Logf("failed to close mock DB: %v", closeErr)
		}
	}()

	mock.ExpectBegin()
	mock.ExpectQuery(`FROM teams t`).
		WithArgs("u1").
		WillReturnRows(sqlmock.NewRows([]string{"id", "name", "count"}).
			AddRow("t1", "Acme Engineering", 4).
			AddRow("t2", "Beta Squad", 2))
	mock.ExpectRollback()

	blockers, found, err := repo.DeleteUserIfUnblocked(context.Background(), "u1", nil)
	require.NoError(t, err)
	assert.True(t, found)
	require.Len(t, blockers, 2)
	assert.Equal(t, "Acme Engineering", blockers[0].TeamName)
	assert.Equal(t, int64(4), blockers[0].MemberCount)
	assert.Equal(t, "t2", blockers[1].TeamID)
	require.NoError(t, mock.ExpectationsWereMet())
}

// expectAdminUserUnlockEvents expects the three statements that record the
// locks a deleted user held (issue #1290), each writing nothing.
func expectAdminUserUnlockEvents(mock sqlmock.Sqlmock) {
	for range 3 {
		mock.ExpectExec(`INSERT INTO resource_lock_events`).WillReturnResult(sqlmock.NewResult(0, 0))
	}
}

// expectNoDeletedTeams expects the lookup of the shared teams that go with the
// user, and finds none.
func expectNoDeletedTeams(mock sqlmock.Sqlmock) {
	mock.ExpectQuery(`FROM teams WHERE owner_id = \$1 AND NOT is_personal`).
		WillReturnRows(sqlmock.NewRows([]string{"id", "name", "organization_id"}))
}

// TestAdminRepository_DeleteUserIfUnblocked_DeletesWhenClear covers the allowed
// path, and pins that the check and the delete share ONE transaction — a member
// joining between them is exactly the race that would destroy their data.
func TestAdminRepository_DeleteUserIfUnblocked_DeletesWhenClear(t *testing.T) {
	repo, mock, mockDB := newAdminRepoMock(t)
	defer func() {
		if closeErr := mockDB.Close(); closeErr != nil {
			t.Logf("failed to close mock DB: %v", closeErr)
		}
	}()

	mock.ExpectBegin()
	mock.ExpectQuery(`FROM teams t`).
		WithArgs("u1").
		WillReturnRows(sqlmock.NewRows([]string{"id", "name", "count"}))
	expectNoOwnedOrganization(mock)
	// One unlock event per lock the user holds, per lockable table, written
	// before the delete on the same transaction (issue #1290): no actor, and
	// scoped to the rows this user locked.
	for _, resource := range [][2]string{{"prompt", "prompts"}, {"blueprint", "blueprints"}, {"artifact", "artifacts"}} {
		mock.ExpectExec(`INSERT INTO resource_lock_events \(team_id, resource_type, resource_id, action\) ` +
			`SELECT team_id, '` + resource[0] + `', id, 'unlock' FROM ` + resource[1] + ` WHERE locked_by = \$1`).
			WithArgs("u1").
			WillReturnResult(sqlmock.NewResult(0, 2))
	}
	expectNoDeletedTeams(mock)
	mock.ExpectExec(`DELETE FROM users WHERE id = \$1`).
		WithArgs("u1").
		WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectCommit()

	blockers, found, err := repo.DeleteUserIfUnblocked(context.Background(), "u1", nil)
	require.NoError(t, err)
	assert.True(t, found)
	assert.Empty(t, blockers)
	require.NoError(t, mock.ExpectationsWereMet())
}

// TestAdminRepository_DeleteUserIfUnblocked_UnknownUser reports found=false so
// the caller 404s instead of claiming a delete that never happened.
func TestAdminRepository_DeleteUserIfUnblocked_UnknownUser(t *testing.T) {
	repo, mock, mockDB := newAdminRepoMock(t)
	defer func() {
		if closeErr := mockDB.Close(); closeErr != nil {
			t.Logf("failed to close mock DB: %v", closeErr)
		}
	}()

	mock.ExpectBegin()
	mock.ExpectQuery(`FROM teams t`).WithArgs("gone").
		WillReturnRows(sqlmock.NewRows([]string{"id", "name", "count"}))
	expectNoOwnedOrganization(mock)
	expectAdminUserUnlockEvents(mock)
	expectNoDeletedTeams(mock)
	mock.ExpectExec(`DELETE FROM users`).WithArgs("gone").
		WillReturnResult(sqlmock.NewResult(0, 0))
	mock.ExpectRollback()

	blockers, found, err := repo.DeleteUserIfUnblocked(context.Background(), "gone", nil)
	require.NoError(t, err)
	assert.False(t, found)
	assert.Empty(t, blockers)
}

// TestAdminRepository_DeleteUserIfUnblocked_Errors: every failure must roll back
// rather than leave a half-applied delete.
func TestAdminRepository_DeleteUserIfUnblocked_Errors(t *testing.T) {
	tests := []struct {
		name  string
		setup func(sqlmock.Sqlmock)
	}{
		{
			name: "begin fails",
			setup: func(m sqlmock.Sqlmock) {
				m.ExpectBegin().WillReturnError(errors.New("boom"))
			},
		},
		{
			name: "blocker query fails",
			setup: func(m sqlmock.Sqlmock) {
				m.ExpectBegin()
				m.ExpectQuery(`FROM teams t`).WillReturnError(errors.New("boom"))
				m.ExpectRollback()
			},
		},
		{
			name: "organization owner check fails",
			setup: func(m sqlmock.Sqlmock) {
				m.ExpectBegin()
				m.ExpectQuery(`FROM teams t`).
					WillReturnRows(sqlmock.NewRows([]string{"id", "name", "count"}))
				m.ExpectQuery(`FROM organizations o`).WillReturnError(errors.New("boom"))
				m.ExpectRollback()
			},
		},
		{
			name: "delete fails",
			setup: func(m sqlmock.Sqlmock) {
				m.ExpectBegin()
				m.ExpectQuery(`FROM teams t`).
					WillReturnRows(sqlmock.NewRows([]string{"id", "name", "count"}))
				expectNoOwnedOrganization(m)
				expectAdminUserUnlockEvents(m)
				expectNoDeletedTeams(m)
				m.ExpectExec(`DELETE FROM users`).WillReturnError(errors.New("boom"))
				m.ExpectRollback()
			},
		},
		{
			// An unlock event that cannot be written must not let the delete
			// go ahead and release the lock unrecorded.
			name: "recording the unlock events fails",
			setup: func(m sqlmock.Sqlmock) {
				m.ExpectBegin()
				m.ExpectQuery(`FROM teams t`).
					WillReturnRows(sqlmock.NewRows([]string{"id", "name", "count"}))
				expectNoOwnedOrganization(m)
				m.ExpectExec(`INSERT INTO resource_lock_events`).WillReturnError(errors.New("boom"))
				m.ExpectRollback()
			},
		},
		{
			name: "looking up the user's teams fails",
			setup: func(m sqlmock.Sqlmock) {
				m.ExpectBegin()
				m.ExpectQuery(`FROM teams t`).
					WillReturnRows(sqlmock.NewRows([]string{"id", "name", "count"}))
				expectNoOwnedOrganization(m)
				for range 3 {
					m.ExpectExec(`INSERT INTO resource_lock_events`).WillReturnResult(sqlmock.NewResult(0, 0))
				}
				m.ExpectQuery(`FROM teams WHERE owner_id`).WillReturnError(errors.New("boom"))
				m.ExpectRollback()
			},
		},
		{
			name: "commit fails",
			setup: func(m sqlmock.Sqlmock) {
				m.ExpectBegin()
				m.ExpectQuery(`FROM teams t`).
					WillReturnRows(sqlmock.NewRows([]string{"id", "name", "count"}))
				expectNoOwnedOrganization(m)
				expectAdminUserUnlockEvents(m)
				expectNoDeletedTeams(m)
				m.ExpectExec(`DELETE FROM users`).WillReturnResult(sqlmock.NewResult(0, 1))
				m.ExpectCommit().WillReturnError(errors.New("serialization failure"))
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			repo, mock, mockDB := newAdminRepoMock(t)
			defer func() {
				if closeErr := mockDB.Close(); closeErr != nil {
					t.Logf("failed to close mock DB: %v", closeErr)
				}
			}()

			tc.setup(mock)
			_, _, err := repo.DeleteUserIfUnblocked(context.Background(), "u1", nil)
			require.Error(t, err)
		})
	}
}

// TestAdminRepository_DeleteBlockerQuery_ScopesToSharedTeamsWithOthers pins the
// three conditions that define a blocker. Widening any of them would refuse safe
// deletes; narrowing any would permit destructive ones.
func TestAdminRepository_DeleteBlockerQuery_ScopesToSharedTeamsWithOthers(t *testing.T) {
	assert.Contains(t, adminUserDeleteBlockersQuery, "t.owner_id = $1",
		"only teams the target OWNS can block")
	assert.Contains(t, adminUserDeleteBlockersQuery, "t.is_personal = false",
		"a personal team is meant to cascade away with its user")
	assert.Contains(t, adminUserDeleteBlockersQuery, "member_counts.count > 1",
		"a shared team the user owns ALONE holds nobody else's data")
}

// TestAdminRepository_UpdateUserName covers the edit write.
func TestAdminRepository_UpdateUserName(t *testing.T) {
	tests := []struct {
		name    string
		result  driver.Result
		execErr error
		wantOK  bool
		wantErr bool
	}{
		{name: "updates", result: sqlmock.NewResult(0, 1), wantOK: true},
		{name: "no such user", result: sqlmock.NewResult(0, 0), wantOK: false},
		{name: "exec fails", execErr: errors.New("boom"), wantErr: true},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			repo, mock, mockDB := newAdminRepoMock(t)
			defer func() {
				if closeErr := mockDB.Close(); closeErr != nil {
					t.Logf("failed to close mock DB: %v", closeErr)
				}
			}()

			exp := mock.ExpectExec(`UPDATE users SET name = \$1, updated_at = NOW\(\) WHERE id = \$2`).
				WithArgs("Renamed", "u1")
			if tc.execErr != nil {
				exp.WillReturnError(tc.execErr)
			} else {
				exp.WillReturnResult(tc.result)
			}

			ok, err := repo.UpdateUserName(context.Background(), "u1", "Renamed")
			if tc.wantErr {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tc.wantOK, ok)
		})
	}
}

// TestAdminDeleteTxOptions_AreSerializable pins the isolation level the TOCTOU
// argument rests on. sqlmock ignores tx options, so without this a silent
// downgrade to the default would keep every test green while reopening the race
// where a member joins one of the target's shared teams between the blocker
// check and the delete — and gets their data destroyed.
func TestAdminDeleteTxOptions_AreSerializable(t *testing.T) {
	require.NotNil(t, adminDeleteTxOptions)
	assert.Equal(t, sql.LevelSerializable, adminDeleteTxOptions.Isolation)
	assert.False(t, adminDeleteTxOptions.ReadOnly, "the transaction must be able to DELETE")
}

// expectNoOwnedOrganization expects the only-owner check of a plain member.
func expectNoOwnedOrganization(mock sqlmock.Sqlmock) {
	mock.ExpectQuery(`FROM organizations o JOIN organization_members om .* FOR NO KEY UPDATE OF o, om`).
		WillReturnRows(sqlmock.NewRows([]string{"id", "role"}).AddRow("org", "member"))
}
