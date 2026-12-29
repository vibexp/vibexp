package server

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/vibexp/vibexp/internal/config"
	"github.com/vibexp/vibexp/internal/models"
	"github.com/vibexp/vibexp/internal/repositories"
	"github.com/vibexp/vibexp/internal/services"
	servicesmocks "github.com/vibexp/vibexp/internal/services/mocks"
	"github.com/vibexp/vibexp/internal/specconformance"
)

const (
	adminOrgsPath = "/api/v1/admin/organizations"
	adminOrgID    = "7c0a1f0e-52f3-4c39-9a5e-6f2b1f5a1c11"
	adminOrgOwner = "3f1c9a52-0a7e-4d0e-9a55-3f5a7a0c1d22"
)

func serveAdminOrgs(
	t *testing.T, svc services.AdminOrganizationServiceInterface, method, path string, body any,
) *httptest.ResponseRecorder {
	t.Helper()
	srv := newAdminTestServer(&config.Config{}, &adminMockContainer{organizations: svc})
	req := instanceEmailRequest(t, method, path, body)
	rr := serveInstanceEmail(t, mountAdminStrictRouter(srv), req)
	specconformance.AssertConformsToSpec(t, req, rr)
	return rr
}

func adminOrg(owners ...models.AdminOrganizationOwner) models.AdminOrganization {
	return models.AdminOrganization{
		Organization: models.Organization{
			ID: adminOrgID, Name: "Acme", Slug: "acme", Status: models.OrganizationStatusActive,
			CreatedAt: time.Now(), UpdatedAt: time.Now(),
		},
		Owners: owners,
		Usage:  models.AdminOrganizationUsage{Members: 2, Teams: 3, Projects: 4, Resources: 5, AttachmentBytes: 6},
	}
}

func adminOrgKeyPaths(prefix string) []string {
	var paths []string
	for _, key := range []string{
		"id", "name", "slug", "status", "purge_after", "is_default", "owners", "pending_owner_invitations", "usage", "created_at", "updated_at",
		"usage.members", "usage.teams", "usage.projects", "usage.resources", "usage.attachment_bytes",
	} {
		paths = append(paths, prefix+key)
	}
	return paths
}

func TestListAdminOrganizations(t *testing.T) {
	withOwner := adminOrg(models.AdminOrganizationOwner{UserID: adminOrgOwner, Email: "o@example.com", Name: "O"})
	withOwner.PendingOwnerInvitations = []models.AdminOrganizationPendingOwner{
		{Email: "p@example.com", ExpiresAt: time.Now()},
	}
	svc := servicesmocks.NewMockAdminOrganizationServiceInterface(t)
	svc.EXPECT().List(mock.Anything, 2, 1).Return(models.AdminOrganizationList{
		Organizations: []models.AdminOrganization{
			withOwner, adminOrg(),
		}, TotalCount: 3, Page: 2, PerPage: 2,
	}, nil).Once()

	rr := serveAdminOrgs(t, svc, http.MethodGet, adminOrgsPath+"?page=2&limit=1", nil)

	require.Equal(t, http.StatusOK, rr.Code, rr.Body.String())
	// The complete key set: no member list, no team names and no invitation token.
	assertJSONKeyPaths(t, rr.Body.Bytes(), append(adminOrgKeyPaths("organizations[]."),
		"organizations", "total_count", "page", "per_page", "total_pages",
		"organizations[].owners[].user_id", "organizations[].owners[].email", "organizations[].owners[].name",
		"organizations[].pending_owner_invitations[].email", "organizations[].pending_owner_invitations[].expires_at")...)
	got := decodeJSONMap(t, rr)
	assert.EqualValues(t, 2, got["total_pages"])
	second := got["organizations"].([]any)[1].(map[string]any)
	assert.Equal(t, []any{}, second["owners"], "never null")
	assert.Equal(t, []any{}, second["pending_owner_invitations"], "never null")
	assert.Equal(t, map[string]any{
		"members": 2.0, "teams": 3.0, "projects": 4.0, "resources": 5.0, "attachment_bytes": 6.0,
	}, second["usage"])
}

func TestCreateAdminOrganization(t *testing.T) {
	svc := servicesmocks.NewMockAdminOrganizationServiceInterface(t)
	svc.EXPECT().Create(mock.Anything, instanceEmailActingAdmin, services.AdminOrganizationCreateRequest{
		Name: "Acme", Slug: "acme", OwnerEmail: "owner@example.com",
	}).Return(&services.AdminOrganizationCreated{
		Organization: adminOrg(),
		Invitation: models.OrganizationInvitation{
			ID: adminOrgOwner, InviteeEmail: "owner@example.com", Token: "tok", ExpiresAt: time.Now(),
		},
	}, nil).Once()

	rr := serveAdminOrgs(t, svc, http.MethodPost, adminOrgsPath,
		map[string]any{"name": " Acme ", "slug": "acme", "owner_email": "Owner@Example.com"})

	require.Equal(t, http.StatusCreated, rr.Code, rr.Body.String())
	assertJSONKeyPaths(t, rr.Body.Bytes(), append(adminOrgKeyPaths("organization."),
		"organization", "owner_invitation", "owner_invitation.id", "owner_invitation.invitee_email",
		"owner_invitation.token", "owner_invitation.expires_at")...)
	assert.Equal(t, "tok", decodeJSONMap(t, rr)["owner_invitation"].(map[string]any)["token"])
}

func TestCreateAdminOrganization_InvalidBody(t *testing.T) {
	for name, change := range map[string]map[string]any{
		"no name":            {"name": "  "},
		"long name":          {"name": strings.Repeat("n", 101)},
		"no slug":            {"slug": ""},
		"long slug":          {"slug": strings.Repeat("s", 51)},
		"upper case slug":    {"slug": "Acme"},
		"double hyphen":      {"slug": "a--b"},
		"trailing hyphen":    {"slug": "acme-"},
		"slug with newline":  {"slug": "acme\n"},
		"not an address":     {"owner_email": "nope"},
		"long address":       {"owner_email": strings.Repeat("a", 250) + "@example.com"},
		"an unknown setting": {"is_default": true},
	} {
		t.Run(name, func(t *testing.T) {
			body := map[string]any{"name": "Acme", "slug": "acme", "owner_email": "owner@example.com"}
			for key, value := range change {
				body[key] = value
			}
			svc := servicesmocks.NewMockAdminOrganizationServiceInterface(t)
			rr := serveAdminOrgs(t, svc, http.MethodPost, adminOrgsPath, body)
			assert.Equal(t, http.StatusBadRequest, rr.Code, rr.Body.String())
		})
	}
}

func TestCreateAdminOrganization_Errors(t *testing.T) {
	for name, tc := range map[string]struct {
		err    error
		status int
		body   string
	}{
		"taken slug":        {repositories.ErrOrganizationSlugTaken, http.StatusConflict, "already has this slug"},
		"off the allowlist": {&services.InviteesNotAllowedError{Emails: []string{"x"}}, http.StatusBadRequest, "email_not_allowed"},
		"anything else":     {errors.New("secret detail"), http.StatusInternalServerError, "Internal server error"},
	} {
		t.Run(name, func(t *testing.T) {
			svc := servicesmocks.NewMockAdminOrganizationServiceInterface(t)
			svc.EXPECT().Create(mock.Anything, mock.Anything, mock.Anything).Return(nil, tc.err).Once()
			rr := serveAdminOrgs(t, svc, http.MethodPost, adminOrgsPath,
				map[string]any{"name": "Acme", "slug": "acme", "owner_email": "owner@example.com"})
			assert.Equal(t, tc.status, rr.Code)
			assert.Contains(t, rr.Body.String(), tc.body)
			assert.NotContains(t, rr.Body.String(), "secret detail")
		})
	}
}

func TestUpdateAdminOrganization(t *testing.T) {
	const path = adminOrgsPath + "/" + adminOrgID
	for name, tc := range map[string]struct {
		body map[string]any
		want services.AdminOrganizationUpdate
	}{
		"name": {map[string]any{"name": " Acme"}, services.AdminOrganizationUpdate{Name: orgField("Acme")}},
		"slug": {map[string]any{"slug": "acme-corp"}, services.AdminOrganizationUpdate{Slug: orgField("acme-corp")}},
		"both": {
			map[string]any{"name": "Acme", "slug": "acme-corp"},
			services.AdminOrganizationUpdate{Name: orgField("Acme"), Slug: orgField("acme-corp")},
		},
	} {
		t.Run(name, func(t *testing.T) {
			svc := servicesmocks.NewMockAdminOrganizationServiceInterface(t)
			updated := adminOrg()
			svc.EXPECT().Update(mock.Anything, instanceEmailActingAdmin, adminOrgID, tc.want).Return(&updated, nil).Once()

			rr := serveAdminOrgs(t, svc, http.MethodPatch, path, tc.body)

			require.Equal(t, http.StatusOK, rr.Code, rr.Body.String())
			assertJSONKeyPaths(t, rr.Body.Bytes(), adminOrgKeyPaths("")...)
		})
	}
}

func TestUpdateAdminOrganization_Errors(t *testing.T) {
	for name, tc := range map[string]struct {
		err    error
		status int
		body   string
	}{
		"unknown":       {repositories.ErrOrganizationNotFound, http.StatusNotFound, "not found"},
		"taken slug":    {repositories.ErrOrganizationSlugTaken, http.StatusConflict, "already has this slug"},
		"anything else": {errors.New("secret detail"), http.StatusInternalServerError, "Internal server error"},
	} {
		t.Run(name, func(t *testing.T) {
			svc := servicesmocks.NewMockAdminOrganizationServiceInterface(t)
			svc.EXPECT().Update(mock.Anything, mock.Anything, adminOrgID, mock.Anything).Return(nil, tc.err).Once()
			rr := serveAdminOrgs(t, svc, http.MethodPatch, adminOrgsPath+"/"+adminOrgID, map[string]any{"slug": "taken"})
			assert.Equal(t, tc.status, rr.Code)
			assert.Contains(t, rr.Body.String(), tc.body)
			assert.NotContains(t, rr.Body.String(), "secret detail")
		})
	}
}

func TestUpdateAdminOrganization_InvalidBody(t *testing.T) {
	for name, body := range map[string]map[string]any{
		"empty":               {},
		"no name":             {"name": "  "},
		"long name":           {"name": strings.Repeat("n", 101)},
		"no slug":             {"slug": ""},
		"long slug":           {"slug": strings.Repeat("s", 51)},
		"upper case slug":     {"slug": "Acme"},
		"double hyphen":       {"slug": "a--b"},
		"trailing hyphen":     {"slug": "acme-"},
		"slug with newline":   {"slug": "acme\n"},
		"valid name bad slug": {"name": "Acme", "slug": "-acme"},
		"an unknown setting":  {"is_default": true},
	} {
		t.Run(name, func(t *testing.T) {
			svc := servicesmocks.NewMockAdminOrganizationServiceInterface(t)
			rr := serveAdminOrgs(t, svc, http.MethodPatch, adminOrgsPath+"/"+adminOrgID, body)
			assert.Equal(t, http.StatusBadRequest, rr.Code, rr.Body.String())
		})
	}
}

func orgField(value string) *string { return &value }
