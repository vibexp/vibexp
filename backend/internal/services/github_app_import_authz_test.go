package services

import (
	"context"
	"errors"
	"log/slog"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/vibexp/vibexp/internal/authz"
	"github.com/vibexp/vibexp/internal/models"
)

// memberAuthz answers from the permission matrix as for a plain team member.
type memberAuthz struct{ denyAllAuthz }

func (memberAuthz) Can(_ context.Context, _, _ string, perm authz.Permission) error {
	if authz.Allowed(models.TeamMemberRoleMember, perm) {
		return nil
	}
	return ErrPermissionDenied
}

func importProjectAsMember(t *testing.T, projectRepo *MockProjectRepository) (*models.Project, bool, error) {
	t.Helper()
	installationRepo := new(MockGitHubInstallationRepository)
	githubClient := new(MockGitHubAppClient)
	mockInstallationAndRepo(installationRepo, githubClient)
	eventManager := new(MockEventPublisher)
	eventManager.On("Publish", mock.Anything, mock.Anything).Return(nil)

	svc := NewGitHubAppService(GitHubAppServiceDeps{
		InstallationRepo: installationRepo,
		ProjectRepo:      projectRepo,
		Clients:          resolverFor(githubClient),
		Overrides:        stubOverrides(true),
		EventManager:     eventManager,
		Authz:            memberAuthz{},
		Logger:           slog.New(slog.DiscardHandler),
	})
	return svc.ImportProjectFromRepository(t.Context(), "user-123", "team-456", 789)
}

func TestImportProjectFromRepository_MemberCannotCreateProject(t *testing.T) {
	projectRepo := new(MockProjectRepository)
	projectRepo.On("GetByGitURL", mock.Anything, "team-456", "user-123", mock.Anything).
		Return(nil, errors.New("project not found"))
	projectRepo.On("Create", mock.Anything, mock.Anything).Return(nil)

	project, created, err := importProjectAsMember(t, projectRepo)

	require.ErrorIs(t, err, ErrPermissionDenied)
	assert.Nil(t, project)
	assert.False(t, created)
	projectRepo.AssertNotCalled(t, "Create", mock.Anything, mock.Anything)
}

func TestImportProjectFromRepository_MemberGetsExistingProject(t *testing.T) {
	existing := &models.Project{ID: "project-1", TeamID: "team-456"}
	projectRepo := new(MockProjectRepository)
	projectRepo.On("GetByGitURL", mock.Anything, "team-456", "user-123", mock.Anything).Return(existing, nil)

	project, created, err := importProjectAsMember(t, projectRepo)

	require.NoError(t, err)
	assert.False(t, created)
	assert.Same(t, existing, project)
}
