package authz

import "github.com/vibexp/vibexp/internal/models"

// RoleManager is what an organization owner or admin is to a team they are not a
// member of (epic #1726). It is resolved per request and never stored: no
// team_members row has it, and it cannot be assigned.
//
// It is a column of the matrix rather than a rule beside it, so everything that
// asks what a role may do covers it too.
const RoleManager models.TeamMemberRole = "manager"

// rolePermissions IS the permission matrix from epic #220 — a literal
// transcription of the PRD table. Every grant is listed explicitly; a role
// holds exactly the permissions named under it and nothing else.
//
// Read a column of the PRD table by reading one entry here. Deliberate
// omissions worth noting, because they are policy rather than oversight:
//
//   - Admin has neither TeamDelete nor OwnershipTransfer: those stay owner-only.
//   - Member has no project permissions at all: projects are read-only
//     containers for members (epic #220 decision D2, a breaking change).
//   - Member has ResourceUpdateAny — any member may update any resource,
//     including agents carrying encrypted credentials (decision D1).
//   - Member has ResourceDeleteOwn but not ResourceDeleteAny, and no
//     FeedItemDeleteAny: members delete only what they authored.
//   - Member has no ResourceUnlockAny: a member releases only the locks they
//     took themselves (the locker may always unlock their own, which needs no
//     permission); releasing someone else's lock stays with owner and admin.
//   - Member has no TeamSettingsUpdate: changing team-level configuration
//     (e.g. search ranking) affects everyone in the team, so it stays with
//     owner and admin.
//   - Manager holds only permissions on the team itself, never one on projects,
//     resources or feeds: managing a team does not include its content. It has
//     no OwnershipTransfer, which stays with the team's owner.
//
// Viewing the team, its members and its stats is not represented here: it
// carries no role dimension (every member may view), and tenancy is enforced
// by teamValidationMiddleware.
var rolePermissions = map[models.TeamMemberRole]map[Permission]bool{
	models.TeamMemberRoleOwner: {
		TeamUpdate:         true,
		TeamDelete:         true,
		OwnershipTransfer:  true,
		TeamSettingsUpdate: true,
		MemberAdd:          true,
		MemberInvite:       true,
		MemberRemove:       true,
		MemberRoleUpdate:   true,
		ProjectCreate:      true,
		ProjectUpdate:      true,
		ProjectDelete:      true,
		ResourceCreate:     true,
		ResourceUpdateAny:  true,
		ResourceDeleteOwn:  true,
		ResourceDeleteAny:  true,
		ResourceUnlockAny:  true,
		FeedItemDeleteAny:  true,
	},
	models.TeamMemberRoleAdmin: {
		TeamUpdate:         true,
		TeamSettingsUpdate: true,
		MemberAdd:          true,
		MemberInvite:       true,
		MemberRemove:       true,
		MemberRoleUpdate:   true,
		ProjectCreate:      true,
		ProjectUpdate:      true,
		ProjectDelete:      true,
		ResourceCreate:     true,
		ResourceUpdateAny:  true,
		ResourceDeleteOwn:  true,
		ResourceDeleteAny:  true,
		ResourceUnlockAny:  true,
		FeedItemDeleteAny:  true,
	},
	models.TeamMemberRoleMember: {
		ResourceCreate:    true,
		ResourceUpdateAny: true,
		ResourceDeleteOwn: true,
	},
	RoleManager: {
		TeamUpdate:         true,
		TeamDelete:         true,
		TeamSettingsUpdate: true,
		MemberAdd:          true,
		MemberInvite:       true,
		MemberRemove:       true,
		MemberRoleUpdate:   true,
	},
}

// Allowed reports whether role may perform perm.
//
// An unknown or empty role holds no permissions, so Allowed fails closed.
func Allowed(role models.TeamMemberRole, perm Permission) bool {
	return rolePermissions[role][perm]
}

// RolePermissions returns every permission granted to role, in the declaration
// order of All. The result is always non-nil — an unknown role yields an empty
// slice — so callers may serialize it directly as a JSON array.
func RolePermissions(role models.TeamMemberRole) []Permission {
	granted := rolePermissions[role]
	out := make([]Permission, 0, len(granted))
	for _, perm := range all {
		if granted[perm] {
			out = append(out, perm)
		}
	}
	return out
}

// RolePermissionStrings returns RolePermissions rendered as the wire strings
// published in the team `permissions` API field (#224), in the same order.
// Like RolePermissions the result is always non-nil, so it serializes as an
// empty JSON array rather than null.
func RolePermissionStrings(role models.TeamMemberRole) []string {
	perms := RolePermissions(role)
	out := make([]string, 0, len(perms))
	for _, perm := range perms {
		out = append(out, perm.String())
	}
	return out
}
