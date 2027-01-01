//go:build integration

package isolation

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/vibexp/vibexp/internal/models"
)

// TestShareReaderIsolation verifies end-to-end against PostgreSQL and the full
// HTTP server (#1706):
//   - pure share reader vs manager_shared access on shared teams
//   - cross-organization API key binding refusal
//   - suspended organization refusal
//   - immediate revocation on the next request after removing the share
func TestShareReaderIsolation(t *testing.T) {
	freshDatabase(t)
	w := &world{baseURL: "http://localhost:" + freePort(t)}
	cfg := loadConfig(t, w.baseURL)
	exec(t, `INSERT INTO instance_auth_policy (password_login_enabled, registration_mode) VALUES (true, 'open')`)
	w.start(t, cfg)

	owner := w.signIn(t, "share-owner")
	reader := w.signIn(t, "share-reader")
	manager := w.signIn(t, "share-manager")

	var orgA string
	require.NoError(t, integrationDB.QueryRow(`SELECT id FROM organizations WHERE is_default`).Scan(&orgA))
	const orgB = "bbbbbbbb-1706-4000-8000-000000000001"
	const sourceTeam = "bbbbbbbb-1706-4000-8000-000000000002"
	const targetTeam = "bbbbbbbb-1706-4000-8000-000000000003"
	const projectID = "bbbbbbbb-1706-4000-8000-000000000004"
	const artifactID = "bbbbbbbb-1706-4000-8000-000000000005"

	exec(t, `INSERT INTO organizations (id, name, slug) VALUES ($1, 'Share Org B', 'share-org-b')`, orgB)
	exec(t, `INSERT INTO organization_members (organization_id, user_id, role) VALUES
		($1, $2, 'owner'), ($1, $3, 'member'), ($1, $4, 'admin')`,
		orgB, owner.id, reader.id, manager.id)
	exec(t, `INSERT INTO teams (id, organization_id, owner_id, name, slug, is_personal) VALUES
		($1, $3, $4, 'Shared Source', 'shared-source', false),
		($2, $3, $4, 'Receiving Target', 'receiving-target', false)`,
		sourceTeam, targetTeam, orgB, owner.id)
	exec(t, `INSERT INTO team_members (team_id, organization_id, user_id, role) VALUES
		($1, $3, $4, 'owner'),
		($2, $3, $4, 'owner'),
		($2, $3, $5, 'member'),
		($2, $3, $6, 'member')`,
		sourceTeam, targetTeam, orgB, owner.id, reader.id, manager.id)
	exec(t, `INSERT INTO projects (id, user_id, team_id, name, slug, description)
		VALUES ($1, $2, $3, 'Shared Project', 'shared-project', 'desc')`,
		projectID, owner.id, sourceTeam)
	exec(t, `INSERT INTO artifacts (id, user_id, team_id, project_id, title, slug, content, status, type)
		VALUES ($1, $2, $3, $4, 'Shared Artifact', 'shared-artifact', 'hello', 'active', 'general')`,
		artifactID, owner.id, sourceTeam, projectID)
	exec(t, `INSERT INTO team_shares (organization_id, source_team_id, target_team_id, created_by)
		VALUES ($1, $2, $3, $4)`,
		orgB, sourceTeam, targetTeam, owner.id)

	readerKeyOrgA := w.apiKey(t, reader, orgA)
	readerKeyOrgB := w.apiKey(t, reader, orgB)
	managerKeyOrgB := w.apiKey(t, manager, orgB)
	ownerKeyOrgB := w.apiKey(t, owner, orgB)

	listTeams := func(cred credential, target string) models.TeamListResponse {
		t.Helper()
		resp := w.do(t, cred, request{method: http.MethodGet, target: target})
		require.Equal(t, http.StatusOK, resp.status, resp.body)
		var out models.TeamListResponse
		require.NoError(t, json.Unmarshal([]byte(resp.body), &out))
		return out
	}

	// 0. Teams list includes shared teams alongside member teams (#1708).
	for _, target := range []string{"/api/v1/teams", "/api/v1/teams?organization_id=" + orgB} {
		listed := listTeams(readerKeyOrgB, target)
		require.Equal(t, 2, listed.TotalCount, target)
		require.Len(t, listed.Teams, 2, target)
		assert.Equal(t, targetTeam, listed.Teams[0].ID)
		assert.Equal(t, "member", listed.Teams[0].Access)
		assert.Equal(t, "member", listed.Teams[0].Role)
		assert.Equal(t, sourceTeam, listed.Teams[1].ID)
		assert.Equal(t, "shared", listed.Teams[1].Access)
		assert.Empty(t, listed.Teams[1].Role)
		assert.Empty(t, listed.Teams[1].Permissions)
		assert.Nil(t, listed.Teams[1].Sharing)
	}
	// Owner is already a member of sourceTeam: never duplicated as shared.
	ownerListed := listTeams(ownerKeyOrgB, "/api/v1/teams?organization_id="+orgB)
	require.Equal(t, 2, ownerListed.TotalCount)
	for _, tm := range ownerListed.Teams {
		assert.Equal(t, "member", tm.Access)
		assert.Equal(t, "owner", tm.Role)
	}
	// Org-A bound API key never receives org-B's shared team.
	for _, target := range []string{"/api/v1/teams", "/api/v1/teams?organization_id=" + orgB} {
		orgAListed := listTeams(readerKeyOrgA, target)
		for _, tm := range orgAListed.Teams {
			assert.NotEqual(t, sourceTeam, tm.ID, target)
			assert.NotEqual(t, orgB, tm.OrganizationID, target)
		}
	}
	// Browser session scoped to org A never sees org B's shared team.
	sessOrgA := listTeams(reader.session("reader"), "/api/v1/teams?organization_id="+orgA)
	for _, tm := range sessOrgA.Teams {
		assert.NotEqual(t, sourceTeam, tm.ID)
	}

	// 1. Pure share reader with org-B key: allowed on reader-allowed routes, 403 elsewhere.
	res := w.do(t, readerKeyOrgB, request{method: http.MethodGet, target: "/api/v1/teams/" + sourceTeam})
	require.Equal(t, http.StatusOK, res.status, res.body)
	var readerTeam models.Team
	require.NoError(t, json.Unmarshal([]byte(res.body), &readerTeam))
	assert.Equal(t, "shared", readerTeam.Access)
	assert.Empty(t, readerTeam.Role)
	assert.Empty(t, readerTeam.Permissions)
	assert.Nil(t, readerTeam.Sharing)

	assert.Equal(t, http.StatusOK, w.do(t, readerKeyOrgB, request{
		method: http.MethodGet, target: "/api/v1/teams/" + sourceTeam + "/members",
	}).status)
	assert.Equal(t, http.StatusOK, w.do(t, readerKeyOrgB, request{
		method: http.MethodGet, target: "/api/v1/" + sourceTeam + "/prompts",
	}).status)
	assert.Equal(t, http.StatusOK, w.do(t, readerKeyOrgB, request{
		method: http.MethodGet,
		target: "/api/v1/" + sourceTeam + "/relations?resource_type=artifact&resource_id=" + artifactID,
	}).status)
	assert.Equal(t, http.StatusForbidden, w.do(t, readerKeyOrgB, request{
		method: http.MethodGet, target: "/api/v1/" + sourceTeam + "/feeds",
	}).status)
	assert.Equal(t, http.StatusForbidden, w.do(t, readerKeyOrgB, request{
		method: http.MethodPut, target: "/api/v1/teams/" + sourceTeam, body: []byte(`{"name":"No"}`),
	}).status)

	// 2. Org-B admin who is a share reader: manager_shared gets management + reader-allowed reads, 403 on feeds.
	res = w.do(t, managerKeyOrgB, request{method: http.MethodGet, target: "/api/v1/teams/" + sourceTeam})
	require.Equal(t, http.StatusOK, res.status, res.body)
	var mgrTeam models.Team
	require.NoError(t, json.Unmarshal([]byte(res.body), &mgrTeam))
	assert.Equal(t, "manager_shared", mgrTeam.Access)
	assert.Equal(t, "manager", mgrTeam.Role)
	require.NotNil(t, mgrTeam.Sharing)
	assert.Equal(t, models.TeamSharingModeSelected, mgrTeam.Sharing.Mode)
	assert.Equal(t, 1, mgrTeam.Sharing.TargetCount)

	assert.Equal(t, http.StatusOK, w.do(t, managerKeyOrgB, request{
		method: http.MethodGet, target: "/api/v1/" + sourceTeam + "/prompts",
	}).status)
	assert.Equal(t, http.StatusOK, w.do(t, managerKeyOrgB, request{
		method: http.MethodGet, target: "/api/v1/" + sourceTeam + "/settings/search",
	}).status)
	assert.Equal(t, http.StatusForbidden, w.do(t, managerKeyOrgB, request{
		method: http.MethodGet, target: "/api/v1/" + sourceTeam + "/feeds",
	}).status)

	// 3. Cross-organization credential binding: reader's org-A key is refused on org-B's shared team.
	assert.Equal(t, http.StatusForbidden, w.do(t, readerKeyOrgA, request{
		method: http.MethodGet, target: "/api/v1/" + sourceTeam + "/prompts",
	}).status)
	assert.Equal(t, http.StatusNotFound, w.do(t, readerKeyOrgA, request{
		method: http.MethodGet, target: "/api/v1/teams/" + sourceTeam,
	}).status)

	// 4. Suspended organization denies both reader and manager_shared (for both
	// org-bound API keys and browser sessions).
	exec(t, `UPDATE organizations SET status = 'suspended' WHERE id = $1`, orgB)
	assert.Equal(t, http.StatusForbidden, w.do(t, readerKeyOrgB, request{
		method: http.MethodGet, target: "/api/v1/" + sourceTeam + "/prompts",
	}).status)
	assert.Equal(t, http.StatusForbidden, w.do(t, readerKeyOrgB, request{
		method: http.MethodGet, target: "/api/v1/teams/" + sourceTeam,
	}).status)
	assert.Equal(t, http.StatusForbidden, w.do(t, reader.session("reader"), request{
		method: http.MethodGet, target: "/api/v1/" + sourceTeam + "/prompts",
	}).status)
	assert.Equal(t, http.StatusNotFound, w.do(t, reader.session("reader"), request{
		method: http.MethodGet, target: "/api/v1/teams/" + sourceTeam,
	}).status)
	assert.Equal(t, http.StatusForbidden, w.do(t, manager.session("manager"), request{
		method: http.MethodGet, target: "/api/v1/" + sourceTeam + "/prompts",
	}).status)
	// Suspended org B returns no shared (or member) teams for session and refuses org-B key.
	assert.Equal(t, http.StatusForbidden, w.do(t, readerKeyOrgB, request{
		method: http.MethodGet, target: "/api/v1/teams",
	}).status)
	suspSess := listTeams(reader.session("reader"), "/api/v1/teams?organization_id="+orgB)
	assert.Zero(t, suspSess.TotalCount)
	assert.Empty(t, suspSess.Teams)
	suspUnscoped := listTeams(reader.session("reader"), "/api/v1/teams")
	for _, tm := range suspUnscoped.Teams {
		assert.NotEqual(t, sourceTeam, tm.ID)
		assert.NotEqual(t, orgB, tm.OrganizationID)
	}
	exec(t, `UPDATE organizations SET status = 'active' WHERE id = $1`, orgB)

	// 5. Removing the share takes effect on the very next request (no cross-request caching).
	exec(t, `DELETE FROM team_shares WHERE organization_id = $1 AND source_team_id = $2`, orgB, sourceTeam)
	afterRemoval := listTeams(readerKeyOrgB, "/api/v1/teams")
	require.Equal(t, 1, afterRemoval.TotalCount)
	require.Len(t, afterRemoval.Teams, 1)
	assert.Equal(t, targetTeam, afterRemoval.Teams[0].ID)
	assert.Equal(t, "member", afterRemoval.Teams[0].Access)
	assert.Equal(t, http.StatusForbidden, w.do(t, readerKeyOrgB, request{
		method: http.MethodGet, target: "/api/v1/" + sourceTeam + "/prompts",
	}).status)
	assert.Equal(t, http.StatusNotFound, w.do(t, readerKeyOrgB, request{
		method: http.MethodGet, target: "/api/v1/teams/" + sourceTeam,
	}).status)
	// Manager drops back to manager-only (privacy wall restored).
	assert.Equal(t, http.StatusForbidden, w.do(t, managerKeyOrgB, request{
		method: http.MethodGet, target: "/api/v1/" + sourceTeam + "/prompts",
	}).status)
	res = w.do(t, managerKeyOrgB, request{method: http.MethodGet, target: "/api/v1/teams/" + sourceTeam})
	require.Equal(t, http.StatusOK, res.status, res.body)
	var mgrAfter models.Team
	require.NoError(t, json.Unmarshal([]byte(res.body), &mgrAfter))
	assert.Equal(t, "manager", mgrAfter.Access)
	require.NotNil(t, mgrAfter.Sharing)
	assert.Equal(t, models.TeamSharingModeOff, mgrAfter.Sharing.Mode)
}
