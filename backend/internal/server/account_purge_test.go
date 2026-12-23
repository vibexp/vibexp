package server

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/vibexp/vibexp/internal/logging/logtest"
	"github.com/vibexp/vibexp/internal/services"
)

// accountPurgeCounter is an AccountPurger whose Purge counts its calls.
type accountPurgeCounter struct {
	calls    atomic.Int32
	retired  int
	skipped  bool
	err      error
	deadline atomic.Bool
}

func (p *accountPurgeCounter) Purge(ctx context.Context) (int, int, bool, error) {
	p.calls.Add(1)
	if _, ok := ctx.Deadline(); ok {
		p.deadline.Store(true)
	}
	return p.retired, 0, p.skipped, p.err
}

func newAccountPurgeServer(t *testing.T, purger services.AccountPurger) (*Server, *logtest.Recorder) {
	t.Helper()
	container := newMockAuthContainer(t)
	container.accountPurge = purger
	srv := createTestAuthServer(container)
	logger, logs := logtest.New()
	srv.logger = logger
	return srv, logs
}

// The purge runs at once, then on every tick, each run bounded by a timeout,
// and its goroutine ends with the server's context.
func TestAccountPurge_RunsUntilTheServerStops(t *testing.T) {
	purger := &accountPurgeCounter{retired: 2}
	srv, logs := newAccountPurgeServer(t, purger)
	ctx, cancel := context.WithCancel(context.Background())
	stopped := make(chan struct{})

	go func() {
		srv.runAccountPurge(ctx, 5*time.Millisecond)
		close(stopped)
	}()

	require.Eventually(t, func() bool { return purger.calls.Load() >= 3 }, 5*time.Second, time.Millisecond)
	cancel()
	select {
	case <-stopped:
	case <-time.After(5 * time.Second):
		t.Fatal("the purge did not stop with the server's context")
	}
	assert.True(t, purger.deadline.Load(), "each run is bounded by accountPurgeTimeout")
	require.NotNil(t, logs.LastEntry())
	assert.Contains(t, logs.LastEntry().Message, "Retired the accounts without an organization")
	assert.EqualValues(t, 2, logs.LastEntry().Data["retired"])
}

// The server starts the purge itself.
func TestServerStartsTheAccountPurge(t *testing.T) {
	purger := &accountPurgeCounter{}
	srv, _ := newAccountPurgeServer(t, purger)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	require.NoError(t, srv.startBackgroundWork(ctx))

	require.Eventually(t, func() bool { return purger.calls.Load() >= 1 }, 5*time.Second, time.Millisecond)
}

// A failed purge is logged and the loop carries on; a skipped one is not
// reported as a purge.
func TestAccountPurge_FailuresAndSkips(t *testing.T) {
	failing := &accountPurgeCounter{err: errors.New("connection refused")}
	srv, logs := newAccountPurgeServer(t, failing)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go srv.runAccountPurge(ctx, 5*time.Millisecond)
	require.Eventually(t, func() bool { return failing.calls.Load() >= 2 }, 5*time.Second, time.Millisecond)
	require.NotNil(t, logs.LastEntry())
	assert.Contains(t, logs.LastEntry().Message, "Failed to retire")

	skipping := &accountPurgeCounter{skipped: true}
	srv, logs = newAccountPurgeServer(t, skipping)
	go srv.runAccountPurge(ctx, 5*time.Millisecond)
	require.Eventually(t, func() bool { return skipping.calls.Load() >= 2 }, 5*time.Second, time.Millisecond)
	for _, entry := range logs.AllEntries() {
		assert.NotContains(t, entry.Message, "Retired the accounts")
	}
}

// A server with no purge service runs no loop.
func TestAccountPurge_NoServiceReturnsAtOnce(t *testing.T) {
	none, _ := newAccountPurgeServer(t, nil)
	done := make(chan struct{})
	go func() {
		none.runAccountPurge(context.Background(), time.Millisecond)
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("a server with no purge service must return at once")
	}
}
