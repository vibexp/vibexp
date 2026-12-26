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
	mock.ExpectQuery(`FROM organization_members om .*om.user_id = \$1 AND om.removed_at IS NULL`).
		WithArgs("u1").
		WillReturnRows(sqlmock.NewRows([]string{"id", "name"}).
			AddRow("o1", "Acme"))

	detail, err := repo.GetUserDetail(context.Background(), "u1")
	require.NoError(t, err)
	require.NotNil(t, detail)
	assert.Equal(t, "u1", detail.ID)
	assert.Equal(t, "suspended", detail.Status, "status must be scanned, not left zero")
	require.NotNil(t, detail.EmailVerifiedAt, "email_verified_at must be scanned: root admin protection reads it (#1467)")
	assert.True(t, verifiedAt.Equal(*detail.EmailVerifiedAt))
	assert.Equal(t, []models.AdminUserOrganization{{ID: "o1", Name: "Acme"}}, detail.Organizations)
	require.NoError(t, mock.ExpectationsWereMet())
}

// An account in no organization has an empty list, never a nil one.
func TestAdminRepository_GetUserDetail_NoOrganization(t *testing.T) {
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
	mock.ExpectQuery(`FROM organization_members om`).WithArgs("u1").
		WillReturnRows(sqlmock.NewRows([]string{"id", "name"}))

	detail, err := repo.GetUserDetail(context.Background(), "u1")
	require.NoError(t, err)
	require.NotNil(t, detail.Organizations)
	assert.Empty(t, detail.Organizations)
}

// The lookup finds the id by the whole address, then reads the same detail.
func TestAdminRepository_GetUserDetailByEmail(t *testing.T) {
	t.Run("found", func(t *testing.T) {
		repo, mock, mockDB := newAdminRepoMock(t)
		defer func() {
			if closeErr := mockDB.Close(); closeErr != nil {
				t.Logf("failed to close mock DB: %v", closeErr)
			}
		}()

		mock.ExpectQuery(`SELECT id FROM users WHERE email = \$1`).WithArgs("a@example.com").
			WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow("u1"))
		mock.ExpectQuery(`FROM users u .*WHERE u.id = \$1`).WithArgs("u1").
			WillReturnRows(sqlmock.NewRows([]string{
				"id", "email", "name", "idp_provider", "status", "created_at", "email_verified_at",
				"has_password", "password_disabled", "identity_methods", "pending_setup",
			}).
				AddRow("u1", "a@example.com", "A", nil, "active", time.Now(), nil, true, false, "{}", false))
		mock.ExpectQuery(`FROM organization_members om`).WithArgs("u1").
			WillReturnRows(sqlmock.NewRows([]string{"id", "name"}).AddRow("o1", "Acme"))

		detail, err := repo.GetUserDetailByEmail(context.Background(), "a@example.com")
		require.NoError(t, err)
		require.NotNil(t, detail)
		assert.Equal(t, "u1", detail.ID)
		assert.Equal(t, []models.AdminUserOrganization{{ID: "o1", Name: "Acme"}}, detail.Organizations)
		require.NoError(t, mock.ExpectationsWereMet())
	})

	t.Run("no account has the address", func(t *testing.T) {
		repo, mock, mockDB := newAdminRepoMock(t)
		defer func() {
			if closeErr := mockDB.Close(); closeErr != nil {
				t.Logf("failed to close mock DB: %v", closeErr)
			}
		}()

		mock.ExpectQuery(`SELECT id FROM users WHERE email = \$1`).WithArgs("nobody@example.com").
			WillReturnError(sql.ErrNoRows)

		detail, err := repo.GetUserDetailByEmail(context.Background(), "nobody@example.com")
		require.NoError(t, err)
		assert.Nil(t, detail)
		require.NoError(t, mock.ExpectationsWereMet())
	})

	t.Run("query error", func(t *testing.T) {
		repo, mock, mockDB := newAdminRepoMock(t)
		defer func() {
			if closeErr := mockDB.Close(); closeErr != nil {
				t.Logf("failed to close mock DB: %v", closeErr)
			}
		}()

		mock.ExpectQuery(`SELECT id FROM users WHERE email = \$1`).WillReturnError(errors.New("boom"))

		_, err := repo.GetUserDetailByEmail(context.Background(), "a@example.com")
		require.ErrorContains(t, err, "boom")
	})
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

func TestAdminRepository_GetUserDetail_OrganizationsError(t *testing.T) {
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
	mock.ExpectQuery(`FROM organization_members om`).WithArgs("u1").WillReturnError(errors.New("boom"))

	_, err := repo.GetUserDetail(context.Background(), "u1")
	require.Error(t, err)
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

			exp := mock.ExpectExec(`UPDATE users SET status = \$1, updated_at = NOW\(\) WHERE id = \$2 AND status <> 'deleted'`).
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

// expectUserToDelete expects the locks and the blocker check of a user delete:
// an active user who is no organization's only owner and owns no shared team.
func expectUserToDelete(mock sqlmock.Sqlmock) {
	mock.ExpectBegin()
	expectNoOwnedOrganization(mock)
	mock.ExpectQuery(`SELECT status FROM users WHERE id = \$1 FOR UPDATE`).
		WillReturnRows(sqlmock.NewRows([]string{"status"}).AddRow(models.UserStatusActive))
	mock.ExpectQuery(`SELECT DISTINCT organization_id FROM teams`).
		WillReturnRows(sqlmock.NewRows([]string{"organization_id"}))
}

// Every failure must roll back rather than leave a half-ended account. What a
// delete does is covered by the integration tests.
func TestAdminRepository_DeleteUserIfUnblocked_Errors(t *testing.T) {
	boom := errors.New("boom")
	tests := map[string]func(sqlmock.Sqlmock){
		"begin fails": func(m sqlmock.Sqlmock) { m.ExpectBegin().WillReturnError(boom) },
		"locking the organizations fails": func(m sqlmock.Sqlmock) {
			m.ExpectBegin()
			m.ExpectExec(`SELECT 1 FROM organizations`).WillReturnError(boom)
			m.ExpectRollback()
		},
		"organization owner check fails": func(m sqlmock.Sqlmock) {
			m.ExpectBegin()
			expectAccountSurroundings(m)
			m.ExpectQuery(`FROM organizations o`).WillReturnError(boom)
			m.ExpectRollback()
		},
		"locking the user fails": func(m sqlmock.Sqlmock) {
			m.ExpectBegin()
			expectNoOwnedOrganization(m)
			m.ExpectQuery(`SELECT status FROM users`).WillReturnError(boom)
			m.ExpectRollback()
		},
		"locking the owned teams fails": func(m sqlmock.Sqlmock) {
			m.ExpectBegin()
			for _, lock := range []string{
				`SELECT 1 FROM organizations`, `SELECT 1 FROM teams`, `SELECT 1 FROM teams`, `LOCK TABLE instance_admins`,
				`SELECT 1 FROM organizations`,
			} {
				m.ExpectExec(lock).WillReturnResult(sqlmock.NewResult(0, 0))
			}
			m.ExpectExec(`SELECT 1 FROM teams WHERE owner_id = \$1 AND NOT is_personal`).WillReturnError(boom)
			m.ExpectRollback()
		},
		"listing the organizations of the owned teams fails": func(m sqlmock.Sqlmock) {
			m.ExpectBegin()
			expectNoOwnedOrganization(m)
			m.ExpectQuery(`SELECT status FROM users`).
				WillReturnRows(sqlmock.NewRows([]string{"status"}).AddRow(models.UserStatusActive))
			m.ExpectQuery(`SELECT DISTINCT organization_id FROM teams`).WillReturnError(boom)
			m.ExpectRollback()
		},
		"finding who takes the teams fails": func(m sqlmock.Sqlmock) {
			m.ExpectBegin()
			expectNoOwnedOrganization(m)
			m.ExpectQuery(`SELECT status FROM users`).
				WillReturnRows(sqlmock.NewRows([]string{"status"}).AddRow(models.UserStatusActive))
			m.ExpectQuery(`SELECT DISTINCT organization_id FROM teams`).
				WillReturnRows(sqlmock.NewRows([]string{"organization_id"}).AddRow("org"))
			m.ExpectQuery(`FROM organization_members om\s+JOIN users u`).WillReturnError(boom)
			m.ExpectRollback()
		},
		"passing the teams on fails": func(m sqlmock.Sqlmock) {
			m.ExpectBegin()
			expectNoOwnedOrganization(m)
			m.ExpectQuery(`SELECT status FROM users`).
				WillReturnRows(sqlmock.NewRows([]string{"status"}).AddRow(models.UserStatusActive))
			m.ExpectQuery(`SELECT DISTINCT organization_id FROM teams`).
				WillReturnRows(sqlmock.NewRows([]string{"organization_id"}).AddRow("org"))
			m.ExpectQuery(`FROM organization_members om\s+JOIN users u`).
				WithArgs("org", "u1", models.UserStatusActive).
				WillReturnRows(sqlmock.NewRows([]string{"user_id", "role"}).AddRow("u2", "admin").AddRow("u3", "owner"))
			m.ExpectQuery(`UPDATE teams SET owner_id = \$3`).
				WithArgs("org", "u1", "u3", models.TeamMemberRoleOwner).WillReturnError(boom)
			m.ExpectRollback()
		},
		// A lock must not be released unrecorded.
		"recording the unlock events fails": func(m sqlmock.Sqlmock) {
			expectUserToDelete(m)
			m.ExpectExec(`INSERT INTO resource_lock_events`).WillReturnError(boom)
			m.ExpectRollback()
		},
	}
	for name, setup := range tests {
		t.Run(name, func(t *testing.T) {
			repo, mock, mockDB := newAdminRepoMock(t)
			defer mockDB.Close() //nolint:errcheck
			setup(mock)

			_, _, err := repo.DeleteUserIfUnblocked(context.Background(), "u1", nil)

			require.ErrorIs(t, err, boom)
			require.NoError(t, mock.ExpectationsWereMet())
		})
	}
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

			exp := mock.ExpectExec(`UPDATE users SET name = \$1, updated_at = NOW\(\) WHERE id = \$2 AND status <> 'deleted'`).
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

// expectAccountSurroundings expects the locks taken before the user row.
// expectAccountSurroundings expects the locks taken before the user row: the
// account's surroundings, then the shared teams it owns with their
// organizations.
func expectAccountSurroundings(mock sqlmock.Sqlmock) {
	for _, lock := range []string{
		`SELECT 1 FROM organizations`, `SELECT 1 FROM teams`, `SELECT 1 FROM teams`, `LOCK TABLE instance_admins`,
		`SELECT 1 FROM organizations`, `SELECT 1 FROM teams WHERE owner_id = \$1 AND NOT is_personal`,
	} {
		mock.ExpectExec(lock).WillReturnResult(sqlmock.NewResult(0, 0))
	}
}

// expectNoOwnedOrganization expects the only-owner check of a plain member.
func expectNoOwnedOrganization(mock sqlmock.Sqlmock) {
	expectAccountSurroundings(mock)
	mock.ExpectQuery(`FROM organizations o JOIN organization_members om .* FOR NO KEY UPDATE OF o, om`).
		WillReturnRows(sqlmock.NewRows([]string{"id", "role"}).AddRow("org", "member"))
}
