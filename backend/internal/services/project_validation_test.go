package services

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/vibexp/vibexp/internal/models"
	"github.com/vibexp/vibexp/internal/repositories"
	"github.com/vibexp/vibexp/internal/repositories/mocks"
)

func TestProjectService_CreateProject_ValidationRules(t *testing.T) {
	tests := []struct {
		name    string
		mutate  func(*models.CreateProjectRequest)
		wantMsg string // empty = valid
	}{
		{name: "valid request", mutate: func(*models.CreateProjectRequest) {}},
		{name: "no optional fields", mutate: func(r *models.CreateProjectRequest) {
			r.Description, r.GitURL, r.Homepage = "", "", ""
		}},
		{name: "http URL", mutate: func(r *models.CreateProjectRequest) { r.Homepage = "http://example.com" }},
		{name: "name at the limit", mutate: func(r *models.CreateProjectRequest) { r.Name = strings.Repeat("é", 255) }},
		{name: "slug at the limit", mutate: func(r *models.CreateProjectRequest) { r.Slug = strings.Repeat("a", 100) }},
		{name: "description at the limit", mutate: func(r *models.CreateProjectRequest) {
			r.Description = strings.Repeat("x", 1000)
		}},
		{name: "missing name", mutate: func(r *models.CreateProjectRequest) { r.Name = "" },
			wantMsg: "name is required"},
		{name: "blank name", mutate: func(r *models.CreateProjectRequest) { r.Name = "   " },
			wantMsg: "name is required"},
		{name: "name too long", mutate: func(r *models.CreateProjectRequest) { r.Name = strings.Repeat("a", 256) },
			wantMsg: "name must be at most 255 characters"},
		{name: "missing slug", mutate: func(r *models.CreateProjectRequest) { r.Slug = "" },
			wantMsg: "slug is required"},
		{name: "slug too long", mutate: func(r *models.CreateProjectRequest) { r.Slug = strings.Repeat("a", 101) },
			wantMsg: "slug must be at most 100 characters"},
		{name: "slug with spaces and punctuation", mutate: func(r *models.CreateProjectRequest) { r.Slug = "My Project!" },
			wantMsg: "slug must be lowercase letters and digits"},
		{name: "slug with a double dash", mutate: func(r *models.CreateProjectRequest) { r.Slug = "my--project" },
			wantMsg: "slug must be lowercase letters and digits"},
		{name: "slug with a trailing dash", mutate: func(r *models.CreateProjectRequest) { r.Slug = "project-" },
			wantMsg: "slug must be lowercase letters and digits"},
		{name: "description too long", mutate: func(r *models.CreateProjectRequest) {
			r.Description = strings.Repeat("x", 1001)
		}, wantMsg: "description must be at most 1000 characters"},
		{name: "git_url not a URL", mutate: func(r *models.CreateProjectRequest) { r.GitURL = "not a url" },
			wantMsg: "git_url must be an http or https URL"},
		{name: "git_url with another scheme", mutate: func(r *models.CreateProjectRequest) {
			r.GitURL = "git@github.com:acme/app.git"
		}, wantMsg: "git_url must be an http or https URL"},
		{name: "git_url too long", mutate: func(r *models.CreateProjectRequest) {
			r.GitURL = "https://github.com/" + strings.Repeat("a", 500)
		}, wantMsg: "git_url must be at most 500 characters"},
		{name: "homepage without a host", mutate: func(r *models.CreateProjectRequest) { r.Homepage = "https://" },
			wantMsg: "homepage must be an http or https URL"},
		{name: "homepage with ftp", mutate: func(r *models.CreateProjectRequest) { r.Homepage = "ftp://example.com" },
			wantMsg: "homepage must be an http or https URL"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo := mocks.NewMockProjectRepository(t)
			if tt.wantMsg == "" {
				repo.EXPECT().Create(mock.Anything, mock.Anything).Return(nil).Once()
			}
			req := createTestCreateProjectRequest()
			tt.mutate(req)

			project, err := createTestProjectService(repo).CreateProject(context.Background(), "user-123", "team-123", req)

			if tt.wantMsg == "" {
				require.NoError(t, err)
				assert.NotNil(t, project)
				return
			}
			require.ErrorIs(t, err, ErrProjectValidation)
			assert.Contains(t, err.Error(), tt.wantMsg)
			assert.Nil(t, project)
			// Invalid input writes nothing.
			repo.AssertNotCalled(t, "Create", mock.Anything, mock.Anything)
		})
	}
}

func TestProjectService_CreateProject_ConflictNamesExistingProject(t *testing.T) {
	existing := &models.Project{
		ID: "project-existing", Slug: "app", GitURL: "https://github.com/test/new-project", TeamID: "team-123",
	}

	t.Run("git_url", func(t *testing.T) {
		repo := mocks.NewMockProjectRepository(t)
		repo.EXPECT().Create(mock.Anything, mock.Anything).
			Return(fmt.Errorf("project with git_url exists: %w", repositories.ErrProjectGitURLExists)).Once()
		repo.EXPECT().GetByGitURL(mock.Anything, "team-123", "user-123", "https://github.com/test/new-project").
			Return(existing, nil).Once()

		_, err := createTestProjectService(repo).
			CreateProject(context.Background(), "user-123", "team-123", createTestCreateProjectRequest())

		require.ErrorIs(t, err, repositories.ErrProjectGitURLExists)
		var conflict *ProjectConflictError
		require.True(t, errors.As(err, &conflict))
		assert.Equal(t, "git_url", conflict.Field)
		assert.Same(t, existing, conflict.Existing)
		assert.Contains(t, err.Error(), "project-existing")
		assert.Contains(t, err.Error(), `slug "app"`)
	})

	t.Run("slug", func(t *testing.T) {
		repo := mocks.NewMockProjectRepository(t)
		repo.EXPECT().Create(mock.Anything, mock.Anything).
			Return(fmt.Errorf("project with slug exists: %w", repositories.ErrProjectSlugExists)).Once()
		repo.EXPECT().GetBySlug(mock.Anything, "team-123", "user-123", "new-project").Return(existing, nil).Once()

		_, err := createTestProjectService(repo).
			CreateProject(context.Background(), "user-123", "team-123", createTestCreateProjectRequest())

		require.ErrorIs(t, err, repositories.ErrProjectSlugExists)
		var conflict *ProjectConflictError
		require.True(t, errors.As(err, &conflict))
		assert.Equal(t, "slug", conflict.Field)
		assert.Contains(t, err.Error(), "project-existing")
		assert.Contains(t, err.Error(), "https://github.com/test/new-project")
	})

	t.Run("lookup failure keeps the sentinel", func(t *testing.T) {
		repo := mocks.NewMockProjectRepository(t)
		repo.EXPECT().Create(mock.Anything, mock.Anything).
			Return(fmt.Errorf("dup: %w", repositories.ErrProjectSlugExists)).Once()
		repo.EXPECT().GetBySlug(mock.Anything, "team-123", "user-123", "new-project").
			Return(nil, errors.New("db down")).Once()

		_, err := createTestProjectService(repo).
			CreateProject(context.Background(), "user-123", "team-123", createTestCreateProjectRequest())

		require.ErrorIs(t, err, repositories.ErrProjectSlugExists)
		var conflict *ProjectConflictError
		assert.False(t, errors.As(err, &conflict))
	})

	t.Run("other repository errors pass through", func(t *testing.T) {
		repo := mocks.NewMockProjectRepository(t)
		boom := errors.New("boom")
		repo.EXPECT().Create(mock.Anything, mock.Anything).Return(boom).Once()

		_, err := createTestProjectService(repo).
			CreateProject(context.Background(), "user-123", "team-123", createTestCreateProjectRequest())

		assert.Same(t, boom, err)
	})
}

// The create rules are create-only: a project whose slug predates the pattern
// stays editable.
func TestProjectService_UpdateProject_LegacySlugStillEditable(t *testing.T) {
	repo := mocks.NewMockProjectRepository(t)
	legacy := createTestProject()
	legacy.Slug = "Legacy_Slug"
	repo.EXPECT().GetBySlug(mock.Anything, "team-123", "user-123", "Legacy_Slug").Return(legacy, nil).Once()
	repo.EXPECT().Update(mock.Anything, mock.MatchedBy(func(p *models.Project) bool {
		return p.Slug == "Legacy_Slug" && p.Name == "Renamed"
	})).Return(nil).Once()

	name := "Renamed"
	project, err := createTestProjectService(repo).UpdateProject(
		context.Background(), "team-123", "user-123", "Legacy_Slug", &models.UpdateProjectRequest{Name: &name})

	require.NoError(t, err)
	assert.Equal(t, "Renamed", project.Name)
}
