package services

import (
	"context"

	"github.com/vibexp/vibexp/internal/models"
	"github.com/vibexp/vibexp/internal/repositories"
)

// projectsOfTeam answers every project lookup with a project of one team.
type projectsOfTeam struct {
	repositories.ProjectRepository
	teamID string
}

func (p projectsOfTeam) GetByID(_ context.Context, _, projectID string) (*models.Project, error) {
	return &models.Project{ID: projectID, TeamID: p.teamID}, nil
}

// ProjectsOfTeam is for tests that write a record and are not about its project:
// every project exists and belongs to teamID. It is exported for the
// services_test package.
func ProjectsOfTeam(teamID string) repositories.ProjectRepository {
	return projectsOfTeam{teamID: teamID}
}
