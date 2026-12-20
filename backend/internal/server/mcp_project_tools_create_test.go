package server

import (
	"context"
	stderrors "errors"
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/vibexp/vibexp/internal/models"
	"github.com/vibexp/vibexp/internal/repositories"
	"github.com/vibexp/vibexp/internal/services"
	"github.com/vibexp/vibexp/internal/services/mocks"
)

const createProjectTestID = "6f1c2b3a-0000-4000-8000-000000000001"

func newCreateProjectTestServer(t *testing.T) (*Server, *mocks.MockProjectServiceInterface) {
	t.Helper()
	srv := newServerWithNullLogger(t)
	srv.config.Frontend.BaseURL = "https://vibexp.example.com/"
	projects := mocks.NewMockProjectServiceInterface(t)
	srv.container = &TestContainer{
		ProjectServiceMock: projects,
		TeamRepositoryMock: stubTeamResolution(t, []models.Team{memberTeam()}),
	}
	return srv, projects
}

func TestCreateProjectTool_Success(t *testing.T) {
	srv, projects := newCreateProjectTestServer(t)
	projects.EXPECT().CreateProject(mock.Anything, testMemberUserID, testTeamUUID,
		mock.MatchedBy(func(req *models.CreateProjectRequest) bool {
			// The team is resolved by the tool, so the request must not redirect it.
			return req.TeamID == nil && req.Name == "App" && req.Slug == "app" &&
				req.Description == "d" && req.GitURL == "https://github.com/acme/app" &&
				req.Homepage == "https://app.example.com"
		})).
		Return(&models.Project{ID: createProjectTestID, TeamID: testTeamUUID, Name: "App", Slug: "app"}, nil)

	result, structured, err := srv.createProject(context.Background(), nil, &CreateProjectParams{
		TeamID: testTeamSlug, Name: "App", Slug: "app", Description: "d",
		GitURL: "https://github.com/acme/app", Homepage: "https://app.example.com",
	}, testMemberUserID)

	require.NoError(t, err)
	require.NotNil(t, result)
	require.False(t, result.IsError, extractText(t, result))
	resp, ok := structured.(*projectWriteResponse)
	require.True(t, ok)
	assert.Equal(t, createProjectTestID, resp.ID)
	assert.Equal(t, "app", resp.Slug)
	assert.Equal(t, "https://vibexp.example.com/teams/"+testTeamUUID+"/projects/app", resp.FullURL)
	assert.Contains(t, extractText(t, result), createProjectTestID)
}

func TestCreateProjectTool_UnknownTeamIsGenericDenial(t *testing.T) {
	srv, _ := newCreateProjectTestServer(t)

	result, _, err := srv.createProject(context.Background(), nil, &CreateProjectParams{
		TeamID: testOtherTeamSlug, Name: "App", Slug: "app",
	}, testMemberUserID)

	require.NoError(t, err)
	require.True(t, result.IsError)
	assert.Equal(t, teamAccessDeniedText, extractText(t, result))
}

func TestCreateProjectTool_ErrorMessages(t *testing.T) {
	existing := &models.Project{ID: createProjectTestID, Slug: "app", GitURL: "https://github.com/acme/app"}
	tests := []struct {
		name    string
		err     error
		want    []string
		notWant string
	}{
		{
			name: "member denied",
			err:  fmt.Errorf("authz: %w", services.ErrPermissionDenied),
			want: []string{"Only team owners and admins can create projects", "Nothing was created"},
		},
		{
			name: "invalid field names the field and the rule",
			err:  fmt.Errorf("%w: slug must be lowercase letters and digits", services.ErrProjectValidation),
			want: []string{"slug must be lowercase letters and digits", "Nothing was created"},
		},
		{
			name: "duplicate git_url names the existing project",
			err:  &services.ProjectConflictError{Field: "git_url", Existing: existing},
			want: []string{"git_url", createProjectTestID, `"app"`, "Use that project"},
		},
		{
			name:    "duplicate slug names the existing project and its git_url",
			err:     &services.ProjectConflictError{Field: "slug", Existing: existing},
			want:    []string{"slug", createProjectTestID, "https://github.com/acme/app", "Choose a different slug"},
			notWant: "instead of creating another",
		},
		{
			name: "slug conflict without a lookup still says so",
			err:  fmt.Errorf("x: %w", repositories.ErrProjectSlugExists),
			want: []string{"slug already exists"},
		},
		{
			name: "git_url conflict without a lookup still says so",
			err:  fmt.Errorf("x: %w", repositories.ErrProjectGitURLExists),
			want: []string{"git_url already exists"},
		},
		{
			name:    "internal error is not leaked",
			err:     stderrors.New("pq: connection refused to 10.0.0.5"),
			want:    []string{"internal error", "Nothing was created"},
			notWant: "10.0.0.5",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv, projects := newCreateProjectTestServer(t)
			projects.EXPECT().CreateProject(mock.Anything, testMemberUserID, testTeamUUID, mock.Anything).
				Return(nil, tt.err)

			result, structured, err := srv.createProject(context.Background(), nil, &CreateProjectParams{
				TeamID: testTeamUUID, Name: "App", Slug: "app",
			}, testMemberUserID)

			require.NoError(t, err)
			assert.Nil(t, structured)
			require.True(t, result.IsError)
			text := extractText(t, result)
			for _, w := range tt.want {
				assert.Contains(t, text, w)
			}
			if tt.notWant != "" {
				assert.NotContains(t, text, tt.notWant)
			}
		})
	}
}

func TestCreateProjectTool_IsRegistered(t *testing.T) {
	assert.Contains(t, registeredMCPToolNames(t), "vibexp_io_create_project")
}
