package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/vibexp/vibexp/internal/models"
	"github.com/vibexp/vibexp/internal/services"
	"github.com/vibexp/vibexp/internal/services/mocks"
	"github.com/vibexp/vibexp/internal/specconformance"
)

const (
	orgEmailPath     = orgTestPath + "/" + orgTestID + organizationEmailProviderPathSuffix
	orgEmailTestPath = orgEmailPath + "/test"
	orgEmailBody     = `{"provider_type":"smtp","from_address":"hello@acme.test","from_name":"Acme",
		"reply_to":"support@acme.test","secret":"s3cret",
		"settings":{"smtp":{"host":"smtp.acme.test","port":"587","username":"mailer","tls_mode":"starttls"}}}`
)

type organizationEmailContainer struct {
	BaseMockContainer
	email services.OrganizationEmailProviderServiceInterface
}

func (c *organizationEmailContainer) OrganizationEmailProviderService() services.OrganizationEmailProviderServiceInterface {
	return c.email
}

// serveOrgEmail sends one request and checks the response against the spec.
func serveOrgEmail(
	t *testing.T, svc services.OrganizationEmailProviderServiceInterface, userID, method, path, body string,
) *httptest.ResponseRecorder {
	t.Helper()
	r := chi.NewRouter()
	srv := &Server{
		container: &organizationEmailContainer{email: svc}, logger: slog.New(slog.DiscardHandler), router: r,
	}
	srv.setupOrganizationsRoutes(r)
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	if userID != "" {
		req = req.WithContext(context.WithValue(req.Context(), contextKeyUserID, userID))
	}
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	specconformance.AssertConformsToSpec(t, req, rec)
	return rec
}

func testOrgEmailView(settings *models.TeamEmailProviderSettings) *models.OrganizationEmailProviderView {
	name, now := "Acme", time.Now()
	return &models.OrganizationEmailProviderView{
		Provider: &models.OrganizationEmailProvider{
			OrganizationID: orgTestID, ProviderType: "smtp", SecretEncrypted: "CIPHERTEXT",
			FromAddress: "hello@acme.test", FromName: &name, LastSuccessAt: &now, CreatedAt: now, UpdatedAt: now,
		},
		Settings: settings, EffectiveFromAddress: "hello@acme.test",
	}
}

func TestOrganizationEmailProvider_GetConfigured(t *testing.T) {
	tests := map[string]struct {
		settings *models.TeamEmailProviderSettings
		want     string
	}{
		"smtp": {
			&models.TeamEmailProviderSettings{SMTP: &models.SMTPProviderSettings{Host: "smtp.acme.test", Port: "587"}},
			`{"smtp":{"host":"smtp.acme.test","port":"587","tls_mode":"opportunistic"}}`,
		},
		"mailgun": {
			&models.TeamEmailProviderSettings{Mailgun: &models.MailgunProviderSettings{Domain: "mg.acme.test"}},
			`{"mailgun":{"domain":"mg.acme.test"}}`,
		},
		"postmark": {
			&models.TeamEmailProviderSettings{Postmark: &models.PostmarkProviderSettings{MessageStream: "outbound"}},
			`{"postmark":{"message_stream":"outbound"}}`,
		},
		"sendgrid": {nil, `null`},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			svc := mocks.NewMockOrganizationEmailProviderServiceInterface(t)
			svc.EXPECT().Get(mock.Anything, orgTestUserID, orgTestID).Return(testOrgEmailView(tt.settings), nil)

			rec := serveOrgEmail(t, svc, orgTestUserID, http.MethodGet, orgEmailPath, "")

			require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
			var got map[string]json.RawMessage
			require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &got))
			assert.JSONEq(t, tt.want, string(got["settings"]))
			assert.JSONEq(t, `"organization"`, string(got["source"]))
			assert.JSONEq(t, `true`, string(got["has_credential"]))
			assert.JSONEq(t, `true`, string(got["is_healthy"]))
			assert.NotContains(t, rec.Body.String(), "CIPHERTEXT")
		})
	}
}

func TestOrganizationEmailProvider_GetWithoutAProvider(t *testing.T) {
	svc := mocks.NewMockOrganizationEmailProviderServiceInterface(t)
	svc.EXPECT().Get(mock.Anything, orgTestUserID, orgTestID).
		Return(&models.OrganizationEmailProviderView{EffectiveFromAddress: "noreply@instance.test"}, nil)

	rec := serveOrgEmail(t, svc, orgTestUserID, http.MethodGet, orgEmailPath, "")

	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	assert.Contains(t, rec.Body.String(), `"configured":false`)
	assert.Contains(t, rec.Body.String(), `"source":"instance"`)
	assert.Contains(t, rec.Body.String(), `"effective_from_address":"noreply@instance.test"`)
}

func TestOrganizationEmailProvider_Writes(t *testing.T) {
	name, replyTo, secret := "Acme", "support@acme.test", "s3cret"
	want := models.UpsertTeamEmailProviderRequest{
		ProviderType: "smtp", FromAddress: "hello@acme.test", FromName: &name, ReplyTo: &replyTo, Secret: &secret,
		Settings: models.TeamEmailProviderSettings{SMTP: &models.SMTPProviderSettings{
			Host: "smtp.acme.test", Port: "587", Username: "mailer", TLSMode: "starttls",
		}},
	}
	svc := mocks.NewMockOrganizationEmailProviderServiceInterface(t)
	svc.EXPECT().Upsert(mock.Anything, orgTestUserID, orgTestID, want).Return(testOrgEmailView(nil), nil)
	rec := serveOrgEmail(t, svc, orgTestUserID, http.MethodPut, orgEmailPath, orgEmailBody)
	assert.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	assert.NotContains(t, rec.Body.String(), secret)

	svc.EXPECT().Test(mock.Anything, orgTestUserID, orgTestID, want).
		Return(&models.TeamEmailProviderTestResult{
			Recipient: "me@acme.test", Message: "Sending failed", ErrorDetails: models.TeamEmailProviderErrSendFailed,
		}, nil).Once()
	rec = serveOrgEmail(t, svc, orgTestUserID, http.MethodPost, orgEmailTestPath, orgEmailBody)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	assert.Contains(t, rec.Body.String(), `"error_details":"send_failed"`)

	svc.EXPECT().Delete(mock.Anything, orgTestUserID, orgTestID).Return(nil)
	rec = serveOrgEmail(t, svc, orgTestUserID, http.MethodDelete, orgEmailPath, "")
	assert.Equal(t, http.StatusNoContent, rec.Code, rec.Body.String())
}

func TestOrganizationEmailProvider_MapsEverySettingsBlock(t *testing.T) {
	tests := map[string]models.TeamEmailProviderSettings{
		`{"mailgun":{"domain":"mg.acme.test","base_url":"https://api.eu.mailgun.net/v3"}}`: {
			Mailgun: &models.MailgunProviderSettings{Domain: "mg.acme.test", BaseURL: "https://api.eu.mailgun.net/v3"},
		},
		`{"postmark":{"message_stream":"broadcast"}}`: {
			Postmark: &models.PostmarkProviderSettings{MessageStream: "broadcast"},
		},
		`null`: {},
	}
	for settings, want := range tests {
		t.Run(settings, func(t *testing.T) {
			svc := mocks.NewMockOrganizationEmailProviderServiceInterface(t)
			svc.EXPECT().Upsert(mock.Anything, orgTestUserID, orgTestID,
				mock.MatchedBy(func(r models.UpsertTeamEmailProviderRequest) bool {
					return assert.ObjectsAreEqual(want, r.Settings)
				})).Return(testOrgEmailView(nil), nil)
			rec := serveOrgEmail(t, svc, orgTestUserID, http.MethodPut, orgEmailPath,
				`{"provider_type":"mailgun","from_address":"hello@acme.test","settings":`+settings+`}`)
			assert.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
		})
	}
}

func TestOrganizationEmailProvider_Errors(t *testing.T) {
	notMember := fmt.Errorf("%w: %w", services.ErrOrganizationNotFound, services.ErrPermissionDenied)
	invalid := &services.TeamEmailProviderValidationError{
		Fields: []services.FieldError{{Field: "secret", Message: "is required"}},
	}
	tests := []struct {
		name     string
		err      error
		wantCode int
		wantBody string
	}{
		{"not a member", notMember, http.StatusNotFound, "RESOURCE_NOT_FOUND"},
		{"no permission", services.ErrPermissionDenied, http.StatusForbidden, "FORBIDDEN"},
		{"anything else", errors.New("db down"), http.StatusInternalServerError, "INTERNAL"},
		{"invalid", invalid, http.StatusBadRequest, "ORGANIZATION_EMAIL_PROVIDER_VALIDATION_FAILED"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			svc := mocks.NewMockOrganizationEmailProviderServiceInterface(t)
			svc.EXPECT().Get(mock.Anything, mock.Anything, mock.Anything).Return(nil, tt.err).Maybe()
			svc.EXPECT().Upsert(mock.Anything, mock.Anything, mock.Anything, mock.Anything).Return(nil, tt.err)
			svc.EXPECT().Delete(mock.Anything, mock.Anything, mock.Anything).Return(tt.err).Maybe()
			svc.EXPECT().Test(mock.Anything, mock.Anything, mock.Anything, mock.Anything).Return(nil, tt.err)
			calls := [][3]string{
				{http.MethodPut, orgEmailPath, orgEmailBody}, {http.MethodPost, orgEmailTestPath, orgEmailBody},
			}
			if tt.wantCode != http.StatusBadRequest {
				calls = append(calls, [3]string{http.MethodGet, orgEmailPath, ""}, [3]string{http.MethodDelete, orgEmailPath, ""})
			}
			for _, call := range calls {
				rec := serveOrgEmail(t, svc, orgTestUserID, call[0], call[1], call[2])
				assert.Equal(t, tt.wantCode, rec.Code, rec.Body.String())
				assert.Contains(t, rec.Body.String(), tt.wantBody)
				assert.NotContains(t, rec.Body.String(), "db down")
			}
		})
	}
}

func TestOrganizationEmailProvider_RejectedBeforeTheService(t *testing.T) {
	svc := mocks.NewMockOrganizationEmailProviderServiceInterface(t)
	for _, call := range [][2]string{
		{http.MethodGet, orgEmailPath}, {http.MethodPut, orgEmailPath},
		{http.MethodDelete, orgEmailPath}, {http.MethodPost, orgEmailTestPath},
	} {
		rec := serveOrgEmail(t, svc, "", call[0], call[1], orgEmailBody)
		assert.Equal(t, http.StatusUnauthorized, rec.Code, rec.Body.String())
	}
	rec := serveOrgEmail(t, svc, orgTestUserID, http.MethodPut, orgEmailPath, `{not json`)
	assert.Equal(t, http.StatusBadRequest, rec.Code)
	rec = serveOrgEmail(t, svc, orgTestUserID, http.MethodPut, orgEmailPath,
		`{"provider_type":"sendgrid","from_address":"nobody"}`)
	assert.Equal(t, http.StatusBadRequest, rec.Code)
	assert.Contains(t, rec.Body.String(), "from_address")
}

func TestHandleTeamEmailProvider_OverrideRefused(t *testing.T) {
	refused := &services.TeamOverrideRefusedError{
		Group: models.OrganizationSettingGroupEmail, OrganizationID: orgTestID,
	}
	body := validUpsertRequestBody()
	c := newMockTeamEmailProviderContainer(t)
	c.teamEmailProviderService.EXPECT().Upsert(mock.Anything, "user-123", "team-123", body).Return(nil, refused)
	c.teamEmailProviderService.EXPECT().Test(mock.Anything, "user-123", "team-123", mock.Anything).Return(nil, refused)

	for method, path := range map[string]string{
		http.MethodPut: "/api/v1/team-123/email-provider", http.MethodPost: "/api/v1/team-123/email-provider/test",
	} {
		req := makeTeamEmailProviderRequest(method, path, body)
		w := httptest.NewRecorder()
		createTestTeamEmailProviderServer(c).ServeHTTP(w, req)
		assert.Equal(t, http.StatusForbidden, w.Code)
		assert.Contains(t, w.Body.String(), "TEAM_OVERRIDE_NOT_ALLOWED")
		specconformance.AssertConformsToSpec(t, req, w)
	}
}
