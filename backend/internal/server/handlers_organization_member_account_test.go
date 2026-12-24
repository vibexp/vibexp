package server

import (
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/vibexp/vibexp/internal/config"
	"github.com/vibexp/vibexp/internal/models"
	"github.com/vibexp/vibexp/internal/repositories"
	"github.com/vibexp/vibexp/internal/services"
	"github.com/vibexp/vibexp/internal/services/mocks"
	"github.com/vibexp/vibexp/internal/specconformance"
)

const memberAccountTeamID = "7d0a1c55-7b6b-4a0f-8a53-0d5c4a1f9e11"

type memberAccountContainer struct {
	BaseMockContainer
	accounts services.OrganizationMemberAccountServiceInterface
}

func (c *memberAccountContainer) OrganizationMemberAccountService() services.OrganizationMemberAccountServiceInterface {
	return c.accounts
}

// serveMemberAccount sends one request below the member's path as orgTestUserID
// and checks the response against the spec.
func serveMemberAccount(
	t *testing.T, svc services.OrganizationMemberAccountServiceInterface, method, suffix string,
) *httptest.ResponseRecorder {
	t.Helper()
	r := chi.NewRouter()
	srv := &Server{
		container: &memberAccountContainer{accounts: svc}, config: &config.Config{},
		logger: slog.New(slog.DiscardHandler), router: r,
	}
	srv.setupOrganizationsRoutes(r)
	req := httptest.NewRequest(method, orgMemberRolePath+suffix, nil)
	req = req.WithContext(context.WithValue(req.Context(), contextKeyUserID, orgTestUserID))
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	specconformance.AssertConformsToSpec(t, req, rec)
	return rec
}

func TestGetOrganizationMember(t *testing.T) {
	svc := mocks.NewMockOrganizationMemberAccountServiceInterface(t)
	svc.EXPECT().GetProfile(mock.Anything, orgTestUserID, orgTestID, orgTestTargetID).
		Return(&models.OrganizationMemberProfile{
			Member: testMemberDetail(), NeedsSetup: true,
			Teams: []models.OrganizationMemberTeam{{ID: memberAccountTeamID, Name: "Platform", Role: "admin"}},
		}, nil).Once()

	rec := serveMemberAccount(t, svc, http.MethodGet, "")

	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	assert.JSONEq(t, `{"member":`+testMemberJSON+`,"needs_setup":true,
		"teams":[{"id":"`+memberAccountTeamID+`","name":"Platform","role":"admin"}]}`, rec.Body.String())

	svc.EXPECT().GetProfile(mock.Anything, orgTestUserID, orgTestID, orgTestTargetID).
		Return(&models.OrganizationMemberProfile{Member: testMemberDetail()}, nil).Once()
	assert.Contains(t, serveMemberAccount(t, svc, http.MethodGet, "").Body.String(), `"teams":[]`)
}

func TestGetOrganizationMemberInsights(t *testing.T) {
	counts := models.AdminResourceCounts{Prompts: 2, Total: 2}
	svc := mocks.NewMockOrganizationMemberAccountServiceInterface(t)
	svc.EXPECT().GetInsights(mock.Anything, orgTestUserID, orgTestID, orgTestTargetID).
		Return(&models.AdminUserInsights{Totals: counts, Teams: []models.AdminUserTeamResourceCounts{
			{TeamID: memberAccountTeamID, TeamName: "Platform", IsMember: true, Counts: counts},
		}}, nil)

	rec := serveMemberAccount(t, svc, http.MethodGet, "/insights")

	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	const countsJSON = `{"prompts":2,"memories":0,"artifacts":0,"blueprints":0,"agents":0,"feeds":0,
		"feed_items":0,"comments":0,"attachments":0,"total":2}`
	assert.JSONEq(t, `{"user_id":"`+orgTestTargetID+`","totals":`+countsJSON+`,"teams":[
		{"team_id":"`+memberAccountTeamID+`","team_name":"Platform","is_member":true,"counts":`+countsJSON+`}]}`,
		rec.Body.String())
}

func TestOrganizationMemberMetrics(t *testing.T) {
	day := time.Date(2026, 5, 1, 0, 0, 0, 0, time.UTC)
	query := services.AdminTimeseriesQuery{From: &day, Granularity: "week"}
	svc := mocks.NewMockOrganizationMemberAccountServiceInterface(t)
	svc.EXPECT().GetCreationMetrics(mock.Anything, orgTestUserID, orgTestID, orgTestTargetID, query).
		Return(&models.AdminUserCreationMetrics{
			From: day, To: day.AddDate(0, 0, 7), Granularity: "week",
			Series: []models.AdminUserCreationPoint{{Bucket: day, Comments: 3}},
		}, nil)
	svc.EXPECT().GetAccessMetrics(mock.Anything, orgTestUserID, orgTestID, orgTestTargetID, query).
		Return(&models.AdminUserAccessMetrics{
			From: day, To: day.AddDate(0, 0, 7), Granularity: "week",
			AccessBySource: []models.AdminSourcePoint{{Bucket: day, Source: "mcp", Count: 4}},
		}, nil)
	const params = "?from=2026-05-01T00:00:00Z&granularity=week"

	rec := serveMemberAccount(t, svc, http.MethodGet, "/resource-creation-metrics"+params)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	assert.Contains(t, rec.Body.String(), `"comments":3`)

	rec = serveMemberAccount(t, svc, http.MethodGet, "/resource-access-metrics"+params)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	assert.Contains(t, rec.Body.String(), `"access_by_source":[{"bucket":"2026-05-01T00:00:00Z","count":4,"source":"mcp"}]`)

	for _, path := range []string{"/resource-creation-metrics", "/resource-access-metrics"} {
		assert.Equal(t, http.StatusBadRequest,
			serveMemberAccount(t, svc, http.MethodGet, path+"?granularity=year").Code, path)
	}
}

func TestEmailOrganizationMemberLink(t *testing.T) {
	expiresAt := time.Date(2026, 5, 1, 0, 0, 0, 0, time.UTC)
	for path, purpose := range map[string]string{"/setup-link": "setup", "/reset-link": "reset"} {
		svc := mocks.NewMockOrganizationMemberAccountServiceInterface(t)
		svc.EXPECT().EmailLink(mock.Anything, orgTestUserID, orgTestID, orgTestTargetID, purpose).Return(expiresAt, nil)

		rec := serveMemberAccount(t, svc, http.MethodPost, path)

		require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
		assert.JSONEq(t, `{"expires_at":"2026-05-01T00:00:00Z"}`, rec.Body.String())
	}
}

func TestOrganizationMemberAccountErrors(t *testing.T) {
	for name, tc := range map[string]struct {
		err    error
		status int
		code   string
	}{
		"not a member of the organization": {repositories.ErrOrganizationMemberNotFound, http.StatusNotFound, "RESOURCE_NOT_FOUND"},
		"no such organization":             {services.ErrOrganizationNotFound, http.StatusNotFound, "RESOURCE_NOT_FOUND"},
		"no permission":                    {services.ErrPermissionDenied, http.StatusForbidden, "FORBIDDEN"},
		"an owner":                         {services.ErrOrganizationLinkOwnerOnly, http.StatusForbidden, "FORBIDDEN"},
		"own account":                      {services.ErrOrganizationLinkOwnAccount, http.StatusBadRequest, "BAD_REQUEST"},
		"password sign-in off":             {services.ErrAdminLocalSignInOff, http.StatusConflict, "password_login_disabled"},
		"no email":                         {services.ErrAccountEmailUnavailable, http.StatusConflict, "email_unavailable"},
		"an account that gets none":        {services.ErrAccountLinkIneligible, http.StatusConflict, "RESOURCE_CONFLICT"},
		"too soon":                         {services.ErrAccountLinkTooRecent, http.StatusTooManyRequests, "RATE_LIMIT_EXCEEDED"},
		"a failed send":                    {assert.AnError, http.StatusInternalServerError, "INTERNAL_ERROR"},
	} {
		t.Run(name, func(t *testing.T) {
			svc := mocks.NewMockOrganizationMemberAccountServiceInterface(t)
			svc.EXPECT().EmailLink(mock.Anything, orgTestUserID, orgTestID, orgTestTargetID, "reset").
				Return(time.Time{}, tc.err)

			rec := serveMemberAccount(t, svc, http.MethodPost, "/reset-link")

			assert.Equal(t, tc.status, rec.Code, rec.Body.String())
			assert.Contains(t, rec.Body.String(), `"code":"`+tc.code+`"`)
		})
	}
	t.Run("the reads map them too", func(t *testing.T) {
		svc := mocks.NewMockOrganizationMemberAccountServiceInterface(t)
		notMember := repositories.ErrOrganizationMemberNotFound
		svc.EXPECT().GetProfile(mock.Anything, mock.Anything, mock.Anything, mock.Anything).Return(nil, notMember)
		svc.EXPECT().GetInsights(mock.Anything, mock.Anything, mock.Anything, mock.Anything).Return(nil, notMember)
		svc.EXPECT().GetCreationMetrics(mock.Anything, mock.Anything, mock.Anything, mock.Anything, mock.Anything).
			Return(nil, &services.ErrAdminTimeseriesRange{Detail: "bad range"})
		svc.EXPECT().GetAccessMetrics(mock.Anything, mock.Anything, mock.Anything, mock.Anything, mock.Anything).
			Return(nil, notMember)
		assert.Equal(t, http.StatusNotFound, serveMemberAccount(t, svc, http.MethodGet, "").Code)
		assert.Equal(t, http.StatusNotFound, serveMemberAccount(t, svc, http.MethodGet, "/insights").Code)
		assert.Equal(t, http.StatusBadRequest,
			serveMemberAccount(t, svc, http.MethodGet, "/resource-creation-metrics").Code)
		assert.Equal(t, http.StatusNotFound, serveMemberAccount(t, svc, http.MethodGet, "/resource-access-metrics").Code)
	})
}
