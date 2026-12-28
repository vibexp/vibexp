package server

import (
	"encoding/json"
	"errors"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/vibexp/vibexp/internal/models"
	"github.com/vibexp/vibexp/internal/services"
	"github.com/vibexp/vibexp/internal/services/mocks"
)

func TestOrganizationModelProvidersCopyHandler(t *testing.T) {
	const (
		sourceTeamID = "44444444-4444-4444-8444-444444444444"
		srcProvID    = "55555555-5555-4555-8555-555555555551"
		copyPath     = orgProvidersPath + "/copy-from-team"
		bodyBasic    = `{"source_team_id":"` + sourceTeamID + `"}`
		bodySubset   = `{"source_team_id":"` + sourceTeamID + `","provider_ids":["` + srcProvID + `"],"replace":true}`
	)

	t.Run("200 copies, replaces, skips, never leaks secret, and conforms to spec", func(t *testing.T) {
		svc := mocks.NewMockOrganizationModelProviderServiceInterface(t)
		p := testOrgProvider()
		cipher := "ENCRYPTED_MODEL_SECRET_SHOULD_NOT_APPEAR"
		p.APIKeyEncrypted = &cipher

		svc.EXPECT().CopyFromTeam(mock.Anything, orgTestUserID, orgTestID, services.CopyOrganizationModelProvidersInput{
			OrganizationSettingsCopyInput: services.OrganizationSettingsCopyInput{
				SourceTeamID: sourceTeamID, Replace: true,
			},
			ProviderIDs: []string{srcProvID},
		}).Return(&models.CopyOrganizationModelProvidersResult{
			Copied:   []models.ModelProviderResponse{p},
			Replaced: nil,
			Skipped: []models.SkippedModelProviderCopy{{
				SourceProviderID:   srcProvID,
				ExistingProviderID: orgTestProviderID,
				Name:               "Main",
				Reason:             models.SkippedModelProviderReasonAlreadyExists,
			}},
		}, nil).Once()

		rec := serveOrgProviders(t, svc, orgTestUserID, http.MethodPost, copyPath, bodySubset)
		require.Equal(t, http.StatusOK, rec.Code, "body: %s", rec.Body.String())
		assert.NotContains(t, rec.Body.String(), cipher)

		var decoded map[string]any
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &decoded))
		assert.Len(t, decoded["copied"], 1)
		assert.Equal(t, []any{}, decoded["replaced"])
		assert.Len(t, decoded["skipped"], 1)
	})

	t.Run("errors map to 400, 401, 403, 404, 409, and 500 without leaking internals", func(t *testing.T) {
		svc := mocks.NewMockOrganizationModelProviderServiceInterface(t)

		rec := serveOrgProviders(t, svc, "", http.MethodPost, copyPath, bodyBasic)
		require.Equal(t, http.StatusUnauthorized, rec.Code)

		rec = serveOrgProviders(t, svc, orgTestUserID, http.MethodPost, copyPath, `{"replace":true}`)
		require.Equal(t, http.StatusBadRequest, rec.Code)

		rec = serveOrgProviders(t, svc, orgTestUserID, http.MethodPost, copyPath,
			`{"source_team_id":"`+sourceTeamID+`","unknown":1}`)
		require.Equal(t, http.StatusBadRequest, rec.Code)

		svc.EXPECT().CopyFromTeam(mock.Anything, orgTestUserID, orgTestID, mock.Anything).
			Return(nil, services.ErrPermissionDenied).Once()
		rec = serveOrgProviders(t, svc, orgTestUserID, http.MethodPost, copyPath, bodyBasic)
		require.Equal(t, http.StatusForbidden, rec.Code)

		svc.EXPECT().CopyFromTeam(mock.Anything, orgTestUserID, orgTestID, mock.Anything).
			Return(nil, services.ErrOrganizationCopySourceTeamNotFound).Once()
		rec = serveOrgProviders(t, svc, orgTestUserID, http.MethodPost, copyPath, bodyBasic)
		require.Equal(t, http.StatusNotFound, rec.Code)

		svc.EXPECT().CopyFromTeam(mock.Anything, orgTestUserID, orgTestID, mock.Anything).
			Return(nil, &services.SourceTeamSettingNotFoundError{Setting: "model providers"}).Once()
		rec = serveOrgProviders(t, svc, orgTestUserID, http.MethodPost, copyPath, bodyBasic)
		require.Equal(t, http.StatusNotFound, rec.Code)
		assert.Contains(t, rec.Body.String(), "SOURCE_TEAM_SETTING_NOT_FOUND")

		svc.EXPECT().CopyFromTeam(mock.Anything, orgTestUserID, orgTestID, mock.Anything).
			Return(nil, services.ErrModelProviderNotFound).Once()
		rec = serveOrgProviders(t, svc, orgTestUserID, http.MethodPost, copyPath, bodyBasic)
		require.Equal(t, http.StatusNotFound, rec.Code)
		assert.Contains(t, rec.Body.String(), "MODEL_PROVIDER_NOT_FOUND")

		svc.EXPECT().CopyFromTeam(mock.Anything, orgTestUserID, orgTestID, mock.Anything).
			Return(nil, &services.OrganizationSettingAlreadyExistsError{Setting: "model provider"}).Once()
		rec = serveOrgProviders(t, svc, orgTestUserID, http.MethodPost, copyPath, bodyBasic)
		require.Equal(t, http.StatusConflict, rec.Code)
		assert.Contains(t, rec.Body.String(), "ORGANIZATION_SETTING_ALREADY_EXISTS")

		svc.EXPECT().CopyFromTeam(mock.Anything, orgTestUserID, orgTestID, mock.Anything).
			Return(nil, errors.New("pq: secret-db-detail")).Once()
		rec = serveOrgProviders(t, svc, orgTestUserID, http.MethodPost, copyPath, bodyBasic)
		require.Equal(t, http.StatusInternalServerError, rec.Code)
		assert.NotContains(t, rec.Body.String(), "secret-db-detail")
	})
}

func TestOrganizationEmailProviderCopyHandler(t *testing.T) {
	const (
		sourceTeamID = "44444444-4444-4444-8444-444444444444"
		copyPath     = orgEmailPath + "/copy-from-team"
		bodyBasic    = `{"source_team_id":"` + sourceTeamID + `"}`
		bodyReplace  = `{"source_team_id":"` + sourceTeamID + `","replace":true}`
	)

	t.Run("200 preserves tls_mode, omits secret, and conforms to spec", func(t *testing.T) {
		svc := mocks.NewMockOrganizationEmailProviderServiceInterface(t)
		view := testOrgEmailView(&models.TeamEmailProviderSettings{
			SMTP: &models.SMTPProviderSettings{
				Host: "smtp.acme.test", Port: "587", Username: "mailer", TLSMode: "starttls",
			},
		})
		view.Provider.SecretEncrypted = "ENCRYPTED_EMAIL_SECRET_SHOULD_NOT_APPEAR"

		svc.EXPECT().CopyFromTeam(mock.Anything, orgTestUserID, orgTestID, services.OrganizationSettingsCopyInput{
			SourceTeamID: sourceTeamID, Replace: true,
		}).Return(view, nil).Once()

		rec := serveOrgEmail(t, svc, orgTestUserID, http.MethodPost, copyPath, bodyReplace)
		require.Equal(t, http.StatusOK, rec.Code, "body: %s", rec.Body.String())
		assert.NotContains(t, rec.Body.String(), "ENCRYPTED_EMAIL_SECRET_SHOULD_NOT_APPEAR")
		assert.Contains(t, rec.Body.String(), `"tls_mode":"starttls"`)
		assert.Contains(t, rec.Body.String(), `"has_credential":true`)
	})

	t.Run("errors map to 400, 401, 403, 404, 409, and 500 without leaking internals", func(t *testing.T) {
		svc := mocks.NewMockOrganizationEmailProviderServiceInterface(t)

		rec := serveOrgEmail(t, svc, "", http.MethodPost, copyPath, bodyBasic)
		require.Equal(t, http.StatusUnauthorized, rec.Code)

		rec = serveOrgEmail(t, svc, orgTestUserID, http.MethodPost, copyPath, `{"replace":true}`)
		require.Equal(t, http.StatusBadRequest, rec.Code)

		rec = serveOrgEmail(t, svc, orgTestUserID, http.MethodPost, copyPath,
			`{"source_team_id":"`+sourceTeamID+`","extra":1}`)
		require.Equal(t, http.StatusBadRequest, rec.Code)

		svc.EXPECT().CopyFromTeam(mock.Anything, orgTestUserID, orgTestID, mock.Anything).
			Return(nil, services.ErrPermissionDenied).Once()
		rec = serveOrgEmail(t, svc, orgTestUserID, http.MethodPost, copyPath, bodyBasic)
		require.Equal(t, http.StatusForbidden, rec.Code)

		svc.EXPECT().CopyFromTeam(mock.Anything, orgTestUserID, orgTestID, mock.Anything).
			Return(nil, services.ErrOrganizationCopySourceTeamNotFound).Once()
		rec = serveOrgEmail(t, svc, orgTestUserID, http.MethodPost, copyPath, bodyBasic)
		require.Equal(t, http.StatusNotFound, rec.Code)

		svc.EXPECT().CopyFromTeam(mock.Anything, orgTestUserID, orgTestID, mock.Anything).
			Return(nil, &services.SourceTeamSettingNotFoundError{Setting: "email provider"}).Once()
		rec = serveOrgEmail(t, svc, orgTestUserID, http.MethodPost, copyPath, bodyBasic)
		require.Equal(t, http.StatusNotFound, rec.Code)
		assert.Contains(t, rec.Body.String(), "SOURCE_TEAM_SETTING_NOT_FOUND")

		svc.EXPECT().CopyFromTeam(mock.Anything, orgTestUserID, orgTestID, mock.Anything).
			Return(nil, &services.OrganizationSettingAlreadyExistsError{Setting: "email provider"}).Once()
		rec = serveOrgEmail(t, svc, orgTestUserID, http.MethodPost, copyPath, bodyBasic)
		require.Equal(t, http.StatusConflict, rec.Code)
		assert.Contains(t, rec.Body.String(), "ORGANIZATION_SETTING_ALREADY_EXISTS")

		svc.EXPECT().CopyFromTeam(mock.Anything, orgTestUserID, orgTestID, mock.Anything).
			Return(nil, errors.New("pq: email-secret-db-detail")).Once()
		rec = serveOrgEmail(t, svc, orgTestUserID, http.MethodPost, copyPath, bodyBasic)
		require.Equal(t, http.StatusInternalServerError, rec.Code)
		assert.NotContains(t, rec.Body.String(), "email-secret-db-detail")
	})
}
