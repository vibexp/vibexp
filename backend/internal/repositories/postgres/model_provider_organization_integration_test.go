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

func newTestModelProvider(userID, name string, isDefault bool) *models.ModelProvider {
	now := time.Now()
	return &models.ModelProvider{
		UserID: userID, Name: name, ProviderType: "openai_compatible", Model: "m", IsDefault: isDefault,
		Configuration: "{}", CreatedAt: now, UpdatedAt: now,
	}
}

func TestIntegrationModelProvider_OrganizationOwned(t *testing.T) {
	resetIntegrationTables(t)
	ctx := context.Background()
	orgs, repo := NewOrganizationRepository(integrationDB), NewModelProviderRepository(integrationDB)
	org, err := orgs.GetDefault(ctx)
	require.NoError(t, err)
	t.Cleanup(func() {
		_, err := integrationDB.Exec(`DELETE FROM model_providers WHERE organization_id IS NOT NULL`)
		assert.NoError(t, err)
	})
	// Before the second organization: after it, a new user joins none (#1782).
	owner := createOrgTestUser(t, "owner")
	var otherOrgID string
	require.NoError(t, integrationDB.QueryRow(
		`INSERT INTO organizations (name, slug) VALUES ('Other', $1) RETURNING id`, uuid.NewString()).Scan(&otherOrgID))
	t.Cleanup(func() {
		_, err := integrationDB.Exec(`DELETE FROM organizations WHERE id = $1`, otherOrgID)
		assert.NoError(t, err)
	})
	now := time.Now()
	team := &models.Team{OrganizationID: org.ID, OwnerID: owner.ID, Name: "T", Slug: "t", CreatedAt: now, UpdatedAt: now}
	require.NoError(t, NewTeamRepository(integrationDB).Create(ctx, team))

	create := func(teamID, orgID *string, name string, isDefault bool) *models.ModelProvider {
		p := newTestModelProvider(owner.ID, name, isDefault)
		p.TeamID, p.OrganizationID = teamID, orgID
		require.NoError(t, repo.Create(ctx, p))
		return p
	}
	// The same name and a default of its own for each owner.
	teamProvider := create(&team.ID, nil, "Main", true)
	first := create(nil, &org.ID, "Main", true)
	foreign := create(nil, &otherOrgID, "Main", true)

	t.Run("each owner sees its own only", func(t *testing.T) {
		got, err := repo.GetByIDForOrganization(ctx, org.ID, first.ID)
		require.NoError(t, err)
		assert.Nil(t, got.TeamID)
		assert.Equal(t, &org.ID, got.OrganizationID)
		for _, id := range []string{teamProvider.ID, foreign.ID} {
			_, err = repo.GetByIDForOrganization(ctx, org.ID, id)
			require.ErrorIs(t, err, repositories.ErrModelProviderNotFound)
			require.ErrorIs(t, repo.DeleteForOrganization(ctx, org.ID, id), repositories.ErrModelProviderNotFound)
		}
		_, err = repo.GetByID(ctx, team.ID, first.ID)
		require.ErrorIs(t, err, repositories.ErrModelProviderNotFound)
		require.ErrorIs(t, repo.Delete(ctx, team.ID, first.ID), repositories.ErrModelProviderNotFound)
		_, err = repo.GetByID(ctx, org.ID, first.ID)
		require.ErrorIs(t, err, repositories.ErrModelProviderNotFound, "an organization id is not a team id")
	})

	t.Run("a new default replaces the owner's previous one only", func(t *testing.T) {
		second := create(nil, &org.ID, "Second", true)
		teamSecond := create(&team.ID, nil, "Second", true)
		got, err := repo.GetDefaultForOrganization(ctx, org.ID)
		require.NoError(t, err)
		assert.Equal(t, second.ID, got.ID)
		got, err = repo.GetDefault(ctx, team.ID)
		require.NoError(t, err)
		assert.Equal(t, teamSecond.ID, got.ID)
		got, err = repo.GetDefaultForOrganization(ctx, otherOrgID)
		require.NoError(t, err)
		assert.Equal(t, foreign.ID, got.ID)

		old, err := repo.GetByIDForOrganization(ctx, org.ID, first.ID)
		require.NoError(t, err)
		old.IsDefault = true
		require.NoError(t, repo.Update(ctx, old))
		list, err := repo.ListForOrganization(ctx, org.ID)
		require.NoError(t, err)
		require.Len(t, list, 2)
		assert.Equal(t, first.ID, list[0].ID, "the default comes first")
		assert.False(t, list[1].IsDefault)

		// second was read before it lost the default: writing it back is refused.
		second.Version, second.IsDefault = 1, true
		require.ErrorIs(t, repo.Update(ctx, second), repositories.ErrModelProviderConflict)
		got, err = repo.GetDefaultForOrganization(ctx, org.ID)
		require.NoError(t, err)
		assert.Equal(t, first.ID, got.ID, "a refused update leaves the default alone")

		// So does a create that fails on its name.
		duplicate := newTestModelProvider(owner.ID, "Second", true)
		duplicate.OrganizationID = &org.ID
		require.ErrorContains(t, repo.Create(ctx, duplicate), "unique_organization_model_provider_name")
		got, err = repo.GetDefaultForOrganization(ctx, org.ID)
		require.NoError(t, err)
		assert.Equal(t, first.ID, got.ID)
	})

	t.Run("exactly one owner", func(t *testing.T) {
		both := newTestModelProvider(owner.ID, "Both", false)
		both.TeamID, both.OrganizationID = &team.ID, &org.ID
		require.ErrorContains(t, repo.Create(ctx, both), "model_providers_one_owner")
		require.ErrorContains(t, repo.Create(ctx, newTestModelProvider(owner.ID, "None", false)), "model_providers_one_owner")
	})

	t.Run("count and delete", func(t *testing.T) {
		count, err := repo.CountForOrganization(ctx, org.ID)
		require.NoError(t, err)
		assert.Equal(t, 2, count)
		require.NoError(t, repo.DeleteForOrganization(ctx, org.ID, first.ID))
		_, err = repo.GetDefaultForOrganization(ctx, org.ID)
		require.ErrorIs(t, err, repositories.ErrDefaultModelProviderNotFound)
		count, err = repo.Count(ctx, team.ID)
		require.NoError(t, err)
		assert.Equal(t, 2, count, "the team's own are untouched")
	})
}
