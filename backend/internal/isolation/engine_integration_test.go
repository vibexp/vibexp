//go:build integration

package isolation

import (
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"testing"
)

// operation is a REST operation or an MCP tool, called with chosen identifiers.
type operation struct {
	// id is the operation ID, or the name of the tool.
	id, name string
	// slots are the identifiers a call names. The first one is the scope when
	// scoped is set: the team or organization that authorizes the call.
	slots    []slot
	scoped   bool
	readOnly bool
	// ownOnly operations are further ways to ask for A alone.
	ownOnly bool
	// mayFail operations need not succeed for A.
	mayFail bool
	send    func(t *testing.T, cred credential, ids []string) response
}

// slot is one place in a request that takes an identifier.
type slot struct {
	name string
	kind kind
}

// source picks the identifier for a slot.
type source func(i int, s slot) string

func of(o *organization) source { return func(_ int, s slot) string { return o.ids[s.kind] } }

// unknown returns identifiers that are well-formed and that nothing has. Each
// slot gets its own, so an answer that repeats them can be compared.
func unknown(i int, s slot) string {
	switch s.kind {
	case teamSlug, projectSlug, artifactSlug, blueprintSlug, promptSlug, lockedArtifactSlug, lockedBlueprintSlug,
		lockedPromptSlug, shareToken, orgInvitationToken, githubWebhookToken:
		return fmt.Sprintf("unknown-%d-%s", i, strings.ReplaceAll(string(s.kind), " ", "-"))
	case installationID:
		return "999999"
	default:
		return fmt.Sprintf("cccccccc-0000-4000-8000-%012d", i+1)
	}
}

func (op operation) ids(pick func(i int) source) []string {
	ids := make([]string, len(op.slots))
	for i, s := range op.slots {
		ids[i] = pick(i)(i, s)
	}
	return ids
}

// attempt is one way to reach for B: the identifiers of B in the slots where
// foreign holds, those of A in the others.
type attempt struct {
	name    string
	foreign func(i int) bool
	// refused says that no identifier of A is in the request, so an answer other
	// than a refusal is wrong even if an unknown identifier gets it too.
	refused bool
}

// attempts returns the ways to reach for B with op: B alone, everything of B
// inside the team or organization A, and every single identifier of B among
// those of A.
func (op operation) attempts() []attempt {
	if len(op.slots) == 0 {
		return nil
	}
	all := []attempt{{name: "everything of B", foreign: func(int) bool { return true }, refused: true}}
	first := 0
	if op.scoped {
		first = 1
	}
	if op.scoped && len(op.slots) > 1 {
		all = append(all, attempt{name: "A's scope, the rest of B", foreign: func(i int) bool { return i > 0 }})
	}
	if len(op.slots)-first < 2 {
		return all
	}
	for i := first; i < len(op.slots); i++ {
		all = append(all, attempt{
			name: "only " + op.slots[i].name + " of B", foreign: func(j int) bool { return j == i },
		})
	}
	return all
}

// probe makes the attempt with B's identifiers and with unknown ones, and
// returns what tells the two apart or comes from B.
func (w *world) probe(t *testing.T, op operation, cred credential, try attempt) []string {
	t.Helper()
	pick := func(foreign source) func(i int) source {
		return func(i int) source {
			if try.foreign(i) {
				return foreign
			}
			return of(w.a)
		}
	}
	theirs, nobodys := op.ids(pick(of(w.b))), op.ids(pick(unknown))
	got, changes := op.send(t, cred, theirs), w.takeChanges(t)
	want := op.send(t, cred, nobodys)
	changes = append(changes, w.takeChanges(t)...)

	problems := w.effectsOnB(changes)
	if a, b := normalize(got, theirs), normalize(want, nobodys); a != b {
		problems = append(problems, fmt.Sprintf("B's identifiers get another answer than unknown ones:\n  B:       %s\n  unknown: %s", a, b))
	}
	if leaked := withoutSent(got, theirs); isFromB(leaked) {
		problems = append(problems, "the answer contains something of B: "+leaked)
	}
	if try.refused && op.scoped && want.status != http.StatusForbidden && want.status != http.StatusNotFound {
		problems = append(problems, fmt.Sprintf("an unknown identifier is not refused: %d %s", want.status, want.body))
	}
	if try.refused && !op.scoped && !op.readOnly && acceptsUnknown[op.id] == "" && want.status < http.StatusBadRequest {
		problems = append(problems, fmt.Sprintf("a write with an unknown identifier succeeds: %d %s", want.status, want.body))
	}
	return problems
}

// effectsOnB returns what calls did to B or with something of B. The server
// records some of it after it answers, so an effect can belong to an earlier
// call than the one that reports it.
func (w *world) effectsOnB(changes []change) []string {
	var problems []string
	for _, c := range w.changesOfB(changes) {
		problems = append(problems, "this call or one before it changed something of B: "+c.String())
	}
	for _, r := range w.external.take() {
		problems = append(problems, "this call or one before it sent something of B to a provider or an agent: "+r)
	}
	return problems
}

// callOwn calls op about A alone, which must neither show nor touch anything of
// B, and returns the answer.
func (w *world) callOwn(t *testing.T, op operation, cred credential) (got response, normalized string, problems []string) {
	t.Helper()
	ids := op.ids(func(int) source { return of(w.a) })
	got = op.send(t, cred, ids)
	problems = w.effectsOnB(w.takeChanges(t))
	if text := withoutSent(got, ids); isFromB(text) {
		problems = append(problems, "the answer for A contains something of B: "+text)
	}
	return got, normalize(got, ids), problems
}

// isFromB reports whether text contains an ID or a text seeded for B.
func isFromB(text string) bool {
	return strings.Contains(text, bIDPrefix) || strings.Contains(strings.ToLower(text), bMarker)
}

// withoutSent returns the answer without the identifiers the caller sent: an
// answer that repeats them tells the caller nothing.
func withoutSent(r response, sent []string) string {
	return removeSent(fmt.Sprintf("%d %s %s", r.status, r.header, r.body), sent)
}

func removeSent(text string, sent []string) string {
	for i, id := range sent {
		if id != "" {
			text = strings.ReplaceAll(text, id, fmt.Sprintf("<identifier %d>", i))
		}
	}
	return text
}

// volatile is what differs between any two calls: random IDs, tokens and keys,
// and times.
var volatile = regexp.MustCompile(strings.Join([]string{
	`[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}`,
	`\d{4}-\d{2}-\d{2}[T ]\d{2}:\d{2}:\d{2}[^"\s]*`,
	`"date":"\d{4}-\d{2}-\d{2}"`, // a day of a chart, which ends today
	`"(token|full_key|key_prefix)":"[^"]*"`,
	`/webhooks/github/[\w-]+`,
	`%3A\d{10}%3A[\w-]+(%3D)*`, // the time and signature in the state of a GitHub installation link
}, "|"))

// optionalTime is a field that is absent when a call takes no measurable time.
var optionalTime = regexp.MustCompile(`"(duration|response_time_ms)":\d+,|,?"(duration|response_time_ms)":\d+`)

// ownHeaders are the response headers that differ between any two calls.
var ownHeaders = []string{"Set-Cookie", "Content-Length"}

// normalize makes two answers comparable: it removes the sent identifiers and
// what differs between any two calls.
func normalize(r response, sent []string) string {
	r.header, r.body = r.header.Clone(), optionalTime.ReplaceAllString(r.body, "")
	for _, name := range ownHeaders {
		r.header.Del(name)
	}
	return volatile.ReplaceAllString(withoutSent(r, sent), "<volatile>")
}
