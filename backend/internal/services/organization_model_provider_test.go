package services

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/vibexp/vibexp/internal/models"
	"github.com/vibexp/vibexp/internal/repositories"
	"github.com/vibexp/vibexp/internal/repositories/mocks"
)

// newOrgProviders returns the service for a caller with role in testAuthzOrgID.
func newOrgProviders(
	t *testing.T, role models.OrganizationRole,
) (*OrganizationModelProviderService, *mocks.MockModelProviderRepository, *auditEvents) {
	t.Helper()
	orgs := mocks.NewMockOrganizationRepository(t)
	orgs.EXPECT().GetMember(mock.Anything, testAuthzOrgID, testAuthzUserID).
		Return(&models.OrganizationMember{OrganizationID: testAuthzOrgID, UserID: testAuthzUserID, Role: role}, nil).Maybe()
	enc, err := NewEncryptionService(testEncryptionKey)
	require.NoError(t, err)
	repo, events := mocks.NewMockModelProviderRepository(t), &auditEvents{}
	// Denials go to their own recorder, so events holds settings changes only.
	return NewOrganizationModelProviderService(repo, mocks.NewMockTeamRepository(t), enc, localDevProviderConfig(),
		NewOrganizationAuthorizationService(orgs, &auditEvents{}), events), repo, events
}

func storedOrgProvider(t *testing.T, baseURL string) *models.ModelProvider {
	t.Helper()
	enc, err := NewEncryptionService(testEncryptionKey)
	require.NoError(t, err)
	sealed, err := enc.Encrypt(leakModelKey)
	require.NoError(t, err)
	orgID := testAuthzOrgID
	return &models.ModelProvider{
		ID: "p", OrganizationID: &orgID, Name: "Main", ProviderType: ProviderTypeOpenAICompatible, Model: "m",
		BaseURL: &baseURL, APIKeyEncrypted: &sealed, Configuration: "{}", Version: 1,
	}
}

func TestOrganizationModelProviders_NeedSettingsUpdate(t *testing.T) {
	ctx := context.Background()
	svc, _, events := newOrgProviders(t, models.OrganizationRoleMember)
	for name, call := range map[string]func() error{
		"list": func() error { _, err := svc.List(ctx, testAuthzUserID, testAuthzOrgID); return err },
		"create": func() error {
			_, err := svc.Create(ctx, testAuthzUserID, testAuthzOrgID, models.CreateModelProviderRequest{})
			return err
		},
		"update": func() error {
			_, err := svc.Update(ctx, testAuthzUserID, testAuthzOrgID, "p", models.UpdateModelProviderRequest{})
			return err
		},
		"delete": func() error { return svc.Delete(ctx, testAuthzUserID, testAuthzOrgID, "p") },
		"validate": func() error {
			_, err := svc.Validate(ctx, testAuthzUserID, testAuthzOrgID, models.ValidateModelProviderRequest{})
			return err
		},
		"models": func() error {
			_, err := svc.ListModels(ctx, testAuthzUserID, testAuthzOrgID, models.ListProviderModelsRequest{})
			return err
		},
	} {
		t.Run(name, func(t *testing.T) { require.ErrorIs(t, call(), ErrPermissionDenied) })
	}
	assert.Empty(t, events.got)
}

func TestOrganizationModelProviders_CreateEncryptsTheKeyAndAudits(t *testing.T) {
	svc, repo, events := newOrgProviders(t, models.OrganizationRoleAdmin)
	var stored models.ModelProvider
	repo.EXPECT().Create(mock.Anything, mock.Anything).
		Run(func(_ context.Context, p *models.ModelProvider) { p.ID = "p"; stored = *p }).Return(nil)
	key, isDefault := leakModelKey, true

	got, err := svc.Create(context.Background(), testAuthzUserID, testAuthzOrgID, models.CreateModelProviderRequest{
		Name: "Main", ProviderType: ProviderTypeOpenAICompatible, Model: "m", APIKey: &key, IsDefault: &isDefault,
	})

	require.NoError(t, err)
	require.NotNil(t, stored.OrganizationID)
	assert.Equal(t, testAuthzOrgID, *stored.OrganizationID)
	assert.Nil(t, stored.TeamID)
	assert.True(t, stored.IsDefault)
	assert.NotContains(t, *stored.APIKeyEncrypted, leakModelKey)
	assert.True(t, got.HasAPIKey)
	assert.False(t, got.Inherited)
	assert.Nil(t, got.APIKeyEncrypted)

	event := events.only(t)
	assert.Equal(t, models.AuditOpOrganizationSettingsUpdated, event.Operation)
	assert.Equal(t, testAuthzOrgID, event.OrganizationID)
	assert.Empty(t, event.TeamID)
	assert.Equal(t, teamSettingsSurfaceModelProvider, event.Metadata["surface"])
	assert.Equal(t, teamSettingsActionCreate, event.Metadata["action"])
	assert.Equal(t, "p", event.Metadata["provider_id"])
	assertNoSecretLeak(t, event, leakModelKey, *stored.APIKeyEncrypted)
}

// A stored key stays with the destination it was entered for.
func TestOrganizationModelProviders_UpdateKeepsTheKeyOnlyForItsDestination(t *testing.T) {
	const storedURL = "https://api.example.com/v1"
	otherURL, sameURL, newKey, noKey, name, otherType := "https://other.example.com/v1", storedURL, "sk-new", "",
		"Renamed", "another_type"
	for label, tt := range map[string]struct {
		req      models.UpdateModelProviderRequest
		rejected bool
		hasKey   bool
	}{
		"rename keeps it":          {req: models.UpdateModelProviderRequest{Name: &name}, hasKey: true},
		"the same URL keeps it":    {req: models.UpdateModelProviderRequest{BaseURL: &sameURL}, hasKey: true},
		"another URL needs a key":  {req: models.UpdateModelProviderRequest{BaseURL: &otherURL}, rejected: true},
		"another type needs a key": {req: models.UpdateModelProviderRequest{ProviderType: &otherType}, rejected: true},
		"another URL with a key":   {req: models.UpdateModelProviderRequest{BaseURL: &otherURL, APIKey: &newKey}, hasKey: true},
		"another URL, key cleared": {req: models.UpdateModelProviderRequest{BaseURL: &otherURL, APIKey: &noKey}},
	} {
		t.Run(label, func(t *testing.T) {
			svc, repo, events := newOrgProviders(t, models.OrganizationRoleOwner)
			repo.EXPECT().GetByIDForOrganization(mock.Anything, testAuthzOrgID, "p").
				Return(storedOrgProvider(t, storedURL), nil)
			if !tt.rejected {
				repo.EXPECT().Update(mock.Anything, mock.Anything).Return(nil).Once()
			}
			got, err := svc.Update(context.Background(), testAuthzUserID, testAuthzOrgID, "p", tt.req)
			if tt.rejected {
				require.ErrorIs(t, err, ErrModelProviderKeyRequired)
				assert.Empty(t, events.got)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.hasKey, got.HasAPIKey)
			assert.Equal(t, teamSettingsActionUpdate, events.only(t).Metadata["action"])
		})
	}
}

func TestOrganizationModelProviders_ListModelsUsesTheKeyOnlyForItsDestination(t *testing.T) {
	authorization := ""
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		authorization = r.Header.Get("Authorization")
		_, writeErr := w.Write([]byte(`{"data":[{"id":"m1"}]}`))
		assert.NoError(t, writeErr)
	}))
	defer server.Close()
	ctx := context.Background()
	req := models.ListProviderModelsRequest{
		ProviderType: ProviderTypeOpenAICompatible, BaseURL: server.URL, ProviderID: "p",
	}

	svc, repo, _ := newOrgProviders(t, models.OrganizationRoleAdmin)
	repo.EXPECT().GetByIDForOrganization(mock.Anything, testAuthzOrgID, "p").
		Return(storedOrgProvider(t, server.URL), nil).Once()
	got, err := svc.ListModels(ctx, testAuthzUserID, testAuthzOrgID, req)
	require.NoError(t, err)
	assert.True(t, got.Supported)
	assert.Equal(t, "Bearer "+leakModelKey, authorization)

	authorization = ""
	repo.EXPECT().GetByIDForOrganization(mock.Anything, testAuthzOrgID, "p").
		Return(storedOrgProvider(t, "https://api.example.com/v1"), nil).Once()
	_, err = svc.ListModels(ctx, testAuthzUserID, testAuthzOrgID, req)
	require.ErrorIs(t, err, ErrModelProviderKeyRequired)
	assert.Empty(t, authorization, "the other host was never called")

	repo.EXPECT().GetByIDForOrganization(mock.Anything, testAuthzOrgID, "p").
		Return(nil, repositories.ErrModelProviderNotFound).Once()
	_, err = svc.ListModels(ctx, testAuthzUserID, testAuthzOrgID, req)
	require.ErrorIs(t, err, ErrModelProviderNotFound)
}

func TestOrganizationModelProviders_ValidateRejectsInternalDestinations(t *testing.T) {
	svc, _, _ := newOrgProviders(t, models.OrganizationRoleAdmin)
	svc.core.guard = prodModelService(t).guard
	for _, tt := range blockedDestinations {
		got, err := svc.Validate(context.Background(), testAuthzUserID, testAuthzOrgID, models.ValidateModelProviderRequest{
			ProviderType: ProviderTypeOpenAICompatible, BaseURL: tt.baseURL, Model: "m",
		})
		require.NoError(t, err, tt.name)
		assert.False(t, got.IsValid, tt.name)
		assert.Equal(t, providerErrDestinationNotAllowed, got.Details.ErrorDetails, tt.name)
	}
}

func TestOrganizationModelProviders_DeleteAndList(t *testing.T) {
	ctx := context.Background()
	svc, repo, events := newOrgProviders(t, models.OrganizationRoleAdmin)
	stored := storedOrgProvider(t, "https://api.example.com/v1")
	repo.EXPECT().ListForOrganization(mock.Anything, testAuthzOrgID).Return([]models.ModelProvider{*stored}, nil)
	list, err := svc.List(ctx, testAuthzUserID, testAuthzOrgID)
	require.NoError(t, err)
	require.Len(t, list, 1)
	assert.Nil(t, list[0].APIKeyEncrypted)
	assert.Equal(t, stored.BaseURL, list[0].BaseURL)

	// The last one goes too: nothing counts the others.
	repo.EXPECT().GetByIDForOrganization(mock.Anything, testAuthzOrgID, "p").Return(stored, nil)
	repo.EXPECT().DeleteForOrganization(mock.Anything, testAuthzOrgID, "p").Return(nil)
	require.NoError(t, svc.Delete(ctx, testAuthzUserID, testAuthzOrgID, "p"))
	assert.Equal(t, teamSettingsActionDelete, events.only(t).Metadata["action"])

	repo.EXPECT().GetByIDForOrganization(mock.Anything, testAuthzOrgID, "foreign").
		Return(nil, repositories.ErrModelProviderNotFound)
	require.ErrorIs(t, svc.Delete(ctx, testAuthzUserID, testAuthzOrgID, "foreign"), ErrModelProviderNotFound)
	events.only(t)
}

func TestOrganizationModelProviders_WriteErrors(t *testing.T) {
	plain := errors.New("connection reset")
	for name, tt := range map[string]struct{ stored, want error }{
		"name taken": {
			errors.New(`pq: duplicate key value violates unique constraint "unique_organization_model_provider_name"`),
			ErrModelProviderAlreadyExists,
		},
		"another default meanwhile": {
			errors.New(`pq: duplicate key value violates unique constraint "idx_model_providers_organization_default"`),
			ErrModelProviderConflict,
		},
		"changed meanwhile": {repositories.ErrModelProviderConflict, ErrModelProviderConflict},
		"anything else":     {plain, plain},
	} {
		t.Run(name, func(t *testing.T) {
			svc, repo, events := newOrgProviders(t, models.OrganizationRoleAdmin)
			repo.EXPECT().GetDefaultForOrganization(mock.Anything, testAuthzOrgID).Return(storedOrgProvider(t, ""), nil)
			repo.EXPECT().Create(mock.Anything, mock.Anything).Return(tt.stored)
			_, err := svc.Create(context.Background(), testAuthzUserID, testAuthzOrgID, models.CreateModelProviderRequest{})
			require.ErrorIs(t, err, tt.want)

			repo.EXPECT().GetByIDForOrganization(mock.Anything, testAuthzOrgID, "p").
				Return(storedOrgProvider(t, "https://api.example.com/v1"), nil)
			repo.EXPECT().Update(mock.Anything, mock.Anything).Return(tt.stored)
			_, err = svc.Update(context.Background(), testAuthzUserID, testAuthzOrgID, "p", models.UpdateModelProviderRequest{})
			require.ErrorIs(t, err, tt.want)
			assert.Empty(t, events.got)
		})
	}
}

// Teams inherit the default only, so a first provider becomes it unless the
// caller says otherwise.
func TestOrganizationModelProviders_CreateWithoutIsDefault(t *testing.T) {
	yes, no := true, false
	for name, tt := range map[string]struct {
		isDefault *bool
		lookupErr error
		looksUp   bool
		want      bool
	}{
		"the first becomes the default":   {nil, repositories.ErrDefaultModelProviderNotFound, true, true},
		"a later one does not replace it": {nil, nil, true, false},
		"explicitly not":                  {&no, nil, false, false},
		"explicitly":                      {&yes, nil, false, true},
	} {
		t.Run(name, func(t *testing.T) {
			svc, repo, _ := newOrgProviders(t, models.OrganizationRoleAdmin)
			if tt.looksUp {
				repo.EXPECT().GetDefaultForOrganization(mock.Anything, testAuthzOrgID).
					Return(storedOrgProvider(t, ""), tt.lookupErr)
			}
			repo.EXPECT().Create(mock.Anything, mock.Anything).Return(nil)
			got, err := svc.Create(context.Background(), testAuthzUserID, testAuthzOrgID,
				models.CreateModelProviderRequest{IsDefault: tt.isDefault})
			require.NoError(t, err)
			assert.Equal(t, tt.want, got.IsDefault)
		})
	}

	svc, repo, _ := newOrgProviders(t, models.OrganizationRoleAdmin)
	down := errors.New("database is down")
	repo.EXPECT().GetDefaultForOrganization(mock.Anything, testAuthzOrgID).Return(nil, down)
	_, err := svc.Create(context.Background(), testAuthzUserID, testAuthzOrgID, models.CreateModelProviderRequest{})
	require.ErrorIs(t, err, down)
}
