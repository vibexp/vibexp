package services

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/vibexp/vibexp/internal/logging/logtest"
	"github.com/vibexp/vibexp/internal/models"
	"github.com/vibexp/vibexp/internal/repositories"
	"github.com/vibexp/vibexp/internal/services/audit"
)

// fakeOrgRoles is an in-memory default organization. A user absent from roles
// is not a member.
type fakeOrgRoles struct {
	repositories.OrganizationRepository
	roles    map[string]models.OrganizationRole
	assigned map[string]bool
	count    int
	err      error
}

func newFakeOrgRoles(userIDs ...string) *fakeOrgRoles {
	f := &fakeOrgRoles{roles: map[string]models.OrganizationRole{}, assigned: map[string]bool{}, count: 1}
	for _, id := range userIDs {
		f.roles[id] = models.OrganizationRoleMember
	}
	return f
}

func (f *fakeOrgRoles) GetDefault(context.Context) (*models.Organization, error) {
	return &models.Organization{ID: testOrganizationID, IsDefault: true}, f.err
}

func (f *fakeOrgRoles) Count(context.Context) (int, error) { return f.count, nil }

func (f *fakeOrgRoles) ListMembers(context.Context, string) ([]models.OrganizationMember, error) {
	var members []models.OrganizationMember
	for id, role := range f.roles {
		members = append(members, models.OrganizationMember{UserID: id, Role: role})
	}
	return members, nil
}

func (f *fakeOrgRoles) AssignOwnersOnce(
	_ context.Context, organizationID string, userIDs []string,
) ([]models.OrganizationRoleChange, error) {
	var changes []models.OrganizationRoleChange
	for _, id := range userIDs {
		role, member := f.roles[id]
		if !member || f.assigned[id] {
			continue
		}
		f.assigned[id], f.roles[id] = true, models.OrganizationRoleOwner
		changes = append(changes, models.OrganizationRoleChange{
			OrganizationID: organizationID, UserID: id, OldRole: role, NewRole: models.OrganizationRoleOwner,
		})
	}
	return changes, nil
}

func (f *fakeOrgRoles) PromoteMemberToAdmin(
	_ context.Context, organizationID, userID string,
) (*models.OrganizationRoleChange, error) {
	role, member := f.roles[userID]
	if !member {
		return nil, repositories.ErrOrganizationMemberNotFound
	}
	change := &models.OrganizationRoleChange{
		OrganizationID: organizationID, UserID: userID, OldRole: role, NewRole: role,
	}
	if role == models.OrganizationRoleMember {
		change.NewRole = models.OrganizationRoleAdmin
		f.roles[userID] = change.NewRole
	}
	return change, nil
}

type orgRolesFixture struct {
	*providerAdminFixture
	orgs  *fakeOrgRoles
	roles *OrganizationRoleService
	audit *auditEvents
	logs  *logtest.Recorder
}

// newOrgRolesFixture has every fixture user in the default organization, with
// the DB grants given.
func newOrgRolesFixture(t *testing.T, grantedIDs ...string) *orgRolesFixture {
	t.Helper()
	logger, logs := logtest.New()
	f := &orgRolesFixture{
		providerAdminFixture: newProviderAdminFixture(t, grantedIDs...),
		orgs: newFakeOrgRoles(
			iaRootID, iaRoot2ID, iaUnverifiedRootID, iaDBAdminID, iaPlainID, iaSuspendedID),
		audit: &auditEvents{},
		logs:  logs,
	}
	f.roles = NewOrganizationRoleService(f.orgs, f.audit, logger)
	WithOrganizationRoles(f.roles)(f.svc)
	return f
}

// rootUsers answers the lookup by email the boot step does for root admins.
type rootUsers struct{ *fakeInstanceAdminUsers }

func (u rootUsers) GetByEmail(_ context.Context, email string) (*models.User, error) {
	for _, user := range u.users {
		if models.NormalizeEmail(user.Email) == email {
			return user, u.err
		}
	}
	return nil, repositories.ErrUserNotFound
}

type listedGrants struct{ *fakeInstanceAdminGrants }

func (g listedGrants) List(context.Context) ([]*models.InstanceAdminGrant, error) {
	var out []*models.InstanceAdminGrant
	for id := range g.granted {
		out = append(out, &models.InstanceAdminGrant{UserID: id})
	}
	return out, g.err
}

func (f *orgRolesFixture) boot() {
	f.roles.SeedDefaultOrganizationOwners(context.Background(), InstanceAdminSources{
		Admins: f.svc, Users: rootUsers{f.users}, Grants: listedGrants{f.grants},
		ProviderAdmins: f.store.ProviderAdmins(),
	})
}

// changes returns "user: old>new (trigger, actor type)" per audited change.
func (f *orgRolesFixture) changes(t *testing.T) []string {
	t.Helper()
	out := []string{}
	for _, e := range f.audit.got {
		require.Equal(t, models.AuditOpOrganizationMemberRoleChanged, e.Operation)
		require.Equal(t, testOrganizationID, e.OrganizationID)
		require.NotContains(t, e.Metadata, "organization_id")
		actor := string(e.Actor.Type)
		if e.Actor.UserID != nil {
			actor = *e.Actor.UserID
		}
		out = append(out, e.ResourceID+": "+e.Metadata["old_role"].(string)+">"+e.Metadata["new_role"].(string)+
			" ("+e.Metadata["trigger"].(string)+", "+actor+")")
	}
	f.audit.got = nil
	return out
}

func TestOrganizationRoles_BootMakesEveryInstanceAdminAnOwnerOnce(t *testing.T) {
	f := newOrgRolesFixture(t, iaDBAdminID, iaSuspendedID, "deleted-id")
	_, err := f.store.ProviderAdmins().Upsert(context.Background(), iaPlainID, f.provider.ID, "admins")
	require.NoError(t, err)

	f.boot()
	assert.ElementsMatch(t, []string{
		iaRootID + ": member>owner (boot, system)",
		iaDBAdminID + ": member>owner (boot, system)",
		iaPlainID + ": member>owner (boot, system)",
	}, f.changes(t), "root, granted and provider-sourced admins; not the suspended one")
	assert.Equal(t, models.OrganizationRoleMember, f.orgs.roles[iaSuspendedID])

	f.orgs.roles[iaDBAdminID] = models.OrganizationRoleMember
	f.boot()
	assert.Empty(t, f.changes(t))
	for id := range f.orgs.roles {
		f.orgs.roles[id] = models.OrganizationRoleMember
	}
	f.boot()
	assert.Empty(t, f.changes(t), "not even when no owner is left")
}

func TestOrganizationRoles_BootSkipsAnOrganizationWithAnOwner(t *testing.T) {
	f := newOrgRolesFixture(t, iaDBAdminID)
	f.orgs.roles[iaPlainID] = models.OrganizationRoleOwner
	f.boot()
	assert.Empty(t, f.changes(t))
	assert.Equal(t, models.OrganizationRoleMember, f.orgs.roles[iaDBAdminID])
}

func TestOrganizationRoles_BootAssignsNobodyWhenASourceFails(t *testing.T) {
	f := newOrgRolesFixture(t, iaDBAdminID)
	f.grants.err = errors.New("db down")
	f.boot()
	assert.Empty(t, f.changes(t))
	assert.Equal(t, models.OrganizationRoleMember, f.orgs.roles[iaRootID])
	assert.NotEmpty(t, f.logs.Entries())

	f.grants.err = nil
	f.boot()
	assert.Len(t, f.changes(t), 2, "the next boot does it")
}

func TestOrganizationRoles_RootAdminAccountBecomesOwnerOnce(t *testing.T) {
	f := newOrgRolesFixture(t)
	root := f.user(iaRootID)
	f.roles.AssignRootAdminOwner(context.Background(), root)
	assert.Equal(t, []string{iaRootID + ": member>owner (root_admin_account, system)"}, f.changes(t))

	f.orgs.roles[iaRootID] = models.OrganizationRoleAdmin
	f.roles.AssignRootAdminOwner(context.Background(), root)
	assert.Empty(t, f.changes(t))
	assert.Equal(t, models.OrganizationRoleAdmin, f.orgs.roles[iaRootID], "a demotion stands")
}

// With a second organization, a root admin's account that signs in gets no role
// in any of them (#1783): the root admin of the instance is not thereby an
// owner of the default organization.
func TestOrganizationRoles_RootAdminAccountGetsNoRoleWithSeveralOrganizations(t *testing.T) {
	f := newOrgRolesFixture(t)
	f.orgs.count = 2

	f.roles.AssignRootAdminOwner(context.Background(), f.user(iaRootID))

	assert.Empty(t, f.changes(t))
	assert.Equal(t, models.OrganizationRoleMember, f.orgs.roles[iaRootID])
	assert.False(t, f.orgs.assigned[iaRootID], "and it is not marked as assigned: nothing was")
}

func TestOrganizationRoles_BecomingInstanceAdminMakesAnOrganizationAdmin(t *testing.T) {
	ctx := context.Background()

	t.Run("manual grant", func(t *testing.T) {
		f := newOrgRolesFixture(t)
		_, err := f.svc.GrantInstanceAdmin(ctx, iaRootID, iaPlainID)
		require.NoError(t, err)
		assert.Equal(t, []string{iaPlainID + ": member>admin (instance_admin_granted, " + iaRootID + ")"}, f.changes(t))
		_, err = f.svc.GrantInstanceAdmin(ctx, iaRootID, iaPlainID)
		require.NoError(t, err)
		assert.Empty(t, f.changes(t), "a repeated grant changes nothing")
	})
	t.Run("provider role mapping", func(t *testing.T) {
		f := newOrgRolesFixture(t)
		f.promote(t, iaPlainID)
		assert.Equal(t, []string{iaPlainID + ": member>admin (instance_admin_granted, " + iaPlainID + ")"}, f.changes(t))
	})
	t.Run("provider role mapping of someone who already is an instance admin", func(t *testing.T) {
		f := newOrgRolesFixture(t, iaDBAdminID)
		f.promote(t, iaRootID)
		f.promote(t, iaDBAdminID)
		f.promote(t, iaPlainID)
		f.changes(t)
		f.orgs.roles[iaPlainID] = models.OrganizationRoleMember
		f.provider = f.addProvider(t, "second", true)
		f.promote(t, iaPlainID)
		assert.Empty(t, f.changes(t))
		for _, id := range []string{iaRootID, iaDBAdminID, iaPlainID} {
			assert.Equal(t, models.OrganizationRoleMember, f.orgs.roles[id], id)
		}
	})
	t.Run("an owner stays an owner", func(t *testing.T) {
		f := newOrgRolesFixture(t)
		f.orgs.roles[iaPlainID] = models.OrganizationRoleOwner
		_, err := f.svc.GrantInstanceAdmin(ctx, iaRootID, iaPlainID)
		require.NoError(t, err)
		assert.Empty(t, f.changes(t))
		assert.Equal(t, models.OrganizationRoleOwner, f.orgs.roles[iaPlainID])
	})
	t.Run("several organizations", func(t *testing.T) {
		f := newOrgRolesFixture(t)
		f.orgs.count = 2
		_, err := f.svc.GrantInstanceAdmin(ctx, iaRootID, iaPlainID)
		require.NoError(t, err)
		assert.Empty(t, f.changes(t))
		assert.Equal(t, models.OrganizationRoleMember, f.orgs.roles[iaPlainID])
	})
	t.Run("several organizations, provider role mapping", func(t *testing.T) {
		f := newOrgRolesFixture(t)
		f.orgs.count = 2
		f.promote(t, iaPlainID)
		assert.Empty(t, f.changes(t))
		assert.Equal(t, models.OrganizationRoleMember, f.orgs.roles[iaPlainID])
	})
	t.Run("a failure does not fail the grant", func(t *testing.T) {
		f := newOrgRolesFixture(t)
		delete(f.orgs.roles, iaPlainID)
		granted, err := f.svc.GrantInstanceAdmin(ctx, iaRootID, iaPlainID)
		require.NoError(t, err)
		assert.True(t, granted)
		assert.NotEmpty(t, f.logs.Entries())
	})
}

func TestRootAdminPassword_AccountBecomesOrganizationOwner(t *testing.T) {
	orgs := newFakeOrgRoles(rootPwUserID)
	events := &auditEvents{}
	logger, _ := logtest.New()
	f := newRootPwFixture(t, true)
	f.svc.deps.Organizations = NewOrganizationRoleService(orgs, events, logger)
	verified := time.Now()
	user := &models.User{
		ID: rootPwUserID, Email: rootPwEmail, Status: models.UserStatusActive, EmailVerifiedAt: &verified,
	}
	f.existing(user, false)
	f.users.On("BumpSessionEpoch", context.Background(), rootPwUserID).Return(int64(1), nil)

	_, err := f.svc.Set(context.Background(), rootPwEmail, rootPwPhrase, false)
	require.NoError(t, err)
	assert.Equal(t, models.OrganizationRoleOwner, orgs.roles[rootPwUserID])
	assert.Len(t, events.got, 1)
}

func TestOrganizationRoles_NilServiceDoesNothing(t *testing.T) {
	var s *OrganizationRoleService
	s.SeedDefaultOrganizationOwners(context.Background(), InstanceAdminSources{})
	s.AssignRootAdminOwner(context.Background(), &models.User{ID: "u"})
	s.PromoteInstanceAdmin(context.Background(), "u", &audit.Actor{})
}
