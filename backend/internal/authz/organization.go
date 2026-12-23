package authz

import "github.com/vibexp/vibexp/internal/models"

// OrganizationPermission identifies a single action an organization member may
// attempt on the organization itself. It is a type of its own so that a team
// check can never be asked about an organization permission, or the reverse.
//
// Like Permission, the string values are published to clients (the
// `permissions` array of organization payloads), so renaming one is a breaking
// API change.
type OrganizationPermission string

const (
	// OrganizationUpdate covers changing the organization's name and slug.
	OrganizationUpdate OrganizationPermission = "org.update"
	// OrganizationSettingsUpdate covers changing organization-level configuration.
	OrganizationSettingsUpdate OrganizationPermission = "org.settings.update"
	// OrganizationAuditRead covers reading the organization's audit log.
	OrganizationAuditRead OrganizationPermission = "org.audit.read"

	// OrganizationMemberInvite covers inviting people to the organization.
	OrganizationMemberInvite OrganizationPermission = "org.member.invite"
	// OrganizationMemberRemove covers removing people from the organization.
	OrganizationMemberRemove OrganizationPermission = "org.member.remove"
	// OrganizationMemberRoleUpdate covers changing a member's organization role.
	// That only an owner may change another owner is a rule about the target, not
	// the action, and is enforced by the service that changes the role.
	OrganizationMemberRoleUpdate OrganizationPermission = "org.member.role.update"

	// OrganizationTeamCreate covers creating a team in the organization.
	OrganizationTeamCreate OrganizationPermission = "org.team.create"
	// OrganizationTeamManage covers managing any team of the organization. It
	// never covers reading a team's content, nor private workspaces.
	OrganizationTeamManage OrganizationPermission = "org.team.manage"

	// OrganizationTransfer covers transferring ownership of the organization.
	OrganizationTransfer OrganizationPermission = "org.transfer"
)

// allOrganization lists every organization permission in declaration order,
// which is the order OrganizationRolePermissions reports grants in.
var allOrganization = []OrganizationPermission{
	OrganizationUpdate,
	OrganizationSettingsUpdate,
	OrganizationAuditRead,
	OrganizationMemberInvite,
	OrganizationMemberRemove,
	OrganizationMemberRoleUpdate,
	OrganizationTeamCreate,
	OrganizationTeamManage,
	OrganizationTransfer,
}

// organizationRolePermissions IS the organization permission matrix (epic
// #1726). As in rolePermissions, every grant is listed explicitly. Deliberate
// omissions:
//
//   - Admin has no OrganizationTransfer: that stays owner-only.
//   - Member has no permission at all. What every member may do, such as
//     seeing the organization, is membership rather than a permission.
var organizationRolePermissions = map[models.OrganizationRole]map[OrganizationPermission]bool{
	models.OrganizationRoleOwner: {
		OrganizationUpdate:           true,
		OrganizationSettingsUpdate:   true,
		OrganizationAuditRead:        true,
		OrganizationMemberInvite:     true,
		OrganizationMemberRemove:     true,
		OrganizationMemberRoleUpdate: true,
		OrganizationTeamCreate:       true,
		OrganizationTeamManage:       true,
		OrganizationTransfer:         true,
	},
	models.OrganizationRoleAdmin: {
		OrganizationUpdate:           true,
		OrganizationSettingsUpdate:   true,
		OrganizationAuditRead:        true,
		OrganizationMemberInvite:     true,
		OrganizationMemberRemove:     true,
		OrganizationMemberRoleUpdate: true,
		OrganizationTeamCreate:       true,
		OrganizationTeamManage:       true,
	},
	models.OrganizationRoleMember: {},
}

// AllOrganization returns every known organization permission, in declaration
// order.
func AllOrganization() []OrganizationPermission {
	out := make([]OrganizationPermission, len(allOrganization))
	copy(out, allOrganization)
	return out
}

// OrganizationAllowed reports whether role may perform perm. An unknown or
// empty role holds no permissions, so it fails closed.
func OrganizationAllowed(role models.OrganizationRole, perm OrganizationPermission) bool {
	return organizationRolePermissions[role][perm]
}

// OrganizationRolePermissions returns every permission granted to role, in
// declaration order. The result is never nil, so it serializes as an empty
// JSON array for a role that grants nothing.
func OrganizationRolePermissions(role models.OrganizationRole) []OrganizationPermission {
	granted := organizationRolePermissions[role]
	out := make([]OrganizationPermission, 0, len(granted))
	for _, perm := range allOrganization {
		if granted[perm] {
			out = append(out, perm)
		}
	}
	return out
}

// OrganizationRolePermissionStrings returns OrganizationRolePermissions as the
// published wire strings, in the same order and never nil.
func OrganizationRolePermissionStrings(role models.OrganizationRole) []string {
	perms := OrganizationRolePermissions(role)
	out := make([]string, 0, len(perms))
	for _, perm := range perms {
		out = append(out, perm.String())
	}
	return out
}

// String returns the wire representation of the permission.
func (p OrganizationPermission) String() string {
	return string(p)
}
