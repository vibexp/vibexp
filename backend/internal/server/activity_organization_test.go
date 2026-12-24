package server

import (
	"go/ast"
	"go/parser"
	"go/token"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/vibexp/vibexp/internal/models"
	"github.com/vibexp/vibexp/internal/services/activities"
)

// An activity recorded without its team has no organization and is missing from
// every organization view, silently (#1774). So every ...ActivityParams and
// every request to the activity service built in this package names its team,
// except in the functions listed here.
func TestEveryResourceActivityNamesItsTeam(t *testing.T) {
	// API keys belong to a user, not to a team.
	teamless := map[string]bool{"RecordAPIKeyUsage": true, "recordAPIKeyActivity": true}

	fset := token.NewFileSet()
	paths, err := filepath.Glob("*.go")
	require.NoError(t, err)

	checked := 0
	for _, path := range paths {
		if strings.HasSuffix(path, "_test.go") {
			continue
		}
		file, err := parser.ParseFile(fset, path, nil, 0)
		require.NoError(t, err)
		for _, decl := range file.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || teamless[fn.Name.Name] {
				continue
			}
			ast.Inspect(fn, func(n ast.Node) bool {
				lit, ok := n.(*ast.CompositeLit)
				if !ok {
					return true
				}
				field := activityTeamField(lit.Type)
				if field == "" {
					return true
				}
				checked++
				assert.True(t, setsField(lit, field), "%s: activity without teamID", fset.Position(lit.Pos()))
				return true
			})
		}
	}
	assert.Greater(t, checked, 25, "the scan no longer finds the activity call sites")
}

// activityTeamField is the field that names the team in a literal describing an
// activity, or "" for any other literal.
func activityTeamField(expr ast.Expr) string {
	switch typ := expr.(type) {
	case *ast.Ident:
		if strings.HasSuffix(typ.Name, "ActivityParams") {
			return "teamID"
		}
	case *ast.SelectorExpr:
		if typ.Sel.Name == "CreateActivityRequest" {
			return "TeamID"
		}
	}
	return ""
}

func setsField(lit *ast.CompositeLit, name string) bool {
	for _, elt := range lit.Elts {
		if kv, ok := elt.(*ast.KeyValueExpr); ok {
			if key, ok := kv.Key.(*ast.Ident); ok && key.Name == name {
				return true
			}
		}
	}
	return false
}

// Agents are executed by ID across the caller's teams, so the team in the path
// may be another one, possibly of another organization. The activity belongs to
// the agent's team.
func TestAgentExecutionActivity_UsesTheAgentsTeam(t *testing.T) {
	const agentTeamID = "33333333-3333-4333-8333-333333333333"
	execution := &models.AgentExecution{
		ID: "exec-1", AgentID: "agent-1", UserID: "user-123", Status: "success", TeamID: agentTeamID,
	}
	agents := "/api/v1/" + conformanceTeamID + "/agents"
	tests := []struct {
		name, method, path string
		body               map[string]interface{}
		setup              func(c *MockAgentContainer)
	}{
		{
			name: "execute", method: http.MethodPost, path: agents + "/agent-1/execute",
			body: map[string]interface{}{"input": map[string]interface{}{}},
			setup: func(c *MockAgentContainer) {
				c.agentInvocationService.On("InvokeAgent", mock.Anything, mock.Anything, "agent-1",
					mock.Anything, mock.Anything).Return(execution, nil)
			},
		},
		{
			name: "complete", method: http.MethodPut, path: agents + "/executions/exec-1",
			body: map[string]interface{}{"status": "success"},
			setup: func(c *MockAgentContainer) {
				c.agentService.On("CompleteExecution", mock.Anything, mock.Anything, "exec-1", mock.Anything).
					Return(execution, nil)
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			container := newMockAgentContainer(t)
			tt.setup(container)
			tracking := &trackingActivityService{}
			srv := createTestAgentServer(container)
			srv.activityService = tracking

			w := httptest.NewRecorder()
			srv.ServeHTTP(w, makeAgentAuthenticatedRequest(tt.method, tt.path, tt.body, "user-123"))

			require.Equal(t, http.StatusOK, w.Code, w.Body.String())
			require.Len(t, tracking.recordedActivities, 1)
			recorded := tracking.recordedActivities[0]
			assert.Equal(t, activities.EntityTypeAgent, recorded.entityType)
			require.NotNil(t, recorded.teamID)
			assert.Equal(t, agentTeamID, *recorded.teamID)
			assert.NotContains(t, w.Body.String(), agentTeamID, "the agent's team is not part of the response")
		})
	}
}
