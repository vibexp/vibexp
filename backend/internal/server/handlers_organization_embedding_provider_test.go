package server

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"

	"github.com/vibexp/vibexp/internal/models"
	"github.com/vibexp/vibexp/internal/services"
	"github.com/vibexp/vibexp/internal/services/mocks"
	"github.com/vibexp/vibexp/internal/specconformance"
)

const (
	orgEmbeddingPath         = orgTestPath + "/" + orgTestID + organizationEmbeddingProviderPathSuffix
	orgEmbeddingValidatePath = orgEmbeddingPath + "/validate"
	orgEmbeddingValidateJSON = `{"provider_type":"openai_compatible","model":"embed-1",
		"base_url":"https://embeddings.example.com/v1"}`
)

// orgEmbeddingBody is a valid PUT body with change applied; a nil value removes
// the field.
func orgEmbeddingBody(t *testing.T, change map[string]any) string {
	t.Helper()
	body := map[string]any{
		"name": "Shared", "provider_type": "openai_compatible", "model": "embed-1",
		"base_url": "https://embeddings.example.com/v1", "chunk_size": 900, "chunk_overlap": 90,
		"concurrency": 3, "batch_size": 16, "request_timeout_seconds": 45,
		"query_prefix": "query: ", "document_prefix": json.RawMessage("null"),
	}
	for field, value := range change {
		if value == nil {
			delete(body, field)
			continue
		}
		body[field] = value
	}
	raw, err := json.Marshal(body)
	require.NoError(t, err)
	return string(raw)
}

func orgEmbeddingSaveRequest() models.SaveOrganizationEmbeddingProviderRequest {
	prefix := "query: "
	return models.SaveOrganizationEmbeddingProviderRequest{
		Name: "Shared", ProviderType: "openai_compatible", Model: "embed-1",
		BaseURL: "https://embeddings.example.com/v1", ChunkSize: 900, ChunkOverlap: 90, Concurrency: 3,
		BatchSize: 16, RequestTimeoutSeconds: 45, QueryPrefix: &prefix,
	}
}

func orgEmbeddingResponse() *models.EmbeddingProviderResponse {
	req := orgEmbeddingSaveRequest()
	orgID := orgTestID
	now := time.Date(2026, 12, 24, 9, 0, 0, 0, time.UTC)
	return &models.EmbeddingProviderResponse{
		EmbeddingProvider: models.EmbeddingProvider{
			ID: "7c9e6679-7425-40de-944b-e07fc1f90ae7", OrganizationID: &orgID, Name: req.Name,
			ProviderType: req.ProviderType, Model: req.Model, BaseURL: &req.BaseURL, ChunkSize: req.ChunkSize,
			ChunkOverlap: req.ChunkOverlap, Concurrency: req.Concurrency, BatchSize: req.BatchSize,
			RequestTimeoutSeconds: req.RequestTimeoutSeconds, QueryPrefix: req.QueryPrefix,
			CreatedAt: now, UpdatedAt: now,
		},
		HasAPIKey: true,
	}
}

const orgEmbeddingResponseJSON = `{"id":"7c9e6679-7425-40de-944b-e07fc1f90ae7","name":"Shared",
	"provider_type":"openai_compatible","model":"embed-1","base_url":"https://embeddings.example.com/v1",
	"chunk_size":900,"chunk_overlap":90,"concurrency":3,"batch_size":16,"request_timeout_seconds":45,
	"query_prefix":"query: ","document_prefix":null,"has_api_key":true,
	"created_at":"2026-12-24T09:00:00Z","updated_at":"2026-12-24T09:00:00Z"}`

func serveOrgEmbedding(
	t *testing.T, svc services.OrganizationEmbeddingProviderServiceInterface, userID, method, path, body string,
) *httptest.ResponseRecorder {
	t.Helper()
	return serveOrgSettingsContainer(
		t, &organizationSettingsContainer{embedding: svc}, userID, method, path, body)
}

func TestOrganizationEmbeddingProvider_GetAndDelete(t *testing.T) {
	svc := mocks.NewMockOrganizationEmbeddingProviderServiceInterface(t)
	svc.EXPECT().Get(mock.Anything, orgTestUserID, orgTestID).Return(orgEmbeddingResponse(), nil)
	svc.EXPECT().Delete(mock.Anything, orgTestUserID, orgTestID).Return(nil)

	rec := serveOrgEmbedding(t, svc, orgTestUserID, http.MethodGet, orgEmbeddingPath, "")
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	assert.JSONEq(t, orgEmbeddingResponseJSON, rec.Body.String())

	rec = serveOrgEmbedding(t, svc, orgTestUserID, http.MethodDelete, orgEmbeddingPath, "")
	assert.Equal(t, http.StatusNoContent, rec.Code, rec.Body.String())
}

// Omitted, empty and sent keys mean different things, so each must reach the
// service as it was sent.
func TestOrganizationEmbeddingProvider_Update(t *testing.T) {
	key, none := "sk-typed", ""
	for name, tt := range map[string]struct {
		change map[string]any
		want   *string
	}{
		"without a key": {nil, nil},
		"with a key":    {map[string]any{"api_key": key}, &key},
		"null key":      {map[string]any{"api_key": json.RawMessage("null")}, nil},
		"empty key":     {map[string]any{"api_key": none}, &none},
	} {
		t.Run(name, func(t *testing.T) {
			svc := mocks.NewMockOrganizationEmbeddingProviderServiceInterface(t)
			want := orgEmbeddingSaveRequest()
			want.APIKey = tt.want
			svc.EXPECT().Save(mock.Anything, orgTestUserID, orgTestID, want).Return(orgEmbeddingResponse(), nil)

			rec := serveOrgEmbedding(
				t, svc, orgTestUserID, http.MethodPut, orgEmbeddingPath, orgEmbeddingBody(t, tt.change))

			require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
			assert.JSONEq(t, orgEmbeddingResponseJSON, rec.Body.String())
		})
	}
}

func TestOrganizationEmbeddingProvider_UpdateRejectsAnIncompleteBody(t *testing.T) {
	for name, tt := range map[string]struct{ body, want string }{
		"a missing field":     {orgEmbeddingBody(t, map[string]any{"model": nil}), "missing required field(s): model"},
		"a missing prefix":    {orgEmbeddingBody(t, map[string]any{"query_prefix": nil}), "missing required field(s): query_prefix"},
		"an unknown field":    {orgEmbeddingBody(t, map[string]any{"is_default": true}), "unknown field(s): is_default"},
		"a null chunk size":   {orgEmbeddingBody(t, map[string]any{"chunk_size": json.RawMessage("null")}), "missing required field(s): chunk_size"},
		"a wrong type":        {orgEmbeddingBody(t, map[string]any{"chunk_size": "big"}), msgInvalidRequestBody},
		"malformed JSON":      {`{"name":`, msgInvalidRequestBody},
		"an empty JSON value": {`{}`, "missing required field(s): name"},
	} {
		t.Run(name, func(t *testing.T) {
			svc := mocks.NewMockOrganizationEmbeddingProviderServiceInterface(t)
			rec := serveOrgEmbedding(t, svc, orgTestUserID, http.MethodPut, orgEmbeddingPath, tt.body)
			require.Equal(t, http.StatusBadRequest, rec.Code, rec.Body.String())
			assert.Contains(t, rec.Body.String(), tt.want)
		})
	}
}

// assertInvalidField asserts a PROVIDER_VALIDATION_FAILED 400 that names field
// and nothing else.
func assertInvalidField(t *testing.T, rec *httptest.ResponseRecorder, field, code string) {
	t.Helper()
	require.Equal(t, http.StatusBadRequest, rec.Code, rec.Body.String())
	var problem struct {
		Code             string `json:"code"`
		ValidationErrors []struct {
			Field string `json:"field"`
			Code  string `json:"code"`
		} `json:"validation_errors"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &problem))
	assert.Equal(t, "PROVIDER_VALIDATION_FAILED", problem.Code)
	require.Len(t, problem.ValidationErrors, 1, rec.Body.String())
	assert.Equal(t, field, problem.ValidationErrors[0].Field)
	assert.Equal(t, code, problem.ValidationErrors[0].Code)
}

func TestOrganizationEmbeddingProvider_UpdateFieldValidation(t *testing.T) {
	for _, tt := range []struct {
		field string
		value any
		code  string
	}{
		{"name", "", "REQUIRED"},
		{"name", strings.Repeat("ä", 256), "MAX"},
		{"provider_type", "", "REQUIRED"},
		{"provider_type", "anthropic", "INVALID_VALUE"},
		{"model", "", "REQUIRED"},
		{"model", strings.Repeat("m", 256), "MAX"},
		{"base_url", "", "REQUIRED"},
		{"base_url", "ftp://example.com", "INVALID_FORMAT"},
		{"base_url", "https://user:pass@example.com/v1", "INVALID_FORMAT"},
		{"base_url", "https://example.com/" + strings.Repeat("p", 500), "MAX"},
		{"chunk_size", 0, "INVALID_RANGE"},
		{"chunk_size", 100001, "INVALID_RANGE"},
		{"chunk_overlap", -1, "INVALID_RANGE"},
		{"chunk_overlap", 900, "INVALID_RANGE"},
		{"concurrency", 0, "INVALID_RANGE"},
		{"concurrency", 101, "INVALID_RANGE"},
		{"batch_size", 0, "INVALID_RANGE"},
		{"batch_size", 33, "INVALID_RANGE"},
		{"request_timeout_seconds", 4, "INVALID_RANGE"},
		{"request_timeout_seconds", 301, "INVALID_RANGE"},
	} {
		t.Run(fmt.Sprintf("%s=%.20v", tt.field, tt.value), func(t *testing.T) {
			svc := mocks.NewMockOrganizationEmbeddingProviderServiceInterface(t)
			body := orgEmbeddingBody(t, map[string]any{tt.field: tt.value})
			rec := serveOrgEmbedding(t, svc, orgTestUserID, http.MethodPut, orgEmbeddingPath, body)
			assertInvalidField(t, rec, tt.field, tt.code)
			assert.NotContains(t, rec.Body.String(), "user:pass", "a URL with credentials is not echoed")
		})
	}
}

func TestOrganizationEmbeddingProvider_UpdateNeedsTheKeyAgain(t *testing.T) {
	svc := mocks.NewMockOrganizationEmbeddingProviderServiceInterface(t)
	svc.EXPECT().Save(mock.Anything, orgTestUserID, orgTestID, mock.Anything).
		Return(nil, services.ErrEmbeddingProviderAPIKeyRequired)

	rec := serveOrgEmbedding(t, svc, orgTestUserID, http.MethodPut, orgEmbeddingPath, orgEmbeddingBody(t, nil))

	assertInvalidField(t, rec, "api_key", "REQUIRED")
}

func TestOrganizationEmbeddingProvider_Validate(t *testing.T) {
	key, batch, timeout := "sk-typed", 4, 60
	valid := &models.ValidateEmbeddingProviderResponse{
		IsValid: true, Message: "ok",
		Details: models.ValidateEmbeddingProviderDetails{ResponseTime: 12, Dimension: 1024},
	}
	svc := mocks.NewMockOrganizationEmbeddingProviderServiceInterface(t)
	svc.EXPECT().Validate(mock.Anything, orgTestUserID, orgTestID, models.ValidateEmbeddingProviderRequest{
		ProviderType: "openai_compatible", Model: "embed-1", BaseURL: "https://embeddings.example.com/v1",
	}).Return(valid, nil).Once()
	svc.EXPECT().Validate(mock.Anything, orgTestUserID, orgTestID, models.ValidateEmbeddingProviderRequest{
		ProviderType: "openai_compatible", Model: "embed-1", BaseURL: "https://embeddings.example.com/v1",
		APIKey: &key, BatchSize: &batch, RequestTimeoutSeconds: &timeout,
	}).Return(&models.ValidateEmbeddingProviderResponse{
		Message: "no", Details: models.ValidateEmbeddingProviderDetails{ErrorDetails: "connection_failed"},
	}, nil).Once()

	rec := serveOrgEmbedding(
		t, svc, orgTestUserID, http.MethodPost, orgEmbeddingValidatePath, orgEmbeddingValidateJSON)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	assert.JSONEq(t, `{"is_valid":true,"message":"ok","details":{"response_time_ms":12,"dimension":1024}}`,
		rec.Body.String())

	rec = serveOrgEmbedding(t, svc, orgTestUserID, http.MethodPost, orgEmbeddingValidatePath, strings.Replace(
		orgEmbeddingValidateJSON, "{", `{"api_key":"sk-typed","batch_size":4,"request_timeout_seconds":60,`, 1))
	require.Equal(t, http.StatusOK, rec.Code, "a failed connection is a result, not an error")
	assert.JSONEq(t, `{"is_valid":false,"message":"no","details":{"error_details":"connection_failed"}}`,
		rec.Body.String())
}

func TestOrganizationEmbeddingProvider_ValidateFieldValidation(t *testing.T) {
	for _, tt := range []struct{ field, old, bad, code string }{
		{"provider_type", "openai_compatible", "anthropic", "INVALID_VALUE"},
		{"model", "embed-1", "", "REQUIRED"},
		{"base_url", "https://embeddings.example.com/v1", "not a url", "INVALID_FORMAT"},
		{"batch_size", `{`, `{"batch_size":33,`, "INVALID_RANGE"},
	} {
		t.Run(tt.field, func(t *testing.T) {
			svc := mocks.NewMockOrganizationEmbeddingProviderServiceInterface(t)
			rec := serveOrgEmbedding(t, svc, orgTestUserID, http.MethodPost, orgEmbeddingValidatePath,
				strings.Replace(orgEmbeddingValidateJSON, tt.old, tt.bad, 1))
			assertInvalidField(t, rec, tt.field, tt.code)
		})
	}
}

func TestOrganizationEmbeddingProvider_ErrorMapping(t *testing.T) {
	calls := []struct {
		name, method, path, body string
		fail                     func(*mocks.MockOrganizationEmbeddingProviderServiceInterface, error)
	}{
		{"get", http.MethodGet, orgEmbeddingPath, "",
			func(m *mocks.MockOrganizationEmbeddingProviderServiceInterface, err error) {
				m.EXPECT().Get(mock.Anything, orgTestUserID, orgTestID).Return(nil, err)
			}},
		{"put", http.MethodPut, orgEmbeddingPath, orgEmbeddingBody(t, nil),
			func(m *mocks.MockOrganizationEmbeddingProviderServiceInterface, err error) {
				m.EXPECT().Save(mock.Anything, orgTestUserID, orgTestID, mock.Anything).Return(nil, err)
			}},
		{"delete", http.MethodDelete, orgEmbeddingPath, "",
			func(m *mocks.MockOrganizationEmbeddingProviderServiceInterface, err error) {
				m.EXPECT().Delete(mock.Anything, orgTestUserID, orgTestID).Return(err)
			}},
		{"validate", http.MethodPost, orgEmbeddingValidatePath, orgEmbeddingValidateJSON,
			func(m *mocks.MockOrganizationEmbeddingProviderServiceInterface, err error) {
				m.EXPECT().Validate(mock.Anything, orgTestUserID, orgTestID, mock.Anything).Return(nil, err)
			}},
	}
	failures := []struct {
		name string
		err  error
		want int
		body string
	}{
		{"non-member", fmt.Errorf("%w: %w", services.ErrPermissionDenied, services.ErrOrganizationNotFound),
			http.StatusNotFound, "Organization not found"},
		{"no permission", services.ErrPermissionDenied, http.StatusForbidden, "FORBIDDEN"},
		{"failure", errors.New("db down"), http.StatusInternalServerError, "Internal server error"},
	}
	for _, call := range calls {
		for _, tt := range failures {
			t.Run(call.name+": "+tt.name, func(t *testing.T) {
				svc := mocks.NewMockOrganizationEmbeddingProviderServiceInterface(t)
				call.fail(svc, tt.err)
				rec := serveOrgEmbedding(t, svc, orgTestUserID, call.method, call.path, call.body)
				require.Equal(t, tt.want, rec.Code, rec.Body.String())
				assert.Contains(t, rec.Body.String(), tt.body)
				assert.NotContains(t, rec.Body.String(), "db down")
			})
		}
		t.Run(call.name+": unauthenticated", func(t *testing.T) {
			svc := mocks.NewMockOrganizationEmbeddingProviderServiceInterface(t)
			rec := serveOrgEmbedding(t, svc, "", call.method, call.path, call.body)
			assert.Equal(t, http.StatusUnauthorized, rec.Code, rec.Body.String())
		})
		if call.name == "get" || call.name == "delete" {
			t.Run(call.name+": no provider", func(t *testing.T) {
				svc := mocks.NewMockOrganizationEmbeddingProviderServiceInterface(t)
				call.fail(svc, services.ErrProviderNotFound)
				rec := serveOrgEmbedding(t, svc, orgTestUserID, call.method, call.path, "")
				require.Equal(t, http.StatusNotFound, rec.Code, rec.Body.String())
				assert.Contains(t, rec.Body.String(), "PROVIDER_NOT_FOUND")
			})
		}
	}
}

type embeddingSpecProperty struct {
	Nullable  bool `yaml:"nullable"`
	Minimum   *int `yaml:"minimum"`
	Maximum   *int `yaml:"maximum"`
	MaxLength *int `yaml:"maxLength"`
}

// The body guard and the limits are hand-written copies of the spec's schema.
// A field or a bound changed on one side only fails here.
func TestOrganizationEmbeddingProviderBodyMatchesTheSpec(t *testing.T) {
	raw, err := os.ReadFile("../../schemas/organizations.yaml")
	require.NoError(t, err)
	// Decoded one at a time: other schemas of the file do not fit this struct.
	var schemas map[string]yaml.Node
	require.NoError(t, yaml.Unmarshal(raw, &schemas))
	var schema struct {
		Required   []string                         `yaml:"required"`
		Properties map[string]embeddingSpecProperty `yaml:"properties"`
	}
	node := schemas["UpdateOrganizationEmbeddingProviderRequest"]
	require.NoError(t, node.Decode(&schema))

	body := organizationEmbeddingProviderBody
	assert.ElementsMatch(t, schema.Required, body.required)
	fields := make([]string, 0, len(schema.Properties))
	var nullable []string
	for name, property := range schema.Properties {
		fields = append(fields, name)
		if property.Nullable && !slices.Contains(body.optional, name) {
			nullable = append(nullable, name)
		}
	}
	assert.ElementsMatch(t, fields, append(append([]string{}, body.required...), body.optional...))
	assert.ElementsMatch(t, nullable, body.nullable)

	property := schema.Properties
	for field, want := range map[string]int{
		"name": maxProviderNameLen, "model": maxProviderNameLen, "base_url": maxProviderBaseURLLen,
	} {
		require.NotNil(t, property[field].MaxLength, field)
		assert.Equal(t, want, *property[field].MaxLength, field)
	}
	for field, want := range map[string][2]int{
		"chunk_size":              {1, maxEmbeddingChunkSize},
		"concurrency":             {1, maxEmbeddingConcurrency},
		"batch_size":              {models.EmbeddingBatchSizeMin, models.EmbeddingBatchSizeMax},
		"request_timeout_seconds": {models.EmbeddingRequestTimeoutSecondsMin, models.EmbeddingRequestTimeoutSecondsMax},
	} {
		require.NotNil(t, property[field].Minimum, field)
		require.NotNil(t, property[field].Maximum, field)
		assert.Equal(t, want, [2]int{*property[field].Minimum, *property[field].Maximum}, field)
	}
}

// Every write of a team's own provider is refused, whatever it asks for (#1755).
func TestTeamEmbeddingProviderWritesAreRefused(t *testing.T) {
	const team = "/api/v1/11111111-2222-4333-8444-555555555555"
	const bare, settings = team + "/embedding-providers", team + "/settings/embedding-providers"
	type write struct{ method, path string }
	writes := []write{{http.MethodPost, settings + "/copy"}}
	for _, mount := range []string{bare, settings} {
		writes = append(writes,
			write{http.MethodPost, mount}, write{http.MethodPut, mount + "/provider-1"},
			write{http.MethodDelete, mount + "/provider-1"}, write{http.MethodPost, mount + "/validate"})
	}
	require.Len(t, writes, 9)

	for _, w := range writes {
		for _, tt := range []struct {
			name string
			err  error
			want int
			code string
		}{
			{"refused", &services.EmbeddingProviderOrganizationOnlyError{OrganizationID: orgTestID},
				http.StatusForbidden, "EMBEDDING_PROVIDER_ORGANIZATION_ONLY"},
			{"no team permission", services.ErrPermissionDenied, http.StatusForbidden, "FORBIDDEN"},
			{"failure", errors.New("db down"), http.StatusInternalServerError, "INTERNAL"},
			{"a nil error is still a refusal", nil, http.StatusInternalServerError, "INTERNAL"},
		} {
			t.Run(w.method+" "+strings.TrimPrefix(w.path, team)+": "+tt.name, func(t *testing.T) {
				container := newMockEmbeddingProviderContainer(t)
				container.embeddingProviderService.EXPECT().
					RefuseTeamWrite(mock.Anything, "user-123", "11111111-2222-4333-8444-555555555555").Return(tt.err)
				req := makeAuthenticatedEmbeddingProviderRequest(w.method, w.path, map[string]any{}, "user-123")
				rec := httptest.NewRecorder()

				createTestEmbeddingProviderServer(container).ServeHTTP(rec, req)

				require.Equal(t, tt.want, rec.Code, rec.Body.String())
				assert.Contains(t, rec.Body.String(), tt.code)
				assert.NotContains(t, rec.Body.String(), "db down")
				if tt.name == "refused" {
					assert.Contains(t, rec.Body.String(), orgTestID)
				}
				specconformance.AssertConformsToSpec(t, req, rec)
			})
		}
	}
}
