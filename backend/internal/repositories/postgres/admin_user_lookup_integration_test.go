//go:build integration

package postgres

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/vibexp/vibexp/internal/models"
)

// An account as an instance admin reads it (#1783): found by its whole email
// address only, with the organizations of its active memberships by name, and
// nothing of what those organizations hold.
func TestIntegrationAdminUser_LookupByExactEmail(t *testing.T) {
	ctx := context.Background()
	repo := NewAdminRepository(integrationDB)
	token := "lk" + uuid.NewString()[:8]
	userID := insertAdminListUser(t, token, "member")
	email := token + "-member@admin-list.test"

	// Besides the default organization: one the account is in, and one it was
	// removed from.
	var second, left string
	require.NoError(t, integrationDB.QueryRowContext(ctx,
		`INSERT INTO organizations (name, slug) VALUES ($1, $2) RETURNING id`,
		"Aardvark "+token, "aardvark-"+token).Scan(&second))
	require.NoError(t, integrationDB.QueryRowContext(ctx,
		`INSERT INTO organizations (name, slug) VALUES ($1, $2) RETURNING id`,
		"Left "+token, "left-"+token).Scan(&left))
	mustExec(t, `INSERT INTO organization_members (organization_id, user_id, role) VALUES ($1, $2, 'admin')`,
		second, userID)
	mustExec(t, `INSERT INTO organization_members (organization_id, user_id, removed_at, purge_after)
		VALUES ($1, $2, now(), now() + interval '30 days')`, left, userID)
	// A team of the organization, which must not show anywhere in the answer.
	teamName := "Secret team " + token
	mustExec(t, `WITH team AS (
			INSERT INTO teams (id, owner_id, name, slug, organization_id) VALUES ($1, $2, $3, $4, $5)
			RETURNING id, organization_id, owner_id)
		INSERT INTO team_members (team_id, organization_id, user_id, role)
		SELECT id, organization_id, owner_id, 'owner' FROM team`,
		uuid.NewString(), userID, teamName, "secret-"+token, second)
	t.Cleanup(func() {
		mustExec(t, `DELETE FROM teams WHERE organization_id = $1`, second)
		mustExec(t, `DELETE FROM organization_members WHERE organization_id IN ($1, $2)`, second, left)
		mustExec(t, `DELETE FROM organizations WHERE id IN ($1, $2)`, second, left)
	})

	var defaultOrganization models.AdminUserOrganization
	require.NoError(t, integrationDB.QueryRowContext(ctx,
		`SELECT id, name FROM organizations WHERE is_default`).Scan(&defaultOrganization.ID, &defaultOrganization.Name))

	detail, err := repo.GetUserDetailByEmail(ctx, email)
	require.NoError(t, err)
	require.NotNil(t, detail)
	assert.Equal(t, userID, detail.ID)
	assert.Equal(t, email, detail.Email)
	assert.Equal(t, models.UserStatusActive, detail.Status)
	assert.ElementsMatch(t, []models.AdminUserOrganization{
		{ID: second, Name: "Aardvark " + token}, defaultOrganization,
	}, detail.Organizations, "active memberships only, whatever the role")

	raw, err := json.Marshal(detail)
	require.NoError(t, err)
	assert.NotContains(t, string(raw), teamName)
	assert.NotContains(t, string(raw), "Left "+token)

	byID, err := repo.GetUserDetail(ctx, userID)
	require.NoError(t, err)
	assert.Equal(t, detail, byID, "the lookup and the read by id answer the same")

	// The whole address, as stored: no part of it, no pattern, no other case.
	for _, miss := range []string{
		token, token + "-member", "@admin-list.test", token + "%", token + "-member@admin-list.tes_",
		"%", "", " " + email, token + "-MEMBER@admin-list.test",
	} {
		got, err := repo.GetUserDetailByEmail(ctx, miss)
		require.NoError(t, err)
		assert.Nil(t, got, "%q must find nobody", miss)
	}
}
