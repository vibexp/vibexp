package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/vibexp/vibexp/internal/config"
	"github.com/vibexp/vibexp/internal/logging/logtest"
	"github.com/vibexp/vibexp/internal/models"
	"github.com/vibexp/vibexp/internal/repositories"
	"github.com/vibexp/vibexp/internal/services"
	"github.com/vibexp/vibexp/internal/services/activities"
	svcmocks "github.com/vibexp/vibexp/internal/services/mocks"
)

// MockAPIKeyContainer implements Container interface for API key handler tests
type MockAPIKeyContainer struct {
	BaseMockContainer // Embed base container for default nil implementations
	mock.Mock
	apiKeyService *svcmocks.MockAPIKeyServiceInterface
}

func (m *MockAPIKeyContainer) APIKeyService() services.APIKeyServiceInterface {
	return m.apiKeyService
}

func (m *MockAPIKeyContainer) ActivityService() activities.ActivityService {
	return nil // Return nil for activity service as it's handled gracefully in the handler
}

func newMockAPIKeyContainer(t *testing.T) *MockAPIKeyContainer {
	return &MockAPIKeyContainer{
		apiKeyService: svcmocks.NewMockAPIKeyServiceInterface(t),
	}
}

func createTestAPIKeyServer(container *MockAPIKeyContainer) *Server {
	cfg := &config.Config{}
	logger := slog.New(slog.DiscardHandler)

	// Initialize router manually for testing
	r := chi.NewRouter()

	srv := &Server{
		port:      "8080",
		container: container,
		logger:    logger,
		config:    cfg,
		router:    r,
	}

	// Register routes manually (simplified version for testing)
	r.Route("/api/v1/api-keys", func(r chi.Router) {
		r.Get("/", srv.handleListAPIKeys)
		r.Post("/", srv.handleCreateAPIKey)
		r.Delete("/{id}", srv.handleDeleteAPIKey)
	})

	return srv
}

//nolint:unparam // userID parameter is used with different values in different test scenarios
func makeAuthenticatedAPIKeyRequest(method, path string, body interface{}, userID string) *http.Request {
	var reqBody []byte
	var err error

	if body != nil {
		reqBody, err = json.Marshal(body)
		if err != nil {
			panic(err)
		}
	}

	req := httptest.NewRequest(method, path, bytes.NewReader(reqBody))
	req.Header.Set("Content-Type", "application/json")
	req = req.WithContext(context.WithValue(req.Context(), contextKeyUserID, userID))

	return req
}

// TestHandleListAPIKeys_Success tests successful list API keys with mocked service
func TestHandleListAPIKeys_Success(t *testing.T) {
	mockContainer := newMockAPIKeyContainer(t)

	expectedAPIKeys := []models.APIKey{
		{
			ID:        "key-1",
			Name:      "Test Key 1",
			KeyPrefix: "vbx_test1",
			UserID:    "user-123",
			CreatedAt: time.Now(),
			UpdatedAt: time.Now(),
		},
		{
			ID:        "key-2",
			Name:      "Test Key 2",
			KeyPrefix: "vbx_test2",
			UserID:    "user-123",
			CreatedAt: time.Now(),
			UpdatedAt: time.Now(),
		},
	}

	mockContainer.apiKeyService.On("GetAPIKeysByUserID", mock.Anything, "user-123").
		Return(expectedAPIKeys, nil)

	srv := createTestAPIKeyServer(mockContainer)
	req := makeAuthenticatedAPIKeyRequest("GET", "/api/v1/api-keys", nil, "user-123")
	w := httptest.NewRecorder()

	srv.handleListAPIKeys(w, req)

	assert.Equal(t, http.StatusOK, w.Code)
	assert.Equal(t, "application/json", w.Header().Get("Content-Type"))

	var response []models.APIKey
	err := json.Unmarshal(w.Body.Bytes(), &response)
	assert.NoError(t, err)
	assert.Len(t, response, 2)
	assert.Equal(t, "key-1", response[0].ID)
	assert.Equal(t, "Test Key 1", response[0].Name)
	assert.Equal(t, "vbx_test1", response[0].KeyPrefix)
	assert.Equal(t, "key-2", response[1].ID)
	assert.Equal(t, "Test Key 2", response[1].Name)

	mockContainer.apiKeyService.AssertExpectations(t)
}

// TestHandleListAPIKeys_EmptyResult tests list API keys with no results
func TestHandleListAPIKeys_EmptyResult(t *testing.T) {
	mockContainer := newMockAPIKeyContainer(t)

	mockContainer.apiKeyService.On("GetAPIKeysByUserID", mock.Anything, "user-123").
		Return([]models.APIKey{}, nil)

	srv := createTestAPIKeyServer(mockContainer)
	req := makeAuthenticatedAPIKeyRequest("GET", "/api/v1/api-keys", nil, "user-123")
	w := httptest.NewRecorder()

	srv.handleListAPIKeys(w, req)

	assert.Equal(t, http.StatusOK, w.Code)

	var response []models.APIKey
	err := json.Unmarshal(w.Body.Bytes(), &response)
	assert.NoError(t, err)
	assert.Len(t, response, 0)

	mockContainer.apiKeyService.AssertExpectations(t)
}

// TestHandleListAPIKeys_ServiceError tests list API keys when service returns error
func TestHandleListAPIKeys_ServiceError(t *testing.T) {
	mockContainer := newMockAPIKeyContainer(t)

	mockContainer.apiKeyService.On("GetAPIKeysByUserID", mock.Anything, "user-123").
		Return(([]models.APIKey)(nil), errors.New("database error"))

	srv := createTestAPIKeyServer(mockContainer)
	req := makeAuthenticatedAPIKeyRequest("GET", "/api/v1/api-keys", nil, "user-123")
	w := httptest.NewRecorder()

	srv.handleListAPIKeys(w, req)

	assert.Equal(t, http.StatusInternalServerError, w.Code)

	mockContainer.apiKeyService.AssertExpectations(t)
}

// TestHandleCreateAPIKey_Success tests successful API key creation
func TestHandleCreateAPIKey_Success(t *testing.T) {
	mockContainer := newMockAPIKeyContainer(t)

	reqBody := &models.CreateAPIKeyRequest{
		Name:             "New API Key",
		IntegrationCodes: []string{"cli", "mcp_server"},
	}

	expectedAPIKey := &models.APIKey{
		ID:           "key-new",
		Name:         "New API Key",
		KeyPrefix:    "ak_newkey",
		Integrations: []string{"cli", "mcp_server"},
		UserID:       "user-123",
		CreatedAt:    time.Now(),
		UpdatedAt:    time.Now(),
	}
	fullKey := "ak_newkey_secretpart123456789" // gitleaks:allow - test fixture data

	mockContainer.apiKeyService.On(
		"GenerateAPIKey", mock.Anything, "user-123", "", "New API Key",
		[]string{"cli", "mcp_server"},
	).Return(expectedAPIKey, fullKey, nil)

	srv := createTestAPIKeyServer(mockContainer)
	req := makeAuthenticatedAPIKeyRequest("POST", "/api/v1/api-keys", reqBody, "user-123")
	w := httptest.NewRecorder()

	srv.handleCreateAPIKey(w, req)

	assert.Equal(t, http.StatusOK, w.Code)
	assert.Equal(t, "application/json", w.Header().Get("Content-Type"))

	var response models.CreateAPIKeyResponse
	err := json.Unmarshal(w.Body.Bytes(), &response)
	assert.NoError(t, err)
	assert.Equal(t, "key-new", response.APIKey.ID)
	assert.Equal(t, "New API Key", response.APIKey.Name)
	assert.Equal(t, []string{"cli", "mcp_server"}, []string(response.APIKey.Integrations))
	assert.Equal(t, "ak_newkey", response.KeyPrefix)
	assert.Equal(t, fullKey, response.FullKey)

	mockContainer.apiKeyService.AssertExpectations(t)
}

// TestHandleCreateAPIKey_ValidationError tests create API key with validation errors
//
//nolint:funlen // Test function requires comprehensive validation test cases
func TestHandleCreateAPIKey_ValidationError(t *testing.T) {
	tests := []struct {
		name          string
		reqBody       *models.CreateAPIKeyRequest
		expectedError string
	}{
		{
			name: "Missing name",
			reqBody: &models.CreateAPIKeyRequest{
				Name:             "",
				IntegrationCodes: []string{"cli", "mcp_server"},
			},
			expectedError: "API key name is required",
		},
		{
			name: "Name too long",
			reqBody: &models.CreateAPIKeyRequest{
				Name:             string(make([]byte, 256)), // 256 characters
				IntegrationCodes: []string{"cli", "mcp_server"},
			},
			expectedError: "API key name too long",
		},
		{
			name: "Missing integration_codes",
			reqBody: &models.CreateAPIKeyRequest{
				Name:             "Test Key",
				IntegrationCodes: []string{},
			},
			expectedError: "At least one integration must be selected",
		},
		{
			name: "Invalid integration_code",
			reqBody: &models.CreateAPIKeyRequest{
				Name:             "Test Key",
				IntegrationCodes: []string{"invalid_type"},
			},
			expectedError: "invalid integration code",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mockContainer := newMockAPIKeyContainer(t)
			srv := createTestAPIKeyServer(mockContainer)

			// Fill name with 'a' characters if empty but need long string
			if tt.reqBody.Name == string(make([]byte, 256)) {
				tt.reqBody.Name = string(make([]rune, 256))
				for i := range tt.reqBody.Name {
					tt.reqBody.Name = tt.reqBody.Name[:i] + "a" + tt.reqBody.Name[i+1:]
				}
			}

			req := makeAuthenticatedAPIKeyRequest("POST", "/api/v1/api-keys", tt.reqBody, "user-123")
			w := httptest.NewRecorder()

			srv.handleCreateAPIKey(w, req)

			assert.Equal(t, http.StatusBadRequest, w.Code)

			var response map[string]interface{}
			err := json.Unmarshal(w.Body.Bytes(), &response)
			assert.NoError(t, err)

			// RFC 9457 validation error format
			assert.Equal(t, "VALIDATION_FAILED", response["code"])
			assert.Equal(t, 400.0, response["status"])
			assert.NotEmpty(t, response["timestamp"])
			// request_id is present (may be empty if middleware not invoked in test)
			assert.Contains(t, response, "request_id")
			// Check that validation_errors array exists and contains field errors
			validationErrors, ok := response["validation_errors"].([]interface{})
			assert.True(t, ok)
			assert.NotEmpty(t, validationErrors)
		})
	}
}

// TestHandleCreateAPIKey_InvalidJSON tests create API key with invalid JSON
func TestHandleCreateAPIKey_InvalidJSON(t *testing.T) {
	mockContainer := newMockAPIKeyContainer(t)
	srv := createTestAPIKeyServer(mockContainer)

	req := httptest.NewRequest("POST", "/api/v1/api-keys", bytes.NewReader([]byte(`{"invalid": json}`)))
	req.Header.Set("Content-Type", "application/json")
	req = req.WithContext(context.WithValue(req.Context(), contextKeyUserID, "user-123"))
	w := httptest.NewRecorder()

	srv.handleCreateAPIKey(w, req)

	assert.Equal(t, http.StatusBadRequest, w.Code)
	assert.Contains(t, w.Body.String(), "Invalid request body")
}

// TestHandleCreateAPIKey_ServiceError tests create API key when service returns error
func TestHandleCreateAPIKey_ServiceError(t *testing.T) {
	mockContainer := newMockAPIKeyContainer(t)

	reqBody := &models.CreateAPIKeyRequest{
		Name:             "New API Key",
		IntegrationCodes: []string{"cli", "mcp_server"},
	}

	mockContainer.apiKeyService.On(
		"GenerateAPIKey", mock.Anything, "user-123", "", "New API Key",
		[]string{"cli", "mcp_server"},
	).Return((*models.APIKey)(nil), "", errors.New("database error"))

	srv := createTestAPIKeyServer(mockContainer)
	req := makeAuthenticatedAPIKeyRequest("POST", "/api/v1/api-keys", reqBody, "user-123")
	w := httptest.NewRecorder()

	srv.handleCreateAPIKey(w, req)

	assert.Equal(t, http.StatusInternalServerError, w.Code)
	assert.Contains(t, w.Body.String(), "Failed to generate API key")

	mockContainer.apiKeyService.AssertExpectations(t)
}

// API key ids for the delete tests: the handler only accepts UUIDs.
const (
	testAPIKeyID        = "00000000-0000-4000-8000-000000000001"
	testUnknownAPIKeyID = "00000000-0000-4000-8000-000000000002"
)

// TestHandleDeleteAPIKey_Success tests successful API key deletion
func TestHandleDeleteAPIKey_Success(t *testing.T) {
	mockContainer := newMockAPIKeyContainer(t)

	mockContainer.apiKeyService.On("DeleteAPIKey", mock.Anything, "user-123", testAPIKeyID).
		Return(nil)

	srv := createTestAPIKeyServer(mockContainer)
	req := makeAuthenticatedAPIKeyRequest("DELETE", "/api/v1/api-keys/"+testAPIKeyID, nil, "user-123")
	w := httptest.NewRecorder()

	srv.ServeHTTP(w, req)

	assert.Equal(t, http.StatusNoContent, w.Code)

	mockContainer.apiKeyService.AssertExpectations(t)
}

// TestHandleDeleteAPIKey_NotFound tests delete non-existent API key
func TestHandleDeleteAPIKey_NotFound(t *testing.T) {
	mockContainer := newMockAPIKeyContainer(t)

	// Production shape: APIKeyService.DeleteAPIKey passes the repository
	// sentinel through unwrapped. The old handler matched the literal string
	// "API key not found or not owned by user", which this error does not
	// equal — so this test fails against the string-equality code and pins
	// the errors.Is(repositories.ErrAPIKeyNotFound) 404 branch.
	mockContainer.apiKeyService.On("DeleteAPIKey", mock.Anything, "user-123", testUnknownAPIKeyID).
		Return(repositories.ErrAPIKeyNotFound)

	srv := createTestAPIKeyServer(mockContainer)
	req := makeAuthenticatedAPIKeyRequest("DELETE", "/api/v1/api-keys/"+testUnknownAPIKeyID, nil, "user-123")
	w := httptest.NewRecorder()

	srv.ServeHTTP(w, req)

	assert.Equal(t, http.StatusNotFound, w.Code)
	assert.Contains(t, w.Body.String(), "API key not found")

	mockContainer.apiKeyService.AssertExpectations(t)
}

// TestHandleDeleteAPIKey_ServiceError tests delete API key when service returns error
func TestHandleDeleteAPIKey_ServiceError(t *testing.T) {
	mockContainer := newMockAPIKeyContainer(t)

	mockContainer.apiKeyService.On("DeleteAPIKey", mock.Anything, "user-123", testAPIKeyID).
		Return(errors.New("database error"))

	srv := createTestAPIKeyServer(mockContainer)
	req := makeAuthenticatedAPIKeyRequest("DELETE", "/api/v1/api-keys/"+testAPIKeyID, nil, "user-123")
	w := httptest.NewRecorder()

	srv.ServeHTTP(w, req)

	assert.Equal(t, http.StatusInternalServerError, w.Code)
	assert.Contains(t, w.Body.String(), "Failed to delete API key")

	mockContainer.apiKeyService.AssertExpectations(t)
}

// TestHandleDeleteAPIKey_EmptyID tests delete API key with empty ID
func TestHandleDeleteAPIKey_EmptyID(t *testing.T) {
	mockContainer := newMockAPIKeyContainer(t)
	srv := createTestAPIKeyServer(mockContainer)

	req := makeAuthenticatedAPIKeyRequest("DELETE", "/api/v1/api-keys/", nil, "user-123")
	w := httptest.NewRecorder()

	srv.ServeHTTP(w, req)

	// Chi router will return 405 (Method Not Allowed) for trailing slash without path parameter
	assert.Equal(t, http.StatusMethodNotAllowed, w.Code)
}

// apiKeyProblem is the subset of a problem+json body that identifies the error.
type apiKeyProblem struct {
	Type   string `json:"type"`
	Title  string `json:"title"`
	Status int    `json:"status"`
	Detail string `json:"detail"`
	Code   string `json:"code"`
}

func deleteAPIKeyThroughRouter(t *testing.T, mockContainer *MockAPIKeyContainer, path string) (*httptest.ResponseRecorder, *logtest.Recorder, *auditCapture) {
	t.Helper()
	logger, logs := logtest.New()
	srv := createTestAPIKeyServer(mockContainer)
	srv.logger = logger
	rec := withAudit(srv)

	// Both routes share the handler (server.go registers it under each prefix).
	r := chi.NewRouter()
	r.Delete("/api/v1/api-keys/{id}", srv.handleDeleteAPIKey)
	r.Delete("/api/v1/settings/api-keys/{id}", srv.handleDeleteAPIKey)

	w := httptest.NewRecorder()
	r.ServeHTTP(w, makeAuthenticatedAPIKeyRequest("DELETE", path, nil, "user-123"))
	return w, logs, rec
}

func decodeAPIKeyProblem(t *testing.T, w *httptest.ResponseRecorder) apiKeyProblem {
	t.Helper()
	var p apiKeyProblem
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &p), w.Body.String())
	return p
}

// TestHandleDeleteAPIKey_NonUUIDIDIsNotFound pins #1534: a non-UUID id used to
// reach Postgres, fail the uuid cast (22P02) and come back as a 500 logged at
// ERROR. It must be the same 404 an unknown UUID gets, without touching the
// service, the activity log or the audit log.
func TestHandleDeleteAPIKey_NonUUIDIDIsNotFound(t *testing.T) {
	unknown := newMockAPIKeyContainer(t)
	unknown.apiKeyService.On("DeleteAPIKey", mock.Anything, "user-123", testUnknownAPIKeyID).
		Return(repositories.ErrAPIKeyNotFound)
	unknown.apiKeyService.On("GetAPIKeysByUserID", mock.Anything, "user-123").Return([]models.APIKey{}, nil)
	wUnknown, unknownLogs, _ := deleteAPIKeyThroughRouter(t, unknown, "/api/v1/api-keys/"+testUnknownAPIKeyID)
	require.Equal(t, http.StatusNotFound, wUnknown.Code, wUnknown.Body.String())
	for _, entry := range unknownLogs.AllEntries() {
		assert.Less(t, entry.Level, slog.LevelError, "unknown UUID logged %q at ERROR", entry.Message)
	}
	want := decodeAPIKeyProblem(t, wUnknown)

	for _, prefix := range []string{"/api/v1/api-keys/", "/api/v1/settings/api-keys/"} {
		for _, id := range []string{"null", "not-a-uuid", "123"} {
			t.Run(prefix+id, func(t *testing.T) {
				// No expectations set: any call into the service fails the test.
				mockContainer := newMockAPIKeyContainer(t)
				w, logs, rec := deleteAPIKeyThroughRouter(t, mockContainer, prefix+id)

				require.Equal(t, http.StatusNotFound, w.Code, w.Body.String())
				assert.Equal(t, "application/problem+json", w.Header().Get("Content-Type"))
				assert.Equal(t, want, decodeAPIKeyProblem(t, w))

				mockContainer.apiKeyService.AssertNotCalled(t, "DeleteAPIKey", mock.Anything, mock.Anything, mock.Anything)
				mockContainer.apiKeyService.AssertNotCalled(t, "GetAPIKeysByUserID", mock.Anything, mock.Anything)
				assert.Empty(t, rec.events(), "a rejected delete records no audit event")
				for _, entry := range logs.AllEntries() {
					assert.Less(t, entry.Level, slog.LevelError, "entry %q", entry.Message)
				}
			})
		}
	}
}
