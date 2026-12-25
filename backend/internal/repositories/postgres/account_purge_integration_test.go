//go:build integration

package postgres

import (
	"context"
	"log/slog"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/vibexp/vibexp/internal/authz"
	"github.com/vibexp/vibexp/internal/models"
	"github.com/vibexp/vibexp/internal/services"
	"github.com/vibexp/vibexp/internal/services/audit"
)

// accountPurgeFixture is a member removed from their only organization, the
// default one, past the purge date unless a test moves it, with the private
// workspace already purged.
type accountPurgeFixture struct {
	*removalFixture
	accounts *AccountPurgeRepository
}

func newAccountPurgeFixture(t *testing.T) *accountPurgeFixture {
	t.Helper()
	f := &accountPurgeFixture{removalFixture: newRemovalFixture(t), accounts: NewAccountPurgeRepository(integrationDB)}
	f.remove(t)
	f.setPurgeAfter(t, "now() - interval '1 day'")
	f.exec(t, `DELETE FROM teams WHERE id = $1`, f.workspace)
	return f
}

// setPurgeAfter moves the member's purge date to the SQL expression when.
func (f *accountPurgeFixture) setPurgeAfter(t *testing.T, when string) {
	t.Helper()
	f.exec(t, `UPDATE organization_members SET purge_after = `+when+` WHERE user_id = $1`, f.member)
}

func (f *accountPurgeFixture) dueIDs(t *testing.T, except ...string) []string {
	t.Helper()
	due, err := f.accounts.ListAccountsDueForPurge(context.Background(), except, 100)
	require.NoError(t, err)
	ids := make([]string, 0, len(due))
	for _, a := range due {
		ids = append(ids, a.UserID)
	}
	return ids
}

func TestIntegrationAccountPurge_ListsOnlyAccountsDue(t *testing.T) {
	cases := map[string]struct {
		arrange func(t *testing.T, f *accountPurgeFixture)
		due     bool
	}{
		"removed 31 days ago": {arrange: func(*testing.T, *accountPurgeFixture) {}, due: true},
		"removed 29 days ago": {
			arrange: func(t *testing.T, f *accountPurgeFixture) { f.setPurgeAfter(t, "now() + interval '1 day'") },
		},
		"private workspace still there": {
			arrange: func(t *testing.T, f *accountPurgeFixture) {
				f.exec(t, `INSERT INTO teams (organization_id, owner_id, name, slug, is_personal)
					VALUES ($1, $2, 'left', 'left', true)`, f.orgID, f.member)
			},
		},
		"active in another organization": {
			arrange: func(t *testing.T, f *accountPurgeFixture) {
				var org string
				require.NoError(t, integrationDB.QueryRowContext(context.Background(),
					`INSERT INTO organizations (name, slug) VALUES ('Other', $1) RETURNING id`, uuid.NewString()).Scan(&org))
				// resetIntegrationTables keeps organizations, and other tests count them.
				t.Cleanup(func() { f.exec(t, `DELETE FROM organizations WHERE id = $1`, org) })
				f.exec(t, `INSERT INTO organization_members (organization_id, user_id, role) VALUES ($1, $2, 'member')`,
					org, f.member)
			},
		},
		"invited back": {
			arrange: func(t *testing.T, f *accountPurgeFixture) {
				_, err := f.repo.Accept(context.Background(), f.offer(t, models.OrganizationRoleMember), f.member, testWorkspace)
				require.NoError(t, err)
				f.exec(t, `DELETE FROM teams WHERE owner_id = $1 AND is_personal`, f.member)
			},
		},
		"instance admin by grant": {
			arrange: func(t *testing.T, f *accountPurgeFixture) {
				f.exec(t, `INSERT INTO instance_admins (user_id) VALUES ($1)`, f.member)
			},
		},
		"already retired": {
			arrange: func(t *testing.T, f *accountPurgeFixture) {
				f.exec(t, `UPDATE users SET status = 'deleted' WHERE id = $1`, f.member)
			},
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			f := newAccountPurgeFixture(t)
			tc.arrange(t, f)
			if tc.due {
				assert.Equal(t, []string{f.member}, f.dueIDs(t), "the active inviter is never due")
			} else {
				assert.Empty(t, f.dueIDs(t))
			}
		})
	}
}

func TestIntegrationAccountPurge_ListDetails(t *testing.T) {
	f := newAccountPurgeFixture(t)
	due, err := f.accounts.ListAccountsDueForPurge(context.Background(), nil, 100)
	require.NoError(t, err)
	require.Len(t, due, 1)
	assert.Equal(t, "leaver@example.com", due[0].Email)
	assert.Equal(t, models.UserStatusActive, due[0].Status)
	assert.WithinDuration(t, time.Now().Add(-24*time.Hour), due[0].PurgeAfter, time.Hour)

	assert.Empty(t, f.dueIDs(t, f.member), "except leaves it out")
	none, err := f.accounts.ListAccountsDueForPurge(context.Background(), nil, 0)
	require.NoError(t, err)
	assert.Empty(t, none, "the limit applies")
}

func TestIntegrationAccountPurge_RetireAnonymisesAndKeepsContent(t *testing.T) {
	f := newAccountPurgeFixture(t)
	ctx := context.Background()
	shared := f.team(t, "shared", false)
	project := insertTestProject(t, f.inviter, shared)
	prompt := insertTestPrompt(t, f.member, shared, project, "kept", "body", "published")
	f.exec(t, `UPDATE prompts SET locked_by = $1, locked_at = now(), lock_comment = 'mine' WHERE id = $2`, f.member, prompt)
	f.exec(t, `INSERT INTO prompt_shares (prompt_id, share_token, share_type, created_by) VALUES ($1, 'link', 'public', $2)`,
		prompt, f.member)
	f.exec(t, `INSERT INTO agents (user_id, team_id, name, description, credentials)
		VALUES ($1, $2, 'agent', 'd', '{"token": "secret"}')`, f.member, shared)
	f.exec(t, `INSERT INTO activities (user_id, activity_type, entity_type, description) VALUES ($1, 'a', 'e', 'd')`, f.member)
	for _, q := range []string{
		`INSERT INTO user_identities (user_id, provider, subject) VALUES ($1, 'oidc', 'sub-1')`,
		`INSERT INTO user_disconnected_identities (user_id, provider, subject) VALUES ($1, 'oidc', 'sub-0')`,
		`INSERT INTO user_credentials (user_id, password_hash) VALUES ($1, 'hash')`,
		`INSERT INTO user_preferences (user_id) VALUES ($1)`,
		`INSERT INTO notifications (recipient_user_id, type, category, title) VALUES ($1, 't', 'c', 'hi')`,
		`INSERT INTO api_keys (user_id, name, key_hash, key_prefix, organization_id)
			VALUES ($1, 'k', 'h2', 'p2', (SELECT id FROM organizations WHERE is_default))`,
		`INSERT INTO sessions (id_hash, user_id, auth_method, access_expires_at, expires_at)
			VALUES (sha256(gen_random_uuid()::text::bytea), $1, 'oidc', now() + interval '1 hour', now() + interval '1 day')`,
		`INSERT INTO oauth_access_tokens (signature, request_id, client_id, subject, organization_id)
		 VALUES ('sig', 'req', 'cli', $1::text, (SELECT id FROM organizations WHERE is_default))`,
	} {
		f.exec(t, q, f.member)
	}
	f.exec(t, `UPDATE users SET idp_provider = 'oidc', idp_subject = 'sub-1', avatar_url = 'https://a/b.png',
		email_verified_at = now() WHERE id = $1`, f.member)
	before := f.count(t, `SELECT session_epoch FROM users WHERE id = $1`, f.member)

	retired, err := f.accounts.RetireAccount(ctx, f.member)
	require.NoError(t, err)
	require.True(t, retired)

	user, err := NewUserRepository(integrationDB).GetByID(ctx, f.member)
	require.NoError(t, err)
	assert.Equal(t, "deleted-"+f.member+"@deleted.invalid", user.Email)
	assert.Equal(t, RetiredUserName, user.Name)
	assert.Equal(t, models.UserStatusDeleted, user.Status)
	assert.True(t, user.IsSuspended(), "a retired account cannot authenticate")
	assert.Nil(t, user.AvatarURL)
	assert.Nil(t, user.EmailVerifiedAt)
	assert.Equal(t, before+1, f.count(t, `SELECT session_epoch FROM users WHERE id = $1`, f.member))
	assert.Equal(t, 1, f.count(t, `SELECT count(*) FROM users
		WHERE id = $1 AND idp_provider IS NULL AND idp_subject IS NULL AND google_id IS NULL
		  AND api_tokens_valid_after IS NOT NULL`, f.member))

	for _, table := range []string{
		"user_identities", "user_disconnected_identities", "user_credentials", "user_preferences", "api_keys", "sessions",
	} {
		assert.Zero(t, f.count(t, `SELECT count(*) FROM `+table+` WHERE user_id = $1`, f.member), table)
	}
	assert.Zero(t, f.count(t, `SELECT count(*) FROM notifications WHERE recipient_user_id = $1`, f.member))
	assert.Zero(t, f.count(t, `SELECT count(*) FROM oauth_access_tokens WHERE subject = $1::text`, f.member))

	assert.Equal(t, 1, f.count(t, `SELECT count(*) FROM prompts WHERE id = $1 AND user_id = $2 AND locked_by IS NULL`,
		prompt, f.member), "the content keeps its author and loses the lock")
	assert.Equal(t, 1, f.count(t,
		`SELECT count(*) FROM resource_lock_events WHERE resource_id = $1 AND action = 'unlock'`, prompt))
	assert.Equal(t, 1, f.count(t, `SELECT count(*) FROM organization_members WHERE user_id = $1`, f.member),
		"the removed membership stays")
	assert.Zero(t, f.count(t, `SELECT count(*) FROM prompt_shares WHERE created_by = $1`, f.member),
		"nobody could end the link any more")
	assert.Equal(t, 1, f.count(t, `SELECT count(*) FROM agents WHERE user_id = $1 AND credentials IS NULL`, f.member))
	assert.Equal(t, 1, f.count(t, `SELECT count(*) FROM activities WHERE user_id = $1`, f.member), "the history stays")

	assert.Empty(t, f.dueIDs(t), "a retired account is never due again")
	again, err := f.accounts.RetireAccount(ctx, f.member)
	require.NoError(t, err)
	assert.False(t, again)
}

func TestIntegrationAccountPurge_RetireChecksAgain(t *testing.T) {
	f := newAccountPurgeFixture(t)
	_, err := f.repo.Accept(context.Background(), f.offer(t, models.OrganizationRoleMember), f.member, testWorkspace)
	require.NoError(t, err)

	retired, err := f.accounts.RetireAccount(context.Background(), f.member)
	require.NoError(t, err)
	assert.False(t, retired)
	assert.Equal(t, 1, f.count(t, `SELECT count(*) FROM users WHERE id = $1 AND status = 'active'
		AND email = 'leaver@example.com'`, f.member))

	retired, err = f.accounts.RetireAccount(context.Background(), uuid.NewString())
	require.NoError(t, err)
	assert.False(t, retired, "an unknown account")
}

// An invitation accepted while the purge waits for the membership lock wins:
// the purge sees the active membership and retires nothing.
func TestIntegrationAccountPurge_ConcurrentAcceptanceWins(t *testing.T) {
	f := newAccountPurgeFixture(t)
	ctx := context.Background()
	tx, err := integrationDB.BeginTx(ctx, nil)
	require.NoError(t, err)
	defer tx.Rollback() //nolint:errcheck
	_, err = tx.ExecContext(ctx,
		`UPDATE organization_members SET removed_at = NULL, purge_after = NULL WHERE user_id = $1`, f.member)
	require.NoError(t, err)

	var (
		wg      sync.WaitGroup
		retired bool
		retErr  error
	)
	wg.Go(func() { retired, retErr = f.accounts.RetireAccount(ctx, f.member) })
	time.Sleep(150 * time.Millisecond)
	require.NoError(t, tx.Commit())
	wg.Wait()

	require.NoError(t, retErr)
	assert.False(t, retired)
	assert.Equal(t, 1, f.count(t, `SELECT count(*) FROM users WHERE id = $1 AND status = 'active'`, f.member))
}

func TestIntegrationAccountPurge_LockAndCount(t *testing.T) {
	f := newAccountPurgeFixture(t)
	ctx := context.Background()

	acquired, release, err := f.accounts.TryAccountPurgeLock(ctx)
	require.NoError(t, err)
	require.True(t, acquired)
	again, releaseAgain, err := f.accounts.TryAccountPurgeLock(ctx)
	require.NoError(t, err)
	assert.False(t, again, "a second replica skips")
	require.NoError(t, releaseAgain())
	require.NoError(t, release())

	n, err := f.accounts.CountAccountsWithoutMembership(ctx)
	require.NoError(t, err)
	assert.Zero(t, n)
	orphan := createOrgTestUser(t, "orphan").ID
	f.exec(t, `DELETE FROM organization_members WHERE user_id = $1`, orphan)
	n, err = f.accounts.CountAccountsWithoutMembership(ctx)
	require.NoError(t, err)
	assert.Equal(t, 1, n)
	assert.Empty(t, f.dueIDs(t, f.member), "an account with no membership at all is not due")
}

const (
	migrationUserStatusDeletedBefore = 28
	migrationUserStatusDeletedAfter  = 29
)

// Migration 029_consolidated allows the 'deleted' status; going down turns it into
// 'suspended', which the old check allows.
func TestMigration029_UserStatusDeleted(t *testing.T) {
	db, cleanup := newScratchMigrationDB(t)
	defer cleanup()
	m := newMigrator(t, db)
	require.NoError(t, m.Migrate(migrationUserStatusDeletedAfter))

	user := uuid.NewString()
	seedSchemaUser(t, db, user, "gone@example.com", "Gone")
	_, err := db.Exec(`UPDATE users SET status = 'deleted' WHERE id = $1`, user)
	require.NoError(t, err)
	_, err = db.Exec(`UPDATE users SET status = 'bogus' WHERE id = $1`, user)
	require.Error(t, err, "the check still refuses an unknown status")

	require.NoError(t, m.Migrate(migrationUserStatusDeletedBefore), "migrate down")
	assert.Equal(t, 1, countRows(t, db, `SELECT count(*) FROM users WHERE id = '`+user+`' AND status = 'suspended'`))
	_, err = db.Exec(`UPDATE users SET status = 'deleted' WHERE id = $1`, user)
	require.Error(t, err, "the old check refuses 'deleted'")

	require.NoError(t, m.Migrate(migrationUserStatusDeletedAfter), "and up again")
	_, err = db.Exec(`UPDATE users SET status = 'deleted' WHERE id = $1`, user)
	require.NoError(t, err)
}

// A person removed from their only organization (#1748) keeps a working
// account with no organization: /auth/me lists none, and the real authorization
// services answer a team-scoped and an organization-scoped request with the
// ordinary non-member refusal (404 for both, as for any outsider).
func TestIntegrationNoOrganization_NonMemberEverywhere(t *testing.T) {
	f := newRemovalFixture(t)
	ctx := context.Background()
	shared := f.team(t, "shared", false)
	now := time.Now()
	require.NoError(t, NewTeamMemberRepository(integrationDB).Create(ctx, &models.TeamMember{
		TeamID: shared, UserID: f.member, Role: models.TeamMemberRoleMember, CreatedAt: now, UpdatedAt: now,
	}))
	f.remove(t)

	orgs, err := f.orgs.ListForUser(ctx, f.member)
	require.NoError(t, err)
	assert.Empty(t, orgs, "/auth/me reports no organization")

	err = services.NewOrganizationAuthorizationService(f.orgs, nil).
		Can(ctx, f.member, f.orgID, authz.OrganizationUpdate)
	require.ErrorIs(t, err, services.ErrOrganizationNotFound, "an organization endpoint answers 404")

	teamAccess := services.NewTeamAccessResolver(NewTeamMemberRepository(integrationDB),
		services.WithTeamManagers(NewTeamRepository(integrationDB), f.orgs))
	authzSvc := services.NewAuthorizationService(teamAccess, slog.New(slog.DiscardHandler))
	require.Error(t, authzSvc.IsMember(ctx, f.member, shared), "a team endpoint refuses a non-member")
	_, err = NewTeamRepository(integrationDB).ResolveByIdentifier(ctx, f.member, "", shared)
	require.Error(t, err, "the team is not found for them")
}

// noInstanceAdmins is an InstanceAdminResolver for which nobody is an admin.
type noInstanceAdmins struct{ services.InstanceAdminResolver }

func (noInstanceAdmins) IsRootAdmin(string) bool { return false }
func (noInstanceAdmins) IsInstanceAdmin(context.Context, *models.User) (bool, error) {
	return false, nil
}

// countingRecorder counts the audit events of one operation.
type countingRecorder struct {
	mu sync.Mutex
	n  map[models.AuditOperation]int
}

func (r *countingRecorder) Record(_ context.Context, e audit.Event) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.n[e.Operation]++
}

// Two replicas purging at once retire the account once and record it once.
func TestIntegrationAccountPurge_TwoReplicasRetireOnce(t *testing.T) {
	f := newAccountPurgeFixture(t)
	rec := &countingRecorder{n: map[models.AuditOperation]int{}}
	logger := slog.New(slog.DiscardHandler)
	replica := func() *services.AccountPurgeService {
		return services.NewAccountPurgeService(NewAccountPurgeRepository(integrationDB), noInstanceAdmins{}, rec, logger)
	}

	var (
		wg    sync.WaitGroup
		mu    sync.Mutex
		total int
	)
	for _, svc := range []*services.AccountPurgeService{replica(), replica()} {
		wg.Go(func() {
			retired, _, _, err := svc.Purge(context.Background())
			assert.NoError(t, err)
			mu.Lock()
			total += retired
			mu.Unlock()
		})
	}
	wg.Wait()

	assert.Equal(t, 1, total)
	assert.Equal(t, 1, rec.n[models.AuditOpInstanceUserPurged])
	assert.Equal(t, 1, f.count(t, `SELECT count(*) FROM users WHERE id = $1 AND status = 'deleted'`, f.member))
}
