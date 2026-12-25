package server

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/vibexp/vibexp/internal/container"
	"github.com/vibexp/vibexp/internal/models"
	"github.com/vibexp/vibexp/internal/services"
	servicesmocks "github.com/vibexp/vibexp/internal/services/mocks"
	"github.com/vibexp/vibexp/internal/services/resourceaccess"
)

// staleUntilReadContainer clears the stale state the moment an access is
// recorded, which is the worst case of the background worker that does it.
type staleUntilReadContainer struct {
	container.Container
	freshness services.FreshnessServiceInterface
	accesses  int
}

func (c *staleUntilReadContainer) FreshnessService() services.FreshnessServiceInterface {
	return c.freshness
}

func (c *staleUntilReadContainer) ResourceAccessService() resourceaccess.ResourceAccessService {
	return accessCounter{c: c}
}

type accessCounter struct {
	resourceaccess.ResourceAccessService
	c *staleUntilReadContainer
}

func (a accessCounter) RecordAccess(*models.ResourceAccessEvent) { a.c.accesses++ }

// The read that clears a resource's stale state still says it was stale, as in
// REST (#1943).
func TestMCPGetResource_TellsThatTheResourceWasStale(t *testing.T) {
	for _, resourceType := range []string{resourceTypeMemory, resourceTypeArtifact, resourceTypeBlueprint} {
		t.Run(resourceType, func(t *testing.T) {
			srv, m := newDeleteResourceTestServer(t)
			m.memory.On("GetMemory", testMemberUserID, testTeamUUID, "res-1").
				Return(&models.Memory{ID: "res-1", TeamID: testTeamUUID}, nil).Maybe()
			m.artifact.On("GetArtifactByProjectIDAndSlugInTeam", testMemberUserID, testTeamUUID, testProjectID, "res").
				Return(&models.Artifact{ID: "res-1", TeamID: testTeamUUID}, nil).Maybe()
			m.blueprint.On("GetBlueprintByProjectIDAndSlugInTeam", testMemberUserID, testTeamUUID, testProjectID, "res").
				Return(&models.Blueprint{ID: "res-1", TeamID: testTeamUUID}, nil).Maybe()

			c := &staleUntilReadContainer{Container: srv.container}
			freshness := servicesmocks.NewMockFreshnessServiceInterface(t)
			freshness.EXPECT().GetResourceFreshness(mock.Anything, testTeamUUID, resourceType, "res-1").
				RunAndReturn(func(context.Context, string, string, string) (*models.ResourceFreshnessState, error) {
					if c.accesses > 0 {
						return nil, nil
					}
					return sampleFreshnessState(), nil
				})
			c.freshness = freshness
			srv.container = c

			result, _, err := srv.getResource(context.Background(), nil, &GetResourceParams{
				TeamID: testTeamUUID, ResourceType: resourceType, ID: "res-1", ProjectID: testProjectID, Slug: "res",
			}, testMemberUserID)

			require.NoError(t, err)
			require.False(t, result.IsError, extractText(t, result))
			assert.Contains(t, extractText(t, result), `"freshness"`)
			assert.Equal(t, 1, c.accesses, "the access is still recorded, once")
		})
	}
}
