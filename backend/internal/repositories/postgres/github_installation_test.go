package postgres

import (
	"context"
	"database/sql"
	"log/slog"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/lib/pq"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/vibexp/vibexp/internal/models"
	"github.com/vibexp/vibexp/internal/repositories"
)

// newGitHubInstallationMockRepo wires the repository under test to a sqlmock
// connection. GitHubInstallationRepository holds a raw *sql.DB (not the
// database.DB wrapper), so the mock connection goes straight into the
// constructor.
func newGitHubInstallationMockRepo(t *testing.T) (repositories.GitHubInstallationRepository, sqlmock.Sqlmock, *sql.DB) {
	t.Helper()
	mockDB, mock, err := sqlmock.New()
	require.NoError(t, err)
	return NewGitHubInstallationRepository(mockDB, slog.New(slog.DiscardHandler)), mock, mockDB
}

// githubInstallationColumns mirrors the 14-column projection scanned by
// GetByTeamID and GetByInstallationID.
var githubInstallationColumns = []string{
	"id", "team_id", "organization_id", "app_config_id", "installation_id", "account_login", "account_type", "target_type",
	"encrypted_access_token", "token_expires_at", "permissions", "events", "suspended_at",
	"created_at", "updated_at",
}

// sampleGitHubInstallation is the fixture shared by the sqlmock tests; the
// permissions map round-trips as JSON and the events slice through pq.Array.
func sampleGitHubInstallation() *models.GitHubInstallation {
	return &models.GitHubInstallation{
		ID:                   "8c6f2c1e-0b0a-4a1e-9f7d-1c2d3e4f5a6b",
		TeamID:               "team-1",
		AppConfigID:          "cfg-1",
		InstallationID:       4242,
		AccountLogin:         "octo-org",
		AccountType:          "Organization",
		TargetType:           "organization",
		EncryptedAccessToken: "enc-token",
		TokenExpiresAt:       time.Date(2026, 7, 1, 12, 0, 0, 0, time.UTC),
		Permissions:          map[string]interface{}{"contents": "read", "metadata": "read"},
		Events:               []string{"push", "pull_request"},
	}
}

// unmarshalablePermissions cannot be serialized by encoding/json, forcing the
// marshal-error path before any SQL is issued.
func unmarshalablePermissions() map[string]interface{} {
	return map[string]interface{}{"bad": make(chan int)}
}

func TestGitHubInstallationRepository_Create(t *testing.T) {
	now := time.Date(2026, 7, 2, 8, 30, 0, 0, time.UTC)

	t.Run("success writes DB-assigned timestamps back onto the struct", func(t *testing.T) {
		repo, mock, mockDB := newGitHubInstallationMockRepo(t)
		defer closeMockDB(t, mockDB)

		inst := sampleGitHubInstallation()
		mock.ExpectQuery(`INSERT INTO github_installations`).
			WithArgs(
				inst.ID, inst.TeamID, inst.AppConfigID, inst.InstallationID, inst.AccountLogin,
				inst.AccountType, inst.TargetType, inst.EncryptedAccessToken, inst.TokenExpiresAt,
				[]byte(`{"contents":"read","metadata":"read"}`), pq.Array(inst.Events), nil, "",
			).
			WillReturnRows(sqlmock.NewRows([]string{"created_at", "updated_at"}).
				AddRow(now, now.Add(time.Minute)))

		require.NoError(t, repo.Create(context.Background(), inst))
		assert.Equal(t, now, inst.CreatedAt)
		assert.Equal(t, now.Add(time.Minute), inst.UpdatedAt)
		assert.NoError(t, mock.ExpectationsWereMet())
	})

	t.Run("driver error is wrapped", func(t *testing.T) {
		repo, mock, mockDB := newGitHubInstallationMockRepo(t)
		defer closeMockDB(t, mockDB)

		mock.ExpectQuery(`INSERT INTO github_installations`).WillReturnError(sql.ErrConnDone)

		err := repo.Create(context.Background(), sampleGitHubInstallation())
		require.Error(t, err)
		assert.ErrorIs(t, err, sql.ErrConnDone)
		assert.Contains(t, err.Error(), "failed to create GitHub installation")
		assert.NoError(t, mock.ExpectationsWereMet())
	})

	t.Run("unmarshalable permissions fail before hitting the DB", func(t *testing.T) {
		repo, mock, mockDB := newGitHubInstallationMockRepo(t)
		defer closeMockDB(t, mockDB)

		inst := sampleGitHubInstallation()
		inst.Permissions = unmarshalablePermissions()

		err := repo.Create(context.Background(), inst)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "failed to marshal permissions")
		assert.NoError(t, mock.ExpectationsWereMet(), "no query must reach the DB")
	})
}

// Fixed timestamps shared by the Get scenarios and their assertions.
var (
	githubInstallationTestNow     = time.Date(2026, 7, 2, 8, 30, 0, 0, time.UTC)
	githubInstallationTestExpires = time.Date(2026, 7, 1, 12, 0, 0, 0, time.UTC)
)

func githubInstallationHappyRows() *sqlmock.Rows {
	return sqlmock.NewRows(githubInstallationColumns).AddRow(
		"inst-1", "team-1", "", "cfg-1", int64(4242), "octo-org", "Organization", "organization",
		"enc-token", githubInstallationTestExpires, []byte(`{"contents":"read"}`), []byte(`{push,pull_request}`),
		nil, githubInstallationTestNow, githubInstallationTestNow,
	)
}

func githubInstallationBadPermissionsRows() *sqlmock.Rows {
	return sqlmock.NewRows(githubInstallationColumns).AddRow(
		"inst-1", "team-1", "", "cfg-1", int64(4242), "octo-org", "Organization", "organization",
		"enc-token", githubInstallationTestExpires, []byte(`{not json`), []byte(`{push}`),
		nil, githubInstallationTestNow, githubInstallationTestNow,
	)
}

type githubInstallationGetMethod struct {
	name    string
	pattern string
	arg     interface{}
	call    func(repo repositories.GitHubInstallationRepository) (*models.GitHubInstallation, error)
}

type githubInstallationGetScenario struct {
	name     string
	rows     func() *sqlmock.Rows
	queryErr error
	wantIs   error
	wantSub  string
	wantOK   bool
}

// assertGitHubInstallationError asserts the sentinel and/or message fragment an
// installation-repo call must return; both zero values mean "no error expected".
func assertGitHubInstallationError(t *testing.T, err, wantIs error, wantSub string) {
	t.Helper()
	if wantIs == nil && wantSub == "" {
		require.NoError(t, err)
		return
	}
	require.Error(t, err)
	if wantIs != nil {
		assert.ErrorIs(t, err, wantIs)
	}
	if wantSub != "" {
		assert.Contains(t, err.Error(), wantSub)
	}
}

// assertHappyGitHubInstallation pins the full field mapping of the fixture row.
func assertHappyGitHubInstallation(t *testing.T, got *models.GitHubInstallation) {
	t.Helper()
	assert.Equal(t, "inst-1", got.ID)
	assert.Equal(t, "team-1", got.TeamID)
	assert.Equal(t, "cfg-1", got.AppConfigID)
	assert.Equal(t, int64(4242), got.InstallationID)
	assert.Equal(t, "octo-org", got.AccountLogin)
	assert.Equal(t, "Organization", got.AccountType)
	assert.Equal(t, "organization", got.TargetType)
	assert.Equal(t, "enc-token", got.EncryptedAccessToken)
	assert.Equal(t, githubInstallationTestExpires, got.TokenExpiresAt)
	assert.Equal(t, map[string]interface{}{"contents": "read"}, got.Permissions)
	assert.Equal(t, []string{"push", "pull_request"}, got.Events)
	assert.Nil(t, got.SuspendedAt)
}

func runGitHubInstallationGetScenario(t *testing.T, m githubInstallationGetMethod, sc githubInstallationGetScenario) {
	t.Helper()
	repo, mock, mockDB := newGitHubInstallationMockRepo(t)
	defer closeMockDB(t, mockDB)

	exp := mock.ExpectQuery(m.pattern).WithArgs(m.arg)
	if sc.queryErr != nil {
		exp.WillReturnError(sc.queryErr)
	} else {
		exp.WillReturnRows(sc.rows())
	}

	got, err := m.call(repo)
	if sc.wantOK {
		require.NoError(t, err)
		assertHappyGitHubInstallation(t, got)
	} else {
		assert.Nil(t, got)
		assertGitHubInstallationError(t, err, sc.wantIs, sc.wantSub)
	}
	assert.NoError(t, mock.ExpectationsWereMet())
}

func TestGitHubInstallationRepository_Get(t *testing.T) {
	methods := []githubInstallationGetMethod{
		{
			name:    "GetByTeamID",
			pattern: `FROM github_installations\s+WHERE team_id = \$1`,
			arg:     "team-1",
			call: func(repo repositories.GitHubInstallationRepository) (*models.GitHubInstallation, error) {
				return repo.GetByTeamID(context.Background(), "team-1")
			},
		},
		{
			name:    "GetByInstallationID",
			pattern: `FROM github_installations\s+WHERE installation_id = \$1`,
			arg:     int64(4242),
			call: func(repo repositories.GitHubInstallationRepository) (*models.GitHubInstallation, error) {
				return repo.GetByInstallationID(context.Background(), 4242)
			},
		},
	}

	scenarios := []githubInstallationGetScenario{
		{name: "happy path round-trips permissions JSON and events array", rows: githubInstallationHappyRows, wantOK: true},
		{name: "no rows maps to the not-found sentinel", queryErr: sql.ErrNoRows, wantIs: repositories.ErrGitHubInstallationNotFound},
		{name: "driver error is wrapped", queryErr: sql.ErrConnDone, wantIs: sql.ErrConnDone, wantSub: "failed to get GitHub installation"},
		{name: "invalid permissions JSON fails unmarshal", rows: githubInstallationBadPermissionsRows, wantSub: "failed to unmarshal permissions"},
	}

	for _, m := range methods {
		for _, sc := range scenarios {
			t.Run(m.name+"/"+sc.name, func(t *testing.T) {
				runGitHubInstallationGetScenario(t, m, sc)
			})
		}
	}
}

func TestGitHubInstallationRepository_Update(t *testing.T) {
	cases := []struct {
		name        string
		permissions map[string]interface{}
		setupMock   func(mock sqlmock.Sqlmock, inst *models.GitHubInstallation)
		wantIs      error
		wantSub     string
	}{
		{
			name: "success with matching args",
			setupMock: func(mock sqlmock.Sqlmock, inst *models.GitHubInstallation) {
				mock.ExpectExec(`UPDATE github_installations`).
					WithArgs(
						inst.AppConfigID, inst.InstallationID, inst.AccountLogin, inst.AccountType,
						inst.TargetType, inst.EncryptedAccessToken, inst.TokenExpiresAt,
						[]byte(`{"contents":"read","metadata":"read"}`), pq.Array(inst.Events),
						nil, inst.ID,
					).
					WillReturnResult(sqlmock.NewResult(0, 1))
			},
		},
		{
			name: "zero rows affected maps to the not-found sentinel",
			setupMock: func(mock sqlmock.Sqlmock, _ *models.GitHubInstallation) {
				mock.ExpectExec(`UPDATE github_installations`).WillReturnResult(sqlmock.NewResult(0, 0))
			},
			wantIs: repositories.ErrGitHubInstallationNotFound,
		},
		{
			name: "driver error is wrapped",
			setupMock: func(mock sqlmock.Sqlmock, _ *models.GitHubInstallation) {
				mock.ExpectExec(`UPDATE github_installations`).WillReturnError(sql.ErrConnDone)
			},
			wantIs:  sql.ErrConnDone,
			wantSub: "failed to update GitHub installation",
		},
		{
			name: "rows-affected error is wrapped",
			setupMock: func(mock sqlmock.Sqlmock, _ *models.GitHubInstallation) {
				mock.ExpectExec(`UPDATE github_installations`).
					WillReturnResult(sqlmock.NewErrorResult(sql.ErrConnDone))
			},
			wantIs:  sql.ErrConnDone,
			wantSub: "failed to get rows affected",
		},
		{
			name:        "unmarshalable permissions fail before hitting the DB",
			permissions: unmarshalablePermissions(),
			setupMock:   func(_ sqlmock.Sqlmock, _ *models.GitHubInstallation) {},
			wantSub:     "failed to marshal permissions",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			repo, mock, mockDB := newGitHubInstallationMockRepo(t)
			defer closeMockDB(t, mockDB)

			inst := sampleGitHubInstallation()
			if tc.permissions != nil {
				inst.Permissions = tc.permissions
			}
			tc.setupMock(mock, inst)

			err := repo.Update(context.Background(), inst)
			assertGitHubInstallationError(t, err, tc.wantIs, tc.wantSub)
			assert.NoError(t, mock.ExpectationsWereMet())
		})
	}
}

func TestGitHubInstallationRepository_Delete(t *testing.T) {
	deletePattern := `DELETE FROM github_installations WHERE id = \$1 AND installation_id = \$2`

	cases := []struct {
		name      string
		setupMock func(mock sqlmock.Sqlmock)
		wantIs    error
		wantSub   string
	}{
		{
			name: "success",
			setupMock: func(mock sqlmock.Sqlmock) {
				mock.ExpectExec(deletePattern).WithArgs("inst-1", int64(4242)).
					WillReturnResult(sqlmock.NewResult(0, 1))
			},
		},
		{
			name: "zero rows affected maps to the not-found sentinel",
			setupMock: func(mock sqlmock.Sqlmock) {
				mock.ExpectExec(deletePattern).WithArgs("inst-1", int64(4242)).
					WillReturnResult(sqlmock.NewResult(0, 0))
			},
			wantIs: repositories.ErrGitHubInstallationNotFound,
		},
		{
			name: "driver error is wrapped",
			setupMock: func(mock sqlmock.Sqlmock) {
				mock.ExpectExec(deletePattern).WithArgs("inst-1", int64(4242)).WillReturnError(sql.ErrConnDone)
			},
			wantIs:  sql.ErrConnDone,
			wantSub: "failed to delete GitHub installation",
		},
		{
			name: "rows-affected error is wrapped",
			setupMock: func(mock sqlmock.Sqlmock) {
				mock.ExpectExec(deletePattern).WithArgs("inst-1", int64(4242)).
					WillReturnResult(sqlmock.NewErrorResult(sql.ErrConnDone))
			},
			wantIs:  sql.ErrConnDone,
			wantSub: "failed to get rows affected",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			repo, mock, mockDB := newGitHubInstallationMockRepo(t)
			defer closeMockDB(t, mockDB)

			tc.setupMock(mock)

			err := repo.Delete(context.Background(), "inst-1", 4242)
			assertGitHubInstallationError(t, err, tc.wantIs, tc.wantSub)
			assert.NoError(t, mock.ExpectationsWereMet())
		})
	}
}

// TestGitHubInstallationRepository_GetByAppConfigAndInstallationID covers the
// App-scoped read that webhook dispatch depends on: the App id must be bound
// into the query, or a delivery could resolve another team's installation.
func TestGitHubInstallationRepository_GetByAppConfigAndInstallationID(t *testing.T) {
	t.Run("found", func(t *testing.T) {
		repo, mock, mockDB := newGitHubInstallationMockRepo(t)
		defer func() {
			if closeErr := mockDB.Close(); closeErr != nil {
				t.Logf("Failed to close mock DB: %v", closeErr)
			}
		}()

		mock.ExpectQuery(`FROM github_installations\s+WHERE app_config_id = \$1 AND installation_id = \$2`).
			WithArgs("cfg-1", int64(4242)).
			WillReturnRows(githubInstallationHappyRows())

		got, err := repo.GetByAppConfigAndInstallationID(context.Background(), "cfg-1", 4242)
		require.NoError(t, err)
		assertHappyGitHubInstallation(t, got)
		require.NoError(t, mock.ExpectationsWereMet())
	})

	t.Run("wrong app config yields not-found", func(t *testing.T) {
		repo, mock, mockDB := newGitHubInstallationMockRepo(t)
		defer func() {
			if closeErr := mockDB.Close(); closeErr != nil {
				t.Logf("Failed to close mock DB: %v", closeErr)
			}
		}()

		mock.ExpectQuery(`FROM github_installations`).
			WithArgs("cfg-someone-else", int64(4242)).
			WillReturnError(sql.ErrNoRows)

		_, err := repo.GetByAppConfigAndInstallationID(context.Background(), "cfg-someone-else", 4242)
		assert.ErrorIs(t, err, repositories.ErrGitHubInstallationNotFound)
		require.NoError(t, mock.ExpectationsWereMet())
	})
}

func TestGitHubInstallationProjectionsMatch(t *testing.T) {
	assert.Contains(t, getInstallationByOrganizationQuery, "SELECT "+githubInstallationColumnList+"\n")
}
