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
	"github.com/stretchr/testify/require"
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
