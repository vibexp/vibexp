//go:build integration

package postgres

import (
	"context"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/vibexp/vibexp/internal/models"
	"github.com/vibexp/vibexp/internal/services"
)

// TestIntegrationTeamAccess_ResolvesFromTheRealSchema runs the resolver against
// Postgres: the organization's status has to reach it through the membership
// lookup, which a mocked repository cannot show (#1733).
func TestIntegrationTeamAccess_ResolvesFromTheRealSchema(t *testing.T) {
	resetIntegrationTables(t)
	ctx := context.Background()
	owner := createOrgTestUser(t, "owner")
	outsider := createOrgTestUser(t, "outsider")
	org, err := NewOrganizationRepository(integrationDB).GetDefault(ctx)
	require.NoError(t, err)
	team := &models.Team{OrganizationID: org.ID, OwnerID: owner.ID, Name: "Acme", Slug: "acme"}
	require.NoError(t, NewTeamRepository(integrationDB).Create(ctx, team))

	resolver := services.NewTeamAccessResolver(NewTeamMemberRepository(integrationDB))
	level := func(userID, teamID string) services.TeamAccess {
		t.Helper()
		access, err := resolver.ResolveTeamAccess(ctx, userID, teamID)
		require.NoError(t, err)
		return access
	}

	got := level(owner.ID, team.ID)
	assert.True(t, got.IsMember())
	assert.Equal(t, models.TeamMemberRoleOwner, got.Role)
	assert.False(t, level(outsider.ID, team.ID).IsMember(), "same organization, not in the team")
	assert.False(t, level(owner.ID, uuid.NewString()).IsMember(), "no such team")

	setStatus := func(status models.OrganizationStatus) {
		_, err := integrationDB.ExecContext(ctx, "UPDATE organizations SET status = $1 WHERE id = $2", status, org.ID)
		require.NoError(t, err)
	}
	// The default organization is shared by the whole suite.
	t.Cleanup(func() { setStatus(models.OrganizationStatusActive) })
	setStatus(models.OrganizationStatusSuspended)
	assert.False(t, level(owner.ID, team.ID).IsMember(), "the organization is suspended")
}
