//go:build integration

package isolation

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/vibexp/vibexp/internal/models"
)

// TestSearchSharedTeamsIsolation verifies intra-organization shared-team search
// end to end over HTTP and MCP (#1709): active shares in the same organization
// expand into search results with source-team labels, project_id narrows only
// the searching team, include_shared=false disables expansion, unshared teams
// and other organizations' shares never leak, revoking a share takes effect
// immediately, and a suspended organization is refused.
func TestSearchSharedTeamsIsolation(t *testing.T) {
	freshDatabase(t)
	w := &world{baseURL: "http://localhost:" + freePort(t), external: &externalRequests{}}
	w.externalURL = newExternalServices(t, w.external)
	cfg := loadConfig(t, w.baseURL)
	exec(t, `INSERT INTO instance_auth_policy (password_login_enabled, registration_mode) VALUES (true, 'open')`)
	w.start(t, cfg)

	owner := w.signIn(t, "share-search-owner")

	var orgA string
	require.NoError(t, integrationDB.QueryRow(`SELECT id::text FROM organizations WHERE is_default`).Scan(&orgA))
	orgB := uuid.NewString()
	exec(t, `INSERT INTO organizations (id, name, slug) VALUES ($1, 'Foreign Org', 'foreign-org')`, orgB)
	exec(t, `INSERT INTO organization_members (organization_id, user_id, role) VALUES ($1, $2, 'owner')`, orgB, owner.id)
	exec(t, `UPDATE organization_members SET role = 'owner' WHERE organization_id = $1 AND user_id = $2`, orgA, owner.id)

	createTeam := func(orgID, name, slug string, personal bool) string {
		id := uuid.NewString()
		exec(t, `INSERT INTO teams (id, organization_id, owner_id, name, slug, is_personal)
			VALUES ($1, $2, $3, $4, $5, $6)`, id, orgID, owner.id, name, slug, personal)
		exec(t, `INSERT INTO team_members (team_id, organization_id, user_id, role)
			VALUES ($1, $2, $3, 'owner')`, id, orgID, owner.id)
		return id
	}
	createProject := func(teamID, name, slug string) string {
		id := uuid.NewString()
		exec(t, `INSERT INTO projects (id, user_id, team_id, name, slug) VALUES ($1, $2, $3, $4, $5)`,
			id, owner.id, teamID, name, slug)
		return id
	}
	createPrompt := func(teamID, projectID, name, slug, body string) string {
		id := uuid.NewString()
		exec(t, `INSERT INTO prompts (id, user_id, team_id, project_id, name, slug, body, status)
			VALUES ($1, $2, $3, $4, $5, $6, $7, 'published')`,
			id, owner.id, teamID, projectID, name, slug, body)
		return id
	}

	teamA1 := createTeam(orgA, "Product", "product", false)
	teamA2 := createTeam(orgA, "Platform", "platform", false)
	teamA3 := createTeam(orgA, "Unshared", "unshared", false)
	teamA4 := createTeam(orgA, "Org Brain", "org-brain", false)
	teamB1 := createTeam(orgB, "Foreign Brain", "foreign-brain", false)

	var personalA string
	require.NoError(t, integrationDB.QueryRow(
		`SELECT id::text FROM teams WHERE organization_id = $1 AND owner_id = $2 AND is_personal`,
		orgA, owner.id,
	).Scan(&personalA))

	projA1Main := createProject(teamA1, "Main App", "main-app")
	projA1Other := createProject(teamA1, "Other App", "other-app")
	projA2 := createProject(teamA2, "Infra", "infra")
	projA3 := createProject(teamA3, "Private Ops", "private-ops")
	projA4 := createProject(teamA4, "Handbook", "handbook")
	projB1 := createProject(teamB1, "Foreign Handbook", "foreign-handbook")

	const term = "zanzibarsharedsearchtoken"
	promptA1Main := createPrompt(teamA1, projA1Main, "Product Main", "product-main", term+" product main")
	promptA1Other := createPrompt(teamA1, projA1Other, "Product Other", "product-other", term+" product other")
	promptA2 := createPrompt(teamA2, projA2, "Platform Guide", "platform-guide", term+" platform guide")
	promptA3 := createPrompt(teamA3, projA3, "Unshared Secret", "unshared-secret", term+" unshared secret")
	promptA4 := createPrompt(teamA4, projA4, "Org Handbook", "org-handbook", term+" org handbook")
	promptB1 := createPrompt(teamB1, projB1, "Foreign Secret", "foreign-secret", term+" foreign secret")

	// teamA2 shared with teamA1 (selected); teamA4 shared with all in orgA;
	// teamB1 shared with all in orgB.
	exec(t, `INSERT INTO team_shares (organization_id, source_team_id, target_team_id, created_by)
		VALUES ($1, $2, $3, $4)`, orgA, teamA2, teamA1, owner.id)
	exec(t, `INSERT INTO team_shares (organization_id, source_team_id, target_team_id, created_by)
		VALUES ($1, $2, NULL, $3)`, orgA, teamA4, owner.id)
	exec(t, `INSERT INTO team_shares (organization_id, source_team_id, target_team_id, created_by)
		VALUES ($1, $2, NULL, $3)`, orgB, teamB1, owner.id)

	apiKeyA := w.apiKey(t, owner, orgA)
	tokenA := w.oauthToken(t, owner, orgA)
	mcpSessionA := w.connect(t, tokenA)

	searchREST := func(cred credential, teamID string, body object) models.SearchResultsResponse {
		t.Helper()
		raw, err := json.Marshal(body)
		require.NoError(t, err)
		res := w.do(t, cred, request{method: http.MethodPost, target: "/api/v1/" + teamID + "/search", body: raw})
		require.Equal(t, http.StatusOK, res.status, res.body)
		var out models.SearchResultsResponse
		require.NoError(t, json.Unmarshal([]byte(res.body), &out))
		return out
	}

	resultIDs := func(resp models.SearchResultsResponse) []string {
		ids := make([]string, 0, len(resp.Results))
		for _, item := range resp.Results {
			ids = append(ids, item.ID)
		}
		return ids
	}

	t.Run("REST search expands active same-org shares with source-team labels and excludes unshared and foreign org", func(t *testing.T) {
		resp := searchREST(apiKeyA, teamA1, object{"query": term})
		assert.ElementsMatch(t, []string{promptA1Main, promptA1Other, promptA2, promptA4}, resultIDs(resp))
		assert.NotContains(t, resultIDs(resp), promptA3)
		assert.NotContains(t, resultIDs(resp), promptB1)

		byID := map[string]models.SearchResultItem{}
		for _, item := range resp.Results {
			byID[item.ID] = item
		}
		assert.Equal(t, teamA1, byID[promptA1Main].TeamID)
		assert.Equal(t, "Product", byID[promptA1Main].TeamName)
		assert.Equal(t, "product", byID[promptA1Main].TeamSlug)
		assert.False(t, byID[promptA1Main].Shared)

		assert.Equal(t, teamA2, byID[promptA2].TeamID)
		assert.Equal(t, "Platform", byID[promptA2].TeamName)
		assert.Equal(t, "platform", byID[promptA2].TeamSlug)
		assert.True(t, byID[promptA2].Shared)

		assert.Equal(t, teamA4, byID[promptA4].TeamID)
		assert.Equal(t, "Org Brain", byID[promptA4].TeamName)
		assert.Equal(t, "org-brain", byID[promptA4].TeamSlug)
		assert.True(t, byID[promptA4].Shared)
	})

	t.Run("include_shared=false returns only searching team results", func(t *testing.T) {
		resp := searchREST(apiKeyA, teamA1, object{"query": term, "include_shared": false})
		assert.ElementsMatch(t, []string{promptA1Main, promptA1Other}, resultIDs(resp))
	})

	t.Run("project_id filters searching team only while shared teams remain searched in full", func(t *testing.T) {
		resp := searchREST(apiKeyA, teamA1, object{"query": term, "project_id": projA1Main})
		assert.ElementsMatch(t, []string{promptA1Main, promptA2, promptA4}, resultIDs(resp))
		assert.NotContains(t, resultIDs(resp), promptA1Other)
		assert.NotContains(t, resultIDs(resp), promptB1)
	})

	t.Run("private workspace receives org-wide shares only", func(t *testing.T) {
		resp := searchREST(apiKeyA, personalA, object{"query": term})
		assert.Equal(t, []string{promptA4}, resultIDs(resp))
		assert.True(t, resp.Results[0].Shared)
	})

	t.Run("MCP search mirrors shared expansion and include_shared=false without leaking org B", func(t *testing.T) {
		decodeMCP := func(body string) models.SearchResultsResponse {
			t.Helper()
			var envelope struct {
				StructuredContent models.SearchResultsResponse `json:"structuredContent"`
			}
			require.NoError(t, json.Unmarshal([]byte(body), &envelope))
			return envelope.StructuredContent
		}

		res := callTool(t, mcpSessionA, "vibexp_io_search", object{"team_id": teamA1, "query": term})
		require.Equal(t, http.StatusOK, res.status, res.body)
		out := decodeMCP(res.body)
		assert.ElementsMatch(t, []string{promptA1Main, promptA1Other, promptA2, promptA4}, resultIDs(out))
		assert.NotContains(t, resultIDs(out), promptB1)

		resNoShared := callTool(t, mcpSessionA, "vibexp_io_search",
			object{"team_id": teamA1, "query": term, "include_shared": false})
		require.Equal(t, http.StatusOK, resNoShared.status, resNoShared.body)
		outNoShared := decodeMCP(resNoShared.body)
		assert.ElementsMatch(t, []string{promptA1Main, promptA1Other}, resultIDs(outNoShared))
	})

	t.Run("removing a share stops returning that team immediately", func(t *testing.T) {
		raw, err := json.Marshal(object{"mode": "off"})
		require.NoError(t, err)
		putRes := w.do(t, owner.session("owner"), request{
			method: http.MethodPut,
			target: "/api/v1/organizations/" + orgA + "/teams/" + teamA2 + "/sharing",
			body:   raw,
		})
		require.Equal(t, http.StatusOK, putRes.status, putRes.body)

		resp := searchREST(apiKeyA, teamA1, object{"query": term})
		assert.ElementsMatch(t, []string{promptA1Main, promptA1Other, promptA4}, resultIDs(resp))
		assert.NotContains(t, resultIDs(resp), promptA2)
	})

	t.Run("suspended organization is refused", func(t *testing.T) {
		// Move default flag off orgA so PostgreSQL's organizations_default_is_active
		// constraint lets us suspend orgA.
		exec(t, `UPDATE organizations SET is_default = (id = $1)`, orgB)
		exec(t, `UPDATE organizations SET status = 'suspended' WHERE id = $1`, orgA)
		raw, err := json.Marshal(object{"query": term})
		require.NoError(t, err)
		res := w.do(t, apiKeyA, request{method: http.MethodPost, target: "/api/v1/" + teamA1 + "/search", body: raw})
		assert.Equal(t, http.StatusForbidden, res.status, res.body)
		assert.NotContains(t, res.body, promptA4)
		assert.NotContains(t, res.body, promptB1)
	})
}
