//go:build integration

package postgres

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/vibexp/vibexp/internal/models"
	"github.com/vibexp/vibexp/internal/repositories"
)

func allTeamOverrides(allowed bool) models.TeamOverridePolicy {
	policy := models.TeamOverridePolicy{}
	for _, group := range models.AllOrganizationSettingGroups() {
		policy[group] = allowed
	}
	return policy
}

func TestIntegrationOrganization_ReplaceTeamOverridePolicy(t *testing.T) {
	resetIntegrationTables(t)
	ctx := context.Background()
	orgs := NewOrganizationRepository(integrationDB)
	org, err := orgs.GetDefault(ctx)
	require.NoError(t, err)
	// The default organization is shared by every test of the package.
	t.Cleanup(func() {
		_, err := orgs.ReplaceTeamOverridePolicy(context.Background(), org.ID, allTeamOverrides(true))
		assert.NoError(t, err)
	})

	onlySearch := models.TeamOverridePolicy{models.OrganizationSettingGroupSearch: true}
	previous, err := orgs.ReplaceTeamOverridePolicy(ctx, org.ID, onlySearch)
	require.NoError(t, err)
	assert.Equal(t, allTeamOverrides(true), previous, "the migration turned every group on")

	// What is stored names every group, also those the caller left out.
	var keys int
	require.NoError(t, integrationDB.QueryRowContext(ctx,
		`SELECT count(*) FROM organizations, jsonb_object_keys(allow_team_overrides) WHERE id = $1`, org.ID).Scan(&keys))
	assert.Equal(t, len(models.AllOrganizationSettingGroups()), keys)

	previous, err = orgs.ReplaceTeamOverridePolicy(ctx, org.ID, allTeamOverrides(false))
	require.NoError(t, err)
	assert.Equal(t, onlySearch.Normalized(), previous)

	stored, err := orgs.GetByID(ctx, org.ID)
	require.NoError(t, err)
	policy, err := models.ParseTeamOverridePolicy(stored.AllowTeamOverrides)
	require.NoError(t, err)
	assert.Equal(t, allTeamOverrides(false), policy)
	assert.True(t, stored.UpdatedAt.After(org.UpdatedAt), "updated_at moves with the policy")

	_, err = orgs.ReplaceTeamOverridePolicy(ctx, uuid.New().String(), onlySearch)
	assert.ErrorIs(t, err, repositories.ErrOrganizationNotFound)
}

func TestIntegrationOrganization_GetTeamOverridePolicyForTeam(t *testing.T) {
	resetIntegrationTables(t)
	ctx := context.Background()
	orgs, teams := NewOrganizationRepository(integrationDB), NewTeamRepository(integrationDB)
	org, err := orgs.GetDefault(ctx)
	require.NoError(t, err)
	t.Cleanup(func() {
		_, err := orgs.ReplaceTeamOverridePolicy(context.Background(), org.ID, allTeamOverrides(true))
		assert.NoError(t, err)
	})
	owner := createOrgTestUser(t, "owner")
	now := time.Now()
	team := &models.Team{OrganizationID: org.ID, OwnerID: owner.ID, Name: "T", Slug: "t", CreatedAt: now, UpdatedAt: now}
	require.NoError(t, teams.Create(ctx, team))

	onlyEmail := models.TeamOverridePolicy{models.OrganizationSettingGroupEmail: true}
	_, err = orgs.ReplaceTeamOverridePolicy(ctx, org.ID, onlyEmail)
	require.NoError(t, err)

	got, err := orgs.GetTeamOverridePolicyForTeam(ctx, team.ID)
	require.NoError(t, err)
	assert.Equal(t, &models.OrganizationTeamOverridePolicy{OrganizationID: org.ID, Policy: onlyEmail.Normalized()}, got)

	_, err = orgs.GetTeamOverridePolicyForTeam(ctx, uuid.New().String())
	assert.ErrorIs(t, err, repositories.ErrTeamNotFound)
}
