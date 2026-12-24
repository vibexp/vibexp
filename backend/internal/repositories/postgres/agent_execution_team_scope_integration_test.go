//go:build integration

package postgres

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/vibexp/vibexp/internal/repositories"
)

// One user has an agent with runs in each of two teams. Every lookup answers the
// other team's runs exactly as it answers unknown ones (#1872).
func TestAgentExecutionRepository_Integration_TeamScope(t *testing.T) {
	resetAgentExecutionData(t)
	ctx := context.Background()
	userID := insertTestUser(t)
	teamA, teamB := insertTestTeam(t, userID), insertTestTeam(t, userID)
	agentA := insertTestAgentNamed(t, userID, teamA, "Agent A")
	agentB := insertTestAgentNamed(t, userID, teamB, "Agent B")
	start := time.Now().UTC().Add(-time.Hour).Truncate(time.Microsecond)
	execA := seedConversationExecution(t, userID, agentA, "conv-a", "a", start)
	execB := seedConversationExecution(t, userID, agentB, "conv-b", "b", start)
	// Before #1872 a conversation could be continued with an agent of another team.
	seedConversationExecution(t, userID, agentA, "conv-mixed", "mixed a", start.Add(time.Minute))
	seedConversationExecution(t, userID, agentB, "conv-mixed", "mixed b", start.Add(2*time.Minute))
	repo := NewAgentExecutionRepository(integrationDB)

	t.Run("GetByID", func(t *testing.T) {
		got, err := repo.GetByID(ctx, userID, teamA, execA)
		require.NoError(t, err)
		assert.Equal(t, agentA, got.AgentID)
		_, err = repo.GetByID(ctx, userID, teamA, execB)
		assert.ErrorIs(t, err, repositories.ErrAgentExecutionNotFound)
	})

	t.Run("List", func(t *testing.T) {
		executions, total, err := repo.List(ctx, userID, teamA, repositories.AgentExecutionFilters{})
		require.NoError(t, err)
		assert.ElementsMatch(t, []string{"a", "mixed a"}, conversationInputTexts(executions))
		assert.Equal(t, 2, total)
		executions, total, err = repo.List(ctx, userID, teamA, repositories.AgentExecutionFilters{AgentID: &agentB})
		require.NoError(t, err)
		assert.Empty(t, executions)
		assert.Zero(t, total)
	})

	t.Run("GetByConversationID", func(t *testing.T) {
		for conversationID, want := range map[string][]string{
			"conv-a": {"a"}, "conv-mixed": {"mixed a"}, "conv-b": {}, "conv-unknown": {},
		} {
			executions, _, total, err := repo.GetByConversationID(ctx, userID, teamA, conversationID, 10, nil)
			require.NoError(t, err)
			assert.NotNil(t, executions)
			assert.Equal(t, want, conversationInputTexts(executions), conversationID)
			assert.Equal(t, len(want), total, conversationID)
		}
	})

	t.Run("GetFirstExecutionInConversation", func(t *testing.T) {
		first, err := repo.GetFirstExecutionInConversation(ctx, userID, agentB, "conv-mixed")
		require.NoError(t, err)
		assert.Equal(t, "mixed b", first.Input["text"])
		_, err = repo.GetFirstExecutionInConversation(ctx, userID, agentA, "conv-b")
		assert.ErrorIs(t, err, repositories.ErrConversationNotFound)
	})

	t.Run("ListConversations", func(t *testing.T) {
		conversations, _, err := repo.ListConversations(ctx, userID, agentA, 1, 10)
		require.NoError(t, err)
		require.Len(t, conversations, 2)
		assert.Equal(t, "conv-mixed", conversations[0].ConversationID)
		assert.Equal(t, "mixed a", conversations[0].FirstMessage)
		assert.Equal(t, "mixed a", conversations[0].LastMessage)
	})
}

// A creator who left the agent's team no longer reaches the agent (#1872).
func TestAgentRepository_Integration_CreatorWhoLeftTheTeam(t *testing.T) {
	resetAgentExecutionData(t)
	ctx := context.Background()
	userID := insertTestUser(t)
	teamA, teamB := insertTestTeam(t, userID), insertTestTeam(t, userID)
	agentID := insertTestAgentNamed(t, userID, teamB, "Agent B")
	repo := NewAgentRepository(integrationDB)

	_, err := repo.GetByID(ctx, userID, teamB, agentID)
	require.NoError(t, err)
	_, err = repo.GetByID(ctx, userID, teamA, agentID)
	require.ErrorIs(t, err, repositories.ErrAgentNotFound)

	_, err = integrationDB.ExecContext(ctx,
		"DELETE FROM team_members WHERE team_id = $1 AND user_id = $2", teamB, userID)
	require.NoError(t, err)
	for _, teamID := range []string{teamA, teamB} {
		_, err = repo.GetByID(ctx, userID, teamID, agentID)
		assert.ErrorIs(t, err, repositories.ErrAgentNotFound)
	}
}
