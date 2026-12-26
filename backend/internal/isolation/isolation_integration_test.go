//go:build integration

package isolation

import (
	"maps"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/vibexp/vibexp/internal/authz"
)

// TestOrganizationsAreIsolated calls every operation and tool with credentials
// for A. See the package comment for what it requires.
func TestOrganizationsAreIsolated(t *testing.T) {
	w := newWorld(t)
	orgA, orgB := w.a.ids[organizationID], w.b.ids[organizationID]
	session := w.both.session("session of a member of both")
	key, tokenA, tokenB := w.apiKey(t, w.both, orgA), w.oauthToken(t, w.both, orgA), w.oauthToken(t, w.both, orgB)
	tokenB.name = "OAuth token for B"
	keyB := w.apiKey(t, w.both, orgB)
	keyB.name = "API key for B"
	boundToA := []credential{
		w.anna.session("session of an admin of A"), w.former.session("session of a former member of B"), key, tokenA,
	}
	document := loadSpec(t)
	granted := w.newGrants(t, document, key, tokenA)
	mcpSessions := map[string]*mcp.ClientSession{tokenA.name: w.connect(t, tokenA), tokenB.name: w.connect(t, tokenB)}

	var rest, restOwn []operation
	for _, op := range document.operations(t) {
		if exemption(op.path) == "" {
			reaching, own := buildREST(t, w, document, op)
			rest, restOwn = append(rest, reaching...), append(restOwn, own...)
		}
	}
	tools := w.promptOperations()
	var toolsOwn []operation
	for _, tool := range listTools(t, mcpSessions[tokenA.name]) {
		for _, op := range buildTool(t, mcpSessions, tool) {
			if op.ownOnly {
				toolsOwn = append(toolsOwn, op)
			} else {
				tools = append(tools, op)
			}
		}
	}

	t.Run("every entry of the tables is used", func(t *testing.T) {
		entries := slices.Concat(slices.Collect(maps.Keys(pathKinds)), slices.Collect(maps.Keys(fieldKinds)),
			slices.Collect(maps.Keys(notIdentifiers)))
		for _, entry := range entries {
			assert.Truef(t, usedEntries[entry], "no request needs %q any more", entry)
		}
	})
	t.Run("every table has something of B", func(t *testing.T) { checkSeed(t) })
	watchChanges(t)

	reach := func(t *testing.T, credentials ...credential) {
		for _, op := range rest {
			t.Run(op.name, func(t *testing.T) {
				for _, cred := range credentials {
					w.check(t, op, cred, op.attempts())
				}
				// Both organizations are open to this one, but not B in a request about A.
				if op.scoped {
					w.check(t, op, session, op.attempts()[1:])
				}
			})
		}
		for _, op := range tools {
			t.Run("MCP "+op.name, func(t *testing.T) { w.check(t, op, tokenA, op.attempts()) })
		}
	}
	t.Run("reach for B", func(t *testing.T) { reach(t, boundToA...) })

	// What A gets about itself must not depend on B: first with B, then with B as
	// the default organization, then without B.
	about := aboutA{answers: map[string]string{}}
	aboutAlone := func(t *testing.T) {
		for _, op := range slices.Concat(rest, restOwn) {
			t.Run(op.name, func(t *testing.T) {
				for _, cred := range boundToA {
					about.check(t, w, op, cred, cred.bearer != "")
				}
				if op.scoped {
					about.check(t, w, op, session, false)
				}
			})
		}
		for _, op := range slices.Concat(tools, toolsOwn) {
			t.Run("MCP "+op.name, func(t *testing.T) { about.check(t, w, op, tokenA, true) })
		}
	}
	undecided := aboutA{answers: map[string]string{}, ignoreDefault: true}
	aboutAWithoutChoices := func(t *testing.T) {
		undecided.checkReads(t, w, slices.Concat(rest, restOwn), key)
		undecided.checkReads(t, w, slices.Concat(tools, toolsOwn), tokenA)
	}
	t.Run("about A", aboutAlone)
	w.settle(t)
	granted.check(t, w)

	// The same requests with B's own credentials. They prove that a refusal above
	// is about the caller, and that the suite sees what comes from B.
	t.Run("controls", func(t *testing.T) {
		seen := map[string]int{}
		for _, op := range rest {
			t.Run(op.name, func(t *testing.T) { w.control(t, op, session, restControls[op.id], seen) })
		}
		for _, op := range tools {
			t.Run("MCP "+op.name, func(t *testing.T) { w.control(t, op, tokenB, expected{}, seen) })
		}
		// This is where resources of several teams come together.
		for _, name := range []string{"POST /api/v1/{team_id}/search", "vibexp_io_search", "prompts/list"} {
			assert.Positivef(t, seen[name], "%s finds nothing of B even for a member of B", name)
		}
		assert.Greater(t, seen["answers"], 180, "the suite recognizes too few answers with something of B")
		assert.Greater(t, seen["changes"], 130, "the suite recognizes too few changes of B")
		assert.Greater(t, seen["external"], 5, "the suite recognizes too few requests with something of B")
	})
	time.Sleep(time.Second) // for what the server records after it answers
	w.takeChanges(t)

	makeDefault(t, w.b)
	about.ignoreDefault = true
	t.Run("with B as the default organization", func(t *testing.T) {
		// An instance admin sees B in the administration, and nowhere else.
		t.Run("reach for B", func(t *testing.T) {
			reach(t, key, granted.root, w.root.session("session of an instance admin"))
		})
		w.settle(t)
		granted.check(t, w)
		t.Run("about A", aboutAlone)
		w.settle(t)
		w.withoutChoices(t, func() { t.Run("about A without choices", aboutAWithoutChoices) })
		w.settle(t)
	})
	makeDefault(t, w.a)
	about.ignoreDefault = false
	setStatusOfB := func(status string) {
		inBothCopies(t, `UPDATE %s.organizations SET status = '`+status+`' WHERE id = '`+orgB+`'`)
	}
	setStatusOfB("suspended")
	t.Run("with B suspended", func(t *testing.T) {
		for _, op := range rest {
			t.Run(op.name, func(t *testing.T) {
				w.checkSuspended(t, op, session, op.scoped)
				w.checkSuspended(t, op, keyB, true)
			})
		}
		for _, op := range tools {
			t.Run("MCP "+op.name, func(t *testing.T) { w.checkSuspendedMCP(t, op.id, tokenB) })
		}
		_, err := w.tryConnect(t, tokenB)
		assert.ErrorContains(t, err, http.StatusText(http.StatusForbidden))
		w.settle(t)
	})
	setStatusOfB("active")
	t.Run("with B reactivated", func(t *testing.T) { w.checkReactivated(t, keyB, tokenB) })
	w.dropLate(t)
	setStatusOfB("suspended")
	t.Run("B is purged", w.checkPurge)
	removeB(t)
	t.Run("without B, about A", aboutAlone)
	w.withoutChoices(t, func() { t.Run("without B, about A without choices", aboutAWithoutChoices) })
}

// check makes the attempts.
func (w *world) check(t *testing.T, op operation, cred credential, attempts []attempt) {
	t.Helper()
	for _, try := range attempts {
		for _, problem := range w.probe(t, op, cred, try) {
			t.Errorf("%s, %s: %s", cred.name, try.name, problem)
		}
	}
}

// settle waits for what the server records after it answers, and checks it.
func (w *world) settle(t *testing.T) {
	t.Helper()
	time.Sleep(time.Second)
	assert.Empty(t, w.effectsOnB(w.takeChanges(t)))
}

// dropLate waits for what a request that may change B records after the answer,
// so that it is not blamed on the next one.
func (w *world) dropLate(t *testing.T) {
	t.Helper()
	time.Sleep(time.Second)
	w.takeChanges(t)
}

// aboutA holds the answers A got about itself, by credential and operation.
type aboutA struct {
	answers       map[string]string
	ignoreDefault bool
}

// listsEvents matches a list of audit events or activities.
var listsEvents = regexp.MustCompile(`actor_type|activity_type`)

var defaultFlag = regexp.MustCompile(`\\?"is_default\\?":(true|false)`)

// check calls op about A alone and compares the answer with the first one.
func (a *aboutA) check(t *testing.T, w *world, op operation, cred credential, mustWork bool) {
	t.Helper()
	const retries = 5
	key := cred.name + ", " + op.name
	first, compare := a.answers[key]
	for try := 0; ; try++ {
		got, answer, problems := w.callOwn(t, op, cred)
		for _, problem := range problems {
			t.Errorf("%s: %s", cred.name, problem)
		}
		if !compare {
			// An earlier call can still be adding to a list of events. Wait for that,
			// so that later answers are compared with a clean one.
			if listsEvents.MatchString(answer) {
				time.Sleep(50 * time.Millisecond)
				assert.Empty(t, w.effectsOnB(w.takeChanges(t)))
				_, answer, _ = w.callOwn(t, op, cred)
			}
			a.answers[key] = answer
			if want, ok := ownFailures[op.id]; mustWork && !op.mayFail && (!ok || want.status != got.status) {
				assert.Truef(t, got.status >= http.StatusOK && got.status < http.StatusMultipleChoices,
					"%s: a request about A gets %d %s\nGive it valid values, or say in ownFailures why it cannot succeed",
					cred.name, got.status, got.body)
			}
			return
		}
		if a.ignoreDefault {
			first, answer = defaultFlag.ReplaceAllString(first, ""), defaultFlag.ReplaceAllString(answer, "")
		}
		if first == answer {
			return
		}
		// A record an earlier call left late can be in the answer; B is there to stay.
		if try == retries {
			t.Errorf("%s: what A gets about itself depends on B:\n  first: %s\n  now:   %s", cred.name, first, answer)
			return
		}
		time.Sleep(50 * time.Millisecond)
		assert.Empty(t, w.effectsOnB(w.takeChanges(t)))
	}
}

// checkReads checks the operations that read. A summary has to work, because it
// needs a provider.
func (a *aboutA) checkReads(t *testing.T, w *world, operations []operation, cred credential) {
	t.Helper()
	for _, op := range operations {
		if op.readOnly {
			t.Run(op.name, func(t *testing.T) { a.check(t, w, op, cred, op.id == "summarizeSearchResults") })
		}
	}
}

// expected is the answer to a control that cannot succeed, and why.
type expected struct {
	status int
	reason string
}

// control calls op for B with a credential for B, which has to work.
func (w *world) control(t *testing.T, op operation, cred credential, want expected, seen map[string]int) {
	t.Helper()
	ids := op.ids(func(int) source { return of(w.b) })
	got, changes := op.send(t, cred, ids), w.takeChanges(t)
	if want.reason != "" {
		assert.Equalf(t, want.status, got.status, "expected because: %s\n%s", want.reason, got.body)
	} else {
		assert.Truef(t, got.status >= http.StatusOK && got.status < http.StatusMultipleChoices,
			"a member of B gets %d %s\nGive the operation valid values in requestValues or toolCalls, or say why it cannot succeed",
			got.status, got.body)
	}
	if isFromB(withoutSent(got, ids)) {
		assert.Emptyf(t, showsNothing[op.id], "it shows something of B; remove it from showsNothing\n%s", got.body)
		seen["answers"]++
		seen[op.name]++
	} else if op.readOnly && want.reason == "" {
		assert.NotEmptyf(t, showsNothing[op.id],
			"a member of B sees nothing of B, so a leak would go unnoticed. Seed something, or say why in showsNothing\n%s", got.body)
	}
	if len(w.changesOfB(changes)) > 0 {
		seen["changes"]++
	}
	if len(w.external.take()) > 0 {
		seen["external"]++
	}
}

// checkSeed requires a row of B in every table, so a new table cannot escape
// the suite.
func checkSeed(t *testing.T) {
	t.Helper()
	for _, table := range tables(t) {
		rows := queryStrings(t, `SELECT to_jsonb(r)::text FROM public.`+table+` r`)
		if reason, ok := tablesWithoutB[table]; ok {
			assert.NotEmpty(t, reason)
			assert.Falsef(t, slices.ContainsFunc(rows, isFromB), "%s has a row of B; remove it from tablesWithoutB", table)
			continue
		}
		assert.Truef(t, slices.ContainsFunc(rows, isFromB),
			"%s has no row of B: seed one, or say in tablesWithoutB why it holds nothing of an organization", table)
	}
}

// TestNothingScopedIsExempt keeps the exemptions away from what belongs to a
// team or an organization, and the tables of this package free of old entries.
func TestNothingScopedIsExempt(t *testing.T) {
	ids := map[string]bool{}
	paths := map[string]bool{}
	for _, op := range loadSpec(t).operations(t) {
		ids[op.id], paths[op.path] = true, true
		_, classified := authz.OperationSurface(op.method, op.path)
		if classified || strings.HasPrefix(op.path, "/api/v1/organizations/{") {
			assert.Emptyf(t, exemption(op.path), "%s belongs to a team or an organization", op.name())
		}
	}
	for id, want := range ownFailures {
		assert.NotEmpty(t, want.reason, id)
	}
	for entry, reason := range exempt {
		assert.NotEmpty(t, reason)
		assert.Truef(t, slices.ContainsFunc(slices.Collect(maps.Keys(paths)), func(path string) bool { return covers(entry, path) }),
			"%s exempts no operation any more", entry)
	}
	for id := range typeVariants {
		assert.Truef(t, ids[id], "typeVariants: there is no operation %s any more", id)
	}
	for id := range requestValues("") {
		assert.Truef(t, ids[id], "requestValues: there is no operation %s any more", id)
	}
	for id, reason := range acceptsUnknown {
		assert.Truef(t, ids[id], "acceptsUnknown: there is no operation %s any more", id)
		assert.NotEmpty(t, reason, id)
	}
	for id, reason := range showsNothing {
		assert.Truef(t, ids[id], "showsNothing: there is no operation %s any more", id)
		assert.NotEmpty(t, reason, id)
	}
	for id := range readsWithPost {
		assert.Truef(t, ids[id], "readsWithPost: there is no operation %s any more", id)
	}
	for id, want := range restControls {
		assert.Truef(t, ids[id], "restControls: there is no operation %s any more", id)
		assert.NotEmpty(t, want.reason, id)
	}
	require.NotEmpty(t, authz.RegisteredOperations())
	for _, name := range authz.RegisteredOperations() {
		_, path, _ := strings.Cut(name, " ")
		assert.Truef(t, paths[path], "%s is classified but not in the OpenAPI document, so the suite misses it", name)
	}
}
