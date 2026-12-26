//go:build integration

package isolation

import (
	"encoding/json"
	"log/slog"
	"net/http"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/vibexp/vibexp/internal/repositories/postgres"
	"github.com/vibexp/vibexp/internal/services"
	"github.com/vibexp/vibexp/internal/storage"
)

// checkSuspended calls op about B while B is suspended, with a credential that
// worked before (#1780). Nothing of B may come back, change or be sent anywhere,
// and where refused is set the answer has to be a refusal.
func (w *world) checkSuspended(t *testing.T, op operation, cred credential, refused bool) {
	t.Helper()
	ids := op.ids(func(int) source { return of(w.b) })
	got, changes := op.send(t, cred, ids), w.takeChanges(t)
	if refused {
		assert.GreaterOrEqualf(t, got.status, http.StatusBadRequest,
			"%s: works although the organization is suspended\n%s", cred.name, got.body)
	}
	if seenWhileSuspended[op.id] == "" {
		assert.Falsef(t, isFromB(withoutSent(got, ids)), "%s: shows something of a suspended organization\n%s",
			cred.name, got.body)
		assert.Emptyf(t, w.changesOfB(changes), "%s: changes a suspended organization", cred.name)
	}
	assert.Emptyf(t, w.external.take(), "%s: sends something of a suspended organization", cred.name)
}

// checkSuspendedMCP calls a tool, or a method of the protocol, without the MCP
// client: that one gives up its connection at the first refusal, and would answer
// every later call by itself.
func (w *world) checkSuspendedMCP(t *testing.T, name string, token credential) {
	t.Helper()
	call := object{"jsonrpc": "2.0", "id": 1, "method": name}
	if !strings.HasPrefix(name, "prompts/") {
		call["method"], call["params"] = "tools/call", object{"name": name, "arguments": object{"team_id": w.b.ids[teamID]}}
	}
	body, err := json.Marshal(call)
	require.NoError(t, err)
	got, changes := w.do(t, token, request{method: http.MethodPost, target: mcpPath, body: body}), w.takeChanges(t)
	assert.Equal(t, http.StatusForbidden, got.status, got.body)
	assert.False(t, isFromB(got.body), got.body)
	assert.Empty(t, w.changesOfB(changes))
}

// checkReactivated reports whether the key and the token work again, without a
// new grant.
func (w *world) checkReactivated(t *testing.T, key, token credential) {
	t.Helper()
	got := w.do(t, key, request{method: http.MethodGet, target: "/api/v1/teams"})
	assert.Equal(t, http.StatusOK, got.status, got.body)
	assert.Contains(t, got.body, w.b.ids[teamID])
	got = callTool(t, w.connect(t, token), "vibexp_io_list_projects", object{"team_id": w.b.ids[teamID]})
	assert.Equal(t, http.StatusOK, got.status, got.body)
}

// checkPurge deletes B the way a scheduled deletion does. Every table has a row
// of B (checkSeed), so a table the purge forgets is found here.
func (w *world) checkPurge(t *testing.T) {
	inBothCopies(t, `UPDATE %s.organizations SET purge_after = now() - interval '1 second' WHERE id = '`+
		w.b.ids[organizationID]+`'`)
	before := map[string]int{}
	ofA := func(row string) bool {
		return strings.Contains(row, strings.Split(w.a.ids[teamID], "-")[0]+"-") || strings.Contains(row, w.a.marker)
	}
	countA := func(rows []string) (n int) {
		for _, row := range rows {
			if ofA(row) && !isFromB(row) {
				n++
			}
		}
		return n
	}
	for _, table := range tables(t) {
		before[table] = countA(rowsOf(t, table))
	}
	files := storedFiles(t, w.filesDir)
	store, err := storage.NewFSStore(w.filesDir)
	require.NoError(t, err)
	purge := services.NewOrganizationPurgeService(postgres.NewOrganizationPurgeRepository(integrationDB),
		postgres.NewAdminOrganizationRepository(integrationDB), store, nil, slog.New(slog.DiscardHandler))

	purged, failed, skipped, err := purge.Purge(t.Context())

	require.NoError(t, err)
	assert.Equal(t, []any{1, 0, false}, []any{purged, failed, skipped})
	for _, table := range tables(t) {
		left := rowsOf(t, table)
		assert.Equalf(t, before[table], countA(left), "the purge deleted rows of A in %s", table)
		if reason := keptByPurge[table]; reason == "" {
			left = slices.DeleteFunc(left, func(row string) bool { return !isFromB(row) })
			assert.Emptyf(t, left, "the purge leaves rows of the organization in %s: delete them in "+
				"postgres/organization_purge.go, or say in keptByPurge why they stay", table)
		}
	}
	assert.Less(t, len(storedFiles(t, w.filesDir)), len(files), "the purge deletes the stored files")
	w.takeChanges(t) // puts B back
}

func rowsOf(t *testing.T, table string) []string {
	t.Helper()
	return queryStrings(t, `SELECT to_jsonb(r)::text FROM public.`+table+` r`)
}

func storedFiles(t *testing.T, dir string) []os.DirEntry {
	t.Helper()
	entries, err := os.ReadDir(dir)
	require.NoError(t, err)
	return entries
}

const ownKeys = "a person can still see and revoke their own keys"

// seenWhileSuspended are the operations that may show or change something of a
// suspended organization to its members, and why.
var seenWhileSuspended = map[string]string{
	"getMe":                "tells the members that the organization is suspended",
	"listOrganizations":    "tells the members that the organization is suspended",
	"listAPIKeys":          ownKeys,
	"listAPIKeysSettings":  ownKeys,
	"deleteAPIKey":         ownKeys,
	"deleteAPIKeySettings": ownKeys,
}

// keptByPurge are the tables whose rows outlive the organization, and why.
var keptByPurge = map[string]string{"users": "accounts are not deleted"}
