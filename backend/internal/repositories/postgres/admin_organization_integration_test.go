//go:build integration

package postgres

import (
	"context"
	"errors"
	"slices"
	"sync"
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

func TestIntegrationAdminOrganization_Update(t *testing.T) {
	dropOrganizationsAfter(t)
	ctx := context.Background()
	repo := NewAdminOrganizationRepository(integrationDB)
	admin := createOrgTestUser(t, "admin").ID
	org, invitation := newOrganizationDraft("Acme", "acme", admin)
	require.NoError(t, repo.Create(ctx, org, invitation))
	other, otherInvitation := newOrganizationDraft("Other", "other", admin)
	require.NoError(t, repo.Create(ctx, other, otherInvitation))
	name, slug := "Acme Corp", "acme-corp"

	old, err := repo.Update(ctx, org.ID, &name, nil)
	require.NoError(t, err)
	assert.Equal(t, models.OrganizationIdentity{Name: "Acme", Slug: "acme"}, old)

	old, err = repo.Update(ctx, org.ID, nil, &slug)
	require.NoError(t, err)
	assert.Equal(t, models.OrganizationIdentity{Name: "Acme Corp", Slug: "acme"}, old)

	got, err := repo.Get(ctx, org.ID)
	require.NoError(t, err)
	assert.Equal(t, "Acme Corp", got.Name)
	assert.Equal(t, "acme-corp", got.Slug)
	assert.True(t, got.UpdatedAt.After(org.UpdatedAt))

	taken := "other"
	_, err = repo.Update(ctx, org.ID, &name, &taken)
	require.ErrorIs(t, err, repositories.ErrOrganizationSlugTaken)
	got, err = repo.Get(ctx, org.ID)
	require.NoError(t, err)
	assert.Equal(t, "acme-corp", got.Slug, "nothing changed")

	// The default organization's slug can change too.
	defaultOrg, err := NewOrganizationRepository(integrationDB).GetDefault(ctx)
	require.NoError(t, err)
	renamedDefault := "renamed-default"
	old, err = repo.Update(ctx, defaultOrg.ID, nil, &renamedDefault)
	require.NoError(t, err)
	t.Cleanup(func() { mustExec(t, `UPDATE organizations SET slug = $2 WHERE id = $1`, defaultOrg.ID, old.Slug) })
	got, err = repo.Get(ctx, defaultOrg.ID)
	require.NoError(t, err)
	assert.Equal(t, renamedDefault, got.Slug)

	_, err = repo.Update(ctx, uuid.NewString(), &name, nil)
	require.ErrorIs(t, err, repositories.ErrOrganizationNotFound)
	_, err = repo.Get(ctx, uuid.NewString())
	require.ErrorIs(t, err, repositories.ErrOrganizationNotFound)
}

// defaultSwitchFixture is a second organization with an owner, and the default
// organization, which every cleanup puts back.
type defaultSwitchFixture struct {
	repo                *AdminOrganizationRepository
	original, candidate string
}

func newDefaultSwitchFixture(t *testing.T) *defaultSwitchFixture {
	t.Helper()
	dropOrganizationsAfter(t)
	ctx := context.Background()
	original, err := NewOrganizationRepository(integrationDB).GetDefault(ctx)
	require.NoError(t, err)
	// Registered after dropOrganizationsAfter, so it runs first: the cleanup there
	// deletes every organization that is not the default.
	t.Cleanup(func() { restoreDefaultOrganization(t, original.ID) })
	f := &defaultSwitchFixture{original: original.ID}
	f.repo, _ = NewAdminOrganizationRepository(integrationDB).(*AdminOrganizationRepository)
	f.candidate = f.createOrganization(t, "Acme", "acme", true)
	return f
}

func restoreDefaultOrganization(t *testing.T, id string) {
	t.Helper()
	mustExec(t, `UPDATE organizations SET is_default = false WHERE is_default AND id <> $1`, id)
	mustExec(t, `UPDATE organizations SET is_default = true WHERE id = $1`, id)
}

// createOrganization creates an organization and, with withOwner, an active
// owner of it. Without one it has only a pending owner invitation.
func (f *defaultSwitchFixture) createOrganization(t *testing.T, name, slug string, withOwner bool) string {
	t.Helper()
	admin := createOrgTestUser(t, slug+"-admin").ID
	org, invitation := newOrganizationDraft(name, slug, admin)
	require.NoError(t, f.repo.Create(context.Background(), org, invitation))
	if withOwner {
		owner := createOrgTestUser(t, slug+"-owner").ID
		mustExec(t, `INSERT INTO organization_members (organization_id, user_id, role) VALUES ($1, $2, 'owner')`,
			org.ID, owner)
	}
	return org.ID
}

func (f *defaultSwitchFixture) defaults(t *testing.T) []string {
	t.Helper()
	rows, err := integrationDB.QueryContext(context.Background(), `SELECT id FROM organizations WHERE is_default`)
	require.NoError(t, err)
	defer func() { _ = rows.Close() }()
	var ids []string
	for rows.Next() {
		var id string
		require.NoError(t, rows.Scan(&id))
		ids = append(ids, id)
	}
	require.NoError(t, rows.Err())
	return ids
}

// isDefaultFor reads is_default the way suspending and deleting do.
func (f *defaultSwitchFixture) isDefaultFor(t *testing.T, id string) bool {
	t.Helper()
	var isDefault bool
	stop := errors.New("read only")
	_, err := f.repo.ChangeLifecycle(context.Background(), id,
		func(state models.OrganizationLifecycle) (models.OrganizationLifecycle, error) {
			isDefault = state.IsDefault
			return state, stop
		})
	require.ErrorIs(t, err, stop)
	return isDefault
}

func requireOwner(candidate models.OrganizationDefaultCandidate) error {
	if !slices.Contains(candidate.ActiveMemberRoles, models.OrganizationRoleOwner) {
		return errors.New("no owner")
	}
	return nil
}

func TestIntegrationAdminOrganization_SetDefault(t *testing.T) {
	f := newDefaultSwitchFixture(t)
	ctx := context.Background()
	var seen models.OrganizationDefaultCandidate

	previous, err := f.repo.SetDefault(ctx, f.candidate, func(c models.OrganizationDefaultCandidate) error {
		seen = c
		return nil
	})

	require.NoError(t, err)
	assert.Equal(t, f.original, previous)
	assert.Equal(t, "Acme", seen.Name)
	assert.Equal(t, models.OrganizationStatusActive, seen.Status)
	assert.False(t, seen.IsDefault)
	assert.Equal(t, []models.OrganizationRole{models.OrganizationRoleOwner}, seen.ActiveMemberRoles)
	assert.Equal(t, []string{f.candidate}, f.defaults(t))

	// Suspending, deleting and purging go by the column.
	assert.True(t, f.isDefaultFor(t, f.candidate))
	assert.False(t, f.isDefaultFor(t, f.original))

	// The boot seed reads the default and its members: the new one has an owner,
	// so it grants nobody.
	newDefault, err := NewOrganizationRepository(integrationDB).GetDefault(ctx)
	require.NoError(t, err)
	assert.Equal(t, f.candidate, newDefault.ID)
	members, err := NewOrganizationRepository(integrationDB).ListMembers(ctx, f.candidate)
	require.NoError(t, err)
	require.Len(t, members, 1)
	assert.Equal(t, models.OrganizationRoleOwner, members[0].Role)

	// On the default itself nothing changes.
	previous, err = f.repo.SetDefault(ctx, f.candidate, func(c models.OrganizationDefaultCandidate) error {
		assert.True(t, c.IsDefault)
		return nil
	})
	require.NoError(t, err)
	assert.Equal(t, f.candidate, previous)
	assert.Equal(t, []string{f.candidate}, f.defaults(t))
}

func TestIntegrationAdminOrganization_SetDefault_Refused(t *testing.T) {
	f := newDefaultSwitchFixture(t)
	ctx := context.Background()
	ownerless := f.createOrganization(t, "Pending", "pending", false)
	refused := errors.New("refused")

	_, err := f.repo.SetDefault(ctx, ownerless, requireOwner)
	require.EqualError(t, err, "no owner", "a pending owner invitation is no owner")
	_, err = f.repo.SetDefault(ctx, f.candidate, func(models.OrganizationDefaultCandidate) error { return refused })
	require.ErrorIs(t, err, refused)
	_, err = f.repo.SetDefault(ctx, uuid.NewString(), requireOwner)
	require.ErrorIs(t, err, repositories.ErrOrganizationNotFound)

	assert.Equal(t, []string{f.original}, f.defaults(t), "nothing changed")
}

func TestIntegrationAdminOrganization_SetDefault_Concurrent(t *testing.T) {
	f := newDefaultSwitchFixture(t)
	candidates := []string{
		f.candidate,
		f.createOrganization(t, "Beta", "beta", true),
		f.createOrganization(t, "Gamma", "gamma", true),
		f.createOrganization(t, "Delta", "delta", true),
	}

	var wg sync.WaitGroup
	errs := make([]error, len(candidates))
	for i, id := range candidates {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, errs[i] = f.repo.SetDefault(context.Background(), id, requireOwner)
		}()
	}
	wg.Wait()

	for _, err := range errs {
		require.NoError(t, err)
	}
	got := f.defaults(t)
	require.Len(t, got, 1, "exactly one default")
	assert.Contains(t, candidates, got[0])
}
