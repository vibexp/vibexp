package services

import (
	"context"
	"errors"
	"fmt"
	"log/slog"

	"github.com/google/uuid"

	"github.com/vibexp/vibexp/internal/repositories"
)

// ErrProjectNotInTeam is the one answer for a project_id a record of the team
// must not carry: a project of another team and a project that does not exist
// get the same error, so it does not reveal which projects exist.
var ErrProjectNotInTeam = errors.New("invalid or inaccessible project")

// errNoProjectRepository fails a write closed when a service was built without
// the repository the project check needs.
var errNoProjectRepository = errors.New("project check: no project repository configured")

// checkProjectInTeam returns ErrProjectNotInTeam unless projectID names a
// project of teamID that the user can see. The foreign keys only prove that the
// project exists. Creating and moving artifacts, blueprints and memories go
// through here; prompts, feed items and freshness rules have checks of their
// own. Being a member of the project's own team is not enough:
// the project must belong to the team the record belongs to.
//
// Any other lookup failure is returned as it is: a database outage is not the
// caller's mistake.
func checkProjectInTeam(
	ctx context.Context, projects repositories.ProjectRepository, logger *slog.Logger,
	userID, teamID, projectID string,
) error {
	if projects == nil {
		return errNoProjectRepository
	}

	project, err := projects.GetByID(ctx, userID, projectID)
	if err != nil && !errors.Is(err, repositories.ErrProjectNotFoundForRepo) {
		// The database rejects a malformed ID with an error of its own. It
		// names no project, so it gets the same answer as an unknown one.
		if _, parseErr := uuid.Parse(projectID); parseErr != nil {
			return ErrProjectNotInTeam
		}
		return fmt.Errorf("failed to check the project's team: %w", err)
	}
	if err != nil || project == nil {
		return ErrProjectNotInTeam
	}

	if !sameUUID(project.TeamID, teamID) {
		logger.With(
			"user_id", userID,
			"team_id", teamID,
			"project_id", projectID,
			"project_team_id", project.TeamID,
		).Warn("Refused a project that belongs to another team")
		return ErrProjectNotInTeam
	}
	return nil
}

// checkProjectMove applies checkProjectInTeam to an update that changes the
// project. An update that leaves the project alone, or repeats the current one,
// is not checked: a record stored before this check existed may still point at another
// team's project, and it must stay editable.
func checkProjectMove(
	ctx context.Context, projects repositories.ProjectRepository, logger *slog.Logger,
	userID, teamID, currentProjectID string, requested *string,
) error {
	if requested == nil || sameUUID(*requested, currentProjectID) {
		return nil
	}
	return checkProjectInTeam(ctx, projects, logger, userID, teamID, *requested)
}
