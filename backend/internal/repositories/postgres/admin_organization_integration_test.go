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

func newOrganizationDraft(name, slug, inviterID string) (*models.Organization, *models.OrganizationInvitation) {
	return &models.Organization{Name: name, Slug: slug, CreatedBy: &inviterID},
		&models.OrganizationInvitation{
			InviterID: inviterID, InviteeEmail: "owner@example.com", Role: models.OrganizationRoleOwner,
			Token: uuid.NewString(), ExpiresAt: time.Now().Add(time.Hour),
		}
}

// dropOrganizationsAfter removes the organizations the test creates: the
// others of this package expect only the default one.
func dropOrganizationsAfter(t *testing.T) {
	t.Helper()
	resetIntegrationTables(t)
	mustExec(t, `DELETE FROM organizations WHERE NOT is_default`)
	t.Cleanup(func() {
		resetIntegrationTables(t)
		mustExec(t, `DELETE FROM organizations WHERE NOT is_default`)
	})
}

func TestIntegrationAdminOrganization_Create(t *testing.T) {
	dropOrganizationsAfter(t)
	ctx := context.Background()
	repo := NewAdminOrganizationRepository(integrationDB)
	admin := createOrgTestUser(t, "admin").ID

	org, invitation := newOrganizationDraft("Acme", "acme", admin)
	require.NoError(t, repo.Create(ctx, org, invitation))

	stored, err := NewOrganizationRepository(integrationDB).GetByID(ctx, org.ID)
	require.NoError(t, err)
	assert.Equal(t, org, stored)
	assert.Equal(t, models.OrganizationStatusActive, org.Status)
	assert.False(t, org.IsDefault)
	assert.JSONEq(t, `{}`, string(org.AllowTeamOverrides), "teams may override nothing")
	assert.Equal(t, &admin, org.CreatedBy)

	got, err := repo.Get(ctx, org.ID)
	require.NoError(t, err)
	assert.Empty(t, got.Owners)
	assert.Zero(t, got.Usage, "whoever creates it is not a member")
	require.Len(t, got.PendingOwnerInvitations, 1)
	assert.Equal(t, "owner@example.com", got.PendingOwnerInvitations[0].Email)
	assert.WithinDuration(t, invitation.ExpiresAt, got.PendingOwnerInvitations[0].ExpiresAt, time.Second)

	// The owner's account is an ordinary member of the default organization.
	owner := createOrgTestUser(t, "owner")
	invitations := NewOrganizationInvitationRepository(integrationDB)
	usable, err := invitations.GetUsableByToken(ctx, invitation.Token)
	require.NoError(t, err)
	_, err = invitations.Accept(ctx, usable, owner.ID, testWorkspace)
	require.NoError(t, err)
	got, err = repo.Get(ctx, org.ID)
	require.NoError(t, err)
	assert.Equal(t, []models.AdminOrganizationOwner{{UserID: owner.ID, Email: owner.Email, Name: owner.Name}}, got.Owners)
	assert.EqualValues(t, 1, got.Usage.Members)
	assert.Empty(t, got.PendingOwnerInvitations, "answered")

	again, second := newOrganizationDraft("Other", "acme", admin)
	require.ErrorIs(t, repo.Create(ctx, again, second), repositories.ErrOrganizationSlugTaken)
	broken, unknownInviter := newOrganizationDraft("Broken", "broken", uuid.NewString())
	require.Error(t, repo.Create(ctx, broken, unknownInviter))
	_, total, err := repo.List(ctx, 10, 0)
	require.NoError(t, err)
	assert.Equal(t, 2, total, "without its invitation the organization is not created either")
}

func TestIntegrationAdminOrganization_ListCountsEachOrganizationAlone(t *testing.T) {
	dropOrganizationsAfter(t)
	ctx := context.Background()
	repo := NewAdminOrganizationRepository(integrationDB)
	owner, member, removed := createOrgTestUser(t, "ann").ID, createOrgTestUser(t, "ben").ID, createOrgTestUser(t, "cy").ID
	zeta, invitation := newOrganizationDraft("Zeta", "zeta", owner)
	require.NoError(t, repo.Create(ctx, zeta, invitation))
	acme, invitation := newOrganizationDraft("Acme", "acme", owner)
	require.NoError(t, repo.Create(ctx, acme, invitation))
	mustExec(t, `INSERT INTO organization_members (organization_id, user_id, role, removed_at) VALUES
		($1, $2, 'owner', NULL), ($1, $3, 'member', NULL), ($1, $4, 'owner', now())`, acme.ID, owner, member, removed)
	// Next to the pending owner invitation of its creation: one that expired,
	// and two that do not belong in the list.
	mustExec(t, `INSERT INTO organization_invitations
		(organization_id, inviter_id, invitee_email, role, token, status, expires_at, created_at) VALUES
		($1, $2, 'late@example.com', 'owner', 'a', 'pending', now() - interval '1 day', now() - interval '8 days'),
		($1, $2, 'gone@example.com', 'owner', 'b', 'revoked', now() + interval '1 day', now()),
		($1, $2, 'admin@example.com', 'admin', 'c', 'pending', now() + interval '1 day', now())`, acme.ID, owner)
	newTeam := func(slug string, personal bool) string {
		team := &models.Team{
			OrganizationID: acme.ID, OwnerID: owner, Name: slug, Slug: slug, IsPersonal: personal,
			CreatedAt: time.Now(), UpdatedAt: time.Now(),
		}
		require.NoError(t, NewTeamRepository(integrationDB).Create(ctx, team))
		return team.ID
	}
	shared, private := newTeam("shared", false), newTeam("private", true)
	// Shared gets every resource type once, but three prompts and two feed items.
	seedAdminTeamListResources(t, shared, private, owner, owner)
	mustExec(t, `UPDATE attachments SET size_bytes = 700 WHERE team_id = $1`, shared)
	mustExec(t, `INSERT INTO attachments
		(team_id, owner_type, owner_id, file_name, content_type, size_bytes, gcs_object_key)
		VALUES ($1, 'artifact', $2, 'f', 'text/plain', 55, 'key')`, private, uuid.NewString())

	list, total, err := repo.List(ctx, 10, 0)

	require.NoError(t, err)
	assert.Equal(t, 3, total)
	require.Len(t, list, 3)
	assert.True(t, list[0].IsDefault)
	assert.Equal(t, models.AdminOrganizationUsage{Members: 3}, list[0].Usage)
	assert.Equal(t, "Acme", list[1].Name)
	require.Len(t, list[1].Owners, 1, "a removed owner is not one")
	assert.Equal(t, owner, list[1].Owners[0].UserID)
	assert.Equal(t, models.AdminOrganizationUsage{
		// 12 in the shared team, a prompt and an attachment in the private one.
		Members: 2, Teams: 1, Projects: 3, Resources: 14, AttachmentBytes: 755,
	}, list[1].Usage)
	assert.Empty(t, list[0].PendingOwnerInvitations)
	require.Len(t, list[1].PendingOwnerInvitations, 2)
	assert.Equal(t, "late@example.com", list[1].PendingOwnerInvitations[0].Email)
	assert.True(t, list[1].PendingOwnerInvitations[0].ExpiresAt.Before(time.Now()))
	assert.Equal(t, "owner@example.com", list[1].PendingOwnerInvitations[1].Email)
	assert.Len(t, list[2].PendingOwnerInvitations, 1)
	assert.Equal(t, "Zeta", list[2].Name)
	assert.Zero(t, list[2].Usage)

	page, total, err := repo.List(ctx, 1, 2)
	require.NoError(t, err)
	assert.Equal(t, 3, total)
	require.Len(t, page, 1)
	assert.Equal(t, "Zeta", page[0].Name)
	beyond, _, err := repo.List(ctx, 10, 10)
	require.NoError(t, err)
	assert.Equal(t, []models.AdminOrganization{}, beyond)
}

func TestIntegrationAdminOrganization_Rename(t *testing.T) {
	dropOrganizationsAfter(t)
	ctx := context.Background()
	repo := NewAdminOrganizationRepository(integrationDB)
	org, invitation := newOrganizationDraft("Acme", "acme", createOrgTestUser(t, "admin").ID)
	require.NoError(t, repo.Create(ctx, org, invitation))

	old, err := repo.Rename(ctx, org.ID, "Acme Corp")

	require.NoError(t, err)
	assert.Equal(t, "Acme", old)
	got, err := repo.Get(ctx, org.ID)
	require.NoError(t, err)
	assert.Equal(t, "Acme Corp", got.Name)
	assert.Equal(t, "acme", got.Slug)
	assert.True(t, got.UpdatedAt.After(org.UpdatedAt))
	_, err = repo.Rename(ctx, uuid.NewString(), "X")
	require.ErrorIs(t, err, repositories.ErrOrganizationNotFound)
	_, err = repo.Get(ctx, uuid.NewString())
	require.ErrorIs(t, err, repositories.ErrOrganizationNotFound)
}
