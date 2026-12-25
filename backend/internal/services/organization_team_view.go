package services

import (
	"context"
	"errors"

	"github.com/vibexp/vibexp/internal/authz"
	"github.com/vibexp/vibexp/internal/models"
	"github.com/vibexp/vibexp/internal/repositories"
)

// ErrOrganizationProjectNotFound is returned for a project that is not in a
// shared team of the organization.
var ErrOrganizationProjectNotFound = errors.New("project not found in the organization")

// OrganizationTeamViewServiceInterface decides what an organization's
// administrators see of its teams and their projects (#1773). Every method that
// takes a userID needs org.team.manage and returns ErrOrganizationNotFound for a
// caller who is not a member.
//
// Only shared teams count. A personal workspace, a team of another organization
// and an unknown one are the same repositories.ErrTeamNotFound, and their
// projects the same ErrOrganizationProjectNotFound.
type OrganizationTeamViewServiceInterface interface {
	// AuthorizeTeam checks that the caller may read the team's configuration.
	AuthorizeTeam(ctx context.Context, userID, organizationID, teamID string) error
	// SharedTeams returns which of the teams are shared teams of the
	// organization. It authorizes nobody.
	SharedTeams(ctx context.Context, organizationID string, teamIDs []string) (map[string]bool, error)
	// ListProjects returns a page of the projects of the organization's shared
	// teams.
	ListProjects(
		ctx context.Context, userID, organizationID string, filters repositories.AdminProjectFilters,
	) (models.AdminProjectList, error)
	// GetProject returns one project. Its description, repository URL and
	// homepage are the team's own text and come back empty.
	GetProject(ctx context.Context, userID, organizationID, projectID string) (*models.AdminProjectDetail, error)
	// GetProjectConfig returns the freshness rules that apply to a project.
	GetProjectConfig(ctx context.Context, userID, organizationID, projectID string) (*models.AdminProjectConfig, error)
	// GetProjectCreationMetrics returns the resources created in a project over
	// time. An invalid range is an *ErrAdminTimeseriesRange.
	GetProjectCreationMetrics(
		ctx context.Context, userID, organizationID, projectID string, q AdminTimeseriesQuery,
	) (*models.AdminProjectCreationMetrics, error)
	// GetProjectAccessMetrics returns the accesses to a project's resources over
	// time. An invalid range is an *ErrAdminTimeseriesRange.
	GetProjectAccessMetrics(
		ctx context.Context, userID, organizationID, projectID string, q AdminTimeseriesQuery,
	) (*models.AdminProjectAccessMetrics, error)
}

// OrganizationTeamViewDeps are the collaborators of OrganizationTeamViewService.
type OrganizationTeamViewDeps struct {
	Authorizer OrganizationAuthorizationServiceInterface
	Teams      repositories.TeamRepository
	Projects   repositories.AdminRepository
	Admin      AdminServiceInterface
}

// OrganizationTeamViewService implements OrganizationTeamViewServiceInterface.
// The reads are the instance administrators', behind the organization's checks.
type OrganizationTeamViewService struct {
	deps OrganizationTeamViewDeps
}

var _ OrganizationTeamViewServiceInterface = (*OrganizationTeamViewService)(nil)

// NewOrganizationTeamViewService creates the service.
func NewOrganizationTeamViewService(deps OrganizationTeamViewDeps) *OrganizationTeamViewService {
	return &OrganizationTeamViewService{deps: deps}
}

func (s *OrganizationTeamViewService) authorize(ctx context.Context, userID, organizationID string) error {
	return s.deps.Authorizer.Can(ctx, userID, organizationID, authz.OrganizationTeamManage)
}

// checkShared returns repositories.ErrTeamNotFound unless the team is a shared
// team of the organization.
func (s *OrganizationTeamViewService) checkShared(ctx context.Context, organizationID, teamID string) error {
	team, err := s.deps.Teams.GetByID(ctx, teamID)
	if err != nil {
		return err
	}
	if team.IsPersonal || team.OrganizationID != organizationID {
		return repositories.ErrTeamNotFound
	}
	return nil
}

// authorizeProject checks the caller, then that the project is in a shared team
// of the organization.
func (s *OrganizationTeamViewService) authorizeProject(
	ctx context.Context, userID, organizationID, projectID string,
) error {
	if err := s.authorize(ctx, userID, organizationID); err != nil {
		return err
	}
	teamID, found, err := s.deps.Projects.ProjectTeamID(ctx, projectID)
	if err != nil {
		return err
	}
	if !found {
		return ErrOrganizationProjectNotFound
	}
	err = s.checkShared(ctx, organizationID, teamID)
	if errors.Is(err, repositories.ErrTeamNotFound) {
		return ErrOrganizationProjectNotFound
	}
	return err
}

// AuthorizeTeam implements OrganizationTeamViewServiceInterface.
func (s *OrganizationTeamViewService) AuthorizeTeam(
	ctx context.Context, userID, organizationID, teamID string,
) error {
	if err := s.authorize(ctx, userID, organizationID); err != nil {
		return err
	}
	return s.checkShared(ctx, organizationID, teamID)
}

// SharedTeams implements OrganizationTeamViewServiceInterface.
func (s *OrganizationTeamViewService) SharedTeams(
	ctx context.Context, organizationID string, teamIDs []string,
) (map[string]bool, error) {
	shared := make(map[string]bool, len(teamIDs))
	for _, id := range teamIDs {
		if _, seen := shared[id]; seen {
			continue
		}
		err := s.checkShared(ctx, organizationID, id)
		if err != nil && !errors.Is(err, repositories.ErrTeamNotFound) {
			return nil, err
		}
		shared[id] = err == nil
	}
	return shared, nil
}

// ListProjects implements OrganizationTeamViewServiceInterface.
func (s *OrganizationTeamViewService) ListProjects(
	ctx context.Context, userID, organizationID string, filters repositories.AdminProjectFilters,
) (models.AdminProjectList, error) {
	if err := s.authorize(ctx, userID, organizationID); err != nil {
		return models.AdminProjectList{}, err
	}
	filters.SharedInOrganizationID = &organizationID
	return s.deps.Admin.ListProjects(ctx, filters)
}

// GetProject implements OrganizationTeamViewServiceInterface.
func (s *OrganizationTeamViewService) GetProject(
	ctx context.Context, userID, organizationID, projectID string,
) (*models.AdminProjectDetail, error) {
	if err := s.authorizeProject(ctx, userID, organizationID, projectID); err != nil {
		return nil, err
	}
	project, err := foundProject(s.deps.Admin.GetProjectDetail(ctx, projectID))
	if err != nil {
		return nil, err
	}
	project.Description, project.GitURL, project.Homepage = "", "", ""
	return project, nil
}

// GetProjectConfig implements OrganizationTeamViewServiceInterface.
func (s *OrganizationTeamViewService) GetProjectConfig(
	ctx context.Context, userID, organizationID, projectID string,
) (*models.AdminProjectConfig, error) {
	if err := s.authorizeProject(ctx, userID, organizationID, projectID); err != nil {
		return nil, err
	}
	return foundProject(s.deps.Admin.GetProjectConfig(ctx, projectID))
}

// GetProjectCreationMetrics implements OrganizationTeamViewServiceInterface.
func (s *OrganizationTeamViewService) GetProjectCreationMetrics(
	ctx context.Context, userID, organizationID, projectID string, q AdminTimeseriesQuery,
) (*models.AdminProjectCreationMetrics, error) {
	if err := s.authorizeProject(ctx, userID, organizationID, projectID); err != nil {
		return nil, err
	}
	return foundProject(s.deps.Admin.GetProjectCreationMetrics(ctx, projectID, q))
}

// GetProjectAccessMetrics implements OrganizationTeamViewServiceInterface.
func (s *OrganizationTeamViewService) GetProjectAccessMetrics(
	ctx context.Context, userID, organizationID, projectID string, q AdminTimeseriesQuery,
) (*models.AdminProjectAccessMetrics, error) {
	if err := s.authorizeProject(ctx, userID, organizationID, projectID); err != nil {
		return nil, err
	}
	return foundProject(s.deps.Admin.GetProjectAccessMetrics(ctx, projectID, q))
}

// foundProject turns the admin reads' nil for an unknown project, one deleted
// since it was authorized, into ErrOrganizationProjectNotFound.
func foundProject[T any](view *T, err error) (*T, error) {
	if err == nil && view == nil {
		return nil, ErrOrganizationProjectNotFound
	}
	return view, err
}
