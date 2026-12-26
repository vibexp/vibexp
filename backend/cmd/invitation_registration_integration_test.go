//go:build integration

package cmd

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/vibexp/vibexp/internal/config"
	"github.com/vibexp/vibexp/internal/server"
)

// newInvitationServer is the server `vibexp` runs, over the test database, with
// password login on.
func newInvitationServer(t *testing.T) *server.Server {
	t.Helper()
	resetCLIAuditTables(t)
	t.Setenv("ENCRYPTION_KEY", "0123456789abcdef0123456789abcdef")
	t.Setenv("SESSION_ENCRYPTION_KEY", strings.Repeat("0123456789abcdef", 4))
	t.Setenv("DB_PASSWORD", "unused")
	t.Setenv("FRONTEND_BASE_URL", "http://localhost:5173")
	cfg, err := config.Load("../config.docker.yaml")
	require.NoError(t, err)
	_, err = integrationDB.Exec(`INSERT INTO instance_auth_policy (password_login_enabled, registration_mode)
		VALUES (true, 'invite_only')`)
	require.NoError(t, err)
	logger := slog.New(slog.DiscardHandler)
	srv := server.New("0", integrationDB, "", cfg, logger)
	t.Cleanup(func() { closeContainer(srv.Container(), logger) })
	return srv
}

func queryString(t *testing.T, query string, args ...any) string {
	t.Helper()
	var got string
	require.NoError(t, integrationDB.QueryRow(query, args...).Scan(&got))
	return got
}

// seedMemberWithoutWorkspace is an account the worker has not reached yet.
func seedMemberWithoutWorkspace(t *testing.T) string {
	t.Helper()
	user := seedRootAdmin(t)
	_, err := integrationDB.Exec(`INSERT INTO organization_members (organization_id, user_id, role)
		SELECT id, $1, 'member' FROM organizations WHERE is_default`, user)
	require.NoError(t, err)
	return user
}

// A person registers through an invitation that assigns no team. The answer
// must not depend on the worker behind user.created (#1925).
func TestIntegrationRegisterWithInvitation_WithoutATeam(t *testing.T) {
	srv := newInvitationServer(t)
	inviter := seedRootAdmin(t)

	for _, email := range []string{"one@example.com", "two@example.com", "three@example.com"} {
		token := uuid.NewString()
		_, err := integrationDB.Exec(`
			INSERT INTO organization_invitations (organization_id, inviter_id, invitee_email, role, token, status, expires_at)
			SELECT id, $1, $2, 'member', $3, 'pending', now() + interval '1 day' FROM organizations WHERE is_default`,
			inviter, email, token)
		require.NoError(t, err)

		req := httptest.NewRequest(http.MethodPost, "/api/v1/invitations/"+token+"/register",
			strings.NewReader(`{"password": "`+itPassphrase+`"}`))
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, req)

		require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
		var got struct {
			TeamID             string `json:"team_id"`
			InvitationAccepted bool   `json:"invitation_accepted"`
			User               struct {
				ID            string `json:"id"`
				DefaultTeamID string `json:"default_team_id"`
			} `json:"user"`
		}
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &got))
		assert.True(t, got.InvitationAccepted)
		assert.Equal(t, got.TeamID, got.User.DefaultTeamID)
		assert.Equal(t, got.TeamID,
			queryString(t, `SELECT id FROM teams WHERE owner_id = $1 AND is_personal`, got.User.ID))

		me := httptest.NewRequest(http.MethodGet, "/api/v1/auth/me", nil)
		for _, cookie := range rec.Result().Cookies() {
			me.AddCookie(cookie)
		}
		meRec := httptest.NewRecorder()
		srv.ServeHTTP(meRec, me)
		assert.Equal(t, http.StatusOK, meRec.Code, "the answer signs the person in")

		// The worker runs afterwards, finds the workspace and adds the project.
		require.Eventually(t, func() bool {
			return queryString(t, `SELECT count(*) FROM projects WHERE team_id = $1`, got.TeamID) == "1"
		}, 10*time.Second, 20*time.Millisecond, "the default project")
		assert.Equal(t, "1", queryString(t, `SELECT count(*) FROM teams WHERE owner_id = $1`, got.User.ID))
	}
}

// Accepting while signed in needs the workspace too, and may come before the
// worker behind user.created.
func TestIntegrationAcceptInvitation_BeforeTheWorkspaceExists(t *testing.T) {
	c := newInvitationServer(t).Container()
	invitee := seedMemberWithoutWorkspace(t)
	_, err := integrationDB.Exec(`
		INSERT INTO organization_invitations (organization_id, inviter_id, invitee_email, role, token, status, expires_at)
		SELECT id, $1, $2, 'member', 'tok', 'pending', now() + interval '1 day' FROM organizations WHERE is_default`,
		invitee, itRootEmail)
	require.NoError(t, err)

	joined, err := c.OrganizationInvitationService().Accept(context.Background(), invitee, "tok")

	require.NoError(t, err)
	assert.Equal(t, queryString(t, `SELECT id FROM teams WHERE owner_id = $1 AND is_personal`, invitee),
		joined.LandingTeam.ID)
}

// The request and the worker may create the workspace at the same moment.
func TestIntegrationCreateDefaultTeam_AtTheSameTimeGivesOneWorkspace(t *testing.T) {
	teams := newInvitationServer(t).Container().TeamService()
	user := seedMemberWithoutWorkspace(t)

	const callers = 8
	ids, errs := make([]string, callers), make([]error, callers)
	var wg sync.WaitGroup
	for i := range callers {
		wg.Go(func() {
			team, err := teams.CreateDefaultTeam(context.Background(), user)
			if errs[i] = err; err == nil {
				ids[i] = team.ID
			}
		})
	}
	wg.Wait()

	want := queryString(t, `SELECT id FROM teams WHERE owner_id = $1`, user)
	for i := range callers {
		require.NoError(t, errs[i])
		assert.Equal(t, want, ids[i])
	}
	assert.Equal(t, want, queryString(t, `SELECT default_team_id FROM organization_members WHERE user_id = $1`, user))
}
