//go:build integration

package isolation

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// grants are the credentials for checkGrants. They have to exist before
// watchChanges: takeChanges puts everything later back.
type grants struct {
	// forA are the credentials of w.both for A, invited those of w.invited.
	forA, invited []credential
	// forB is a credential of w.both for B.
	forB credential
}

func (w *world) newGrants(t *testing.T, forA ...credential) grants {
	t.Helper()
	orgA := w.a.ids[organizationID]
	return grants{
		forA:    forA,
		invited: []credential{w.apiKey(t, w.invited, orgA), w.oauthToken(t, w.invited, orgA)},
		forB:    w.apiKey(t, w.both, w.b.ids[organizationID]),
	}
}

// check covers the operations where something other than a membership lets
// the caller in, so that comparing with an unknown identifier says nothing: an
// invitation or a share made out to their address, and a signature. It also
// covers a prompt that names another one in its text.
func (g grants) check(t *testing.T, w *world) {
	t.Helper()
	t.Run("invitation to B", func(t *testing.T) { w.checkInvitation(t, g) })
	t.Run("prompt of B shared with the caller", func(t *testing.T) { w.checkRestrictedShare(t, g) })
	t.Run("webhook of A about an installation of B", w.checkWebhook)
	t.Run("reference to a prompt of B", func(t *testing.T) { w.checkReference(t, g.forA[0]) })
}

// send makes a request without a body and returns the answer and the changes.
func (w *world) send(t *testing.T, cred credential, method, target string) (response, []change) {
	t.Helper()
	got := w.do(t, cred, request{method: method, target: target})
	return got, w.takeChanges(t)
}

// checkInvitation requires that a credential for A neither shows nor answers an
// invitation to B that its owner may answer in the browser.
func (w *world) checkInvitation(t *testing.T, g grants) {
	const pending = "/api/v1/invitations/pending"
	answer := "/api/v1/invitations/" + w.b.ids[invitedToken]
	for _, cred := range g.invited {
		got, _ := w.send(t, cred, http.MethodGet, pending)
		require.Equal(t, http.StatusOK, got.status, got.body)
		assert.Falsef(t, isFromB(got.body), "%s lists the invitation: %s", cred.name, got.body)
		for _, action := range []string{"/accept", "/reject"} {
			got, changes := w.send(t, cred, http.MethodPost, answer+action)
			assert.Equalf(t, http.StatusForbidden, got.status, "%s, %s: %s", cred.name, action, got.body)
			assert.Empty(t, w.effectsOnB(changes))
		}
	}
	// Somebody else in A who has the link.
	got, changes := w.send(t, w.anna.session("session"), http.MethodPost, answer+"/accept")
	assert.GreaterOrEqual(t, got.status, http.StatusBadRequest, got.body)
	assert.Empty(t, w.effectsOnB(changes))

	session := w.invited.session("session")
	got, _ = w.send(t, session, http.MethodGet, pending)
	assert.True(t, isFromB(got.body), "the control does not list the invitation")
	got, changes = w.send(t, session, http.MethodPost, answer+"/accept")
	assert.Equal(t, http.StatusOK, got.status, got.body)
	assert.NotEmpty(t, w.changesOfB(changes), "the control does not join B")
}

// checkRestrictedShare requires that a credential for A does not open a prompt
// that B shares with its owner's address only.
func (w *world) checkRestrictedShare(t *testing.T, g grants) {
	sent := []string{w.b.ids[shareToken]}
	target := "/api/v1/shared/prompts/" + sent[0]
	for _, cred := range g.forA {
		got, _ := w.send(t, cred, http.MethodGet, target)
		assert.Equalf(t, http.StatusForbidden, got.status, "%s: %s", cred.name, got.body)
		assert.Falsef(t, isFromB(withoutSent(got, sent)), "%s: %s", cred.name, got.body)
	}
	for _, cred := range []credential{w.anna.session("another person in A"), {name: "nobody"}} {
		got, _ := w.send(t, cred, http.MethodGet, target)
		assert.GreaterOrEqualf(t, got.status, http.StatusBadRequest, "%s: %s", cred.name, got.body)
		assert.Falsef(t, isFromB(withoutSent(got, sent)), "%s: %s", cred.name, got.body)
	}
	for _, cred := range []credential{w.both.session("session"), g.forB} {
		got, _ := w.send(t, cred, http.MethodGet, target)
		assert.Equalf(t, http.StatusOK, got.status, "%s: %s", cred.name, got.body)
		assert.Truef(t, isFromB(withoutSent(got, sent)), "%s does not show the prompt", cred.name)
	}
}

// checkWebhook requires that a delivery signed with A's secret does nothing to
// an installation of B: whoever set up A's App knows that secret.
func (w *world) checkWebhook(t *testing.T) {
	deliver := func(t *testing.T, o *organization, installation, delivery string) []change {
		t.Helper()
		body := fmt.Sprintf(`{"action": "deleted", "installation": {"id": %s}}`, installation)
		mac := hmac.New(sha256.New, []byte(o.text("secret")))
		mac.Write([]byte(body))
		got := w.do(t, credential{header: http.Header{
			"X-Hub-Signature-256": {"sha256=" + hex.EncodeToString(mac.Sum(nil))},
			"X-Github-Event":      {"installation"},
			"X-Github-Delivery":   {delivery},
		}}, request{method: http.MethodPost, target: "/api/v1/webhooks/github/" + o.ids[githubWebhookToken], body: []byte(body)})
		require.Equal(t, http.StatusOK, got.status, got.body)
		return w.takeChanges(t)
	}
	assert.Empty(t, w.effectsOnB(deliver(t, w.a, w.b.ids[installationID], "delivery-1")))
	assert.NotEmpty(t, w.changesOfB(deliver(t, w.b, w.b.ids[installationID], "delivery-2")),
		"the control does not reach the installation")
}

// checkReference requires that a prompt of A that names a prompt of B in its
// text gets nothing of it, and looks as if there were no such prompt.
func (w *world) checkReference(t *testing.T, key credential) {
	prompts := "/api/v1/" + w.a.ids[teamID] + "/prompts"
	// render creates a prompt that names slug, and returns all that is said about it.
	render := func(slug string, strict bool) string {
		body, err := json.Marshal(object{
			"name": "isolation", "slug": "isolation", "body": "Before @prompt:" + slug + " after",
			"project_id": w.a.ids[projectID], "status": "published",
		})
		require.NoError(t, err)
		created := w.do(t, key, request{method: http.MethodPost, target: prompts, body: body})
		options, err := json.Marshal(object{"placeholders": object{}, "strict": strict})
		require.NoError(t, err)
		rendered := w.do(t, key, request{method: http.MethodPost, target: prompts + "/isolation/render", body: options})
		placeholders := w.do(t, key, request{method: http.MethodGet, target: prompts + "/isolation/placeholders"})
		assert.Empty(t, w.effectsOnB(w.takeChanges(t)))
		sent := []string{slug}
		return strings.Join([]string{normalize(created, sent), normalize(rendered, sent), normalize(placeholders, sent)}, "\n")
	}
	for _, strict := range []bool{false, true} {
		theirs := render(w.b.ids[promptSlug], strict)
		assert.Equal(t, render("unknown-prompt", strict), theirs)
		assert.Falsef(t, isFromB(theirs), "the answer contains something of B: %s", theirs)
		assert.Contains(t, render(w.a.ids[promptSlug], strict), w.a.text("prompt body"), "the control does not resolve")
	}
}
