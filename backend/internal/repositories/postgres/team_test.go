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
	"github.com/vibexp/vibexp/internal/models"
	"github.com/vibexp/vibexp/internal/repositories"
)

func setupTeamTest(t *testing.T) (*TeamRepository, sqlmock.Sqlmock, *sql.DB) {
	mockDB, mock, err := sqlmock.New()
	require.NoError(t, err)

	db := &database.DB{DB: mockDB}
	repo := NewTeamRepository(db).(*TeamRepository)

	return repo, mock, mockDB
}

//nolint:funlen // table-driven test with multiple test cases
func TestTeamRepository_Create(t *testing.T) {
	repo, mock, mockDB := setupTeamTest(t)
	defer func() {
		if closeErr := mockDB.Close(); closeErr != nil {
			t.Logf("Failed to close mock DB: %v", closeErr)
		}
	}()

	ctx := context.Background()
	now := time.Now()

	tests := []struct {
		name      string
		team      *models.Team
		setupMock func()
		expectErr bool
	}{
		{
			name: "successful create",
			team: &models.Team{
				OrganizationID: "org-1",
				OwnerID:        "user-123",
				Name:           "Private Workspace",
				Slug:           "private-workspace",
				Description:    "Your personal workspace for individual projects and resources",
				IsPersonal:     true,
				CreatedAt:      now,
				UpdatedAt:      now,
			},
			setupMock: func() {
				rows := sqlmock.NewRows([]string{"id", "is_personal", "created_at", "updated_at"}).
					AddRow("team-123", true, now, now)

				mock.ExpectQuery(`INSERT INTO teams`).
					WithArgs(
						"org-1",
						"user-123",
						"Private Workspace",
						"private-workspace",
						"Your personal workspace for individual projects and resources",
						true, // is_personal
						sqlmock.AnyArg(),
						sqlmock.AnyArg(),
						models.TeamMemberRoleOwner,
					).
					WillReturnRows(rows)
			},
			expectErr: false,
		},
		{
			name: "database error",
			team: &models.Team{
				OrganizationID: "org-1",
				OwnerID:        "user-error",
				Name:           "Error Team",
				Slug:           "error-team",
				Description:    "Team that errors",
				IsPersonal:     false,
				CreatedAt:      now,
				UpdatedAt:      now,
			},
			setupMock: func() {
				mock.ExpectQuery(`INSERT INTO teams`).
					WithArgs("org-1", "user-error", "Error Team", "error-team", "Team that errors", false,
						sqlmock.AnyArg(), sqlmock.AnyArg(), models.TeamMemberRoleOwner).
					WillReturnError(sql.ErrConnDone)
			},
			expectErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tt.setupMock()

			err := repo.Create(ctx, tt.team)

			if tt.expectErr {
				assert.Error(t, err)
			} else {
				assert.NoError(t, err)
				assert.NotEmpty(t, tt.team.ID)
			}

			assert.NoError(t, mock.ExpectationsWereMet())
		})
	}
}

//nolint:funlen // table-driven test with multiple test cases
func TestTeamRepository_GetByID(t *testing.T) {
	repo, mock, mockDB := setupTeamTest(t)
	defer func() {
		if closeErr := mockDB.Close(); closeErr != nil {
			t.Logf("Failed to close mock DB: %v", closeErr)
		}
	}()

	ctx := context.Background()
	now := time.Now()

	tests := []struct {
		name       string
		teamID     string
		setupMock  func()
		expectErr  bool
		expectNil  bool
		validateFn func(*testing.T, *models.Team)
	}{
		{
			name:   "successful retrieval",
			teamID: "team-123",
			setupMock: func() {
				rows := sqlmock.NewRows([]string{
					"id", "organization_id", "owner_id", "name", "slug", "description", "is_personal", "created_at", "updated_at",
				}).AddRow(
					"team-123",
					"org-1",
					"user-123",
					"Private Workspace",
					"private-workspace",
					"Your personal workspace for individual projects and resources",
					true,
					now,
					now,
				)

				mock.ExpectQuery(`SELECT id, organization_id, owner_id, name, slug, description, is_personal, created_at, updated_at`).
					WithArgs("team-123").
					WillReturnRows(rows)
			},
			expectErr: false,
			expectNil: false,
			validateFn: func(t *testing.T, team *models.Team) {
				assert.Equal(t, "team-123", team.ID)
				assert.Equal(t, "user-123", team.OwnerID)
				assert.Equal(t, "Private Workspace", team.Name)
				assert.Equal(t, "private-workspace", team.Slug)
				assert.Equal(t, "Your personal workspace for individual projects and resources", team.Description)
				assert.True(t, team.IsPersonal)
			},
		},
		{
			name:   "not found returns error",
			teamID: "team-notfound",
			setupMock: func() {
				mock.ExpectQuery(`SELECT id, organization_id, owner_id, name, slug, description, is_personal, created_at, updated_at`).
					WithArgs("team-notfound").
					WillReturnError(sql.ErrNoRows)
			},
			expectErr: true,
			expectNil: true,
		},
		{
			name:   "database error",
			teamID: "team-error",
			setupMock: func() {
				mock.ExpectQuery(`SELECT id, organization_id, owner_id, name, slug, description, is_personal, created_at, updated_at`).
					WithArgs("team-error").
					WillReturnError(sql.ErrConnDone)
			},
			expectErr: true,
			expectNil: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tt.setupMock()

			result, err := repo.GetByID(ctx, tt.teamID)

			if tt.expectErr {
				assert.Error(t, err)
			} else {
				assert.NoError(t, err)
			}

			if tt.expectNil {
				assert.Nil(t, result)
			} else if tt.validateFn != nil {
				tt.validateFn(t, result)
			}

			assert.NoError(t, mock.ExpectationsWereMet())
		})
	}
}

//nolint:funlen // table-driven test with multiple test cases
func TestTeamRepository_GetByOwnerID(t *testing.T) {
	repo, mock, mockDB := setupTeamTest(t)
	defer func() {
		if closeErr := mockDB.Close(); closeErr != nil {
			t.Logf("Failed to close mock DB: %v", closeErr)
		}
	}()

	ctx := context.Background()
	now := time.Now()

	tests := []struct {
		name       string
		ownerID    string
		setupMock  func()
		expectErr  bool
		expectNil  bool
		validateFn func(*testing.T, *models.Team)
	}{
		{
			name:    "successful retrieval",
			ownerID: "user-123",
			setupMock: func() {
				rows := sqlmock.NewRows([]string{
					"id", "organization_id", "owner_id", "name", "slug", "description", "is_personal", "created_at", "updated_at",
				}).AddRow(
					"team-123",
					"org-1",
					"user-123",
					"Private Workspace",
					"private-workspace",
					"Your personal workspace for individual projects and resources",
					true,
					now,
					now,
				)

				mock.ExpectQuery(`SELECT id, organization_id, owner_id, name, slug, description, is_personal, created_at, updated_at`).
					WithArgs("user-123").
					WillReturnRows(rows)
			},
			expectErr: false,
			expectNil: false,
			validateFn: func(t *testing.T, team *models.Team) {
				assert.Equal(t, "team-123", team.ID)
				assert.Equal(t, "user-123", team.OwnerID)
				assert.Equal(t, "Private Workspace", team.Name)
			},
		},
		{
			name:    "not found returns error",
			ownerID: "user-notfound",
			setupMock: func() {
				mock.ExpectQuery(`SELECT id, organization_id, owner_id, name, slug, description, is_personal, created_at, updated_at`).
					WithArgs("user-notfound").
					WillReturnError(sql.ErrNoRows)
			},
			expectErr: true,
			expectNil: true,
		},
		{
			name:    "database error",
			ownerID: "user-error",
			setupMock: func() {
				mock.ExpectQuery(`SELECT id, organization_id, owner_id, name, slug, description, is_personal, created_at, updated_at`).
					WithArgs("user-error").
					WillReturnError(sql.ErrConnDone)
			},
			expectErr: true,
			expectNil: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tt.setupMock()

			result, err := repo.GetByOwnerID(ctx, tt.ownerID)

			if tt.expectErr {
				assert.Error(t, err)
			} else {
				assert.NoError(t, err)
			}

			if tt.expectNil {
				assert.Nil(t, result)
			} else if tt.validateFn != nil {
				tt.validateFn(t, result)
			}

			assert.NoError(t, mock.ExpectationsWereMet())
		})
	}
}

//nolint:funlen // table-driven test with multiple test cases
func TestTeamRepository_GetByOwnerAndSlug(t *testing.T) {
	repo, mock, mockDB := setupTeamTest(t)
	defer func() {
		if closeErr := mockDB.Close(); closeErr != nil {
			t.Logf("Failed to close mock DB: %v", closeErr)
		}
	}()

	ctx := context.Background()
	now := time.Now()

	tests := []struct {
		name       string
		ownerID    string
		slug       string
		setupMock  func()
		expectErr  bool
		expectNil  bool
		validateFn func(*testing.T, *models.Team)
	}{
		{
			name:    "successful retrieval",
			ownerID: "user-123",
			slug:    "private-workspace",
			setupMock: func() {
				rows := sqlmock.NewRows([]string{
					"id", "organization_id", "owner_id", "name", "slug", "description", "is_personal", "created_at", "updated_at",
				}).AddRow(
					"team-123",
					"org-1",
					"user-123",
					"Private Workspace",
					"private-workspace",
					"Your personal workspace for individual projects and resources",
					true,
					now,
					now,
				)

				mock.ExpectQuery(`SELECT id, organization_id, owner_id, name, slug, description, is_personal, created_at, updated_at`).
					WithArgs("user-123", "private-workspace").
					WillReturnRows(rows)
			},
			expectErr: false,
			expectNil: false,
			validateFn: func(t *testing.T, team *models.Team) {
				assert.Equal(t, "team-123", team.ID)
				assert.Equal(t, "user-123", team.OwnerID)
				assert.Equal(t, "Private Workspace", team.Name)
				assert.Equal(t, "private-workspace", team.Slug)
			},
		},
		{
			name:    "not found returns error",
			ownerID: "user-123",
			slug:    "nonexistent",
			setupMock: func() {
				mock.ExpectQuery(`SELECT id, organization_id, owner_id, name, slug, description, is_personal, created_at, updated_at`).
					WithArgs("user-123", "nonexistent").
					WillReturnError(sql.ErrNoRows)
			},
			expectErr: true,
			expectNil: true,
		},
		{
			name:    "database error",
			ownerID: "user-error",
			slug:    "error-slug",
			setupMock: func() {
				mock.ExpectQuery(`SELECT id, organization_id, owner_id, name, slug, description, is_personal, created_at, updated_at`).
					WithArgs("user-error", "error-slug").
					WillReturnError(sql.ErrConnDone)
			},
			expectErr: true,
			expectNil: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tt.setupMock()

			result, err := repo.GetByOwnerAndSlug(ctx, tt.ownerID, tt.slug)

			if tt.expectErr {
				assert.Error(t, err)
			} else {
				assert.NoError(t, err)
			}

			if tt.expectNil {
				assert.Nil(t, result)
			} else if tt.validateFn != nil {
				tt.validateFn(t, result)
			}

			assert.NoError(t, mock.ExpectationsWereMet())
		})
	}
}

//nolint:funlen // table-driven test with multiple test cases
func TestTeamRepository_CountByOwnerID(t *testing.T) {
	repo, mock, mockDB := setupTeamTest(t)
	defer func() {
		if closeErr := mockDB.Close(); closeErr != nil {
			t.Logf("Failed to close mock DB: %v", closeErr)
		}
	}()

	ctx := context.Background()

	tests := []struct {
		name        string
		ownerID     string
		setupMock   func()
		expectedCnt int
		expectErr   bool
	}{
		{
			name:    "successful count with teams",
			ownerID: "user-123",
			setupMock: func() {
				rows := sqlmock.NewRows([]string{"count"}).
					AddRow(3)
				mock.ExpectQuery("SELECT COUNT\\(\\*\\) FROM teams WHERE owner_id = \\$1").
					WithArgs("user-123").
					WillReturnRows(rows)
			},
			expectedCnt: 3,
			expectErr:   false,
		},
		{
			name:    "successful count with zero teams",
			ownerID: "user-456",
			setupMock: func() {
				rows := sqlmock.NewRows([]string{"count"}).
					AddRow(0)
				mock.ExpectQuery("SELECT COUNT\\(\\*\\) FROM teams WHERE owner_id = \\$1").
					WithArgs("user-456").
					WillReturnRows(rows)
			},
			expectedCnt: 0,
			expectErr:   false,
		},
		{
			name:    "database error",
			ownerID: "user-789",
			setupMock: func() {
				mock.ExpectQuery("SELECT COUNT\\(\\*\\) FROM teams WHERE owner_id = \\$1").
					WithArgs("user-789").
					WillReturnError(sql.ErrConnDone)
			},
			expectedCnt: 0,
			expectErr:   true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tt.setupMock()

			count, err := repo.CountByOwnerID(ctx, tt.ownerID)

			if tt.expectErr {
				assert.Error(t, err)
			} else {
				assert.NoError(t, err)
				assert.Equal(t, tt.expectedCnt, count)
			}

			assert.NoError(t, mock.ExpectationsWereMet())
		})
	}
}

//nolint:funlen // table-driven test with multiple test cases
func TestTeamRepository_Update(t *testing.T) {
	repo, mock, mockDB := setupTeamTest(t)
	defer func() {
		if closeErr := mockDB.Close(); closeErr != nil {
			t.Logf("Failed to close mock DB: %v", closeErr)
		}
	}()

	ctx := context.Background()
	now := time.Now()

	tests := []struct {
		name      string
		team      *models.Team
		setupMock func()
		expectErr bool
	}{
		{
			name: "successful update",
			team: &models.Team{
				ID:          "team-123",
				OwnerID:     "user-123",
				Name:        "Updated Team",
				Slug:        "updated-team",
				Description: "Updated description",
				UpdatedAt:   now,
			},
			setupMock: func() {
				rows := sqlmock.NewRows([]string{"updated_at"}).AddRow(now)

				mock.ExpectQuery(`UPDATE teams SET`).
					WithArgs(
						"Updated Team",
						"updated-team",
						"Updated description",
						sqlmock.AnyArg(),
						"team-123",
						"user-123",
					).
					WillReturnRows(rows)
			},
			expectErr: false,
		},
		{
			name: "team not found",
			team: &models.Team{
				ID:          "team-notfound",
				OwnerID:     "user-123",
				Name:        "Nonexistent",
				Slug:        "nonexistent",
				Description: "Does not exist",
				UpdatedAt:   now,
			},
			setupMock: func() {
				mock.ExpectQuery(`UPDATE teams SET`).
					WithArgs(
						sqlmock.AnyArg(),
						sqlmock.AnyArg(),
						sqlmock.AnyArg(),
						sqlmock.AnyArg(),
						"team-notfound",
						"user-123",
					).
					WillReturnError(sql.ErrNoRows)
			},
			expectErr: true,
		},
		{
			name: "database error",
			team: &models.Team{
				ID:          "team-error",
				OwnerID:     "user-123",
				Name:        "Error Team",
				Slug:        "error-team",
				Description: "Will cause error",
				UpdatedAt:   now,
			},
			setupMock: func() {
				mock.ExpectQuery(`UPDATE teams SET`).
					WithArgs(
						sqlmock.AnyArg(),
						sqlmock.AnyArg(),
						sqlmock.AnyArg(),
						sqlmock.AnyArg(),
						"team-error",
						"user-123",
					).
					WillReturnError(sql.ErrConnDone)
			},
			expectErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tt.setupMock()

			err := repo.Update(ctx, tt.team)

			if tt.expectErr {
				assert.Error(t, err)
			} else {
				assert.NoError(t, err)
			}

			assert.NoError(t, mock.ExpectationsWereMet())
		})
	}
}

//nolint:funlen // table-driven test with multiple test cases
func TestTeamRepository_Delete(t *testing.T) {
	repo, mock, mockDB := setupTeamTest(t)
	defer func() {
		if closeErr := mockDB.Close(); closeErr != nil {
			t.Logf("Failed to close mock DB: %v", closeErr)
		}
	}()

	ctx := context.Background()

	tests := []struct {
		name      string
		ownerID   string
		teamID    string
		setupMock func()
		expectErr bool
	}{
		{
			name:    "successful delete",
			ownerID: "user-123",
			teamID:  "team-123",
			setupMock: func() {
				mock.ExpectExec(`DELETE FROM teams WHERE id`).
					WithArgs("team-123", "user-123").
					WillReturnResult(sqlmock.NewResult(0, 1))
			},
			expectErr: false,
		},
		{
			name:    "team not found",
			ownerID: "user-123",
			teamID:  "team-notfound",
			setupMock: func() {
				mock.ExpectExec(`DELETE FROM teams WHERE id`).
					WithArgs("team-notfound", "user-123").
					WillReturnResult(sqlmock.NewResult(0, 0))
			},
			expectErr: true,
		},
		{
			name:    "database error",
			ownerID: "user-123",
			teamID:  "team-error",
			setupMock: func() {
				mock.ExpectExec(`DELETE FROM teams WHERE id`).
					WithArgs("team-error", "user-123").
					WillReturnError(sql.ErrConnDone)
			},
			expectErr: true,
		},
		{
			name:    "rows affected error",
			ownerID: "user-123",
			teamID:  "team-rowserr",
			setupMock: func() {
				mock.ExpectExec(`DELETE FROM teams WHERE id`).
					WithArgs("team-rowserr", "user-123").
					WillReturnResult(sqlmock.NewErrorResult(sql.ErrConnDone))
			},
			expectErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tt.setupMock()

			err := repo.Delete(ctx, tt.ownerID, tt.teamID)

			if tt.expectErr {
				assert.Error(t, err)
			} else {
				assert.NoError(t, err)
			}

			assert.NoError(t, mock.ExpectationsWereMet())
		})
	}
}

//nolint:funlen // table-driven test with multiple test cases
func TestTeamRepository_ListByOwnerID(t *testing.T) {
	repo, mock, mockDB := setupTeamTest(t)
	defer func() {
		if closeErr := mockDB.Close(); closeErr != nil {
			t.Logf("Failed to close mock DB: %v", closeErr)
		}
	}()

	ctx := context.Background()
	now := time.Now()

	tests := []struct {
		name        string
		ownerID     string
		limit       int
		offset      int
		setupMock   func()
		expectErr   bool
		expectCount int
		expectTotal int
	}{
		{
			name:    "successful list with teams",
			ownerID: "user-123",
			limit:   10,
			offset:  0,
			setupMock: func() {
				// Count query
				countRows := sqlmock.NewRows([]string{"count"}).AddRow(2)
				mock.ExpectQuery(`SELECT COUNT\(\*\) FROM teams WHERE owner_id`).
					WithArgs("user-123").
					WillReturnRows(countRows)

				// List query
				rows := sqlmock.NewRows([]string{
					"id", "organization_id", "owner_id", "name", "slug", "description", "is_personal", "created_at", "updated_at",
				}).AddRow(
					"team-1", "org-1", "user-123", "Team 1", "team-1", "Description 1", false, now, now,
				).AddRow(
					"team-2", "org-1", "user-123", "Team 2", "team-2", "Description 2", true, now, now,
				)

				mock.ExpectQuery(`SELECT .+ FROM teams WHERE owner_id`).
					WithArgs("user-123", 10, 0).
					WillReturnRows(rows)
			},
			expectErr:   false,
			expectCount: 2,
			expectTotal: 2,
		},
		{
			name:    "empty list",
			ownerID: "user-empty",
			limit:   10,
			offset:  0,
			setupMock: func() {
				countRows := sqlmock.NewRows([]string{"count"}).AddRow(0)
				mock.ExpectQuery(`SELECT COUNT\(\*\) FROM teams WHERE owner_id`).
					WithArgs("user-empty").
					WillReturnRows(countRows)

				rows := sqlmock.NewRows([]string{
					"id", "organization_id", "owner_id", "name", "slug", "description", "is_personal", "created_at", "updated_at",
				})

				mock.ExpectQuery(`SELECT .+ FROM teams WHERE owner_id`).
					WithArgs("user-empty", 10, 0).
					WillReturnRows(rows)
			},
			expectErr:   false,
			expectCount: 0,
			expectTotal: 0,
		},
		{
			name:    "count query error",
			ownerID: "user-error",
			limit:   10,
			offset:  0,
			setupMock: func() {
				mock.ExpectQuery(`SELECT COUNT\(\*\) FROM teams WHERE owner_id`).
					WithArgs("user-error").
					WillReturnError(sql.ErrConnDone)
			},
			expectErr:   true,
			expectCount: 0,
			expectTotal: 0,
		},
		{
			name:    "list query error",
			ownerID: "user-listerror",
			limit:   10,
			offset:  0,
			setupMock: func() {
				countRows := sqlmock.NewRows([]string{"count"}).AddRow(2)
				mock.ExpectQuery(`SELECT COUNT\(\*\) FROM teams WHERE owner_id`).
					WithArgs("user-listerror").
					WillReturnRows(countRows)

				mock.ExpectQuery(`SELECT .+ FROM teams WHERE owner_id`).
					WithArgs("user-listerror", 10, 0).
					WillReturnError(sql.ErrConnDone)
			},
			expectErr:   true,
			expectCount: 0,
			expectTotal: 0,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tt.setupMock()

			teams, total, err := repo.ListByOwnerID(ctx, tt.ownerID, tt.limit, tt.offset)

			if tt.expectErr {
				assert.Error(t, err)
			} else {
				assert.NoError(t, err)
				assert.Len(t, teams, tt.expectCount)
				assert.Equal(t, tt.expectTotal, total)
			}

			assert.NoError(t, mock.ExpectationsWereMet())
		})
	}
}

//nolint:funlen // table-driven test with multiple test cases
func TestTeamRepository_ListByUserID(t *testing.T) {
	repo, mock, mockDB := setupTeamTest(t)
	defer func() {
		if closeErr := mockDB.Close(); closeErr != nil {
			t.Logf("Failed to close mock DB: %v", closeErr)
		}
	}()

	ctx := context.Background()
	now := time.Now()

	tests := []struct {
		name        string
		userID      string
		limit       int
		offset      int
		setupMock   func()
		expectErr   bool
		expectCount int
		expectTotal int
	}{
		{
			name:   "successful list - includes owned and member teams",
			userID: "user-123",
			limit:  10,
			offset: 0,
			setupMock: func() {
				// Count query - uses EXISTS subquery, no DISTINCT needed
				countRows := sqlmock.NewRows([]string{"count"}).AddRow(3)
				mock.ExpectQuery(`SELECT COUNT\(\*\)\s+FROM teams t\s+WHERE t.owner_id = \$1\s+OR EXISTS`).
					WithArgs("user-123").
					WillReturnRows(countRows)

				// List query - uses EXISTS subquery, no DISTINCT needed
				rows := sqlmock.NewRows([]string{
					"id", "organization_id", "owner_id", "name", "slug", "description", "is_personal", "created_at", "updated_at",
				}).AddRow(
					"team-1", "org-1", "user-123", "Owned Team", "owned-team", "Team owned by user", true, now, now,
				).AddRow(
					"team-2", "org-1", "user-456", "Member Team 1", "member-team-1", "Team where user is member", false, now, now,
				).AddRow(
					"team-3", "org-1", "user-789", "Member Team 2", "member-team-2", "Another team", false, now, now,
				)

				mock.ExpectQuery(`SELECT t.id, t.organization_id, t.owner_id, t.name, t.slug`).
					WithArgs("user-123", 10, 0).
					WillReturnRows(rows)
			},
			expectErr:   false,
			expectCount: 3,
			expectTotal: 3,
		},
		{
			name:   "empty list",
			userID: "user-empty",
			limit:  10,
			offset: 0,
			setupMock: func() {
				countRows := sqlmock.NewRows([]string{"count"}).AddRow(0)
				mock.ExpectQuery(`SELECT COUNT\(\*\)\s+FROM teams t\s+WHERE t.owner_id = \$1\s+OR EXISTS`).
					WithArgs("user-empty").
					WillReturnRows(countRows)

				rows := sqlmock.NewRows([]string{
					"id", "organization_id", "owner_id", "name", "slug", "description", "is_personal", "created_at", "updated_at",
				})

				mock.ExpectQuery(`SELECT t.id, t.organization_id, t.owner_id, t.name, t.slug`).
					WithArgs("user-empty", 10, 0).
					WillReturnRows(rows)
			},
			expectErr:   false,
			expectCount: 0,
			expectTotal: 0,
		},
		{
			name:   "count query error",
			userID: "user-error",
			limit:  10,
			offset: 0,
			setupMock: func() {
				mock.ExpectQuery(`SELECT COUNT\(\*\)\s+FROM teams t\s+WHERE t.owner_id = \$1\s+OR EXISTS`).
					WithArgs("user-error").
					WillReturnError(sql.ErrConnDone)
			},
			expectErr:   true,
			expectCount: 0,
			expectTotal: 0,
		},
		{
			name:   "list query error",
			userID: "user-listerror",
			limit:  10,
			offset: 0,
			setupMock: func() {
				countRows := sqlmock.NewRows([]string{"count"}).AddRow(2)
				mock.ExpectQuery(`SELECT COUNT\(\*\)\s+FROM teams t\s+WHERE t.owner_id = \$1\s+OR EXISTS`).
					WithArgs("user-listerror").
					WillReturnRows(countRows)

				mock.ExpectQuery(`SELECT t.id, t.organization_id, t.owner_id, t.name, t.slug`).
					WithArgs("user-listerror", 10, 0).
					WillReturnError(sql.ErrConnDone)
			},
			expectErr:   true,
			expectCount: 0,
			expectTotal: 0,
		},
		{
			name:   "pagination - page 2",
			userID: "user-123",
			limit:  10,
			offset: 10,
			setupMock: func() {
				countRows := sqlmock.NewRows([]string{"count"}).AddRow(15)
				mock.ExpectQuery(`SELECT COUNT\(\*\)\s+FROM teams t\s+WHERE t.owner_id = \$1\s+OR EXISTS`).
					WithArgs("user-123").
					WillReturnRows(countRows)

				rows := sqlmock.NewRows([]string{
					"id", "organization_id", "owner_id", "name", "slug", "description", "is_personal", "created_at", "updated_at",
				}).AddRow(
					"team-11", "org-1", "user-123", "Team 11", "team-11", "Description", false, now, now,
				)

				mock.ExpectQuery(`SELECT t.id, t.organization_id, t.owner_id, t.name, t.slug`).
					WithArgs("user-123", 10, 10).
					WillReturnRows(rows)
			},
			expectErr:   false,
			expectCount: 1,
			expectTotal: 15,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tt.setupMock()

			teams, total, err := repo.ListByUserID(ctx, tt.userID, tt.limit, tt.offset)

			if tt.expectErr {
				assert.Error(t, err)
			} else {
				assert.NoError(t, err)
				assert.Len(t, teams, tt.expectCount)
				assert.Equal(t, tt.expectTotal, total)
			}

			assert.NoError(t, mock.ExpectationsWereMet())
		})
	}
}

// TestTeamRepository_ResolveByIdentifier covers the single-query team resolution
// behind every team-scoped MCP call (#812). The regex pins the two properties the
// query cannot be allowed to lose: the `::text` cast on t.id (without it the
// statement fails against real Postgres for every identifier — see
// team_resolve_integration_test.go) and the owner-OR-member predicate that makes
// a successful match prove membership.
func TestTeamRepository_ResolveByIdentifier(t *testing.T) {
	repo, mock, mockDB := setupTeamTest(t)
	defer func() {
		if closeErr := mockDB.Close(); closeErr != nil {
			t.Logf("Failed to close mock DB: %v", closeErr)
		}
	}()

	ctx := context.Background()
	now := time.Now()

	// A real UUID, not a "team-123" placeholder: the identifier's SHAPE now decides
	// whether $3 binds, so the fixture has to be parseable for the id arm to bind.
	const teamUUID = "550e8400-e29b-41d4-a716-446655440000"

	const queryRe = `SELECT t.id, t.organization_id, t.owner_id, t.name, t.slug, t.description, t.is_personal, t.created_at, t.updated_at\s+` +
		`FROM teams t\s+WHERE \(\(\$3::uuid IS NOT NULL AND t.id = \$3::uuid\) OR t.slug = \$2\)\s+` +
		`AND \(t.owner_id = \$1\s+OR EXISTS`

	teamRow := func() *sqlmock.Rows {
		return sqlmock.NewRows([]string{
			"id", "organization_id", "owner_id", "name", "slug", "description", "is_personal", "created_at", "updated_at",
		}).AddRow(teamUUID, "org-1", "user-123", "Acme Team", "acme-team", "desc", false, now, now)
	}

	tests := []struct {
		name       string
		identifier string
		setupMock  func()
		expectErr  error
	}{
		{
			name:       "resolves by UUID",
			identifier: teamUUID,
			setupMock: func() {
				// A UUID identifier binds $3, so the id arm is live and indexable.
				mock.ExpectQuery(queryRe).WithArgs("user-123", teamUUID, teamUUID).WillReturnRows(teamRow())
			},
		},
		{
			name:       "resolves by slug",
			identifier: "acme-team",
			setupMock: func() {
				// A slug binds $3 as NULL, which prunes the id arm entirely.
				mock.ExpectQuery(queryRe).WithArgs("user-123", "acme-team", nil).WillReturnRows(teamRow())
			},
		},
		{
			name:       "no match maps to ErrTeamNotFound",
			identifier: "not-mine",
			setupMock: func() {
				mock.ExpectQuery(queryRe).WithArgs("user-123", "not-mine", nil).WillReturnError(sql.ErrNoRows)
			},
			expectErr: repositories.ErrTeamNotFound,
		},
		{
			name:       "database error is propagated, not masked as not-found",
			identifier: teamUUID,
			setupMock: func() {
				mock.ExpectQuery(queryRe).WithArgs("user-123", teamUUID, teamUUID).WillReturnError(sql.ErrConnDone)
			},
			expectErr: sql.ErrConnDone,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tt.setupMock()

			result, err := repo.ResolveByIdentifier(ctx, "user-123", tt.identifier)

			if tt.expectErr != nil {
				require.ErrorIs(t, err, tt.expectErr)
				assert.Nil(t, result)
			} else {
				require.NoError(t, err)
				require.NotNil(t, result)
				assert.Equal(t, teamUUID, result.ID, "both identifier forms resolve to the canonical UUID")
				assert.Equal(t, "acme-team", result.Slug)
				assert.Equal(t, "user-123", result.OwnerID)
			}

			assert.NoError(t, mock.ExpectationsWereMet())
		})
	}
}

// TestUUIDOrNil pins which identifier shapes bind the uuid arm and in what form.
// The canonical-form conversion is the point: uuid.Parse is more permissive than
// Postgres's uuid input, so binding the caller's string directly would make an
// unusual-but-valid identifier fail as 22P02 instead of resolving.
func TestUUIDOrNil(t *testing.T) {
	const canonical = "550e8400-e29b-41d4-a716-446655440000"

	tests := []struct {
		name       string
		identifier string
		want       interface{}
	}{
		{"canonical uuid binds as itself", canonical, canonical},
		{"urn form binds canonically (Postgres rejects the urn prefix)", "urn:uuid:" + canonical, canonical},
		{"braced form binds canonically", "{" + canonical + "}", canonical},
		{"hyphenless form binds canonically", "550e8400e29b41d4a716446655440000", canonical},
		{"slug binds nil so the planner prunes the id arm", "acme-team", nil},
		{"empty binds nil", "", nil},
		{"uuid-ish but invalid binds nil", "550e8400-e29b-41d4-a716-44665544000", nil},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, uuidOrNil(tt.identifier))
		})
	}
}

// TestTeamRepository_SearchTeams covers the repository half of the ladder: the
// blank-query short-circuit, the scan into TeamSearchResult, and error
// propagation. Which rows Postgres actually returns is proven against a real
// server in team_project_search_integration_test.go.
func TestTeamRepository_SearchTeams(t *testing.T) {
	ctx := context.Background()
	now := time.Now()

	t.Run("blank query short-circuits without touching the database", func(t *testing.T) {
		repo, mock, mockDB := setupTeamTest(t)
		defer func() {
			if closeErr := mockDB.Close(); closeErr != nil {
				t.Logf("Failed to close mock DB: %v", closeErr)
			}
		}()

		results, err := repo.SearchTeams(ctx, "user-1", "   ", 10)

		require.NoError(t, err)
		assert.Empty(t, results)
		// No ExpectBegin: a blank search must not even open a transaction.
		assert.NoError(t, mock.ExpectationsWereMet())
	})

	t.Run("scans matches with their score", func(t *testing.T) {
		repo, mock, mockDB := setupTeamTest(t)
		defer func() {
			if closeErr := mockDB.Close(); closeErr != nil {
				t.Logf("Failed to close mock DB: %v", closeErr)
			}
		}()

		mock.ExpectBegin()
		mock.ExpectExec(`set_config`).WillReturnResult(sqlmock.NewResult(0, 0))
		mock.ExpectQuery(`SELECT t.id`).WillReturnRows(sqlmock.NewRows([]string{
			"id", "organization_id", "owner_id", "name", "slug", "description", "is_personal", "created_at", "updated_at", "score",
		}).AddRow("team-1", "org-1", "user-1", "Acme", "acme", "desc", false, now, now, 1.0))
		mock.ExpectRollback()

		results, err := repo.SearchTeams(ctx, "user-1", "acme", 10)

		require.NoError(t, err)
		require.Len(t, results, 1)
		assert.Equal(t, "team-1", results[0].ID)
		assert.Equal(t, "Acme", results[0].Name)
		assert.InDelta(t, 1.0, results[0].Score, 0.0001)
		assert.NoError(t, mock.ExpectationsWereMet())
	})

	t.Run("no match returns an empty slice, never nil", func(t *testing.T) {
		repo, mock, mockDB := setupTeamTest(t)
		defer func() {
			if closeErr := mockDB.Close(); closeErr != nil {
				t.Logf("Failed to close mock DB: %v", closeErr)
			}
		}()

		mock.ExpectBegin()
		mock.ExpectExec(`set_config`).WillReturnResult(sqlmock.NewResult(0, 0))
		for i := 0; i < 4; i++ {
			mock.ExpectQuery(`SELECT t.id`).WillReturnRows(sqlmock.NewRows([]string{"id", "score"}))
		}
		mock.ExpectRollback()

		results, err := repo.SearchTeams(ctx, "user-1", "nothing", 10)

		require.NoError(t, err)
		assert.NotNil(t, results, "callers marshal this straight to JSON; nil would serialize as null")
		assert.Empty(t, results)
	})

	t.Run("a malformed row surfaces as an error", func(t *testing.T) {
		repo, mock, mockDB := setupTeamTest(t)
		defer func() {
			if closeErr := mockDB.Close(); closeErr != nil {
				t.Logf("Failed to close mock DB: %v", closeErr)
			}
		}()

		mock.ExpectBegin()
		mock.ExpectExec(`set_config`).WillReturnResult(sqlmock.NewResult(0, 0))
		mock.ExpectQuery(`SELECT t.id`).WillReturnRows(
			sqlmock.NewRows([]string{"id", "score"}).AddRow("team-1", 1.0))
		mock.ExpectRollback()

		results, err := repo.SearchTeams(ctx, "user-1", "acme", 10)

		require.Error(t, err)
		assert.Contains(t, err.Error(), "scan team search result")
		assert.Nil(t, results)
	})
}

// TestTeamRepository_GetNamesByIDs pins the batched source-team name lookup the
// settings audit read path (#832) uses. sqlmock pins the SQL shape and the
// argument list; that unknown ids are simply absent from the map — the deleted
// source team the audit log is designed to outlive — is proved here and again
// against real Postgres in TestIntegrationTeam_GetNamesByIDs.
func TestTeamRepository_GetNamesByIDs(t *testing.T) {
	ctx := context.Background()

	t.Run("empty ids short-circuits without querying", func(t *testing.T) {
		repo, mock, mockDB := setupTeamTest(t)
		defer closeMockDB(t, mockDB)

		got, err := repo.GetNamesByIDs(ctx, nil)
		require.NoError(t, err)
		assert.Equal(t, map[string]string{}, got)
		assert.NoError(t, mock.ExpectationsWereMet())
	})

	t.Run("returns id to name map", func(t *testing.T) {
		repo, mock, mockDB := setupTeamTest(t)
		defer closeMockDB(t, mockDB)

		mock.ExpectQuery(`SELECT id, name FROM teams WHERE id IN \(\$1, \$2\)`).
			WithArgs("team-1", "team-2").
			WillReturnRows(sqlmock.NewRows([]string{"id", "name"}).
				AddRow("team-1", "Platform").AddRow("team-2", "Research"))

		got, err := repo.GetNamesByIDs(ctx, []string{"team-1", "team-2"})
		require.NoError(t, err)
		assert.Equal(t, map[string]string{"team-1": "Platform", "team-2": "Research"}, got)
		assert.NoError(t, mock.ExpectationsWereMet())
	})

	t.Run("an id with no row is omitted rather than erroring", func(t *testing.T) {
		repo, mock, mockDB := setupTeamTest(t)
		defer closeMockDB(t, mockDB)

		mock.ExpectQuery(`SELECT id, name FROM teams WHERE id IN \(\$1, \$2\)`).
			WithArgs("team-1", "deleted-team").
			WillReturnRows(sqlmock.NewRows([]string{"id", "name"}).
				AddRow("team-1", "Platform"))

		got, err := repo.GetNamesByIDs(ctx, []string{"team-1", "deleted-team"})
		require.NoError(t, err)
		assert.Equal(t, map[string]string{"team-1": "Platform"}, got)
		assert.NotContains(t, got, "deleted-team")
	})

	t.Run("query error is wrapped", func(t *testing.T) {
		repo, mock, mockDB := setupTeamTest(t)
		defer closeMockDB(t, mockDB)

		mock.ExpectQuery(`SELECT id, name FROM teams WHERE id IN \(\$1\)`).
			WithArgs("team-1").
			WillReturnError(sql.ErrConnDone)

		got, err := repo.GetNamesByIDs(ctx, []string{"team-1"})
		require.Error(t, err)
		assert.Contains(t, err.Error(), "get team names by ids")
		assert.Nil(t, got)
	})

	t.Run("scan error is wrapped", func(t *testing.T) {
		repo, mock, mockDB := setupTeamTest(t)
		defer closeMockDB(t, mockDB)

		mock.ExpectQuery(`SELECT id, name FROM teams WHERE id IN \(\$1\)`).
			WithArgs("team-1").
			WillReturnRows(sqlmock.NewRows([]string{"id", "name", "extra"}).
				AddRow("team-1", "Platform", "unexpected"))

		got, err := repo.GetNamesByIDs(ctx, []string{"team-1"})
		require.Error(t, err)
		assert.Contains(t, err.Error(), "scan team name row")
		assert.Nil(t, got)
	})

	t.Run("row iteration error is wrapped", func(t *testing.T) {
		repo, mock, mockDB := setupTeamTest(t)
		defer closeMockDB(t, mockDB)

		mock.ExpectQuery(`SELECT id, name FROM teams WHERE id IN \(\$1\)`).
			WithArgs("team-1").
			WillReturnRows(sqlmock.NewRows([]string{"id", "name"}).
				AddRow("team-1", "Platform").
				RowError(0, sql.ErrConnDone))

		got, err := repo.GetNamesByIDs(ctx, []string{"team-1"})
		require.Error(t, err)
		assert.Contains(t, err.Error(), "iterate team name rows")
		assert.Nil(t, got)
	})
}
