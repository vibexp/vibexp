//go:build integration

package postgres

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/vibexp/vibexp/internal/models"
	"github.com/vibexp/vibexp/internal/repositories"
)

type orgInvitationFixture struct {
	repo    repositories.OrganizationInvitationRepository
	orgID   string
	inviter string
}

func newOrgInvitationFixture(t *testing.T) *orgInvitationFixture {
	t.Helper()
	resetIntegrationTables(t) // cascades to organization_invitations through the inviter
	org, err := NewOrganizationRepository(integrationDB).GetDefault(context.Background())
	require.NoError(t, err)
	return &orgInvitationFixture{
		repo: NewOrganizationInvitationRepository(integrationDB), orgID: org.ID, inviter: createOrgTestUser(t, "inviter").ID,
	}
}

func (f *orgInvitationFixture) invitation(email string) *models.OrganizationInvitation {
	return &models.OrganizationInvitation{
		InviterID: f.inviter, InviteeEmail: email, Role: models.OrganizationRoleMember,
		Token: uuid.New().String(), ExpiresAt: time.Now().Add(time.Hour),
	}
}

func (f *orgInvitationFixture) create(
	t *testing.T, invitations ...*models.OrganizationInvitation,
) []*models.OrganizationInvitation {
	t.Helper()
	created, _, err := f.repo.CreateBatch(context.Background(), f.orgID, invitations)
	require.NoError(t, err)
	return created
}

func TestIntegrationOrganizationInvitation_CreateAndList(t *testing.T) {
	f := newOrgInvitationFixture(t)
	ctx := context.Background()
	withTeam := f.invitation(" New@Example.com ")
	withTeam.TeamAssignments = []models.OrganizationTeamAssignment{{TeamID: uuid.New().String(), Role: models.TeamMemberRoleAdmin}}
	created := f.create(t, withTeam, f.invitation("other@example.com"))
	require.Len(t, created, 2)

	listed, total, err := f.repo.ListPending(ctx, f.orgID, 10, 0)
	require.NoError(t, err)
	assert.Equal(t, 2, total)
	byEmail := map[string]models.OrganizationInvitation{}
	for _, inv := range listed {
		byEmail[inv.InviteeEmail] = inv
	}
	got := byEmail["new@example.com"]
	assert.Equal(t, created[0].ID, got.ID)
	assert.Equal(t, withTeam.TeamAssignments, got.TeamAssignments)
	assert.Equal(t, withTeam.Token, got.Token)
	assert.Equal(t, got.ExpiresAt, created[0].ExpiresAt, "the created invitation is returned as stored")
	assert.Equal(t, models.InvitationStatusPending, got.Status)
	assert.Empty(t, byEmail["other@example.com"].TeamAssignments)

	page, total, err := f.repo.ListPending(ctx, f.orgID, 1, 1)
	require.NoError(t, err)
	assert.Len(t, page, 1)
	assert.Equal(t, 2, total)

	assert.Empty(t, f.create(t, f.invitation("NEW@example.com")), "a pending invitation is not repeated")

	// One bad row stores nothing of the batch.
	duplicateToken := f.invitation("c@example.com")
	duplicateToken.Token = withTeam.Token
	_, _, err = f.repo.CreateBatch(ctx, f.orgID,
		[]*models.OrganizationInvitation{f.invitation("b@example.com"), duplicateToken})
	require.Error(t, err)
	_, total, err = f.repo.ListPending(ctx, f.orgID, 10, 0)
	require.NoError(t, err)
	assert.Equal(t, 2, total)

	_, _, err = f.repo.CreateBatch(ctx, uuid.New().String(), nil)
	assert.ErrorIs(t, err, repositories.ErrOrganizationNotFound)
}

func TestIntegrationOrganizationInvitation_RevokeAndExtend(t *testing.T) {
	f := newOrgInvitationFixture(t)
	ctx := context.Background()
	expired := f.invitation("a@example.com")
	expired.ExpiresAt = time.Now().Add(-time.Hour)
	inv := f.create(t, expired)[0]

	until := time.Now().Add(48 * time.Hour)
	extended, err := f.repo.Extend(ctx, f.orgID, inv.ID, until)
	require.NoError(t, err)
	assert.Equal(t, inv.ID, extended.ID)
	assert.Equal(t, inv.Token, extended.Token)
	assert.WithinDuration(t, until, extended.ExpiresAt, time.Second)

	_, err = f.repo.Revoke(ctx, uuid.New().String(), inv.ID)
	require.ErrorIs(t, err, repositories.ErrOrganizationInvitationNotFound, "another organization cannot reach it")
	revoked, err := f.repo.Revoke(ctx, f.orgID, inv.ID)
	require.NoError(t, err)
	assert.Equal(t, models.InvitationStatusRevoked, revoked.Status)

	_, err = f.repo.Revoke(ctx, f.orgID, inv.ID)
	require.ErrorIs(t, err, repositories.ErrOrganizationInvitationNotPending)
	_, err = f.repo.Extend(ctx, f.orgID, inv.ID, until)
	require.ErrorIs(t, err, repositories.ErrOrganizationInvitationNotPending)
	_, err = f.repo.Extend(ctx, f.orgID, uuid.New().String(), until)
	require.ErrorIs(t, err, repositories.ErrOrganizationInvitationNotFound)

	_, total, err := f.repo.ListPending(ctx, f.orgID, 10, 0)
	require.NoError(t, err)
	assert.Zero(t, total)
	assert.Len(t, f.create(t, f.invitation("a@example.com")), 1, "a revoked address can be invited again")
}

func TestIntegrationOrganizationInvitation_ConcurrentInvitesCreateOne(t *testing.T) {
	f := newOrgInvitationFixture(t)
	counts := make([]int, 6)
	errs := make([]error, len(counts))
	var wg sync.WaitGroup
	for i := range counts {
		wg.Go(func() {
			var created []*models.OrganizationInvitation
			created, _, errs[i] = f.repo.CreateBatch(context.Background(), f.orgID,
				[]*models.OrganizationInvitation{f.invitation("same@example.com")})
			counts[i] = len(created)
		})
	}
	wg.Wait()
	sum := 0
	for i := range counts {
		require.NoError(t, errs[i])
		sum += counts[i]
	}
	assert.Equal(t, 1, sum)
}

// Inviting someone again retires their expired invitation, so resending the old
// one cannot leave two live links.
func TestIntegrationOrganizationInvitation_ReinvitingRetiresTheExpiredOne(t *testing.T) {
	f := newOrgInvitationFixture(t)
	ctx := context.Background()
	expired := f.invitation("a@example.com")
	expired.ExpiresAt = time.Now().Add(-time.Hour)
	old := f.create(t, expired)[0]
	other := f.create(t, f.invitation("b@example.com"))[0]

	replacement, replaced, err := f.repo.CreateBatch(ctx, f.orgID,
		[]*models.OrganizationInvitation{f.invitation("a@example.com"), f.invitation("b@example.com")})
	require.NoError(t, err)
	require.Len(t, replacement, 1)
	require.Len(t, replaced, 1, "only the expired one")
	assert.Equal(t, old.ID, replaced[0].ID)
	assert.Equal(t, models.InvitationStatusRevoked, replaced[0].Status)

	_, err = f.repo.Extend(ctx, f.orgID, old.ID, time.Now().Add(time.Hour))
	require.ErrorIs(t, err, repositories.ErrOrganizationInvitationNotPending)
	_, err = f.repo.GetPending(ctx, f.orgID, old.ID)
	require.ErrorIs(t, err, repositories.ErrOrganizationInvitationNotPending)
	_, err = f.repo.GetPending(ctx, f.orgID, uuid.New().String())
	require.ErrorIs(t, err, repositories.ErrOrganizationInvitationNotFound)
	for _, id := range []string{replacement[0].ID, other.ID} {
		_, err = f.repo.GetPending(ctx, f.orgID, id)
		require.NoError(t, err)
	}
}
