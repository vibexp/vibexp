//go:build integration

package isolation

import (
	"encoding/json"
	"maps"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/vibexp/vibexp/internal/authz"
)

// toolCall is one way to call a tool: the arguments that need a certain value.
// A kind stands for an identifier.
type toolCall struct {
	name string
	args object
	// ownOnly calls are made about A alone.
	ownOnly bool
}

// readingTools are parts of the names of the tools that change nothing.
var readingTools = []string{"_get_", "_list_", "_search", "_render_"}

// connect opens an MCP session with cred.
func (w *world) connect(t *testing.T, cred credential) *mcp.ClientSession {
	t.Helper()
	session, err := w.tryConnect(t, cred)
	require.NoError(t, err)
	return session
}

func (w *world) tryConnect(t *testing.T, cred credential) (*mcp.ClientSession, error) {
	t.Helper()
	client := mcp.NewClient(&mcp.Implementation{Name: "isolation", Version: "1.0.0"}, nil)
	session, err := client.Connect(t.Context(), &mcp.StreamableClientTransport{
		Endpoint:             w.baseURL + mcpPath,
		HTTPClient:           &http.Client{Transport: bearer(cred.bearer)},
		DisableStandaloneSSE: true,
	}, nil)
	if err != nil {
		return nil, err
	}
	t.Cleanup(func() {
		if err := session.Close(); err != nil {
			t.Logf("closing the MCP session: %v", err) // the server may be gone already
		}
	})
	return session, nil
}

type bearer string

func (b bearer) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.Header.Set("Authorization", "Bearer "+string(b))
	return http.DefaultTransport.RoundTrip(r)
}

func listTools(t *testing.T, session *mcp.ClientSession) []*mcp.Tool {
	t.Helper()
	list, err := session.ListTools(t.Context(), nil)
	require.NoError(t, err)
	require.Empty(t, list.NextCursor, "the tools come in pages; teach the suite to read them all")
	require.NotEmpty(t, list.Tools)
	return list.Tools
}

// noTeam stands for a call that names no team, although the tool may take one.
const noTeam kind = ""

// teamNames say in the name of a call how it names the team.
var teamNames = map[kind]string{teamSlug: " (team by slug)", noTeam: " (no team)"}

// toolShape is what buildTool reads off a tool's input schema.
type toolShape struct {
	tool       *mcp.Tool
	schema     object
	properties object
	mandatory  []any
	takesTeam  bool
	reads      bool
}

// buildTool returns the calls to make for a tool. Where it takes a team, each
// call is made with the team's ID, with its slug, and, if the tool allows it,
// without a team.
func buildTool(t *testing.T, sessions map[string]*mcp.ClientSession, tool *mcp.Tool) []operation {
	t.Helper()
	shape := newToolShape(t, tool)
	calls := shape.calls(t)
	teams := shape.teams()
	var operations []operation
	for _, call := range slices.Concat(calls, shape.filterCalls(t, calls)) {
		for _, team := range teams {
			operations = append(operations, shape.operation(t, sessions, call, team))
		}
	}
	return operations
}

// newToolShape decodes the input schema of tool.
func newToolShape(t *testing.T, tool *mcp.Tool) toolShape {
	t.Helper()
	raw, err := json.Marshal(tool.InputSchema)
	require.NoError(t, err)
	var schema object
	require.NoError(t, json.Unmarshal(raw, &schema))
	properties, _ := schema["properties"].(object)
	_, takesTeam := properties["team_id"]
	mandatory, _ := schema["required"].([]any)
	return toolShape{
		tool:       tool,
		schema:     schema,
		properties: properties,
		mandatory:  mandatory,
		takesTeam:  takesTeam,
		reads:      slices.ContainsFunc(readingTools, func(part string) bool { return strings.Contains(tool.Name, part) }),
	}
}

// teams says how each call names the team: by ID, by slug and, where the team
// is optional, not at all.
func (s toolShape) teams() []kind {
	if !s.takesTeam {
		return []kind{noTeam}
	}
	if !slices.Contains(s.mandatory, any("team_id")) {
		return []kind{teamID, teamSlug, noTeam}
	}
	return []kind{teamID, teamSlug}
}

// calls returns the entries of toolCalls for the tool, or one call with no
// chosen arguments, and checks that every identifier the tool takes is sent.
func (s toolShape) calls(t *testing.T) []toolCall {
	t.Helper()
	calls := toolCalls[s.tool.Name]
	if calls == nil {
		return []toolCall{{}}
	}
	for name, property := range s.properties {
		known := name == "team_id" || notFilters[name] != "" || sendsArgument(calls, name)
		require.Truef(t, known || !(&builder{}).isIdentifier(name, property.(object)),
			"%s: no entry of toolCalls sends %q", s.tool.Name, name)
	}
	return calls
}

// sendsArgument says whether one of calls chooses a value for name.
func sendsArgument(calls []toolCall, name string) bool {
	return slices.ContainsFunc(calls, func(call toolCall) bool { return call.args[name] != nil })
}

// filterCalls returns, for a tool that changes nothing, one more call for each
// filter it takes.
func (s toolShape) filterCalls(t *testing.T, calls []toolCall) []toolCall {
	t.Helper()
	if !s.reads {
		return nil
	}
	var filters []toolCall
	for _, name := range slices.Sorted(maps.Keys(s.properties)) {
		property := s.properties[name].(object)
		sampler := &builder{t: t, op: restOperation{id: s.tool.Name}, filter: name}
		if sendsArgument(calls, name) || slices.Contains(s.mandatory, any(name)) || notFilters[name] != "" || sampler.isIdentifier(name, property) {
			continue
		}
		args := object{name: sampler.sample(name, property)}
		maps.Copy(args, calls[0].args)
		filters = append(filters, toolCall{name: "with " + name, args: args, ownOnly: true})
	}
	return filters
}

// callValues returns the values chosen for call, with the team named as team.
func (s toolShape) callValues(t *testing.T, call toolCall, team kind) object {
	t.Helper()
	values := maps.Clone(call.args)
	if values == nil {
		values = object{}
	}
	if s.takesTeam {
		values["team_id"] = team
		if team == noTeam {
			values["team_id"] = nil
		}
	}
	for _, name := range []string{"id", "slug"} {
		_, takes := s.properties[name]
		_, given := values[name]
		require.Falsef(t, takes && !given && len(toolCalls[s.tool.Name]) == 0 && !strings.Contains(s.tool.Name, "_create_"),
			"%s: say in toolCalls what %q refers to", s.tool.Name, name)
	}
	return values
}

// operation builds the operation that makes call with the team named as team.
func (s toolShape) operation(t *testing.T, sessions map[string]*mcp.ClientSession, call toolCall, team kind) operation {
	t.Helper()
	name := s.tool.Name
	b := &builder{t: t, op: restOperation{id: name, method: "MCP", path: name}, values: map[string]object{}}
	b.values[name] = s.callValues(t, call, team)
	arguments := b.toolArguments(s.schema)
	return operation{
		id:       name,
		ownOnly:  call.ownOnly,
		name:     strings.TrimSpace(name + " " + call.name + teamNames[team]),
		slots:    b.slots,
		scoped:   team != noTeam && len(b.slots) > 0 && arguments["team_id"] == hole(0),
		readOnly: s.reads,
		send: func(t *testing.T, cred credential, ids []string) response {
			t.Helper()
			return callTool(t, sessions[cred.name], name, fill(arguments, ids))
		},
	}
}

// toolArguments makes up the arguments of a call. The team comes first.
func (b *builder) toolArguments(schema object) object {
	properties, _ := schema["properties"].(object)
	required, _ := schema["required"].([]any)
	names := make([]string, 0, len(properties))
	for name := range properties {
		names = append(names, name)
	}
	slices.SortFunc(names, func(x, y string) int {
		if (x == "team_id") != (y == "team_id") {
			if x == "team_id" {
				return -1
			}
			return 1
		}
		return strings.Compare(x, y)
	})
	arguments := object{}
	_, chosen := toolCalls[b.op.id]
	for _, name := range names {
		property := properties[name].(object)
		value, given := b.values[b.op.id][name]
		if given && value == nil {
			continue
		}
		identifier := b.isIdentifier(name, property) && !chosen
		if given || slices.Contains(required, any(name)) || identifier {
			arguments[name] = b.sample(name, property)
		}
	}
	return arguments
}

func callTool(t *testing.T, session *mcp.ClientSession, name string, arguments any) response {
	t.Helper()
	result, err := session.CallTool(t.Context(), &mcp.CallToolParams{Name: name, Arguments: arguments})
	if err != nil {
		return response{status: http.StatusBadRequest, body: err.Error()}
	}
	body, err := json.Marshal(result)
	require.NoError(t, err)
	if result.IsError {
		return response{status: http.StatusForbidden, body: string(body)}
	}
	return response{status: http.StatusOK, body: string(body)}
}

// promptOperations are the prompts of the MCP protocol: every session gets the
// exposed prompts of its user when it connects.
func (w *world) promptOperations() []operation {
	return []operation{
		{
			id: "prompts/list", name: "prompts/list", readOnly: true,
			send: func(t *testing.T, cred credential, _ []string) response {
				t.Helper()
				list, err := w.connect(t, cred).ListPrompts(t.Context(), nil)
				return protocolAnswer(t, list, err)
			},
		},
		{
			id: "prompts/get", name: "prompts/get", readOnly: true, slots: []slot{{name: "name", kind: promptSlug}},
			send: func(t *testing.T, cred credential, ids []string) response {
				t.Helper()
				prompt, err := w.connect(t, cred).GetPrompt(t.Context(), &mcp.GetPromptParams{
					Name: ids[0], Arguments: map[string]string{w.a.marker: "isolation", w.b.marker: "isolation"},
				})
				return protocolAnswer(t, prompt, err)
			},
		},
	}
}

func protocolAnswer(t *testing.T, answer any, err error) response {
	t.Helper()
	if err != nil {
		return response{status: http.StatusBadRequest, body: err.Error()}
	}
	body, err := json.Marshal(answer)
	require.NoError(t, err)
	return response{status: http.StatusOK, body: string(body)}
}

// TestMCPSharedTeams verifies MCP shared-team read access, write refusal,
// discovery, search-to-get round trip, slug precedence, manager overlap,
// cross-org binding, suspended-org refusal, and share revocation end-to-end
// against PostgreSQL and the real StreamableHTTP MCP server (#1710).
//
//nolint:funlen // cohesive end-to-end MCP shared-team journey covering every acceptance criterion
func TestMCPSharedTeams(t *testing.T) {
	freshDatabase(t)
	w := &world{baseURL: "http://localhost:" + freePort(t)}
	cfg := loadConfig(t, w.baseURL)
	exec(t, `INSERT INTO instance_auth_policy (password_login_enabled, registration_mode) VALUES (true, 'open')`)
	w.start(t, cfg)

	owner := w.signIn(t, "mcp-share-owner")
	reader := w.signIn(t, "mcp-share-reader")
	manager := w.signIn(t, "mcp-share-manager")

	var orgA string
	require.NoError(t, integrationDB.QueryRow(`SELECT id FROM organizations WHERE is_default`).Scan(&orgA))
	const (
		orgB         = "bbbbbbbb-1710-4000-8000-000000000001"
		sourceTeam   = "bbbbbbbb-1710-4000-8000-000000000002"
		targetTeam   = "bbbbbbbb-1710-4000-8000-000000000003"
		unsharedTeam = "bbbbbbbb-1710-4000-8000-000000000004"
		chainedTeam  = "bbbbbbbb-1710-4000-8000-000000000005"
		readerPrivB  = "bbbbbbbb-1710-4000-8000-000000000006"
		sourceProj   = "bbbbbbbb-1710-4000-8000-000000000010"
		chainedProj  = "bbbbbbbb-1710-4000-8000-000000000011"
		sharedArtID  = "bbbbbbbb-1710-4000-8000-000000000020"
		sharedMemID  = "bbbbbbbb-1710-4000-8000-000000000021"
		sharedBpID   = "bbbbbbbb-1710-4000-8000-000000000022"
		sharedPrmID  = "bbbbbbbb-1710-4000-8000-000000000023"
		chainedArtID = "bbbbbbbb-1710-4000-8000-000000000024"
		sharedFeedID = "bbbbbbbb-1710-4000-8000-000000000030"
	)

	exec(t, `INSERT INTO organizations (id, name, slug) VALUES ($1, 'MCP Share Org B', 'mcp-share-org-b')`, orgB)
	exec(t, `INSERT INTO organization_members (organization_id, user_id, role) VALUES
		($1, $2, 'owner'), ($1, $3, 'member'), ($1, $4, 'admin')`,
		orgB, owner.id, reader.id, manager.id)
	exec(t, `INSERT INTO teams (id, organization_id, owner_id, name, slug, is_personal) VALUES
		($1, $6, $7, 'Org Brain Team', 'org-brain', false),
		($2, $6, $7, 'Product Squad', 'product-squad', false),
		($3, $6, $7, 'Private Ops', 'private-ops', false),
		($4, $6, $7, 'Chained Only', 'chained-only', false),
		($5, $6, $8, 'Private Workspace', 'private-workspace', true)`,
		sourceTeam, targetTeam, unsharedTeam, chainedTeam, readerPrivB, orgB, owner.id, reader.id)
	exec(t, `INSERT INTO team_members (team_id, organization_id, user_id, role) VALUES
		($1, $6, $7, 'owner'),
		($2, $6, $7, 'owner'),
		($2, $6, $8, 'member'),
		($2, $6, $9, 'member'),
		($3, $6, $7, 'owner'),
		($4, $6, $7, 'owner'),
		($5, $6, $8, 'owner')`,
		sourceTeam, targetTeam, unsharedTeam, chainedTeam, readerPrivB, orgB, owner.id, reader.id, manager.id)
	// Share sourceTeam -> targetTeam, and chainedTeam -> sourceTeam (must NOT transitively leak to targetTeam).
	exec(t, `INSERT INTO team_shares (organization_id, source_team_id, target_team_id, created_by) VALUES
		($1, $2, $3, $5),
		($1, $4, $2, $5)`,
		orgB, sourceTeam, targetTeam, chainedTeam, owner.id)
	exec(t, `INSERT INTO projects (id, user_id, team_id, name, slug, description) VALUES
		($1, $3, $4, 'Org Architecture Handbook', 'org-arch-handbook', 'Shared architecture standards'),
		($2, $3, $5, 'Chained Project', 'chained-project', 'Should not chain transitively')`,
		sourceProj, chainedProj, owner.id, sourceTeam, chainedTeam)
	exec(t, `INSERT INTO artifacts (id, user_id, team_id, project_id, title, slug, content, status, type, metadata) VALUES
		($1, $3, $4, $5, 'Shared Architecture Spec', 'shared-arch-spec', 'zephyr-shared-sentinel-content', 'active', 'general', '{"scope":"org"}'::jsonb),
		($2, $3, $6, $7, 'Chained Spec', 'chained-spec', 'zephyr-chained-sentinel-content', 'active', 'general', '{}'::jsonb)`,
		sharedArtID, chainedArtID, owner.id, sourceTeam, sourceProj, chainedTeam, chainedProj)
	exec(t, `INSERT INTO memories (id, user_id, team_id, project_id, text, status, metadata) VALUES
		($1, $2, $3, $4, 'Shared org memory note', 'active', '{"env":"prod"}'::jsonb)`,
		sharedMemID, owner.id, sourceTeam, sourceProj)
	exec(t, `INSERT INTO blueprints (id, user_id, team_id, project_id, title, slug, path, content, status, type, metadata) VALUES
		($1, $2, $3, $4, 'Shared Coding Rules', 'shared-coding-rules', 'shared-coding-rules.md', 'Always write tests', 'active', 'general', '{}'::jsonb)`,
		sharedBpID, owner.id, sourceTeam, sourceProj)
	exec(t, `INSERT INTO prompts (id, user_id, team_id, project_id, name, slug, body, description, status, mcp_expose) VALUES
		($1, $2, $3, $4, 'Shared Greeting', 'shared-greeting', 'Hello {{name}} from org brain', 'Shared prompt', 'published', true)`,
		sharedPrmID, owner.id, sourceTeam, sourceProj)
	exec(t, `INSERT INTO feeds (id, team_id, name, description, created_by_user_id) VALUES
		($1, $2, 'General', 'Team feed', $3)`,
		sharedFeedID, sourceTeam, owner.id)

	readerTokenA := w.oauthToken(t, reader, orgA)
	readerTokenB := w.oauthToken(t, reader, orgB)
	managerTokenB := w.oauthToken(t, manager, orgB)

	readerSessionA := w.connect(t, readerTokenA)
	readerSessionB := w.connect(t, readerTokenB)
	managerSessionB := w.connect(t, managerTokenB)

	// Helper to call an MCP tool and decode its text JSON payload.
	callJSON := func(t *testing.T, sess *mcp.ClientSession, name string, args map[string]any, dst any) {
		t.Helper()
		res, err := sess.CallTool(t.Context(), &mcp.CallToolParams{Name: name, Arguments: args})
		require.NoError(t, err, "tool %s protocol error", name)
		require.False(t, res.IsError, "tool %s unexpected tool error: %+v", name, res.Content)
		require.NotEmpty(t, res.Content)
		tc, ok := res.Content[0].(*mcp.TextContent)
		require.True(t, ok)
		if dst != nil {
			require.NoError(t, json.Unmarshal([]byte(tc.Text), dst), tc.Text)
		}
	}
	callErrText := func(t *testing.T, sess *mcp.ClientSession, name string, args map[string]any) string {
		t.Helper()
		res, err := sess.CallTool(t.Context(), &mcp.CallToolParams{Name: name, Arguments: args})
		require.NoError(t, err, "tool %s protocol error", name)
		require.True(t, res.IsError, "expected tool %s to return an error", name)
		require.NotEmpty(t, res.Content)
		tc, ok := res.Content[0].(*mcp.TextContent)
		require.True(t, ok)
		return tc.Text
	}

	// 1. Discovery (vibexp_io_list_teams_and_projects): no-query listing, query search, and team_id listing.
	var listResp struct {
		Teams []struct {
			UUID         string `json:"uuid"`
			Slug         string `json:"slug"`
			Access       string `json:"access"`
			ProjectCount int    `json:"project_count"`
			Projects     []struct {
				ID   string `json:"id"`
				Slug string `json:"slug"`
			} `json:"projects"`
		} `json:"teams"`
	}
	callJSON(t, readerSessionB, "vibexp_io_list_teams_and_projects", map[string]any{}, &listResp)
	accessByTeam := map[string]string{}
	for _, tm := range listResp.Teams {
		accessByTeam[tm.UUID] = tm.Access
	}
	assert.Equal(t, "write", accessByTeam[targetTeam])
	assert.Equal(t, "write", accessByTeam[readerPrivB])
	assert.Equal(t, "read", accessByTeam[sourceTeam])
	assert.NotContains(t, accessByTeam, unsharedTeam)
	assert.NotContains(t, accessByTeam, chainedTeam)

	// Query matching a project in the shared team returns the shared team marked read with that project nested.
	var queryResp struct {
		Teams []struct {
			UUID     string `json:"uuid"`
			Access   string `json:"access"`
			Projects []struct {
				ID   string `json:"id"`
				Slug string `json:"slug"`
			} `json:"projects"`
		} `json:"teams"`
	}
	callJSON(t, readerSessionB, "vibexp_io_list_teams_and_projects", map[string]any{"query": "Architecture Handbook"}, &queryResp)
	require.Len(t, queryResp.Teams, 1)
	assert.Equal(t, sourceTeam, queryResp.Teams[0].UUID)
	assert.Equal(t, "read", queryResp.Teams[0].Access)
	require.Len(t, queryResp.Teams[0].Projects, 1)
	assert.Equal(t, sourceProj, queryResp.Teams[0].Projects[0].ID)

	// Direct team_id lookup by slug lists the shared team's projects marked read.
	var byTeamResp struct {
		Teams []struct {
			UUID     string `json:"uuid"`
			Access   string `json:"access"`
			Projects []struct {
				ID string `json:"id"`
			} `json:"projects"`
		} `json:"teams"`
	}
	callJSON(t, readerSessionB, "vibexp_io_list_teams_and_projects", map[string]any{"team_id": "org-brain"}, &byTeamResp)
	require.Len(t, byTeamResp.Teams, 1)
	assert.Equal(t, sourceTeam, byTeamResp.Teams[0].UUID)
	assert.Equal(t, "read", byTeamResp.Teams[0].Access)
	require.Len(t, byTeamResp.Teams[0].Projects, 1)
	assert.Equal(t, sourceProj, byTeamResp.Teams[0].Projects[0].ID)

	// 2. Acceptance criterion #1: search member team -> receive shared hit with team_id -> fetch with get_resource.
	var searchResp struct {
		Results []struct {
			Type      string `json:"type"`
			ID        string `json:"id"`
			Slug      string `json:"slug"`
			TeamID    string `json:"team_id"`
			ProjectID string `json:"project_id"`
			Shared    bool   `json:"shared"`
		} `json:"results"`
	}
	callJSON(t, readerSessionB, "vibexp_io_search", map[string]any{
		"team_id": "product-squad",
		"query":   "zephyr-shared-sentinel-content",
	}, &searchResp)
	require.Len(t, searchResp.Results, 1)
	hit := searchResp.Results[0]
	assert.Equal(t, sourceTeam, hit.TeamID)
	assert.True(t, hit.Shared)
	assert.Equal(t, "shared-arch-spec", hit.Slug)

	var fetchedArt struct {
		ID      string `json:"id"`
		Content string `json:"content"`
	}
	callJSON(t, readerSessionB, "vibexp_io_get_resource", map[string]any{
		"team_id":       hit.TeamID,
		"resource_type": "artifact",
		"project_id":    hit.ProjectID,
		"slug":          hit.Slug,
	}, &fetchedArt)
	assert.Equal(t, sharedArtID, fetchedArt.ID)
	assert.Equal(t, "zephyr-shared-sentinel-content", fetchedArt.Content)

	// 3. Direct search inside the shared team succeeds and does NOT transitively chain to chainedTeam.
	var directSearchResp struct {
		Results []struct {
			TeamID string `json:"team_id"`
		} `json:"results"`
	}
	callJSON(t, readerSessionB, "vibexp_io_search", map[string]any{
		"team_id": "org-brain",
		"query":   "zephyr-chained-sentinel-content",
	}, &directSearchResp)
	assert.Empty(t, directSearchResp.Results, "direct search in a shared team must not chain transitively")

	// 4. All remaining reader-allowed MCP tools succeed on the shared team.
	callJSON(t, readerSessionB, "vibexp_io_get_resource", map[string]any{
		"team_id": "org-brain", "resource_type": "memory", "id": sharedMemID,
	}, nil)
	callJSON(t, readerSessionB, "vibexp_io_get_resource", map[string]any{
		"team_id": sourceTeam, "resource_type": "blueprint", "project_id": sourceProj, "slug": "shared-coding-rules",
	}, nil)
	callJSON(t, readerSessionB, "vibexp_io_list_resources", map[string]any{
		"team_id": "org-brain", "resource_type": "artifact", "project_id": sourceProj,
	}, nil)
	callJSON(t, readerSessionB, "vibexp_io_render_prompt", map[string]any{
		"team_id": "org-brain", "slug": "shared-greeting", "arguments": map[string]string{"name": "Ada"},
	}, nil)
	callJSON(t, readerSessionB, "vibexp_io_list_attachments", map[string]any{
		"team_id": "org-brain", "owner_type": "artifact", "owner_id": sharedArtID,
	}, nil)
	callJSON(t, readerSessionB, "vibexp_io_list_resource_metadata", map[string]any{
		"team_id": "org-brain", "resource_type": "artifact",
	}, nil)
	callJSON(t, readerSessionB, "vibexp_io_list_projects", map[string]any{
		"team_id": "org-brain",
	}, nil)
	callJSON(t, readerSessionB, "vibexp_io_list_statuses", map[string]any{
		"team_id": "org-brain",
	}, nil)

	// Shared prompts are NOT exposed as MCP prompt primitives in v1.
	promptsList, err := readerSessionB.ListPrompts(t.Context(), nil)
	require.NoError(t, err)
	for _, p := range promptsList.Prompts {
		assert.NotEqual(t, "shared-greeting", p.Name, "shared prompts must not be exposed as MCP primitives")
	}

	// 5. Every non-allowlisted MCP tool refuses a shared team with the clear read-only error (no Suggestions mention).
	allTools := listTools(t, readerSessionB)
	checkedRefused := 0
	for _, tool := range allTools {
		shape := newToolShape(t, tool)
		if !shape.takesTeam || authz.MCPToolAllowsReader(tool.Name) {
			continue
		}
		checkedRefused++
		args := map[string]any{"team_id": "org-brain"}
		for _, reqField := range shape.mandatory {
			fieldName, _ := reqField.(string)
			if fieldName == "" || fieldName == "team_id" {
				continue
			}
			prop, _ := shape.properties[fieldName].(object)
			args[fieldName] = sampleMCPArg(prop["type"])
		}
		msg := callErrText(t, readerSessionB, tool.Name, args)
		assert.Contains(t, strings.ToLower(msg), "read-only", "tool %s must return read-only error", tool.Name)
		assert.NotContains(t, strings.ToLower(msg), "suggestion", "tool %s must not reference Suggestions before #1723", tool.Name)
	}
	expectedRefused := 0
	for _, tool := range authz.RegisteredMCPTools() {
		if !authz.MCPToolAllowsReader(tool) {
			expectedRefused++
		}
	}
	require.NotZero(t, expectedRefused)
	assert.Equal(t, expectedRefused, checkedRefused)

	// 6. Org manager overlap: manager_shared reads shared team and gets read-only on writes;
	//    pure manager on unsharedTeam gets generic access denied even on read tools.
	callJSON(t, managerSessionB, "vibexp_io_list_projects", map[string]any{"team_id": "org-brain"}, nil)
	mgrWriteErr := callErrText(t, managerSessionB, "vibexp_io_list_feeds", map[string]any{"team_id": "org-brain"})
	assert.Contains(t, strings.ToLower(mgrWriteErr), "read-only")

	pureMgrErr := callErrText(t, managerSessionB, "vibexp_io_list_projects", map[string]any{"team_id": "private-ops"})
	assert.Contains(t, pureMgrErr, "Access denied")
	assert.NotContains(t, strings.ToLower(pureMgrErr), "read-only")

	// 7. Cross-organization credential binding (#1769): Org A token cannot discover or read Org B's shared team.
	var orgAList struct {
		Teams []struct {
			UUID string `json:"uuid"`
		} `json:"teams"`
	}
	callJSON(t, readerSessionA, "vibexp_io_list_teams_and_projects", map[string]any{}, &orgAList)
	for _, tm := range orgAList.Teams {
		assert.NotEqual(t, sourceTeam, tm.UUID)
	}
	crossOrgErr := callErrText(t, readerSessionA, "vibexp_io_list_projects", map[string]any{"team_id": sourceTeam})
	assert.Contains(t, crossOrgErr, "Access denied")
	crossOrgSlugErr := callErrText(t, readerSessionA, "vibexp_io_list_projects", map[string]any{"team_id": "org-brain"})
	assert.Contains(t, crossOrgSlugErr, "Access denied")

	// 8. Slug precedence within an organization: member team wins over shared team.
	exec(t, `UPDATE teams SET slug = 'org-brain' WHERE id = $1`, readerPrivB)
	var prefResp struct {
		Teams []struct {
			UUID   string `json:"uuid"`
			Access string `json:"access"`
		} `json:"teams"`
	}
	callJSON(t, readerSessionB, "vibexp_io_list_teams_and_projects", map[string]any{"team_id": "org-brain"}, &prefResp)
	require.Len(t, prefResp.Teams, 1)
	assert.Equal(t, readerPrivB, prefResp.Teams[0].UUID, "member team must win over shared team on slug lookup")
	assert.Equal(t, "write", prefResp.Teams[0].Access)
	// Restore personal slug for the remaining checks.
	exec(t, `UPDATE teams SET slug = 'private-workspace' WHERE id = $1`, readerPrivB)

	// 9. Removing the share takes effect on the very next call of the live MCP session.
	exec(t, `DELETE FROM team_shares WHERE organization_id = $1 AND source_team_id = $2`, orgB, sourceTeam)
	revokedErr := callErrText(t, readerSessionB, "vibexp_io_list_projects", map[string]any{"team_id": sourceTeam})
	assert.Contains(t, revokedErr, "Access denied")

	// 10. Suspended organization (#1780) denies MCP requests for that organization at HTTP level (403 Forbidden).
	exec(t, `UPDATE organizations SET status = 'suspended' WHERE id = $1`, orgB)
	_, susErr := readerSessionB.CallTool(t.Context(), &mcp.CallToolParams{
		Name:      "vibexp_io_list_projects",
		Arguments: map[string]any{"team_id": targetTeam},
	})
	require.Error(t, susErr, "suspended organization must refuse MCP calls")
	assert.Contains(t, susErr.Error(), "Forbidden")
	exec(t, `UPDATE organizations SET status = 'active' WHERE id = $1`, orgB)
}

func sampleMCPArg(raw any) any {
	typ, ok := raw.(string)
	if !ok {
		if list, isSlice := raw.([]any); isSlice {
			for _, item := range list {
				if s, isStr := item.(string); isStr && s != "null" {
					typ = s
					break
				}
			}
		}
	}
	switch typ {
	case "integer", "number":
		return 1
	case "boolean":
		return true
	case "array":
		return []string{}
	case "object":
		return map[string]any{}
	default:
		return "placeholder"
	}
}
