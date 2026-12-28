//go:build integration

package postgres

import (
	"context"
	"encoding/json"
	"sync"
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

// seedTeamOverridePolicy writes allow_team_overrides directly for tests that
// need to start from a pre-switch legacy state (since ReplaceTeamOverridePolicy
// only allows switching groups off, #1994).
func seedTeamOverridePolicy(t *testing.T, organizationID string, policy models.TeamOverridePolicy) {
	t.Helper()
	raw, err := json.Marshal(policy.Normalized())
	require.NoError(t, err)
	_, err = integrationDB.ExecContext(context.Background(),
		`UPDATE organizations SET allow_team_overrides = $2 WHERE id = $1`, organizationID, raw)
	require.NoError(t, err)
}

// allowTeamWritesStub is a TeamOverrideChecker for repository integration tests
// that exercise legacy write paths directly through a service.
type allowTeamWritesStub struct{}

func (allowTeamWritesStub) ForTeam(_ context.Context, _ string) (*models.OrganizationTeamOverridePolicy, error) {
	return &models.OrganizationTeamOverridePolicy{Policy: allTeamOverrides(true)}, nil
}

func (allowTeamWritesStub) AuthorizeTeamWrite(_ context.Context, _ string, _ models.OrganizationSettingGroup) error {
	return nil
}

func TestIntegrationOrganization_ReplaceTeamOverridePolicy(t *testing.T) {
	resetIntegrationTables(t)
	ctx := context.Background()
	orgs := NewOrganizationRepository(integrationDB)
	org, err := orgs.GetDefault(ctx)
	require.NoError(t, err)
	// The default organization is shared by every test of the package.
	t.Cleanup(func() {
		seedTeamOverridePolicy(t, org.ID, allTeamOverrides(true))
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

	// Turning a switched-off group back on is refused without changing anything.
	_, err = orgs.ReplaceTeamOverridePolicy(ctx, org.ID, models.TeamOverridePolicy{
		models.OrganizationSettingGroupSearch: true,
		models.OrganizationSettingGroupEmail:  true,
	})
	var reenableErr *repositories.TeamOverrideReenableError
	require.ErrorIs(t, err, repositories.ErrTeamOverrideReenableNotAllowed)
	require.ErrorAs(t, err, &reenableErr)
	assert.Equal(t, []models.OrganizationSettingGroup{models.OrganizationSettingGroupEmail}, reenableErr.Groups)

	previous, err = orgs.ReplaceTeamOverridePolicy(ctx, org.ID, allTeamOverrides(false))
	require.NoError(t, err)
	assert.Equal(t, onlySearch.Normalized(), previous)

	stored, err := orgs.GetByID(ctx, org.ID)
	require.NoError(t, err)
	policy, err := models.ParseTeamOverridePolicy(stored.AllowTeamOverrides)
	require.NoError(t, err)
	assert.Equal(t, allTeamOverrides(false), policy)
	assert.True(t, stored.UpdatedAt.After(org.UpdatedAt), "updated_at moves with the policy")

	// Idempotent write when already off still succeeds.
	previous, err = orgs.ReplaceTeamOverridePolicy(ctx, org.ID, allTeamOverrides(false))
	require.NoError(t, err)
	assert.Equal(t, allTeamOverrides(false), previous)

	_, err = orgs.ReplaceTeamOverridePolicy(ctx, uuid.New().String(), onlySearch)
	assert.ErrorIs(t, err, repositories.ErrOrganizationNotFound)
}

// Two concurrent requests switching off different groups (each leaving the
// other group true in its full-replacement payload) must serialize on the row
// lock: the first commits, and the second sees the switched-off group and is
// refused with ErrTeamOverrideReenableNotAllowed so no group is ever flipped
// back on (#1994).
func TestIntegrationOrganization_ReplaceTeamOverridePolicy_ConcurrentOneWay(t *testing.T) {
	resetIntegrationTables(t)
	ctx := context.Background()
	orgs := NewOrganizationRepository(integrationDB)
	org, err := orgs.GetDefault(ctx)
	require.NoError(t, err)
	t.Cleanup(func() {
		seedTeamOverridePolicy(t, org.ID, allTeamOverrides(true))
	})

	start := models.TeamOverridePolicy{
		models.OrganizationSettingGroupSearch: true,
		models.OrganizationSettingGroupEmail:  true,
	}
	seedTeamOverridePolicy(t, org.ID, start)

	turnOffSearch := models.TeamOverridePolicy{models.OrganizationSettingGroupEmail: true}
	turnOffEmail := models.TeamOverridePolicy{models.OrganizationSettingGroupSearch: true}

	ready := make(chan struct{})
	errs := make([]error, 2)
	var wg sync.WaitGroup
	wg.Add(2)
	for i, req := range []models.TeamOverridePolicy{turnOffSearch, turnOffEmail} {
		go func(idx int, p models.TeamOverridePolicy) {
			defer wg.Done()
			<-ready
			_, errs[idx] = orgs.ReplaceTeamOverridePolicy(ctx, org.ID, p)
		}(i, req)
	}
	close(ready)
	wg.Wait()

	// Exactly one succeeds and the other is refused as an irreversible switch.
	succeeded, refused := 0, 0
	for _, callErr := range errs {
		switch {
		case callErr == nil:
			succeeded++
		case assert.ErrorIs(t, callErr, repositories.ErrTeamOverrideReenableNotAllowed):
			refused++
		}
	}
	assert.Equal(t, 1, succeeded, "exactly one concurrent request should commit")
	assert.Equal(t, 1, refused, "the losing concurrent request must not re-enable the switched-off group")

	stored, err := orgs.GetByID(ctx, org.ID)
	require.NoError(t, err)
	got, err := models.ParseTeamOverridePolicy(stored.AllowTeamOverrides)
	require.NoError(t, err)
	assert.True(t, got.Allows(models.OrganizationSettingGroupSearch) != got.Allows(models.OrganizationSettingGroupEmail),
		"the group switched off by the winner must remain off: got %v", got)
}

func TestIntegrationOrganization_GetTeamOverridePolicyForTeam(t *testing.T) {
	resetIntegrationTables(t)
	ctx := context.Background()
	orgs, teams := NewOrganizationRepository(integrationDB), NewTeamRepository(integrationDB)
	org, err := orgs.GetDefault(ctx)
	require.NoError(t, err)
	t.Cleanup(func() {
		seedTeamOverridePolicy(t, org.ID, allTeamOverrides(true))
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
