package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/vibexp/vibexp/internal/models"
	organizationsgen "github.com/vibexp/vibexp/internal/server/gen/organizations"
	"github.com/vibexp/vibexp/internal/services"
	"github.com/vibexp/vibexp/internal/services/mocks"
	"github.com/vibexp/vibexp/internal/specconformance"
)

const (
	orgAuditPath       = orgTestPath + "/" + orgTestID + "/audit-events"
	orgAuditExportPath = orgAuditPath + "/export"
)

func orgAuditRouter(svc services.AdminAuditServiceInterface, spy *auditCapture) http.Handler {
	r := chi.NewRouter()
	container := &adminMockContainer{adminAuditService: svc}
	if spy != nil {
		container.auditRecorder = spy
	}
	srv := &Server{container: container, logger: slog.New(slog.DiscardHandler), router: r}
	srv.setupOrganizationsRoutes(r)
	return r
}

// serveOrgAudit sends one request and checks the response against the spec. An
// empty userID sends it unauthenticated.
func serveOrgAudit(
	t *testing.T, svc services.AdminAuditServiceInterface, spy *auditCapture, userID, path string,
) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, path, nil)
	if userID != "" {
		req = req.WithContext(context.WithValue(req.Context(), contextKeyUserID, userID))
	}
	rec := httptest.NewRecorder()
	orgAuditRouter(svc, spy).ServeHTTP(rec, req)
	specconformance.AssertConformsToSpec(t, req, rec)
	return rec
}

// orgAuditQuery sets every filter, and the repository filter it must become.
func orgAuditQuery() (url.Values, models.AuditEventFilter) {
	actor, team, project := uuid.NewString(), uuid.NewString(), uuid.NewString()
	from := time.Date(2026, 10, 1, 0, 0, 0, 0, time.UTC)
	to := from.AddDate(0, 0, 7)
	q := url.Values{
		"actor_user_id": {actor}, "team_id": {team}, "project_id": {project}, "resource_type": {"prompt"},
		"operation": {"prompt.update", "team.created"}, "source": {"mcp", "cli"}, "outcome": {"denied"},
		"from": {from.Format(time.RFC3339)}, "to": {to.Format(time.RFC3339)}, "q": {"10%_off"},
	}
	return q, models.AuditEventFilter{
		ActorUserID: &actor, TeamID: &team, ProjectID: &project, ResourceType: auditStrPtr("prompt"),
		Operations: []models.AuditOperation{models.AuditOpPromptUpdate, models.AuditOpTeamCreated},
		Sources:    []models.AuditSource{models.AuditSourceMCP, models.AuditSourceCLI},
		Outcomes:   []models.AuditOutcome{models.AuditOutcomeDenied},
		From:       &from, To: &to, Query: auditStrPtr("10%_off"), Limit: adminAuditDefaultLimit,
	}
}

func TestListOrganizationAuditEvents(t *testing.T) {
	t.Run("maps every filter and every field", func(t *testing.T) {
		q, want := orgAuditQuery()
		after := models.AuditCursor{CreatedAt: time.Date(2026, 10, 5, 0, 0, 0, 0, time.UTC), ID: uuid.NewString()}
		q.Set("cursor", encodeAdminAuditCursor(after))
		q.Set("limit", "25")
		want.After, want.Limit = &after, 25
		event := fullAuditEvent(uuid.NewString(), after.CreatedAt.Add(-time.Hour))
		next := models.AuditCursor{CreatedAt: event.CreatedAt, ID: event.ID}
		svc := mocks.NewMockAdminAuditServiceInterface(t)
		svc.EXPECT().ListForOrganization(mock.Anything, orgTestUserID, orgTestID, want).
			Return([]models.AuditEvent{event}, &next, nil)

		rec := serveOrgAudit(t, svc, nil, orgTestUserID, orgAuditPath+"?"+q.Encode())

		require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
		// Exactly what the instance list answers for the same event.
		expected, err := toGenAdminAuditEventPage([]models.AuditEvent{event}, &next)
		require.NoError(t, err)
		raw, err := json.Marshal(expected)
		require.NoError(t, err)
		assert.JSONEq(t, string(raw), rec.Body.String())
	})
	t.Run("empty page", func(t *testing.T) {
		svc := mocks.NewMockAdminAuditServiceInterface(t)
		svc.EXPECT().ListForOrganization(mock.Anything, orgTestUserID, orgTestID,
			models.AuditEventFilter{Limit: adminAuditDefaultLimit}).Return(nil, nil, nil)
		rec := serveOrgAudit(t, svc, nil, orgTestUserID, orgAuditPath)
		require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
		assert.JSONEq(t, `{"items":[],"next_cursor":null}`, rec.Body.String())
	})
	t.Run("a broken event is a 500", func(t *testing.T) {
		svc := mocks.NewMockAdminAuditServiceInterface(t)
		svc.EXPECT().ListForOrganization(mock.Anything, mock.Anything, mock.Anything, mock.Anything).
			Return([]models.AuditEvent{{ID: "not-a-uuid"}}, nil, nil)
		assert.Equal(t, http.StatusInternalServerError, serveOrgAudit(t, svc, nil, orgTestUserID, orgAuditPath).Code)
	})
}

func TestExportOrganizationAuditEvents_StreamsWithTheListFilter(t *testing.T) {
	q, want := orgAuditQuery()
	const body = "created_at,operation\r\n2026-10-01T00:00:00Z,prompt.update\r\n"
	svc := mocks.NewMockAdminAuditServiceInterface(t)
	svc.EXPECT().ExportForOrganization(mock.Anything, orgTestUserID, orgTestID, want).
		Return(fakeAdminExport(9, false, body, 1, nil), nil)
	spy := &auditCapture{}

	rec := serveOrgAudit(t, svc, spy, orgTestUserID, orgAuditExportPath+"?"+q.Encode())

	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	assert.Equal(t, body, rec.Body.String())
	assert.Equal(t, `attachment; filename="organization-audit-`+time.Now().UTC().Format("20060102")+`.csv"`,
		rec.Header().Get("Content-Disposition"))
	assert.Equal(t, "9", rec.Header().Get("X-Export-Total-Count"))
	assert.Equal(t, "false", rec.Header().Get("X-Export-Truncated"))
	// The export is an event of the organization, not of the instance.
	assertOneExport(t, spy, "audit", 1, 9, false)
	assert.Equal(t, orgTestID, spy.only(t).event.OrganizationID)
}

// A failure after the CSV started aborts the connection and records nothing.
func TestExportOrganizationAuditEvents_FailureMidStreamAborts(t *testing.T) {
	svc := mocks.NewMockAdminAuditServiceInterface(t)
	svc.EXPECT().ExportForOrganization(mock.Anything, mock.Anything, mock.Anything, mock.Anything).
		Return(fakeAdminExport(2, false, "created_at\r\n", 0, errors.New("connection lost")), nil)
	spy := &auditCapture{}
	req := httptest.NewRequest(http.MethodGet, orgAuditExportPath, nil)
	req = req.WithContext(context.WithValue(req.Context(), contextKeyUserID, orgTestUserID))

	assert.PanicsWithValue(t, http.ErrAbortHandler, func() {
		orgAuditRouter(svc, spy).ServeHTTP(httptest.NewRecorder(), req)
	})
	assert.Empty(t, spy.events())
}

func TestOrganizationAuditEvents_Errors(t *testing.T) {
	for _, path := range []string{orgAuditPath, orgAuditExportPath} {
		for _, query := range []string{
			"operation=nope", "source=nope", "outcome=nope", "team_id=nope",
			"from=2026-10-02T00:00:00Z&to=2026-10-01T00:00:00Z",
			"q=" + strings.Repeat("a", adminAuditMaxQueryLength+1),
		} {
			t.Run(path+" rejects "+query, func(t *testing.T) {
				rec := serveOrgAudit(t, mocks.NewMockAdminAuditServiceInterface(t), nil, orgTestUserID, path+"?"+query)
				assert.Equal(t, http.StatusBadRequest, rec.Code, rec.Body.String())
			})
		}
		t.Run(path+" needs a user", func(t *testing.T) {
			rec := serveOrgAudit(t, mocks.NewMockAdminAuditServiceInterface(t), nil, "", path)
			assert.Equal(t, http.StatusUnauthorized, rec.Code, rec.Body.String())
		})
		for want, err := range map[int]error{
			http.StatusForbidden:           services.ErrPermissionDenied,
			http.StatusNotFound:            fmt.Errorf("%w: %w", services.ErrPermissionDenied, services.ErrOrganizationNotFound),
			http.StatusInternalServerError: errors.New("database gone"),
		} {
			t.Run(path+" "+http.StatusText(want), func(t *testing.T) {
				svc := mocks.NewMockAdminAuditServiceInterface(t)
				if path == orgAuditPath {
					svc.EXPECT().ListForOrganization(mock.Anything, mock.Anything, mock.Anything, mock.Anything).
						Return(nil, nil, err)
				} else {
					svc.EXPECT().ExportForOrganization(mock.Anything, mock.Anything, mock.Anything, mock.Anything).
						Return(services.AdminExport{}, err)
				}
				rec := serveOrgAudit(t, svc, nil, orgTestUserID, path)
				assert.Equal(t, want, rec.Code, rec.Body.String())
			})
		}
	}
	for _, query := range []string{"limit=0", "limit=201", "cursor=nope"} {
		t.Run("list rejects "+query, func(t *testing.T) {
			rec := serveOrgAudit(t, mocks.NewMockAdminAuditServiceInterface(t), nil, orgTestUserID, orgAuditPath+"?"+query)
			assert.Equal(t, http.StatusBadRequest, rec.Code, rec.Body.String())
		})
	}
}

// Both generated enum sets come from the same schema: a filter value valid in
// one domain is valid in the other.
func TestConvertEnumParam(t *testing.T) {
	assert.Nil(t, convertEnumParam[string]((*[]organizationsgen.AdminAuditSource)(nil)))
	got := convertEnumParam[string](&[]organizationsgen.AdminAuditSource{organizationsgen.AdminAuditSourceMcp})
	assert.Equal(t, &[]string{"mcp"}, got)
}
