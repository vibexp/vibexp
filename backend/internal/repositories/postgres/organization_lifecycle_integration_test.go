//go:build integration

package postgres

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/vibexp/vibexp/internal/models"
	"github.com/vibexp/vibexp/internal/repositories"
)

// newSuspendableOrg creates an organization with ann as its only member and owner.
func newSuspendableOrg(t *testing.T) (repositories.AdminOrganizationRepository, *models.Organization, string) {
	t.Helper()
	dropOrganizationsAfter(t)
	ann := createOrgTestUser(t, "ann").ID
	repo := NewAdminOrganizationRepository(integrationDB)
	org, invitation := newOrganizationDraft("Acme", "acme", ann)
	require.NoError(t, repo.Create(context.Background(), org, invitation))
	mustExec(t, `INSERT INTO organization_members (organization_id, user_id, role) VALUES ($1, $2, 'owner')`, org.ID, ann)
	return repo, org, ann
}

func setLifecycle(status models.OrganizationStatus, purgeAfter *time.Time) func(
	models.OrganizationLifecycle) (models.OrganizationLifecycle, error) {
	return func(state models.OrganizationLifecycle) (models.OrganizationLifecycle, error) {
		state.Status, state.PurgeAfter = status, purgeAfter
		return state, nil
	}
}

func TestIntegrationOrganizationLifecycle_Change(t *testing.T) {
	repo, org, _ := newSuspendableOrg(t)
	ctx := context.Background()
	purgeAfter := time.Now().Add(time.Hour).Truncate(time.Microsecond)

	before, err := repo.ChangeLifecycle(ctx, org.ID, setLifecycle(models.OrganizationStatusSuspended, &purgeAfter))
	require.NoError(t, err)
	assert.Equal(t, "Acme", before.Name)
	assert.Equal(t, models.OrganizationStatusActive, before.Status)
	assert.Nil(t, before.PurgeAfter)
	assert.WithinDuration(t, time.Now(), before.Now, time.Minute)
	got, err := repo.Get(ctx, org.ID)
	require.NoError(t, err)
	assert.Equal(t, models.OrganizationStatusSuspended, got.Status)
	assert.True(t, purgeAfter.Equal(*got.PurgeAfter))

	refusal := errors.New("refused")
	_, err = repo.ChangeLifecycle(ctx, org.ID,
		func(state models.OrganizationLifecycle) (models.OrganizationLifecycle, error) { return state, refusal })
	require.ErrorIs(t, err, refusal)
	_, err = repo.ChangeLifecycle(ctx, uuid.NewString(), setLifecycle(models.OrganizationStatusActive, nil))
	require.ErrorIs(t, err, repositories.ErrOrganizationNotFound)

	// The database refuses what the service must never ask for.
	_, err = repo.ChangeLifecycle(ctx, org.ID, setLifecycle(models.OrganizationStatusActive, &purgeAfter))
	require.ErrorContains(t, err, "organizations_purge_requires_suspension")
	list, _, err := repo.List(ctx, 1, 0)
	require.NoError(t, err)
	_, err = repo.ChangeLifecycle(ctx, list[0].ID, setLifecycle(models.OrganizationStatusSuspended, nil))
	require.ErrorContains(t, err, "organizations_default_is_active")
}

func TestIntegrationOrganizationLifecycle_CreateOwnerInvitation(t *testing.T) {
	repo, org, ann := newSuspendableOrg(t)
	ctx := context.Background()
	mustExec(t, `UPDATE organization_invitations SET expires_at = now() - interval '1 day' WHERE organization_id = $1`, org.ID)
	invite := func() (*models.OrganizationInvitation, []*models.OrganizationInvitation) {
		inv := &models.OrganizationInvitation{
			InviterID: ann, InviteeEmail: "Owner@example.com", Role: models.OrganizationRoleOwner,
			Token: uuid.NewString(), ExpiresAt: time.Now().Add(time.Hour),
		}
		replaced, err := repo.CreateOwnerInvitation(ctx, org.ID, inv)
		require.NoError(t, err)
		return inv, replaced
	}

	first, replaced := invite()
	require.Len(t, replaced, 1, "the expired invitation of the creation")
	second, replaced := invite()
	require.Len(t, replaced, 1, "a live one is replaced too")
	assert.Equal(t, first.ID, replaced[0].ID)

	got, err := repo.Get(ctx, org.ID)
	require.NoError(t, err)
	require.Len(t, got.PendingOwnerInvitations, 1)
	invitations := NewOrganizationInvitationRepository(integrationDB)
	_, err = invitations.GetUsableByToken(ctx, first.Token)
	require.ErrorIs(t, err, repositories.ErrOrganizationInvitationNotFound)
	_, err = invitations.GetUsableByToken(ctx, second.Token)
	require.NoError(t, err)
	_, err = repo.CreateOwnerInvitation(ctx, uuid.NewString(), &models.OrganizationInvitation{InviteeEmail: "x@example.com"})
	require.ErrorIs(t, err, repositories.ErrOrganizationNotFound)
}

// What an account or a link reaches without naming the organization.
func TestIntegrationOrganizationLifecycle_SuspensionClosesTheLookups(t *testing.T) {
	repo, org, ann := newSuspendableOrg(t)
	ctx := context.Background()
	invitations, orgs := NewOrganizationInvitationRepository(integrationDB), NewOrganizationRepository(integrationDB)
	invitation := &models.OrganizationInvitation{
		InviterID: ann, InviteeEmail: "ben@example.com", Role: models.OrganizationRoleMember, Token: "link",
		ExpiresAt: time.Now().Add(time.Hour),
	}
	_, _, err := invitations.CreateBatch(ctx, org.ID, []*models.OrganizationInvitation{invitation})
	require.NoError(t, err)
	team := &models.Team{
		OrganizationID: org.ID, OwnerID: ann, Name: "Shared", Slug: "shared", CreatedAt: time.Now(), UpdatedAt: time.Now(),
	}
	require.NoError(t, NewTeamRepository(integrationDB).Create(ctx, team))
	key := func() *models.APIKey {
		return &models.APIKey{
			Name: "k", UserID: ann, OrganizationID: org.ID, KeyHash: uuid.NewString(), KeyPrefix: "vxk_",
			CreatedAt: time.Now(), UpdatedAt: time.Now(),
		}
	}
	keys, existing := NewAPIKeyRepository(integrationDB), key()
	require.NoError(t, keys.Create(ctx, existing))

	for _, status := range []models.OrganizationStatus{models.OrganizationStatusSuspended, models.OrganizationStatusActive} {
		_, err := repo.ChangeLifecycle(ctx, org.ID, setLifecycle(status, nil))
		require.NoError(t, err)
		open := status == models.OrganizationStatusActive

		member, err := orgs.GetMember(ctx, org.ID, ann)
		require.NoError(t, err)
		assert.Equal(t, status, member.OrganizationStatus)
		found, err := keys.GetByKeyHash(ctx, existing.KeyHash)
		require.NoError(t, err)
		assert.Equal(t, status, found.OrganizationStatus)
		assert.Equal(t, open, keys.Create(ctx, key()) == nil, "a new API key")
		teams, total, err := NewTeamRepository(integrationDB).ListByUserID(ctx, ann, "", 10, 0)
		require.NoError(t, err)
		assert.Equal(t, open, total == 1 && len(teams) == 1, "the team list")
		_, err = invitations.GetUsableByToken(ctx, "link")
		assert.Equal(t, open, err == nil, "the invitation's link")
		listed, err := invitations.ListUsableByEmail(ctx, "ben@example.com")
		require.NoError(t, err)
		assert.Equal(t, open, len(listed) == 1, "the invitee's list")
	}

	// Suspended between the lookup and the acceptance.
	_, err = repo.ChangeLifecycle(ctx, org.ID, setLifecycle(models.OrganizationStatusSuspended, nil))
	require.NoError(t, err)
	_, err = invitations.Accept(ctx, invitation, createOrgTestUser(t, "ben").ID, models.Team{Name: "W", Slug: "w"})
	require.ErrorIs(t, err, repositories.ErrOrganizationInvitationNotPending)
}

// The isolation suite checks that a purge leaves nothing behind; here is when it
// may run.
func TestIntegrationOrganizationPurge_OnlyWhenDue(t *testing.T) {
	repo, org, ann := newSuspendableOrg(t)
	ctx := context.Background()
	purges := NewOrganizationPurgeRepository(integrationDB)
	team := &models.Team{
		OrganizationID: org.ID, OwnerID: ann, Name: "Shared", Slug: "shared", CreatedAt: time.Now(), UpdatedAt: time.Now(),
	}
	require.NoError(t, NewTeamRepository(integrationDB).Create(ctx, team))
	mustExec(t, `INSERT INTO attachments (team_id, owner_type, owner_id, file_name, content_type, size_bytes, gcs_object_key)
		VALUES ($1, 'artifact', $2, 'f', 'text/plain', 1, 'key')`, team.ID, uuid.NewString())
	mustExec(t, `UPDATE users SET last_organization_id = $1 WHERE id = $2`, org.ID, ann)
	noObjects := func([]string) error { t.Error("deletes objects"); return nil }
	past, future := time.Now().Add(-time.Minute), time.Now().Add(time.Hour)

	for _, state := range []struct {
		status models.OrganizationStatus
		purge  *time.Time
	}{
		{models.OrganizationStatusActive, nil}, {models.OrganizationStatusSuspended, nil},
		{models.OrganizationStatusSuspended, &future},
	} {
		_, err := repo.ChangeLifecycle(ctx, org.ID, setLifecycle(state.status, state.purge))
		require.NoError(t, err)
		due, err := purges.ListOrganizationsDueForPurge(ctx)
		require.NoError(t, err)
		assert.Empty(t, due)
		found, err := purges.PurgeNextTeam(ctx, org.ID, noObjects)
		require.NoError(t, err)
		assert.False(t, found)
		done, err := purges.PurgeOrganization(ctx, org.ID)
		require.NoError(t, err)
		assert.False(t, done)
	}

	_, err := repo.ChangeLifecycle(ctx, org.ID, setLifecycle(models.OrganizationStatusSuspended, &past))
	require.NoError(t, err)
	due, err := purges.ListOrganizationsDueForPurge(ctx)
	require.NoError(t, err)
	assert.Equal(t, []models.PurgeDueOrganization{{ID: org.ID, Name: "Acme", Slug: "acme"}}, due)
	storageDown := errors.New("storage down")
	found, err := purges.PurgeNextTeam(ctx, org.ID, func([]string) error { return storageDown })
	require.ErrorIs(t, err, storageDown)
	assert.False(t, found)
	_, err = purges.PurgeOrganization(ctx, org.ID)
	require.Error(t, err, "the team is still there")

	var keys []string
	found, err = purges.PurgeNextTeam(ctx, org.ID, func(k []string) error { keys = k; return nil })
	require.NoError(t, err)
	assert.True(t, found)
	assert.Equal(t, []string{"key"}, keys)
	found, err = purges.PurgeNextTeam(ctx, org.ID, noObjects)
	require.NoError(t, err)
	assert.False(t, found)
	done, err := purges.PurgeOrganization(ctx, org.ID)
	require.NoError(t, err)
	assert.True(t, done)
	user, err := NewUserRepository(integrationDB).GetByID(ctx, ann)
	require.NoError(t, err, "accounts stay")
	assert.Nil(t, user.LastOrganizationID)

	acquired, release, err := purges.TryOrganizationPurgeLock(ctx)
	require.NoError(t, err)
	assert.True(t, acquired)
	second, _, err := purges.TryOrganizationPurgeLock(ctx)
	require.NoError(t, err)
	assert.False(t, second)
	require.NoError(t, release())
}
