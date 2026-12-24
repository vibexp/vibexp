//go:build integration

package postgres

import (
	"database/sql"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/vibexp/vibexp/internal/models"
)

const (
	migrationTeamOverridesBefore = 29
	migrationTeamOverridesAfter  = 30
)

func storedTeamOverridePolicy(t *testing.T, db *sql.DB, where string) models.TeamOverridePolicy {
	t.Helper()
	var raw []byte
	require.NoError(t, db.QueryRow("SELECT allow_team_overrides FROM organizations WHERE "+where).Scan(&raw))
	policy, err := models.ParseTeamOverridePolicy(raw)
	require.NoError(t, err)
	return policy
}

// The default organization gets every group overridable, an organization
// created afterwards none, and the column only takes a JSON object.
func TestMigration030_DefaultOrganizationAllowsEveryOverride(t *testing.T) {
	db, cleanup := newScratchMigrationDB(t)
	defer cleanup()
	m := newMigrator(t, db)
	require.NoError(t, m.Migrate(migrationTeamOverridesBefore))

	nothing := models.TeamOverridePolicy{}.Normalized()
	assert.Equal(t, nothing, storedTeamOverridePolicy(t, db, "is_default"), "before: nothing recorded")

	require.NoError(t, m.Migrate(migrationTeamOverridesAfter))

	everything := models.TeamOverridePolicy{}
	for _, group := range models.AllOrganizationSettingGroups() {
		everything[group] = true
	}
	assert.Equal(t, everything, storedTeamOverridePolicy(t, db, "is_default"))

	_, err := db.Exec("INSERT INTO organizations (name, slug) VALUES ('Later', 'later')")
	require.NoError(t, err)
	assert.Equal(t, nothing, storedTeamOverridePolicy(t, db, "slug = 'later'"),
		"an organization created later starts with every override off")

	for _, notAnObject := range []string{`[]`, `"search"`, `true`, `null`} {
		_, err = db.Exec("UPDATE organizations SET allow_team_overrides = $1::jsonb WHERE slug = 'later'", notAnObject)
		require.Error(t, err, notAnObject)
		assert.Contains(t, err.Error(), "organizations_allow_team_overrides_object", notAnObject)
	}

	require.NoError(t, m.Migrate(migrationTeamOverridesBefore))
	assert.Equal(t, nothing, storedTeamOverridePolicy(t, db, "is_default"), "down: back to nothing recorded")
	_, err = db.Exec("UPDATE organizations SET allow_team_overrides = '[]'::jsonb WHERE slug = 'later'")
	assert.NoError(t, err, "down: the check is gone")
}
