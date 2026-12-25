package database

import (
	"context"
	"database/sql/driver"
	"errors"
	"testing"
	"time"

	"github.com/lib/pq"
	"github.com/lib/pq/pqerror"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/vibexp/vibexp/internal/config"
)

// The real driver is covered by TestServerConnection_SaysWhyAQueryWasCancelled
// in the repositories' integration suite. These tests pin the wrapper itself.

// fakeConn has every interface of lib/pq's connection. Calls that the embedded
// nil interface would serve are not made here.
type fakeConn struct {
	pqConn
	err  error
	stmt driver.Stmt
}

func (c fakeConn) QueryContext(context.Context, string, []driver.NamedValue) (driver.Rows, error) {
	return nil, c.err
}

func (c fakeConn) ExecContext(context.Context, string, []driver.NamedValue) (driver.Result, error) {
	return driver.RowsAffected(1), c.err
}

func (c fakeConn) PrepareContext(context.Context, string) (driver.Stmt, error) {
	return c.stmt, c.err
}

type fakeStmt struct {
	pqStmt
	err error
}

func (s fakeStmt) QueryContext(context.Context, []driver.NamedValue) (driver.Rows, error) {
	return nil, s.err
}

func (s fakeStmt) ExecContext(context.Context, []driver.NamedValue) (driver.Result, error) {
	return driver.RowsAffected(1), s.err
}

// plainStmt and plainConn have only what database/sql requires.
type plainStmt struct{ driver.Stmt }

type plainConn struct{ driver.Conn }

type fakeConnector struct {
	driver.Connector
	conn driver.Conn
	err  error
}

func (c fakeConnector) Connect(context.Context) (driver.Conn, error) { return c.conn, c.err }

func TestCancelReason_EveryCallNamesTheReason(t *testing.T) {
	canceled := &pq.Error{Code: pqerror.QueryCanceled}
	calls := map[string]func(ctx context.Context) error{
		"connect": func(ctx context.Context) error {
			_, err := cancelReasonConnector{fakeConnector{err: canceled}}.Connect(ctx)
			return err
		},
		"query": func(ctx context.Context) error {
			_, err := cancelReasonConn{fakeConn{err: canceled}}.QueryContext(ctx, "", nil)
			return err
		},
		"exec": func(ctx context.Context) error {
			_, err := cancelReasonConn{fakeConn{err: canceled}}.ExecContext(ctx, "", nil)
			return err
		},
		"prepare": func(ctx context.Context) error {
			_, err := cancelReasonConn{fakeConn{err: canceled}}.PrepareContext(ctx, "")
			return err
		},
		"statement query": func(ctx context.Context) error {
			_, err := cancelReasonStmt{fakeStmt{err: canceled}}.QueryContext(ctx, nil)
			return err
		},
		"statement exec": func(ctx context.Context) error {
			_, err := cancelReasonStmt{fakeStmt{err: canceled}}.ExecContext(ctx, nil)
			return err
		},
	}
	left, cancel := context.WithCancel(context.Background())
	cancel()
	late, cancelLate := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer cancelLate()

	for name, call := range calls {
		t.Run(name, func(t *testing.T) {
			var pgErr *pq.Error

			err := call(left)
			require.ErrorIs(t, err, context.Canceled)
			assert.ErrorAs(t, err, &pgErr)

			err = call(late)
			require.ErrorIs(t, err, context.DeadlineExceeded)
			assert.NotErrorIs(t, err, context.Canceled)

			// Cancelled by the database itself, for example by an administrator.
			assert.Equal(t, error(canceled), call(context.Background()))
		})
	}
}

func TestCancelReason_OtherErrorsAreUntouched(t *testing.T) {
	left, cancel := context.WithCancel(context.Background())
	cancel()
	for _, err := range []error{nil, errors.New("boom"), driver.ErrBadConn, &pq.Error{Code: pqerror.UniqueViolation}} {
		assert.Equal(t, err, withCancelReason(left, err))
	}
}

func TestCancelReason_WrapsWhatTheDriverReturns(t *testing.T) {
	ctx := context.Background()

	conn, err := cancelReasonConnector{fakeConnector{conn: fakeConn{stmt: fakeStmt{}}}}.Connect(ctx)
	require.NoError(t, err)
	wrapped, ok := conn.(cancelReasonConn)
	require.True(t, ok)
	stmt, err := wrapped.PrepareContext(ctx, "")
	require.NoError(t, err)
	assert.IsType(t, cancelReasonStmt{}, stmt)

	// A driver without the optional interfaces keeps its own types, so that
	// database/sql does not see abilities that are not there.
	conn, err = cancelReasonConnector{fakeConnector{conn: plainConn{}}}.Connect(ctx)
	require.NoError(t, err)
	assert.IsType(t, plainConn{}, conn)
	stmt, err = cancelReasonConn{fakeConn{stmt: plainStmt{}}}.PrepareContext(ctx, "")
	require.NoError(t, err)
	assert.IsType(t, plainStmt{}, stmt)
}

func TestNewConnection_RefusesAnInvalidDSN(t *testing.T) {
	_, err := NewConnection(&config.Config{Database: config.DatabaseConfig{
		Host: "127.0.0.1", Port: "1", User: "u", Password: "p", Name: "d", SSLMode: "nonsense",
	}})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "failed to open database connection")
}
