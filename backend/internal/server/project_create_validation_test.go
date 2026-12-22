package server

import (
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/vibexp/vibexp/internal/models"
	repomocks "github.com/vibexp/vibexp/internal/repositories/mocks"
	"github.com/vibexp/vibexp/internal/services"
)

// POST /projects runs the real ProjectService, so this pins that the create
// rules live in the service (shared with MCP) and surface as a 400 (#1700).
func TestCreateProjectRoute_RejectsInvalidInputWith400(t *testing.T) {
	tests := []struct {
		name, body, wantMsg string
	}{
		{"malformed slug", `{"name":"Alpha","slug":"My Project!"}`, "slug must be lowercase letters and digits"},
		{"malformed git_url", `{"name":"Alpha","slug":"alpha","git_url":"not a url"}`,
			"git_url must be an http or https URL"},
		{"non-http homepage", `{"name":"Alpha","slug":"alpha","homepage":"ftp://example.com"}`,
			"homepage must be an http or https URL"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newAuditRouteFixture(t)
			logger := slog.New(slog.DiscardHandler)
			members := repomocks.NewMockTeamMemberRepository(t)
			members.EXPECT().GetByTeamAndUser(mock.Anything, writeTestTeamID, writeTestUserID).
				Return(&models.TeamMember{
					TeamID: writeTestTeamID, UserID: writeTestUserID, Role: models.TeamMemberRoleOwner,
				}, nil).Maybe()
			// No Create expectation: invalid input must never reach the repository.
			repo := repomocks.NewMockProjectRepository(t)
			container, ok := f.srv.container.(*auditTestContainer)
			require.True(t, ok)
			teamAccess := services.NewTeamAccessResolver(members)
			container.TeamAccessMock = teamAccess
			container.ProjectServiceMock = services.NewProjectService(
				repo, nil, services.NewAuthorizationService(teamAccess, logger), nil, logger)

			w := httptest.NewRecorder()
			f.router.ServeHTTP(w, auditRequest(http.MethodPost, "/api/v1/"+writeTestTeamID+"/projects/", tt.body))

			assert.Equal(t, http.StatusBadRequest, w.Code, w.Body.String())
			assert.Contains(t, w.Body.String(), tt.wantMsg)
			assert.Empty(t, f.rec.events(), "a rejected create records no audit event")
		})
	}
}
