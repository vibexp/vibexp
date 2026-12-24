//go:build integration

package postgres

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/vibexp/vibexp/internal/models"
	"github.com/vibexp/vibexp/internal/repositories"
)

func TestIntegrationTeam_ListByOrganization(t *testing.T) {
	resetIntegrationTables(t)
	ctx := context.Background()
	teams := NewTeamRepository(integrationDB)
	org, err := NewOrganizationRepository(integrationDB).GetDefault(ctx)
	require.NoError(t, err)
	owner, mate := createOrgTestUser(t, "owner"), createOrgTestUser(t, "mate")
	create := func(name, slug string, personal bool) *models.Team {
		now := time.Now()
		team := &models.Team{
			OrganizationID: org.ID, OwnerID: owner.ID, Name: name, Slug: slug, Description: "about " + slug,
			IsPersonal: personal, CreatedAt: now, UpdatedAt: now,
		}
		require.NoError(t, teams.Create(ctx, team))
		return team
	}
	create("zebra", "zebra", false)
	apple := create("Apple", "apple", false)
	create("50% off", "fifty", false)
	create("Apple private", "private", true)
	require.NoError(t, NewTeamMemberRepository(integrationDB).Create(ctx, &models.TeamMember{
		TeamID: apple.ID, UserID: mate.ID, Role: models.TeamMemberRoleMember,
	}))
	list := func(organizationID, search string, limit, offset int) ([]string, int) {
		t.Helper()
		got, total, err := teams.ListByOrganization(ctx, organizationID, mate.ID,
			repositories.OrganizationTeamFilter{Search: search, Limit: limit, Offset: offset})
		require.NoError(t, err)
		require.NotNil(t, got)
		names := make([]string, 0, len(got))
		for _, team := range got {
			names = append(names, team.Name)
		}
		return names, total
	}

	names, total := list(org.ID, "", 10, 0)
	assert.Equal(t, []string{"50% off", "Apple", "zebra"}, names, "by name, ignoring case, without the private workspace")
	assert.Equal(t, 3, total)
	names, total = list(org.ID, "", 1, 1)
	assert.Equal(t, []string{"Apple"}, names)
	assert.Equal(t, 3, total)
	names, total = list(org.ID, "%", 10, 0)
	assert.Equal(t, []string{"50% off"}, names, "a wildcard is matched literally")
	assert.Equal(t, 1, total)
	names, total = list("00000000-0000-4000-8000-000000000000", "", 10, 0)
	assert.Empty(t, names, "another organization")
	assert.Zero(t, total)

	got, _, err := teams.ListByOrganization(ctx, org.ID, mate.ID, repositories.OrganizationTeamFilter{Search: "APPLE", Limit: 10})
	require.NoError(t, err)
	require.Len(t, got, 1)
	assert.Equal(t, apple.ID, got[0].ID)
	assert.Equal(t, "apple", got[0].Slug)
	assert.Equal(t, "about apple", got[0].Description)
	assert.Equal(t, owner.ID, got[0].OwnerID)
	assert.Equal(t, "owner", got[0].OwnerName)
	assert.Equal(t, "owner@example.com", got[0].OwnerEmail)
	assert.Equal(t, 2, got[0].MemberCount)
	assert.False(t, got[0].CreatedAt.IsZero())
}

func TestIntegrationTeam_ListByOrganization_CallerRole(t *testing.T) {
	resetIntegrationTables(t)
	ctx := context.Background()
	teams := NewTeamRepository(integrationDB)
	members := NewTeamMemberRepository(integrationDB)
	org, err := NewOrganizationRepository(integrationDB).GetDefault(ctx)
	require.NoError(t, err)
	caller, other := createOrgTestUser(t, "caller"), createOrgTestUser(t, "other")
	create := func(name string, owner *models.User) *models.Team {
		now := time.Now()
		team := &models.Team{
			OrganizationID: org.ID, OwnerID: owner.ID, Name: name, Slug: name, CreatedAt: now, UpdatedAt: now,
		}
		require.NoError(t, teams.Create(ctx, team))
		return team
	}
	join := func(team *models.Team, role models.TeamMemberRole) {
		require.NoError(t, members.Create(ctx, &models.TeamMember{TeamID: team.ID, UserID: caller.ID, Role: role}))
	}
	create("a-owned", caller)
	join(create("b-admin", other), models.TeamMemberRoleAdmin)
	join(create("c-member", other), models.TeamMemberRoleMember)
	create("d-outside", other)

	got, total, err := teams.ListByOrganization(ctx, org.ID, caller.ID, repositories.OrganizationTeamFilter{Limit: 10})
	require.NoError(t, err)
	require.Equal(t, 4, total)
	roles, counts := map[string]models.TeamMemberRole{}, map[string]int{}
	for _, team := range got {
		roles[team.Name], counts[team.Name] = team.CallerRole, team.MemberCount
	}
	assert.Equal(t, map[string]models.TeamMemberRole{
		"a-owned": models.TeamMemberRoleOwner, "b-admin": models.TeamMemberRoleAdmin,
		"c-member": models.TeamMemberRoleMember, "d-outside": "",
	}, roles)
	assert.Equal(t, map[string]int{"a-owned": 1, "b-admin": 2, "c-member": 2, "d-outside": 1}, counts,
		"the caller's join adds no row")
}
