package services

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"

	"github.com/vibexp/vibexp/internal/models"
	"github.com/vibexp/vibexp/internal/repositories"
	"github.com/vibexp/vibexp/internal/repositories/mocks"
)

func createTestEmbeddingProviderService(repo repositories.EmbeddingProviderRepository) *EmbeddingProviderService {
	// testEncryptionKey is a valid 32-byte key, so this never errors.
	enc, err := NewEncryptionService(testEncryptionKey)
	if err != nil {
		panic(err)
	}
	return NewEmbeddingProviderService(repo, enc, localDevProviderConfig(), permissiveProviderAuthz{}, nil)
}

func stringPtr(s string) *string {
	return &s
}

func boolPtr(b bool) *bool {
	return &b
}

func TestEmbeddingProviderService_decrypt_errors(t *testing.T) {
	mockRepo := mocks.NewMockEmbeddingProviderRepository(t)
	service := createTestEmbeddingProviderService(mockRepo)

	tests := []struct {
		name        string
		ciphertext  string
		expectError bool
		errorMsg    string
	}{
		{
			name:        "Invalid base64",
			ciphertext:  "invalid-base64!@#",
			expectError: true,
		},
		{
			name:        "Too short ciphertext",
			ciphertext:  "YWJj", // "abc" in base64, too short for nonce
			expectError: true,
			errorMsg:    "ciphertext too short",
		},
		{
			name:        "Empty string returns empty",
			ciphertext:  "",
			expectError: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			decrypted, err := service.decrypt(tt.ciphertext)

			if tt.expectError {
				assert.Error(t, err)
				if tt.errorMsg != "" {
					assert.Contains(t, err.Error(), tt.errorMsg)
				}
			} else {
				assert.NoError(t, err)
				if tt.ciphertext == "" {
					assert.Equal(t, "", decrypted)
				}
			}
		})
	}
}

//nolint:funlen // Test function requires comprehensive setup and assertions
func TestEmbeddingProviderService_GetEmbeddingProvidersByTeamID(t *testing.T) {
	tests := []struct {
		name        string
		userID      string
		setup       func(*mocks.MockEmbeddingProviderRepository)
		expectError bool
		expectedLen int
	}{
		{
			name:   "Successful retrieval of multiple providers",
			userID: "user-123",
			setup: func(mockRepo *mocks.MockEmbeddingProviderRepository) {
				providers := []models.EmbeddingProvider{
					{
						ID:              "provider-1",
						UserID:          "user-123",
						Name:            "Default Provider",
						ProviderType:    "openai_compatible",
						IsDefault:       true,
						BaseURL:         stringPtr("https://api.openai.com/v1/embeddings"),
						APIKeyEncrypted: stringPtr("encrypted-key"),
						Configuration:   `{"model":"ada-002"}`,
						CreatedAt:       time.Now(),
						UpdatedAt:       time.Now(),
					},
					{
						ID:              "provider-2",
						UserID:          "user-123",
						Name:            "Secondary Provider",
						ProviderType:    "openai_compatible",
						IsDefault:       false,
						BaseURL:         stringPtr("https://api.custom.com/v1/embeddings"),
						APIKeyEncrypted: nil,
						Configuration:   `{}`,
						CreatedAt:       time.Now(),
						UpdatedAt:       time.Now(),
					},
				}
				filters := repositories.EmbeddingProviderFilters{Page: 1, Limit: 1000}
				mockRepo.EXPECT().
					List(context.Background(), "user-123", filters).
					Return(providers, 2, nil)
			},
			expectError: false,
			expectedLen: 2,
		},
		{
			name:   "No providers found",
			userID: "user-123",
			setup: func(mockRepo *mocks.MockEmbeddingProviderRepository) {
				filters := repositories.EmbeddingProviderFilters{Page: 1, Limit: 1000}
				mockRepo.EXPECT().
					List(context.Background(), "user-123", filters).
					Return([]models.EmbeddingProvider{}, 0, nil)
			},
			expectError: false,
			expectedLen: 0,
		},
		{
			name:   "Database error",
			userID: "user-123",
			setup: func(mockRepo *mocks.MockEmbeddingProviderRepository) {
				filters := repositories.EmbeddingProviderFilters{Page: 1, Limit: 1000}
				mockRepo.EXPECT().
					List(context.Background(), "user-123", filters).
					Return(nil, 0, errors.New("database error"))
			},
			expectError: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mockRepo := mocks.NewMockEmbeddingProviderRepository(t)
			service := createTestEmbeddingProviderService(mockRepo)

			tt.setup(mockRepo)

			providers, err := service.GetEmbeddingProvidersByTeamID(context.Background(), tt.userID)

			if tt.expectError {
				assert.Error(t, err)
				assert.Nil(t, providers)
			} else {
				assert.NoError(t, err)
				assert.Len(t, providers, tt.expectedLen)

				// Verify that API keys are not exposed
				for _, provider := range providers {
					assert.Nil(t, provider.APIKeyEncrypted)
					// HasAPIKey should be set correctly
					if tt.expectedLen > 0 && provider.Name == "Default Provider" {
						assert.True(t, provider.HasAPIKey)
					}
				}
			}
		})
	}
}

//nolint:funlen // Test function requires comprehensive setup and assertions
func TestEmbeddingProviderService_GetEmbeddingProvider(t *testing.T) {
	tests := []struct {
		name        string
		userID      string
		providerID  string
		setup       func(*mocks.MockEmbeddingProviderRepository)
		expectError bool
		errorMsg    string
	}{
		{
			name:       "Successful provider retrieval",
			userID:     "user-123",
			providerID: "provider-123",
			setup: func(mockRepo *mocks.MockEmbeddingProviderRepository) {
				provider := &models.EmbeddingProvider{
					ID:              "provider-123",
					UserID:          "user-123",
					Name:            "Test Provider",
					ProviderType:    "openai_compatible",
					IsDefault:       true,
					BaseURL:         stringPtr("https://api.openai.com/v1/embeddings"),
					APIKeyEncrypted: stringPtr("encrypted-key"),
					Configuration:   `{"model":"ada-002"}`,
					CreatedAt:       time.Now(),
					UpdatedAt:       time.Now(),
				}
				mockRepo.EXPECT().GetByID(context.Background(), "user-123", "provider-123").Return(provider, nil)
			},
			expectError: false,
		},
		{
			name:       "Provider not found",
			userID:     "user-123",
			providerID: "non-existent",
			setup: func(mockRepo *mocks.MockEmbeddingProviderRepository) {
				mockRepo.EXPECT().
					GetByID(context.Background(), "user-123", "non-existent").
					Return(nil, errors.New("embedding provider not found"))
			},
			expectError: true,
			errorMsg:    "embedding provider not found",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mockRepo := mocks.NewMockEmbeddingProviderRepository(t)
			service := createTestEmbeddingProviderService(mockRepo)

			tt.setup(mockRepo)

			provider, err := service.GetEmbeddingProvider(context.Background(), tt.userID, tt.providerID)

			if tt.expectError {
				assert.Error(t, err)
				assert.Nil(t, provider)
				if tt.errorMsg != "" {
					assert.Contains(t, err.Error(), tt.errorMsg)
				}
			} else {
				assert.NoError(t, err)
				assert.NotNil(t, provider)
				assert.Equal(t, tt.providerID, provider.ID)
				assert.Equal(t, tt.userID, provider.UserID)
				assert.Nil(t, provider.APIKeyEncrypted) // Should be cleared
				assert.True(t, provider.HasAPIKey)      // Should be set correctly
			}
		})
	}
}

func TestProbeEmbeddingProvider_UnsupportedProviderType(t *testing.T) {
	resp := probeEmbeddingProvider(context.Background(), loopbackProviderGuard(),
		models.ValidateEmbeddingProviderRequest{ProviderType: "unsupported_type", BaseURL: "https://api.example.com"})

	assert.False(t, resp.IsValid)
	assert.Equal(t, "Unsupported provider type: unsupported_type", resp.Message)
}

func TestEmbeddingProviderService_nilService(t *testing.T) {
	var service *EmbeddingProviderService
	ctx := context.Background()

	_, err := service.GetEmbeddingProvidersByTeamID(ctx, "team-123")
	assert.ErrorContains(t, err, "EmbeddingProviderService is nil")
	_, err = service.GetEmbeddingProvider(ctx, "team-123", "provider-123")
	assert.ErrorContains(t, err, "EmbeddingProviderService is nil")
	_, err = service.ResolveActiveProvider(ctx, "team-123")
	assert.ErrorContains(t, err, "EmbeddingProviderService is nil")
}

// TestProbeEmbeddingProvider_DimensionEnforcement
// verifies validation runs the real generation path and accepts a provider only
// when it returns exactly EmbeddingVectorDimensions-wide vectors (issue #79).
func TestProbeEmbeddingProvider_DimensionEnforcement(t *testing.T) {
	makeServer := func(status, dim int) *httptest.Server {
		return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			if status != http.StatusOK {
				w.WriteHeader(status)
				return
			}
			resp := map[string]any{
				"data": []map[string]any{{"index": 0, "embedding": make([]float32, dim)}},
			}
			w.Header().Set("Content-Type", "application/json")
			if err := json.NewEncoder(w).Encode(resp); err != nil {
				t.Errorf("encode probe response: %v", err)
			}
		}))
	}

	validate := func(baseURL string) *models.ValidateEmbeddingProviderResponse {
		return probeEmbeddingProvider(context.Background(), loopbackProviderGuard(),
			models.ValidateEmbeddingProviderRequest{
				ProviderType: ProviderTypeOpenAICompatible,
				Model:        "test-model",
				BaseURL:      baseURL,
			})
	}

	t.Run("accepts a provider returning the required dimension", func(t *testing.T) {
		srv := makeServer(http.StatusOK, EmbeddingVectorDimensions)
		defer srv.Close()
		resp := validate(srv.URL)
		assert.True(t, resp.IsValid)
		assert.Equal(t, EmbeddingVectorDimensions, resp.Details.Dimension)
	})

	t.Run("rejects a provider returning a different dimension", func(t *testing.T) {
		srv := makeServer(http.StatusOK, 768)
		defer srv.Close()
		resp := validate(srv.URL)
		assert.False(t, resp.IsValid)
		assert.Contains(t, resp.Message, "1024")
	})

	t.Run("rejects an unauthenticated provider", func(t *testing.T) {
		srv := makeServer(http.StatusUnauthorized, 0)
		defer srv.Close()
		resp := validate(srv.URL)
		assert.False(t, resp.IsValid)
	})
}
