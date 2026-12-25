//go:build integration

package postgres

import (
	"context"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/lib/pq"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/vibexp/vibexp/internal/config"
	"github.com/vibexp/vibexp/internal/database"
)

// openServerPool opens the test database the way the server does.
func openServerPool(t *testing.T) *database.DB {
	t.Helper()
	dsn := os.Getenv("POSTGRES_TEST_DSN")
	if dsn == "" {
		dsn = defaultTestDSN
	}
	u, err := url.Parse(dsn)
	require.NoError(t, err)
	password, _ := u.User.Password()
	db, err := database.NewConnection(&config.Config{Database: config.DatabaseConfig{
		Host: u.Hostname(), Port: u.Port(), User: u.User.Username(), Password: password,
		Name: strings.TrimPrefix(u.Path, "/"), SSLMode: "disable",
	}})
	require.NoError(t, err)
	t.Cleanup(func() { assert.NoError(t, db.Close()) })
	return db
}

// lib/pq words both cases the same; the server's connection tells them apart
// (#1934).
func TestServerConnection_SaysWhyAQueryWasCancelled(t *testing.T) {
	db := openServerPool(t)
	queries := map[string]func(ctx context.Context) error{
		"query": func(ctx context.Context) error {
			var s string
			return db.QueryRowContext(ctx, `SELECT pg_sleep(5)::text WHERE $1 = 1`, 1).Scan(&s)
		},
		"exec": func(ctx context.Context) error {
			_, err := db.ExecContext(ctx, `SELECT pg_sleep(5)`)
			return err
		},
		"prepared": func(ctx context.Context) error {
			stmt, err := db.Prepare(`SELECT pg_sleep($1)`)
			require.NoError(t, err)
			defer func() { assert.NoError(t, stmt.Close()) }()
			_, err = stmt.ExecContext(ctx, 5)
			return err
		},
		"in a transaction": func(ctx context.Context) error {
			tx, err := db.BeginTx(context.Background(), nil)
			require.NoError(t, err)
			defer func() {
				// lib/pq gives up the connection of a cancelled query.
				if rollbackErr := tx.Rollback(); rollbackErr != nil {
					t.Logf("rollback: %v", rollbackErr)
				}
			}()
			_, err = tx.ExecContext(ctx, `SELECT pg_sleep(5)`)
			return err
		},
	}
	for name, run := range queries {
		t.Run(name, func(t *testing.T) {
			left, cancel := context.WithCancel(context.Background())
			time.AfterFunc(150*time.Millisecond, cancel)
			err := run(left)
			require.ErrorIs(t, err, context.Canceled)
			assert.NotErrorIs(t, err, context.DeadlineExceeded)
			var pgErr *pq.Error
			assert.ErrorAs(t, err, &pgErr, "the database's own error stays available")

			late, cancelLate := context.WithTimeout(context.Background(), 150*time.Millisecond)
			defer cancelLate()
			err = run(late)
			require.ErrorIs(t, err, context.DeadlineExceeded)
			assert.NotErrorIs(t, err, context.Canceled)
			assert.NotContains(t, err.Error(), context.Canceled.Error())
		})
	}

	// The pool still works, and other database errors are untouched.
	_, err := db.ExecContext(context.Background(), `SELECT 1/0`)
	var pgErr *pq.Error
	require.ErrorAs(t, err, &pgErr)
	assert.Equal(t, "22012", string(pgErr.Code))
}
