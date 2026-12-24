package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/vibexp/vibexp/internal/config"
	"github.com/vibexp/vibexp/internal/models"
	"github.com/vibexp/vibexp/internal/repositories"
	"github.com/vibexp/vibexp/internal/services"
	"github.com/vibexp/vibexp/internal/services/a2atest"
	"github.com/vibexp/vibexp/internal/specconformance"
)

const (
	scopeUserID = "user-123"
	scopeTeamA  = "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa"
	scopeTeamB  = "bbbbbbbb-bbbb-4bbb-8bbb-bbbbbbbbbbbb"
)

// scopeAgents and scopeExecutions keep the team contract of the real
// repositories, which the integration tests in repositories/postgres pin.
type scopeAgents struct {
	a2atest.AgentStore
	byID map[string]*models.Agent
}

func (a *scopeAgents) GetByID(_ context.Context, _, teamID, agentID string) (*models.Agent, error) {
	if agent, ok := a.byID[agentID]; ok && agent.TeamID == teamID {
		return agent, nil
	}
	return nil, repositories.ErrAgentNotFound
}

type scopeExecutions struct {
	*a2atest.ExecutionStore
	agents *scopeAgents
	rows   []*models.AgentExecution
	writes int
}

func (e *scopeExecutions) Create(ctx context.Context, execution *models.AgentExecution) error {
	e.writes++
	return e.ExecutionStore.Create(ctx, execution)
}

func (e *scopeExecutions) Update(context.Context, *models.AgentExecution) error {
	e.writes++
	return nil
}

func (e *scopeExecutions) inTeam(teamID string, keep func(*models.AgentExecution) bool) []models.AgentExecution {
	found := []models.AgentExecution{}
	for _, row := range e.rows {
		if e.agents.byID[row.AgentID].TeamID == teamID && keep(row) {
			found = append(found, *row)
		}
	}
	return found
}

func (e *scopeExecutions) GetByID(_ context.Context, _, teamID, id string) (*models.AgentExecution, error) {
	found := e.inTeam(teamID, func(row *models.AgentExecution) bool { return row.ID == id })
	if len(found) == 0 {
		return nil, repositories.ErrAgentExecutionNotFound
	}
	return &found[0], nil
}

func (e *scopeExecutions) List(
	_ context.Context, _, teamID string, filters repositories.AgentExecutionFilters,
) ([]models.AgentExecution, int, error) {
	found := e.inTeam(teamID, func(row *models.AgentExecution) bool { return row.AgentID == *filters.AgentID })
	return found, len(found), nil
}

func (e *scopeExecutions) GetByConversationID(
	_ context.Context, _, teamID, conversationID string, _ int, _ *time.Time,
) ([]models.AgentExecution, bool, int, error) {
	found := e.inTeam(teamID, func(row *models.AgentExecution) bool { return *row.ConversationID == conversationID })
	return found, false, len(found), nil
}

func (e *scopeExecutions) GetFirstExecutionInConversation(
	_ context.Context, _, agentID, conversationID string,
) (*models.AgentExecution, error) {
	for _, row := range e.rows {
		if row.AgentID == agentID && *row.ConversationID == conversationID {
			return row, nil
		}
	}
	return nil, repositories.ErrConversationNotFound
}

// scopeRemote counts the requests that would leave for an agent.
type scopeRemote struct {
	services.A2AHTTPClientInterface
	contextIDs []*string
	cancels    int
}

func (r *scopeRemote) SupportsStreaming(*models.Agent) bool { return false }

func (r *scopeRemote) InvokeAgent(
	_ context.Context, _ *models.Agent, _ map[string]interface{}, contextID *string,
) (*models.AgentExecution, error) {
	r.contextIDs = append(r.contextIDs, contextID)
	return &models.AgentExecution{Status: "success"}, nil
}

func (r *scopeRemote) CancelTask(context.Context, *models.Agent, string) (*models.AgentExecution, error) {
	r.cancels++
	return nil, errors.New("not cancelable")
}

type scopeContainer struct {
	BaseMockContainer
	agents     *scopeAgents
	executions *scopeExecutions
	agentSvc   services.AgentServiceInterface
	invocation services.AgentInvocationServiceInterface
}

func (c *scopeContainer) AgentRepository() repositories.AgentRepository { return c.agents }
func (c *scopeContainer) AgentExecutionRepository() repositories.AgentExecutionRepository {
	return c.executions
}
func (c *scopeContainer) AgentExecutionEventRepository() repositories.AgentExecutionEventRepository {
	return a2atest.NewEventStore()
}
func (c *scopeContainer) AgentService() services.AgentServiceInterface { return c.agentSvc }
func (c *scopeContainer) AgentInvocationService() services.AgentInvocationServiceInterface {
	return c.invocation
}

// The user is a member of both teams.
func (c *scopeContainer) TeamAccessResolver() services.TeamAccessResolver { return mcpTeamAccess{} }

type scopeFixture struct {
	srv        *Server
	executions *scopeExecutions
	remote     *scopeRemote
	activity   *trackingActivityService
}

func newScopeFixture() *scopeFixture {
	agents := &scopeAgents{byID: map[string]*models.Agent{}}
	executions := &scopeExecutions{ExecutionStore: a2atest.NewExecutionStore(), agents: agents}
	for name, teamID := range map[string]string{"a": scopeTeamA, "b": scopeTeamB} {
		conversationID, contextID, taskID := "conv-"+name, "ctx-"+name, "task-"+name
		agents.byID["agent-"+name] = &models.Agent{
			ID: "agent-" + name, UserID: scopeUserID, TeamID: teamID, Status: "active",
		}
		executions.rows = append(executions.rows, &models.AgentExecution{
			ID: "exec-" + name, AgentID: "agent-" + name, UserID: scopeUserID, Status: "running",
			Input: map[string]interface{}{"text": "secret of team " + name}, StartedAt: time.Now(),
			ConversationID: &conversationID, ContextID: &contextID, TaskID: &taskID,
		})
	}
	remote := &scopeRemote{}
	logger := slog.New(slog.DiscardHandler)
	container := &scopeContainer{
		agents: agents, executions: executions,
		agentSvc:   services.NewAgentService(agents, executions, nil, nil, nil, &config.Config{}, logger),
		invocation: services.NewAgentInvocationService(agents, executions, a2atest.NewEventStore(), remote, nil, logger),
	}
	activity := &trackingActivityService{}
	srv := &Server{
		container: container, logger: logger, config: &config.Config{},
		router: chi.NewRouter(), activityService: activity,
	}
	srv.setupAgentsRoutes(srv.router)
	return &scopeFixture{srv: srv, executions: executions, remote: remote, activity: activity}
}

func (f *scopeFixture) call(t *testing.T, method, path string, body interface{}) *httptest.ResponseRecorder {
	t.Helper()
	req := makeAgentAuthenticatedRequest(method, "/api/v1/"+scopeTeamA+"/agents"+path, body, scopeUserID)
	w := httptest.NewRecorder()
	f.srv.router.ServeHTTP(w, req)
	specconformance.AssertConformsToSpec(t, req, w)
	return w
}

// scopeAnswer is the response body without the time it was written.
func scopeAnswer(t *testing.T, w *httptest.ResponseRecorder) string {
	t.Helper()
	var answer map[string]interface{}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &answer))
	delete(answer, "timestamp")
	body, err := json.Marshal(answer)
	require.NoError(t, err)
	return string(body)
}

// The user is in teams A and B and calls every agent run endpoint of team A
// with IDs of team B. The answer is the one for an unknown ID, and nothing is
// executed, written or recorded (#1872).
func TestAgentRuns_AnotherTeamIsAnsweredLikeUnknown(t *testing.T) {
	input := map[string]interface{}{"text": "hi"}
	execute := func(conversationID string) map[string]interface{} {
		return map[string]interface{}{"input": input, "conversation_id": conversationID}
	}
	tests := []struct {
		name, method, path string // %s is "b" for team B, "x" for unknown
		body               func(suffix string) interface{}
		status             int
	}{
		{"execute", http.MethodPost, "/agent-%s/execute",
			func(string) interface{} { return map[string]interface{}{"input": input} }, http.StatusNotFound},
		{"continue conversation", http.MethodPost, "/agent-a/execute",
			func(suffix string) interface{} { return execute("conv-" + suffix) }, http.StatusNotFound},
		{"start execution", http.MethodPost, "/agent-%s/executions",
			func(suffix string) interface{} {
				return map[string]interface{}{"agent_id": "agent-" + suffix, "input": input}
			}, http.StatusNotFound},
		{"complete execution", http.MethodPut, "/executions/exec-%s",
			func(string) interface{} { return map[string]interface{}{"status": "success"} }, http.StatusNotFound},
		{"cancel execution", http.MethodPost, "/executions/exec-%s/cancel", nil, http.StatusNotFound},
		{"get execution", http.MethodGet, "/executions/exec-%s", nil, http.StatusNotFound},
		{"execution status", http.MethodGet, "/executions/exec-%s/status", nil, http.StatusNotFound},
		{"execution events", http.MethodGet, "/executions/exec-%s/events", nil, http.StatusNotFound},
		{"list executions", http.MethodGet, "/agent-%s/executions", nil, http.StatusOK},
		{"list conversations", http.MethodGet, "/agent-%s/conversations", nil, http.StatusNotFound},
		{"conversation executions", http.MethodGet, "/conversations/conv-%s/executions", nil, http.StatusOK},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newScopeFixture()
			ask := func(suffix string) *httptest.ResponseRecorder {
				path, body := tt.path, interface{}(nil)
				if strings.Contains(path, "%s") {
					path = fmt.Sprintf(path, suffix)
				}
				if tt.body != nil {
					body = tt.body(suffix)
				}
				return f.call(t, tt.method, path, body)
			}
			other, unknown := ask("b"), ask("x")

			assert.Equal(t, tt.status, other.Code, other.Body.String())
			assert.Equal(t, unknown.Code, other.Code)
			// A conversation list repeats the conversation ID it was asked for.
			assert.Equal(t, scopeAnswer(t, unknown), strings.ReplaceAll(scopeAnswer(t, other), "conv-b", "conv-x"))
			assert.NotContains(t, other.Body.String(), "secret")
			assert.Zero(t, f.executions.writes, "an execution was written")
			assert.Empty(t, f.remote.contextIDs, "an agent was called")
			assert.Zero(t, f.remote.cancels, "a task was canceled")
			assert.Empty(t, f.activity.recordedActivities, "an activity was recorded")
		})
	}
}

func TestAgentRuns_OfTheTeamKeepWorking(t *testing.T) {
	f := newScopeFixture()
	for _, path := range []string{
		"/executions/exec-a", "/executions/exec-a/status", "/agent-a/executions", "/conversations/conv-a/executions",
	} {
		w := f.call(t, http.MethodGet, path, nil)
		require.Equal(t, http.StatusOK, w.Code, path)
		assert.Contains(t, w.Body.String(), "secret of team a", path)
	}
	assert.Empty(t, f.activity.recordedActivities)

	continued := f.call(t, http.MethodPost, "/agent-a/execute",
		map[string]interface{}{"input": map[string]interface{}{"text": "hi"}, "conversation_id": "conv-a"})
	require.Equal(t, http.StatusOK, continued.Code, continued.Body.String())
	require.Len(t, f.remote.contextIDs, 1)
	assert.Equal(t, "ctx-a", *f.remote.contextIDs[0])

	completed := f.call(t, http.MethodPut, "/executions/exec-a", map[string]interface{}{"status": "success"})
	require.Equal(t, http.StatusOK, completed.Code, completed.Body.String())

	require.Len(t, f.activity.recordedActivities, 2)
	for _, recorded := range f.activity.recordedActivities {
		require.NotNil(t, recorded.teamID)
		assert.Equal(t, scopeTeamA, *recorded.teamID)
	}
}
