package services

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/vibexp/vibexp/internal/logging/logtest"
	"github.com/vibexp/vibexp/internal/models"
	"github.com/vibexp/vibexp/internal/repositories"
	"github.com/vibexp/vibexp/internal/repositories/mocks"
)

const testOrganizationID = "org-default"

// defaultOrganizationRepo is an OrganizationRepository whose only organization
// is testOrganizationID, with everyone as an admin.
func defaultOrganizationRepo() *mocks.MockOrganizationRepository {
	repo := &mocks.MockOrganizationRepository{}
	repo.EXPECT().GetDefault(mock.Anything).Return(&models.Organization{ID: testOrganizationID}, nil)
	repo.EXPECT().ListForUser(mock.Anything, mock.Anything).
		Return([]models.UserOrganization{{Organization: models.Organization{ID: testOrganizationID}}}, nil)
	repo.EXPECT().GetMember(mock.Anything, testOrganizationID, mock.Anything).
		Return(&models.OrganizationMember{Role: models.OrganizationRoleAdmin}, nil)
	return repo
}

func createTestTeamService(
	teamRepo *mocks.MockTeamRepository,
	teamMemberRepo *mocks.MockTeamMemberRepository,
	userRepo *mocks.MockUserRepository,
) *TeamService {
	return createTestTeamServiceIn(defaultOrganizationRepo(), teamRepo, teamMemberRepo, userRepo)
}

func createTestTeamServiceIn(
	orgRepo *mocks.MockOrganizationRepository,
	teamRepo *mocks.MockTeamRepository,
	teamMemberRepo *mocks.MockTeamMemberRepository,
	userRepo *mocks.MockUserRepository,
) *TeamService {
	logger, _ := logtest.New()
	return NewTeamService(orgRepo, teamRepo, teamMemberRepo, userRepo, NewAuthorizationService(NewTeamAccessResolver(teamMemberRepo), logger), logger,
		WithOrganizationAuthorizer(NewOrganizationAuthorizationService(defaultOrganizationRepo(), nil)))
}

//nolint:funlen // table-driven test with multiple test cases
func TestTeamService_CreateDefaultTeam(t *testing.T) {
	tests := []struct {
		name       string
		userID     string
		setupMock  func(*mocks.MockTeamRepository, *mocks.MockTeamMemberRepository, *mocks.MockOrganizationRepository)
		expectErr  bool
		errMessage string
	}{
		{
			name:   "successful creation",
			userID: "user-123",
			setupMock: func(
				mockTeamRepo *mocks.MockTeamRepository,
				mockTeamMemberRepo *mocks.MockTeamMemberRepository,
				orgRepo *mocks.MockOrganizationRepository,
			) {
				mockTeamRepo.EXPECT().Create(mock.Anything, mock.MatchedBy(func(team *models.Team) bool {
					return team.OrganizationID == testOrganizationID &&
						team.OwnerID == "user-123" &&
						team.Name == "Private Workspace" &&
						team.Slug == "private-workspace" &&
						team.Description == "Your personal workspace for individual projects and resources" &&
						!team.CreatedAt.IsZero() &&
						!team.UpdatedAt.IsZero()
				})).Run(func(_ context.Context, team *models.Team) {
					team.ID = "team-456"
				}).Return(nil).Once()

				orgRepo.EXPECT().SetMissingDefaultTeam(
					mock.Anything, testOrganizationID, "user-123", "team-456",
				).Return(nil).Once()
			},
			expectErr: false,
		},
		{
			name:   "team creation fails",
			userID: "user-123",
			setupMock: func(
				mockTeamRepo *mocks.MockTeamRepository,
				mockTeamMemberRepo *mocks.MockTeamMemberRepository,
				orgRepo *mocks.MockOrganizationRepository,
			) {
				mockTeamRepo.EXPECT().Create(mock.Anything, mock.Anything).Return(
					fmt.Errorf("database error"),
				).Once()
			},
			expectErr:  true,
			errMessage: "failed to create default team",
		},
		{
			name:   "team created but default team update fails - still returns team",
			userID: "user-123",
			setupMock: func(
				mockTeamRepo *mocks.MockTeamRepository,
				mockTeamMemberRepo *mocks.MockTeamMemberRepository,
				orgRepo *mocks.MockOrganizationRepository,
			) {
				mockTeamRepo.EXPECT().Create(mock.Anything, mock.Anything).Run(func(_ context.Context, team *models.Team) {
					team.ID = "team-789"
				}).Return(nil).Once()

				orgRepo.EXPECT().SetMissingDefaultTeam(
					mock.Anything, testOrganizationID, "user-123", "team-789",
				).Return(fmt.Errorf("default team update failed")).Once()
			},
			expectErr: false, // Team creation succeeded, default team update failure is logged but not returned
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mockTeamRepo := mocks.NewMockTeamRepository(t)
			mockTeamMemberRepo := mocks.NewMockTeamMemberRepository(t)
			orgRepo := mocks.NewMockOrganizationRepository(t)
			orgRepo.EXPECT().GetDefault(mock.Anything).Return(&models.Organization{ID: testOrganizationID}, nil)
			tt.setupMock(mockTeamRepo, mockTeamMemberRepo, orgRepo)

			service := createTestTeamServiceIn(orgRepo, mockTeamRepo, mockTeamMemberRepo, nil)
			result, err := service.CreateDefaultTeam(context.Background(), tt.userID)

			if tt.expectErr {
				assert.Error(t, err)
				assert.Contains(t, err.Error(), tt.errMessage)
				assert.Nil(t, result)
			} else {
				assert.NoError(t, err)
				assert.NotNil(t, result)
				assert.Equal(t, tt.userID, result.OwnerID)
				assert.Equal(t, "Private Workspace", result.Name)
				assert.Equal(t, "private-workspace", result.Slug)
				assert.NotZero(t, result.CreatedAt)
				assert.NotZero(t, result.UpdatedAt)
			}
		})
	}
}

func TestTeamService_GetTeamByOwnerID(t *testing.T) {
	tests := []struct {
		name       string
		ownerID    string
		setupMock  func(*mocks.MockTeamRepository)
		expectErr  bool
		errMessage string
	}{
		{
			name:    "successful get",
			ownerID: "user-123",
			setupMock: func(mockTeamRepo *mocks.MockTeamRepository) {
				mockTeamRepo.EXPECT().GetByOwnerID(mock.Anything, "user-123").Return(&models.Team{
					ID:          "team-456",
					OwnerID:     "user-123",
					Name:        "Private Workspace",
					Slug:        "private-workspace",
					Description: "Your personal workspace for individual projects and resources",
				}, nil).Once()
			},
			expectErr: false,
		},
		{
			name:    "team not found",
			ownerID: "user-nonexistent",
			setupMock: func(mockTeamRepo *mocks.MockTeamRepository) {
				mockTeamRepo.EXPECT().GetByOwnerID(mock.Anything, "user-nonexistent").Return(
					nil, fmt.Errorf("team not found"),
				).Once()
			},
			expectErr:  true,
			errMessage: "failed to get team by owner ID",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mockTeamRepo := mocks.NewMockTeamRepository(t)
			mockTeamMemberRepo := mocks.NewMockTeamMemberRepository(t)
			mockUserRepo := mocks.NewMockUserRepository(t)
			tt.setupMock(mockTeamRepo)

			service := createTestTeamService(mockTeamRepo, mockTeamMemberRepo, mockUserRepo)
			result, err := service.GetTeamByOwnerID(context.Background(), tt.ownerID)

			if tt.expectErr {
				assert.Error(t, err)
				assert.Contains(t, err.Error(), tt.errMessage)
				assert.Nil(t, result)
			} else {
				assert.NoError(t, err)
				assert.NotNil(t, result)
				assert.Equal(t, tt.ownerID, result.OwnerID)
			}
		})
	}
}

func TestNewTeamService_NilLogger(t *testing.T) {
	mockTeamRepo := mocks.NewMockTeamRepository(t)
	mockTeamMemberRepo := mocks.NewMockTeamMemberRepository(t)
	mockUserRepo := mocks.NewMockUserRepository(t)

	service := NewTeamService(defaultOrganizationRepo(), mockTeamRepo, mockTeamMemberRepo, mockUserRepo, NewAuthorizationService(NewTeamAccessResolver(mockTeamMemberRepo), nil), nil)

	assert.NotNil(t, service)
	assert.NotNil(t, service.logger)
}

//nolint:funlen // table-driven test with multiple test cases
func TestTeamService_CreateTeam(t *testing.T) {
	tests := []struct {
		name       string
		userID     string
		req        *models.CreateTeamRequest
		setupMock  func(*mocks.MockTeamRepository, *mocks.MockTeamMemberRepository, *mocks.MockUserRepository)
		expectErr  bool
		errMessage string
	}{
		{
			name:   "successful creation",
			userID: "user-123",
			req: &models.CreateTeamRequest{
				Name:        "Development Team",
				Description: "Team for developers",
			},
			setupMock: func(
				mockTeamRepo *mocks.MockTeamRepository,
				mockTeamMemberRepo *mocks.MockTeamMemberRepository,
				mockUserRepo *mocks.MockUserRepository,
			) {
				mockTeamRepo.EXPECT().IsSlugTaken(mock.Anything, testOrganizationID, "development-team", "").Return(false, nil).Once()

				mockTeamRepo.EXPECT().Create(mock.Anything, mock.MatchedBy(func(team *models.Team) bool {
					return team.OrganizationID == testOrganizationID &&
						team.OwnerID == "user-123" &&
						team.Name == "Development Team" &&
						team.Slug == "development-team" &&
						team.Description == "Team for developers"
				})).Run(func(_ context.Context, team *models.Team) {
					team.ID = "team-456"
				}).Return(nil).Once()

			},
			expectErr: false,
		},
		{
			name:   "slug collision - generates unique slug",
			userID: "user-123",
			req: &models.CreateTeamRequest{
				Name: "Test Team",
			},
			setupMock: func(
				mockTeamRepo *mocks.MockTeamRepository,
				mockTeamMemberRepo *mocks.MockTeamMemberRepository,
				mockUserRepo *mocks.MockUserRepository,
			) {
				// First slug exists
				mockTeamRepo.EXPECT().IsSlugTaken(
					mock.Anything, mock.Anything, "test-team", "",
				).Return(true, nil).Once()

				// Checking for unique slugs
				mockTeamRepo.EXPECT().IsSlugTaken(mock.Anything, testOrganizationID, "test-team-1", "").Return(false, nil).Once()

				mockTeamRepo.EXPECT().Create(mock.Anything, mock.MatchedBy(func(team *models.Team) bool {
					return team.Slug == "test-team-1"
				})).Run(func(_ context.Context, team *models.Team) {
					team.ID = "team-new"
				}).Return(nil).Once()

			},
			expectErr: false,
		},
		{
			name:   "team creation fails",
			userID: "user-123",
			req: &models.CreateTeamRequest{
				Name: "Test Team",
			},
			setupMock: func(
				mockTeamRepo *mocks.MockTeamRepository,
				mockTeamMemberRepo *mocks.MockTeamMemberRepository,
				mockUserRepo *mocks.MockUserRepository,
			) {
				mockTeamRepo.EXPECT().IsSlugTaken(mock.Anything, testOrganizationID, "test-team", "").Return(false, nil).Once()

				mockTeamRepo.EXPECT().Create(mock.Anything, mock.Anything).Return(
					fmt.Errorf("database error"),
				).Once()
			},
			expectErr:  true,
			errMessage: "failed to create team",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mockTeamRepo := mocks.NewMockTeamRepository(t)
			mockTeamMemberRepo := mocks.NewMockTeamMemberRepository(t)
			mockUserRepo := mocks.NewMockUserRepository(t)
			tt.setupMock(mockTeamRepo, mockTeamMemberRepo, mockUserRepo)

			service := createTestTeamService(mockTeamRepo, mockTeamMemberRepo, mockUserRepo)
			result, err := service.CreateTeam(context.Background(), tt.userID, tt.req)

			if tt.expectErr {
				assert.Error(t, err)
				assert.Contains(t, err.Error(), tt.errMessage)
				assert.Nil(t, result)
			} else {
				assert.NoError(t, err)
				assert.NotNil(t, result)
				assert.Equal(t, tt.userID, result.OwnerID)
				assert.Equal(t, tt.req.Name, result.Name)
			}
		})
	}
}

//nolint:funlen // table-driven test with multiple test cases
func TestTeamService_GetTeam(t *testing.T) {
	tests := []struct {
		name                string
		userID              string
		teamID              string
		setupMock           func(*mocks.MockTeamRepository)
		setupTeamMemberMock func(*mocks.MockTeamMemberRepository)
		expectErr           bool
		errMessage          string
		expectedRole        string
	}{
		{
			name:   "successful get - owner access",
			userID: "user-123",
			teamID: "team-456",
			setupMock: func(mockTeamRepo *mocks.MockTeamRepository) {
				mockTeamRepo.EXPECT().GetByID(mock.Anything, "team-456").Return(&models.Team{
					ID:          "team-456",
					OwnerID:     "user-123",
					Name:        "Private Workspace",
					Slug:        "private-workspace",
					Description: "Test team",
				}, nil).Once()
			},
			setupTeamMemberMock: func(mockTeamMemberRepo *mocks.MockTeamMemberRepository) {
				mockTeamMemberRepo.EXPECT().GetByTeamAndUser(mock.Anything, "team-456", "user-123").Return(&models.TeamMember{
					TeamID: "team-456",
					UserID: "user-123",
					Role:   models.TeamMemberRoleOwner,
				}, nil).Once()
			},
			expectErr:    false,
			expectedRole: "owner",
		},
		{
			name:   "team not found",
			userID: "user-123",
			teamID: "team-nonexistent",
			setupMock: func(mockTeamRepo *mocks.MockTeamRepository) {
				mockTeamRepo.EXPECT().GetByID(mock.Anything, "team-nonexistent").Return(
					nil, fmt.Errorf("team not found"),
				).Once()
			},
			setupTeamMemberMock: func(mockTeamMemberRepo *mocks.MockTeamMemberRepository) {
				// No mock needed as GetByID fails first
			},
			expectErr:  true,
			errMessage: "team not found",
		},
		{
			name:   "unauthorized - not a member",
			userID: "user-123",
			teamID: "team-456",
			setupMock: func(mockTeamRepo *mocks.MockTeamRepository) {
				mockTeamRepo.EXPECT().GetByID(mock.Anything, "team-456").Return(&models.Team{
					ID:      "team-456",
					OwnerID: "user-different",
					Name:    "Someone Else's Team",
				}, nil).Once()
			},
			setupTeamMemberMock: func(mockTeamMemberRepo *mocks.MockTeamMemberRepository) {
				// User is not a member of this team
				mockTeamMemberRepo.EXPECT().GetByTeamAndUser(mock.Anything, "team-456", "user-123").Return(
					nil, fmt.Errorf("member not found"),
				).Once()
			},
			expectErr:  true,
			errMessage: "team not found",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mockTeamRepo := mocks.NewMockTeamRepository(t)
			mockTeamMemberRepo := mocks.NewMockTeamMemberRepository(t)
			mockUserRepo := mocks.NewMockUserRepository(t)
			tt.setupMock(mockTeamRepo)
			if tt.setupTeamMemberMock != nil {
				tt.setupTeamMemberMock(mockTeamMemberRepo)
			}

			service := createTestTeamService(mockTeamRepo, mockTeamMemberRepo, mockUserRepo)
			result, err := service.GetTeam(context.Background(), tt.userID, tt.teamID)

			if tt.expectErr {
				assert.Error(t, err)
				assert.Contains(t, err.Error(), tt.errMessage)
				assert.Nil(t, result)
			} else {
				assert.NoError(t, err)
				assert.NotNil(t, result)
				assert.Equal(t, tt.teamID, result.ID)
				assert.Equal(t, tt.expectedRole, result.Role)
			}
		})
	}
}

//nolint:funlen // table-driven test with multiple test cases
func TestTeamService_UpdateTeam(t *testing.T) {
	newName := "Updated Team Name"
	newDesc := "Updated description"

	tests := []struct {
		name                string
		userID              string
		teamID              string
		req                 *models.UpdateTeamRequest
		setupMock           func(*mocks.MockTeamRepository)
		setupTeamMemberMock func(*mocks.MockTeamMemberRepository)
		expectErr           bool
		errMessage          string
	}{
		{
			name:   "successful update - name only",
			userID: "user-123",
			teamID: "team-456",
			req: &models.UpdateTeamRequest{
				Name: &newName,
			},
			setupMock: func(mockTeamRepo *mocks.MockTeamRepository) {
				mockTeamRepo.EXPECT().GetByID(mock.Anything, "team-456").Return(&models.Team{
					ID:          "team-456",
					OwnerID:     "user-123",
					Name:        "Old Name",
					Slug:        "old-name",
					Description: "Old desc",
				}, nil).Once()

				mockTeamRepo.EXPECT().IsSlugTaken(
					mock.Anything, mock.Anything, "updated-team-name", "team-456",
				).Return(false, nil).Once()

				mockTeamRepo.EXPECT().Update(mock.Anything, mock.MatchedBy(func(team *models.Team) bool {
					return team.Name == "Updated Team Name" && team.Slug == "updated-team-name"
				})).Return(nil).Once()
			},
			setupTeamMemberMock: func(mockTeamMemberRepo *mocks.MockTeamMemberRepository) {
				mockTeamMemberRepo.EXPECT().GetByTeamAndUser(mock.Anything, "team-456", "user-123").Return(&models.TeamMember{
					TeamID: "team-456",
					UserID: "user-123",
					Role:   models.TeamMemberRoleOwner,
				}, nil).Once()
			},
			expectErr: false,
		},
		{
			name:   "successful update - description only",
			userID: "user-123",
			teamID: "team-456",
			req: &models.UpdateTeamRequest{
				Description: &newDesc,
			},
			setupMock: func(mockTeamRepo *mocks.MockTeamRepository) {
				mockTeamRepo.EXPECT().GetByID(mock.Anything, "team-456").Return(&models.Team{
					ID:          "team-456",
					OwnerID:     "user-123",
					Name:        "Existing Name",
					Slug:        "existing-name",
					Description: "Old desc",
				}, nil).Once()

				mockTeamRepo.EXPECT().Update(mock.Anything, mock.MatchedBy(func(team *models.Team) bool {
					return team.Description == "Updated description"
				})).Return(nil).Once()
			},
			setupTeamMemberMock: func(mockTeamMemberRepo *mocks.MockTeamMemberRepository) {
				mockTeamMemberRepo.EXPECT().GetByTeamAndUser(mock.Anything, "team-456", "user-123").Return(&models.TeamMember{
					TeamID: "team-456",
					UserID: "user-123",
					Role:   models.TeamMemberRoleOwner,
				}, nil).Once()
			},
			expectErr: false,
		},
		{
			name:   "team not found",
			userID: "user-123",
			teamID: "team-nonexistent",
			req: &models.UpdateTeamRequest{
				Name: &newName,
			},
			setupMock: func(mockTeamRepo *mocks.MockTeamRepository) {
				mockTeamRepo.EXPECT().GetByID(mock.Anything, "team-nonexistent").Return(
					nil, fmt.Errorf("team not found"),
				).Once()
			},
			setupTeamMemberMock: func(mockTeamMemberRepo *mocks.MockTeamMemberRepository) {
				// No mock needed as GetByID fails first
			},
			expectErr:  true,
			errMessage: "team not found",
		},
		{
			// Behavior change (epic #220): a non-owner ADMIN may now update the
			// team. Authorization asks team_members.role, not the owner_id
			// column, so being a non-owner is no longer disqualifying.
			name:   "admin who is not the owner may update",
			userID: "user-123",
			teamID: "team-456",
			req: &models.UpdateTeamRequest{
				Description: &newDesc,
			},
			setupMock: func(mockTeamRepo *mocks.MockTeamRepository) {
				mockTeamRepo.EXPECT().GetByID(mock.Anything, "team-456").Return(&models.Team{
					ID:          "team-456",
					OwnerID:     "user-different",
					Name:        "Old Name",
					Slug:        "old-name",
					Description: "Old desc",
				}, nil).Once()

				mockTeamRepo.EXPECT().Update(mock.Anything, mock.MatchedBy(func(team *models.Team) bool {
					// The team keeps its real owner; the admin is not written in.
					return team.OwnerID == "user-different" && team.Description == newDesc
				})).Return(nil).Once()
			},
			setupTeamMemberMock: func(mockTeamMemberRepo *mocks.MockTeamMemberRepository) {
				mockTeamMemberRepo.EXPECT().GetByTeamAndUser(mock.Anything, "team-456", "user-123").Return(&models.TeamMember{
					TeamID: "team-456",
					UserID: "user-123",
					Role:   models.TeamMemberRoleAdmin,
				}, nil).Once()
			},
			expectErr: false,
		},
		{
			name:   "plain member may not update",
			userID: "user-123",
			teamID: "team-456",
			req: &models.UpdateTeamRequest{
				Name: &newName,
			},
			setupMock: func(mockTeamRepo *mocks.MockTeamRepository) {
				mockTeamRepo.EXPECT().GetByID(mock.Anything, "team-456").Return(&models.Team{
					ID:      "team-456",
					OwnerID: "user-different",
				}, nil).Once()
			},
			setupTeamMemberMock: func(mockTeamMemberRepo *mocks.MockTeamMemberRepository) {
				mockTeamMemberRepo.EXPECT().GetByTeamAndUser(mock.Anything, "team-456", "user-123").Return(&models.TeamMember{
					TeamID: "team-456",
					UserID: "user-123",
					Role:   models.TeamMemberRoleMember,
				}, nil).Once()
			},
			expectErr:  true,
			errMessage: "permission denied",
		},
		{
			name:   "non-member may not update",
			userID: "user-123",
			teamID: "team-456",
			req: &models.UpdateTeamRequest{
				Name: &newName,
			},
			setupMock: func(mockTeamRepo *mocks.MockTeamRepository) {
				mockTeamRepo.EXPECT().GetByID(mock.Anything, "team-456").Return(&models.Team{
					ID:      "team-456",
					OwnerID: "user-different",
				}, nil).Once()
			},
			setupTeamMemberMock: func(mockTeamMemberRepo *mocks.MockTeamMemberRepository) {
				mockTeamMemberRepo.EXPECT().GetByTeamAndUser(mock.Anything, "team-456", "user-123").
					Return(nil, repositories.ErrTeamMemberNotFound).Once()
			},
			expectErr:  true,
			errMessage: "team not found",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mockTeamRepo := mocks.NewMockTeamRepository(t)
			mockTeamMemberRepo := mocks.NewMockTeamMemberRepository(t)
			mockUserRepo := mocks.NewMockUserRepository(t)
			tt.setupMock(mockTeamRepo)
			if tt.setupTeamMemberMock != nil {
				tt.setupTeamMemberMock(mockTeamMemberRepo)
			}

			service := createTestTeamService(mockTeamRepo, mockTeamMemberRepo, mockUserRepo)
			result, err := service.UpdateTeam(context.Background(), tt.userID, tt.teamID, tt.req)

			if tt.expectErr {
				assert.Error(t, err)
				assert.Contains(t, err.Error(), tt.errMessage)
				assert.Nil(t, result)
			} else {
				assert.NoError(t, err)
				assert.NotNil(t, result)
			}
		})
	}
}

//nolint:funlen // table-driven test with multiple test cases
func TestTeamService_DeleteTeam(t *testing.T) {
	defaultTeamID := "default-team-123"

	tests := []struct {
		name       string
		userID     string
		teamID     string
		setupMock  func(*mocks.MockTeamRepository, *mocks.MockTeamMemberRepository, *mocks.MockOrganizationRepository)
		expectErr  bool
		errMessage string
	}{
		// NOTE: This test is deprecated - use TestTeamService_DeleteTeam_Success instead
		// Keeping for backwards compatibility but will fail due to new subscription checks
		{
			name:   "successful delete",
			userID: "user-123",
			teamID: "team-456",
			setupMock: func(
				mockTeamRepo *mocks.MockTeamRepository,
				mockTeamMemberRepo *mocks.MockTeamMemberRepository,
				orgRepo *mocks.MockOrganizationRepository,
			) {
				mockTeamRepo.EXPECT().GetByID(mock.Anything, "team-456").Return(&models.Team{
					ID: "team-456", OrganizationID: testOrganizationID,
					OwnerID:    "user-123",
					IsPersonal: false,
				}, nil).Once()

				// Mock for GetTeam's role population
				mockTeamMemberRepo.EXPECT().GetByTeamAndUser(mock.Anything, "team-456", "user-123").Return(&models.TeamMember{
					TeamID: "team-456",
					UserID: "user-123",
					Role:   models.TeamMemberRoleOwner,
				}, nil).Once()

				orgRepo.EXPECT().GetMember(mock.Anything, testOrganizationID, "user-123").Return(&models.OrganizationMember{
					DefaultTeamID: &defaultTeamID, // Different team is default
				}, nil).Once()

				mockTeamMemberRepo.EXPECT().GetByTeamID(mock.Anything, "team-456").Return(
					[]models.TeamMember{{TeamID: "team-456", UserID: "user-123"}}, nil,
				).Once()

				mockTeamRepo.EXPECT().Delete(mock.Anything, "user-123", "team-456").Return(nil).Once()
			},
			expectErr: false,
		},
		{
			name:   "cannot delete default team",
			userID: "user-123",
			teamID: "team-456",
			setupMock: func(
				mockTeamRepo *mocks.MockTeamRepository,
				mockTeamMemberRepo *mocks.MockTeamMemberRepository,
				orgRepo *mocks.MockOrganizationRepository,
			) {
				teamID := "team-456"
				mockTeamRepo.EXPECT().GetByID(mock.Anything, "team-456").Return(&models.Team{
					ID: "team-456", OrganizationID: testOrganizationID,
					OwnerID: "user-123",
				}, nil).Once()

				// Mock for GetTeam's role population
				mockTeamMemberRepo.EXPECT().GetByTeamAndUser(mock.Anything, "team-456", "user-123").Return(&models.TeamMember{
					TeamID: "team-456",
					UserID: "user-123",
					Role:   models.TeamMemberRoleOwner,
				}, nil).Once()

				orgRepo.EXPECT().GetMember(mock.Anything, testOrganizationID, "user-123").Return(&models.OrganizationMember{
					DefaultTeamID: &teamID, // This team is default
				}, nil).Once()
			},
			expectErr:  true,
			errMessage: "cannot delete default team",
		},
		{
			name:   "team not found",
			userID: "user-123",
			teamID: "team-nonexistent",
			setupMock: func(
				mockTeamRepo *mocks.MockTeamRepository,
				mockTeamMemberRepo *mocks.MockTeamMemberRepository,
				orgRepo *mocks.MockOrganizationRepository,
			) {
				mockTeamRepo.EXPECT().GetByID(mock.Anything, "team-nonexistent").Return(
					nil, fmt.Errorf("team not found"),
				).Once()
			},
			expectErr:  true,
			errMessage: "team not found",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mockTeamRepo := mocks.NewMockTeamRepository(t)
			mockTeamMemberRepo := mocks.NewMockTeamMemberRepository(t)
			orgRepo := mocks.NewMockOrganizationRepository(t)
			tt.setupMock(mockTeamRepo, mockTeamMemberRepo, orgRepo)

			logger, _ := logtest.New()
			service := NewTeamService(
				orgRepo, mockTeamRepo, mockTeamMemberRepo, nil,
				NewAuthorizationService(NewTeamAccessResolver(mockTeamMemberRepo), logger), logger)
			err := service.DeleteTeam(context.Background(), tt.userID, tt.teamID)

			if tt.expectErr {
				assert.Error(t, err)
				assert.Contains(t, err.Error(), tt.errMessage)
			} else {
				assert.NoError(t, err)
			}
		})
	}
}

//nolint:funlen // table-driven test with multiple test cases
func TestTeamService_ListTeams(t *testing.T) {
	tests := []struct {
		name       string
		userID     string
		page       int
		pageSize   int
		setupMock  func(*mocks.MockTeamRepository, *mocks.MockTeamMemberRepository)
		expectErr  bool
		errMessage string
	}{
		{
			name:     "successful list",
			userID:   "user-123",
			page:     1,
			pageSize: 20,
			setupMock: func(mockTeamRepo *mocks.MockTeamRepository, mockTeamMemberRepo *mocks.MockTeamMemberRepository) {
				mockTeamRepo.EXPECT().ListByUserID(mock.Anything, "user-123", "", 20, 0).Return(
					[]models.Team{
						{ID: "team-1", OwnerID: "user-123", Name: "Team 1"},
						{ID: "team-2", OwnerID: "user-123", Name: "Team 2"},
					}, 2, nil,
				).Once()

				// Mock GetByTeamAndUser for team-1
				mockTeamMemberRepo.EXPECT().GetByTeamAndUser(mock.Anything, "team-1", "user-123").Return(
					&models.TeamMember{
						ID:     "member-1",
						TeamID: "team-1",
						UserID: "user-123",
						Role:   models.TeamMemberRoleOwner,
					}, nil,
				).Once()

				// Mock GetByTeamID for team-1
				mockTeamMemberRepo.EXPECT().GetByTeamID(mock.Anything, "team-1").Return(
					[]models.TeamMember{
						{ID: "member-1", TeamID: "team-1", UserID: "user-123", Role: models.TeamMemberRoleOwner},
					}, nil,
				).Once()

				// Mock GetByTeamAndUser for team-2
				mockTeamMemberRepo.EXPECT().GetByTeamAndUser(mock.Anything, "team-2", "user-123").Return(
					&models.TeamMember{
						ID:     "member-2",
						TeamID: "team-2",
						UserID: "user-123",
						Role:   models.TeamMemberRoleOwner,
					}, nil,
				).Once()

				// Mock GetByTeamID for team-2
				mockTeamMemberRepo.EXPECT().GetByTeamID(mock.Anything, "team-2").Return(
					[]models.TeamMember{
						{ID: "member-2", TeamID: "team-2", UserID: "user-123", Role: models.TeamMemberRoleOwner},
						{ID: "member-3", TeamID: "team-2", UserID: "user-456", Role: models.TeamMemberRoleMember},
					}, nil,
				).Once()
			},
			expectErr: false,
		},
		{
			name:     "pagination - page 2",
			userID:   "user-123",
			page:     2,
			pageSize: 10,
			setupMock: func(mockTeamRepo *mocks.MockTeamRepository, mockTeamMemberRepo *mocks.MockTeamMemberRepository) {
				mockTeamRepo.EXPECT().ListByUserID(mock.Anything, "user-123", "", 10, 10).Return(
					[]models.Team{}, 15, nil,
				).Once()
			},
			expectErr: false,
		},
		{
			name:     "invalid page defaults to 1",
			userID:   "user-123",
			page:     0,
			pageSize: 20,
			setupMock: func(mockTeamRepo *mocks.MockTeamRepository, mockTeamMemberRepo *mocks.MockTeamMemberRepository) {
				mockTeamRepo.EXPECT().ListByUserID(mock.Anything, "user-123", "", 20, 0).Return(
					[]models.Team{}, 0, nil,
				).Once()
			},
			expectErr: false,
		},
		{
			name:     "database error",
			userID:   "user-123",
			page:     1,
			pageSize: 20,
			setupMock: func(mockTeamRepo *mocks.MockTeamRepository, mockTeamMemberRepo *mocks.MockTeamMemberRepository) {
				mockTeamRepo.EXPECT().ListByUserID(mock.Anything, "user-123", "", 20, 0).Return(
					nil, 0, fmt.Errorf("database error"),
				).Once()
			},
			expectErr:  true,
			errMessage: "failed to list teams",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mockTeamRepo := mocks.NewMockTeamRepository(t)
			mockTeamMemberRepo := mocks.NewMockTeamMemberRepository(t)
			mockUserRepo := mocks.NewMockUserRepository(t)
			tt.setupMock(mockTeamRepo, mockTeamMemberRepo)

			service := createTestTeamService(mockTeamRepo, mockTeamMemberRepo, mockUserRepo)
			result, err := service.ListTeams(context.Background(), tt.userID, tt.page, tt.pageSize)

			if tt.expectErr {
				assert.Error(t, err)
				assert.Contains(t, err.Error(), tt.errMessage)
				assert.Nil(t, result)
			} else {
				assert.NoError(t, err)
				assert.NotNil(t, result)
			}
		})
	}
}

func TestGenerateSlug(t *testing.T) {
	tests := []struct {
		name     string
		input    string
		expected string
	}{
		{name: "simple name", input: "Private Workspace", expected: "private-workspace"},
		{name: "with numbers", input: "Team 123", expected: "team-123"},
		{name: "special characters", input: "Team @#$% Test!", expected: "team-test"},
		{name: "multiple spaces", input: "My   Team", expected: "my-team"},
		{name: "leading/trailing spaces", input: "  Private Workspace  ", expected: "private-workspace"},
		{name: "empty string", input: "", expected: "team"},
		{name: "only special chars", input: "!@#$%", expected: "team"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := generateSlug(tt.input)
			assert.Equal(t, tt.expected, result)
		})
	}
}

// TestTeamService_CreateDefaultTeam_IsPersonalFlag tests that default teams are marked as personal
func TestTeamService_CreateDefaultTeam_IsPersonalFlag(t *testing.T) {
	mockTeamRepo := &mocks.MockTeamRepository{}
	mockTeamMemberRepo := &mocks.MockTeamMemberRepository{}
	mockUserRepo := &mocks.MockUserRepository{}
	orgRepo := defaultOrganizationRepo()

	service := createTestTeamServiceIn(orgRepo, mockTeamRepo, mockTeamMemberRepo, mockUserRepo)

	userID := "user-123"

	// Mock: Create team - verify IsPersonal is true
	mockTeamRepo.EXPECT().Create(mock.Anything, mock.MatchedBy(func(team *models.Team) bool {
		return team.OwnerID == userID &&
			team.IsPersonal == true // Verify personal flag is set
	})).Run(func(_ context.Context, team *models.Team) {
		team.ID = "team-456"
	}).Return(nil).Once()

	// Mock: Create team member

	// Mock: Set the member's default team
	orgRepo.EXPECT().SetMissingDefaultTeam(mock.Anything, testOrganizationID, userID, "team-456").Return(nil).Once()

	// Execute
	team, err := service.CreateDefaultTeam(context.Background(), userID)

	// Assert
	assert.NoError(t, err)
	assert.NotNil(t, team)
	assert.Equal(t, "team-456", team.ID)
	assert.True(t, team.IsPersonal, "Default team should be marked as personal workspace")

	mockTeamRepo.AssertExpectations(t)
	mockTeamMemberRepo.AssertExpectations(t)
	mockUserRepo.AssertExpectations(t)
}

// TestTeamService_CreateTeam_IsPersonalFlag tests that manually created teams are NOT personal
func TestTeamService_CreateTeam_IsPersonalFlag(t *testing.T) {
	mockTeamRepo := &mocks.MockTeamRepository{}
	mockTeamMemberRepo := &mocks.MockTeamMemberRepository{}
	mockUserRepo := &mocks.MockUserRepository{}

	service := createTestTeamService(mockTeamRepo, mockTeamMemberRepo, mockUserRepo)

	userID := "user-123"
	req := &models.CreateTeamRequest{
		Name:        "My Collaborative Team",
		Description: "Team for collaboration",
	}

	// Mock: Check if slug exists (doesn't exist)
	mockTeamRepo.EXPECT().IsSlugTaken(mock.Anything, testOrganizationID, "my-collaborative-team", "").Return(false, nil).Once()

	// Mock: Create team - verify IsPersonal is false
	mockTeamRepo.EXPECT().Create(mock.Anything, mock.MatchedBy(func(team *models.Team) bool {
		return team.OwnerID == userID &&
			team.Name == "My Collaborative Team" &&
			team.IsPersonal == false // Verify personal flag is NOT set
	})).Run(func(_ context.Context, team *models.Team) {
		team.ID = "team-789"
	}).Return(nil).Once()

	// Mock: Create team member

	// Execute
	team, err := service.CreateTeam(context.Background(), userID, req)

	// Assert
	assert.NoError(t, err)
	assert.NotNil(t, team)
	assert.Equal(t, "team-789", team.ID)
	assert.False(t, team.IsPersonal, "Manually created team should NOT be marked as personal workspace")

	mockTeamRepo.AssertExpectations(t)
	mockTeamMemberRepo.AssertExpectations(t)
}

// Tests for DeleteTeam

// When the delete fails the owner is still a member and can get at the team: the
// membership goes with the team, not before it.
func TestTeamService_DeleteTeam_FailureKeepsTheOwnersMembership(t *testing.T) {
	const userID, teamID = "user-123", "team-456"
	ctx := context.Background()
	teamRepo := mocks.NewMockTeamRepository(t)
	memberRepo := mocks.NewMockTeamMemberRepository(t)
	orgRepo := mocks.NewMockOrganizationRepository(t)
	logger, _ := logtest.New()
	service := NewTeamService(
		orgRepo, teamRepo, memberRepo, nil,
		NewAuthorizationService(NewTeamAccessResolver(memberRepo), logger), logger)

	owner := models.TeamMember{TeamID: teamID, UserID: userID, Role: models.TeamMemberRoleOwner}
	teamRepo.EXPECT().GetByID(ctx, teamID).Return(
		&models.Team{ID: teamID, OwnerID: userID, OrganizationID: testOrganizationID}, nil)
	memberRepo.EXPECT().GetByTeamAndUser(ctx, teamID, userID).Return(&owner, nil)
	orgRepo.EXPECT().GetMember(ctx, testOrganizationID, userID).Return(&models.OrganizationMember{}, nil)
	memberRepo.EXPECT().GetByTeamID(ctx, teamID).Return([]models.TeamMember{owner}, nil)
	teamRepo.EXPECT().Delete(ctx, userID, teamID).Return(sql.ErrConnDone)

	err := service.DeleteTeam(ctx, userID, teamID)

	require.ErrorIs(t, err, sql.ErrConnDone)
	memberRepo.AssertNotCalled(t, "Delete", mock.Anything, mock.Anything, mock.Anything)
}

func TestTeamService_DeleteTeam_WithMultipleMembers(t *testing.T) {
	mockTeamRepo := mocks.NewMockTeamRepository(t)
	mockTeamMemberRepo := mocks.NewMockTeamMemberRepository(t)
	mockUserRepo := mocks.NewMockUserRepository(t)
	logger, _ := logtest.New()

	service := NewTeamService(
		defaultOrganizationRepo(), mockTeamRepo, mockTeamMemberRepo, mockUserRepo,
		NewAuthorizationService(NewTeamAccessResolver(mockTeamMemberRepo), logger), logger)

	ctx := context.Background()
	userID := "user-123"
	teamID := "team-456"

	team := &models.Team{
		ID: teamID,
		// The member of defaultOrganizationRepo has no default team.
		OrganizationID: testOrganizationID,
		OwnerID:        userID,
		Name:           "Test Team",
		IsPersonal:     false,
	}

	members := []models.TeamMember{
		{TeamID: teamID, UserID: userID, Role: models.TeamMemberRoleOwner},
		{TeamID: teamID, UserID: "user-789", Role: models.TeamMemberRoleMember},
		{TeamID: teamID, UserID: "user-101", Role: models.TeamMemberRoleMember},
	}

	// Mock: GetTeam
	mockTeamRepo.EXPECT().GetByID(ctx, teamID).Return(team, nil)
	mockTeamMemberRepo.EXPECT().GetByTeamAndUser(ctx, teamID, userID).Return(&members[0], nil)

	// Mock: GetByTeamID returns multiple members
	mockTeamMemberRepo.EXPECT().GetByTeamID(ctx, teamID).Return(members, nil)

	// Execute
	err := service.DeleteTeam(ctx, userID, teamID)

	// Assert
	assert.Error(t, err)
	membersErr, ok := err.(*TeamHasMembersError)
	assert.True(t, ok, "Expected TeamHasMembersError")
	assert.Equal(t, teamID, membersErr.TeamID)
	assert.Equal(t, 3, membersErr.MemberCount)
}

func TestTeamService_DeleteTeam_PersonalWorkspace(t *testing.T) {
	mockTeamRepo := mocks.NewMockTeamRepository(t)
	mockTeamMemberRepo := mocks.NewMockTeamMemberRepository(t)
	mockUserRepo := mocks.NewMockUserRepository(t)
	logger, _ := logtest.New()

	service := NewTeamService(
		defaultOrganizationRepo(), mockTeamRepo, mockTeamMemberRepo, mockUserRepo,
		NewAuthorizationService(NewTeamAccessResolver(mockTeamMemberRepo), logger), logger)

	ctx := context.Background()
	userID := "user-123"
	teamID := "team-456"

	team := &models.Team{
		ID:         teamID,
		OwnerID:    userID,
		Name:       "Private Workspace",
		IsPersonal: true,
	}

	// Mock: GetTeam
	mockTeamRepo.EXPECT().GetByID(ctx, teamID).Return(team, nil)
	mockTeamMemberRepo.EXPECT().GetByTeamAndUser(ctx, teamID, userID).Return(&models.TeamMember{
		TeamID: teamID,
		UserID: userID,
		Role:   models.TeamMemberRoleOwner,
	}, nil)

	// Execute
	err := service.DeleteTeam(ctx, userID, teamID)

	// Assert
	assert.Error(t, err)
	_, ok := err.(*CannotDeletePersonalWorkspaceError)
	assert.True(t, ok, "Expected CannotDeletePersonalWorkspaceError")
}

func TestTeamService_DeleteTeam_Success(t *testing.T) {
	mockTeamRepo := mocks.NewMockTeamRepository(t)
	mockTeamMemberRepo := mocks.NewMockTeamMemberRepository(t)
	mockUserRepo := mocks.NewMockUserRepository(t)
	logger, _ := logtest.New()

	service := NewTeamService(
		defaultOrganizationRepo(), mockTeamRepo, mockTeamMemberRepo, mockUserRepo,
		NewAuthorizationService(NewTeamAccessResolver(mockTeamMemberRepo), logger), logger)

	ctx := context.Background()
	userID := "user-123"
	teamID := "team-456"

	team := &models.Team{
		ID: teamID,
		// The member of defaultOrganizationRepo has no default team.
		OrganizationID: testOrganizationID,
		OwnerID:        userID,
		Name:           "Test Team",
		IsPersonal:     false,
	}

	members := []models.TeamMember{
		{TeamID: teamID, UserID: userID, Role: models.TeamMemberRoleOwner},
	}

	// Mock: GetTeam
	mockTeamRepo.EXPECT().GetByID(ctx, teamID).Return(team, nil)
	mockTeamMemberRepo.EXPECT().GetByTeamAndUser(ctx, teamID, userID).Return(&members[0], nil)

	// Mock: GetByTeamID returns only owner
	mockTeamMemberRepo.EXPECT().GetByTeamID(ctx, teamID).Return(members, nil)

	// Mock: Delete team
	mockTeamRepo.EXPECT().Delete(ctx, userID, teamID).Return(nil)

	// Execute
	err := service.DeleteTeam(ctx, userID, teamID)

	// Assert
	assert.NoError(t, err)
}

// The worker behind user.created runs for an account that has its workspace
// already when the person registered through an invitation (#1925).
func TestTeamService_CreateDefaultTeam_ReturnsTheExistingWorkspace(t *testing.T) {
	existing := &models.Team{ID: "workspace", OwnerID: "user-123", IsPersonal: true}
	teamRepo, orgRepo := mocks.NewMockTeamRepository(t), defaultOrganizationRepo()
	teamRepo.EXPECT().Create(mock.Anything, mock.Anything).
		Return(fmt.Errorf("failed to create team: %w", repositories.ErrPersonalTeamExists)).Once()
	teamRepo.EXPECT().GetPersonal(mock.Anything, testOrganizationID, "user-123").Return(existing, nil).Once()
	orgRepo.EXPECT().SetMissingDefaultTeam(mock.Anything, testOrganizationID, "user-123", "workspace").Return(nil).Once()
	service := createTestTeamServiceIn(orgRepo, teamRepo, mocks.NewMockTeamMemberRepository(t), nil)

	team, err := service.CreateDefaultTeam(context.Background(), "user-123")

	require.NoError(t, err)
	assert.Same(t, existing, team)
	orgRepo.AssertCalled(t, "SetMissingDefaultTeam", mock.Anything, testOrganizationID, "user-123", "workspace")
}

// Any failure is reported, so that a registration can take the account back.
func TestTeamService_CreateDefaultTeam_ExistingWorkspaceFailures(t *testing.T) {
	boom := errors.New("db down")
	for name, fails := range map[string]struct{ team, update error }{
		"reading the workspace":    {team: boom},
		"setting the default team": {update: boom},
	} {
		t.Run(name, func(t *testing.T) {
			teamRepo, orgRepo := mocks.NewMockTeamRepository(t), defaultOrganizationRepo()
			teamRepo.EXPECT().Create(mock.Anything, mock.Anything).Return(repositories.ErrPersonalTeamExists)
			teamRepo.EXPECT().GetPersonal(mock.Anything, testOrganizationID, "user-123").
				Return(&models.Team{ID: "workspace"}, fails.team)
			orgRepo.EXPECT().SetMissingDefaultTeam(mock.Anything, testOrganizationID, "user-123", "workspace").
				Return(fails.update).Maybe()
			service := createTestTeamServiceIn(orgRepo, teamRepo, mocks.NewMockTeamMemberRepository(t), nil)

			team, err := service.CreateDefaultTeam(context.Background(), "user-123")

			require.ErrorIs(t, err, boom)
			assert.Nil(t, team)
		})
	}
}

// A team is never created outside an organization: when none can be resolved,
// nothing is written (the strict team mock fails on any Create).
func TestTeamService_CreateWithoutAnOrganizationFails(t *testing.T) {
	logger, _ := logtest.New()
	orgRepo := mocks.NewMockOrganizationRepository(t)
	orgRepo.EXPECT().GetDefault(mock.Anything).Return(nil, repositories.ErrOrganizationNotFound).Once()
	orgRepo.EXPECT().ListForUser(mock.Anything, "user-123").Return([]models.UserOrganization{}, nil).Once()
	teamRepo := mocks.NewMockTeamRepository(t)
	service := NewTeamService(orgRepo, teamRepo, nil, nil, nil, logger)

	_, err := service.CreateDefaultTeam(context.Background(), "user-123")
	assert.ErrorIs(t, err, repositories.ErrOrganizationNotFound)
	_, err = service.CreateTeam(context.Background(), "user-123", &models.CreateTeamRequest{Name: "T"})
	assert.ErrorIs(t, err, ErrOrganizationNotFound)
}

// The three ways a chosen slug is refused: another team has it, it is reserved
// for personal teams, or another request takes it between the check and the write.
func TestTeamService_CreateTeam_SlugIsUniqueInTheOrganization(t *testing.T) {
	newService := func(t *testing.T, taken ...string) (*TeamService, *mocks.MockTeamRepository, map[string]bool) {
		repo := mocks.NewMockTeamRepository(t)
		used := map[string]bool{}
		for _, slug := range taken {
			used[slug] = true
		}
		repo.EXPECT().IsSlugTaken(mock.Anything, testOrganizationID, mock.Anything, "").
			RunAndReturn(func(_ context.Context, _, slug, _ string) (bool, error) { return used[slug], nil }).Maybe()
		return createTestTeamService(repo, mocks.NewMockTeamMemberRepository(t), mocks.NewMockUserRepository(t)), repo, used
	}
	create := func(s *TeamService, name string) (*models.Team, error) {
		return s.CreateTeam(context.Background(), "user-123", &models.CreateTeamRequest{Name: name})
	}

	t.Run("taken and reserved", func(t *testing.T) {
		long := strings.Repeat("x", 60)
		for name, want := range map[string]string{
			"Engineering":       "engineering-2",
			"Private Workspace": "private-workspace-1",
			long:                long[:48] + "-1",
		} {
			service, repo, _ := newService(t, "engineering", "engineering-1", long[:50])
			repo.EXPECT().Create(mock.Anything, mock.Anything).Return(nil).Once()
			team, err := create(service, name)
			require.NoError(t, err)
			assert.Equal(t, want, team.Slug)
		}
	})
	t.Run("taken by a concurrent request", func(t *testing.T) {
		service, repo, used := newService(t)
		repo.EXPECT().Create(mock.Anything, mock.Anything).RunAndReturn(func(_ context.Context, team *models.Team) error {
			if team.Slug == "engineering" {
				used["engineering"] = true
				return fmt.Errorf("failed to create team: %w", repositories.ErrTeamSlugTaken)
			}
			return nil
		}).Twice()
		team, err := create(service, "Engineering")
		require.NoError(t, err)
		assert.Equal(t, "engineering-1", team.Slug)
	})
	t.Run("the check fails", func(t *testing.T) {
		repo := mocks.NewMockTeamRepository(t)
		repo.EXPECT().IsSlugTaken(mock.Anything, mock.Anything, mock.Anything, "").Return(false, errors.New("db down"))
		service := createTestTeamService(repo, mocks.NewMockTeamMemberRepository(t), mocks.NewMockUserRepository(t))
		_, err := create(service, "Engineering")
		assert.Error(t, err)
	})
}
