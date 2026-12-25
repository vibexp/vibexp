package server

import (
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/go-chi/chi/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/vibexp/vibexp/internal/config"
	"github.com/vibexp/vibexp/internal/models"
	"github.com/vibexp/vibexp/internal/repositories"
	repomocks "github.com/vibexp/vibexp/internal/repositories/mocks"
	"github.com/vibexp/vibexp/internal/services"
	"github.com/vibexp/vibexp/internal/services/mocks"
)

// A caller who is not in the team, or not any more, gets the answer of the
// other team routes from the blueprint statistics too.
func TestBlueprintStats_WithoutAccessToTheTeam(t *testing.T) {
	logger := slog.New(slog.DiscardHandler)
	members := repomocks.NewMockTeamMemberRepository(t)
	members.EXPECT().GetByTeamAndUser(mock.Anything, testTeamUUID, testMemberUserID).
		Return(nil, repositories.ErrTeamMemberNotFound)
	srv := New("8080", nil, "test-api-key", &config.Config{}, logger)
	srv.container = &TestContainer{
		BlueprintServiceMock: mocks.NewMockBlueprintServiceInterface(t),
		TeamAccessMock:       services.NewTeamAccessResolver(members),
		TeamRepositoryMock:   stubTeamResolution(t, []models.Team{memberTeam()}),
	}
	router := chi.NewRouter()
	srv.setupBlueprintRoutes(router)

	answer := func(path string) (status int, code, detail any) {
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, denialRequest(http.MethodGet, "/api/v1/"+testTeamUUID+path, "session", ""))
		var problem map[string]any
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &problem))
		return rec.Code, problem["code"], problem["detail"]
	}
	listStatus, listCode, listDetail := answer("/blueprints")
	status, code, detail := answer("/blueprints/stats")
	assert.Equal(t, http.StatusForbidden, status)
	assert.Equal(t, listStatus, status)
	assert.Equal(t, listCode, code)
	assert.Equal(t, listDetail, detail)
}
