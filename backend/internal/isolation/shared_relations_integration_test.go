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

// TestSharedTeamRelationsIsolation verifies #1711 end-to-end against PostgreSQL,
// HTTP, MCP, and MoveTeam:
//   - linking a team's resource to a shared team's resource over REST and MCP
//   - rejecting unshared and cross-organization target teams
//   - shared team's own relation reads never returning another team's link
//   - REST detail GET and MCP get_resource showing target_team_name
//   - non-transitive redaction when a share reader without access to the target team reads the linking team
//   - share removal making the link read back as unavailable with no target title/slug/project/team exposed
//   - MoveTeam cleaning up cross-org resource_relations when moving a linking team (both directions are also covered in team_move_integration_test.go)
func TestSharedTeamRelationsIsolation(t *testing.T) {
	freshDatabase(t)
	w := &world{baseURL: "http://localhost:" + freePort(t)}
	cfg := loadConfig(t, w.baseURL)
	cfg.Auth.InstanceAdmins = config.EnvStringSlice{"rel-owner@example.com"}
	exec(t, `INSERT INTO instance_auth_policy (password_login_enabled, registration_mode) VALUES (true, 'open')`)
	w.start(t, cfg)

	owner := w.signIn(t, "rel-owner")
	memberA := w.signIn(t, "rel-member-a")
	readerC := w.signIn(t, "rel-reader-c")

	var orgA string
	require.NoError(t, integrationDB.QueryRow(`SELECT id FROM organizations WHERE is_default`).Scan(&orgA))
	const (
		orgB        = "bbbbbbbb-1711-4000-8000-000000000001"
		teamA       = "bbbbbbbb-1711-4000-8000-000000000002"
		teamB       = "bbbbbbbb-1711-4000-8000-000000000003"
		teamC       = "bbbbbbbb-1711-4000-8000-000000000004"
		unsharedT   = "bbbbbbbb-1711-4000-8000-000000000005"
		orgBTeam    = "bbbbbbbb-1711-4000-8000-000000000006"
		projA       = "bbbbbbbb-1711-4000-8000-000000000010"
		projB       = "bbbbbbbb-1711-4000-8000-000000000011"
		projUnshare = "bbbbbbbb-1711-4000-8000-000000000012"
		projOrgB    = "bbbbbbbb-1711-4000-8000-000000000013"
		artA        = "bbbbbbbb-1711-4000-8000-000000000020"
		artA2       = "bbbbbbbb-1711-4000-8000-000000000021"
		bpA         = "bbbbbbbb-1711-4000-8000-000000000022"
		bpB         = "bbbbbbbb-1711-4000-8000-000000000023"
		bpUnshare   = "bbbbbbbb-1711-4000-8000-000000000024"
		bpOrgB      = "bbbbbbbb-1711-4000-8000-000000000025"
	)

	exec(t, `INSERT INTO organizations (id, name, slug) VALUES ($1, 'Relation Org B', 'rel-org-b')`, orgB)
	exec(t, `INSERT INTO organization_members (organization_id, user_id, role) VALUES
		($1, $3, 'owner'), ($1, $4, 'member'), ($1, $5, 'member'),
		($2, $3, 'owner'), ($2, $4, 'member')
		ON CONFLICT DO NOTHING`, orgA, orgB, owner.id, memberA.id, readerC.id)

	exec(t, `INSERT INTO teams (id, organization_id, owner_id, name, slug, is_personal) VALUES
		($1, $6, $8, 'Linking Team A', 'linking-team-a', false),
		($2, $6, $8, 'Org Brain B', 'org-brain-b', false),
		($3, $6, $8, 'Observer Team C', 'observer-team-c', false),
		($4, $6, $8, 'Private Unshared', 'private-unshared', false),
		($5, $7, $8, 'Foreign Org B Team', 'foreign-org-b-team', false)`,
		teamA, teamB, teamC, unsharedT, orgBTeam, orgA, orgB, owner.id)

	exec(t, `INSERT INTO team_members (team_id, organization_id, user_id, role) VALUES
		($1, $6, $8, 'owner'), ($1, $6, $9, 'member'),
		($2, $6, $8, 'owner'),
		($3, $6, $8, 'owner'), ($3, $6, $10, 'member'),
		($4, $6, $8, 'owner'),
		($5, $7, $8, 'owner')`,
		teamA, teamB, teamC, unsharedT, orgBTeam, orgA, orgB, owner.id, memberA.id, readerC.id)

	exec(t, `INSERT INTO projects (id, user_id, team_id, name, slug, description) VALUES
		($1, $5, $6, 'Proj A', 'proj-a', 'd'),
		($2, $5, $7, 'Proj B', 'proj-b', 'd'),
		($3, $5, $8, 'Proj U', 'proj-u', 'd'),
		($4, $5, $9, 'Proj OrgB', 'proj-orgb', 'd')`,
		projA, projB, projUnshare, projOrgB, owner.id, teamA, teamB, unsharedT, orgBTeam)

	exec(t, `INSERT INTO artifacts (id, user_id, team_id, project_id, title, slug, content, status, type) VALUES
		($1, $3, $4, $5, 'Team A Spec', 'team-a-spec', 'body', 'active', 'general'),
		($2, $3, $4, $5, 'Team A Spec 2', 'team-a-spec-2', 'body2', 'active', 'general')`,
		artA, artA2, owner.id, teamA, projA)

	exec(t, `INSERT INTO blueprints (id, user_id, team_id, project_id, title, slug, path, content) VALUES
		($1, $5, $6, $10, 'Local Standards', 'local-standards', 'CLAUDE.md', 'local'),
		($2, $5, $7, $11, 'Secret Org Standards', 'secret-org-standards', 'CLAUDE.md', 'rules'),
		($3, $5, $8, $12, 'Unshared Rules', 'unshared-rules', 'CLAUDE.md', 'no'),
		($4, $5, $9, $13, 'Foreign Rules', 'foreign-rules', 'CLAUDE.md', 'no')`,
		bpA, bpB, bpUnshare, bpOrgB, owner.id, teamA, teamB, unsharedT, orgBTeam, projA, projB, projUnshare, projOrgB)

	// Share Team B with Team A only, and Team A with Team C only (B is NOT shared with C).
	// Also share orgBTeam with all teams in orgB (different organization).
	exec(t, `INSERT INTO team_shares (organization_id, source_team_id, target_team_id, created_by) VALUES
		($1, $3, $2, $6),
		($1, $2, $4, $6),
		($5, $7, NULL, $6)`,
		orgA, teamA, teamB, teamC, orgB, owner.id, orgBTeam)

	memberAKey := w.apiKey(t, memberA, orgA)
	ownerKeyOrgA := w.apiKey(t, owner, orgA)
	readerCKey := w.apiKey(t, readerC, orgA)

	// 1. Shared teams picker endpoint returns only Team B for Team A.
	sharedResp := w.do(t, memberAKey, request{
		method: http.MethodGet,
		target: "/api/v1/" + teamA + "/relations/shared-teams",
	})
	require.Equal(t, http.StatusOK, sharedResp.status, sharedResp.body)
	var sharedList struct {
		SharedTeams []models.SharedTeamRef `json:"shared_teams"`
	}
	require.NoError(t, json.Unmarshal([]byte(sharedResp.body), &sharedList))
	require.Len(t, sharedList.SharedTeams, 1)
	assert.Equal(t, teamB, sharedList.SharedTeams[0].ID)
	assert.Equal(t, "Org Brain B", sharedList.SharedTeams[0].Name)

	// 2. REST: linking to unshared team or cross-org team is rejected with 403.
	for _, tc := range []struct {
		name         string
		targetTeamID string
		toID         string
	}{
		{"unshared same-org team", unsharedT, bpUnshare},
		{"foreign org team", orgBTeam, bpOrgB},
	} {
		t.Run(tc.name, func(t *testing.T) {
			res := w.do(t, memberAKey, request{
				method: http.MethodPost,
				target: "/api/v1/" + teamA + "/relations",
				body: []byte(`{"from_type":"artifact","from_id":"` + artA +
					`","to_type":"blueprint","to_id":"` + tc.toID +
					`","target_team_id":"` + tc.targetTeamID +
					`","relation_type":"governed-by","origin":"human"}`),
			})
			assert.Equal(t, http.StatusForbidden, res.status, res.body)
		})
	}

	// 3. REST: member of Team A creates a same-team link AND a cross-team link to Team B.
	sameRes := w.do(t, memberAKey, request{
		method: http.MethodPost,
		target: "/api/v1/" + teamA + "/relations",
		body: []byte(`{"from_type":"artifact","from_id":"` + artA +
			`","to_type":"blueprint","to_id":"` + bpA +
			`","relation_type":"governed-by","origin":"human"}`),
	})
	require.Equal(t, http.StatusCreated, sameRes.status, sameRes.body)

	crossRes := w.do(t, memberAKey, request{
		method: http.MethodPost,
		target: "/api/v1/" + teamA + "/relations",
		body: []byte(`{"from_type":"artifact","from_id":"` + artA +
			`","to_type":"blueprint","to_id":"` + bpB +
			`","target_team_id":"` + teamB +
			`","relation_type":"governed-by","origin":"human"}`),
	})
	require.Equal(t, http.StatusCreated, crossRes.status, crossRes.body)

	// 4. MCP: member of Team A links artA2 -> bpB by shared team slug, and rejects unshared team.
	mcpSess := w.connect(t, w.oauthToken(t, memberA, orgA))
	mcpOK := callTool(t, mcpSess, "vibexp_io_link_resources", object{
		"team_id": teamA, "project_id": projA,
		"from_type": "artifact", "from_id": artA2,
		"to_type": "blueprint", "to_id": bpB,
		"target_team_id": "org-brain-b",
		"relation_type":  "governed-by",
	})
	require.Equal(t, http.StatusOK, mcpOK.status, mcpOK.body)

	mcpDenied := callTool(t, mcpSess, "vibexp_io_link_resources", object{
		"team_id": teamA, "project_id": projA,
		"from_type": "artifact", "from_id": artA2,
		"to_type": "blueprint", "to_id": bpUnshare,
		"target_team_id": unsharedT,
		"relation_type":  "governed-by",
	})
	assert.GreaterOrEqual(t, mcpDenied.status, http.StatusBadRequest, mcpDenied.body)

	// 5. REST detail GET and MCP get_resource return target_team_name for cross-team target.
	artRes := w.do(t, memberAKey, request{
		method: http.MethodGet,
		target: "/api/v1/" + teamA + "/artifacts/" + projA + "/team-a-spec",
	})
	require.Equal(t, http.StatusOK, artRes.status, artRes.body)
	var artPayload struct {
		Related []models.RelatedResource `json:"related"`
	}
	require.NoError(t, json.Unmarshal([]byte(artRes.body), &artPayload))
	require.Len(t, artPayload.Related, 2)
	var foundCross bool
	for _, r := range artPayload.Related {
		if r.ResourceID == bpB {
			foundCross = true
			assert.False(t, r.Unavailable)
			assert.Equal(t, "Secret Org Standards", r.Title)
			require.NotNil(t, r.TargetTeamName)
			assert.Equal(t, "Org Brain B", *r.TargetTeamName)
		}
	}
	require.True(t, foundCross, "expected cross-team relation on REST artifact GET")

	mcpGet := callTool(t, mcpSess, "vibexp_io_get_resource", object{
		"team_id": teamA, "resource_type": "artifact", "project_id": projA, "slug": "team-a-spec-2",
	})
	require.Equal(t, http.StatusOK, mcpGet.status, mcpGet.body)
	assert.Contains(t, mcpGet.body, "Org Brain B")
	assert.Contains(t, mcpGet.body, "Secret Org Standards")

	// 6. Shared team B's own relation reads never return Team A's link.
	teamBRel := w.do(t, ownerKeyOrgA, request{
		method: http.MethodGet,
		target: "/api/v1/" + teamB + "/relations?resource_type=blueprint&resource_id=" + bpB,
	})
	require.Equal(t, http.StatusOK, teamBRel.status, teamBRel.body)
	assert.Contains(t, teamBRel.body, `"total_count":0`)

	// 7. Non-transitive check: Reader C (share reader of A, no access to B) sees the cross-team link as unavailable with no leak.
	readerCRel := w.do(t, readerCKey, request{
		method: http.MethodGet,
		target: "/api/v1/" + teamA + "/relations?resource_type=artifact&resource_id=" + artA,
	})
	require.Equal(t, http.StatusOK, readerCRel.status, readerCRel.body)
	assert.NotContains(t, readerCRel.body, "Secret Org Standards")
	assert.NotContains(t, readerCRel.body, "Org Brain B")
	assert.Contains(t, readerCRel.body, `"unavailable":true`)

	// 8. Removing the share makes Team A's link read back as unavailable with no title/slug/project/team exposed.
	exec(t, `DELETE FROM team_shares WHERE organization_id = $1 AND source_team_id = $2`, orgA, teamB)
	afterUnshare := w.do(t, memberAKey, request{
		method: http.MethodGet,
		target: "/api/v1/" + teamA + "/relations?resource_type=artifact&resource_id=" + artA,
	})
	require.Equal(t, http.StatusOK, afterUnshare.status, afterUnshare.body)
	assert.NotContains(t, afterUnshare.body, "Secret Org Standards")
	assert.NotContains(t, afterUnshare.body, "secret-org-standards")
	assert.NotContains(t, afterUnshare.body, "Org Brain B")
	assert.Contains(t, afterUnshare.body, `"unavailable":true`)

	// 9. MoveTeam cleans up cross-org relations when moving the linking team (and preserves same-team relations).
	exec(t, `DELETE FROM team_shares WHERE organization_id = $1 AND source_team_id = $2`, orgA, teamA)
	moveRes := w.do(t, owner.session("owner"), request{
		method: http.MethodPost,
		target: "/api/v1/admin/organizations/" + orgA + "/teams/" + teamA + "/move",
		body:   []byte(`{"destination_organization_id":"` + orgB + `"}`),
	})
	require.Equal(t, http.StatusOK, moveRes.status, moveRes.body)

	var crossCount, sameCount int
	require.NoError(t, integrationDB.QueryRow(
		`SELECT COUNT(*) FROM resource_relations WHERE team_id = $1 AND target_team_id IS NOT NULL`, teamA,
	).Scan(&crossCount))
	require.NoError(t, integrationDB.QueryRow(
		`SELECT COUNT(*) FROM resource_relations WHERE team_id = $1 AND target_team_id IS NULL`, teamA,
	).Scan(&sameCount))
	assert.Zero(t, crossCount, "MoveTeam must remove all cross-organization relations")
	assert.Equal(t, 1, sameCount, "MoveTeam must preserve same-team relations")
}
