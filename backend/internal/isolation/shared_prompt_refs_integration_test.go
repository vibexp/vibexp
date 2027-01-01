//go:build integration

package isolation

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/vibexp/vibexp/internal/config"
	"github.com/vibexp/vibexp/internal/models"
)

// TestSharedTeamPromptReferencesIsolation verifies #1712 end-to-end against
// PostgreSQL, the HTTP server, prompt share links, and MoveTeam:
//   - @prompt:team-slug/slug inlines the shared prompt's current content
//   - nested bare references inside the shared prompt resolve in the shared
//     prompt's own team (with cross-team cycle detection)
//   - unshared teams and teams in another organization (even if shared within
//     that org) stay unresolved and expose nothing
//   - bare @prompt:slug / @slug still resolve in the prompt's own team
//   - stored prompt_references records the cross-team edge
//   - the owning team can rename and delete a prompt referenced by another team
//   - prompt share links (public & restricted) cannot coexist with a
//     shared-prompt reference in either order
//   - removing the team share turns the reference unresolved on the next render
//   - moving a team to another organization cleans up cross-org prompt_references
func TestSharedTeamPromptReferencesIsolation(t *testing.T) {
	freshDatabase(t)
	w := &world{baseURL: "http://localhost:" + freePort(t)}
	cfg := loadConfig(t, w.baseURL)
	cfg.Auth.InstanceAdmins = config.EnvStringSlice{"pref-owner@example.com"}
	exec(t, `INSERT INTO instance_auth_policy (password_login_enabled, registration_mode) VALUES (true, 'open')`)
	w.start(t, cfg)

	owner := w.signIn(t, "pref-owner")
	memberA := w.signIn(t, "pref-member-a")

	var orgA string
	require.NoError(t, integrationDB.QueryRow(`SELECT id FROM organizations WHERE is_default`).Scan(&orgA))
	const (
		orgB        = "bbbbbbbb-1712-4000-8000-000000000001"
		teamA       = "bbbbbbbb-1712-4000-8000-000000000002"
		teamBrain   = "bbbbbbbb-1712-4000-8000-000000000003"
		unsharedT   = "bbbbbbbb-1712-4000-8000-000000000004"
		orgBTeam    = "bbbbbbbb-1712-4000-8000-000000000005"
		projA       = "bbbbbbbb-1712-4000-8000-000000000010"
		projBrain   = "bbbbbbbb-1712-4000-8000-000000000011"
		projUnshare = "bbbbbbbb-1712-4000-8000-000000000012"
		projOrgB    = "bbbbbbbb-1712-4000-8000-000000000013"
	)

	exec(t, `INSERT INTO organizations (id, name, slug) VALUES ($1, 'PromptRef Org B', 'pref-org-b')`, orgB)
	exec(t, `INSERT INTO organization_members (organization_id, user_id, role) VALUES
		($1, $3, 'owner'), ($1, $4, 'member'),
		($2, $3, 'owner'), ($2, $4, 'member')
		ON CONFLICT DO NOTHING`, orgA, orgB, owner.id, memberA.id)

	exec(t, `INSERT INTO teams (id, organization_id, owner_id, name, slug, is_personal) VALUES
		($1, $5, $7, 'Consumer Team A', 'team-a', false),
		($2, $5, $7, 'Org Brain', 'org-brain', false),
		($3, $5, $7, 'Private Team', 'private-team', false),
		($4, $6, $7, 'Foreign Org B Team', 'foreign-brain', false)`,
		teamA, teamBrain, unsharedT, orgBTeam, orgA, orgB, owner.id)

	exec(t, `INSERT INTO team_members (team_id, organization_id, user_id, role) VALUES
		($1, $5, $7, 'owner'), ($1, $5, $8, 'member'),
		($2, $5, $7, 'owner'),
		($3, $5, $7, 'owner'),
		($4, $6, $7, 'owner')`,
		teamA, teamBrain, unsharedT, orgBTeam, orgA, orgB, owner.id, memberA.id)

	exec(t, `INSERT INTO projects (id, user_id, team_id, name, slug, description) VALUES
		($1, $5, $6, 'Proj A', 'proj-a', 'd'),
		($2, $5, $7, 'Proj Brain', 'proj-brain', 'd'),
		($3, $5, $8, 'Proj Unshared', 'proj-unshared', 'd'),
		($4, $5, $9, 'Proj OrgB', 'proj-orgb', 'd')`,
		projA, projBrain, projUnshare, projOrgB, owner.id, teamA, teamBrain, unsharedT, orgBTeam)

	// Share org-brain with team-a in orgA; share foreign-brain org-wide in orgB.
	exec(t, `INSERT INTO team_shares (organization_id, source_team_id, target_team_id, created_by) VALUES
		($1, $2, $3, $6),
		($4, $5, NULL, $6)`,
		orgA, teamBrain, teamA, orgB, orgBTeam, owner.id)

	ownerKeyA := w.apiKey(t, owner, orgA)
	memberAKey := w.apiKey(t, memberA, orgA)
	ownerKeyB := w.apiKey(t, owner, orgB)

	createPrompt := func(cred credential, teamID, projectID, name, slug, body string) string {
		t.Helper()
		payload, err := json.Marshal(object{
			"name": name, "slug": slug, "body": body,
			"project_id": projectID, "status": "published",
		})
		require.NoError(t, err)
		resp := w.do(t, cred, request{
			method: http.MethodPost,
			target: "/api/v1/" + teamID + "/prompts",
			body:   payload,
		})
		require.Equal(t, http.StatusCreated, resp.status, resp.body)
		var p models.Prompt
		require.NoError(t, json.Unmarshal([]byte(resp.body), &p))
		return p.ID
	}

	renderPrompt := func(cred credential, teamID, slug string, placeholders object, strict bool) (int, string) {
		t.Helper()
		payload, err := json.Marshal(object{"placeholders": placeholders, "strict": strict})
		require.NoError(t, err)
		resp := w.do(t, cred, request{
			method: http.MethodPost,
			target: "/api/v1/" + teamID + "/prompts/" + slug + "/render",
			body:   payload,
		})
		return resp.status, resp.body
	}

	// Seed prompts in org-brain (shared with team-a), including nested bare ref
	// "nested-rule" that collides with a slug of the same name in team-a.
	createPrompt(ownerKeyA, teamBrain, projBrain, "Brain Nested", "nested-rule", "BRAIN-NESTED({{org_var}})")
	brainGuideID := createPrompt(ownerKeyA, teamBrain, projBrain, "Brain Guide", "guide", "BRAIN-GUIDE + @prompt:nested-rule")
	brainDeletableID := createPrompt(ownerKeyA, teamBrain, projBrain, "Brain Deletable", "deletable", "DELETABLE-CONTENT")

	// Seed prompts in unshared team (orgA) and foreign shared team (orgB).
	createPrompt(ownerKeyA, unsharedT, projUnshare, "Private Secret", "secret", "UNSHARED-SECRET-DO-NOT-LEAK")
	createPrompt(ownerKeyB, orgBTeam, projOrgB, "Foreign Secret", "secret", "FOREIGN-ORG-SECRET-DO-NOT-LEAK")

	// Seed local prompts in team-a.
	createPrompt(memberAKey, teamA, projA, "Local Nested", "nested-rule", "LOCAL-NESTED-SHOULD-NOT-WIN-INSIDE-BRAIN")
	createPrompt(memberAKey, teamA, projA, "Local Footer", "local-footer", "LOCAL-FOOTER({{local_var}})")

	// 1. Create consumer prompt in team-a referencing both local and shared team prompts.
	consumerID := createPrompt(memberAKey, teamA, projA, "Consumer", "consumer",
		"Start @prompt:org-brain/guide | @local-footer | @prompt:nested-rule")

	// Stored prompt_references must contain the cross-team edge (consumer -> brainGuide).
	var crossEdgeCount int
	require.NoError(t, integrationDB.QueryRow(
		`SELECT count(*) FROM prompt_references WHERE prompt_id = $1 AND referenced_prompt_id = $2`,
		consumerID, brainGuideID,
	).Scan(&crossEdgeCount))
	assert.Equal(t, 1, crossEdgeCount, "cross-team edge must be recorded in prompt_references")

	// Render resolves @prompt:org-brain/guide, its nested @prompt:nested-rule inside
	// org-brain's own team, and bare refs inside team-a.
	status, raw := renderPrompt(memberAKey, teamA, "consumer", object{"org_var": "ORG", "local_var": "LOC"}, false)
	require.Equal(t, http.StatusOK, status, raw)
	var rendered models.RenderPromptResponse
	require.NoError(t, json.Unmarshal([]byte(raw), &rendered))
	assert.Equal(t,
		"Start BRAIN-GUIDE + BRAIN-NESTED(ORG) | LOCAL-FOOTER(LOC) | LOCAL-NESTED-SHOULD-NOT-WIN-INSIDE-BRAIN",
		rendered.RenderedBody,
	)
	assert.Empty(t, rendered.Warnings)

	// Placeholders endpoint includes placeholders from the shared prompt and its nested prompt.
	phResp := w.do(t, memberAKey, request{
		method: http.MethodGet,
		target: "/api/v1/" + teamA + "/prompts/consumer/placeholders",
	})
	require.Equal(t, http.StatusOK, phResp.status, phResp.body)
	var phBody struct {
		Placeholders []string `json:"placeholders"`
	}
	require.NoError(t, json.Unmarshal([]byte(phResp.body), &phBody))
	assert.ElementsMatch(t, []string{"org_var", "local_var"}, phBody.Placeholders)

	// 2. Unshared team in orgA and shared team in orgB stay unresolved and expose nothing.
	createPrompt(memberAKey, teamA, projA, "Probe", "probe",
		"A:@prompt:private-team/secret B:@prompt:foreign-brain/secret")
	status, raw = renderPrompt(memberAKey, teamA, "probe", object{}, false)
	require.Equal(t, http.StatusOK, status, raw)
	assert.NotContains(t, raw, "UNSHARED-SECRET-DO-NOT-LEAK")
	assert.NotContains(t, raw, "FOREIGN-ORG-SECRET-DO-NOT-LEAK")
	var probeRendered models.RenderPromptResponse
	require.NoError(t, json.Unmarshal([]byte(raw), &probeRendered))
	assert.Equal(t, "A:@prompt:private-team/secret B:@prompt:foreign-brain/secret", probeRendered.RenderedBody)
	assert.Equal(t, []string{
		"Reference not found: @prompt:private-team/secret",
		"Reference not found: @prompt:foreign-brain/secret",
	}, probeRendered.Warnings)

	status, raw = renderPrompt(memberAKey, teamA, "probe", object{}, true)
	assert.Equal(t, http.StatusUnprocessableEntity, status, raw)
	assert.NotContains(t, raw, "UNSHARED-SECRET-DO-NOT-LEAK")
	assert.NotContains(t, raw, "FOREIGN-ORG-SECRET-DO-NOT-LEAK")

	// 3. Owning team can rename AND delete a prompt referenced by another team.
	createPrompt(memberAKey, teamA, projA, "Ref Deletable", "ref-deletable", "Uses @prompt:org-brain/deletable")
	var deletableEdgeCount int
	require.NoError(t, integrationDB.QueryRow(
		`SELECT count(*) FROM prompt_references WHERE referenced_prompt_id = $1`, brainDeletableID,
	).Scan(&deletableEdgeCount))
	assert.Equal(t, 1, deletableEdgeCount)

	// Rename slug in owning team succeeds.
	renameBody, _ := json.Marshal(object{"slug": "deletable-renamed"})
	renameResp := w.do(t, ownerKeyA, request{
		method: http.MethodPut,
		target: "/api/v1/" + teamBrain + "/prompts/deletable",
		body:   renameBody,
	})
	require.Equal(t, http.StatusOK, renameResp.status, renameResp.body)

	// Delete in owning team succeeds (not blocked by teamA's cross-team reference).
	delResp := w.do(t, ownerKeyA, request{
		method: http.MethodDelete,
		target: "/api/v1/" + teamBrain + "/prompts/deletable-renamed",
	})
	require.Equal(t, http.StatusNoContent, delResp.status, delResp.body)

	// Next render in team-a renders the reference as unresolved.
	status, raw = renderPrompt(memberAKey, teamA, "ref-deletable", object{}, false)
	require.Equal(t, http.StatusOK, status, raw)
	var afterDelete models.RenderPromptResponse
	require.NoError(t, json.Unmarshal([]byte(raw), &afterDelete))
	assert.Equal(t, "Uses @prompt:org-brain/deletable", afterDelete.RenderedBody)
	assert.Equal(t, []string{"Reference not found: @prompt:org-brain/deletable"}, afterDelete.Warnings)

	// 4. Prompt share links cannot coexist with a shared-prompt reference in either order.
	// Order A: prompt already has @prompt:org-brain/guide -> creating public or restricted share is refused (409).
	for _, sharePayload := range []object{
		{"share_type": "public"},
		{"share_type": "restricted", "emails": []string{"viewer@example.com"}},
	} {
		b, _ := json.Marshal(sharePayload)
		shareResp := w.do(t, memberAKey, request{
			method: http.MethodPost,
			target: "/api/v1/" + teamA + "/prompts/consumer/share",
			body:   b,
		})
		assert.Equal(t, http.StatusConflict, shareResp.status, shareResp.body)
	}

	// Order B: prompt already has an active share link -> updating body to add @prompt:org-brain/guide is refused (409).
	createPrompt(memberAKey, teamA, projA, "Shareable", "shareable", "Plain text")
	pubShareBody, _ := json.Marshal(object{"share_type": "public"})
	createdShare := w.do(t, memberAKey, request{
		method: http.MethodPost,
		target: "/api/v1/" + teamA + "/prompts/shareable/share",
		body:   pubShareBody,
	})
	require.Equal(t, http.StatusOK, createdShare.status, createdShare.body)

	addRefBody, _ := json.Marshal(object{"body": "Smuggle @prompt:org-brain/guide"})
	refusedUpdate := w.do(t, memberAKey, request{
		method: http.MethodPut,
		target: "/api/v1/" + teamA + "/prompts/shareable",
		body:   addRefBody,
	})
	assert.Equal(t, http.StatusConflict, refusedUpdate.status, refusedUpdate.body)

	// Deleting the share link allows adding the cross-team reference.
	delShare := w.do(t, memberAKey, request{
		method: http.MethodDelete,
		target: "/api/v1/" + teamA + "/prompts/shareable/share",
	})
	require.Equal(t, http.StatusNoContent, delShare.status, delShare.body)
	allowedUpdate := w.do(t, memberAKey, request{
		method: http.MethodPut,
		target: "/api/v1/" + teamA + "/prompts/shareable",
		body:   addRefBody,
	})
	require.Equal(t, http.StatusOK, allowedUpdate.status, allowedUpdate.body)

	// 5. Removing the team share turns the reference unresolved on the next render.
	exec(t, `DELETE FROM team_shares WHERE organization_id = $1 AND source_team_id = $2`, orgA, teamBrain)
	status, raw = renderPrompt(memberAKey, teamA, "consumer", object{"org_var": "ORG", "local_var": "LOC"}, false)
	require.Equal(t, http.StatusOK, status, raw)
	assert.NotContains(t, raw, "BRAIN-GUIDE")
	assert.NotContains(t, raw, "BRAIN-NESTED")
	var afterUnshare models.RenderPromptResponse
	require.NoError(t, json.Unmarshal([]byte(raw), &afterUnshare))
	assert.Contains(t, afterUnshare.RenderedBody, "@prompt:org-brain/guide")
	assert.Contains(t, afterUnshare.Warnings, "Reference not found: @prompt:org-brain/guide")

	// 6. Moving team-a to orgB after removing shares cleans up cross-org prompt_references
	// while keeping same-team prompt_references intact.
	moveBody, _ := json.Marshal(object{
		"destination_organization_id": orgB,
		"owner_user_id":               owner.id,
	})
	moveResp := w.do(t, ownerKeyA, request{
		method: http.MethodPost,
		target: "/api/v1/admin/organizations/" + orgA + "/teams/" + teamA + "/move",
		body:   moveBody,
	})
	require.Equal(t, http.StatusOK, moveResp.status, moveResp.body)

	var remainingCrossOrg int
	require.NoError(t, integrationDB.QueryRow(
		`SELECT count(*)
		 FROM prompt_references pr
		 JOIN prompts src ON src.id = pr.prompt_id
		 JOIN prompts dst ON dst.id = pr.referenced_prompt_id
		 WHERE src.team_id <> dst.team_id
		   AND (src.team_id = $1 OR dst.team_id = $1)`,
		teamA,
	).Scan(&remainingCrossOrg))
	assert.Zero(t, remainingCrossOrg, "MoveTeam must delete cross-org prompt_references")

	var remainingSameTeam int
	require.NoError(t, integrationDB.QueryRow(
		`SELECT count(*)
		 FROM prompt_references pr
		 JOIN prompts src ON src.id = pr.prompt_id
		 JOIN prompts dst ON dst.id = pr.referenced_prompt_id
		 WHERE src.team_id = $1 AND dst.team_id = $1`,
		teamA,
	).Scan(&remainingSameTeam))
	assert.GreaterOrEqual(t, remainingSameTeam, 1, "same-team prompt_references must survive MoveTeam")
}
