package models

import (
	"time"
)

// Bounds of a provider's batch_size and request_timeout_seconds (#1665). The
// batch size cap matches text-embeddings-inference's default
// --max-client-batch-size: the setting only lowers the batch for a slow backend,
// never raises it past the limit that made long entities un-embeddable (#756).
// The spec's minimum/maximum, the validate tags and the DB CHECKs mirror these.
const (
	EmbeddingBatchSizeMin             = 1
	EmbeddingBatchSizeMax             = 32
	EmbeddingRequestTimeoutSecondsMin = 5
	EmbeddingRequestTimeoutSecondsMax = 300
)

// EmbeddingProvider is the provider of a team or of an organization (#1755).
// Exactly one of TeamID and OrganizationID is set. A team's provider is legacy
// and read-only; UserID is its creator and is empty for an organization's.
type EmbeddingProvider struct {
	ID             string  `json:"id" db:"id"`
	UserID         string  `json:"user_id" db:"user_id"`
	TeamID         *string `json:"team_id,omitempty" db:"team_id"`
	OrganizationID *string `json:"organization_id,omitempty" db:"organization_id"`
	Name           string  `json:"name" db:"name"`
	ProviderType   string  `json:"provider_type" db:"provider_type"`
	Model          string  `json:"model" db:"model"`
	ChunkSize      int     `json:"chunk_size" db:"chunk_size"`
	ChunkOverlap   int     `json:"chunk_overlap" db:"chunk_overlap"`
	Concurrency    int     `json:"concurrency" db:"concurrency"`
	// BatchSize is how many chunks go into one /embeddings request and
	// RequestTimeoutSeconds bounds each such request (#1665). Lower the first and
	// raise the second for a slow or CPU-only provider.
	BatchSize             int       `json:"batch_size" db:"batch_size"`
	RequestTimeoutSeconds int       `json:"request_timeout_seconds" db:"request_timeout_seconds"`
	QueryPrefix           *string   `json:"query_prefix,omitempty" db:"query_prefix"`
	DocumentPrefix        *string   `json:"document_prefix,omitempty" db:"document_prefix"`
	IsDefault             bool      `json:"is_default" db:"is_default"`
	BaseURL               *string   `json:"base_url,omitempty" db:"base_url"`
	APIKeyEncrypted       *string   `json:"-" db:"api_key_encrypted"`
	Configuration         string    `json:"configuration" db:"configuration"`
	CreatedAt             time.Time `json:"created_at" db:"created_at"`
	UpdatedAt             time.Time `json:"updated_at" db:"updated_at"`
	Version               int64     `json:"version" db:"version"`
}

// SaveOrganizationEmbeddingProviderRequest is the whole of an organization's
// embedding provider: saving replaces every field.
type SaveOrganizationEmbeddingProviderRequest struct {
	Name                  string
	ProviderType          string
	Model                 string
	BaseURL               string
	ChunkSize             int
	ChunkOverlap          int
	Concurrency           int
	BatchSize             int
	RequestTimeoutSeconds int
	QueryPrefix           *string
	DocumentPrefix        *string
	// APIKey is nil to keep the stored key, which is allowed only while the
	// provider type and base URL stay the same, and "" to store none.
	// #nosec G117 - Request struct field for API key input, not a hardcoded secret
	APIKey *string
}

type EmbeddingProviderResponse struct {
	EmbeddingProvider
	HasAPIKey bool `json:"has_api_key"`
}

type EmbeddingProviderListResponse struct {
	EmbeddingProviders JSONArray[EmbeddingProviderResponse] `json:"embedding_providers"`
	TotalCount         int                                  `json:"total_count"`
	Page               int                                  `json:"page"`
	PerPage            int                                  `json:"per_page"`
	TotalPages         int                                  `json:"total_pages"`
}

type ValidateEmbeddingProviderRequest struct {
	ProviderType string `json:"provider_type" validate:"required"`
	Model        string `json:"model" validate:"required,min=1,max=255"`
	BaseURL      string `json:"base_url" validate:"required,url"`
	// BatchSize / RequestTimeoutSeconds let the probe run with the values that
	// will be saved; nil means the default.
	BatchSize             *int `json:"batch_size,omitempty" validate:"omitempty,min=1,max=32"`
	RequestTimeoutSeconds *int `json:"request_timeout_seconds,omitempty" validate:"omitempty,min=5,max=300"`
	// #nosec G117 - Request struct field for API key input, not a hardcoded secret
	APIKey        *string                `json:"api_key,omitempty"`
	Configuration map[string]interface{} `json:"configuration,omitempty"`
}

type ValidateEmbeddingProviderResponse struct {
	IsValid bool                             `json:"is_valid"`
	Message string                           `json:"message"`
	Details ValidateEmbeddingProviderDetails `json:"details,omitempty"`
}

// ValidateEmbeddingProviderDetails carries diagnostic details from a validation
// probe. Dimension is the vector width the provider returned, checked against the
// fixed EmbeddingVectorDimensions the store requires.
type ValidateEmbeddingProviderDetails struct {
	ResponseTime int    `json:"response_time_ms,omitempty"`
	StatusCode   int    `json:"status_code,omitempty"`
	Dimension    int    `json:"dimension,omitempty"`
	ErrorDetails string `json:"error_details,omitempty"`
}
