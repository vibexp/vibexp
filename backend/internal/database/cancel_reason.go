package database

import (
	"context"
	"database/sql/driver"
	"errors"
	"fmt"

	"github.com/lib/pq"
	"github.com/lib/pq/pqerror"
)

// lib/pq reports a query it stopped because of its context as "canceling
// statement due to user request", whether the caller left or a deadline of ours
// passed. The types below add the context's own error, so that callers and the
// logs can tell the two apart (#1934). Everything else passes through.

// cancelReasonConnector wraps the lib/pq connector.
type cancelReasonConnector struct {
	driver.Connector
}

// Connect implements driver.Connector.
func (c cancelReasonConnector) Connect(ctx context.Context) (driver.Conn, error) {
	conn, err := c.Connector.Connect(ctx)
	if err != nil {
		return nil, withCancelReason(ctx, err)
	}
	full, ok := conn.(pqConn)
	if !ok {
		return conn, nil
	}
	return cancelReasonConn{full}, nil
}

// pqConn is every optional interface database/sql looks for that lib/pq's
// connection has. Embedding them all keeps the wrapper as capable as the
// original.
type pqConn interface {
	driver.Conn
	driver.ConnBeginTx
	driver.ConnPrepareContext
	driver.ExecerContext
	driver.NamedValueChecker
	driver.Pinger
	driver.QueryerContext
	driver.SessionResetter
	driver.Validator
}

type cancelReasonConn struct{ pqConn }

func (c cancelReasonConn) QueryContext(
	ctx context.Context, query string, args []driver.NamedValue,
) (driver.Rows, error) {
	rows, err := c.pqConn.QueryContext(ctx, query, args)
	return rows, withCancelReason(ctx, err)
}

func (c cancelReasonConn) ExecContext(
	ctx context.Context, query string, args []driver.NamedValue,
) (driver.Result, error) {
	result, err := c.pqConn.ExecContext(ctx, query, args)
	return result, withCancelReason(ctx, err)
}

func (c cancelReasonConn) PrepareContext(ctx context.Context, query string) (driver.Stmt, error) {
	stmt, err := c.pqConn.PrepareContext(ctx, query)
	if err != nil {
		return nil, withCancelReason(ctx, err)
	}
	if full, ok := stmt.(pqStmt); ok {
		return cancelReasonStmt{full}, nil
	}
	return stmt, nil
}

type pqStmt interface {
	driver.Stmt
	driver.StmtExecContext
	driver.StmtQueryContext
}

type cancelReasonStmt struct{ pqStmt }

func (s cancelReasonStmt) QueryContext(ctx context.Context, args []driver.NamedValue) (driver.Rows, error) {
	rows, err := s.pqStmt.QueryContext(ctx, args)
	return rows, withCancelReason(ctx, err)
}

func (s cancelReasonStmt) ExecContext(ctx context.Context, args []driver.NamedValue) (driver.Result, error) {
	result, err := s.pqStmt.ExecContext(ctx, args)
	return result, withCancelReason(ctx, err)
}

// withCancelReason adds the context's error to a query-canceled error. The
// PostgreSQL error stays in the chain.
func withCancelReason(ctx context.Context, err error) error {
	var pgErr *pq.Error
	if ctx.Err() == nil || !errors.As(err, &pgErr) || pgErr.Code != pqerror.QueryCanceled {
		return err
	}
	return fmt.Errorf("%w: %w", ctx.Err(), err)
}
