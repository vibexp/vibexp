//go:build integration

package postgres

import (
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	migrationConvertTeamInvitationsBefore = 29
	migrationConvertTeamInvitationsAfter  = 30
)

// teamInvitationRow is the part of a team invitation migration 030 carries over.
type teamInvitationRow struct {
	ID, Token, Status, Role string
	ExpiresAt               time.Time
}

// TestMigration030_ConvertsPendingTeamInvitations covers #1742: each pending
// invitation to a shared team becomes an organization invitation with the same
// id, token, inviter, expiry and team role, and its team row is revoked;
// accepted, rejected and revoked rows and invitations to a private workspace
// are left alone; down and up again give the same state.
func TestMigration030_ConvertsPendingTeamInvitations(t *testing.T) {
	db, cleanup := newScratchMigrationDB(t)
	defer cleanup()
	m := newMigrator(t, db)
	require.NoError(t, m.Migrate(migrationConvertTeamInvitationsBefore))

	inviter := uuid.New().String()
	seedSchemaUser(t, db, inviter, "inviter@example.com", "Inviter")
	shared, personal := uuid.New().String(), uuid.New().String()
	seedSchemaTeam(t, db, shared, inviter, "Shared", "shared")
	seedSchemaTeam(t, db, personal, inviter, "Personal", "personal")
	_, err := db.Exec("UPDATE teams SET is_personal = true WHERE id = $1", personal)
	require.NoError(t, err)

	expires := time.Now().Add(72 * time.Hour).UTC().Truncate(time.Microsecond)
	created := time.Now().Add(-time.Hour).UTC().Truncate(time.Microsecond)
	seed := func(teamID, email, role, status string) string {
		id := uuid.New().String()
		_, err := db.Exec(`INSERT INTO team_invitations
			(id, team_id, inviter_id, invitee_email, role, token, status, expires_at, created_at, updated_at)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $9)`,
			id, teamID, inviter, email, role, "tok-"+id[:8], status, expires, created)
		require.NoError(t, err)
		return id
	}
	pendingAdmin := seed(shared, "ada@example.com", "admin", "pending")
	pendingMember := seed(shared, "bob@example.com", "member", "pending")
	accepted := seed(shared, "cy@example.com", "member", "accepted")
	rejected := seed(shared, "di@example.com", "member", "rejected")
	revoked := seed(shared, "ed@example.com", "member", "revoked")
	toPersonal := seed(personal, "fay@example.com", "member", "pending")

	teamStatuses := func() map[string]string {
		rows, err := db.Query("SELECT id, status FROM team_invitations")
		require.NoError(t, err)
		defer rows.Close() //nolint:errcheck
		got := map[string]string{}
		for rows.Next() {
			var id, status string
			require.NoError(t, rows.Scan(&id, &status))
			got[id] = status
		}
		require.NoError(t, rows.Err())
		return got
	}
	before := teamStatuses()

	require.NoError(t, m.Migrate(migrationConvertTeamInvitationsAfter))

	assertConverted := func(t *testing.T) {
		t.Helper()
		assert.Equal(t, 2, countRows(t, db, "SELECT count(*) FROM organization_invitations"))
		for id, role := range map[string]string{pendingAdmin: "admin", pendingMember: "member"} {
			var got teamInvitationRow
			var orgID, inviterID, orgRole, teamID, createdAt string
			require.NoError(t, db.QueryRow(`
				SELECT oi.id, oi.token, oi.status, oi.team_assignments->0->>'role', oi.expires_at,
					oi.organization_id, oi.inviter_id, oi.role, oi.team_assignments->0->>'team_id', oi.created_at::text
				FROM organization_invitations oi WHERE oi.id = $1 AND jsonb_array_length(oi.team_assignments) = 1`, id).
				Scan(&got.ID, &got.Token, &got.Status, &got.Role, &got.ExpiresAt,
					&orgID, &inviterID, &orgRole, &teamID, &createdAt))
			assert.Equal(t, teamInvitationRow{ID: id, Token: "tok-" + id[:8], Status: "pending", Role: role,
				ExpiresAt: expires}, teamInvitationRow{ID: got.ID, Token: got.Token, Status: got.Status,
				Role: got.Role, ExpiresAt: got.ExpiresAt.UTC()})
			assert.Equal(t, inviter, inviterID)
			assert.Equal(t, "member", orgRole, "the organization role of a converted invitation")
			assert.Equal(t, shared, teamID)
			assert.Equal(t, 1, countRows(t, db,
				"SELECT count(*) FROM teams WHERE id = $1 AND organization_id = $2", shared, orgID))
		}
		after := teamStatuses()
		assert.Equal(t, "revoked", after[pendingAdmin])
		assert.Equal(t, "revoked", after[pendingMember])
		for _, id := range []string{accepted, rejected, revoked, toPersonal} {
			assert.Equal(t, before[id], after[id], "left alone")
		}
	}
	assertConverted(t)

	require.NoError(t, m.Migrate(migrationConvertTeamInvitationsBefore), "migrate down")
	assert.Equal(t, before, teamStatuses(), "the team rows are pending again")
	assert.Zero(t, countRows(t, db, "SELECT count(*) FROM organization_invitations"))

	require.NoError(t, m.Migrate(migrationConvertTeamInvitationsAfter), "and up again")
	assertConverted(t)
}

// An invitation used as an organization invitation after the upgrade stays
// one when migrating down: only the still pending ones go back.
func TestMigration030_DownKeepsUsedInvitations(t *testing.T) {
	db, cleanup := newScratchMigrationDB(t)
	defer cleanup()
	m := newMigrator(t, db)
	require.NoError(t, m.Migrate(migrationConvertTeamInvitationsBefore))

	inviter, team, id := uuid.New().String(), uuid.New().String(), uuid.New().String()
	seedSchemaUser(t, db, inviter, "inviter@example.com", "Inviter")
	seedSchemaTeam(t, db, team, inviter, "Shared", "shared")
	_, err := db.Exec(`INSERT INTO team_invitations (id, team_id, inviter_id, invitee_email, role, token, status, expires_at)
		VALUES ($1, $2, $3, 'ada@example.com', 'member', 'tok-used', 'pending', now() + interval '1 day')`, id, team, inviter)
	require.NoError(t, err)

	require.NoError(t, m.Migrate(migrationConvertTeamInvitationsAfter))
	_, err = db.Exec("UPDATE organization_invitations SET status = 'accepted' WHERE id = $1", id)
	require.NoError(t, err)
	require.NoError(t, m.Migrate(migrationConvertTeamInvitationsBefore))

	assert.Equal(t, 1, countRows(t, db, "SELECT count(*) FROM organization_invitations WHERE id = $1 AND status = 'accepted'", id))
	assert.Equal(t, 1, countRows(t, db, "SELECT count(*) FROM team_invitations WHERE id = $1 AND status = 'revoked'", id))
}
