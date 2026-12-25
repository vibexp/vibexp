package server

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/vibexp/vibexp/internal/config"
	"github.com/vibexp/vibexp/internal/models"
	"github.com/vibexp/vibexp/internal/repositories"
	repomocks "github.com/vibexp/vibexp/internal/repositories/mocks"
	"github.com/vibexp/vibexp/internal/services"
	"github.com/vibexp/vibexp/internal/services/mocks"
	"github.com/vibexp/vibexp/internal/specconformance"
)

const (
	orgViewsPath     = orgTestPath + "/" + orgTestID
	orgViewProjectID = "7d0a1c55-7b6b-4a0f-8a53-0d5c4a1f9e12"
	orgViewSentinel  = "SENTINEL-TEAM-TEXT"
)

// teamViewContainer adds the organization's check to the container of the admin
// configuration tests.
type teamViewContainer struct {
	*adminMockContainer
	views services.OrganizationTeamViewServiceInterface
}

func (c *teamViewContainer) OrganizationTeamViewService() services.OrganizationTeamViewServiceInterface {
	return c.views
}

// serveTeamView sends one GET below the organization's path as orgTestUserID and
// checks the response against the spec.
func serveTeamView(
	t *testing.T, reads *adminMockContainer, views services.OrganizationTeamViewServiceInterface, path string,
) *httptest.ResponseRecorder {
	t.Helper()
	r := chi.NewRouter()
	srv := &Server{
		container: &teamViewContainer{adminMockContainer: reads, views: views}, config: &config.Config{},
		logger: slog.New(slog.DiscardHandler), router: r,
	}
	srv.setupOrganizationsRoutes(r)
	req := httptest.NewRequest(http.MethodGet, orgViewsPath+path, nil)
	req = req.WithContext(context.WithValue(req.Context(), contextKeyUserID, orgTestUserID))
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	specconformance.AssertConformsToSpec(t, req, rec)
	return rec
}

// assertOrganizationViewMatches requires the organization's view of a team's
// configuration to answer exactly what the admin one did. serveAdminConfig calls
// it, so every key set and every planted secret the admin tests pin holds for
// the organization's views as well. The settings audit differs on purpose:
// TestListOrganizationTeamSettingsAudit.
func assertOrganizationViewMatches(
	t *testing.T, c *adminMockContainer, path string, admin *httptest.ResponseRecorder,
) {
	t.Helper()
	const prefix = "/api/v1/admin/teams/"
	if admin.Code != http.StatusOK || !strings.HasPrefix(path, prefix) || strings.Contains(path, "/settings-audit") {
		return
	}
	suffix := strings.TrimPrefix(path, prefix)
	teamID, _, _ := strings.Cut(suffix, "/")
	views := mocks.NewMockOrganizationTeamViewServiceInterface(t)
	views.EXPECT().AuthorizeTeam(mock.Anything, orgTestUserID, orgTestID, teamID).Return(nil).Once()

	rec := serveTeamView(t, c, views, "/teams/"+suffix)

	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	assert.JSONEq(t, admin.Body.String(), rec.Body.String(), "the organization's view differs from the admin one")
}

func TestListOrganizationTeamSettingsAudit(t *testing.T) {
	teamID, shared, foreign, resource := uuid.NewString(), uuid.NewString(), uuid.NewString(), uuid.NewString()
	entry := func(source *string, name string) *models.TeamSettingsAudit {
		return &models.TeamSettingsAudit{
			ID: uuid.NewString(), TeamID: teamID, Surface: models.SettingsAuditSurfaceModelProvider,
			SourceTeamID: source, SourceResourceID: &resource, CreatedAt: time.Now().UTC(),
			Detail: mustAuditDetail(t, map[string]any{
				"source_name": name, "created_name": name + " (copy)", "model": "gpt", "api_key": providerKeySentinel,
			}),
		}
	}
	audit := repomocks.NewMockTeamSettingsAuditRepository(t)
	audit.EXPECT().ListByTeam(mock.Anything, teamID, 3, 3).Return([]*models.TeamSettingsAudit{
		entry(&shared, "Shared provider"), entry(&foreign, orgViewSentinel), entry(nil, orgViewSentinel),
	}, 9, nil)
	users := repomocks.NewMockUserRepository(t)
	users.EXPECT().GetNamesByIDs(mock.Anything, mock.Anything).Return(nil, nil)
	teams := repomocks.NewMockTeamRepository(t)
	teams.EXPECT().GetNamesByIDs(mock.Anything, mock.Anything).
		Return(map[string]string{shared: "Platform", foreign: orgViewSentinel}, nil)
	views := mocks.NewMockOrganizationTeamViewServiceInterface(t)
	views.EXPECT().AuthorizeTeam(mock.Anything, orgTestUserID, orgTestID, teamID).Return(nil)
	views.EXPECT().SharedTeams(mock.Anything, orgTestID, []string{shared, foreign}).
		Return(map[string]bool{shared: true, foreign: false}, nil).Once()
	reads := &adminMockContainer{teamRepo: teams, userRepo: users, settingsAuditRepo: audit}
	path := "/teams/" + teamID + "/config/settings-audit?page=2&limit=3"

	rec := serveTeamView(t, reads, views, path)

	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	assertBodyExcludes(t, rec.Body.Bytes(), orgViewSentinel, foreign, providerKeySentinel)
	var body struct {
		TotalCount int `json:"total_count"`
		Entries    []struct {
			SourceTeamID     *string        `json:"source_team_id"`
			SourceTeamName   *string        `json:"source_team_name"`
			SourceResourceID *string        `json:"source_resource_id"`
			Detail           map[string]any `json:"detail"`
		} `json:"entries"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &body))
	assert.Equal(t, 9, body.TotalCount)
	require.Len(t, body.Entries, 3)
	assert.Equal(t, "Platform", *body.Entries[0].SourceTeamName)
	assert.Equal(t, map[string]any{
		"source_name": "Shared provider", "created_name": "Shared provider (copy)", "model": "gpt",
	}, body.Entries[0].Detail)
	for _, hidden := range body.Entries[1:] {
		assert.Nil(t, hidden.SourceTeamID)
		assert.Nil(t, hidden.SourceTeamName)
		assert.Nil(t, hidden.SourceResourceID)
		assert.Equal(t, map[string]any{"model": "gpt"}, hidden.Detail)
	}

	views.EXPECT().SharedTeams(mock.Anything, orgTestID, mock.Anything).Return(nil, assert.AnError)
	assert.Equal(t, http.StatusInternalServerError, serveTeamView(t, reads, views, path).Code)
	assert.Equal(t, http.StatusBadRequest,
		serveTeamView(t, reads, views, "/teams/"+teamID+"/config/settings-audit?limit=0").Code)
}

func orgViewProjectParts() (models.AdminProjectTeam, models.AdminTeamOwner, time.Time) {
	return models.AdminProjectTeam{ID: memberAccountTeamID, Name: "Platform", Slug: "platform"},
		models.AdminTeamOwner{ID: orgTestTargetID, Email: "ada@example.com", Name: "Ada"},
		time.Date(2026, 5, 1, 0, 0, 0, 0, time.UTC)
}

const orgViewProjectJSON = `"id":"` + orgViewProjectID + `","name":"API","slug":"api",
	"team":{"id":"` + memberAccountTeamID + `","name":"Platform","slug":"platform"},
	"owner":{"id":"` + orgTestTargetID + `","email":"ada@example.com","name":"Ada"},
	"resource_counts":{"prompts":2,"artifacts":0,"memories":0,"blueprints":0,"feed_items":0,"total":2},
	"created_at":"2026-05-01T00:00:00Z","updated_at":"2026-05-01T00:00:00Z"`

func TestListOrganizationProjects(t *testing.T) {
	team, owner, day := orgViewProjectParts()
	teamID, search := memberAccountTeamID, "api"
	views := mocks.NewMockOrganizationTeamViewServiceInterface(t)
	views.EXPECT().ListProjects(mock.Anything, orgTestUserID, orgTestID, repositories.AdminProjectFilters{
		Search: &search, TeamID: &teamID, SortBy: "name", SortOrder: "asc", Page: 2, Limit: 5,
	}).Return(models.AdminProjectList{TotalCount: 6, Page: 2, PerPage: 5, TotalPages: 2,
		Projects: []models.AdminProjectListItem{{
			ID: orgViewProjectID, Name: "API", Slug: "api", Team: team, Owner: owner, CreatedAt: day, UpdatedAt: day,
			ResourceCounts: models.AdminProjectResourceCounts{Prompts: 2, Total: 2},
		}}}, nil)

	rec := serveTeamView(t, nil, views,
		"/projects?search=+api+&team_id="+teamID+"&sort_by=name&sort_order=asc&page=2&limit=5")

	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	assert.JSONEq(t, `{"projects":[{`+orgViewProjectJSON+`,"last_resource_created_at":null}],
		"total_count":6,"page":2,"per_page":5,"total_pages":2}`, rec.Body.String())

	views.EXPECT().ListProjects(mock.Anything, orgTestUserID, orgTestID,
		repositories.AdminProjectFilters{Page: 1, Limit: organizationListDefaultLimit}).
		Return(models.AdminProjectList{Page: 1, PerPage: 20}, nil)
	assert.Contains(t, serveTeamView(t, nil, views, "/projects").Body.String(), `"projects":[]`)

	for _, query := range []string{"page=0", "limit=0", "limit=101", "sort_by=git_url", "sort_order=up", "team_id=x"} {
		assert.Equal(t, http.StatusBadRequest, serveTeamView(t, nil, views, "/projects?"+query).Code, query)
	}
}

// TestGetOrganizationProject hands the handler a project whose own text was not
// removed: the response type has no field for it.
func TestGetOrganizationProject(t *testing.T) {
	team, owner, day := orgViewProjectParts()
	views := mocks.NewMockOrganizationTeamViewServiceInterface(t)
	views.EXPECT().GetProject(mock.Anything, orgTestUserID, orgTestID, orgViewProjectID).
		Return(&models.AdminProjectDetail{
			ID: orgViewProjectID, Name: "API", Slug: "api", Team: team, Owner: owner, CreatedAt: day, UpdatedAt: day,
			Description: orgViewSentinel, GitURL: "https://user:" + orgViewSentinel + "@git.example.com/x",
			Homepage: orgViewSentinel, ResourceCounts: models.AdminProjectResourceCounts{Prompts: 2, Total: 2},
		}, nil)

	rec := serveTeamView(t, nil, views, "/projects/"+orgViewProjectID)

	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	assert.JSONEq(t, `{`+orgViewProjectJSON+`}`, rec.Body.String())
}

func TestOrganizationProjectConfigAndMetrics(t *testing.T) {
	day := time.Date(2026, 5, 1, 0, 0, 0, 0, time.UTC)
	query := services.AdminTimeseriesQuery{From: &day, Granularity: "week"}
	project := orgViewProjectID
	rule := func(projectID *string) []*models.FreshnessRule {
		return []*models.FreshnessRule{{ID: uuid.NewString(), ProjectID: projectID, ResourceTypes: []string{"memory"},
			ThresholdDays: 30, CreatedAt: day, UpdatedAt: day}}
	}
	views := mocks.NewMockOrganizationTeamViewServiceInterface(t)
	views.EXPECT().GetProjectConfig(mock.Anything, orgTestUserID, orgTestID, orgViewProjectID).
		Return(&models.AdminProjectConfig{ProjectRules: rule(&project), TeamWideRules: rule(nil)}, nil)
	views.EXPECT().GetProjectCreationMetrics(mock.Anything, orgTestUserID, orgTestID, orgViewProjectID, query).
		Return(&models.AdminProjectCreationMetrics{From: day, To: day.AddDate(0, 0, 7), Granularity: "week",
			Series: []models.AdminProjectCreationPoint{{Bucket: day, Memories: 3}}}, nil)
	views.EXPECT().GetProjectAccessMetrics(mock.Anything, orgTestUserID, orgTestID, orgViewProjectID, query).
		Return(&models.AdminProjectAccessMetrics{From: day, To: day.AddDate(0, 0, 7), Granularity: "week",
			AccessBySource: []models.AdminSourcePoint{{Bucket: day, Source: "mcp", Count: 4}}}, nil)
	base := "/projects/" + orgViewProjectID
	const params = "?from=2026-05-01T00:00:00Z&granularity=week"

	rec := serveTeamView(t, nil, views, base+"/config")
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	fields := []string{"id", "project_id", "resource_types", "mediums", "threshold_days", "enabled", "created_at", "updated_at"}
	assertJSONKeyPaths(t, rec.Body.Bytes(),
		append(arrayPaths("project_rules", fields), arrayPaths("team_wide_rules", fields)...)...)

	rec = serveTeamView(t, nil, views, base+"/resource-creation-metrics"+params)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	assertJSONKeyPaths(t, rec.Body.Bytes(), append([]string{"from", "to", "granularity"},
		arrayPaths("series", []string{"bucket", "prompts", "memories", "artifacts", "blueprints", "feed_items"})...)...)

	rec = serveTeamView(t, nil, views, base+"/resource-access-metrics"+params)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	assertJSONKeyPaths(t, rec.Body.Bytes(), append([]string{"from", "to", "granularity", "earliest_retained_at"},
		arrayPaths("access_by_source", []string{"bucket", "source", "count"})...)...)

	for _, path := range []string{"/resource-creation-metrics", "/resource-access-metrics"} {
		assert.Equal(t, http.StatusBadRequest, serveTeamView(t, nil, views, base+path+"?granularity=year").Code, path)
	}
}

// refusingTeamViews answers every call with one error.
type refusingTeamViews struct{ err error }

func (r refusingTeamViews) AuthorizeTeam(context.Context, string, string, string) error { return r.err }
func (r refusingTeamViews) SharedTeams(context.Context, string, []string) (map[string]bool, error) {
	return nil, r.err
}
func (r refusingTeamViews) ListProjects(
	context.Context, string, string, repositories.AdminProjectFilters,
) (models.AdminProjectList, error) {
	return models.AdminProjectList{}, r.err
}
func (r refusingTeamViews) GetProject(context.Context, string, string, string) (*models.AdminProjectDetail, error) {
	return nil, r.err
}
func (r refusingTeamViews) GetProjectConfig(
	context.Context, string, string, string,
) (*models.AdminProjectConfig, error) {
	return nil, r.err
}
func (r refusingTeamViews) GetProjectCreationMetrics(
	context.Context, string, string, string, services.AdminTimeseriesQuery,
) (*models.AdminProjectCreationMetrics, error) {
	return nil, r.err
}
func (r refusingTeamViews) GetProjectAccessMetrics(
	context.Context, string, string, string, services.AdminTimeseriesQuery,
) (*models.AdminProjectAccessMetrics, error) {
	return nil, r.err
}

// TestOrganizationTeamViews_Refusals serves every operation without any reader:
// one that read before the check would panic on the nil service.
func TestOrganizationTeamViews_Refusals(t *testing.T) {
	paths := map[string]string{"projects": "/projects"}
	for _, suffix := range []string{"", "/config", "/resource-creation-metrics", "/resource-access-metrics"} {
		paths["project"+suffix] = "/projects/" + orgViewProjectID + suffix
	}
	for name, path := range adminConfigPaths(memberAccountTeamID) {
		paths[name] = strings.TrimPrefix(path, "/api/v1/admin")
	}
	require.Len(t, paths, 14)
	for name, tc := range map[string]struct {
		err    error
		status int
		detail string
	}{
		"no permission":         {services.ErrPermissionDenied, http.StatusForbidden, ""},
		"not in the org":        {services.ErrOrganizationNotFound, http.StatusNotFound, "Organization not found"},
		"no such shared team":   {repositories.ErrTeamNotFound, http.StatusNotFound, "Team not found"},
		"no such project":       {services.ErrOrganizationProjectNotFound, http.StatusNotFound, "Project not found"},
		"an unreadable range":   {&services.ErrAdminTimeseriesRange{Detail: "bad range"}, http.StatusBadRequest, "bad range"},
		"an unexpected failure": {assert.AnError, http.StatusInternalServerError, ""},
	} {
		for op, path := range paths {
			t.Run(name+"/"+op, func(t *testing.T) {
				rec := serveTeamView(t, &adminMockContainer{}, refusingTeamViews{err: tc.err}, path)
				assert.Equal(t, tc.status, rec.Code, rec.Body.String())
				assert.Contains(t, rec.Body.String(), tc.detail)
				assert.NotContains(t, rec.Body.String(), assert.AnError.Error())
			})
		}
	}
}
