package server

import (
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/vibexp/vibexp/internal/config"
)

func TestListEmbeddingProviders_Unauthorized(t *testing.T) {
	cfg := &config.Config{}
	logger := slog.New(slog.DiscardHandler)
	srv := New("8080", nil, "test-api-key", cfg, logger)

	tests := []struct {
		name     string
		method   string
		path     string
		expected int
	}{
		{"List Providers - Unauthorized", "GET", "/api/v1/550e8400-e29b-41d4-a716-446655440000/embedding-providers", http.StatusUnauthorized},
		{
			"List Providers via Settings - Unauthorized",
			"GET",
			"/api/v1/550e8400-e29b-41d4-a716-446655440000/settings/embedding-providers",
			http.StatusUnauthorized,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req, err := http.NewRequest(tt.method, tt.path, nil)
			if err != nil {
				t.Fatal(err)
			}

			rr := httptest.NewRecorder()
			srv.ServeHTTP(rr, req)

			if status := rr.Code; status != tt.expected {
				t.Errorf("handler returned wrong status code: got %v want %v",
					status, tt.expected)
			}
		})
	}
}

func TestGetEmbeddingProvider_Unauthorized(t *testing.T) {
	cfg := &config.Config{}
	logger := slog.New(slog.DiscardHandler)
	srv := New("8080", nil, "test-api-key", cfg, logger)

	tests := []struct {
		name     string
		method   string
		path     string
		expected int
	}{
		{
			"Get Provider - Unauthorized",
			"GET",
			"/api/v1/550e8400-e29b-41d4-a716-446655440000/embedding-providers/provider-123",
			http.StatusUnauthorized,
		},
		{
			"Get Provider via Settings - Unauthorized",
			"GET",
			"/api/v1/550e8400-e29b-41d4-a716-446655440000/settings/embedding-providers/provider-123",
			http.StatusUnauthorized,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req, err := http.NewRequest(tt.method, tt.path, nil)
			if err != nil {
				t.Fatal(err)
			}

			rr := httptest.NewRecorder()
			srv.ServeHTTP(rr, req)

			if status := rr.Code; status != tt.expected {
				t.Errorf("handler returned wrong status code: got %v want %v",
					status, tt.expected)
			}
		})
	}
}

func TestGetEmbeddingProvider_BadRequest(t *testing.T) {
	cfg := &config.Config{}
	logger := slog.New(slog.DiscardHandler)
	srv := New("8080", nil, "test-api-key", cfg, logger)

	tests := []struct {
		name     string
		path     string
		expected int
	}{
		// Since #800 a trailing slash is normalised away, so this is the
		// COLLECTION route and answers 401 like any other authenticated path.
		// Before that it matched neither `/embedding-providers` nor
		// `/embedding-providers/{id}` and 404d before auth ran.
		{"Collection with a trailing slash", "/api/v1/550e8400-e29b-41d4-a716-446655440000/embedding-providers/", http.StatusUnauthorized},
		{"Invalid provider ID format", "/api/v1/550e8400-e29b-41d4-a716-446655440000/embedding-providers/invalid-id-format", http.StatusUnauthorized},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req, err := http.NewRequest("GET", tt.path, nil)
			if err != nil {
				t.Fatal(err)
			}
			req.Header.Set("Authorization", "Bearer valid-token")

			rr := httptest.NewRecorder()
			srv.ServeHTTP(rr, req)

			if status := rr.Code; status != tt.expected {
				t.Errorf("handler returned wrong status code: got %v want %v",
					status, tt.expected)
			}
		})
	}
}

// TestEmbeddingProviderHandlers_InvalidPaths asserts how the router resolves
// malformed embedding-provider requests. chi settles path and method matching
// BEFORE running a route group's middleware, so an unrouted path is a 404 and a
// wrong method on a real path is a 405 — neither reaches the auth middleware. Only
// a request that matches a registered method+pattern gets as far as returning 401.
//
// Before #649 every case here returned 401, because the resource-usage route group
// mounted `/api/v1` with auth middleware and matched the prefix of anything under
// it. Removing that group let the real statuses surface.
func TestEmbeddingProviderHandlers_InvalidPaths(t *testing.T) {
	cfg := &config.Config{}
	logger := slog.New(slog.DiscardHandler)
	srv := New("8080", nil, "test-api-key", cfg, logger)

	tests := []struct {
		name     string
		method   string
		path     string
		expected int
	}{
		// No registered pattern matches these two extra segments — router 404s before auth.
		{"Invalid provider path", "GET", "/api/v1/550e8400-e29b-41d4-a716-446655440000/embedding-providers/invalid/path", http.StatusNotFound},
		{"Invalid settings path", "GET", "/api/v1/550e8400-e29b-41d4-a716-446655440000/settings/embedding-providers/invalid/path", http.StatusNotFound},
		// Path matches but the method does not: a team's provider is only read → 405.
		{"Method not allowed on get", "POST", "/api/v1/550e8400-e29b-41d4-a716-446655440000/embedding-providers/provider-123", http.StatusMethodNotAllowed},
		// Reaches the auth middleware and is rejected there: there is no "validate"
		// route, so it is read as an id.
		{"Unauthenticated GET on validate (matches /{id})", "GET", "/api/v1/550e8400-e29b-41d4-a716-446655440000/embedding-providers/validate", http.StatusUnauthorized},
		{"Create is gone", "POST", "/api/v1/550e8400-e29b-41d4-a716-446655440000/embedding-providers", http.StatusMethodNotAllowed},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req, err := http.NewRequest(tt.method, tt.path, nil)
			if err != nil {
				t.Fatal(err)
			}

			rr := httptest.NewRecorder()
			srv.ServeHTTP(rr, req)

			if status := rr.Code; status != tt.expected {
				t.Errorf("handler returned wrong status code: got %v want %v",
					status, tt.expected)
			}
		})
	}
}

type authHeaderTestCase struct {
	name          string
	method        string
	path          string
	body          string
	authorization string
	expected      int
}

func runAuthHeaderTest(t *testing.T, srv *Server, tt authHeaderTestCase) {
	var body io.Reader
	if tt.body != "" {
		body = strings.NewReader(tt.body)
	}

	req, err := http.NewRequest(tt.method, tt.path, body)
	if err != nil {
		t.Fatal(err)
	}
	if tt.body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	req.Header.Set("Authorization", tt.authorization)

	rr := httptest.NewRecorder()
	srv.ServeHTTP(rr, req)

	if status := rr.Code; status != tt.expected {
		t.Errorf("handler returned wrong status code: got %v want %v", status, tt.expected)
	}
}

func TestEmbeddingProviderHandlers_WithAuthHeaders(t *testing.T) {
	cfg := &config.Config{}
	logger := slog.New(slog.DiscardHandler)
	srv := New("8080", nil, "test-api-key", cfg, logger)

	tests := []authHeaderTestCase{
		{"List with valid token", "GET", "/api/v1/550e8400-e29b-41d4-a716-446655440000/embedding-providers", "",
			"Bearer valid-jwt-token", http.StatusUnauthorized},
		{"Get with valid token", "GET", "/api/v1/550e8400-e29b-41d4-a716-446655440000/embedding-providers/provider-123", "",
			"Bearer valid-jwt-token", http.StatusUnauthorized},
		{"List with invalid token", "GET", "/api/v1/550e8400-e29b-41d4-a716-446655440000/embedding-providers", "",
			"Bearer invalid-token", http.StatusUnauthorized},
		{"Get with invalid token", "GET", "/api/v1/550e8400-e29b-41d4-a716-446655440000/embedding-providers/provider-123", "",
			"Bearer invalid-token", http.StatusUnauthorized},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			runAuthHeaderTest(t, srv, tt)
		})
	}
}
