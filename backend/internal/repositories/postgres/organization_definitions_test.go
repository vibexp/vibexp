package postgres

import (
	"context"
	"database/sql"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/vibexp/vibexp/internal/models"
	"github.com/vibexp/vibexp/internal/repositories"
)

// The failure paths of the organization status and type repositories. What the
// statements do is covered against a real schema in
// organization_definitions_integration_test.go.

const orgLockPattern = `FROM organizations WHERE id = \$1 FOR NO KEY UPDATE`

func expectOrganizationLock(mock sqlmock.Sqlmock) {
	mock.ExpectQuery(orgLockPattern).WithArgs("org-1").
		WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow("org-1"))
}

func orgStatusRow(resourceType string) *sqlmock.Rows {
	return sqlmock.NewRows(teamStatusTestColumns).AddRow(
		"status-1", nil, "org-1", resourceType, "in-review", "In review", nil, teamStatusTestNow, teamStatusTestNow)
}

type orgDefinitionFailure struct {
	arrange func(mock sqlmock.Sqlmock)
	msg     string
}

func TestOrganizationStatusRepository_Failures(t *testing.T) {
	ctx := context.Background()
	const (
		insert = `INSERT INTO team_statuses \(organization_id`
		remove = `DELETE FROM team_statuses WHERE organization_id = \$1 AND id = \$2`
		rename = `UPDATE team_statuses SET name = \$3`
		usedBy = `SELECT t.name, count\(\*\) OVER \(\) FROM team_statuses s`
		locked = `SELECT count\(\*\) FROM artifacts WHERE locked_by IS NOT NULL`
		move   = `UPDATE artifacts SET status = \$4`
	)
	boom := errTeamStatusBoom
	none := func(mock sqlmock.Sqlmock) {
		mock.ExpectQuery(usedBy).WillReturnRows(sqlmock.NewRows([]string{"name", "count"}))
	}
	deleted := func(mock sqlmock.Sqlmock) {
		mock.ExpectBegin()
		expectOrganizationLock(mock)
		mock.ExpectQuery(remove).WillReturnRows(orgStatusRow("artifact"))
	}
	noneLocked := func(mock sqlmock.Sqlmock) {
		mock.ExpectQuery(locked).WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(0))
	}
	ops := map[string]struct {
		call  func(repo repositories.OrganizationStatusRepository) (bool, error)
		cases map[string]orgDefinitionFailure
	}{
		"create": {
			call: func(repo repositories.OrganizationStatusRepository) (bool, error) {
				status := &models.TeamStatus{OrganizationID: "org-1", ResourceType: "artifact", Slug: "in-review", Name: "In review"}
				err := repo.Create(ctx, status)
				return status.ID != "", err
			},
			cases: map[string]orgDefinitionFailure{
				"begin": {func(m sqlmock.Sqlmock) { m.ExpectBegin().WillReturnError(boom) }, "organization status create"},
				"lock": {func(m sqlmock.Sqlmock) {
					m.ExpectBegin()
					m.ExpectQuery(orgLockPattern).WillReturnError(boom)
					m.ExpectRollback()
				}, "organization"},
				"team lookup": {func(m sqlmock.Sqlmock) {
					m.ExpectBegin()
					expectOrganizationLock(m)
					m.ExpectQuery(usedBy).WillReturnError(boom)
					m.ExpectRollback()
				}, "team"},
				"insert": {func(m sqlmock.Sqlmock) {
					m.ExpectBegin()
					expectOrganizationLock(m)
					none(m)
					m.ExpectQuery(insert).WillReturnError(boom)
					m.ExpectRollback()
				}, "failed to create organization status"},
				"commit": {func(m sqlmock.Sqlmock) {
					m.ExpectBegin()
					expectOrganizationLock(m)
					none(m)
					m.ExpectQuery(insert).WillReturnRows(sqlmock.NewRows([]string{"id", "created_at", "updated_at"}).
						AddRow("status-1", teamStatusTestNow, teamStatusTestNow))
					m.ExpectCommit().WillReturnError(boom)
				}, "organization status create"},
			},
		},
		"rename": {
			call: func(repo repositories.OrganizationStatusRepository) (bool, error) {
				change, err := repo.UpdateName(ctx, "org-1", "status-1", "New")
				return change != (repositories.TeamStatusChange{}), err
			},
			cases: map[string]orgDefinitionFailure{
				"read": {func(m sqlmock.Sqlmock) {
					m.ExpectBegin()
					m.ExpectQuery(`SELECT name FROM team_statuses`).WillReturnError(boom)
					m.ExpectRollback()
				}, "failed to read organization status for rename"},
				"update": {func(m sqlmock.Sqlmock) {
					m.ExpectBegin()
					m.ExpectQuery(`SELECT name FROM team_statuses`).WillReturnRows(sqlmock.NewRows([]string{"name"}).AddRow("Old"))
					m.ExpectQuery(rename).WillReturnError(boom)
					m.ExpectRollback()
				}, "failed to rename organization status"},
			},
		},
		"delete": {
			call: func(repo repositories.OrganizationStatusRepository) (bool, error) {
				change, err := repo.DeleteAndReassign(ctx, "org-1", "status-1", "active")
				return change != (repositories.TeamStatusChange{}), err
			},
			cases: map[string]orgDefinitionFailure{
				"delete": {func(m sqlmock.Sqlmock) {
					m.ExpectBegin()
					expectOrganizationLock(m)
					m.ExpectQuery(remove).WillReturnError(boom)
					m.ExpectRollback()
				}, "failed to delete organization status"},
				"locked count": {func(m sqlmock.Sqlmock) {
					deleted(m)
					m.ExpectQuery(locked).WillReturnError(boom)
					m.ExpectRollback()
				}, "locked"},
				"preserve updated_at": {func(m sqlmock.Sqlmock) {
					deleted(m)
					noneLocked(m)
					m.ExpectExec(`SELECT set_config`).WillReturnError(boom)
					m.ExpectRollback()
				}, "failed to preserve updated_at"},
				"reassign": {func(m sqlmock.Sqlmock) {
					deleted(m)
					noneLocked(m)
					m.ExpectExec(`SELECT set_config`).WillReturnResult(sqlmock.NewResult(0, 0))
					m.ExpectExec(move).WillReturnError(boom)
					m.ExpectRollback()
				}, "failed to reassign artifact resources"},
			},
		},
		"get": {
			call: func(repo repositories.OrganizationStatusRepository) (bool, error) {
				got, err := repo.GetByID(ctx, "org-1", "status-1")
				return got != nil, err
			},
			cases: map[string]orgDefinitionFailure{"query": {func(m sqlmock.Sqlmock) {
				m.ExpectQuery(`FROM team_statuses WHERE organization_id = \$1 AND id = \$2`).WillReturnError(boom)
			}, "failed to get organization status"}},
		},
	}
	for op, tc := range ops {
		for name, failure := range tc.cases {
			t.Run(op+": "+name, func(t *testing.T) {
				db, mock, mockDB := newSquirrelMockRepo(t)
				defer closeMockDB(t, mockDB)
				failure.arrange(mock)
				reported, err := tc.call(NewOrganizationStatusRepository(db))
				assertTypeError(t, err, boom, failure.msg)
				assert.False(t, reported, "nothing is reported as written")
				assert.NoError(t, mock.ExpectationsWereMet())
			})
		}
	}

	t.Run("unknown resource type", func(t *testing.T) {
		db, mock, mockDB := newSquirrelMockRepo(t)
		defer closeMockDB(t, mockDB)
		repo := NewOrganizationStatusRepository(db)
		_, err := repo.UsageCounts(ctx, "org-1", "widget")
		require.ErrorIs(t, err, errTeamStatusResourceTypeUnknown)
		mock.ExpectBegin()
		expectOrganizationLock(mock)
		mock.ExpectQuery(remove).WillReturnRows(orgStatusRow("widget"))
		mock.ExpectRollback()
		_, err = repo.DeleteAndReassign(ctx, "org-1", "status-1", "active")
		require.ErrorIs(t, err, errTeamStatusResourceTypeUnknown)
		assert.NoError(t, mock.ExpectationsWereMet())
	})
}

func TestOrganizationTypeRepository_Failures(t *testing.T) {
	ctx := context.Background()
	const remove = `DELETE FROM types WHERE`
	deleted := func(m sqlmock.Sqlmock, resourceType string) {
		m.ExpectBegin()
		expectOrganizationLock(m)
		m.ExpectQuery(remove).WillReturnRows(sqlmock.NewRows(typeTestColumns).AddRow(
			"type-1", nil, "org-1", resourceType, "runbook", "Runbook", false, nil, typeTestNow, typeTestNow))
	}
	del := func(repo repositories.OrganizationTypeRepository) error {
		got, moved, err := repo.DeleteCustom(ctx, "org-1", "type-1", "general")
		if err != nil {
			assert.Nil(t, got)
			assert.Zero(t, moved)
		}
		return err
	}
	create := func(repo repositories.OrganizationTypeRepository) error {
		return repo.Create(ctx, &models.Type{OrganizationID: "org-1", ResourceType: "artifacts", Slug: "runbook", Name: "R"})
	}
	tests := map[string]struct {
		arrange func(m sqlmock.Sqlmock)
		call    func(repo repositories.OrganizationTypeRepository) error
		fails   bool
	}{
		"create: insert": {func(m sqlmock.Sqlmock) {
			m.ExpectBegin()
			expectOrganizationLock(m)
			m.MatchExpectationsInOrder(false)
			m.ExpectQuery(`SELECT EXISTS`).WillReturnRows(sqlmock.NewRows([]string{"e"}).AddRow(false))
			m.ExpectQuery(`FROM types .+ JOIN teams`).WillReturnRows(sqlmock.NewRows([]string{"name", "count"}))
			m.ExpectQuery(`INSERT INTO types`).WillReturnError(sql.ErrConnDone)
			m.ExpectRollback()
		}, create, true},
		"delete: delete": {func(m sqlmock.Sqlmock) {
			m.ExpectBegin()
			expectOrganizationLock(m)
			m.ExpectQuery(remove).WillReturnError(sql.ErrConnDone)
			m.ExpectRollback()
		}, del, true},
		"delete: locked count": {func(m sqlmock.Sqlmock) {
			deleted(m, "artifacts")
			m.ExpectQuery(`SELECT count\(\*\) FROM artifacts`).WillReturnError(sql.ErrConnDone)
			m.ExpectRollback()
		}, del, true},
		"delete: reassign": {func(m sqlmock.Sqlmock) {
			deleted(m, "artifacts")
			m.ExpectQuery(`SELECT count\(\*\) FROM artifacts`).WillReturnRows(sqlmock.NewRows([]string{"c"}).AddRow(0))
			m.ExpectExec(`UPDATE artifacts SET type`).WillReturnError(sql.ErrConnDone)
			m.ExpectRollback()
		}, del, true},
		"delete: a resource without types to move": {func(m sqlmock.Sqlmock) {
			deleted(m, "memories")
			m.ExpectCommit()
		}, del, false},
	}
	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			db, mock, mockDB := newSquirrelMockRepo(t)
			defer closeMockDB(t, mockDB)
			tc.arrange(mock)
			err := tc.call(NewOrganizationTypeRepository(db))
			if tc.fails {
				require.ErrorIs(t, err, sql.ErrConnDone)
			} else {
				require.NoError(t, err)
			}
			assert.NoError(t, mock.ExpectationsWereMet())
		})
	}
}
