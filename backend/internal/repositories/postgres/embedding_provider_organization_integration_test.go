//go:build integration

package postgres

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/vibexp/vibexp/internal/models"
	"github.com/vibexp/vibexp/internal/repositories"
)

func defaultOrganizationID(t *testing.T) string {
	t.Helper()
	org, err := NewOrganizationRepository(integrationDB).GetDefault(context.Background())
	require.NoError(t, err)
	return org.ID
}

func organizationEmbeddingProvider(model string) *models.EmbeddingProvider {
	baseURL, key, query := "https://embeddings.example.com/v1", "ciphertext", "query: "
	return &models.EmbeddingProvider{
		Name: "Shared", ProviderType: "openai_compatible", Model: model, BaseURL: &baseURL,
		ChunkSize: 900, ChunkOverlap: 90, Concurrency: 3, BatchSize: 16, RequestTimeoutSeconds: 45,
		QueryPrefix: &query, APIKeyEncrypted: &key,
	}
}

func saveAs(provider *models.EmbeddingProvider) repositories.OrganizationEmbeddingProviderBuilder {
	return func(*models.EmbeddingProvider) (*models.EmbeddingProvider, error) { return provider, nil }
}

// seedOrganizationEmbeddingProvider gives the organization a provider for the
// rest of the test. Organizations are shared by every test of the package.
func seedOrganizationEmbeddingProvider(t *testing.T, orgID string) *models.EmbeddingProvider {
	t.Helper()
	repo := NewEmbeddingProviderRepository(integrationDB)
	_, saved, err := repo.SaveForOrganization(context.Background(), orgID, saveAs(organizationEmbeddingProvider("org")))
	require.NoError(t, err)
	t.Cleanup(func() {
		_, err := repo.DeleteForOrganization(context.Background(), orgID)
		if !errors.Is(err, repositories.ErrEmbeddingProviderNotFound) {
			assert.NoError(t, err)
		}
	})
	return saved
}

// insertLegacyTeamProvider adds a team's own provider, which the application can
// no longer do.
func insertLegacyTeamProvider(t *testing.T, teamID, model string, isDefault bool, updatedAt time.Time) string {
	t.Helper()
	var id string
	require.NoError(t, integrationDB.QueryRow(
		`INSERT INTO embedding_providers (user_id, team_id, name, provider_type, model, is_default, updated_at)
		 SELECT owner_id, id, $2, 'openai_compatible', $2, $3, $4 FROM teams WHERE id = $1 RETURNING id`,
		teamID, model, isDefault, updatedAt).Scan(&id))
	return id
}

func TestIntegrationEmbeddingProvider_OrganizationSaveReplaceDelete(t *testing.T) {
	ctx := context.Background()
	orgID := insertScratchOrganization(t)
	repo := NewEmbeddingProviderRepository(integrationDB)

	_, err := repo.GetForOrganization(ctx, orgID)
	require.ErrorIs(t, err, repositories.ErrEmbeddingProviderNotFound)

	want := organizationEmbeddingProvider("first")
	previous, created, err := repo.SaveForOrganization(ctx, orgID, saveAs(want))
	require.NoError(t, err)
	assert.Nil(t, previous)
	got, err := repo.GetForOrganization(ctx, orgID)
	require.NoError(t, err)
	assert.Equal(t, created, got, "a save returns what is stored")
	assert.Equal(t, &orgID, got.OrganizationID)
	assert.Nil(t, got.TeamID)
	assert.Empty(t, got.UserID)
	want.ID, want.OrganizationID, want.IsDefault = got.ID, &orgID, true
	want.Configuration, want.Version = got.Configuration, got.Version
	want.CreatedAt, want.UpdatedAt = got.CreatedAt, got.UpdatedAt
	assert.Equal(t, want, got, "every field round-trips")

	replacement := organizationEmbeddingProvider("second")
	replacement.QueryPrefix, replacement.APIKeyEncrypted = nil, nil
	previous, replaced, err := repo.SaveForOrganization(ctx, orgID,
		func(stored *models.EmbeddingProvider) (*models.EmbeddingProvider, error) {
			assert.Equal(t, created, stored, "the builder sees the stored provider")
			return replacement, nil
		})
	require.NoError(t, err)
	assert.Equal(t, created, previous)
	assert.Equal(t, created.ID, replaced.ID, "replaced in place")
	assert.Equal(t, created.CreatedAt, replaced.CreatedAt)
	assert.True(t, replaced.UpdatedAt.After(created.UpdatedAt))
	assert.Equal(t, created.Version+1, replaced.Version)
	assert.Equal(t, "second", replaced.Model)
	assert.Nil(t, replaced.QueryPrefix)
	assert.Nil(t, replaced.APIKeyEncrypted)

	refused := errors.New("refused")
	_, _, err = repo.SaveForOrganization(ctx, orgID,
		func(*models.EmbeddingProvider) (*models.EmbeddingProvider, error) { return nil, refused })
	require.ErrorIs(t, err, refused)
	got, err = repo.GetForOrganization(ctx, orgID)
	require.NoError(t, err)
	assert.Equal(t, replaced, got, "a refused save changes nothing")

	deleted, err := repo.DeleteForOrganization(ctx, orgID)
	require.NoError(t, err)
	assert.Equal(t, replaced, deleted)
	_, err = repo.DeleteForOrganization(ctx, orgID)
	require.ErrorIs(t, err, repositories.ErrEmbeddingProviderNotFound)

	_, _, err = repo.SaveForOrganization(ctx, uuid.New().String(), saveAs(want))
	require.ErrorIs(t, err, repositories.ErrOrganizationNotFound)
}

// insertScratchOrganization adds an organization that only this test uses.
func insertScratchOrganization(t *testing.T) string {
	t.Helper()
	var id string
	require.NoError(t, integrationDB.QueryRow(
		"INSERT INTO organizations (name, slug) VALUES ('Scratch', $1) RETURNING id", "s-"+uuid.New().String(),
	).Scan(&id))
	t.Cleanup(func() {
		_, err := integrationDB.Exec("DELETE FROM organizations WHERE id = $1", id)
		assert.NoError(t, err)
	})
	return id
}

// A team's own provider wins while it has one; any other team without content uses
// its own organization's, and never another organization's.
func TestIntegrationEmbeddingProvider_ActiveProviderResolution(t *testing.T) {
	ctx := context.Background()
	repo := NewEmbeddingProviderRepository(integrationDB)
	orgID := defaultOrganizationID(t)
	legacy, plain := seedMigrationTeam(t, integrationDB.DB), seedMigrationTeam(t, integrationDB.DB)

	other := insertScratchOrganization(t)
	_, _, err := repo.SaveForOrganization(ctx, other, saveAs(organizationEmbeddingProvider("other")))
	require.NoError(t, err)
	_, err = repo.GetActiveProvider(ctx, plain)
	require.ErrorIs(t, err, repositories.ErrNoActiveEmbeddingProvider, "another organization's provider does not count")

	shared := seedOrganizationEmbeddingProvider(t, orgID)
	active := func(teamID string) string {
		t.Helper()
		got, err := repo.GetActiveProvider(ctx, teamID)
		require.NoError(t, err)
		return got.ID
	}
	assert.Equal(t, shared.ID, active(plain))
	assert.Equal(t, shared.ID, active(legacy))

	// Older than the organization's and not the default, and still first.
	past := time.Now().Add(-48 * time.Hour)
	older := insertLegacyTeamProvider(t, legacy, "older", false, past)
	assert.Equal(t, older, active(legacy))
	newer := insertLegacyTeamProvider(t, legacy, "newer", false, past.Add(time.Hour))
	assert.Equal(t, newer, active(legacy), "then the most recently updated")
	_, err = integrationDB.Exec("UPDATE embedding_providers SET is_default = true WHERE id = $1", older)
	require.NoError(t, err)
	assert.Equal(t, older, active(legacy), "unless one is the default")
	assert.Equal(t, shared.ID, active(plain), "another team is not affected")

	// The team reads never show the organization's provider.
	list, total, err := repo.List(ctx, plain, repositories.EmbeddingProviderFilters{Page: 1, Limit: 10})
	require.NoError(t, err)
	assert.Empty(t, list)
	assert.Zero(t, total)
	_, err = repo.GetByID(ctx, plain, shared.ID)
	require.ErrorIs(t, err, repositories.ErrEmbeddingProviderNotFound)

	_, err = integrationDB.Exec("DELETE FROM embedding_providers WHERE team_id = $1", legacy)
	require.NoError(t, err)
	assert.Equal(t, shared.ID, active(legacy), "without its own rows the team is on the organization's")
}

// A save switches only teams that lose nothing by it: content that is not
// embedded with the new model would disappear from a semantic search.
func TestIntegrationEmbeddingProvider_SwitchesOnlyTeamsWithoutContent(t *testing.T) {
	ctx := context.Background()
	repo := NewEmbeddingProviderRepository(integrationDB)
	orgID := defaultOrganizationID(t)
	empty, withLegacy := seedMigrationTeam(t, integrationDB.DB), seedMigrationTeam(t, integrationDB.DB)
	legacy := insertLegacyTeamProvider(t, withLegacy, "legacy", true, time.Now())
	filled := seedMigrationTeam(t, integrationDB.DB)
	insertTeamMemory(t, filled)

	requireActive := func(want, teamID, why string) {
		t.Helper()
		got, err := repo.GetActiveProvider(ctx, teamID)
		if want == "" {
			require.ErrorIs(t, err, repositories.ErrNoActiveEmbeddingProvider, why)
			return
		}
		require.NoError(t, err, why)
		assert.Equal(t, want, got.ID, why)
	}
	shared := seedOrganizationEmbeddingProvider(t, orgID)
	requireActive(shared.ID, empty, "nothing to lose")
	requireActive("", filled, "stays on keyword search")
	requireActive(legacy, withLegacy, "keeps its own")
	_, err := integrationDB.Exec("DELETE FROM embedding_providers WHERE id = $1", legacy)
	require.NoError(t, err)
	requireActive("", withLegacy, "losing the legacy provider does not switch a team")

	created := &models.Team{
		OrganizationID: orgID, Name: "Later", Slug: "later-" + uuid.New().String(),
		CreatedAt: time.Now(), UpdatedAt: time.Now(),
	}
	require.NoError(t, integrationDB.QueryRow(
		"SELECT owner_id FROM teams WHERE id = $1", empty).Scan(&created.OwnerID))
	require.NoError(t, NewTeamRepository(integrationDB).Create(ctx, created))
	requireActive(shared.ID, created.ID, "a team created later uses it at once")

	// The same model finds the stored embeddings again, so nobody is moved.
	insertTeamMemory(t, empty)
	sameModel := organizationEmbeddingProvider("org")
	sameModel.ChunkSize = 500
	_, _, err = repo.SaveForOrganization(ctx, orgID, saveAs(sameModel))
	require.NoError(t, err)
	requireActive(shared.ID, empty, "still switched")

	_, _, err = repo.SaveForOrganization(ctx, orgID, saveAs(organizationEmbeddingProvider("other-model")))
	require.NoError(t, err)
	requireActive("", empty, "its embeddings belong to the old model")
	requireActive(shared.ID, created.ID, "still without content")

	_, err = repo.DeleteForOrganization(ctx, orgID)
	require.NoError(t, err)
	requireActive("", created.ID, "no provider left")
	seedOrganizationEmbeddingProvider(t, orgID)
	requireActive("", empty, "a new provider does not bring it back")
}

// insertTeamMemory gives a team one memory in a project of its own.
func insertTeamMemory(t *testing.T, teamID string) {
	t.Helper()
	var projectID, ownerID string
	require.NoError(t, integrationDB.QueryRow(
		`INSERT INTO projects (user_id, team_id, name, slug)
		 SELECT owner_id, id, 'P', 'p-' || gen_random_uuid() FROM teams WHERE id = $1 RETURNING id, user_id`,
		teamID).Scan(&projectID, &ownerID))
	_, err := integrationDB.Exec(
		"INSERT INTO memories (user_id, team_id, project_id, text) VALUES ($1, $2, $3, 'm')", ownerID, teamID, projectID)
	require.NoError(t, err)
}
