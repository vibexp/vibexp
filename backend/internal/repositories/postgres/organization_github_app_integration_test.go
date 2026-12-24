//go:build integration

package postgres

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/lib/pq"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/vibexp/vibexp/internal/models"
	"github.com/vibexp/vibexp/internal/repositories"
)

func insertGitHubTestOrganization(t *testing.T) string {
	t.Helper()
	var id string
	require.NoError(t, integrationDB.QueryRowContext(context.Background(),
		`INSERT INTO organizations (name, slug) VALUES ('GitHub', $1) RETURNING id`, uuid.NewString()).Scan(&id))
	t.Cleanup(func() {
		_, err := integrationDB.ExecContext(context.Background(), "DELETE FROM organizations WHERE id = $1", id)
		require.NoError(t, err)
	})
	return id
}

func buildOrganizationGitHubApp(organizationID, appID string) *models.GitHubAppConfig {
	app := buildGitHubAppConfig("", "", appID)
	app.OrganizationID, app.UserID = organizationID, nil
	return app
}

func TestOrganizationGitHubAppIntegration_Lifecycle(t *testing.T) {
	resetGitHubAppConfigTables(t)
	ctx := context.Background()
	repo := newIntegrationGitHubAppConfigRepo()
	orgID, otherOrgID := insertGitHubTestOrganization(t), insertGitHubTestOrganization(t)

	app := buildOrganizationGitHubApp(orgID, "900001")
	require.NoError(t, repo.Create(ctx, app))
	got, err := repo.GetByOrganizationID(ctx, orgID)
	require.NoError(t, err)
	assert.Equal(t, models.OrganizationGitHubAppOwner(orgID), got.Owner())
	assert.Empty(t, got.TeamID)
	assert.Nil(t, got.UserID)
	assert.Equal(t, "enc-private-key-900001", got.PrivateKeyEncrypted)
	byToken, err := repo.GetByWebhookToken(ctx, app.WebhookToken)
	require.NoError(t, err)
	assert.Equal(t, got, byToken, "a webhook token finds an organization's App too")
	_, err = repo.GetByOrganizationID(ctx, otherOrgID)
	require.ErrorIs(t, err, repositories.ErrGitHubAppConfigNotFound)

	// Only the owner can change or delete the row.
	foreign := *got
	foreign.OrganizationID = otherOrgID
	require.ErrorIs(t, repo.Update(ctx, &foreign), repositories.ErrGitHubAppConfigVersionConflict)
	require.ErrorIs(t, repo.Delete(ctx, models.OrganizationGitHubAppOwner(otherOrgID), got.ID),
		repositories.ErrGitHubAppConfigNotFound)
	require.ErrorIs(t, repo.Delete(ctx, models.TeamGitHubAppOwner(orgID), got.ID),
		repositories.ErrGitHubAppConfigNotFound)
	got.AppSlug = "renamed"
	require.NoError(t, repo.Update(ctx, got))
	assert.Equal(t, int64(2), got.Version)

	require.ErrorIs(t, repo.Create(ctx, buildOrganizationGitHubApp(orgID, "900002")),
		repositories.ErrGitHubAppConfigOwnerTaken)

	// Deleting the App takes its installation with it.
	installations := newIntegrationGitHubInstallationRepo()
	inst := buildGitHubInstallation("", got.ID, 900)
	inst.OrganizationID = orgID
	require.NoError(t, installations.Create(ctx, inst))
	require.NoError(t, repo.Delete(ctx, models.OrganizationGitHubAppOwner(orgID), got.ID))
	_, err = installations.GetByOrganizationID(ctx, orgID)
	require.ErrorIs(t, err, repositories.ErrGitHubInstallationNotFound)
}

// A GitHub App has one webhook URL, so its id is unique for the instance and
// not for teams and organizations separately.
func TestOrganizationGitHubAppIntegration_AppIDIsUniqueAcrossOwnerKinds(t *testing.T) {
	ctx := context.Background()
	repo := newIntegrationGitHubAppConfigRepo()

	for name, organizationFirst := range map[string]bool{"team first": false, "organization first": true} {
		t.Run(name, func(t *testing.T) {
			resetGitHubAppConfigTables(t)
			orgID := insertGitHubTestOrganization(t)
			userID := insertTestUser(t)
			team := buildGitHubAppConfig(insertTestTeam(t, userID), userID, "900010")
			org := buildOrganizationGitHubApp(orgID, "900010")
			first, second := team, org
			if organizationFirst {
				first, second = org, team
			}
			require.NoError(t, repo.Create(ctx, first))
			require.ErrorIs(t, repo.Create(ctx, second), repositories.ErrGitHubAppAlreadyRegistered)
		})
	}
}

func TestOrganizationGitHubAppIntegration_ExactlyOneOwner(t *testing.T) {
	resetGitHubAppConfigTables(t)
	ctx := context.Background()
	orgID := insertGitHubTestOrganization(t)
	userID := insertTestUser(t)
	teamID := insertTestTeam(t, userID)
	appID := insertTestGitHubAppConfig(t, teamID, "900020")
	installations := newIntegrationGitHubInstallationRepo()
	require.NoError(t, installations.Create(ctx, buildGitHubInstallation(teamID, appID, 901)))

	for table, constraint := range map[string]string{
		"github_app_configs":   "github_app_configs_one_owner",
		"github_installations": "github_installations_one_owner",
	} {
		for name, set := range map[string]string{
			"both": "organization_id = '" + orgID + "'",
			"none": "team_id = NULL",
		} {
			t.Run(table+" "+name, func(t *testing.T) {
				_, err := integrationDB.ExecContext(ctx, "UPDATE "+table+" SET "+set)
				var pqErr *pq.Error
				require.ErrorAs(t, err, &pqErr)
				assert.Equal(t, constraint, pqErr.Constraint)
			})
		}
	}
}

func TestOrganizationGitHubInstallationIntegration(t *testing.T) {
	resetGitHubInstallationTables(t)
	ctx := context.Background()
	repo := newIntegrationGitHubInstallationRepo()
	orgID := insertGitHubTestOrganization(t)
	app := buildOrganizationGitHubApp(orgID, "900030")
	require.NoError(t, newIntegrationGitHubAppConfigRepo().Create(ctx, app))
	userID := insertTestUser(t)
	teamID := insertTestTeam(t, userID)
	teamInst := buildGitHubInstallation(teamID, insertTestGitHubAppConfig(t, teamID, "900031"), 902)
	require.NoError(t, repo.Create(ctx, teamInst))

	inst := buildGitHubInstallation("", app.ID, 903)
	inst.OrganizationID = orgID
	require.NoError(t, repo.Create(ctx, inst))
	got, err := repo.GetByOrganizationID(ctx, orgID)
	require.NoError(t, err)
	assert.Equal(t, inst.ID, got.ID)
	assert.Equal(t, models.OrganizationGitHubAppOwner(orgID), got.Owner())
	assert.Equal(t, "octo-org", got.AccountLogin)

	second := buildGitHubInstallation("", app.ID, 904)
	second.OrganizationID = orgID
	require.ErrorIs(t, repo.Create(ctx, second), repositories.ErrGitHubInstallationTaken)

	// A suspension names the installation too, so a late event changes nothing.
	now := time.Now()
	require.ErrorIs(t, repo.SetSuspended(ctx, inst.ID, 904, &now), repositories.ErrGitHubInstallationNotFound)
	require.NoError(t, repo.SetSuspended(ctx, inst.ID, 903, &now))
	got, err = repo.GetByOrganizationID(ctx, orgID)
	require.NoError(t, err)
	assert.NotNil(t, got.SuspendedAt)
	assert.Equal(t, inst.EncryptedAccessToken, got.EncryptedAccessToken)
	require.NoError(t, repo.SetSuspended(ctx, inst.ID, 903, nil))
	got, err = repo.GetByOrganizationID(ctx, orgID)
	require.NoError(t, err)
	assert.Nil(t, got.SuspendedAt)

	// Removing the organization's installation leaves the team's alone.
	require.NoError(t, repo.Delete(ctx, inst.ID, 903))
	_, err = repo.GetByOrganizationID(ctx, orgID)
	require.ErrorIs(t, err, repositories.ErrGitHubInstallationNotFound)
	_, err = repo.GetByTeamID(ctx, teamID)
	require.NoError(t, err)
}
