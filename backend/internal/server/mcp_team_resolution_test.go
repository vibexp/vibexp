package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/vibexp/vibexp/internal/authz"
	"github.com/vibexp/vibexp/internal/config"
	"github.com/vibexp/vibexp/internal/models"
	"github.com/vibexp/vibexp/internal/repositories"
	repomocks "github.com/vibexp/vibexp/internal/repositories/mocks"
	"github.com/vibexp/vibexp/internal/services"
	"github.com/vibexp/vibexp/internal/services/mocks"
)

// Canonical fixtures used across team-scoped MCP tool tests.
const (
	testMemberUserID  = "user-member"
	testTeamUUID      = "550e8400-e29b-41d4-a716-446655440000"
	testTeamSlug      = "acme-team"
	testOtherTeamUUID = "550e8400-e29b-41d4-a716-44665544ffff"
	testOtherTeamSlug = "other-team"
)

// newServerWithNullLogger builds a *Server with a silent logger for tests.
func newServerWithNullLogger(t *testing.T) *Server {
	t.Helper()
	cfg := &config.Config{}
	logger := slog.New(slog.DiscardHandler)
	return New("8080", nil, "test-api-key", cfg, logger)
}

// stubTeamResolution builds the TeamRepository mock resolveTeam resolves team_id
// through, standing in for the single membership query: an identifier
// matching one of the given teams by UUID or slug resolves, anything else gets
// ErrTeamNotFound exactly as the real query's no-rows path does. This is the
// only dependency resolveTeam has, so it is enough to drive membership
// resolution in tool tests.
//
// The expectation is optional (.Maybe()) because some tool tests (e.g. missing
// team_id) reject before resolveTeam reaches the repository.
func stubTeamResolution(t *testing.T, teams []models.Team) *repomocks.MockTeamRepository {
	t.Helper()
	repo := repomocks.NewMockTeamRepository(t)
	repo.On("ResolveByIdentifier", mock.Anything, testMemberUserID, mock.Anything, mock.AnythingOfType("string")).
		Return(func(_ context.Context, _, _, identifier string) (*models.Team, error) {
			for i := range teams {
				if teams[i].ID == identifier || teams[i].Slug == identifier {
					return &teams[i], nil
				}
			}
			return nil, repositories.ErrTeamNotFound
		}).Maybe()
	return repo
}

// stubListTeams configures a MockTeamServiceInterface so ListTeams returns the
// given teams for testMemberUserID (single page). Team resolution no longer goes
// through ListTeams (#812) — this is for the surfaces that genuinely enumerate a
// user's teams: the list_teams tool and prompt-primitive registration.
func stubListTeams(m *mocks.MockTeamServiceInterface, teams []models.Team) {
	m.On("ListTeams", mock.Anything, testMemberUserID, mock.AnythingOfType("int"), mock.AnythingOfType("int")).
		Return(&models.TeamListResponse{
			Teams:      teams,
			TotalCount: len(teams),
			Page:       1,
			PageSize:   100,
		}, nil).Maybe()
}

// memberTeam returns the single team the member user belongs to.
func memberTeam() models.Team {
	return models.Team{ID: testTeamUUID, Name: "Acme Team", Slug: testTeamSlug}
}

func TestResolveTeam_MatchesByUUID(t *testing.T) {
	srv := newServerWithNullLogger(t)
	teamRepo := stubTeamResolution(t, []models.Team{memberTeam()})
	srv.container = &TestContainer{TeamRepositoryMock: teamRepo}

	access, errResult := srv.resolveTeam(context.Background(), testMemberUserID, testTeamUUID, "vibexp_io_search")

	assert.Nil(t, errResult)
	assert.Equal(t, testTeamUUID, access.TeamID)
	assert.True(t, access.IsMember())
	// The whole point of #812: one lookup, never a page-through of every team.
	teamRepo.AssertNumberOfCalls(t, "ResolveByIdentifier", 1)
}

func TestResolveTeam_MatchesBySlug(t *testing.T) {
	srv := newServerWithNullLogger(t)
	teamRepo := stubTeamResolution(t, []models.Team{memberTeam()})
	srv.container = &TestContainer{TeamRepositoryMock: teamRepo}

	access, errResult := srv.resolveTeam(context.Background(), testMemberUserID, testTeamSlug, "vibexp_io_search")

	assert.Nil(t, errResult)
	assert.Equal(t, testTeamUUID, access.TeamID, "slug must resolve to the canonical UUID")
	assert.True(t, access.IsMember())
	teamRepo.AssertNumberOfCalls(t, "ResolveByIdentifier", 1)
}

// TestResolveTeam_SingleQueryRegardlessOfTeamCount pins the acceptance criterion
// directly: membership in many teams must still cost exactly one lookup. The old
// implementation paged ListTeams, so its call count grew with the team count.
func TestResolveTeam_SingleQueryRegardlessOfTeamCount(t *testing.T) {
	srv := newServerWithNullLogger(t)
	teams := make([]models.Team, 0, 250)
	for i := range 250 {
		teams = append(teams, models.Team{
			ID:   fmt.Sprintf("550e8400-e29b-41d4-a716-4466554400%03d", i),
			Slug: fmt.Sprintf("team-%03d", i),
		})
	}
	teams = append(teams, memberTeam())
	teamRepo := stubTeamResolution(t, teams)
	srv.container = &TestContainer{TeamRepositoryMock: teamRepo}

	access, errResult := srv.resolveTeam(context.Background(), testMemberUserID, testTeamSlug, "vibexp_io_search")

	assert.Nil(t, errResult)
	assert.Equal(t, testTeamUUID, access.TeamID)
	teamRepo.AssertNumberOfCalls(t, "ResolveByIdentifier", 1)
}

func TestResolveTeam_NonMemberDenied(t *testing.T) {
	srv := newServerWithNullLogger(t)
	// The user only belongs to their own team; a different team's UUID must not resolve.
	teamRepo := stubTeamResolution(t, []models.Team{memberTeam()})
	srv.container = &TestContainer{TeamRepositoryMock: teamRepo}

	access, errResult := srv.resolveTeam(context.Background(), testMemberUserID, testOtherTeamUUID, "vibexp_io_search")

	require.NotNil(t, errResult)
	assert.True(t, errResult.IsError)
	assert.Empty(t, access.TeamID)
	assertGenericAccessDenied(t, errResult)
}

func TestResolveTeam_NonMemberSlugDenied(t *testing.T) {
	srv := newServerWithNullLogger(t)
	teamRepo := stubTeamResolution(t, []models.Team{memberTeam()})
	srv.container = &TestContainer{TeamRepositoryMock: teamRepo}

	access, errResult := srv.resolveTeam(context.Background(), testMemberUserID, testOtherTeamSlug, "vibexp_io_search")

	require.NotNil(t, errResult)
	assert.True(t, errResult.IsError)
	assert.Empty(t, access.TeamID)
	assertGenericAccessDenied(t, errResult)
}

func TestResolveTeam_EmptyIdentifier(t *testing.T) {
	srv := newServerWithNullLogger(t)
	teamRepo := stubTeamResolution(t, []models.Team{memberTeam()})
	srv.container = &TestContainer{TeamRepositoryMock: teamRepo}

	access, errResult := srv.resolveTeam(context.Background(), testMemberUserID, "  ", "vibexp_io_search")

	require.NotNil(t, errResult)
	assert.True(t, errResult.IsError)
	assert.Empty(t, access.TeamID)
	text := extractText(t, errResult)
	assert.Contains(t, text, "team_id is required")
	// The full merged-tool name, not the bare "vibexp_io_list_teams" prefix it
	// contains — otherwise this assertion cannot tell the deprecated tool from
	// its replacement (#815).
	assert.Contains(t, text, "vibexp_io_list_teams_and_projects")
	// Membership lookup must not even be attempted for empty input.
	teamRepo.AssertNotCalled(t, "ResolveByIdentifier")
}

// TestResolveTeam_RepositoryError_GenericDenied covers the infrastructure-failure
// arm. It must be byte-identical to the not-found arm — see
// TestResolveTeam_FailureModesAreIndistinguishable.
func TestResolveTeam_RepositoryError_GenericDenied(t *testing.T) {
	srv := newServerWithNullLogger(t)
	teamRepo := repomocks.NewMockTeamRepository(t)
	teamRepo.On("ResolveByIdentifier", mock.Anything, testMemberUserID, "", testTeamUUID).
		Return(nil, errors.New("db error"))
	srv.container = &TestContainer{TeamRepositoryMock: teamRepo}

	access, errResult := srv.resolveTeam(context.Background(), testMemberUserID, testTeamUUID, "vibexp_io_search")

	require.NotNil(t, errResult)
	assert.True(t, errResult.IsError)
	assert.Empty(t, access.TeamID)
	assertGenericAccessDenied(t, errResult)
}

// TestResolveTeam_FailureModesAreIndistinguishable is the anti-enumeration
// guarantee stated as one assertion: a nonexistent team, a team the user is not
// a member of, and an infrastructure failure must all produce the SAME text, so
// no caller can probe for the existence of teams it cannot see. Comparing the
// three against each other (not each against a literal) is what makes it fail if
// any single arm is later given its own message.
func TestResolveTeam_FailureModesAreIndistinguishable(t *testing.T) {
	resolveWith := func(t *testing.T, identifier string, ret func() (*models.Team, error)) string {
		t.Helper()
		srv := newServerWithNullLogger(t)
		teamRepo := repomocks.NewMockTeamRepository(t)
		teamRepo.On("ResolveByIdentifier", mock.Anything, testMemberUserID, "", identifier).
			Return(func(context.Context, string, string, string) (*models.Team, error) { return ret() })
		srv.container = &TestContainer{TeamRepositoryMock: teamRepo}

		access, errResult := srv.resolveTeam(context.Background(), testMemberUserID, identifier, "vibexp_io_search")
		require.NotNil(t, errResult)
		assert.Empty(t, access.TeamID)
		return extractText(t, errResult)
	}

	notFound := resolveWith(t, testOtherTeamUUID, func() (*models.Team, error) {
		return nil, repositories.ErrTeamNotFound
	})
	nonMember := resolveWith(t, testOtherTeamSlug, func() (*models.Team, error) {
		return nil, repositories.ErrTeamNotFound
	})
	infraError := resolveWith(t, testTeamUUID, func() (*models.Team, error) {
		return nil, errors.New("connection refused")
	})

	assert.Equal(t, notFound, nonMember, "not-found and non-member must be indistinguishable")
	assert.Equal(t, notFound, infraError, "an infrastructure failure must not be distinguishable either")
}

// assertGenericAccessDenied verifies the result is the generic, anti-enumeration
// access-denied message that nudges the model to list_teams and does not reveal
// whether the team exists.
func assertGenericAccessDenied(t *testing.T, res *mcp.CallToolResult) {
	t.Helper()
	text := extractText(t, res)
	assert.Contains(t, text, "Access denied")
	assert.Contains(t, text, "vibexp_io_list_teams_and_projects")
}

// fixedTeamAccess is a stub TeamAccessResolver returning one fixed level.
type fixedTeamAccess struct {
	level services.TeamAccessLevel
	role  models.TeamMemberRole
}

func (f fixedTeamAccess) ResolveTeamAccess(_ context.Context, userID, teamID string) (services.TeamAccess, error) {
	return services.TeamAccess{UserID: userID, TeamID: teamID, Level: f.level, Role: f.role}, nil
}

// TestResolveTeam_ShareReaderAllowlist verifies share readers (both pure shared
// and manager_shared) are admitted to reader-allowed tools and refused with the
// generic read-only error (without referencing Suggestions) on every other tool,
// while pure org managers on unshared teams remain refused everywhere (#1710).
func TestResolveTeam_ShareReaderAllowlist(t *testing.T) {
	for _, tc := range []struct {
		name  string
		level services.TeamAccessLevel
		role  models.TeamMemberRole
	}{
		{"pure share reader", services.TeamAccessShared, ""},
		{"manager_shared", services.TeamAccessManagerShared, authz.RoleManager},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv := newServerWithNullLogger(t)
			srv.container = &TestContainer{
				TeamRepositoryMock: stubTeamResolution(t, []models.Team{memberTeam()}),
				TeamAccessMock:     fixedTeamAccess{level: tc.level, role: tc.role},
			}

			for _, tool := range authz.RegisteredMCPTools() {
				access, errResult := srv.resolveTeam(context.Background(), testMemberUserID, testTeamSlug, tool)
				if authz.MCPToolAllowsReader(tool) {
					require.Nil(t, errResult, "reader-allowed tool %q must admit %s", tool, tc.name)
					assert.Equal(t, testTeamUUID, access.TeamID)
					assert.Equal(t, tc.level, access.Level)
					assert.True(t, access.IsShareReader())
				} else {
					require.NotNil(t, errResult, "non-allowlisted tool %q must refuse %s", tool, tc.name)
					assert.True(t, errResult.IsError)
					assert.Empty(t, access.TeamID)
					text := extractText(t, errResult)
					assert.Equal(t, sharedTeamReadOnlyText, text)
					assert.NotContains(t, text, "suggestion", "do not reference Suggestions before #1723")
					assert.NotContains(t, text, "Suggestion", "do not reference Suggestions before #1723")
				}
			}
		})
	}

	t.Run("pure org manager on unshared team is refused on every tool", func(t *testing.T) {
		srv := newServerWithNullLogger(t)
		srv.container = &TestContainer{
			TeamRepositoryMock: stubTeamResolution(t, []models.Team{memberTeam()}),
			TeamAccessMock:     fixedTeamAccess{level: services.TeamAccessManager, role: authz.RoleManager},
		}

		for _, tool := range authz.RegisteredMCPTools() {
			access, errResult := srv.resolveTeam(context.Background(), testMemberUserID, testTeamSlug, tool)
			require.NotNil(t, errResult, "pure manager must be refused on %q", tool)
			assert.True(t, errResult.IsError)
			assert.Empty(t, access.TeamID)
			assertGenericAccessDenied(t, errResult)
		}
	})
}

// TestMCPSharedTeam_EveryNonAllowlistedToolRefusedOverMCP exercises every
// registered non-allowlisted team-scoped MCP tool through a real in-memory MCP
// session with a share-reader resolver. If any tool handler forgets to pass its
// own tool name to resolveTeam, this test fails immediately (#1710).
func TestMCPSharedTeam_EveryNonAllowlistedToolRefusedOverMCP(t *testing.T) {
	srv := newServerWithNullLogger(t)
	srv.container = &TestContainer{
		TeamRepositoryMock: stubTeamResolution(t, []models.Team{memberTeam()}),
		TeamAccessMock:     fixedTeamAccess{level: services.TeamAccessShared},
	}

	client := connectMCPToolsForUser(t, srv, testMemberUserID)
	checked := 0
	for tool, err := range client.Tools(context.Background(), nil) {
		require.NoError(t, err)
		if !takesTeamID(t, tool) || authz.MCPToolAllowsReader(tool.Name) {
			continue
		}
		checked++
		res, callErr := client.CallTool(context.Background(), &mcp.CallToolParams{
			Name:      tool.Name,
			Arguments: minimalRequiredToolArgs(t, tool, testTeamSlug),
		})
		require.NoError(t, callErr, "tool %q should return a tool-level read-only error, not a protocol error", tool.Name)
		require.True(t, res.IsError, "non-allowlisted tool %q must refuse a shared team", tool.Name)
		assert.Equal(t, sharedTeamReadOnlyText, extractText(t, res), "tool %q", tool.Name)
	}
	expected := 0
	for _, tool := range authz.RegisteredMCPTools() {
		if !authz.MCPToolAllowsReader(tool) {
			expected++
		}
	}
	require.NotZero(t, expected)
	assert.Equal(t, expected, checked, "expected every non-allowlisted team-scoped MCP tool to be checked")
}

// connectMCPToolsForUser opens an in-memory MCP client session with all tools
// registered for userID.
func connectMCPToolsForUser(t *testing.T, srv *Server, userID string) *mcp.ClientSession {
	t.Helper()
	mcpServer := mcp.NewServer(&mcp.Implementation{Name: "test-server", Version: "1.0.0"}, nil)
	NewMCPToolsManager(srv).AddAllTools(mcpServer, userID)

	ctx := context.Background()
	st, ct := mcp.NewInMemoryTransports()
	ss, err := mcpServer.Connect(ctx, st, nil)
	require.NoError(t, err)
	t.Cleanup(func() {
		if closeErr := ss.Close(); closeErr != nil {
			t.Logf("serverSession.Close: %v", closeErr)
		}
	})

	client := mcp.NewClient(&mcp.Implementation{Name: "test-client", Version: "1.0.0"}, nil)
	cs, err := client.Connect(ctx, ct, nil)
	require.NoError(t, err)
	t.Cleanup(func() {
		if closeErr := cs.Close(); closeErr != nil {
			t.Logf("clientSession.Close: %v", closeErr)
		}
	})
	return cs
}

// minimalRequiredToolArgs builds a schema-valid argument map for tool so the
// SDK passes schema validation and invokes the handler's resolveTeam check.
func minimalRequiredToolArgs(t *testing.T, tool *mcp.Tool, teamID string) map[string]any {
	t.Helper()
	raw, err := json.Marshal(tool.InputSchema)
	require.NoError(t, err)
	var schema struct {
		Properties map[string]struct {
			Type any `json:"type"`
		} `json:"properties"`
		Required []string `json:"required"`
	}
	require.NoError(t, json.Unmarshal(raw, &schema))

	args := map[string]any{"team_id": teamID}
	for _, req := range schema.Required {
		if req == "team_id" {
			continue
		}
		args[req] = sampleForSchemaType(schema.Properties[req].Type)
	}
	return args
}

func sampleForSchemaType(raw any) any {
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
