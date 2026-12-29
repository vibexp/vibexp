//go:build integration

package postgres

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/lib/pq"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/vibexp/vibexp/internal/models"
	"github.com/vibexp/vibexp/internal/repositories"
)

const leaverEmail = "leaver@example.com"

// sharedContentTables are the records that stay when their author's account is
// deleted, with the column naming the author.
var sharedContentTables = map[string]string{
	"projects": "user_id", "prompts": "user_id", "artifacts": "user_id", "blueprints": "user_id", "memories": "user_id",
	"feeds": "created_by_user_id", "feed_items": "posted_by_user_id", "feed_item_replies": "posted_by_user_id",
	"comments": "user_id", "agents": "user_id", "embeddings": "user_id", "embedding_providers": "user_id",
}

// writeEverywhere makes author the author of one record of each kind in a team
// and returns the prompt.
func (f *removalFixture) writeEverywhere(t *testing.T, author, teamID string) string {
	t.Helper()
	project := insertTestProject(t, author, teamID)
	prompt := insertTestPrompt(t, author, teamID, project, "p-"+author[:8], "body", "published")
	var feed, item string
	row := func(dest *string, query string, args ...any) {
		t.Helper()
		require.NoError(t, integrationDB.QueryRowContext(context.Background(), query, args...).Scan(dest))
	}
	row(&feed, `INSERT INTO feeds (team_id, name, created_by_user_id) VALUES ($1, $2, $3) RETURNING id`,
		teamID, "feed "+author[:8], author)
	row(&item, `INSERT INTO feed_items (team_id, feed_id, title, content, excerpt, ai_assistant_name, posted_by_user_id)
		VALUES ($1, $2, 't', 'c', 'e', 'a', $3) RETURNING id`, teamID, feed, author)
	f.exec(t, `INSERT INTO feed_item_replies (team_id, feed_item_id, content, posted_by_user_id)
		VALUES ($1, $2, 'r', $3)`, teamID, item, author)
	f.exec(t, `INSERT INTO artifacts (slug, title, content, user_id, team_id, project_id)
		VALUES ($1, 't', 'c', $2, $3, $4)`, "a-"+author[:8], author, teamID, project)
	f.exec(t, `INSERT INTO blueprints (slug, path, title, content, user_id, team_id, project_id)
		VALUES ($1::varchar, $1::text, 't', 'c', $2, $3, $4)`, "b-"+author[:8], author, teamID, project)
	f.exec(t, `INSERT INTO memories (text, user_id, team_id, project_id) VALUES ('m', $1, $2, $3)`, author, teamID, project)
	f.exec(t, `INSERT INTO comments (team_id, resource_type, resource_id, user_id, content)
		VALUES ($1, 'prompt', $2, $3, 'c')`, teamID, prompt, author)
	f.exec(t, `INSERT INTO agents (user_id, team_id, name, description, credentials)
		VALUES ($1, $2, $3, 'd', '{"token": "secret"}')`, author, teamID, "agent "+author[:8])
	f.exec(t, `INSERT INTO embeddings (user_id, team_id, entity_type, entity_id, vector_embeddings, content, model_id)
		VALUES ($1, $2, 'prompt', $3, array_fill(0.1, ARRAY[1024])::vector, 'c', 'm')`, author, teamID, prompt)
	f.exec(t, `INSERT INTO embedding_providers (user_id, team_id, name, provider_type, model, base_url, api_key_encrypted)
		VALUES ($1, $2, $3, 'openai', 'm', 'http://x', '')`, author, teamID, "provider "+author[:8])
	return prompt
}

func (f *removalFixture) join(t *testing.T, teamID, userID string) {
	t.Helper()
	now := time.Now()
	require.NoError(t, NewTeamMemberRepository(integrationDB).Create(context.Background(), &models.TeamMember{
		TeamID: teamID, UserID: userID, Role: models.TeamMemberRoleMember, CreatedAt: now, UpdatedAt: now,
	}))
}

// requireDeleted deletes the member's account.
func (f *removalFixture) requireDeleted(t *testing.T) {
	t.Helper()
	handovers, found, err := NewAdminRepository(integrationDB).DeleteUserIfUnblocked(context.Background(), f.member)
	require.NoError(t, err)
	require.Empty(t, handovers, "the fixture's member owns no shared team")
	require.True(t, found)
}

// columnsContaining returns every text column of every table that holds text.
func (f *removalFixture) columnsContaining(t *testing.T, text string) []string {
	t.Helper()
	ctx := context.Background()
	rows, err := integrationDB.QueryContext(ctx, `
		SELECT c.table_name, c.column_name FROM information_schema.columns c
		JOIN information_schema.tables t USING (table_schema, table_name)
		WHERE c.table_schema = 'public' AND t.table_type = 'BASE TABLE'
		  AND c.data_type IN ('text', 'character varying', 'jsonb', 'json', 'ARRAY')
		ORDER BY 1, 2`)
	require.NoError(t, err)
	var columns [][2]string
	for rows.Next() {
		var c [2]string
		require.NoError(t, rows.Scan(&c[0], &c[1]))
		columns = append(columns, c)
	}
	require.NoError(t, rows.Err())
	require.NoError(t, rows.Close())
	require.Greater(t, len(columns), 100, "fixture: the columns must be found")
	var found []string
	for _, c := range columns {
		query := `SELECT count(*) FROM ` + pq.QuoteIdentifier(c[0]) +
			` WHERE position($1 IN lower(` + pq.QuoteIdentifier(c[1]) + `::text)) > 0`
		if f.count(t, query, text) > 0 {
			found = append(found, c[0]+"."+c[1])
		}
	}
	return found
}

// What a deleted user made in a shared team stays, their private workspace is
// frozen for 30 days (no members can access it, #1979), and nobody else loses
// anything outside of it (#1912).
func TestIntegrationAdminDeleteUser_KeepsSharedContent(t *testing.T) {
	f := newRemovalFixture(t)
	shared := f.team(t, "shared", false)
	f.join(t, shared, f.member)
	f.join(t, f.workspace, f.inviter)
	f.writeEverywhere(t, f.member, shared)
	f.writeEverywhere(t, f.inviter, shared)
	guest := f.writeEverywhere(t, f.inviter, f.workspace)
	f.exec(t, `INSERT INTO attachments (owner_type, owner_id, team_id, user_id, file_name, content_type, size_bytes, gcs_object_key)
		VALUES ('prompt', $1, $2, $3, 'f', 'text/plain', 1, 'workspace-object')`, guest, f.workspace, f.member)

	f.requireDeleted(t)

	for table, author := range sharedContentTables {
		for _, user := range []string{f.member, f.inviter} {
			assert.Equal(t, 1, f.count(t, `SELECT count(*) FROM `+table+` WHERE team_id = $1 AND `+author+` = $2`,
				shared, user), table)
		}
		assert.Equal(t, 1, f.count(t, `SELECT count(*) FROM `+table+` WHERE team_id = $1 AND `+author+` = $2`,
			f.workspace, f.inviter),
			"frozen workspace retains its %s for 30 days", table)
	}
	assert.Equal(t, 1, f.count(t, `SELECT count(*) FROM teams WHERE id = $1`, f.workspace),
		"private workspace stays frozen for 30 days")
	assert.Zero(t, f.count(t, `SELECT count(*) FROM team_members WHERE team_id = $1`, f.workspace),
		"nobody has access to the frozen workspace")
	assert.Equal(t, 1, f.count(t, `SELECT count(*) FROM agents WHERE credentials IS NULL AND user_id = $1`, f.member))
	assert.Equal(t, 1, f.count(t, `SELECT count(*) FROM agents WHERE credentials IS NOT NULL AND team_id = $1`, shared),
		"somebody else's agent keeps its credentials")
}

// No personal data and no access outlives the account.
func TestIntegrationAdminDeleteUser_RemovesPersonalData(t *testing.T) {
	f := newRemovalFixture(t)
	ctx := context.Background()
	shared := f.team(t, "shared", false)
	f.join(t, shared, f.member)
	mine, theirs := f.writeEverywhere(t, f.member, shared), f.writeEverywhere(t, f.inviter, shared)
	f.exec(t, `UPDATE users SET idp_provider = 'oidc', idp_subject = 'sub-1', google_id = 'g-1',
		avatar_url = 'https://a/b.png', email_verified_at = now(), last_organization_id = $2 WHERE id = $1`, f.member, f.orgID)
	for _, q := range []string{
		`INSERT INTO user_identities (user_id, provider, subject) VALUES ($1, 'oidc', 'sub-1')`,
		`INSERT INTO user_credentials (user_id, password_hash) VALUES ($1, 'hash')`,
		`INSERT INTO user_preferences (user_id) VALUES ($1)`,
		`INSERT INTO notifications (recipient_user_id, type, category, title) VALUES ($1, 't', 'c', 'hi')`,
		`INSERT INTO instance_admins (user_id) VALUES ($1)`,
		`INSERT INTO activities (user_id, activity_type, entity_type, description) VALUES ($1, 'a', 'e', 'd')`,
		`INSERT INTO agent_executions (agent_id, user_id) SELECT id, $1 FROM agents WHERE user_id = $1`,
		`INSERT INTO api_keys (user_id, name, key_hash, key_prefix, organization_id)
			VALUES ($1, 'k', 'h2', 'p2', (SELECT id FROM organizations WHERE is_default))`,
		`INSERT INTO sessions (id_hash, user_id, auth_method, access_expires_at, expires_at)
			VALUES (sha256(gen_random_uuid()::text::bytea), $1, 'oidc', now() + interval '1 hour', now() + interval '1 day')`,
	} {
		f.exec(t, q, f.member)
	}
	f.exec(t, `INSERT INTO prompt_shares (prompt_id, share_token, share_type, created_by) VALUES ($1, 'mine', 'public', $2)`,
		mine, f.member)
	f.exec(t, `INSERT INTO prompt_shares (prompt_id, share_token, share_type, created_by) VALUES ($1, 'theirs', 'restricted', $2)`,
		theirs, f.inviter)
	f.exec(t, `INSERT INTO prompt_share_access (share_id, email)
		SELECT id, unnest(ARRAY['Leaver@Example.com', 'other@example.com']) FROM prompt_shares WHERE share_token = 'theirs'`)
	f.exec(t, `INSERT INTO resource_access_events (team_id, user_id, resource_type, resource_id, source, user_agent, source_ip)
		VALUES ($1, $2, 'prompt', $3, 'web', 'Firefox', '203.0.113.7')`, shared, f.member, theirs)
	for i, status := range []string{"pending", "accepted"} {
		f.exec(t, `INSERT INTO team_invitations (team_id, inviter_id, invitee_email, token, status, expires_at)
			VALUES ($1, $2, $3, $4, $5, now())`, shared, f.inviter, leaverEmail, "to-"+status, status)
		f.exec(t, `INSERT INTO organization_invitations (organization_id, inviter_id, invitee_email, role, token, status, expires_at)
			VALUES ($1, $2, $3, 'member', $4, $5, now())`, f.orgID, f.inviter, leaverEmail, "to-"+status, status)
		f.exec(t, `INSERT INTO team_invitations (team_id, inviter_id, invitee_email, token, expires_at)
			VALUES ($1, $2, 'new@example.com', $3, now())`, shared, f.member, []string{"from-1", "from-2"}[i])
	}
	require.NotEmpty(t, f.columnsContaining(t, leaverEmail), "fixture: the email must be found before")

	f.requireDeleted(t)

	assert.Empty(t, f.columnsContaining(t, leaverEmail), "copies of the email")
	assert.Equal(t, 1, f.count(t, `SELECT count(*) FROM users WHERE id = $1 AND status = 'deleted' AND name = 'Deleted user'
		AND avatar_url IS NULL AND google_id IS NULL AND idp_provider IS NULL AND idp_subject IS NULL
		AND email_verified_at IS NULL AND last_organization_id IS NULL AND api_tokens_valid_after IS NOT NULL`, f.member))
	for table, column := range map[string]string{
		"user_identities": "user_id", "user_credentials": "user_id", "user_preferences": "user_id",
		"notifications": "recipient_user_id", "instance_admins": "user_id", "activities": "user_id",
		"agent_executions": "user_id", "api_keys": "user_id", "sessions": "user_id", "team_members": "user_id",
		"prompt_shares": "created_by", "team_invitations": "inviter_id",
	} {
		assert.Zero(t, f.count(t, `SELECT count(*) FROM `+table+` WHERE `+column+` = $1`, f.member), table)
	}
	assert.Zero(t, f.count(t, `SELECT count(*) FROM organization_members WHERE user_id = $1 AND removed_at IS NULL`, f.member),
		"no active organization memberships remain")
	assert.Equal(t, 1, f.count(t,
		`SELECT count(*) FROM organization_members WHERE user_id = $1 AND removed_at IS NOT NULL AND purge_after > now()`, f.member),
		"membership is marked removed with 30-day retention")
	assert.Equal(t, 1, f.count(t, `SELECT count(*) FROM resource_access_events
		WHERE user_id = $1 AND source_ip IS NULL AND user_agent IS NULL`, f.member), "the read stays, without its origin")
	assert.Equal(t, 1, f.count(t, `SELECT count(*) FROM prompt_shares WHERE share_token = 'theirs'`))
	assert.Equal(t, 1, f.count(t, `SELECT count(*) FROM prompt_share_access`), "the other reader keeps access")

	// The address is free again, for an account that starts empty.
	users := NewUserRepository(integrationDB)
	_, err := users.GetByEmail(ctx, leaverEmail)
	require.ErrorIs(t, err, repositories.ErrUserNotFound)
	again := createOrgTestUser(t, "leaver")
	assert.Equal(t, leaverEmail, again.Email)
	assert.NotEqual(t, f.member, again.ID)
	for table, author := range sharedContentTables {
		assert.Zero(t, f.count(t, `SELECT count(*) FROM `+table+` WHERE `+author+` = $1`, again.ID), table)
	}
}

// The shared teams the user owns do not stop the delete and do not end with it
// (#1783): they pass to an owner of their organization, with what is in them,
// also a team nobody else was in.
func TestIntegrationAdminDeleteUser_PassesOwnedTeamsOn(t *testing.T) {
	f := newRemovalFixture(t)
	ctx := context.Background()
	alone, busy := f.teamOf(t, f.member, "alone", false), f.teamOf(t, f.member, "busy", false)
	other := createOrgTestUser(t, "colleague").ID
	f.join(t, busy, other)
	prompt := f.writeEverywhere(t, f.member, busy)

	handovers, found, err := NewAdminRepository(integrationDB).DeleteUserIfUnblocked(ctx, f.member)

	require.NoError(t, err)
	require.True(t, found)
	assert.Equal(t, []models.AccountTeamHandover{{
		OrganizationID: f.orgID, NewOwnerID: f.inviter,
		Teams: []models.TransferredTeam{{ID: alone, Name: "alone"}, {ID: busy, Name: "busy"}},
	}}, handovers)
	for _, team := range []string{alone, busy} {
		assert.Equal(t, 1, f.count(t, `SELECT count(*) FROM teams WHERE id = $1 AND owner_id = $2`, team, f.inviter))
		assert.Equal(t, 1, f.count(t,
			`SELECT count(*) FROM team_members WHERE team_id = $1 AND user_id = $2 AND role = 'owner'`, team, f.inviter),
			"the new owner is a member of the team, as its owner")
		assert.Zero(t, f.count(t, `SELECT count(*) FROM team_members WHERE team_id = $1 AND user_id = $2`,
			team, f.member))
	}
	assert.Equal(t, 1, f.count(t, `SELECT count(*) FROM team_members WHERE team_id = $1 AND user_id = $2`, busy, other),
		"the other members stay")
	assert.Equal(t, 1, f.count(t, `SELECT count(*) FROM prompts WHERE id = $1 AND user_id = $2`, prompt, f.member),
		"what the user wrote in the team stays, with its author")
	assert.Equal(t, 1, f.count(t, `SELECT count(*) FROM users WHERE id = $1 AND status = 'deleted'`, f.member))
	assert.Equal(t, 1, f.count(t, `SELECT count(*) FROM teams WHERE id = $1`, f.workspace),
		"the private workspace stays frozen for 30 days (#1979)")
	assert.Zero(t, f.count(t, `SELECT count(*) FROM teams t JOIN users u ON u.id = t.owner_id WHERE u.status = 'deleted' AND NOT t.is_personal`))
}

// The teams go to the organization's longest-standing other owner whose account
// is active, or else to its longest-standing such admin; a member never gets
// them. With neither, the delete is refused and nothing changes.
func TestIntegrationAdminDeleteUser_WhoTakesTheTeams(t *testing.T) {
	type candidate struct {
		name   string
		role   models.OrganizationRole
		age    int // days in the organization
		status string
	}
	active := models.UserStatusActive
	for name, tc := range map[string]struct {
		others []candidate
		want   string
	}{
		"the longest-standing owner, before an older admin": {
			[]candidate{
				{"admin-old", models.OrganizationRoleAdmin, 90, active},
				{"owner-new", models.OrganizationRoleOwner, 10, active},
				{"owner-old", models.OrganizationRoleOwner, 50, active},
			}, "owner-old",
		},
		"an owner whose account is suspended is passed over": {
			[]candidate{
				{"owner-suspended", models.OrganizationRoleOwner, 90, models.UserStatusSuspended},
				{"admin", models.OrganizationRoleAdmin, 10, active},
			}, "admin",
		},
		"without another owner, the longest-standing admin": {
			[]candidate{
				{"member-old", models.OrganizationRoleMember, 90, active},
				{"admin-new", models.OrganizationRoleAdmin, 10, active},
				{"admin-old", models.OrganizationRoleAdmin, 50, active},
			}, "admin-old",
		},
		"members only: nobody": {
			[]candidate{{"member", models.OrganizationRoleMember, 90, active}}, "",
		},
	} {
		t.Run(name, func(t *testing.T) {
			f := newRemovalFixture(t)
			ctx := context.Background()
			// The fixture's own owner leaves the organization: the cases name everyone.
			f.exec(t, `DELETE FROM organization_members WHERE user_id = $1`, f.inviter)
			ids := map[string]string{}
			for _, c := range tc.others {
				id := createOrgTestUser(t, c.name).ID
				ids[c.name] = id
				setOrgRole(t, id, c.role)
				f.exec(t, `UPDATE organization_members SET created_at = now() - make_interval(days => $2) WHERE user_id = $1`,
					id, c.age)
				f.exec(t, `UPDATE users SET status = $2 WHERE id = $1`, id, c.status)
			}
			team := f.teamOf(t, f.member, "shared", false)

			handovers, found, err := NewAdminRepository(integrationDB).DeleteUserIfUnblocked(ctx, f.member)

			if tc.want == "" {
				require.ErrorIs(t, err, repositories.ErrNoOrganizationTeamOwner)
				assert.False(t, found)
				assert.Empty(t, handovers)
				assert.Equal(t, 1, f.count(t,
					`SELECT count(*) FROM users WHERE id = $1 AND status = 'active' AND email = $2`, f.member, leaverEmail))
				assert.Equal(t, 1, f.count(t, `SELECT count(*) FROM teams WHERE id = $1 AND owner_id = $2`, team, f.member))
				assert.Equal(t, 1, f.count(t, `SELECT count(*) FROM teams WHERE id = $1`, f.workspace))
				return
			}
			require.NoError(t, err)
			require.True(t, found)
			require.Len(t, handovers, 1)
			assert.Equal(t, ids[tc.want], handovers[0].NewOwnerID)
			assert.Equal(t, 1, f.count(t, `SELECT count(*) FROM teams WHERE id = $1 AND owner_id = $2`, team, ids[tc.want]))
		})
	}
}

// The only owner of an organization cannot be deleted, with or without a team
// of their own, and nothing has changed then.
func TestIntegrationAdminDeleteUser_RefusedForTheOnlyOrganizationOwner(t *testing.T) {
	f := newRemovalFixture(t)
	team := f.teamOf(t, f.member, "alone", false)
	setOrgRole(t, f.inviter, models.OrganizationRoleAdmin)
	setOrgRole(t, f.member, models.OrganizationRoleOwner)
	handovers, _, err := NewAdminRepository(integrationDB).DeleteUserIfUnblocked(context.Background(), f.member)

	require.ErrorIs(t, err, repositories.ErrOnlyOrganizationOwner)
	assert.Empty(t, handovers)
	assert.Equal(t, 1, f.count(t, `SELECT count(*) FROM users WHERE id = $1 AND status = 'active' AND email = $2`,
		f.member, leaverEmail))
	assert.Equal(t, 1, f.count(t, `SELECT count(*) FROM teams WHERE id = $1 AND owner_id = $2`, team, f.member))
	assert.Equal(t, 1, f.count(t, `SELECT count(*) FROM teams WHERE id = $1`, f.workspace))
}

// Deleting an account again changes nothing, and an unknown id is not found.
func TestIntegrationAdminDeleteUser_AlreadyDeletedOrUnknown(t *testing.T) {
	f := newRemovalFixture(t)
	ctx := context.Background()
	repo := NewAdminRepository(integrationDB)
	f.requireDeleted(t)
	before := f.count(t, `SELECT version FROM users WHERE id = $1`, f.member)

	_, _, err := repo.DeleteUserIfUnblocked(ctx, f.member)
	require.ErrorIs(t, err, repositories.ErrUserAlreadyDeleted)
	renamed, err := repo.UpdateUserName(ctx, f.member, "Leaver")
	require.NoError(t, err)
	assert.False(t, renamed, "a name must not come back on a deleted account")
	assert.Equal(t, before, f.count(t, `SELECT version FROM users WHERE id = $1`, f.member))

	_, found, err := repo.DeleteUserIfUnblocked(ctx, "00000000-0000-0000-0000-000000000001")
	require.NoError(t, err)
	assert.False(t, found)
}

// Deleting an account freezes its private workspaces for 30 days (#1979):
// an org admin can transfer the workspace, cannot restore the deleted member,
// after 30 days the workspace purge deletes the workspace and its objects, and
// the account purge does not pick up the already-retired account twice.
func TestIntegrationAdminDeleteUser_FreezesWorkspaceForTransferRestoreAndPurge(t *testing.T) {
	f := newRemovalFixture(t)
	ctx := context.Background()
	orgs := NewOrganizationRepository(integrationDB)

	// Add a second organization with its own private workspace for f.member.
	var secondOrgID string
	require.NoError(t, integrationDB.QueryRowContext(ctx,
		`INSERT INTO organizations (name, slug, is_default) VALUES ('Second Org', $1, false) RETURNING id`,
		"second-"+f.member[:8]).Scan(&secondOrgID))
	t.Cleanup(func() {
		_, _ = integrationDB.ExecContext(context.Background(), `DELETE FROM audit_events WHERE organization_id = $1`, secondOrgID)
		_, _ = integrationDB.ExecContext(context.Background(), `DELETE FROM teams WHERE organization_id = $1`, secondOrgID)
		_, _ = integrationDB.ExecContext(context.Background(), `DELETE FROM organizations WHERE id = $1`, secondOrgID)
	})
	f.exec(t, `INSERT INTO organization_members (organization_id, user_id, role) VALUES ($1, $2, 'owner'), ($1, $3, 'member')`,
		secondOrgID, f.inviter, f.member)
	var secondWorkspace string
	require.NoError(t, integrationDB.QueryRowContext(ctx,
		`INSERT INTO teams (organization_id, owner_id, name, slug, description, is_personal)
		 VALUES ($1, $2, 'Private', $3, '', true) RETURNING id`,
		secondOrgID, f.member, "ws-"+f.member[:8]).Scan(&secondWorkspace))
	secondPrompt := f.writeEverywhere(t, f.member, secondWorkspace)
	f.exec(t, `INSERT INTO attachments (owner_type, owner_id, team_id, user_id, file_name, content_type, size_bytes, gcs_object_key)
		VALUES ('prompt', $1, $2, $3, 'f', 'text/plain', 1, 'second-ws-object')`, secondPrompt, secondWorkspace, f.member)

	// Delete the account.
	f.requireDeleted(t)

	// 1. RestoreMember refuses the deleted account.
	_, err := orgs.RestoreMember(ctx, repositories.OrganizationMemberRestore{
		OrganizationID: f.orgID, ActorID: f.inviter, UserID: f.member,
		Workspace: models.Team{Name: "Private", Slug: "restored-" + f.member[:8]},
	}, func(map[string]models.OrganizationRole, models.OrganizationRole) error { return nil })
	require.ErrorIs(t, err, repositories.ErrOrganizationMemberAccountDeleted)

	// 2. TransferMemberWorkspace succeeds in the default org during the 30-day window.
	team, err := f.transfer(t, f.inviter, "saved-"+f.member[:8])
	require.NoError(t, err)
	assert.Equal(t, f.workspace, team.ID)
	assert.Equal(t, f.inviter, team.OwnerID)

	// 3. After 30 days, workspace purge deletes the remaining frozen workspace and its objects.
	f.exec(t, `UPDATE organization_members SET purge_after = now() - interval '1 minute' WHERE user_id = $1`, f.member)
	dueWS, err := orgs.ListWorkspacesDueForPurge(ctx, nil, 50)
	require.NoError(t, err)
	var targetWS *models.PurgeDueWorkspace
	for i := range dueWS {
		if dueWS[i].TeamID == secondWorkspace {
			targetWS = &dueWS[i]
			break
		}
	}
	require.NotNil(t, targetWS, "frozen workspace must be listed for purge after 30 days")
	var deletedKeys []string
	purged, err := orgs.PurgeWorkspace(ctx, *targetWS, func(keys []string) error {
		deletedKeys = keys
		return nil
	})
	require.NoError(t, err)
	assert.True(t, purged)
	assert.Equal(t, []string{"second-ws-object"}, deletedKeys)
	assert.Zero(t, f.count(t, `SELECT count(*) FROM teams WHERE id = $1`, secondWorkspace))

	// 4. Account purge does not pick up the already-retired account twice.
	dueAccounts, err := NewAccountPurgeRepository(integrationDB).ListAccountsDueForPurge(ctx, nil, 50)
	require.NoError(t, err)
	for _, a := range dueAccounts {
		assert.NotEqual(t, f.member, a.UserID, "retired account must not be picked up again by account purge")
	}
}

// A team handed to the user while their account is being deleted never ends up
// with a deleted owner, whichever gets there first.
func TestIntegrationAdminDeleteUser_ConcurrentTransfer(t *testing.T) {
	ctx := context.Background()
	for range 10 {
		f := newRemovalFixture(t)
		team := f.team(t, "shared", false)
		f.join(t, team, f.member)
		deleted := make(chan error, 1)
		go func() {
			_, _, err := NewAdminRepository(integrationDB).DeleteUserIfUnblocked(ctx, f.member)
			deleted <- err
		}()
		_ = NewTeamRepository(integrationDB).TransferOwnership(ctx, team, f.inviter, f.member)
		_ = <-deleted
		require.Zero(t, f.count(t, `SELECT count(*) FROM teams t JOIN users u ON u.id = t.owner_id WHERE u.status = 'deleted' AND NOT t.is_personal`))
	}
}

// The transfer has the team but has not committed when the delete starts: the
// delete waits for it and then passes the team on.
func TestIntegrationAdminDeleteUser_SeesATransferItWaitedFor(t *testing.T) {
	f := newRemovalFixture(t)
	ctx := context.Background()
	team := f.team(t, "shared", false)
	f.join(t, team, f.member)
	tx, err := integrationDB.BeginTx(ctx, nil)
	require.NoError(t, err)
	defer tx.Rollback() //nolint:errcheck
	_, err = tx.ExecContext(ctx, `UPDATE teams SET owner_id = $1 WHERE id = $2`, f.member, team)
	require.NoError(t, err)

	type result struct {
		handovers []models.AccountTeamHandover
		err       error
	}
	done := make(chan result, 1)
	go func() {
		handovers, _, err := NewAdminRepository(integrationDB).DeleteUserIfUnblocked(ctx, f.member)
		done <- result{handovers, err}
	}()
	require.Eventually(t, func() bool {
		return f.count(t, `SELECT count(*) FROM pg_stat_activity
			WHERE datname = current_database() AND wait_event_type = 'Lock'`) > 0
	}, 5*time.Second, 5*time.Millisecond)
	require.NoError(t, tx.Commit())

	got := <-done
	require.NoError(t, got.err)
	require.Len(t, got.handovers, 1)
	assert.Equal(t, []models.TransferredTeam{{ID: team, Name: "shared"}}, got.handovers[0].Teams)
	assert.Equal(t, 1, f.count(t, `SELECT count(*) FROM teams WHERE id = $1 AND owner_id = $2`, team, f.inviter))
}

// The database itself refuses to delete a user row that shared content or a
// team still points to, and the rollback of a new account still works.
func TestIntegrationUserRow_IsProtectedByItsContent(t *testing.T) {
	f := newRemovalFixture(t)
	ctx := context.Background()
	users := NewUserRepository(integrationDB)
	require.NoError(t, users.DeleteByID(ctx, f.member), "a new account goes with its private workspace")
	assert.Zero(t, f.count(t, `SELECT count(*) FROM teams WHERE id = $1`, f.workspace))

	shared := f.team(t, "shared", false)
	for table, author := range sharedContentTables {
		writer := createOrgTestUser(t, "writer-"+table).ID
		f.writeEverywhere(t, writer, shared)
		// Leave the writer only the records of this one table.
		for _, other := range []string{
			"embedding_providers", "embeddings", "agents", "comments", "memories", "blueprints", "artifacts",
			"feed_item_replies", "feed_items", "feeds", "prompts", "projects",
		} {
			if other != table {
				f.exec(t, `UPDATE `+other+` SET `+sharedContentTables[other]+` = $2 WHERE `+sharedContentTables[other]+` = $1`,
					writer, f.inviter)
			}
		}
		_, err := integrationDB.ExecContext(ctx, `DELETE FROM users WHERE id = $1`, writer)
		var pqErr *pq.Error
		require.ErrorAs(t, err, &pqErr, "%s.%s", table, author)
		assert.Equal(t, pq.ErrorCode("23503"), pqErr.Code, table)
		assert.Equal(t, table, pqErr.Table)
	}
	owner := createOrgTestUser(t, "team-owner").ID
	f.teamOf(t, owner, "owned", false)
	require.Error(t, users.DeleteByID(ctx, owner))
	assert.Equal(t, 1, f.count(t, `SELECT count(*) FROM teams WHERE owner_id = $1`, owner))
}

// during runs op while the delete holds all its locks, just before it commits.
func (f *removalFixture) during(t *testing.T, op func(ctx context.Context) error) error {
	t.Helper()
	ctx := context.Background()
	done := make(chan error, 1)
	repo := &AdminRepository{db: integrationDB}
	repo.beforeDeleteCommit = func() {
		go func() { done <- op(ctx) }()
		f.waitForALockWait(t, "the write waits for the delete")
	}
	_, found, err := repo.DeleteUserIfUnblocked(ctx, f.member)
	require.NoError(t, err)
	require.True(t, found)
	return <-done
}

// A request that was still running when the account was deleted cannot give it
// personal data or a way in again.
func TestIntegrationAdminDeleteUser_RefusesLateWrites(t *testing.T) {
	updates := map[string]func(ctx context.Context, id string) error{
		"own name": func(ctx context.Context, id string) error {
			return NewUserRepository(integrationDB).UpdateName(ctx, id, "Jane Leaver")
		},
		"last organization": func(ctx context.Context, id string) error {
			orgs := NewOrganizationRepository(integrationDB)
			org, err := orgs.GetDefault(ctx)
			if err != nil {
				return err
			}
			if err = orgs.SetLastOrganization(ctx, org.ID, id); errors.Is(err, repositories.ErrOrganizationMemberNotFound) {
				return repositories.ErrUserNotFound
			}
			return err
		},
		"reactivation": func(ctx context.Context, id string) error {
			updated, err := NewAdminRepository(integrationDB).UpdateUserStatus(ctx, id, models.UserStatusActive)
			if err == nil && !updated {
				return repositories.ErrUserNotFound
			}
			return err
		},
	}
	for name, write := range updates {
		t.Run(name, func(t *testing.T) {
			f := newRemovalFixture(t)
			err := f.during(t, func(ctx context.Context) error { return write(ctx, f.member) })
			require.ErrorIs(t, err, repositories.ErrUserNotFound)
			assert.Equal(t, 1, f.count(t, `SELECT count(*) FROM users
				WHERE id = $1 AND status = 'deleted' AND name = 'Deleted user' AND last_organization_id IS NULL`, f.member))
		})
	}

	inserts := map[string]func(ctx context.Context, id string) error{
		"user_identities": func(ctx context.Context, id string) error {
			return NewUserIdentityRepository(integrationDB).Upsert(ctx, id, "oidc", "sub-1")
		},
		"instance_admins": func(ctx context.Context, id string) error {
			_, err := NewInstanceAdminRepository(integrationDB).Grant(ctx, id, nil)
			return err
		},
		"user_credentials": func(ctx context.Context, id string) error {
			return NewUserCredentialRepository(integrationDB).Upsert(ctx, id, "hash")
		},
		"sessions": func(ctx context.Context, id string) error {
			return NewUserSessionRepository(integrationDB).Create(ctx, &models.UserSession{
				IDHash: []byte("0123456789abcdef0123456789abcdef"), UserID: id, AuthMethod: "oauth",
				RefreshTokenEnc: "t", AccessExpiresAt: time.Now().Add(time.Hour), ExpiresAt: time.Now().Add(time.Hour),
			})
		},
	}
	for table, write := range inserts {
		t.Run(table, func(t *testing.T) {
			f := newRemovalFixture(t)
			require.Error(t, f.during(t, func(ctx context.Context) error { return write(ctx, f.member) }))
			assert.Zero(t, f.count(t, `SELECT count(*) FROM `+table+` WHERE user_id = $1`, f.member))
		})
	}
}

// Every table whose rows belong to an account refuses rows for a deleted one.
// A new table with a cascading key to users needs the trigger refuse_deleted_user
// (migration 031) as well.
func TestIntegrationDeletedUser_EveryPersonalTableIsGuarded(t *testing.T) {
	var unguarded []string
	require.NoError(t, integrationDB.QueryRow(`
		SELECT COALESCE(array_agg(c.conrelid::regclass::text || '.' || a.attname), '{}')
		FROM pg_constraint c
		JOIN pg_attribute a ON a.attrelid = c.conrelid AND a.attnum = c.conkey[1]
		WHERE c.contype = 'f' AND c.confrelid = 'users'::regclass AND c.confdeltype = 'c'
		  AND NOT EXISTS (SELECT 1 FROM pg_trigger g JOIN pg_proc p ON p.oid = g.tgfoid
			WHERE g.tgrelid = c.conrelid AND p.proname = 'refuse_deleted_user'
			  AND encode(g.tgargs, 'escape') = a.attname || '\000')`).Scan(pq.Array(&unguarded)))
	assert.Empty(t, unguarded)
}

// An edit of an agent that was loaded before its creator's account ended must
// not store the credentials again.
func TestIntegrationAdminDeleteUser_CredentialsStayCleared(t *testing.T) {
	f := newRemovalFixture(t)
	ctx := context.Background()
	shared := f.team(t, "shared", false)
	f.join(t, shared, f.member)
	f.writeEverywhere(t, f.member, shared)
	var id string
	require.NoError(t, integrationDB.QueryRow(`
		UPDATE agents SET credentials = '{"token": {"value": "secret"}}' WHERE user_id = $1 RETURNING id`, f.member).Scan(&id))
	repo := NewAgentRepository(integrationDB)
	agent, err := repo.GetByID(ctx, f.member, shared, id)
	require.NoError(t, err)

	f.requireDeleted(t)

	require.Error(t, repo.Update(ctx, agent))
	assert.Equal(t, 1, f.count(t, `SELECT count(*) FROM agents WHERE id = $1 AND credentials IS NULL`, id))
}

// Requests that reach the user row last must neither deadlock with the end of
// the account nor bring it back, whichever side comes first.
func TestIntegrationAdminDeleteUser_NoDeadlock(t *testing.T) {
	ctx := context.Background()
	races := map[string]func(t *testing.T, f *removalFixture) func() error{
		"accept as a removed member": func(t *testing.T, f *removalFixture) func() error {
			f.remove(t)
			invitation := f.offer(t, models.OrganizationRoleMember)
			f.exec(t, `UPDATE organization_invitations SET invitee_email = $1`, leaverEmail)
			return func() error {
				_, err := f.repo.Accept(ctx, invitation, f.member, testWorkspace)
				return err
			}
		},
		"restore": func(t *testing.T, f *removalFixture) func() error {
			f.remove(t)
			return func() error {
				_, err := f.orgs.RestoreMember(ctx, repositories.OrganizationMemberRestore{
					OrganizationID: f.orgID, ActorID: f.inviter, UserID: f.member, Workspace: testWorkspace,
				}, func(map[string]models.OrganizationRole, models.OrganizationRole) error { return nil })
				return err
			}
		},
		"delete the default team": func(t *testing.T, f *removalFixture) func() error {
			shared := f.team(t, "shared", false)
			f.join(t, shared, f.member)
			f.writeEverywhere(t, f.member, shared)
			setDefaultTeam(t, f.member, shared)
			return func() error { return NewTeamRepository(integrationDB).Delete(ctx, f.inviter, shared) }
		},
		"write in the workspace": func(t *testing.T, f *removalFixture) func() error {
			return func() error {
				_, err := integrationDB.Exec(`INSERT INTO feeds (team_id, name, created_by_user_id) VALUES ($1, 'late', $2)`,
					f.workspace, f.member)
				return err
			}
		},
		"grant instance admin": func(_ *testing.T, f *removalFixture) func() error {
			return func() error {
				_, err := NewInstanceAdminRepository(integrationDB).Grant(ctx, f.member, &f.inviter)
				return err
			}
		},
	}
	for name, prepare := range races {
		t.Run(name, func(t *testing.T) {
			for i := range 16 {
				f := newRemovalFixture(t)
				run := prepare(t, f)
				var raceErr, deleteErr error
				var wg sync.WaitGroup
				wg.Go(func() { time.Sleep(time.Duration(i%8) * time.Millisecond); raceErr = run() })
				wg.Go(func() { _, _, deleteErr = NewAdminRepository(integrationDB).DeleteUserIfUnblocked(ctx, f.member) })
				wg.Wait()

				require.NoError(t, deleteErr)
				if raceErr != nil {
					require.NotContains(t, raceErr.Error(), "deadlock")
				}
				require.Equal(t, 1, f.count(t, `SELECT count(*) FROM users u WHERE id = $1 AND status = 'deleted'
					AND last_organization_id IS NULL
					AND NOT EXISTS (SELECT 1 FROM teams WHERE owner_id = u.id AND NOT is_personal)
					AND NOT EXISTS (SELECT 1 FROM instance_admins WHERE user_id = u.id)
					AND NOT EXISTS (SELECT 1 FROM organization_members WHERE user_id = u.id AND removed_at IS NULL)
					AND NOT EXISTS (SELECT 1 FROM team_members WHERE user_id = u.id)`, f.member))
			}
		})
	}
}

// The totals count people: a deleted account is not one any more.
func TestIntegrationAdminDeleteUser_LeavesTheTotals(t *testing.T) {
	f := newRemovalFixture(t)
	repo := NewAdminRepository(integrationDB)
	totals := func() [2]int64 {
		counts, err := repo.GetInstanceCounts(context.Background())
		require.NoError(t, err)
		extended, err := repo.GetExtendedCounts(context.Background())
		require.NoError(t, err)
		return [2]int64{int64(counts.Users), int64(extended.Users)}
	}
	before := totals()

	f.requireDeleted(t)

	assert.Equal(t, [2]int64{before[0] - 1, before[1] - 1}, totals())
}

// waitForALockWait waits until some session of the test database waits for a
// lock.
func (f *removalFixture) waitForALockWait(t *testing.T, msg string) {
	t.Helper()
	require.Eventually(t, func() bool {
		return f.count(t, `SELECT count(*) FROM pg_stat_activity
			WHERE datname = current_database() AND wait_event_type = 'Lock'`) > 0
	}, 10*time.Second, 5*time.Millisecond, msg)
}

// A write in the private workspace checks its user before its team, the delete
// locks the workspace before the user. The write must not wait for the delete,
// let alone deadlock with it (#1989). The writer's lock_timeout is shorter than
// deadlock_timeout, so a write that waited for the workspace fails here instead
// of being rescued by the delete's deadlock retry.
func TestIntegrationAdminDeleteUser_WriteInTheWorkspaceDoesNotDeadlock(t *testing.T) {
	f := newRemovalFixture(t)
	writer, err := integrationDB.Begin()
	require.NoError(t, err)
	defer writer.Rollback() //nolint:errcheck
	_, err = writer.Exec(`SET LOCAL lock_timeout = '500ms'`)
	require.NoError(t, err)
	// What the foreign key fk_feeds_user takes when Postgres checks it first.
	_, err = writer.Exec(`SELECT 1 FROM users WHERE id = $1 FOR KEY SHARE`, f.member)
	require.NoError(t, err)
	deleted := make(chan error, 1)
	go func() {
		_, _, err := NewAdminRepository(integrationDB).DeleteUserIfUnblocked(context.Background(), f.member)
		deleted <- err
	}()
	f.waitForALockWait(t, "the delete waits for the writer")

	_, err = writer.Exec(`INSERT INTO feeds (team_id, name, created_by_user_id) VALUES ($1, 'late', $2)`,
		f.workspace, f.member)
	require.NoError(t, err)
	require.NoError(t, writer.Commit())

	require.NoError(t, <-deleted)
	assert.Equal(t, 1, f.count(t, `SELECT count(*) FROM users WHERE id = $1 AND status = 'deleted'`, f.member))
	assert.Equal(t, 1, f.count(t, `SELECT count(*) FROM feeds WHERE team_id = $1 AND name = 'late'`, f.workspace))
}

// A writer that holds the user and then wants a lock on the workspace the delete
// already holds deadlocks with it. Postgres then ends the delete, which has to
// try again. FOR SHARE stands for any such lock: unlike a foreign-key check, it
// conflicts with the delete's FOR NO KEY UPDATE.
func TestIntegrationAdminDeleteUser_RetriesAfterADeadlock(t *testing.T) {
	f := newRemovalFixture(t)
	deadlocks := func() int {
		return f.count(t, `SELECT deadlocks FROM pg_stat_database WHERE datname = current_database()`)
	}
	before := deadlocks()
	writer, err := integrationDB.Begin()
	require.NoError(t, err)
	defer writer.Rollback() //nolint:errcheck
	_, err = writer.Exec(`SELECT 1 FROM users WHERE id = $1 FOR KEY SHARE`, f.member)
	require.NoError(t, err)
	deleted := make(chan error, 1)
	go func() {
		_, _, err := NewAdminRepository(integrationDB).DeleteUserIfUnblocked(context.Background(), f.member)
		deleted <- err
	}()
	f.waitForALockWait(t, "the delete waits for the writer")

	_, err = writer.Exec(`SELECT 1 FROM teams WHERE id = $1 FOR SHARE`, f.workspace)
	require.NoError(t, err)
	require.NoError(t, writer.Commit())

	require.NoError(t, <-deleted)
	assert.Equal(t, 1, f.count(t, `SELECT count(*) FROM users WHERE id = $1 AND status = 'deleted'`, f.member))
	require.Eventually(t, func() bool { return deadlocks() > before }, 10*time.Second, 50*time.Millisecond,
		"Postgres reported the deadlock the delete retried after")
}

// Recording a sign-in must not wait for a request of the same user that is
// still writing. A row trigger for updates of users would make it wait: Postgres
// then takes a stronger lock whenever a statement names the unique email.
func TestIntegrationUserUpdate_DoesNotWaitForTheUsersOwnWrites(t *testing.T) {
	f := newRemovalFixture(t)
	users := NewUserRepository(integrationDB)
	user, err := users.GetByID(context.Background(), f.member)
	require.NoError(t, err)
	writer, err := integrationDB.Begin()
	require.NoError(t, err)
	defer writer.Rollback() //nolint:errcheck
	_, err = writer.Exec(`INSERT INTO feeds (team_id, name, created_by_user_id) VALUES ($1, 'open', $2)`, f.workspace, f.member)
	require.NoError(t, err)

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	require.NoError(t, users.Update(ctx, user))
}
