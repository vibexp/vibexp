//go:build integration

package postgres

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/vibexp/vibexp/internal/models"
)

// The repository id is stored by an import, read by every detail lookup, and
// survives an edit in VibeXP (#1962).
func TestIntegrationBlueprintSourceRepositoryID(t *testing.T) {
	ctx := context.Background()
	repo := NewBlueprintRepository(integrationDB)
	s := newLockScope(t)
	bp := &models.Blueprint{
		ProjectID: s.projectID, Slug: "imported", UserID: s.userID, TeamID: s.teamID,
		Title: "T", Content: "c", Status: "active", Type: "general", Path: "imported.md",
		CreatedAt: time.Now(), UpdatedAt: time.Now(),
		Source: &models.BlueprintSource{Repo: "https://github.com/o/r"},
	}
	require.NoError(t, repo.Create(ctx, bp))

	stored := func() *models.Blueprint {
		t.Helper()
		got, err := repo.GetByID(ctx, s.userID, s.teamID, bp.ID)
		require.NoError(t, err)
		return got
	}
	before := stored()
	assert.Zero(t, before.Source.RepoID, "an import from before the id was stored")

	otherTeam := newLockScope(t).teamID
	require.NoError(t, repo.SetSourceRepositoryID(ctx, otherTeam, bp.ID, 41))
	assert.Zero(t, stored().Source.RepoID, "another team's id changes nothing")

	require.NoError(t, repo.SetSourceRepositoryID(ctx, s.teamID, bp.ID, 42))
	got := stored()
	assert.Equal(t, int64(42), got.Source.RepoID)
	assert.Equal(t, before.Version, got.Version, "storing the id is no edit")
	assert.Equal(t, before.UpdatedAt, got.UpdatedAt)

	require.NoError(t, repo.SetSourceRepositoryID(ctx, s.teamID, bp.ID, 43))
	assert.Equal(t, int64(42), stored().Source.RepoID, "a stored id is never replaced")

	got.Title = "edited"
	require.NoError(t, repo.Update(ctx, got))
	for name, find := range map[string]func() (*models.Blueprint, error){
		"id":         func() (*models.Blueprint, error) { return repo.GetByID(ctx, s.userID, s.teamID, bp.ID) },
		"cross team": func() (*models.Blueprint, error) { return repo.GetByIDCrossTeam(ctx, s.userID, bp.ID) },
		"slug": func() (*models.Blueprint, error) {
			return repo.GetByProjectIDAndSlug(ctx, s.userID, s.teamID, s.projectID, "imported")
		},
		"path": func() (*models.Blueprint, error) {
			return repo.GetByProjectIDAndPath(ctx, s.userID, s.teamID, s.projectID, "imported.md")
		},
	} {
		found, err := find()
		require.NoError(t, err, name)
		assert.Equal(t, int64(42), found.Source.RepoID, name)
	}

	got = stored()
	got.Source = &models.BlueprintSource{Repo: "https://github.com/o/other", RepoID: 44}
	require.NoError(t, repo.UpdateOnReimport(ctx, got))
	assert.Equal(t, int64(44), stored().Source.RepoID, "an import that replaces the blueprint takes it over")
}

func TestIntegrationBlueprintSourceRepositoryID_OnlyForImports(t *testing.T) {
	ctx := context.Background()
	repo := NewBlueprintRepository(integrationDB)
	s := newLockScope(t)
	row := blueprintLockTarget().insert(t, s)

	require.NoError(t, repo.SetSourceRepositoryID(ctx, s.teamID, row.id, 42))

	var isNull bool
	require.NoError(t, integrationDB.QueryRowContext(ctx,
		`SELECT source_repo_id IS NULL FROM blueprints WHERE id = $1`, row.id).Scan(&isNull))
	assert.True(t, isNull)
}
