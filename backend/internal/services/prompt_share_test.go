package services

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/vibexp/vibexp/internal/logging/logtest"
	"github.com/vibexp/vibexp/internal/models"
	"github.com/vibexp/vibexp/internal/repositories/mocks"
)

func createTestPromptShareService(
	shareRepo *mocks.MockPromptShareRepository,
	promptRepo *mocks.MockPromptRepository,
) *PromptShareService {
	logger, _ := logtest.New()
	return NewPromptShareService(shareRepo, promptRepo, nil, logger)
}

func createTestPromptForSharing() *models.Prompt {
	now := time.Now()
	return &models.Prompt{
		ID:          "prompt-123",
		Name:        "Test Prompt",
		Slug:        "test-prompt",
		Description: "A test prompt",
		Body:        "Hello {{name}}, this is a test.",
		UserID:      "user-123",
		TeamID:      "team-1",
		Status:      "published",
		CreatedAt:   now,
		UpdatedAt:   now,
	}
}

func createTestPromptShare() *models.PromptShare {
	now := time.Now()
	return &models.PromptShare{
		ID:          "share-123",
		PromptID:    "prompt-123",
		ShareToken:  "abc123xyz789",
		ShareType:   "public",
		CreatedBy:   "user-123",
		CreatedAt:   now,
		IsActive:    true,
		AccessCount: 0,
	}
}

func TestNewPromptShareService(t *testing.T) {
	shareRepo := mocks.NewMockPromptShareRepository(t)
	promptRepo := mocks.NewMockPromptRepository(t)
	logger, _ := logtest.New()

	service := NewPromptShareService(shareRepo, promptRepo, nil, logger)

	assert.NotNil(t, service)
	assert.Equal(t, shareRepo, service.shareRepo)
	assert.Equal(t, promptRepo, service.promptRepo)
}

func TestPromptShareService_generateShareToken(t *testing.T) {
	shareRepo := mocks.NewMockPromptShareRepository(t)
	promptRepo := mocks.NewMockPromptRepository(t)
	service := createTestPromptShareService(shareRepo, promptRepo)

	// Generate multiple tokens to verify uniqueness and that each is URL-safe by
	// construction (#257): unpadded base64url, so nothing a client would need to
	// percent-encode — the path-param read stays exact-match safe without relying
	// on the old padded-then-truncated accident.
	tokens := make(map[string]bool)
	for i := 0; i < 100; i++ {
		token, err := service.generateShareToken()
		assert.NoError(t, err)
		assert.NotEmpty(t, token)
		assert.Len(t, token, 43)
		assert.NotContains(t, token, "=", "token must be unpadded (RawURLEncoding), not padded base64")
		assert.Regexp(t, "^[A-Za-z0-9_-]+$", token, "token must use only URL-safe base64url characters")
		assert.False(t, tokens[token], "Token should be unique")
		tokens[token] = true
	}
}

//nolint:funlen // Test function requires comprehensive test cases
func TestPromptShareService_CreateShare(t *testing.T) {
	tests := []struct {
		name        string
		userID      string
		promptSlug  string
		request     *models.CreateShareRequest
		setupMocks  func(*mocks.MockPromptShareRepository, *mocks.MockPromptRepository)
		expectError bool
		errorMsg    string
	}{
		{
			name:       "Successfully create public share",
			userID:     "user-123",
			promptSlug: "test-prompt",
			request: &models.CreateShareRequest{
				ShareType: "public",
			},
			setupMocks: func(shareRepo *mocks.MockPromptShareRepository, promptRepo *mocks.MockPromptRepository) {
				prompt := createTestPromptForSharing()
				promptRepo.On("GetBySlug", mock.Anything, "user-123", "team-1", "test-prompt").
					Return(prompt, nil)
				shareRepo.On("GetByPromptID", mock.Anything, "prompt-123").
					Return(nil, errors.New("share not found"))
				shareRepo.On("Create", mock.Anything, mock.AnythingOfType("*models.PromptShare")).
					Return(nil).Run(func(args mock.Arguments) {
					share := args.Get(1).(*models.PromptShare)
					share.ID = "share-123"
					share.CreatedAt = time.Now()
				})
			},
			expectError: false,
		},
		{
			name:       "Successfully create restricted share with emails",
			userID:     "user-123",
			promptSlug: "test-prompt",
			request: &models.CreateShareRequest{
				ShareType: "restricted",
				Emails:    []string{"alice@example.com", "bob@example.com"},
			},
			setupMocks: func(shareRepo *mocks.MockPromptShareRepository, promptRepo *mocks.MockPromptRepository) {
				prompt := createTestPromptForSharing()
				promptRepo.On("GetBySlug", mock.Anything, "user-123", "team-1", "test-prompt").
					Return(prompt, nil)
				shareRepo.On("GetByPromptID", mock.Anything, "prompt-123").
					Return(nil, errors.New("share not found"))
				shareRepo.On("Create", mock.Anything, mock.AnythingOfType("*models.PromptShare")).
					Return(nil).Run(func(args mock.Arguments) {
					share := args.Get(1).(*models.PromptShare)
					share.ID = "share-123"
					share.CreatedAt = time.Now()
				})
				shareRepo.On("AddAccessEmails", mock.Anything, "share-123",
					[]string{"alice@example.com", "bob@example.com"}).Return(nil)
			},
			expectError: false,
		},
		{
			name:       "Update existing public share",
			userID:     "user-123",
			promptSlug: "test-prompt",
			request: &models.CreateShareRequest{
				ShareType: "public",
			},
			setupMocks: func(shareRepo *mocks.MockPromptShareRepository, promptRepo *mocks.MockPromptRepository) {
				prompt := createTestPromptForSharing()
				promptRepo.On("GetBySlug", mock.Anything, "user-123", "team-1", "test-prompt").
					Return(prompt, nil)
				existingShare := createTestPromptShare()
				existingShare.ShareType = "restricted"
				shareRepo.On("GetByPromptID", mock.Anything, "prompt-123").
					Return(existingShare, nil)
				shareRepo.On("Update", mock.Anything, mock.AnythingOfType("*models.PromptShare")).
					Return(nil)
				shareRepo.On("AddAccessEmails", mock.Anything, existingShare.ID, []string{}).
					Return(nil)
			},
			expectError: false,
		},
		{
			name:       "Update existing share to restricted with emails",
			userID:     "user-123",
			promptSlug: "test-prompt",
			request: &models.CreateShareRequest{
				ShareType: "restricted",
				Emails:    []string{"charlie@example.com"},
			},
			setupMocks: func(shareRepo *mocks.MockPromptShareRepository, promptRepo *mocks.MockPromptRepository) {
				prompt := createTestPromptForSharing()
				promptRepo.On("GetBySlug", mock.Anything, "user-123", "team-1", "test-prompt").
					Return(prompt, nil)
				existingShare := createTestPromptShare()
				shareRepo.On("GetByPromptID", mock.Anything, "prompt-123").
					Return(existingShare, nil)
				shareRepo.On("Update", mock.Anything, mock.AnythingOfType("*models.PromptShare")).
					Return(nil)
				shareRepo.On("AddAccessEmails", mock.Anything, existingShare.ID,
					[]string{"charlie@example.com"}).Return(nil)
				shareRepo.On("GetAccessEmails", mock.Anything, existingShare.ID).
					Return([]string{"charlie@example.com"}, nil)
			},
			expectError: false,
		},
		{
			name:       "Fail when prompt not found",
			userID:     "user-123",
			promptSlug: "nonexistent",
			request: &models.CreateShareRequest{
				ShareType: "public",
			},
			setupMocks: func(shareRepo *mocks.MockPromptShareRepository, promptRepo *mocks.MockPromptRepository) {
				promptRepo.On("GetBySlug", mock.Anything, "user-123", "team-1", "nonexistent").
					Return(nil, errors.New("not found"))
			},
			expectError: true,
			errorMsg:    "prompt not found",
		},
		{
			name:       "Fail when restricted share has no emails",
			userID:     "user-123",
			promptSlug: "test-prompt",
			request: &models.CreateShareRequest{
				ShareType: "restricted",
				Emails:    []string{},
			},
			setupMocks: func(shareRepo *mocks.MockPromptShareRepository, promptRepo *mocks.MockPromptRepository) {
				prompt := createTestPromptForSharing()
				promptRepo.On("GetBySlug", mock.Anything, "user-123", "team-1", "test-prompt").
					Return(prompt, nil)
			},
			expectError: true,
			errorMsg:    "restricted shares must specify at least one email",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			shareRepo := mocks.NewMockPromptShareRepository(t)
			promptRepo := mocks.NewMockPromptRepository(t)
			tt.setupMocks(shareRepo, promptRepo)

			service := createTestPromptShareService(shareRepo, promptRepo)

			result, err := service.CreateShare(tt.userID, "team-1", tt.promptSlug, tt.request)

			if tt.expectError {
				assert.Error(t, err)
				if tt.errorMsg != "" {
					assert.Contains(t, err.Error(), tt.errorMsg)
				}
				assert.Nil(t, result)
			} else {
				assert.NoError(t, err)
				assert.NotNil(t, result)
				assert.NotEmpty(t, result.ShareToken)
				assert.Equal(t, tt.request.ShareType, result.ShareType)
				assert.True(t, strings.HasPrefix(result.ShareURL, "/shared/prompts/"))
			}
		})
	}
}

var getShareTests = []struct {
	name        string
	userID      string
	promptSlug  string
	setupMocks  func(*mocks.MockPromptShareRepository, *mocks.MockPromptRepository)
	expectError bool
	errorMsg    string
}{
	{
		name:       "Successfully get public share",
		userID:     "user-123",
		promptSlug: "test-prompt",
		setupMocks: func(shareRepo *mocks.MockPromptShareRepository, promptRepo *mocks.MockPromptRepository) {
			prompt := createTestPromptForSharing()
			promptRepo.On("GetBySlug", mock.Anything, "user-123", "team-1", "test-prompt").
				Return(prompt, nil)
			share := createTestPromptShare()
			shareRepo.On("GetByPromptID", mock.Anything, "prompt-123").
				Return(share, nil)
		},
		expectError: false,
	},
	{
		name:       "Successfully get restricted share with emails",
		userID:     "user-123",
		promptSlug: "test-prompt",
		setupMocks: func(shareRepo *mocks.MockPromptShareRepository, promptRepo *mocks.MockPromptRepository) {
			prompt := createTestPromptForSharing()
			promptRepo.On("GetBySlug", mock.Anything, "user-123", "team-1", "test-prompt").
				Return(prompt, nil)
			share := createTestPromptShare()
			share.ShareType = "restricted"
			shareRepo.On("GetByPromptID", mock.Anything, "prompt-123").
				Return(share, nil)
			shareRepo.On("GetAccessEmails", mock.Anything, share.ID).
				Return([]string{"alice@example.com"}, nil)
		},
		expectError: false,
	},
	{
		name:       "Fail when prompt not found",
		userID:     "user-123",
		promptSlug: "nonexistent",
		setupMocks: func(shareRepo *mocks.MockPromptShareRepository, promptRepo *mocks.MockPromptRepository) {
			promptRepo.On("GetBySlug", mock.Anything, "user-123", "team-1", "nonexistent").
				Return(nil, errors.New("not found"))
		},
		expectError: true,
		errorMsg:    "prompt not found",
	},
	{
		name:       "Fail when share not found",
		userID:     "user-123",
		promptSlug: "test-prompt",
		setupMocks: func(shareRepo *mocks.MockPromptShareRepository, promptRepo *mocks.MockPromptRepository) {
			prompt := createTestPromptForSharing()
			promptRepo.On("GetBySlug", mock.Anything, "user-123", "team-1", "test-prompt").
				Return(prompt, nil)
			shareRepo.On("GetByPromptID", mock.Anything, "prompt-123").
				Return(nil, errors.New("not found"))
		},
		expectError: true,
		errorMsg:    "share not found",
	},
}

func TestPromptShareService_GetShare(t *testing.T) {
	for _, tt := range getShareTests {
		t.Run(tt.name, func(t *testing.T) {
			shareRepo := mocks.NewMockPromptShareRepository(t)
			promptRepo := mocks.NewMockPromptRepository(t)
			tt.setupMocks(shareRepo, promptRepo)

			service := createTestPromptShareService(shareRepo, promptRepo)

			result, err := service.GetShare(tt.userID, "team-1", tt.promptSlug)

			if tt.expectError {
				assert.Error(t, err)
				if tt.errorMsg != "" {
					assert.Contains(t, err.Error(), tt.errorMsg)
				}
				assert.Nil(t, result)
			} else {
				assert.NoError(t, err)
				assert.NotNil(t, result)
				assert.NotEmpty(t, result.ShareToken)
				assert.NotEmpty(t, result.ShareURL)
			}
		})
	}
}

var deleteShareTests = []struct {
	name        string
	userID      string
	promptSlug  string
	setupMocks  func(*mocks.MockPromptShareRepository, *mocks.MockPromptRepository)
	expectError bool
	errorMsg    string
}{
	{
		name:       "Successfully delete share",
		userID:     "user-123",
		promptSlug: "test-prompt",
		setupMocks: func(shareRepo *mocks.MockPromptShareRepository, promptRepo *mocks.MockPromptRepository) {
			prompt := createTestPromptForSharing()
			promptRepo.On("GetBySlug", mock.Anything, "user-123", "team-1", "test-prompt").
				Return(prompt, nil)
			share := createTestPromptShare()
			shareRepo.On("GetByPromptID", mock.Anything, "prompt-123").
				Return(share, nil)
			shareRepo.On("Delete", mock.Anything, share.ID).Return(nil)
		},
		expectError: false,
	},
	{
		name:       "Fail when prompt not found",
		userID:     "user-123",
		promptSlug: "nonexistent",
		setupMocks: func(shareRepo *mocks.MockPromptShareRepository, promptRepo *mocks.MockPromptRepository) {
			promptRepo.On("GetBySlug", mock.Anything, "user-123", "team-1", "nonexistent").
				Return(nil, errors.New("not found"))
		},
		expectError: true,
		errorMsg:    "prompt not found",
	},
	{
		name:       "Fail when share not found",
		userID:     "user-123",
		promptSlug: "test-prompt",
		setupMocks: func(shareRepo *mocks.MockPromptShareRepository, promptRepo *mocks.MockPromptRepository) {
			prompt := createTestPromptForSharing()
			promptRepo.On("GetBySlug", mock.Anything, "user-123", "team-1", "test-prompt").
				Return(prompt, nil)
			shareRepo.On("GetByPromptID", mock.Anything, "prompt-123").
				Return(nil, errors.New("not found"))
		},
		expectError: true,
		errorMsg:    "share not found",
	},
}

func TestPromptShareService_DeleteShare(t *testing.T) {
	for _, tt := range deleteShareTests {
		t.Run(tt.name, func(t *testing.T) {
			shareRepo := mocks.NewMockPromptShareRepository(t)
			promptRepo := mocks.NewMockPromptRepository(t)
			tt.setupMocks(shareRepo, promptRepo)

			service := createTestPromptShareService(shareRepo, promptRepo)

			err := service.DeleteShare(tt.userID, "team-1", tt.promptSlug)

			if tt.expectError {
				assert.Error(t, err)
				if tt.errorMsg != "" {
					assert.Contains(t, err.Error(), tt.errorMsg)
				}
			} else {
				assert.NoError(t, err)
			}
		})
	}
}

//nolint:funlen // Test function requires comprehensive test cases
func TestPromptShareService_GetSharedPrompt(t *testing.T) {
	tests := []struct {
		name        string
		token       string
		userEmail   *string
		setupMocks  func(*mocks.MockPromptShareRepository, *mocks.MockPromptRepository)
		expectError bool
		errorMsg    string
	}{
		{
			name:      "Successfully get public shared prompt",
			token:     "abc123xyz789",
			userEmail: nil,
			setupMocks: func(shareRepo *mocks.MockPromptShareRepository, promptRepo *mocks.MockPromptRepository) {
				share := createTestPromptShare()
				shareRepo.On("GetByToken", mock.Anything, "abc123xyz789").
					Return(share, nil)
				shareRepo.On("IncrementAccessCount", mock.Anything, share.ID).
					Return(nil).Maybe()
				prompt := createTestPromptForSharing()
				promptRepo.On("GetByID", mock.Anything, "", "", "prompt-123").
					Return(prompt, nil)
			},
			expectError: false,
		},
		{
			name:      "Successfully get restricted prompt with valid email",
			token:     "abc123xyz789",
			userEmail: shareStringPtr("alice@example.com"),
			setupMocks: func(shareRepo *mocks.MockPromptShareRepository, promptRepo *mocks.MockPromptRepository) {
				share := createTestPromptShare()
				share.ShareType = "restricted"
				shareRepo.On("GetByToken", mock.Anything, "abc123xyz789").
					Return(share, nil)
				shareRepo.On("HasAccess", mock.Anything, share.ID, "alice@example.com").
					Return(true, nil)
				shareRepo.On("IncrementAccessCount", mock.Anything, share.ID).
					Return(nil).Maybe()
				prompt := createTestPromptForSharing()
				promptRepo.On("GetByID", mock.Anything, "", "", "prompt-123").
					Return(prompt, nil)
			},
			expectError: false,
		},
		{
			name:      "Fail when share not found",
			token:     "invalid-token",
			userEmail: nil,
			setupMocks: func(shareRepo *mocks.MockPromptShareRepository, promptRepo *mocks.MockPromptRepository) {
				shareRepo.On("GetByToken", mock.Anything, "invalid-token").
					Return(nil, errors.New("not found"))
			},
			expectError: true,
			errorMsg:    "shared prompt not found",
		},
		{
			name:      "Fail when share is inactive",
			token:     "abc123xyz789",
			userEmail: nil,
			setupMocks: func(shareRepo *mocks.MockPromptShareRepository, promptRepo *mocks.MockPromptRepository) {
				share := createTestPromptShare()
				share.IsActive = false
				shareRepo.On("GetByToken", mock.Anything, "abc123xyz789").
					Return(share, nil)
			},
			expectError: true,
			errorMsg:    "share has been disabled",
		},
		{
			name:      "Fail when share is expired",
			token:     "abc123xyz789",
			userEmail: nil,
			setupMocks: func(shareRepo *mocks.MockPromptShareRepository, promptRepo *mocks.MockPromptRepository) {
				share := createTestPromptShare()
				expired := time.Now().Add(-24 * time.Hour)
				share.ExpiresAt = &expired
				shareRepo.On("GetByToken", mock.Anything, "abc123xyz789").
					Return(share, nil)
			},
			expectError: true,
			errorMsg:    "share has expired",
		},
		{
			name:      "Fail when restricted share accessed without authentication",
			token:     "abc123xyz789",
			userEmail: nil,
			setupMocks: func(shareRepo *mocks.MockPromptShareRepository, promptRepo *mocks.MockPromptRepository) {
				share := createTestPromptShare()
				share.ShareType = "restricted"
				shareRepo.On("GetByToken", mock.Anything, "abc123xyz789").
					Return(share, nil)
			},
			expectError: true,
			errorMsg:    "authentication required",
		},
		{
			name:      "Fail when restricted share accessed by unauthorized email",
			token:     "abc123xyz789",
			userEmail: shareStringPtr("unauthorized@example.com"),
			setupMocks: func(shareRepo *mocks.MockPromptShareRepository, promptRepo *mocks.MockPromptRepository) {
				share := createTestPromptShare()
				share.ShareType = "restricted"
				shareRepo.On("GetByToken", mock.Anything, "abc123xyz789").
					Return(share, nil)
				shareRepo.On("HasAccess", mock.Anything, share.ID, "unauthorized@example.com").
					Return(false, nil)
			},
			expectError: true,
			errorMsg:    "access denied",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			shareRepo := mocks.NewMockPromptShareRepository(t)
			promptRepo := mocks.NewMockPromptRepository(t)
			tt.setupMocks(shareRepo, promptRepo)

			service := createTestPromptShareService(shareRepo, promptRepo)

			result, err := service.GetSharedPrompt(tt.token, tt.userEmail, anyTeam)

			if tt.expectError {
				assert.Error(t, err)
				if tt.errorMsg != "" {
					assert.Contains(t, err.Error(), tt.errorMsg)
				}
				assert.Nil(t, result)
			} else {
				assert.NoError(t, err)
				assert.NotNil(t, result)
				assert.NotEmpty(t, result.Prompt.ID)
				assert.NotEmpty(t, result.ShareType)
				assert.NotEmpty(t, result.RenderedBody)
			}
		})
	}
}

func anyTeam(string) bool { return true }

// A visit counts only when the caller gets to see the prompt (#1938).
func TestPromptShareService_GetSharedPrompt_CountsAllowedVisitsOnly(t *testing.T) {
	for _, tt := range []struct {
		name, shareType string
		allows          bool
		visits          int
	}{
		{"restricted, credential of another organization", "restricted", false, 0},
		{"restricted, credential of the organization", "restricted", true, 1},
		{"public, credential of another organization", "public", false, 1},
	} {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				share, prompt := createTestPromptShare(), createTestPromptForSharing()
				share.ShareType = tt.shareType
				shareRepo, promptRepo := mocks.NewMockPromptShareRepository(t), mocks.NewMockPromptRepository(t)
				shareRepo.EXPECT().GetByToken(mock.Anything, "token").Return(share, nil)
				shareRepo.EXPECT().HasAccess(mock.Anything, share.ID, "a@example.com").Return(true, nil).Maybe()
				promptRepo.EXPECT().GetByID(mock.Anything, "", "", share.PromptID).Return(prompt, nil)
				var visits atomic.Int64
				shareRepo.EXPECT().IncrementAccessCount(mock.Anything, share.ID).
					RunAndReturn(func(context.Context, string) error { visits.Add(1); return nil }).Maybe()

				_, err := createTestPromptShareService(shareRepo, promptRepo).GetSharedPrompt(
					"token", shareStringPtr("a@example.com"), func(teamID string) bool {
						assert.Equal(t, prompt.TeamID, teamID)
						return tt.allows
					})
				synctest.Wait() // the visit is counted in the background

				assert.Equal(t, tt.visits == 0, err != nil, "%v", err)
				assert.EqualValues(t, tt.visits, visits.Load())
			})
		})
	}
}

func shareStringPtr(s string) *string {
	return &s
}

// #1100: sharing stays author-only; the URL team only disambiguates the slug.
func TestPromptShareService_RejectsTeammatesPrompt(t *testing.T) {
	shareRepo := mocks.NewMockPromptShareRepository(t)
	promptRepo := mocks.NewMockPromptRepository(t)
	teammates := createTestPromptForSharing()
	teammates.UserID = "user-other"
	promptRepo.On("GetBySlug", mock.Anything, "user-123", "team-1", "test-prompt").Return(teammates, nil)

	service := createTestPromptShareService(shareRepo, promptRepo)

	_, err := service.CreateShare("user-123", "team-1", "test-prompt", &models.CreateShareRequest{ShareType: "public"})
	assert.EqualError(t, err, "prompt not found")
	_, err = service.GetShare("user-123", "team-1", "test-prompt")
	assert.EqualError(t, err, "prompt not found")
	assert.EqualError(t, service.DeleteShare("user-123", "team-1", "test-prompt"), "prompt not found")
}

// #1100: a shared prompt renders its @references within the prompt's own team
// (it used to pass an empty team and always fall back to the raw body), and
// leaves {{placeholders}} for the client.
func TestPromptShareService_GetSharedPrompt_ResolvesReferencesInPromptsTeam(t *testing.T) {
	shareRepo := mocks.NewMockPromptShareRepository(t)
	promptRepo := mocks.NewMockPromptRepository(t)

	share := createTestPromptShare()
	shareRepo.On("GetByToken", mock.Anything, "abc123xyz789").Return(share, nil)
	shareRepo.On("IncrementAccessCount", mock.Anything, share.ID).Return(nil).Maybe()
	prompt := createTestPromptForSharing()
	prompt.Body = "Hello {{name}} @footer"
	promptRepo.On("GetByID", mock.Anything, "", "", "prompt-123").Return(prompt, nil)
	promptRepo.On("GetBySlugInTeam", mock.Anything, "team-1", "footer").
		Return(&models.Prompt{ID: "footer-id", Slug: "footer", Body: "-- the team", TeamID: "team-1"}, nil).Once()

	logger, _ := logtest.New()
	service := NewPromptShareService(shareRepo, promptRepo, createTestPromptService(promptRepo, nil), logger)

	result, err := service.GetSharedPrompt("abc123xyz789", nil, anyTeam)

	require.NoError(t, err)
	assert.Equal(t, "Hello {{name}} -- the team", result.RenderedBody)
}

// #1288: a share-link viewer may be anonymous, so a locked prompt is shared
// without its lock. The locker's identity and the lock comment are
// team-internal; the key itself stays, as null, because the Prompt schema
// requires it.
func TestPromptShareService_GetSharedPrompt_WithholdsTheLock(t *testing.T) {
	shareRepo := mocks.NewMockPromptShareRepository(t)
	promptRepo := mocks.NewMockPromptRepository(t)

	share := createTestPromptShare()
	shareRepo.On("GetByToken", mock.Anything, "abc123xyz789").Return(share, nil)
	shareRepo.On("IncrementAccessCount", mock.Anything, share.ID).Return(nil).Maybe()
	prompt := createTestPromptForSharing()
	prompt.Body = "Hello {{name}}"
	prompt.Lock = &models.ResourceLock{
		LockedBy: "locker-id", LockedByName: "Ada Lovelace", Comment: "used by the release agent",
	}
	promptRepo.On("GetByID", mock.Anything, "", "", "prompt-123").Return(prompt, nil)

	logger, _ := logtest.New()
	service := NewPromptShareService(shareRepo, promptRepo, createTestPromptService(promptRepo, nil), logger)

	result, err := service.GetSharedPrompt("abc123xyz789", nil, anyTeam)

	require.NoError(t, err)
	assert.Nil(t, result.Prompt.Lock)

	raw, err := json.Marshal(result)
	require.NoError(t, err)
	body := string(raw)
	assert.Contains(t, body, `"lock":null`, "the required key stays present")
	assert.NotContains(t, body, "locker-id")
	assert.NotContains(t, body, "Ada Lovelace")
	assert.NotContains(t, body, "used by the release agent")
}

// #1418: the channel a team writes through, and the name of the assistant it
// uses, are team-internal for the same reason. Both keys stay, as null, because
// the Prompt schema requires them.
func TestPromptShareService_GetSharedPrompt_WithholdsTheLastWrite(t *testing.T) {
	shareRepo := mocks.NewMockPromptShareRepository(t)
	promptRepo := mocks.NewMockPromptRepository(t)

	share := createTestPromptShare()
	shareRepo.On("GetByToken", mock.Anything, "abc123xyz789").Return(share, nil)
	shareRepo.On("IncrementAccessCount", mock.Anything, share.ID).Return(nil).Maybe()
	prompt := createTestPromptForSharing()
	source, assistant := "mcp", "internal-release-agent"
	prompt.LastWrite = models.LastWrite{LastWriteSource: &source, LastWriteAssistantName: &assistant}
	promptRepo.On("GetByID", mock.Anything, "", "", "prompt-123").Return(prompt, nil)

	logger, _ := logtest.New()
	service := NewPromptShareService(shareRepo, promptRepo, createTestPromptService(promptRepo, nil), logger)

	result, err := service.GetSharedPrompt("abc123xyz789", nil, anyTeam)

	require.NoError(t, err)
	assert.Nil(t, result.Prompt.LastWriteSource)
	assert.Nil(t, result.Prompt.LastWriteAssistantName)

	raw, err := json.Marshal(result)
	require.NoError(t, err)
	body := string(raw)
	assert.Contains(t, body, `"last_write_source":null`, "the required key stays present")
	assert.Contains(t, body, `"last_write_assistant_name":null`, "the required key stays present")
	assert.NotContains(t, body, "internal-release-agent")
}

// #1712: a prompt that references a shared team's prompt cannot have a share
// link (public or restricted), directly or through a same-team reference chain.
func TestPromptShareService_CreateShare_RefusesCrossTeamReferences(t *testing.T) {
	t.Run("refuses direct cross-team reference for public and restricted shares", func(t *testing.T) {
		for _, req := range []*models.CreateShareRequest{
			{ShareType: "public"},
			{ShareType: "restricted", Emails: []string{"alice@example.com"}},
		} {
			shareRepo := mocks.NewMockPromptShareRepository(t)
			promptRepo := mocks.NewMockPromptRepository(t)
			prompt := createTestPromptForSharing()
			prompt.Body = "Follow @prompt:org-brain/guide"
			promptRepo.EXPECT().GetBySlug(mock.Anything, "user-123", "team-1", "test-prompt").
				Return(prompt, nil).Once()

			logger, _ := logtest.New()
			svc := NewPromptShareService(shareRepo, promptRepo, createTestPromptService(promptRepo, nil), logger)

			resp, err := svc.CreateShare("user-123", "team-1", "test-prompt", req)

			require.Error(t, err)
			assert.Nil(t, resp)
			assert.ErrorIs(t, err, ErrPromptShareCrossTeamReference)
			shareRepo.AssertNotCalled(t, "Create", mock.Anything, mock.Anything)
		}
	})

	t.Run("refuses transitive cross-team reference through local prompt", func(t *testing.T) {
		shareRepo := mocks.NewMockPromptShareRepository(t)
		promptRepo := mocks.NewMockPromptRepository(t)
		wrapper := createTestPromptForSharing()
		wrapper.Body = "Use @prompt:local-helper"
		helper := &models.Prompt{
			ID: "helper-id", Slug: "local-helper", TeamID: "team-1",
			Body: "Rules: @prompt:org-brain/guide",
		}
		promptRepo.EXPECT().GetBySlug(mock.Anything, "user-123", "team-1", "test-prompt").
			Return(wrapper, nil).Once()
		promptRepo.EXPECT().GetBySlugInTeam(mock.Anything, "team-1", "local-helper").
			Return(helper, nil).Once()

		logger, _ := logtest.New()
		svc := NewPromptShareService(shareRepo, promptRepo, createTestPromptService(promptRepo, nil), logger)

		resp, err := svc.CreateShare("user-123", "team-1", "test-prompt", &models.CreateShareRequest{ShareType: "public"})

		require.Error(t, err)
		assert.Nil(t, resp)
		assert.ErrorIs(t, err, ErrPromptShareCrossTeamReference)
		shareRepo.AssertNotCalled(t, "Create", mock.Anything, mock.Anything)
	})

	t.Run("allows escaped @@prompt:team/slug literal text", func(t *testing.T) {
		shareRepo := mocks.NewMockPromptShareRepository(t)
		promptRepo := mocks.NewMockPromptRepository(t)
		prompt := createTestPromptForSharing()
		prompt.Body = "Literal syntax example: @@prompt:org-brain/guide"
		promptRepo.EXPECT().GetBySlug(mock.Anything, "user-123", "team-1", "test-prompt").
			Return(prompt, nil).Once()
		shareRepo.EXPECT().GetByPromptID(mock.Anything, "prompt-123").
			Return(nil, errors.New("share not found")).Once()
		shareRepo.EXPECT().Create(mock.Anything, mock.AnythingOfType("*models.PromptShare")).
			Return(nil).Once()

		logger, _ := logtest.New()
		svc := NewPromptShareService(shareRepo, promptRepo, createTestPromptService(promptRepo, nil), logger)

		resp, err := svc.CreateShare("user-123", "team-1", "test-prompt", &models.CreateShareRequest{ShareType: "public"})

		require.NoError(t, err)
		assert.NotNil(t, resp)
	})
}

// #1712: adding a shared-team prompt reference to a prompt with an active share
// link (directly or transitively) is refused.
func TestPromptService_UpdatePrompt_RefusesCrossTeamRefWhenShareActive(t *testing.T) {
	t.Run("refuses direct cross-team reference when share link is active", func(t *testing.T) {
		repo := mocks.NewMockPromptRepository(t)
		refRepo := mocks.NewMockPromptReferenceRepository(t)
		promptShares := mocks.NewMockPromptShareRepository(t)
		svc := newSharedRefPromptService(t, repo, refRepo, nil, promptShares)

		existing := createTestPromptForSharing()
		repo.EXPECT().GetByID(mock.Anything, "user-123", "team-1", "prompt-123").Return(existing, nil).Once()
		promptShares.EXPECT().HasActiveShareInDependencyChain(mock.Anything, "prompt-123").Return(true, nil).Once()

		newBody := "Now uses @prompt:org-brain/guide"
		updated, err := svc.UpdatePrompt(context.Background(), "user-123", "team-1", "prompt-123",
			&models.UpdatePromptRequest{Body: &newBody})

		require.Error(t, err)
		assert.Nil(t, updated)
		assert.ErrorIs(t, err, ErrPromptShareCrossTeamReference)
		repo.AssertNotCalled(t, "Update", mock.Anything, mock.Anything)
	})

	t.Run("refuses adding local reference to prompt that references a shared team when share is active", func(t *testing.T) {
		repo := mocks.NewMockPromptRepository(t)
		refRepo := mocks.NewMockPromptReferenceRepository(t)
		promptShares := mocks.NewMockPromptShareRepository(t)
		svc := newSharedRefPromptService(t, repo, refRepo, nil, promptShares)

		existing := createTestPromptForSharing()
		repo.EXPECT().GetByID(mock.Anything, "user-123", "team-1", "prompt-123").Return(existing, nil).Once()
		promptShares.EXPECT().HasActiveShareInDependencyChain(mock.Anything, "prompt-123").Return(true, nil).Once()
		repo.EXPECT().GetBySlugInTeam(mock.Anything, "team-1", "helper").
			Return(&models.Prompt{ID: "helper-id", Slug: "helper", TeamID: "team-1", Body: "@prompt:org-brain/guide"}, nil).Once()

		newBody := "Include @prompt:helper"
		updated, err := svc.UpdatePrompt(context.Background(), "user-123", "team-1", "prompt-123",
			&models.UpdatePromptRequest{Body: &newBody})

		require.Error(t, err)
		assert.Nil(t, updated)
		assert.ErrorIs(t, err, ErrPromptShareCrossTeamReference)
		repo.AssertNotCalled(t, "Update", mock.Anything, mock.Anything)
	})

	t.Run("allows adding cross-team reference once share link is removed", func(t *testing.T) {
		repo := mocks.NewMockPromptRepository(t)
		refRepo := mocks.NewMockPromptReferenceRepository(t)
		promptShares := mocks.NewMockPromptShareRepository(t)
		svc := newSharedRefPromptService(t, repo, refRepo, nil, promptShares)

		existing := createTestPromptForSharing()
		repo.EXPECT().GetByID(mock.Anything, "user-123", "team-1", "prompt-123").Return(existing, nil).Once()
		promptShares.EXPECT().HasActiveShareInDependencyChain(mock.Anything, "prompt-123").Return(false, nil).Once()
		repo.EXPECT().Update(mock.Anything, mock.AnythingOfType("*models.Prompt")).Return(nil).Once()
		refRepo.EXPECT().DeleteByPromptID(mock.Anything, "prompt-123").Return(nil).Once()

		newBody := "Now uses @prompt:org-brain/guide"
		updated, err := svc.UpdatePrompt(context.Background(), "user-123", "team-1", "prompt-123",
			&models.UpdatePromptRequest{Body: &newBody})

		require.NoError(t, err)
		assert.Equal(t, newBody, updated.Body)
	})
}

// #1712: defense-in-depth — GetSharedPrompt never expands cross-team references
// even if one were somehow stored on a shared prompt.
func TestPromptShareService_GetSharedPrompt_NeverExpandsCrossTeamReferences(t *testing.T) {
	shareRepo := mocks.NewMockPromptShareRepository(t)
	promptRepo := mocks.NewMockPromptRepository(t)
	teamShares := mocks.NewMockTeamShareRepository(t)

	share := createTestPromptShare()
	shareRepo.EXPECT().GetByToken(mock.Anything, "abc123xyz789").Return(share, nil).Once()
	shareRepo.On("IncrementAccessCount", mock.Anything, share.ID).Return(nil).Maybe()
	prompt := createTestPromptForSharing()
	prompt.Body = "Local @prompt:footer and cross @prompt:org-brain/secret"
	promptRepo.EXPECT().GetByID(mock.Anything, "", "", "prompt-123").Return(prompt, nil).Once()
	promptRepo.EXPECT().GetBySlugInTeam(mock.Anything, "team-1", "footer").
		Return(&models.Prompt{ID: "f-id", Slug: "footer", TeamID: "team-1", Body: "LOCAL"}, nil).Once()
	// teamShares.ListSharedSourceTeams must NEVER be called.

	promptSvc := newSharedRefPromptService(t, promptRepo, nil, teamShares, nil)
	logger, _ := logtest.New()
	svc := NewPromptShareService(shareRepo, promptRepo, promptSvc, logger)

	result, err := svc.GetSharedPrompt("abc123xyz789", nil, anyTeam)

	require.NoError(t, err)
	assert.Equal(t, "Local LOCAL and cross @prompt:org-brain/secret", result.RenderedBody)
}
