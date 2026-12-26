package server

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The purge runs at once, then on every tick, each run bounded by a timeout, and
// its goroutine ends with the server's context.
func TestOrganizationPurge_RunsUntilTheServerStops(t *testing.T) {
	for name, purger := range map[string]*workspacePurgeCounter{
		"purges": {purged: 1}, "another replica purges": {skipped: true}, "fails": {err: errors.New("db down")},
	} {
		t.Run(name, func(t *testing.T) {
			srv, _ := newWorkspacePurgeServer(t, nil)
			srv.container.(*MockAuthContainer).organizationPurge = purger
			ctx, cancel := context.WithCancel(context.Background())
			stopped := make(chan struct{})
			go func() {
				srv.runOrganizationPurge(ctx, 5*time.Millisecond)
				close(stopped)
			}()

			require.Eventually(t, func() bool { return purger.calls.Load() >= 3 }, 5*time.Second, time.Millisecond)
			cancel()

			select {
			case <-stopped:
			case <-time.After(5 * time.Second):
				t.Fatal("the purge outlives the server")
			}
			assert.True(t, purger.deadline.Load())
		})
	}
}

func TestOrganizationPurge_WithoutPurger(t *testing.T) {
	srv, _ := newWorkspacePurgeServer(t, nil)
	srv.runOrganizationPurge(context.Background(), time.Hour) // returns at once
}
