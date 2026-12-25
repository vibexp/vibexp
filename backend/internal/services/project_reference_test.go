package services

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/vibexp/vibexp/internal/models"
	"github.com/vibexp/vibexp/internal/repositories"
	"github.com/vibexp/vibexp/internal/repositories/mocks"
)

const (
	refUser         = "user-in-both-teams"
	refTeam         = "0a0a0a0a-0000-4000-8000-000000000001"
	refOtherTeam    = "0b0b0b0b-0000-4000-8000-000000000002"
	refProject      = "1a1a1a1a-0000-4000-8000-000000000001"
	refProject2     = "1a1a1a1a-0000-4000-8000-000000000002"
	refOtherProject = "1b1b1b1b-0000-4000-8000-000000000003"
	refUnknown      = "1c1c1c1c-0000-4000-8000-000000000004"
	refBroken       = "1d1d1d1d-0000-4000-8000-000000000005"
	refMalformed    = "not-a-uuid"
)

var errRefDatabase = errors.New("connection refused")

// refProjects is what a user who belongs to BOTH teams sees: the lookup finds
// the other team's project, so only the team comparison can refuse it.
type refProjects struct {
	repositories.ProjectRepository
}

func (refProjects) GetByID(_ context.Context, _, projectID string) (*models.Project, error) {
	switch strings.ToLower(projectID) {
	case refProject, refProject2:
		return &models.Project{ID: projectID, TeamID: refTeam}, nil
	case refOtherProject:
		return &models.Project{ID: projectID, TeamID: refOtherTeam}, nil
	case refUnknown:
		return nil, fmt.Errorf("%w: id=%s", repositories.ErrProjectNotFoundForRepo, projectID)
	default: // refBroken and refMalformed: the query itself fails
		return nil, errRefDatabase
	}
}

type refFeeds struct {
	repositories.FeedRepository
}

func (refFeeds) GetByID(_ context.Context, _, teamID, feedID string) (*models.Feed, error) {
	return &models.Feed{ID: feedID, TeamID: teamID}, nil
}

// refWrites creates a record in refTeam, or updates one stored under current,
// for one resource type. projects may be nil. saves says whether the write must
// reach the repository; the mocks fail the test when it does and should not.
type refWrites struct {
	create func(t *testing.T, projects repositories.ProjectRepository, projectID string, saves bool) error
	update func(t *testing.T, current string, req *string, saves bool) error
}

func times(call *mock.Call, saves bool) {
	if !saves {
		call.Unset()
	}
}

func refResourceTypes() map[string]refWrites {
	ctx, authz, logger := context.Background(), allowAllAuthz{}, slog.New(slog.DiscardHandler)
	title := "changed"
	return map[string]refWrites{
		"prompt": {
			create: func(t *testing.T, projects repositories.ProjectRepository, projectID string, saves bool) error {
				repo := mocks.NewMockPromptRepository(t)
				times(repo.On("Create", mock.Anything, mock.Anything).Return(nil).Once(), saves)
				refs := mocks.NewMockPromptReferenceRepository(t)
				refs.On("DeleteByPromptID", mock.Anything, mock.Anything).Return(nil).Maybe()
				refs.On("CreateBatch", mock.Anything, mock.Anything).Return(nil).Maybe()
				_, err := NewPromptService(PromptServiceDeps{
					Repo: repo, RefRepo: refs, ProjectRepo: projects, Authz: authz, Logger: logger,
				}).CreatePrompt(ctx, refUser, refTeam,
					&models.CreatePromptRequest{Name: "n", Slug: "s", Body: "b", ProjectID: projectID})
				return err
			},
			update: func(t *testing.T, current string, req *string, saves bool) error {
				repo := mocks.NewMockPromptRepository(t)
				repo.On("GetByID", mock.Anything, refUser, refTeam, "id").
					Return(&models.Prompt{ID: "id", TeamID: refTeam, ProjectID: current}, nil)
				times(repo.On("Update", mock.Anything, mock.Anything).Return(nil).Once(), saves)
				_, err := NewPromptService(PromptServiceDeps{
					Repo: repo, ProjectRepo: refProjects{}, Authz: authz, Logger: logger,
				}).UpdatePrompt(ctx, refUser, refTeam, "id", &models.UpdatePromptRequest{Name: &title, ProjectID: req})
				return err
			},
		},
		"artifact": {
			create: func(t *testing.T, projects repositories.ProjectRepository, projectID string, saves bool) error {
				repo := mocks.NewMockArtifactRepository(t)
				times(repo.On("Create", mock.Anything, mock.Anything).Return(nil).Once(), saves)
				_, err := NewArtifactService(ArtifactServiceDeps{
					Repo: repo, ProjectRepo: projects, Authz: authz, Logger: logger,
				}).CreateArtifact(ctx, refUser, refTeam,
					&models.CreateArtifactRequest{Title: "t", Slug: "s", Content: "c", ProjectID: projectID})
				return err
			},
			update: func(t *testing.T, current string, req *string, saves bool) error {
				repo := mocks.NewMockArtifactRepository(t)
				times(repo.On("Update", mock.Anything, mock.Anything).Return(nil).Once(), saves)
				_, err := NewArtifactService(ArtifactServiceDeps{
					Repo: repo, ProjectRepo: refProjects{}, Authz: authz, Logger: logger,
				}).applyAndPersistArtifactUpdate(ctx, refUser,
					&models.Artifact{ID: "id", TeamID: refTeam, ProjectID: current},
					&models.UpdateArtifactRequest{Title: &title, ProjectID: req}, models.ActorTypeHuman)
				return err
			},
		},
		"blueprint": {
			create: func(t *testing.T, projects repositories.ProjectRepository, projectID string, saves bool) error {
				repo := mocks.NewMockBlueprintRepository(t)
				times(repo.On("Create", mock.Anything, mock.Anything).Return(nil).Once(), saves)
				_, err := NewBlueprintService(BlueprintServiceDeps{
					Repo: repo, ProjectRepo: projects, Authz: authz, Logger: logger,
				}).CreateBlueprint(ctx, refUser, refTeam,
					&models.CreateBlueprintRequest{Title: "t", Slug: "s", Content: "c", ProjectID: projectID})
				return err
			},
			update: func(t *testing.T, current string, req *string, saves bool) error {
				repo := mocks.NewMockBlueprintRepository(t)
				times(repo.On("Update", mock.Anything, mock.Anything).Return(nil).Once(), saves)
				_, err := NewBlueprintService(BlueprintServiceDeps{
					Repo: repo, ProjectRepo: refProjects{}, Authz: authz, Logger: logger,
				}).applyAndPersistBlueprintUpdate(ctx, refUser,
					&models.Blueprint{ID: "id", TeamID: refTeam, ProjectID: current, Slug: "s", Type: "general"},
					&models.UpdateBlueprintRequest{Title: &title, ProjectID: req}, models.ActorTypeHuman, nil, nil)
				return err
			},
		},
		"memory": {
			create: func(t *testing.T, projects repositories.ProjectRepository, projectID string, saves bool) error {
				repo := mocks.NewMockMemoryRepository(t)
				times(repo.On("Create", mock.Anything, mock.Anything).Return(nil).Once(), saves)
				_, err := NewMemoryService(MemoryServiceDeps{
					Repo: repo, ProjectRepo: projects, Authz: authz, Logger: logger,
				}).CreateMemory(ctx, refUser, refTeam, &models.CreateMemoryRequest{Text: "t", ProjectID: projectID})
				return err
			},
			update: func(t *testing.T, current string, req *string, saves bool) error {
				repo := mocks.NewMockMemoryRepository(t)
				repo.On("GetByID", mock.Anything, refUser, refTeam, "id").
					Return(&models.Memory{ID: "id", TeamID: refTeam, ProjectID: current}, nil)
				times(repo.On("Update", mock.Anything, mock.Anything).Return(nil).Once(), saves)
				_, err := NewMemoryService(MemoryServiceDeps{
					Repo: repo, ProjectRepo: refProjects{}, Authz: authz, Logger: logger,
				}).UpdateMemory(ctx, refUser, refTeam, "id", &models.UpdateMemoryRequest{Text: &title, ProjectID: req})
				return err
			},
		},
		"feed item": {
			create: func(t *testing.T, projects repositories.ProjectRepository, projectID string, saves bool) error {
				repo := mocks.NewMockFeedItemRepository(t)
				times(repo.On("Create", mock.Anything, mock.Anything).Return(nil).Once(), saves)
				_, err := NewFeedItemService(FeedItemServiceDeps{
					FeedItemRepo: repo, FeedRepo: refFeeds{}, ProjectRepo: projects, Authz: authz, Logger: logger,
				}).CreateFeedItem(ctx, refUser, refTeam, "feed", &models.CreateFeedItemRequest{
					Title: "t", Content: "c", AIAssistantName: "ai", ProjectID: &projectID,
				})
				return err
			},
		},
	}
}

// Every type refuses another team's project with the error it gives for a
// project that does not exist, and stores nothing (#1881).
func TestCreate_ProjectMustBelongToTheTeam(t *testing.T) {
	for name, writes := range refResourceTypes() {
		t.Run(name, func(t *testing.T) {
			require.NoError(t, writes.create(t, refProjects{}, refProject, true))

			for _, projectID := range []string{refOtherProject, refUnknown, refMalformed} {
				err := writes.create(t, refProjects{}, projectID, false)
				require.ErrorIs(t, err, ErrProjectNotInTeam, projectID)
				assert.Equal(t, ErrProjectNotInTeam.Error(), err.Error(), "no detail that tells the cases apart")
			}

			// A failing lookup, or a service built without one, is not the
			// caller's mistake and does not let the write through.
			err := writes.create(t, refProjects{}, refBroken, false)
			require.ErrorIs(t, err, errRefDatabase)
			require.NotErrorIs(t, err, ErrProjectNotInTeam)
			require.ErrorIs(t, writes.create(t, nil, refProject, false), errNoProjectRepository)
		})
	}
}

func TestUpdate_ProjectMustBelongToTheTeam(t *testing.T) {
	id := func(s string) *string { return &s }
	tests := []struct {
		name    string
		current string
		req     *string
		wantErr error
	}{
		{"move within the team", refProject, id(refProject2), nil},
		{"move to another team's project", refProject, id(refOtherProject), ErrProjectNotInTeam},
		{"move to an unknown project", refProject, id(refUnknown), ErrProjectNotInTeam},
		{"lookup fails", refProject, id(refBroken), errRefDatabase},
		// A record stored before the check may point at another team's project.
		{"misplaced record: other fields", refOtherProject, nil, nil},
		{"misplaced record: project repeated", refOtherProject, id(strings.ToUpper(refOtherProject)), nil},
		{"misplaced record: moved home", refOtherProject, id(refProject), nil},
	}
	for name, writes := range refResourceTypes() {
		if writes.update == nil {
			continue // a feed item's project cannot be changed
		}
		for _, tt := range tests {
			t.Run(name+"/"+tt.name, func(t *testing.T) {
				err := writes.update(t, tt.current, tt.req, tt.wantErr == nil)
				if tt.wantErr == nil {
					require.NoError(t, err)
					return
				}
				require.ErrorIs(t, err, tt.wantErr)
			})
		}
	}
}

// The feed has to belong to the team as well; the item must not be stored.
func TestCreateFeedItem_FeedMustBelongToTheTeam(t *testing.T) {
	feeds := mocks.NewMockFeedRepository(t)
	feeds.On("GetByID", mock.Anything, refUser, refTeam, "feed-of-other-team").
		Return(nil, repositories.ErrFeedNotFound).Once()

	req := &models.CreateFeedItemRequest{Title: "t", Content: "c", AIAssistantName: "ai"}
	deps := FeedItemServiceDeps{
		FeedItemRepo: mocks.NewMockFeedItemRepository(t), FeedRepo: feeds,
		Authz: allowAllAuthz{}, Logger: slog.New(slog.DiscardHandler),
	}
	_, err := NewFeedItemService(deps).CreateFeedItem(context.Background(), refUser, refTeam, "feed-of-other-team", req)
	require.ErrorIs(t, err, repositories.ErrFeedNotFound)

	deps.FeedRepo = nil
	_, err = NewFeedItemService(deps).CreateFeedItem(context.Background(), refUser, refTeam, "feed", req)
	require.Error(t, err, "without a feed repository the write is refused, not let through")
}
