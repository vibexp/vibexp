//go:build integration

package postgres

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/vibexp/vibexp/internal/models"
	"github.com/vibexp/vibexp/internal/repositories"
)

func setOrgRole(t *testing.T, userID string, role models.OrganizationRole) {
	t.Helper()
	_, err := integrationDB.ExecContext(context.Background(),
		"UPDATE organization_members SET role = $2 WHERE user_id = $1", userID, role)
	require.NoError(t, err)
}

func TestIntegrationOrganizationMember_Directory(t *testing.T) {
	resetIntegrationTables(t)
	ctx := context.Background()
	orgs, teams := NewOrganizationRepository(integrationDB), NewTeamRepository(integrationDB)
	org, err := orgs.GetDefault(ctx)
	require.NoError(t, err)
	zoe, adam, percent, gone := createOrgTestUser(t, "zoe"), createOrgTestUser(t, "Adam"),
		createOrgTestUser(t, "50%off"), createOrgTestUser(t, "gone")
	setOrgRole(t, zoe.ID, models.OrganizationRoleOwner)
	_, err = integrationDB.ExecContext(ctx, "UPDATE organization_members SET removed_at = now() WHERE user_id = $1", gone.ID)
	require.NoError(t, err)
	now := time.Now()
	for slug, personal := range map[string]bool{"shared": false, "private": true} {
		require.NoError(t, teams.Create(ctx, &models.Team{
			OrganizationID: org.ID, OwnerID: zoe.ID, Name: slug, Slug: slug, IsPersonal: personal,
			CreatedAt: now, UpdatedAt: now,
		}))
	}
	list := func(search string, limit, offset int) ([]string, int) {
		t.Helper()
		members, total, err := orgs.ListMemberDetails(ctx, org.ID,
			repositories.OrganizationMemberFilter{Search: search, Limit: limit, Offset: offset})
		require.NoError(t, err)
		require.NotNil(t, members)
		ids := make([]string, 0, len(members))
		for _, m := range members {
			ids = append(ids, m.UserID)
		}
		return ids, total
	}

	ids, total := list("", 10, 0)
	assert.Equal(t, []string{percent.ID, adam.ID, zoe.ID}, ids, "by name, ignoring case, without the removed member")
	assert.Equal(t, 3, total)
	ids, total = list("", 1, 1)
	assert.Equal(t, []string{adam.ID}, ids)
	assert.Equal(t, 3, total)
	ids, _ = list("ADAM@", 10, 0)
	assert.Equal(t, []string{adam.ID}, ids, "matches the email")
	ids, total = list("%", 10, 0)
	assert.Equal(t, []string{percent.ID}, ids, "a wildcard is matched literally")
	assert.Equal(t, 1, total)
	ids, _ = list("nobody", 10, 0)
	assert.Empty(t, ids)

	member, err := orgs.GetMemberDetail(ctx, org.ID, zoe.ID)
	require.NoError(t, err)
	assert.Equal(t, "zoe@example.com", member.Email)
	assert.Equal(t, models.OrganizationRoleOwner, member.Role)
	assert.Equal(t, 1, member.TeamCount, "the private workspace is not counted")
	assert.False(t, member.JoinedAt.IsZero())
	_, err = orgs.GetMemberDetail(ctx, org.ID, gone.ID)
	assert.ErrorIs(t, err, repositories.ErrOrganizationMemberNotFound)
}

func TestIntegrationOrganizationMember_UpdateRoles(t *testing.T) {
	resetIntegrationTables(t)
	ctx := context.Background()
	orgs := NewOrganizationRepository(integrationDB)
	org, err := orgs.GetDefault(ctx)
	require.NoError(t, err)
	owner, member := createOrgTestUser(t, "owner"), createOrgTestUser(t, "member")
	setOrgRole(t, owner.ID, models.OrganizationRoleOwner)
	ids := []string{owner.ID, member.ID, uuid.New().String()}
	roleOf := func(userID string) models.OrganizationRole {
		t.Helper()
		m, err := orgs.GetMember(ctx, org.ID, userID)
		require.NoError(t, err)
		return m.Role
	}

	errPlan := errors.New("refused")
	_, err = orgs.UpdateMemberRoles(ctx, org.ID, ids,
		func(map[string]models.OrganizationRole, int) (map[string]models.OrganizationRole, error) {
			return nil, errPlan
		})
	require.ErrorIs(t, err, errPlan)

	changes, err := orgs.UpdateMemberRoles(ctx, org.ID, ids,
		func(current map[string]models.OrganizationRole, owners int) (map[string]models.OrganizationRole, error) {
			assert.Equal(t, map[string]models.OrganizationRole{
				owner.ID: models.OrganizationRoleOwner, member.ID: models.OrganizationRoleMember,
			}, current, "only actual members")
			assert.Equal(t, 1, owners)
			return map[string]models.OrganizationRole{
				owner.ID: models.OrganizationRoleOwner, member.ID: models.OrganizationRoleAdmin,
			}, nil
		})
	require.NoError(t, err)
	assert.Equal(t, []models.OrganizationRoleChange{{
		OrganizationID: org.ID, UserID: member.ID, Email: "member@example.com",
		OldRole: models.OrganizationRoleMember, NewRole: models.OrganizationRoleAdmin,
	}}, changes, "an unchanged role is not a change")
	assert.Equal(t, models.OrganizationRoleAdmin, roleOf(member.ID))
	assert.Equal(t, models.OrganizationRoleOwner, roleOf(owner.ID))

	_, err = orgs.UpdateMemberRoles(ctx, uuid.New().String(), ids, nil)
	assert.ErrorIs(t, err, repositories.ErrOrganizationNotFound)
}

// Two owners demoting each other at the same time: exactly one succeeds.
func TestIntegrationOrganizationMember_ConcurrentDemotionsKeepAnOwner(t *testing.T) {
	resetIntegrationTables(t)
	ctx := context.Background()
	orgs := NewOrganizationRepository(integrationDB)
	org, err := orgs.GetDefault(ctx)
	require.NoError(t, err)
	a, b := createOrgTestUser(t, "a"), createOrgTestUser(t, "b")
	errLast := errors.New("last owner")

	for range 10 {
		setOrgRole(t, a.ID, models.OrganizationRoleOwner)
		setOrgRole(t, b.ID, models.OrganizationRoleOwner)
		errs := make([]error, 2)
		var wg sync.WaitGroup
		for i, target := range []string{a.ID, b.ID} {
			wg.Go(func() {
				_, errs[i] = orgs.UpdateMemberRoles(ctx, org.ID, []string{target},
					func(_ map[string]models.OrganizationRole, owners int) (map[string]models.OrganizationRole, error) {
						if owners <= 1 {
							return nil, errLast
						}
						time.Sleep(5 * time.Millisecond) // hold the lock while the other call arrives
						return map[string]models.OrganizationRole{target: models.OrganizationRoleMember}, nil
					})
			})
		}
		wg.Wait()
		if errs[0] == nil {
			errs[0], errs[1] = errs[1], errs[0]
		}
		require.ErrorIs(t, errs[0], errLast)
		require.NoError(t, errs[1])
	}
}
