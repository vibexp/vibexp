//go:build integration

package isolation

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/vibexp/vibexp/internal/config"
	"github.com/vibexp/vibexp/internal/server"
)

const mcpPath = "/mcp/v1/common"

// world is the running server and its two organizations. A is the instance's
// default organization, B the one nothing may reach with a credential for A.
type world struct {
	srv     *server.Server
	baseURL string
	// externalURL serves what the server calls: models, embeddings and agents.
	externalURL string
	external    *externalRequests
	// filesDir is where the server stores attached files.
	filesDir string
	a, b     *organization
	// both owns A and B and a team in each, so nothing but the binding of the
	// credential, or the organization the request names, can stop them.
	both person
	// anna administers A and a team in it, and has never been in B.
	anna person
	// former is a member of A and its team, and has left B, where they wrote
	// something.
	former person
	// invited is a member of A with an invitation to B.
	invited person
	// root is an instance admin and a member of A.
	root person
}

// person is a user signed in with a browser session.
type person struct {
	id      string
	email   string
	cookies []*http.Cookie
}

// credential authorizes a request.
type credential struct {
	name    string
	cookies []*http.Cookie
	bearer  string
	header  http.Header
}

func (p person) session(name string) credential {
	return credential{name: name, cookies: p.cookies}
}

// request is one call to the server. The zero contentType means JSON.
type request struct {
	method      string
	target      string
	body        []byte
	contentType string
}

type response struct {
	status int
	header http.Header
	body   string
}

func newWorld(t *testing.T) *world {
	t.Helper()
	w := &world{baseURL: "http://localhost:" + freePort(t), external: &externalRequests{}}
	w.externalURL = newExternalServices(t, w.external)
	cfg := loadConfig(t, w.baseURL)
	cfg.Auth.InstanceAdmins = config.EnvStringSlice{"root@example.com"}
	exec(t, `INSERT INTO instance_auth_policy (password_login_enabled, registration_mode) VALUES (true, 'open')`)
	w.start(t, cfg)

	w.both = w.signIn(t, "both")
	w.anna, w.former = w.signIn(t, "anna"), w.signIn(t, "former")
	w.invited, w.root = w.signIn(t, "invited"), w.signIn(t, "root")
	w.a, w.b = seedOrganizations(t, w, cfg)
	w.filesDir = cfg.Storage.FSRootDir
	w.writeFiles(t)
	return w
}

// start runs the server the way the serve command does, but without the jobs that
// it starts beside it. It has to listen: the
// token verifiers fetch the signing keys from the issuer, and the MCP client
// connects to it.
func (w *world) start(t *testing.T, cfg *config.Config) {
	t.Helper()
	w.srv = server.New(strings.TrimPrefix(w.baseURL, "http://localhost:"), integrationDB, "", cfg,
		slog.New(slog.DiscardHandler))
	ctx, stop := context.WithCancel(context.Background())
	t.Cleanup(stop)
	go func() {
		if err := w.srv.Start(ctx); !errors.Is(err, http.ErrServerClosed) {
			t.Errorf("server: %v", err)
		}
	}()
	require.Eventually(t, func() bool {
		res, err := http.Get(w.baseURL + "/ping")
		return err == nil && res.Body.Close() == nil && res.StatusCode == http.StatusOK
	}, 20*time.Second, 20*time.Millisecond, "the server does not answer")
}

func freePort(t *testing.T) string {
	t.Helper()
	listener, err := net.Listen("tcp", "localhost:0")
	require.NoError(t, err)
	defer func() { require.NoError(t, listener.Close()) }()
	_, port, err := net.SplitHostPort(listener.Addr().String())
	require.NoError(t, err)
	return port
}

// loadConfig loads the config the published image ships, set up for local
// development: that enables the dev login and the embedded authorization
// server, and lifts the rate limits.
func loadConfig(t *testing.T, baseURL string) *config.Config {
	t.Helper()
	key := hex.EncodeToString(randomBytes(t, 16))
	for name, value := range map[string]string{
		"DB_PASSWORD":            "unused",
		"ENCRYPTION_KEY":         key,
		"SESSION_ENCRYPTION_KEY": hex.EncodeToString(randomBytes(t, 32)),
		"FRONTEND_BASE_URL":      baseURL,
		"OAUTH_AS_ISSUER_URL":    baseURL,
		"MCP_RESOURCE_URI":       baseURL + mcpPath,
		"STORAGE_BACKEND":        "filesystem",
		"STORAGE_FS_ROOT_DIR":    t.TempDir(),
		"SMTP_HOST":              "127.0.0.1",
		"SMTP_PORT":              "1",
		"EMAIL_FROM_ADDRESS":     "noreply@example.com",
	} {
		t.Setenv(name, value)
	}
	cfg, err := config.Load("../../config.docker.yaml")
	require.NoError(t, err)
	return cfg
}

func randomBytes(t *testing.T, n int) []byte {
	t.Helper()
	b := make([]byte, n)
	_, err := rand.Read(b)
	require.NoError(t, err)
	return b
}

// do sends req with cred through the whole middleware stack.
func (w *world) do(t *testing.T, cred credential, req request) response {
	t.Helper()
	r := httptest.NewRequest(req.method, w.baseURL+req.target, bytes.NewReader(req.body))
	contentType := req.contentType
	if contentType == "" {
		contentType = "application/json"
	}
	r.Header.Set("Content-Type", contentType)
	r.Header.Set("Accept", "application/json, text/event-stream")
	for name, values := range cred.header {
		r.Header.Set(name, values[0])
	}
	for _, c := range cred.cookies {
		r.AddCookie(c)
	}
	if cred.bearer != "" {
		r.Header.Set("Authorization", "Bearer "+cred.bearer)
	}
	rec := httptest.NewRecorder()
	w.srv.ServeHTTP(rec, r)
	res := rec.Result()
	defer func() { require.NoError(t, res.Body.Close()) }()
	body, err := io.ReadAll(res.Body)
	require.NoError(t, err)
	return response{status: res.StatusCode, header: res.Header, body: string(body)}
}

// post sends a JSON request that has to succeed and decodes the answer.
func (w *world) post(t *testing.T, cred credential, target string, in, out any) {
	t.Helper()
	var body []byte
	if in != nil {
		var err error
		body, err = json.Marshal(in)
		require.NoError(t, err)
	}
	res := w.do(t, cred, request{method: http.MethodPost, target: target, body: body})
	require.Truef(t, res.status >= 200 && res.status < 300, "POST %s: %d %s", target, res.status, res.body)
	if out != nil {
		require.NoError(t, json.Unmarshal([]byte(res.body), out), res.body)
	}
}

// signIn creates the user on first use, as a member of the default organization.
func (w *world) signIn(t *testing.T, name string) person {
	t.Helper()
	p := person{email: name + "@example.com"}
	body, err := json.Marshal(map[string]string{"email": p.email, "name": name})
	require.NoError(t, err)
	res := w.do(t, credential{}, request{method: http.MethodPost, target: "/api/v1/auth/dev/login", body: body})
	require.Equal(t, http.StatusOK, res.status, res.body)
	p.cookies = (&http.Response{Header: res.header}).Cookies()
	require.NoError(t, integrationDB.QueryRow(`SELECT id FROM users WHERE email = $1`, p.email).Scan(&p.id))
	return p
}

// apiKey creates a key of p bound to organizationID.
func (w *world) apiKey(t *testing.T, p person, organizationID string) credential {
	t.Helper()
	var out struct {
		FullKey string `json:"full_key"`
	}
	w.post(t, p.session("session"), "/api/v1/api-keys", map[string]any{
		"name": "isolation", "integration_codes": []string{"cli", "mcp_server"}, "organization_id": organizationID,
	}, &out)
	require.NotEmpty(t, out.FullKey)
	return credential{name: "API key", bearer: out.FullKey}
}

// oauthToken runs the flow an MCP client runs, choosing organizationID in the
// consent step, and returns the access token.
func (w *world) oauthToken(t *testing.T, p person, organizationID string) credential {
	t.Helper()
	session := p.session("session")
	redirectURI := w.baseURL + "/callback"

	var client struct {
		ID string `json:"client_id"`
	}
	w.post(t, credential{}, "/oauth2/register", map[string]any{
		"redirect_uris": []string{redirectURI}, "token_endpoint_auth_method": "none",
		"grant_types":    []string{"authorization_code", "refresh_token"},
		"response_types": []string{"code"}, "scope": "mcp",
	}, &client)

	verifier := hex.EncodeToString(randomBytes(t, 32))
	challenge := sha256.Sum256([]byte(verifier))
	authorize := w.do(t, credential{}, request{method: http.MethodGet, target: "/oauth2/authorize?" + url.Values{
		"response_type": {"code"}, "client_id": {client.ID}, "redirect_uri": {redirectURI}, "scope": {"mcp"},
		"code_challenge": {base64.RawURLEncoding.EncodeToString(challenge[:])}, "code_challenge_method": {"S256"},
		"state": {uuid.NewString()}, "resource": {w.baseURL + mcpPath},
	}.Encode()})
	login := queryOf(t, authorize.header.Get("Location")).Get("login")
	require.NotEmpty(t, login, authorize.body)

	details := w.do(t, session, request{method: http.MethodGet, target: "/api/v1/oauth/consent?login=" + login})
	require.Equal(t, http.StatusOK, details.status, details.body)
	var consent struct {
		CSRF string `json:"csrf"`
	}
	require.NoError(t, json.Unmarshal([]byte(details.body), &consent))
	session.cookies = append(append([]*http.Cookie{}, session.cookies...),
		(&http.Response{Header: details.header}).Cookies()...)

	var decision struct {
		RedirectTo string `json:"redirect_to"`
	}
	session.header = http.Header{"X-CSRF-Token": {consent.CSRF}}
	w.post(t, session, "/api/v1/oauth/consent/attach", map[string]string{"login": login}, nil)
	w.post(t, session, "/api/v1/oauth/consent", map[string]string{
		"login": login, "csrf": consent.CSRF, "action": "approve", "organization_id": organizationID,
	}, &decision)

	token := w.do(t, credential{}, request{
		method: http.MethodPost, target: "/oauth2/token", contentType: "application/x-www-form-urlencoded",
		body: []byte(url.Values{
			"grant_type": {"authorization_code"}, "code": {queryOf(t, decision.RedirectTo).Get("code")},
			"redirect_uri": {redirectURI}, "client_id": {client.ID}, "code_verifier": {verifier},
		}.Encode()),
	})
	require.Equal(t, http.StatusOK, token.status, token.body)
	var out struct {
		AccessToken string `json:"access_token"`
	}
	require.NoError(t, json.Unmarshal([]byte(token.body), &out))
	require.Equal(t, 2, strings.Count(out.AccessToken, "."), "the access token is a JWT")
	return credential{name: "OAuth token", bearer: out.AccessToken}
}

func queryOf(t *testing.T, raw string) url.Values {
	t.Helper()
	u, err := url.Parse(raw)
	require.NoError(t, err)
	return u.Query()
}
