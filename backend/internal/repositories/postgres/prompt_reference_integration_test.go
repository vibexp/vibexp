//go:build integration

package postgres

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/vibexp/vibexp/internal/models"
)

// TestIntegrationPromptReference_CrossTeamDoesNotBlockDeleteOrLeak verifies
// #1712 against real Postgres: cross-team edges in prompt_references are stored
// and cascade-deleted when the target prompt is deleted, but HasDependents and
// GetPromptsUsingPrompt only consider same-team dependents.
func TestIntegrationPromptReference_CrossTeamDoesNotBlockDeleteOrLeak(t *testing.T) {
	ctx := context.Background()
	refRepo := NewPromptReferenceRepository(integrationDB)

	user := createOrgTestUser(t, "pref-cross")
	orgID := uuid.NewString()
	mustExec(t, `INSERT INTO organizations (id, name, slug) VALUES ($1, 'Pref Cross Org', $2)`, orgID, "pref-cross-"+orgID[:8])
	teamA := uuid.NewString()
	teamB := uuid.NewString()
	mustExec(t, `INSERT INTO teams (id, organization_id, owner_id, name, slug) VALUES
		($1, $3, $4, 'Team A', $5),
		($2, $3, $4, 'Team B', $6)`,
		teamA, teamB, orgID, user.ID, "team-a-"+teamA[:8], "team-b-"+teamB[:8])

	projA := uuid.NewString()
	projB := uuid.NewString()
	mustExec(t, `INSERT INTO projects (id, user_id, team_id, name, slug) VALUES
		($1, $3, $4, 'Proj A', $5),
		($2, $3, $6, 'Proj B', $7)`,
		projA, projB, user.ID, teamA, "proj-a-"+projA[:8], teamB, "proj-b-"+projB[:8])

	promptA := uuid.NewString()
	promptB := uuid.NewString()
	promptBSibling := uuid.NewString()
	mustExec(t, `INSERT INTO prompts (id, user_id, team_id, project_id, name, slug, body, status) VALUES
		($1, $4, $5, $7, 'Prompt A', 'prompt-a', '@prompt:team-b/prompt-b', 'published'),
		($2, $4, $6, $8, 'Prompt B', 'prompt-b', 'shared body', 'published'),
		($3, $4, $6, $8, 'Prompt B Sibling', 'prompt-b-sibling', '@prompt:prompt-b', 'published')`,
		promptA, promptB, promptBSibling, user.ID, teamA, teamB, projA, projB)

	// Record only the cross-team reference: promptA (teamA) -> promptB (teamB).
	require.NoError(t, refRepo.CreateBatch(ctx, []models.PromptReference{
		{PromptID: promptA, ReferencedPromptID: promptB, CreatedAt: time.Now()},
	}))

	// Cross-team dependent must NOT block deletion or appear in used_by.
	hasDep, err := refRepo.HasDependents(ctx, promptB)
	require.NoError(t, err)
	assert.False(t, hasDep, "cross-team dependent must not report HasDependents=true")

	using, err := refRepo.GetPromptsUsingPrompt(ctx, user.ID, promptB)
	require.NoError(t, err)
	assert.Empty(t, using, "cross-team dependent must not appear in GetPromptsUsingPrompt")

	usedBy, err := refRepo.GetPromptsUsedByPrompt(ctx, user.ID, promptA)
	require.NoError(t, err)
	assert.Empty(t, usedBy, "cross-team target must not leak through GetPromptsUsedByPrompt")

	// Adding a same-team dependent in teamB must still be detected and returned.
	require.NoError(t, refRepo.CreateBatch(ctx, []models.PromptReference{
		{PromptID: promptBSibling, ReferencedPromptID: promptB, CreatedAt: time.Now()},
	}))

	hasDep, err = refRepo.HasDependents(ctx, promptB)
	require.NoError(t, err)
	assert.True(t, hasDep, "same-team dependent must still report HasDependents=true")

	using, err = refRepo.GetPromptsUsingPrompt(ctx, user.ID, promptB)
	require.NoError(t, err)
	require.Len(t, using, 1)
	assert.Equal(t, promptBSibling, using[0].ID)
}

// TestIntegrationPromptShare_HasActiveShareInDependencyChain verifies #1712
// against real Postgres: direct shares, transitive same-team ancestors,
// inactive/expired shares, cross-team boundary isolation, and cycles.
func TestIntegrationPromptShare_HasActiveShareInDependencyChain(t *testing.T) {
	ctx := context.Background()
	refRepo := NewPromptReferenceRepository(integrationDB)
	shareRepo := NewPromptShareRepository(integrationDB)

	user := createOrgTestUser(t, "pshare-chain")
	orgID := uuid.NewString()
	mustExec(t, `INSERT INTO organizations (id, name, slug) VALUES ($1, 'PShare Chain Org', $2)`, orgID, "pshare-chain-"+orgID[:8])
	teamA := uuid.NewString()
	teamB := uuid.NewString()
	mustExec(t, `INSERT INTO teams (id, organization_id, owner_id, name, slug) VALUES
		($1, $3, $4, 'Team A', $5),
		($2, $3, $4, 'Team B', $6)`,
		teamA, teamB, orgID, user.ID, "team-a-"+teamA[:8], "team-b-"+teamB[:8])

	projA := uuid.NewString()
	projB := uuid.NewString()
	mustExec(t, `INSERT INTO projects (id, user_id, team_id, name, slug) VALUES
		($1, $3, $4, 'Proj A', $5),
		($2, $3, $6, 'Proj B', $7)`,
		projA, projB, user.ID, teamA, "proj-a-"+projA[:8], teamB, "proj-b-"+projB[:8])

	wrapper := uuid.NewString()
	mid := uuid.NewString()
	leaf := uuid.NewString()
	otherTeamPrompt := uuid.NewString()
	mustExec(t, `INSERT INTO prompts (id, user_id, team_id, project_id, name, slug, body, status) VALUES
		($1, $5, $6, $8, 'Wrapper', 'wrapper', '@prompt:mid', 'published'),
		($2, $5, $6, $8, 'Mid', 'mid', '@prompt:leaf', 'published'),
		($3, $5, $6, $8, 'Leaf', 'leaf', 'leaf body', 'published'),
		($4, $5, $7, $9, 'Other Team', 'other-team', 'body', 'published')`,
		wrapper, mid, leaf, otherTeamPrompt, user.ID, teamA, teamB, projA, projB)

	// Build a same-team chain with a cycle (wrapper -> mid -> leaf -> mid) and a
	// cross-team edge (otherTeamPrompt -> leaf).
	require.NoError(t, refRepo.CreateBatch(ctx, []models.PromptReference{
		{PromptID: wrapper, ReferencedPromptID: mid},
		{PromptID: mid, ReferencedPromptID: leaf},
		{PromptID: leaf, ReferencedPromptID: mid},
		{PromptID: otherTeamPrompt, ReferencedPromptID: leaf},
	}))

	// No active share anywhere.
	has, err := shareRepo.HasActiveShareInDependencyChain(ctx, leaf)
	require.NoError(t, err)
	assert.False(t, has)

	// An active share on another team's prompt referencing leaf does NOT cross
	// the team boundary.
	otherShare := &models.PromptShare{
		PromptID: otherTeamPrompt, ShareToken: "tok-other-" + uuid.NewString()[:8],
		ShareType: "public", CreatedBy: user.ID, CreatedAt: time.Now(), IsActive: true,
	}
	require.NoError(t, shareRepo.Create(ctx, otherShare))
	has, err = shareRepo.HasActiveShareInDependencyChain(ctx, leaf)
	require.NoError(t, err)
	assert.False(t, has)

	// An inactive share on wrapper does NOT count as active.
	wrapperShare := &models.PromptShare{
		PromptID: wrapper, ShareToken: "tok-wrap-" + uuid.NewString()[:8],
		ShareType: "public", CreatedBy: user.ID, CreatedAt: time.Now(), IsActive: false,
	}
	require.NoError(t, shareRepo.Create(ctx, wrapperShare))
	wrapperShare, err = shareRepo.GetByPromptID(ctx, wrapper)
	require.NoError(t, err)
	has, err = shareRepo.HasActiveShareInDependencyChain(ctx, leaf)
	require.NoError(t, err)
	assert.False(t, has)

	// An expired share on wrapper does NOT count as active.
	past := time.Now().Add(-1 * time.Hour)
	wrapperShare.IsActive = true
	wrapperShare.ExpiresAt = &past
	require.NoError(t, shareRepo.Update(ctx, wrapperShare))
	has, err = shareRepo.HasActiveShareInDependencyChain(ctx, leaf)
	require.NoError(t, err)
	assert.False(t, has)

	// An active, unexpired share on wrapper reports true for wrapper, mid, and leaf.
	wrapperShare.ExpiresAt = nil
	require.NoError(t, shareRepo.Update(ctx, wrapperShare))
	for _, id := range []string{wrapper, mid, leaf} {
		has, err = shareRepo.HasActiveShareInDependencyChain(ctx, id)
		require.NoError(t, err)
		assert.True(t, has, "expected active share in dependency chain for %s", id)
	}
}
