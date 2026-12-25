//go:build integration

package postgres

import (
	"context"
	"errors"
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

// requireDeleted deletes the member's account and returns the object keys that
// were deleted with it.
func (f *removalFixture) requireDeleted(t *testing.T) []string {
	t.Helper()
	var keys []string
	blockers, found, err := NewAdminRepository(integrationDB).DeleteUserIfUnblocked(context.Background(), f.member,
		func(k []string) error { keys = k; return nil })
	require.NoError(t, err)
	require.Empty(t, blockers)
	require.True(t, found)
	return keys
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

// What a deleted user made in a shared team stays, their private workspace goes
// with everything in it, and nobody else loses anything outside of it (#1912).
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

	keys := f.requireDeleted(t)

	assert.Equal(t, []string{"workspace-object"}, keys)
	for table, author := range sharedContentTables {
		for _, user := range []string{f.member, f.inviter} {
			assert.Equal(t, 1, f.count(t, `SELECT count(*) FROM `+table+` WHERE team_id = $1 AND `+author+` = $2`,
				shared, user), table)
		}
		assert.Zero(t, f.count(t, `SELECT count(*) FROM `+table+` WHERE team_id = $1`, f.workspace), table)
	}
	assert.Zero(t, f.count(t, `SELECT count(*) FROM teams WHERE id = $1`, f.workspace))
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
		avatar_url = 'https://a/b.png', email_verified_at = now(), default_team_id = $2 WHERE id = $1`, f.member, shared)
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
		AND email_verified_at IS NULL AND default_team_id IS NULL AND api_tokens_valid_after IS NOT NULL`, f.member))
	for table, column := range map[string]string{
		"user_identities": "user_id", "user_credentials": "user_id", "user_preferences": "user_id",
		"notifications": "recipient_user_id", "instance_admins": "user_id", "activities": "user_id",
		"agent_executions": "user_id", "api_keys": "user_id", "sessions": "user_id", "team_members": "user_id",
		"organization_members": "user_id", "prompt_shares": "created_by", "team_invitations": "inviter_id",
	} {
		assert.Zero(t, f.count(t, `SELECT count(*) FROM `+table+` WHERE `+column+` = $1`, f.member), table)
	}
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

// A shared team the user owns stops the delete, also when nobody else is in it,
// and nothing has changed then.
func TestIntegrationAdminDeleteUser_RefusedForAnOwnedTeam(t *testing.T) {
	f := newRemovalFixture(t)
	alone := f.teamOf(t, f.member, "alone", false)
	setOrgRole(t, f.inviter, models.OrganizationRoleMember)
	setOrgRole(t, f.member, models.OrganizationRoleOwner)
	fail := func([]string) error { return errors.New("must not be called") }

	blockers, found, err := NewAdminRepository(integrationDB).DeleteUserIfUnblocked(context.Background(), f.member, fail)

	require.NoError(t, err, "the teams are reported before the organization")
	assert.True(t, found)
	assert.Equal(t, []models.AdminDeleteBlocker{{TeamID: alone, TeamName: "alone", MemberCount: 1}}, blockers)
	assert.Equal(t, 1, f.count(t, `SELECT count(*) FROM users WHERE id = $1 AND status = 'active' AND email = $2`,
		f.member, leaverEmail))
	assert.Equal(t, 1, f.count(t, `SELECT count(*) FROM teams WHERE id = $1`, f.workspace))
}

// Deleting an account again changes nothing, and an unknown id is not found.
func TestIntegrationAdminDeleteUser_AlreadyDeletedOrUnknown(t *testing.T) {
	f := newRemovalFixture(t)
	ctx := context.Background()
	repo := NewAdminRepository(integrationDB)
	f.requireDeleted(t)
	before := f.count(t, `SELECT version FROM users WHERE id = $1`, f.member)

	_, _, err := repo.DeleteUserIfUnblocked(ctx, f.member, nil)
	require.ErrorIs(t, err, repositories.ErrUserAlreadyDeleted)
	renamed, err := repo.UpdateUserName(ctx, f.member, "Leaver")
	require.NoError(t, err)
	assert.False(t, renamed, "a name must not come back on a deleted account")
	assert.Equal(t, before, f.count(t, `SELECT version FROM users WHERE id = $1`, f.member))

	_, found, err := repo.DeleteUserIfUnblocked(ctx, "00000000-0000-0000-0000-000000000001", nil)
	require.NoError(t, err)
	assert.False(t, found)
}

// Stored objects that cannot be deleted keep the account and its workspace.
func TestIntegrationAdminDeleteUser_ObjectStoreFails(t *testing.T) {
	f := newRemovalFixture(t)
	f.exec(t, `INSERT INTO attachments (owner_type, owner_id, team_id, user_id, file_name, content_type, size_bytes, gcs_object_key)
		VALUES ('prompt', $1, $2, $3, 'f', 'text/plain', 1, 'key')`, f.workspacePromptID, f.workspace, f.member)
	down := errors.New("store down")

	_, _, err := NewAdminRepository(integrationDB).DeleteUserIfUnblocked(context.Background(), f.member,
		func([]string) error { return down })

	require.ErrorIs(t, err, down)
	assert.Equal(t, 1, f.count(t, `SELECT count(*) FROM users WHERE id = $1 AND email = $2`, f.member, leaverEmail))
	f.requireWorkspaceOpen(t, true)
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
			_, _, err := NewAdminRepository(integrationDB).DeleteUserIfUnblocked(ctx, f.member, nil)
			deleted <- err
		}()
		_ = NewTeamRepository(integrationDB).TransferOwnership(ctx, team, f.inviter, f.member)
		_ = <-deleted
		require.Zero(t, f.count(t, `SELECT count(*) FROM teams t JOIN users u ON u.id = t.owner_id WHERE u.status = 'deleted'`))
	}
}

// The transfer has the team but has not committed when the delete starts: the
// delete waits for it and then refuses.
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
		blockers []models.AdminDeleteBlocker
		err      error
	}
	done := make(chan result, 1)
	go func() {
		blockers, _, err := NewAdminRepository(integrationDB).DeleteUserIfUnblocked(ctx, f.member, nil)
		done <- result{blockers, err}
	}()
	require.Eventually(t, func() bool {
		return f.count(t, `SELECT count(*) FROM pg_stat_activity
			WHERE datname = current_database() AND wait_event_type = 'Lock'`) > 0
	}, 5*time.Second, 5*time.Millisecond)
	require.NoError(t, tx.Commit())

	got := <-done
	require.NoError(t, got.err)
	require.Len(t, got.blockers, 1)
	assert.Equal(t, team, got.blockers[0].TeamID)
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
