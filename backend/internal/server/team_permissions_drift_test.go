package server

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/vibexp/vibexp/internal/authz"
	"github.com/vibexp/vibexp/internal/specconformance"
)

// TestTeamPermissionsEnumMatchesAuthzConstants pins the documented
// `Team.permissions` enum to the authz constants that produce it (#224).
//
// The permission strings are published API surface: clients gate their UI on
// them, so the OpenAPI enum IS the contract and `internal/authz` is the only
// thing allowed to define it. Without this gate the two could drift silently —
// a new permission would reach clients undocumented (and untyped in the
// generated client), and a renamed one would break them with a green build.
// Either way the fix is the same: change the constant and the enum together.
//
// It lives here, with the other spec gates, because it needs specconformance
// to read the spec; the matrix's own behavior is asserted in internal/authz.
//
// Order is not asserted: an enum is a set, and the spec listing it in matrix
// declaration order is documentation hygiene rather than contract.
//
// `OrganizationTeam.permissions` (#1832) carries the same strings, so it is
// pinned here too.
func TestTeamPermissionsEnumMatchesAuthzConstants(t *testing.T) {
	all := authz.All()
	constants := make([]string, 0, len(all))
	for _, perm := range all {
		constants = append(constants, perm.String())
	}

	for _, schema := range []string{"Team", "OrganizationTeam"} {
		t.Run(schema, func(t *testing.T) {
			documented, err := specconformance.ArrayItemEnum(schema, "permissions")
			require.NoError(t, err, "read the documented %s.permissions enum from the spec", schema)
			assert.ElementsMatch(t, constants, documented,
				"the "+schema+".permissions enum has drifted from the authz "+
					"constants in internal/authz/permission.go. These strings are published API "+
					"surface (#224): update both together, and treat a rename as a breaking change.")
		})
	}
}

// TestOrganizationPermissionsEnumMatchesAuthzConstants is the same pin for the
// organization permissions (#1738), on both payloads that carry them.
func TestOrganizationPermissionsEnumMatchesAuthzConstants(t *testing.T) {
	all := authz.AllOrganization()
	constants := make([]string, 0, len(all))
	for _, perm := range all {
		constants = append(constants, perm.String())
	}

	for _, schema := range []string{"Organization", "CurrentUserOrganization"} {
		t.Run(schema, func(t *testing.T) {
			documented, err := specconformance.ArrayItemEnum(schema, "permissions")
			require.NoError(t, err, "read the documented %s.permissions enum from the spec", schema)
			assert.ElementsMatch(t, constants, documented,
				"the OrganizationPermission enum in schemas/organizations.yaml has drifted from the "+
					"constants in internal/authz/organization.go. Update both together, and treat a "+
					"rename as a breaking change.")
		})
	}
}
