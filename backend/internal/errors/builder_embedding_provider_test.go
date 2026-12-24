package errors

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestNewEmbeddingProviderOrganizationOnlyError(t *testing.T) {
	err := NewEmbeddingProviderOrganizationOnlyError("org-1")

	assert.Equal(t, http.StatusForbidden, err.Status)
	assert.Equal(t, "EMBEDDING_PROVIDER_ORGANIZATION_ONLY", err.Code)
	assert.NotEmpty(t, err.Title)
	assert.Equal(t, map[string]any{"organization_id": "org-1"}, err.Metadata)
}
