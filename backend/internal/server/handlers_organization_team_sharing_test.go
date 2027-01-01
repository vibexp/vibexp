package server

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/vibexp/vibexp/internal/models"
	"github.com/vibexp/vibexp/internal/repositories"
	"github.com/vibexp/vibexp/internal/services"
	"github.com/vibexp/vibexp/internal/services/mocks"
	"github.com/vibexp/vibexp/internal/specconformance"
)

type teamSharingContainer struct {
	BaseMockContainer
	sharing services.OrganizationTeamSharingServiceInterface
}

func (c *teamSharingContainer) OrganizationTeamSharingService() services.OrganizationTeamSharingServiceInterface {
	return c.sharing
}

func serveTeamSharing(
	t *testing.T, svc services.OrganizationTeamSharingServiceInterface, method, teamID, body string,
) *httptest.ResponseRecorder {
	t.Helper()
	r := chi.NewRouter()
	srv := &Server{
		container: &teamSharingContainer{sharing: svc},
		logger:    slog.New(slog.DiscardHandler),
		router:    r,
	}
	srv.setupOrganizationsRoutes(r)
	path := orgTestPath + "/" + orgTestID + "/teams/" + teamID + "/sharing"
	var reader *strings.Reader
	if body != "" {
		reader = strings.NewReader(body)
	} else {
		reader = strings.NewReader("")
	}
	req := httptest.NewRequest(method, path, reader)
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	req = req.WithContext(context.WithValue(req.Context(), contextKeyUserID, orgTestUserID))
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	specconformance.AssertConformsToSpec(t, req, rec)
	return rec
}

func TestGetOrganizationTeamSharing(t *testing.T) {
	sourceTeamID := uuid.NewString()
	targetTeamID := uuid.NewString()

	t.Run("returns selected sharing", func(t *testing.T) {
		svc := mocks.NewMockOrganizationTeamSharingServiceInterface(t)
		svc.EXPECT().Get(mock.Anything, orgTestUserID, orgTestID, sourceTeamID).Return(&models.TeamSharing{
			TeamID:        sourceTeamID,
			Mode:          models.TeamSharingModeSelected,
			TargetTeamIDs: models.JSONArray[string]{targetTeamID},
		}, nil).Once()

		rec := serveTeamSharing(t, svc, http.MethodGet, sourceTeamID, "")
		require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
		assert.JSONEq(t, fmt.Sprintf(
			`{"team_id":%q,"mode":"selected","target_team_ids":[%q]}`, sourceTeamID, targetTeamID,
		), rec.Body.String())
	})

	t.Run("off returns empty target_team_ids array never null", func(t *testing.T) {
		svc := mocks.NewMockOrganizationTeamSharingServiceInterface(t)
		svc.EXPECT().Get(mock.Anything, orgTestUserID, orgTestID, sourceTeamID).Return(&models.TeamSharing{
			TeamID: sourceTeamID,
			Mode:   models.TeamSharingModeOff,
		}, nil).Once()

		rec := serveTeamSharing(t, svc, http.MethodGet, sourceTeamID, "")
		require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
		assert.JSONEq(t, fmt.Sprintf(
			`{"team_id":%q,"mode":"off","target_team_ids":[]}`, sourceTeamID,
		), rec.Body.String())
	})

	t.Run("error statuses", func(t *testing.T) {
		cases := map[string]struct {
			err  error
			want int
		}{
			"forbidden":    {services.ErrPermissionDenied, http.StatusForbidden},
			"org hidden":   {fmt.Errorf("%w: %w", services.ErrPermissionDenied, services.ErrOrganizationNotFound), http.StatusNotFound},
			"team missing": {repositories.ErrTeamNotFound, http.StatusNotFound},
			"internal":     {errors.New("db down"), http.StatusInternalServerError},
		}
		for name, tc := range cases {
			t.Run(name, func(t *testing.T) {
				svc := mocks.NewMockOrganizationTeamSharingServiceInterface(t)
				svc.EXPECT().Get(mock.Anything, orgTestUserID, orgTestID, sourceTeamID).Return(nil, tc.err).Once()
				rec := serveTeamSharing(t, svc, http.MethodGet, sourceTeamID, "")
				assert.Equal(t, tc.want, rec.Code, rec.Body.String())
			})
		}
	})
}

func TestUpdateOrganizationTeamSharing(t *testing.T) {
	sourceTeamID := uuid.NewString()
	targetTeamID := uuid.NewString()

	t.Run("sets all mode", func(t *testing.T) {
		svc := mocks.NewMockOrganizationTeamSharingServiceInterface(t)
		svc.EXPECT().Update(mock.Anything, orgTestUserID, orgTestID, sourceTeamID, models.TeamSharingModeAll, []string(nil)).
			Return(&models.TeamSharing{
				TeamID:        sourceTeamID,
				Mode:          models.TeamSharingModeAll,
				TargetTeamIDs: models.JSONArray[string]{},
			}, nil).Once()

		rec := serveTeamSharing(t, svc, http.MethodPut, sourceTeamID, `{"mode":"all"}`)
		require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
		assert.JSONEq(t, fmt.Sprintf(
			`{"team_id":%q,"mode":"all","target_team_ids":[]}`, sourceTeamID,
		), rec.Body.String())
	})

	t.Run("sets selected mode", func(t *testing.T) {
		svc := mocks.NewMockOrganizationTeamSharingServiceInterface(t)
		svc.EXPECT().Update(mock.Anything, orgTestUserID, orgTestID, sourceTeamID, models.TeamSharingModeSelected, []string{targetTeamID}).
			Return(&models.TeamSharing{
				TeamID:        sourceTeamID,
				Mode:          models.TeamSharingModeSelected,
				TargetTeamIDs: models.JSONArray[string]{targetTeamID},
			}, nil).Once()

		rec := serveTeamSharing(t, svc, http.MethodPut, sourceTeamID,
			fmt.Sprintf(`{"mode":"selected","target_team_ids":[%q]}`, targetTeamID))
		require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
		assert.JSONEq(t, fmt.Sprintf(
			`{"team_id":%q,"mode":"selected","target_team_ids":[%q]}`, sourceTeamID, targetTeamID,
		), rec.Body.String())
	})

	t.Run("rejects unknown or missing fields and invalid mode", func(t *testing.T) {
		for name, body := range map[string]string{
			"missing mode":  `{}`,
			"unknown field": `{"mode":"off","extra":true}`,
			"invalid mode":  `{"mode":"everyone"}`,
			"bad target id": `{"mode":"selected","target_team_ids":["not-a-uuid"]}`,
		} {
			t.Run(name, func(t *testing.T) {
				svc := mocks.NewMockOrganizationTeamSharingServiceInterface(t)
				rec := serveTeamSharing(t, svc, http.MethodPut, sourceTeamID, body)
				assert.Equal(t, http.StatusBadRequest, rec.Code, rec.Body.String())
			})
		}
	})

	t.Run("maps service errors", func(t *testing.T) {
		cases := map[string]struct {
			err  error
			want int
		}{
			"forbidden":           {services.ErrPermissionDenied, http.StatusForbidden},
			"org not found":       {fmt.Errorf("%w: %w", services.ErrPermissionDenied, services.ErrOrganizationNotFound), http.StatusNotFound},
			"team not found":      {repositories.ErrTeamNotFound, http.StatusNotFound},
			"personal source":     {services.ErrTeamSharingPersonalSource, http.StatusBadRequest},
			"personal target":     {services.ErrTeamSharingPersonalTarget, http.StatusBadRequest},
			"self target":         {services.ErrTeamSharingSelfTarget, http.StatusBadRequest},
			"targets required":    {services.ErrTeamSharingTargetsRequired, http.StatusBadRequest},
			"targets not allowed": {services.ErrTeamSharingTargetsNotAllowed, http.StatusBadRequest},
			"duplicate targets":   {services.ErrTeamSharingDuplicateTargets, http.StatusBadRequest},
			"target not found":    {services.ErrTeamSharingTargetNotFound, http.StatusBadRequest},
			"legacy embedding":    {services.ErrTeamSharingLegacyEmbeddingProv, http.StatusBadRequest},
			"internal":            {errors.New("db down"), http.StatusInternalServerError},
		}
		for name, tc := range cases {
			t.Run(name, func(t *testing.T) {
				svc := mocks.NewMockOrganizationTeamSharingServiceInterface(t)
				svc.EXPECT().Update(mock.Anything, orgTestUserID, orgTestID, sourceTeamID, models.TeamSharingModeAll, []string(nil)).
					Return(nil, tc.err).Once()
				rec := serveTeamSharing(t, svc, http.MethodPut, sourceTeamID, `{"mode":"all"}`)
				assert.Equal(t, tc.want, rec.Code, rec.Body.String())
				assert.NotContains(t, rec.Body.String(), "db down")
			})
		}
	})
}
