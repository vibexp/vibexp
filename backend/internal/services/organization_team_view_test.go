package services

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/vibexp/vibexp/internal/contextkeys"
	"github.com/vibexp/vibexp/internal/models"
	"github.com/vibexp/vibexp/internal/repositories"
	"github.com/vibexp/vibexp/internal/repositories/mocks"
)

// teamViewReads is the AdminServiceInterface behind the views; it records what
// was read.
type teamViewReads struct {
	AdminServiceInterface
	read    []string
	filters repositories.AdminProjectFilters
	missing bool
}

func (r *teamViewReads) ListProjects(
	_ context.Context, f repositories.AdminProjectFilters,
) (models.AdminProjectList, error) {
	r.read, r.filters = append(r.read, "list"), f
	return models.AdminProjectList{TotalCount: 1}, nil
}

func teamViewRead[T any](r *teamViewReads, name string, view *T) *T {
	r.read = append(r.read, name)
	if r.missing {
		return nil
	}
	return view
}

func (r *teamViewReads) GetProjectDetail(context.Context, string) (*models.AdminProjectDetail, error) {
	return teamViewRead(r, "project", &models.AdminProjectDetail{
		Name: "API", Description: "text", GitURL: "https://git.example.com", Homepage: "https://example.com",
	}), nil
}

func (r *teamViewReads) GetProjectConfig(context.Context, string) (*models.AdminProjectConfig, error) {
	return teamViewRead(r, "config", &models.AdminProjectConfig{}), nil
}

func (r *teamViewReads) GetProjectCreationMetrics(
	context.Context, string, AdminTimeseriesQuery,
) (*models.AdminProjectCreationMetrics, error) {
	return teamViewRead(r, "creation", &models.AdminProjectCreationMetrics{}), nil
}

func (r *teamViewReads) GetProjectAccessMetrics(
	context.Context, string, AdminTimeseriesQuery,
) (*models.AdminProjectAccessMetrics, error) {
	return teamViewRead(r, "access", &models.AdminProjectAccessMetrics{}), nil
}

// newTeamViews knows an organization "org" with an admin and a member, and four
// teams: "shared", "personal", "foreign" and "broken", whose lookup fails. A
// project has the name of its team.
func newTeamViews(t *testing.T) (*OrganizationTeamViewService, *teamViewReads) {
	t.Helper()
	members := mocks.NewMockOrganizationRepository(t)
	members.EXPECT().GetMember(mock.Anything, "org", mock.Anything).RunAndReturn(
		func(_ context.Context, _, userID string) (*models.OrganizationMember, error) {
			role, ok := map[string]models.OrganizationRole{"admin": roleAdmin, "member": roleMember}[userID]
			if !ok {
				return nil, repositories.ErrOrganizationMemberNotFound
			}
			return &models.OrganizationMember{UserID: userID, Role: role}, nil
		}).Maybe()
	known := map[string]*models.Team{
		"shared":   {ID: "shared", OrganizationID: "org"},
		"personal": {ID: "personal", OrganizationID: "org", IsPersonal: true},
		"foreign":  {ID: "foreign", OrganizationID: "another-org"},
	}
	teams := mocks.NewMockTeamRepository(t)
	teams.EXPECT().GetByID(mock.Anything, mock.Anything).RunAndReturn(
		func(_ context.Context, id string) (*models.Team, error) {
			if id == "broken" {
				return nil, assert.AnError
			}
			if team, ok := known[id]; ok {
				return team, nil
			}
			return nil, repositories.ErrTeamNotFound
		}).Maybe()
	projects := mocks.NewMockAdminRepository(t)
	projects.EXPECT().ProjectTeamID(mock.Anything, mock.Anything).RunAndReturn(
		func(_ context.Context, id string) (string, bool, error) {
			if id == "unreadable" {
				return "", false, assert.AnError
			}
			return id, id != "unknown", nil
		}).Maybe()
	reads := &teamViewReads{}
	return NewOrganizationTeamViewService(OrganizationTeamViewDeps{
		Authorizer: NewOrganizationAuthorizationService(members, nil),
		Teams:      teams, Projects: projects, Admin: reads,
	}), reads
}

// projectCalls runs every method on one project and returns its error.
func projectCalls(ctx context.Context, s *OrganizationTeamViewService, userID, projectID string) map[string]error {
	out := map[string]error{}
	_, out["project"] = s.GetProject(ctx, userID, "org", projectID)
	_, out["config"] = s.GetProjectConfig(ctx, userID, "org", projectID)
	_, out["creation"] = s.GetProjectCreationMetrics(ctx, userID, "org", projectID, AdminTimeseriesQuery{})
	_, out["access"] = s.GetProjectAccessMetrics(ctx, userID, "org", projectID, AdminTimeseriesQuery{})
	return out
}

func TestOrganizationTeamView_Access(t *testing.T) {
	bound := contextkeys.WithCredentialOrganization(context.Background(), "another-org")
	for name, tc := range map[string]struct {
		ctx            context.Context
		caller, target string
		team, project  error
	}{
		"a shared team":            {caller: "admin", target: "shared"},
		"a personal workspace":     {nil, "admin", "personal", repositories.ErrTeamNotFound, ErrOrganizationProjectNotFound},
		"another organization's":   {nil, "admin", "foreign", repositories.ErrTeamNotFound, ErrOrganizationProjectNotFound},
		"an unknown one":           {nil, "admin", "unknown", repositories.ErrTeamNotFound, ErrOrganizationProjectNotFound},
		"a failing lookup":         {nil, "admin", "broken", assert.AnError, assert.AnError},
		"a plain member":           {nil, "member", "shared", ErrPermissionDenied, ErrPermissionDenied},
		"an outsider":              {nil, "stranger", "shared", ErrOrganizationNotFound, ErrOrganizationNotFound},
		"a key bound to elsewhere": {bound, "admin", "shared", ErrOrganizationNotFound, ErrOrganizationNotFound},
	} {
		t.Run(name, func(t *testing.T) {
			ctx := tc.ctx
			if ctx == nil {
				ctx = context.Background()
			}
			svc, reads := newTeamViews(t)
			require.ErrorIs(t, svc.AuthorizeTeam(ctx, tc.caller, "org", tc.target), tc.team)
			for call, err := range projectCalls(ctx, svc, tc.caller, tc.target) {
				require.ErrorIs(t, err, tc.project, call)
			}
			if tc.project != nil {
				assert.Empty(t, reads.read, "read before the check")
			} else {
				assert.ElementsMatch(t, []string{"project", "config", "creation", "access"}, reads.read)
			}
		})
	}
}

func TestOrganizationTeamView_Projects(t *testing.T) {
	ctx := context.Background()
	svc, reads := newTeamViews(t)

	list, err := svc.ListProjects(ctx, "admin", "org", repositories.AdminProjectFilters{Page: 2})
	require.NoError(t, err)
	assert.Equal(t, 1, list.TotalCount)
	org := "org"
	assert.Equal(t, repositories.AdminProjectFilters{Page: 2, SharedInOrganizationID: &org}, reads.filters)
	for caller, want := range map[string]error{"member": ErrPermissionDenied, "stranger": ErrOrganizationNotFound} {
		_, err = svc.ListProjects(ctx, caller, "org", repositories.AdminProjectFilters{})
		require.ErrorIs(t, err, want)
	}
	assert.Equal(t, []string{"list"}, reads.read)

	project, err := svc.GetProject(ctx, "admin", "org", "shared")
	require.NoError(t, err)
	assert.Equal(t, &models.AdminProjectDetail{Name: "API"}, project, "the team's own text is removed")

	reads.missing = true
	for call, err := range projectCalls(ctx, svc, "admin", "shared") {
		require.ErrorIs(t, err, ErrOrganizationProjectNotFound, "deleted since the check: "+call)
	}
	_, err = svc.GetProject(ctx, "admin", "org", "unreadable")
	require.ErrorIs(t, err, assert.AnError)
}

func TestOrganizationTeamView_SharedTeams(t *testing.T) {
	svc, _ := newTeamViews(t)
	got, err := svc.SharedTeams(context.Background(), "org",
		[]string{"shared", "personal", "foreign", "unknown", "shared"})
	require.NoError(t, err)
	assert.Equal(t, map[string]bool{"shared": true, "personal": false, "foreign": false, "unknown": false}, got)

	_, err = svc.SharedTeams(context.Background(), "org", []string{"broken"})
	require.ErrorIs(t, err, assert.AnError)
}
