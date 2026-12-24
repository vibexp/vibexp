package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/vibexp/vibexp/internal/config"
	"github.com/vibexp/vibexp/internal/models"
	"github.com/vibexp/vibexp/internal/repositories"
	repomocks "github.com/vibexp/vibexp/internal/repositories/mocks"
	"github.com/vibexp/vibexp/internal/services"
	svcmocks "github.com/vibexp/vibexp/internal/services/mocks"
	"github.com/vibexp/vibexp/internal/specconformance"
)

// MockEmbeddingProviderContainer implements Container interface for embedding provider handler tests
type MockEmbeddingProviderContainer struct {
	BaseMockContainer // Embed base container for default nil implementations
	mock.Mock
	embeddingProviderService *svcmocks.MockEmbeddingProviderServiceInterface
	embeddingRepository      *repomocks.MockEmbeddingRepository
	embeddingBackfillService *svcmocks.MockEmbeddingBackfiller
	embeddingStatusService   *svcmocks.MockEmbeddingCoverageGetter
	// authzService backs the handler-level gate on reprocess / clear-embeddings
	// (#464). BaseMockContainer returns nil, which would panic the moment a
	// handler consults it, so it is always wired here.
	authzService *svcmocks.MockAuthorizationServiceInterface
}

func (m *MockEmbeddingProviderContainer) AuthorizationService() services.AuthorizationServiceInterface {
	return m.authzService
}

func (m *MockEmbeddingProviderContainer) EmbeddingProviderService() services.EmbeddingProviderServiceInterface {
	return m.embeddingProviderService
}

func (m *MockEmbeddingProviderContainer) EmbeddingStatusService() services.EmbeddingCoverageGetter {
	return m.embeddingStatusService
}

func (m *MockEmbeddingProviderContainer) EmbeddingRepository() repositories.EmbeddingRepository {
	return m.embeddingRepository
}

func (m *MockEmbeddingProviderContainer) EmbeddingBackfillService() services.EmbeddingBackfiller {
	return m.embeddingBackfillService
}

func newMockEmbeddingProviderContainer(t *testing.T) *MockEmbeddingProviderContainer {
	c := &MockEmbeddingProviderContainer{
		embeddingProviderService: svcmocks.NewMockEmbeddingProviderServiceInterface(t),
		embeddingRepository:      repomocks.NewMockEmbeddingRepository(t),
		embeddingBackfillService: svcmocks.NewMockEmbeddingBackfiller(t),
		embeddingStatusService:   svcmocks.NewMockEmbeddingCoverageGetter(t),
		authzService:             svcmocks.NewMockAuthorizationServiceInterface(t),
	}
	// Default the handler-level gate (reprocess / clear-embeddings, #464) to
	// permitted, so tests about provider mechanics need not restate it. The gate
	// itself is asserted in provider_authz_handlers_test.go with an explicit
	// denying expectation.
	c.authzService.On("Can", mock.Anything, mock.Anything, mock.Anything, mock.Anything).
		Return(nil).Maybe()
	return c
}

func createTestEmbeddingProviderServer(container *MockEmbeddingProviderContainer) *Server {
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

	// Register routes via the production mount so tests exercise the same route
	// tree the server serves — both prefixes (bare and settings), the twelve
	// generated CRUD/validate operations, and the coverage / reprocess / clear
	// routes that stayed on chi handlers. The tenancy middleware is deliberately
	// omitted: these tests drive the handlers directly, and team access is
	// covered by the middleware's own tests.
	srv.mountEmbeddingProvidersHandlers(r)

	return srv
}

//nolint:unparam // userID parameter is used with same value in tests, but kept for consistency
func makeAuthenticatedEmbeddingProviderRequest(method, path string, body interface{}, userID string) *http.Request {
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

// expectTeamReembed sets up the background, missing-only, team-scoped enqueue
// (Backfill with All + MissingOnly, no wipe) that both provider create and
// reprocess trigger, and registers a cleanup that waits for it to fire — so the
// async goroutine settles before the mock's own AssertExpectations cleanup runs
// (cleanups are LIFO, and this is registered after the mock's).
func expectTeamReembed(t *testing.T, c *MockEmbeddingProviderContainer) {
	t.Helper()
	done := make(chan struct{})
	c.embeddingBackfillService.
		On("Backfill", mock.Anything, mock.MatchedBy(func(r services.EmbeddingBackfillRequest) bool {
			return r.TeamID == "11111111-2222-4333-8444-555555555555" && r.All && r.MissingOnly
		})).
		Return(&services.EmbeddingBackfillResult{}, nil).
		Run(func(mock.Arguments) { close(done) })
	t.Cleanup(func() {
		select {
		case <-done:
		case <-time.After(2 * time.Second):
			t.Error("background team re-embed was not triggered")
		}
	})
}

// TestHandleListEmbeddingProviders_Success tests successful list embedding providers
func TestHandleListEmbeddingProviders_Success(t *testing.T) {
	mockContainer := newMockEmbeddingProviderContainer(t)

	baseURL := "https://api.openai.com/v1"
	expectedProviders := []models.EmbeddingProviderResponse{
		{
			EmbeddingProvider: models.EmbeddingProvider{
				ID:            "provider-1",
				UserID:        "user-123",
				Name:          "OpenAI Provider",
				ProviderType:  "openai",
				IsDefault:     true,
				BaseURL:       &baseURL,
				Configuration: "{}",
				CreatedAt:     time.Now(),
				UpdatedAt:     time.Now(),
			},
			HasAPIKey: true,
		},
		{
			EmbeddingProvider: models.EmbeddingProvider{
				ID:            "provider-2",
				UserID:        "user-123",
				Name:          "Anthropic Provider",
				ProviderType:  "anthropic",
				IsDefault:     false,
				BaseURL:       &baseURL,
				Configuration: "{}",
				CreatedAt:     time.Now(),
				UpdatedAt:     time.Now(),
			},
			HasAPIKey: false,
		},
	}

	mockContainer.embeddingProviderService.On("GetEmbeddingProvidersByTeamID", mock.Anything, "11111111-2222-4333-8444-555555555555").
		Return(expectedProviders, nil)

	srv := createTestEmbeddingProviderServer(mockContainer)
	req := makeAuthenticatedEmbeddingProviderRequest("GET", "/api/v1/11111111-2222-4333-8444-555555555555/embedding-providers", nil, "user-123")
	w := httptest.NewRecorder()

	srv.ServeHTTP(w, req)

	assert.Equal(t, http.StatusOK, w.Code)

	var response []models.EmbeddingProviderResponse
	err := json.Unmarshal(w.Body.Bytes(), &response)
	assert.NoError(t, err)
	assert.Len(t, response, 2)
	assert.Equal(t, "provider-1", response[0].ID)
	assert.Equal(t, "OpenAI Provider", response[0].Name)
	assert.True(t, response[0].HasAPIKey)
	assert.Equal(t, "provider-2", response[1].ID)
	assert.False(t, response[1].HasAPIKey)

	mockContainer.embeddingProviderService.AssertExpectations(t)
}

// TestHandleListEmbeddingProviders_Empty tests list with no providers
func TestHandleListEmbeddingProviders_Empty(t *testing.T) {
	mockContainer := newMockEmbeddingProviderContainer(t)

	mockContainer.embeddingProviderService.On("GetEmbeddingProvidersByTeamID", mock.Anything, "11111111-2222-4333-8444-555555555555").
		Return([]models.EmbeddingProviderResponse{}, nil)

	srv := createTestEmbeddingProviderServer(mockContainer)
	req := makeAuthenticatedEmbeddingProviderRequest("GET", "/api/v1/11111111-2222-4333-8444-555555555555/embedding-providers", nil, "user-123")
	w := httptest.NewRecorder()

	srv.ServeHTTP(w, req)

	assert.Equal(t, http.StatusOK, w.Code)

	var response []models.EmbeddingProviderResponse
	err := json.Unmarshal(w.Body.Bytes(), &response)
	assert.NoError(t, err)
	assert.Len(t, response, 0)

	mockContainer.embeddingProviderService.AssertExpectations(t)
}

// TestHandleListEmbeddingProviders_ServiceError tests list when service returns error
func TestHandleListEmbeddingProviders_ServiceError(t *testing.T) {
	mockContainer := newMockEmbeddingProviderContainer(t)

	mockContainer.embeddingProviderService.On("GetEmbeddingProvidersByTeamID", mock.Anything, "11111111-2222-4333-8444-555555555555").
		Return(([]models.EmbeddingProviderResponse)(nil), errors.New("database error"))

	srv := createTestEmbeddingProviderServer(mockContainer)
	req := makeAuthenticatedEmbeddingProviderRequest("GET", "/api/v1/11111111-2222-4333-8444-555555555555/embedding-providers", nil, "user-123")
	w := httptest.NewRecorder()

	srv.ServeHTTP(w, req)

	assert.Equal(t, http.StatusInternalServerError, w.Code)

	mockContainer.embeddingProviderService.AssertExpectations(t)
}

// TestHandleGetEmbeddingProvider_Success tests successful get embedding provider
func TestHandleGetEmbeddingProvider_Success(t *testing.T) {
	mockContainer := newMockEmbeddingProviderContainer(t)

	baseURL := "https://api.openai.com/v1"
	expectedProvider := &models.EmbeddingProviderResponse{
		EmbeddingProvider: models.EmbeddingProvider{
			ID:            "provider-1",
			UserID:        "user-123",
			Name:          "OpenAI Provider",
			ProviderType:  "openai",
			IsDefault:     true,
			BaseURL:       &baseURL,
			Configuration: `{"model":"text-embedding-3-small"}`,
			CreatedAt:     time.Now(),
			UpdatedAt:     time.Now(),
		},
		HasAPIKey: true,
	}

	mockContainer.embeddingProviderService.On("GetEmbeddingProvider", mock.Anything, "11111111-2222-4333-8444-555555555555", "provider-1").
		Return(expectedProvider, nil)

	srv := createTestEmbeddingProviderServer(mockContainer)
	req := makeAuthenticatedEmbeddingProviderRequest("GET", "/api/v1/11111111-2222-4333-8444-555555555555/embedding-providers/provider-1", nil, "user-123")
	w := httptest.NewRecorder()

	srv.ServeHTTP(w, req)

	assert.Equal(t, http.StatusOK, w.Code)

	var response models.EmbeddingProviderResponse
	err := json.Unmarshal(w.Body.Bytes(), &response)
	assert.NoError(t, err)
	assert.Equal(t, "provider-1", response.ID)
	assert.Equal(t, "OpenAI Provider", response.Name)
	assert.Equal(t, "openai", response.ProviderType)
	assert.True(t, response.HasAPIKey)

	mockContainer.embeddingProviderService.AssertExpectations(t)
}

// TestHandleGetEmbeddingProvider_NotFound tests get non-existent provider
func TestHandleGetEmbeddingProvider_NotFound(t *testing.T) {
	mockContainer := newMockEmbeddingProviderContainer(t)

	mockContainer.embeddingProviderService.On("GetEmbeddingProvider", mock.Anything, "11111111-2222-4333-8444-555555555555", "non-existent").
		Return((*models.EmbeddingProviderResponse)(nil), services.ErrProviderNotFound)

	srv := createTestEmbeddingProviderServer(mockContainer)
	req := makeAuthenticatedEmbeddingProviderRequest("GET", "/api/v1/11111111-2222-4333-8444-555555555555/embedding-providers/non-existent", nil, "user-123")
	w := httptest.NewRecorder()

	srv.ServeHTTP(w, req)

	assert.Equal(t, http.StatusNotFound, w.Code)

	mockContainer.embeddingProviderService.AssertExpectations(t)
}

// TestAppendPrefixLengthErrors_CountsRunesNotBytes verifies the prefix length cap
// is measured in characters (runes), matching the OpenAPI maxLength and the
// frontend, so a multi-byte prefix is accepted up to the same documented limit
// (issue #171).
func TestAppendPrefixLengthErrors_CountsRunesNotBytes(t *testing.T) {
	s := func(v string) *string { return &v }

	// 256 two-byte runes = 512 bytes but exactly maxEmbeddingPrefixLen characters:
	// must be accepted (a byte-based check would wrongly reject it).
	within := strings.Repeat("é", maxEmbeddingPrefixLen)
	assert.Empty(t, appendPrefixLengthErrors(nil, s(within), s(within)))

	// 257 characters exceeds the cap on both fields.
	over := strings.Repeat("a", maxEmbeddingPrefixLen+1)
	assert.Len(t, appendPrefixLengthErrors(nil, s(over), s(over)), 2)

	// nil (omitted) prefixes are skipped.
	assert.Empty(t, appendPrefixLengthErrors(nil, nil, nil))
}

// providerForReprocess is the minimal provider the reprocess existence check
// resolves before enqueuing.
func providerForReprocess() *models.EmbeddingProviderResponse {
	baseURL := "https://api.openai.com/v1"
	return &models.EmbeddingProviderResponse{
		EmbeddingProvider: models.EmbeddingProvider{
			ID: "provider-1", ProviderType: "openai",
			Model: "text-embedding-3-small", BaseURL: &baseURL,
		},
	}
}

// TestHandleReprocessEmbeddingProvider_Success verifies reprocess returns a
// spec-conforming 202 and enqueues a background, missing-only, team-scoped
// re-embed (no wipe).
func TestHandleReprocessEmbeddingProvider_Success(t *testing.T) {
	mockContainer := newMockEmbeddingProviderContainer(t)
	mockContainer.embeddingProviderService.
		On("GetEmbeddingProvider", mock.Anything, "11111111-2222-4333-8444-555555555555", "provider-1").
		Return(providerForReprocess(), nil)
	expectTeamReembed(t, mockContainer)

	srv := createTestEmbeddingProviderServer(mockContainer)
	req := makeAuthenticatedEmbeddingProviderRequest(
		"POST", "/api/v1/11111111-2222-4333-8444-555555555555/embedding-providers/provider-1/reprocess", nil, "user-123",
	)
	w := httptest.NewRecorder()

	srv.ServeHTTP(w, req)

	assert.Equal(t, http.StatusAccepted, w.Code)
	specconformance.AssertConformsToSpec(t, req, w)

	mockContainer.embeddingProviderService.AssertExpectations(t)
}

// TestHandleReprocessEmbeddingProviderSettings_SpecConformance covers the
// settings-route variant so its documented operation has a spec-validated
// response too.
func TestHandleReprocessEmbeddingProviderSettings_SpecConformance(t *testing.T) {
	mockContainer := newMockEmbeddingProviderContainer(t)
	mockContainer.embeddingProviderService.
		On("GetEmbeddingProvider", mock.Anything, "11111111-2222-4333-8444-555555555555", "provider-1").
		Return(providerForReprocess(), nil)
	expectTeamReembed(t, mockContainer)

	srv := createTestEmbeddingProviderServer(mockContainer)
	req := makeAuthenticatedEmbeddingProviderRequest(
		"POST", "/api/v1/11111111-2222-4333-8444-555555555555/settings/embedding-providers/provider-1/reprocess", nil, "user-123",
	)
	w := httptest.NewRecorder()

	srv.ServeHTTP(w, req)

	assert.Equal(t, http.StatusAccepted, w.Code)
	specconformance.AssertConformsToSpec(t, req, w)
}

// TestHandleReprocessEmbeddingProvider_NotFound verifies an unknown provider id
// returns a spec-conforming 404 and never enqueues a re-embed.
func TestHandleReprocessEmbeddingProvider_NotFound(t *testing.T) {
	mockContainer := newMockEmbeddingProviderContainer(t)
	mockContainer.embeddingProviderService.
		On("GetEmbeddingProvider", mock.Anything, "11111111-2222-4333-8444-555555555555", "missing").
		Return((*models.EmbeddingProviderResponse)(nil), services.ErrProviderNotFound)

	srv := createTestEmbeddingProviderServer(mockContainer)
	req := makeAuthenticatedEmbeddingProviderRequest(
		"POST", "/api/v1/11111111-2222-4333-8444-555555555555/embedding-providers/missing/reprocess", nil, "user-123",
	)
	w := httptest.NewRecorder()

	srv.ServeHTTP(w, req)

	assert.Equal(t, http.StatusNotFound, w.Code)
	specconformance.AssertConformsToSpec(t, req, w)
	mockContainer.embeddingProviderService.AssertExpectations(t)
}

// TestHandleReprocessEmbeddingProvider_InFlightGuardSkipsDuplicate verifies the
// per-team guard: a second reprocess issued while the first run is still in
// flight does not fan out a second Backfill for the same team.
func TestHandleReprocessEmbeddingProvider_InFlightGuardSkipsDuplicate(t *testing.T) {
	mockContainer := newMockEmbeddingProviderContainer(t)
	mockContainer.embeddingProviderService.
		On("GetEmbeddingProvider", mock.Anything, "11111111-2222-4333-8444-555555555555", "provider-1").
		Return(providerForReprocess(), nil)

	started := make(chan struct{})
	release := make(chan struct{})
	// Exactly one Backfill: the guard must drop the concurrent second call.
	mockContainer.embeddingBackfillService.
		On("Backfill", mock.Anything, mock.Anything).
		Return(&services.EmbeddingBackfillResult{}, nil).
		Run(func(mock.Arguments) {
			close(started)
			<-release
		}).Once()

	srv := createTestEmbeddingProviderServer(mockContainer)
	post := func() *httptest.ResponseRecorder {
		req := makeAuthenticatedEmbeddingProviderRequest(
			"POST", "/api/v1/11111111-2222-4333-8444-555555555555/embedding-providers/provider-1/reprocess", nil, "user-123",
		)
		w := httptest.NewRecorder()
		srv.ServeHTTP(w, req)
		return w
	}

	// First call: its background Backfill starts and blocks (still in flight).
	assert.Equal(t, http.StatusAccepted, post().Code)
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("first reprocess did not start")
	}

	// Second call while the first is in flight: 202, but no second Backfill.
	assert.Equal(t, http.StatusAccepted, post().Code)

	close(release) // let the first run finish
	mockContainer.embeddingBackfillService.AssertExpectations(t)
}

// TestHandleGetEmbeddingCoverage_Success verifies the coverage handler returns the
// service payload and that the response conforms to the OpenAPI spec.
func TestHandleGetEmbeddingCoverage_Success(t *testing.T) {
	mockContainer := newMockEmbeddingProviderContainer(t)

	model := "text-embedding-3-small"
	expected := &models.EmbeddingCoverageResponse{
		HasActiveProvider: true,
		ActiveModel:       &model,
		Coverage: []models.EmbeddingCoverageItem{
			{EntityType: "prompt", Total: 8, Embedded: 6, Pending: 2, EmbeddedPercent: 75},
			{EntityType: "artifact", Total: 0, Embedded: 0, Pending: 0, EmbeddedPercent: 0},
			{EntityType: "memory", Total: 4, Embedded: 4, Pending: 0, EmbeddedPercent: 100},
			{EntityType: "blueprint", Total: 1, Embedded: 0, Pending: 1, EmbeddedPercent: 0},
			{EntityType: "feed_item", Total: 3, Embedded: 1, Pending: 2, EmbeddedPercent: 33},
		},
		SwitchOver: &models.TeamEmbeddingSwitchOver{
			Model: "org-model", Status: models.EmbeddingSwitchNotStarted,
		},
	}

	mockContainer.embeddingStatusService.On("GetCoverage", mock.Anything, "11111111-2222-4333-8444-555555555555").
		Return(expected, nil)

	srv := createTestEmbeddingProviderServer(mockContainer)
	req := makeAuthenticatedEmbeddingProviderRequest(
		"GET", "/api/v1/11111111-2222-4333-8444-555555555555/embedding-providers/coverage", nil, "user-123",
	)
	w := httptest.NewRecorder()

	srv.ServeHTTP(w, req)

	require.Equal(t, http.StatusOK, w.Code)
	specconformance.AssertConformsToSpec(t, req, w)

	var response models.EmbeddingCoverageResponse
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &response))
	assert.True(t, response.HasActiveProvider)
	require.NotNil(t, response.ActiveModel)
	assert.Equal(t, "text-embedding-3-small", *response.ActiveModel)
	require.Len(t, response.Coverage, 5)
	assert.Equal(t, expected.SwitchOver, response.SwitchOver)
	assert.Equal(t, "prompt", response.Coverage[0].EntityType)
	assert.Equal(t, int64(2), response.Coverage[0].Pending)
	assert.Equal(t, 75, response.Coverage[0].EmbeddedPercent)

	mockContainer.embeddingStatusService.AssertExpectations(t)
}

// TestHandleGetEmbeddingCoverage_NoActiveProvider verifies the no-active-provider
// shape (all pending, null model) is returned as 200 and conforms to the spec.
func TestHandleGetEmbeddingCoverage_NoActiveProvider(t *testing.T) {
	mockContainer := newMockEmbeddingProviderContainer(t)

	expected := &models.EmbeddingCoverageResponse{
		HasActiveProvider: false,
		ActiveModel:       nil,
		Coverage: []models.EmbeddingCoverageItem{
			{EntityType: "prompt", Total: 5, Embedded: 0, Pending: 5, EmbeddedPercent: 0},
			{EntityType: "artifact", Total: 0, Embedded: 0, Pending: 0, EmbeddedPercent: 0},
			{EntityType: "memory", Total: 0, Embedded: 0, Pending: 0, EmbeddedPercent: 0},
			{EntityType: "blueprint", Total: 0, Embedded: 0, Pending: 0, EmbeddedPercent: 0},
			{EntityType: "feed_item", Total: 0, Embedded: 0, Pending: 0, EmbeddedPercent: 0},
		},
	}

	mockContainer.embeddingStatusService.On("GetCoverage", mock.Anything, "11111111-2222-4333-8444-555555555555").
		Return(expected, nil)

	srv := createTestEmbeddingProviderServer(mockContainer)
	req := makeAuthenticatedEmbeddingProviderRequest(
		"GET", "/api/v1/11111111-2222-4333-8444-555555555555/embedding-providers/coverage", nil, "user-123",
	)
	w := httptest.NewRecorder()

	srv.ServeHTTP(w, req)

	require.Equal(t, http.StatusOK, w.Code)
	specconformance.AssertConformsToSpec(t, req, w)

	var response models.EmbeddingCoverageResponse
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &response))
	assert.False(t, response.HasActiveProvider)
	assert.Nil(t, response.ActiveModel)

	mockContainer.embeddingStatusService.AssertExpectations(t)
}

// TestHandleGetEmbeddingCoverageSettings_Success covers the settings-prefixed variant
// of the coverage endpoint so its distinct spec operation is conformance-validated.
func TestHandleGetEmbeddingCoverageSettings_Success(t *testing.T) {
	mockContainer := newMockEmbeddingProviderContainer(t)

	model := "text-embedding-3-small"
	expected := &models.EmbeddingCoverageResponse{
		HasActiveProvider: true,
		ActiveModel:       &model,
		Coverage: []models.EmbeddingCoverageItem{
			{EntityType: "prompt", Total: 2, Embedded: 1, Pending: 1, EmbeddedPercent: 50},
		},
	}

	mockContainer.embeddingStatusService.On("GetCoverage", mock.Anything, "11111111-2222-4333-8444-555555555555").
		Return(expected, nil)

	srv := createTestEmbeddingProviderServer(mockContainer)
	req := makeAuthenticatedEmbeddingProviderRequest(
		"GET", "/api/v1/11111111-2222-4333-8444-555555555555/settings/embedding-providers/coverage", nil, "user-123",
	)
	w := httptest.NewRecorder()

	srv.ServeHTTP(w, req)

	require.Equal(t, http.StatusOK, w.Code)
	specconformance.AssertConformsToSpec(t, req, w)

	mockContainer.embeddingStatusService.AssertExpectations(t)
}

// TestHandleGetEmbeddingCoverage_ServiceError verifies a service failure maps to 500.
func TestHandleGetEmbeddingCoverage_ServiceError(t *testing.T) {
	mockContainer := newMockEmbeddingProviderContainer(t)

	mockContainer.embeddingStatusService.On("GetCoverage", mock.Anything, "11111111-2222-4333-8444-555555555555").
		Return((*models.EmbeddingCoverageResponse)(nil), errors.New("database error"))

	srv := createTestEmbeddingProviderServer(mockContainer)
	req := makeAuthenticatedEmbeddingProviderRequest(
		"GET", "/api/v1/11111111-2222-4333-8444-555555555555/embedding-providers/coverage", nil, "user-123",
	)
	w := httptest.NewRecorder()

	srv.ServeHTTP(w, req)

	require.Equal(t, http.StatusInternalServerError, w.Code)

	mockContainer.embeddingStatusService.AssertExpectations(t)
}

// TestHandleClearEmbeddings_Success verifies the settings-only clear action
// truncates the team's embeddings via DeleteByTeam, returns a spec-conforming
// 200 with the deleted count, and — unlike reprocess — never enqueues a
// background re-embed (Backfill must not be called).
func TestHandleClearEmbeddings_Success(t *testing.T) {
	mockContainer := newMockEmbeddingProviderContainer(t)
	mockContainer.embeddingRepository.
		On("DeleteByTeam", mock.Anything, "11111111-2222-4333-8444-555555555555").
		Return(int64(157), nil)

	srv := createTestEmbeddingProviderServer(mockContainer)
	req := makeAuthenticatedEmbeddingProviderRequest(
		"DELETE", "/api/v1/11111111-2222-4333-8444-555555555555/settings/embedding-providers/embeddings", nil, "user-123",
	)
	w := httptest.NewRecorder()

	srv.ServeHTTP(w, req)

	assert.Equal(t, http.StatusOK, w.Code)
	specconformance.AssertConformsToSpec(t, req, w)

	var response models.ClearEmbeddingsResponse
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &response))
	assert.Equal(t, int64(157), response.DeletedCount)

	mockContainer.embeddingRepository.AssertExpectations(t)
	// Clearing must not regenerate: no team re-embed is enqueued.
	mockContainer.embeddingBackfillService.AssertNotCalled(t, "Backfill", mock.Anything, mock.Anything)
}

// TestHandleClearEmbeddings_ZeroDeleted verifies clearing a team with no stored
// embeddings succeeds and reports deleted_count 0.
func TestHandleClearEmbeddings_ZeroDeleted(t *testing.T) {
	mockContainer := newMockEmbeddingProviderContainer(t)
	mockContainer.embeddingRepository.
		On("DeleteByTeam", mock.Anything, "11111111-2222-4333-8444-555555555555").
		Return(int64(0), nil)

	srv := createTestEmbeddingProviderServer(mockContainer)
	req := makeAuthenticatedEmbeddingProviderRequest(
		"DELETE", "/api/v1/11111111-2222-4333-8444-555555555555/settings/embedding-providers/embeddings", nil, "user-123",
	)
	w := httptest.NewRecorder()

	srv.ServeHTTP(w, req)

	assert.Equal(t, http.StatusOK, w.Code)
	specconformance.AssertConformsToSpec(t, req, w)

	var response models.ClearEmbeddingsResponse
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &response))
	assert.Equal(t, int64(0), response.DeletedCount)

	mockContainer.embeddingRepository.AssertExpectations(t)
}

// TestHandleClearEmbeddings_DBError verifies a repository failure surfaces a
// spec-conforming 500 (DATABASE_ERROR).
func TestHandleClearEmbeddings_DBError(t *testing.T) {
	mockContainer := newMockEmbeddingProviderContainer(t)
	mockContainer.embeddingRepository.
		On("DeleteByTeam", mock.Anything, "11111111-2222-4333-8444-555555555555").
		Return(int64(0), errors.New("database error"))

	srv := createTestEmbeddingProviderServer(mockContainer)
	req := makeAuthenticatedEmbeddingProviderRequest(
		"DELETE", "/api/v1/11111111-2222-4333-8444-555555555555/settings/embedding-providers/embeddings", nil, "user-123",
	)
	w := httptest.NewRecorder()

	srv.ServeHTTP(w, req)

	assert.Equal(t, http.StatusInternalServerError, w.Code)
	specconformance.AssertConformsToSpec(t, req, w)

	mockContainer.embeddingRepository.AssertExpectations(t)
}

// TestHandleClearEmbeddings_SettingsOnly verifies the clear action is exposed on
// the settings mount only: DELETE .../embedding-providers/embeddings on the bare
// (non-settings) mount is routed to the per-id provider delete (id "embeddings"),
// so the team-wide DeleteByTeam truncate is never reached from the bare path.
func TestHandleClearEmbeddings_SettingsOnly(t *testing.T) {
	mockContainer := newMockEmbeddingProviderContainer(t)
	// The bare path matches DELETE /{id} -> provider delete with id "embeddings",
	// which is refused like every team provider write (#1755).
	mockContainer.embeddingProviderService.
		On("RefuseTeamWrite", mock.Anything, "user-123", "11111111-2222-4333-8444-555555555555").
		Return(&services.EmbeddingProviderOrganizationOnlyError{OrganizationID: "org-1"})

	srv := createTestEmbeddingProviderServer(mockContainer)
	req := makeAuthenticatedEmbeddingProviderRequest(
		"DELETE", "/api/v1/11111111-2222-4333-8444-555555555555/embedding-providers/embeddings", nil, "user-123",
	)
	w := httptest.NewRecorder()

	srv.ServeHTTP(w, req)

	// Routed to provider-delete, not the truncate.
	assert.Equal(t, http.StatusForbidden, w.Code)
	mockContainer.embeddingRepository.AssertNotCalled(t, "DeleteByTeam", mock.Anything, mock.Anything)
	mockContainer.embeddingProviderService.AssertExpectations(t)
}

// =============================================================================
// Spec-conformance coverage for the twelve strict-server operations (#472)
// =============================================================================
//
// Each of the six CRUD/validate operations is documented twice — once on the
// bare mount and once under `settings/` — so the payload-coverage ledger
// (#122) counts twelve operations. The tables below cover the reads, on both
// mounts; the writes, which are always refused, are covered by
// TestTeamEmbeddingProviderWritesAreRefused.
//
// The pairs share a handler, so the point of running each case twice is not to
// re-test the logic but to prove the *documented operation* on each path has a
// spec-validated response — the ledger is keyed by route template.

const (
	specTeamID   = "11111111-2222-4333-8444-555555555555"
	specUserID   = "user-123"
	specBareBase = "/api/v1/" + specTeamID + "/embedding-providers"
	specSetBase  = "/api/v1/" + specTeamID + "/settings/embedding-providers"
)

// specConformanceProvider is a fully-populated provider, so the success
// assertions exercise every documented field rather than only the required ones.
func specConformanceProvider() *models.EmbeddingProvider {
	baseURL := "https://api.openai.com/v1"
	queryPrefix := "query: "
	documentPrefix := "passage: "
	apiKey := "encrypted"
	teamID := specTeamID
	return &models.EmbeddingProvider{
		ID:                    "provider-1",
		UserID:                specUserID,
		TeamID:                &teamID,
		Name:                  "OpenAI Embeddings",
		ProviderType:          "openai",
		Model:                 "text-embedding-3-small",
		ChunkSize:             1000,
		ChunkOverlap:          200,
		Concurrency:           1,
		BatchSize:             32,
		RequestTimeoutSeconds: 30,
		QueryPrefix:           &queryPrefix,
		DocumentPrefix:        &documentPrefix,
		IsDefault:             true,
		BaseURL:               &baseURL,
		APIKeyEncrypted:       &apiKey,
		Configuration:         `{"model":"text-embedding-3-small"}`,
		CreatedAt:             time.Now().UTC(),
		UpdatedAt:             time.Now().UTC(),
		Version:               3,
	}
}

func specConformanceProviderResponse() *models.EmbeddingProviderResponse {
	return &models.EmbeddingProviderResponse{
		EmbeddingProvider: *specConformanceProvider(),
		HasAPIKey:         true,
	}
}

// runEmbeddingProviderSpecCase drives one request and asserts both the status
// code and spec conformance of the recorded response.
func runEmbeddingProviderSpecCase(
	t *testing.T,
	arrange func(*MockEmbeddingProviderContainer),
	method, path string,
	body interface{},
	wantStatus int,
) {
	t.Helper()

	mockContainer := newMockEmbeddingProviderContainer(t)
	arrange(mockContainer)

	srv := createTestEmbeddingProviderServer(mockContainer)
	req := makeAuthenticatedEmbeddingProviderRequest(method, path, body, specUserID)
	w := httptest.NewRecorder()

	srv.ServeHTTP(w, req)

	assert.Equal(t, wantStatus, w.Code)
	specconformance.AssertConformsToSpec(t, req, w)
}

// bothMounts runs one case against the bare path and the settings path, so both
// documented operations gain a spec-validated response.
func bothMounts(t *testing.T, name, suffix string, run func(t *testing.T, path string)) {
	t.Helper()
	t.Run(name+"/bare", func(t *testing.T) { run(t, specBareBase+suffix) })
	t.Run(name+"/settings", func(t *testing.T) { run(t, specSetBase+suffix) })
}

func TestEmbeddingProviderList_SpecConformance(t *testing.T) {
	bothMounts(t, "success", "", func(t *testing.T, path string) {
		runEmbeddingProviderSpecCase(t, func(c *MockEmbeddingProviderContainer) {
			c.embeddingProviderService.
				On("GetEmbeddingProvidersByTeamID", mock.Anything, specTeamID).
				Return([]models.EmbeddingProviderResponse{*specConformanceProviderResponse()}, nil)
		}, http.MethodGet, path, nil, http.StatusOK)
	})

	// An empty team must serialize as `[]`, never `null` — the bare-array
	// response cannot use models.JSONArray[T], so the guarantee lives at the
	// converter's single construction site (#125).
	bothMounts(t, "empty_is_empty_array", "", func(t *testing.T, path string) {
		mockContainer := newMockEmbeddingProviderContainer(t)
		mockContainer.embeddingProviderService.
			On("GetEmbeddingProvidersByTeamID", mock.Anything, specTeamID).
			Return(nil, nil)

		srv := createTestEmbeddingProviderServer(mockContainer)
		req := makeAuthenticatedEmbeddingProviderRequest(http.MethodGet, path, nil, specUserID)
		w := httptest.NewRecorder()
		srv.ServeHTTP(w, req)

		require.Equal(t, http.StatusOK, w.Code)
		assert.JSONEq(t, `[]`, w.Body.String())
		specconformance.AssertConformsToSpec(t, req, w)
	})

	bothMounts(t, "service_error", "", func(t *testing.T, path string) {
		runEmbeddingProviderSpecCase(t, func(c *MockEmbeddingProviderContainer) {
			c.embeddingProviderService.
				On("GetEmbeddingProvidersByTeamID", mock.Anything, specTeamID).
				Return(nil, errors.New("boom"))
		}, http.MethodGet, path, nil, http.StatusInternalServerError)
	})
}

func TestEmbeddingProviderGet_SpecConformance(t *testing.T) {
	bothMounts(t, "success", "/provider-1", func(t *testing.T, path string) {
		runEmbeddingProviderSpecCase(t, func(c *MockEmbeddingProviderContainer) {
			c.embeddingProviderService.
				On("GetEmbeddingProvider", mock.Anything, specTeamID, "provider-1").
				Return(specConformanceProviderResponse(), nil)
		}, http.MethodGet, path, nil, http.StatusOK)
	})

	bothMounts(t, "not_found", "/missing", func(t *testing.T, path string) {
		runEmbeddingProviderSpecCase(t, func(c *MockEmbeddingProviderContainer) {
			c.embeddingProviderService.
				On("GetEmbeddingProvider", mock.Anything, specTeamID, "missing").
				Return(nil, services.ErrProviderNotFound)
		}, http.MethodGet, path, nil, http.StatusNotFound)
	})
}

// TestToGenEmbeddingProviderResponse_MapsEveryField pins the converter field by
// field.
//
// This is deliberately NOT covered by the spec-conformance assertions above, and
// cannot be: every field below is a required scalar of the documented type, so
// transposing two of them (or reading the wrong source field) produces a payload
// that still validates perfectly against the schema. Verified by mutation —
// swapping chunk_size and chunk_overlap in the converter leaves all twelve
// conformance assertions green and only fails here.
func TestToGenEmbeddingProviderResponse_MapsEveryField(t *testing.T) {
	src := specConformanceProviderResponse()
	// Distinct values per numeric field so a transposition cannot pass.
	src.ChunkSize = 1111
	src.ChunkOverlap = 222
	src.Concurrency = 7
	src.Version = 42

	got := toGenEmbeddingProviderResponse(*src)

	assert.Equal(t, src.ID, got.Id)
	assert.Equal(t, src.UserID, got.UserId)
	require.NotNil(t, got.TeamId)
	assert.Equal(t, specTeamID, got.TeamId.String())
	assert.Equal(t, src.Name, got.Name)
	assert.Equal(t, src.ProviderType, got.ProviderType)
	assert.Equal(t, src.Model, got.Model)
	assert.Equal(t, 1111, got.ChunkSize)
	assert.Equal(t, 222, got.ChunkOverlap)
	assert.Equal(t, 7, got.Concurrency)
	assert.Equal(t, src.QueryPrefix, got.QueryPrefix)
	assert.Equal(t, src.DocumentPrefix, got.DocumentPrefix)
	assert.Equal(t, src.IsDefault, got.IsDefault)
	assert.Equal(t, src.BaseURL, got.BaseUrl)
	assert.Equal(t, src.Configuration, got.Configuration)
	assert.Equal(t, src.CreatedAt, got.CreatedAt)
	assert.Equal(t, src.UpdatedAt, got.UpdatedAt)
	assert.Equal(t, int64(42), got.Version)
	assert.True(t, got.HasApiKey)
}

// TestToGenEmbeddingProviderResponse_OmitsUnusableTeamID covers the two cases
// where the generated `format: uuid` field must be omitted rather than filled
// with a value that would fail spec validation for every caller.
func TestToGenEmbeddingProviderResponse_OmitsUnusableTeamID(t *testing.T) {
	for name, teamID := range map[string]*string{
		"nil":        nil,
		"empty":      strPtr(""),
		"not_a_uuid": strPtr("team-123"),
	} {
		t.Run(name, func(t *testing.T) {
			src := specConformanceProviderResponse()
			src.TeamID = teamID

			assert.Nil(t, toGenEmbeddingProviderResponse(*src).TeamId)
		})
	}
}

func strPtr(s string) *string { return &s }

// makeRawEmbeddingProviderRequest is makeAuthenticatedEmbeddingProviderRequest
// for a body that must reach the server byte-for-byte — malformed JSON in
// particular, which marshalling a typed struct cannot produce.
func makeRawEmbeddingProviderRequest(method, path, body, userID string) *http.Request {
	req := httptest.NewRequest(method, path, bytes.NewReader([]byte(body)))
	req.Header.Set("Content-Type", "application/json")

	return req.WithContext(context.WithValue(req.Context(), contextKeyUserID, userID))
}

// TestEmbeddingProvider_MalformedJSONIsRejected replaces the malformed-JSON
// cases of the three `*_BadRequest` tables deleted from
// embedding_provider_handlers_test.go, which built a nil-container server and
// asserted 401 for every case (#665). This domain is spec-first, so the
// rejection comes from the generated request binder rather than a hand-written
// decode branch — worth pinning, because that binder is regenerated.
//
// The unauthenticated path stays covered by the per-operation
// Test*EmbeddingProvider_Unauthorized tests.
func TestEmbeddingProvider_MalformedJSONIsRejected(t *testing.T) {
	const teamID = "11111111-2222-4333-8444-555555555555"

	tests := []struct {
		name   string
		method string
		path   string
	}{
		{
			name:   "create",
			method: "POST",
			path:   "/api/v1/" + teamID + "/embedding-providers",
		},
		{
			name:   "update",
			method: "PUT",
			path:   "/api/v1/" + teamID + "/embedding-providers/provider-1",
		},
		{
			name:   "validate",
			method: "POST",
			path:   "/api/v1/" + teamID + "/embedding-providers/validate",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mockContainer := newMockEmbeddingProviderContainer(t)
			srv := createTestEmbeddingProviderServer(mockContainer)

			req := makeRawEmbeddingProviderRequest(tt.method, tt.path, `{"invalid": json}`, "user-123")
			w := httptest.NewRecorder()

			srv.ServeHTTP(w, req)

			assert.Equal(t, http.StatusBadRequest, w.Code)
		})
	}
}
