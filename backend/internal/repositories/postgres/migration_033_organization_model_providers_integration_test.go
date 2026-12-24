//go:build integration

package postgres

import (
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	migrationOrgModelProvidersBefore = 30
	migrationOrgModelProvidersAfter  = 33
)

// The team's providers survive up and down unchanged; the organization's leave
// with the column, and a team setting that named one falls back to NULL.
func TestMigration033_OrganizationModelProviders(t *testing.T) {
	db, cleanup := newScratchMigrationDB(t)
	defer cleanup()
	m := newMigrator(t, db)
	require.NoError(t, m.Migrate(migrationOrgModelProvidersBefore))

	userID, teamID, orgID := uuid.NewString(), uuid.NewString(), ""
	exec := func(query string, args ...any) {
		t.Helper()
		_, err := db.Exec(query, args...)
		require.NoError(t, err)
	}
	require.NoError(t, db.QueryRow(`SELECT id FROM organizations WHERE is_default`).Scan(&orgID))
	exec(`INSERT INTO users (id, email, name) VALUES ($1, 'o@example.com', 'O')`, userID)
	exec(`INSERT INTO teams (id, name, slug, owner_id, organization_id) VALUES ($1, 'T', 't', $2, $3)`, teamID, userID, orgID)
	exec(`INSERT INTO model_providers (team_id, user_id, name, provider_type, model, is_default)
		VALUES ($1, $2, 'Own', 'openai_compatible', 'm', true)`, teamID, userID)

	require.NoError(t, m.Migrate(migrationOrgModelProvidersAfter))
	var orgProviderID string
	require.NoError(t, db.QueryRow(`INSERT INTO model_providers (organization_id, user_id, name, provider_type, model, is_default)
		VALUES ($1, $2, 'Shared', 'openai_compatible', 'm', true) RETURNING id`, orgID, userID).Scan(&orgProviderID))
	_, err := db.Exec(`INSERT INTO model_providers (organization_id, name, provider_type, model, is_default)
		VALUES ($1, 'Second', 'openai_compatible', 'm', true)`, orgID)
	require.ErrorContains(t, err, "idx_model_providers_organization_default")
	exec(`INSERT INTO team_ai_summary_settings (team_id, enabled, model_provider_id, top_n, style, max_output_tokens)
		VALUES ($1, true, $2, 5, 'balanced', 800)`, teamID, orgProviderID)

	require.NoError(t, m.Migrate(migrationOrgModelProvidersBefore))
	var names []string
	rows, err := db.Query(`SELECT name FROM model_providers`)
	require.NoError(t, err)
	defer func() { assert.NoError(t, rows.Close()) }()
	for rows.Next() {
		var name string
		require.NoError(t, rows.Scan(&name))
		names = append(names, name)
	}
	require.NoError(t, rows.Err())
	assert.Equal(t, []string{"Own"}, names)
	var unset bool
	require.NoError(t, db.QueryRow(
		`SELECT model_provider_id IS NULL FROM team_ai_summary_settings WHERE team_id = $1`, teamID).Scan(&unset))
	assert.True(t, unset)
	_, err = db.Exec(`INSERT INTO model_providers (name, provider_type, model) VALUES ('None', 'openai_compatible', 'm')`)
	assert.Error(t, err, "down: team_id is required again")
}
