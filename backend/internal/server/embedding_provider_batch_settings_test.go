package server

import (
	"os"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"

	"github.com/vibexp/vibexp/internal/models"
)

// --- per-provider batch size and request timeout (#1665) ---

// The spec's minimum/maximum on every request schema agree with the bounds the
// handlers enforce, so a client reading the spec and the server cannot disagree.
func TestBatchSettingsSpecBoundsMatchModels(t *testing.T) {
	raw, err := os.ReadFile("../../schemas/embedding-providers.yaml")
	require.NoError(t, err)
	var schemas map[string]struct {
		Properties map[string]struct {
			Minimum *int `yaml:"minimum"`
			Maximum *int `yaml:"maximum"`
		} `yaml:"properties"`
	}
	require.NoError(t, yaml.Unmarshal(raw, &schemas))

	want := map[string][2]int{
		"batch_size":              {models.EmbeddingBatchSizeMin, models.EmbeddingBatchSizeMax},
		"request_timeout_seconds": {models.EmbeddingRequestTimeoutSecondsMin, models.EmbeddingRequestTimeoutSecondsMax},
	}
	for _, schema := range []string{
		"EmbeddingProvider", "CreateEmbeddingProviderRequest", "UpdateEmbeddingProviderRequest",
		"ValidateEmbeddingProviderRequest", "CopyEmbeddingProviderRequest",
	} {
		for field, bounds := range want {
			prop, ok := schemas[schema].Properties[field]
			require.True(t, ok, "%s.%s is missing from the spec", schema, field)
			require.NotNil(t, prop.Minimum, "%s.%s has no minimum", schema, field)
			require.NotNil(t, prop.Maximum, "%s.%s has no maximum", schema, field)
			assert.Equal(t, bounds, [2]int{*prop.Minimum, *prop.Maximum}, "%s.%s", schema, field)
		}
	}
}
