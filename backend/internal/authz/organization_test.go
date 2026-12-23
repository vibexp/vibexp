package authz

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/vibexp/vibexp/internal/models"
)

// organizationMatrixSpec is the organization permission matrix of epic #1726,
// cell for cell. Changing who may do what changes one bool here and one in
// organization.go.
var organizationMatrixSpec = []struct {
	perm   OrganizationPermission
	wire   string
	owner  bool
	admin  bool
	member bool
}{
	// Permission                    Wire string               Owner Admin Member
	{OrganizationUpdate, "org.update", true, true, false},
	{OrganizationSettingsUpdate, "org.settings.update", true, true, false},
	{OrganizationAuditRead, "org.audit.read", true, true, false},
	{OrganizationMemberInvite, "org.member.invite", true, true, false},
	{OrganizationMemberRemove, "org.member.remove", true, true, false},
	{OrganizationMemberRoleUpdate, "org.member.role.update", true, true, false},
	{OrganizationTeamCreate, "org.team.create", true, true, false},
	{OrganizationTeamManage, "org.team.manage", true, true, false},
	{OrganizationTransfer, "org.transfer", true, false, false},
}

func TestOrganizationAllowed_MatchesMatrix(t *testing.T) {
	for _, tc := range organizationMatrixSpec {
		t.Run(tc.wire, func(t *testing.T) {
			assert.Equal(t, tc.wire, tc.perm.String())
			assert.Equal(t, tc.owner, OrganizationAllowed(models.OrganizationRoleOwner, tc.perm), "owner")
			assert.Equal(t, tc.admin, OrganizationAllowed(models.OrganizationRoleAdmin, tc.perm), "admin")
			assert.Equal(t, tc.member, OrganizationAllowed(models.OrganizationRoleMember, tc.perm), "member")
		})
	}
}

// TestOrganizationMatrixSpec_CoversEveryPermission fails when a permission is
// added without being transcribed above, and pins the published order.
func TestOrganizationMatrixSpec_CoversEveryPermission(t *testing.T) {
	documented := make([]OrganizationPermission, 0, len(organizationMatrixSpec))
	for _, tc := range organizationMatrixSpec {
		documented = append(documented, tc.perm)
	}
	assert.Equal(t, documented, AllOrganization())
}

// TestOrganizationMatrix_GrantsOnlyKnownPermissions fails when a role is added
// to the matrix, or is granted a permission that AllOrganization does not list.
// Such a grant would pass a check without being published to the client.
func TestOrganizationMatrix_GrantsOnlyKnownPermissions(t *testing.T) {
	require.Len(t, organizationRolePermissions, 3, "a role was added without a column in the spec above")
	for role, granted := range organizationRolePermissions {
		for perm := range granted {
			assert.Contains(t, AllOrganization(), perm, "role %q", role)
		}
	}
}

func TestOrganizationRolePermissions_MatchMatrixInOrder(t *testing.T) {
	var owner, admin, member []string
	for _, tc := range organizationMatrixSpec {
		if tc.owner {
			owner = append(owner, tc.wire)
		}
		if tc.admin {
			admin = append(admin, tc.wire)
		}
		if tc.member {
			member = append(member, tc.wire)
		}
	}
	require.Empty(t, member, "a plain member holds no organization permission")

	assert.Equal(t, owner, OrganizationRolePermissionStrings(models.OrganizationRoleOwner))
	assert.Equal(t, admin, OrganizationRolePermissionStrings(models.OrganizationRoleAdmin))
	assert.Equal(t, []string{}, OrganizationRolePermissionStrings(models.OrganizationRoleMember), "empty, never nil")
}

func TestOrganizationAllowed_UnknownRoleFailsClosed(t *testing.T) {
	for _, role := range []models.OrganizationRole{"", "root", "Owner", "OWNER"} {
		t.Run(string(role), func(t *testing.T) {
			for _, perm := range AllOrganization() {
				assert.False(t, OrganizationAllowed(role, perm), "role %q must not hold %q", role, perm)
			}
			assert.Equal(t, []string{}, OrganizationRolePermissionStrings(role), "empty, never nil")
		})
	}
}

func TestAllOrganization_IsACopy(t *testing.T) {
	AllOrganization()[0] = "mutated"

	assert.NotContains(t, AllOrganization(), OrganizationPermission("mutated"))
}
