//go:build integration

package postgres

import (
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	migrationOrgDefinitionsBefore = 33
	migrationOrgDefinitionsAfter  = 34
)

func TestMigration034_OrganizationStatusesAndTypes(t *testing.T) {
	db, cleanup := newScratchMigrationDB(t)
	defer cleanup()
	m := newMigrator(t, db)
	require.NoError(t, m.Migrate(migrationOrgDefinitionsBefore))
	userID := refScopeInsertUser(t, db)
	teamID, keepsOwn := refScopeInsertTeam(t, db, userID), refScopeInsertTeam(t, db, userID)
	exec := func(query string, args ...any) error {
		_, err := db.Exec(query, args...)
		return err
	}
	require.NoError(t, exec("INSERT INTO team_statuses (team_id, resource_type, slug, name) VALUES ($1, 'artifact', 'kept', 'Kept')", teamID))

	require.NoError(t, m.Migrate(migrationOrgDefinitionsAfter))

	var org, second string
	require.NoError(t, db.QueryRow("SELECT id FROM organizations WHERE is_default").Scan(&org))
	require.NoError(t, db.QueryRow("INSERT INTO organizations (name, slug) VALUES ('B', 'b') RETURNING id").Scan(&second))
	const status = "INSERT INTO team_statuses (team_id, organization_id, resource_type, slug, name) VALUES ($1, $2, $3, $4, 'N')"
	const typ = "INSERT INTO types (team_id, organization_id, resource_type, slug, name, is_system) VALUES ($1, $2, 'artifacts', $3, 'N', $4)"
	for _, resourceType := range []string{"artifact", "prompt", "memory", "blueprint"} {
		require.NoError(t, exec(status, nil, org, resourceType, "shared"))
	}
	require.NoError(t, exec(status, nil, second, "artifact", "shared"), "the slug is unique per organization")
	require.NoError(t, exec(typ, nil, org, "shared", false))
	require.NoError(t, exec(typ, nil, second, "shared", false))

	for name, tc := range map[string]struct {
		err        error
		constraint string
	}{
		"status without an owner":   {exec(status, nil, nil, "artifact", "x"), "team_statuses_one_owner"},
		"status with two owners":    {exec(status, teamID, org, "artifact", "x"), "team_statuses_one_owner"},
		"duplicate status":          {exec(status, nil, org, "artifact", "shared"), "team_statuses_organization_resource_slug_key"},
		"custom type, no owner":     {exec(typ, nil, nil, "x", false), "types_one_owner"},
		"type with two owners":      {exec(typ, teamID, org, "x", false), "types_one_owner"},
		"system type with an owner": {exec(typ, nil, org, "x", true), "types_one_owner"},
		"duplicate type":            {exec(typ, nil, org, "shared", false), "idx_types_organization_unique"},
		"duplicate system type":     {exec(typ, nil, nil, "general", true), "idx_types_global_unique"},
	} {
		require.Error(t, tc.err, name)
		assert.Contains(t, tc.err.Error(), tc.constraint, name)
	}

	// Down: the organization's definitions go, and what used them gets the default,
	// except in a team that has its own.
	artifact := func(team, slug string) string {
		id := uuid.NewString()
		require.NoError(t, exec(`INSERT INTO artifacts (id, user_id, team_id, project_id, title, slug, content, status, type)
			VALUES ($1, $2, $3, $4, 'T', $5, 'C', $6, $6)`,
			id, userID, team, refScopeInsertProject(t, db, userID, team), "a-"+id[:8], slug))
		return id
	}
	require.NoError(t, exec(status, keepsOwn, nil, "artifact", "shared"))
	require.NoError(t, exec(typ, keepsOwn, nil, "shared", false))
	inherited, own := artifact(teamID, "shared"), artifact(keepsOwn, "shared")

	require.NoError(t, m.Migrate(migrationOrgDefinitionsBefore))

	read := func(id string) (st, ty string) {
		require.NoError(t, db.QueryRow("SELECT status, type FROM artifacts WHERE id = $1", id).Scan(&st, &ty))
		return st, ty
	}
	st, ty := read(inherited)
	assert.Equal(t, []string{"active", "general"}, []string{st, ty})
	st, ty = read(own)
	assert.Equal(t, []string{"shared", "shared"}, []string{st, ty})
	assert.Equal(t, 2, countRows(t, db, "SELECT count(*) FROM team_statuses"), "the teams' own rows stay")
	require.NoError(t, m.Migrate(migrationOrgDefinitionsAfter), "and up again")
}
