package services

import (
	"context"
	"encoding/json"
	stderrors "errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/vibexp/vibexp/internal/authz"
	"github.com/vibexp/vibexp/internal/models"
	"github.com/vibexp/vibexp/internal/repositories"
	"github.com/vibexp/vibexp/internal/repositories/mocks"
)

const (
	orgEmbeddingKey     = "sk-Wx5Tz1Cv8Bn3Ma6P" // gitleaks:allow - test fixture, not a credential
	orgEmbeddingBaseURL = "https://embeddings.example.com/v1"
)

// permissiveOrganizationAuthz allows everything, for tests that are not about
// who may call.
type permissiveOrganizationAuthz struct {
	OrganizationAuthorizationServiceInterface
}

func (permissiveOrganizationAuthz) Can(context.Context, string, string, authz.OrganizationPermission) error {
	return nil
}

type orgEmbeddingFixture struct {
	svc      *OrganizationEmbeddingProviderService
	repo     *mocks.MockEmbeddingProviderRepository
	switches *mocks.MockEmbeddingSwitchRepository
	events   *auditEvents
}

// newOrgEmbeddingFixture has testAuthzUserID in testAuthzOrgID as role; an empty
// role makes them an outsider.
func newOrgEmbeddingFixture(t *testing.T, role models.OrganizationRole) orgEmbeddingFixture {
	t.Helper()
	orgs := mocks.NewMockOrganizationRepository(t)
	member, err := &models.OrganizationMember{
		OrganizationID: testAuthzOrgID, UserID: testAuthzUserID, Role: role,
	}, error(nil)
	if role == "" {
		member, err = nil, repositories.ErrOrganizationMemberNotFound
	}
	orgs.EXPECT().GetMember(mock.Anything, testAuthzOrgID, testAuthzUserID).Return(member, err).Maybe()
	enc, encErr := NewEncryptionService(testEncryptionKey)
	require.NoError(t, encErr)
	f := orgEmbeddingFixture{
		repo: mocks.NewMockEmbeddingProviderRepository(t), switches: mocks.NewMockEmbeddingSwitchRepository(t),
		events: &auditEvents{},
	}
	// Denials go to their own recorder, so events holds provider changes only.
	f.svc = NewOrganizationEmbeddingProviderService(f.repo, f.switches, enc, localDevProviderConfig(),
		NewOrganizationAuthorizationService(orgs, &auditEvents{}), f.events)
	return f
}

// stores makes the repository hold stored and run the builder like the real one.
func (f orgEmbeddingFixture) stores(stored *models.EmbeddingProvider) {
	f.repo.EXPECT().SaveForOrganization(mock.Anything, testAuthzOrgID, mock.Anything).RunAndReturn(
		func(_ context.Context, _ string, build repositories.OrganizationEmbeddingProviderBuilder,
		) (*models.EmbeddingProvider, *models.EmbeddingProvider, error) {
			next, err := build(stored)
			if err != nil {
				return nil, nil, err
			}
			next.ID = "ep-1"
			return stored, next, nil
		})
}

func orgEmbeddingRequest() models.SaveOrganizationEmbeddingProviderRequest {
	return models.SaveOrganizationEmbeddingProviderRequest{
		Name: "Shared", ProviderType: ProviderTypeOpenAICompatible, Model: "embed-1", BaseURL: orgEmbeddingBaseURL,
		ChunkSize: 900, ChunkOverlap: 90, Concurrency: 3, BatchSize: 16, RequestTimeoutSeconds: 45,
		QueryPrefix: ptr("query: "), DocumentPrefix: ptr("doc: "),
	}
}

// storedOrgEmbeddingProvider is what saving orgEmbeddingRequest with
// orgEmbeddingKey leaves behind.
func storedOrgEmbeddingProvider(t *testing.T, f orgEmbeddingFixture) *models.EmbeddingProvider {
	t.Helper()
	req := orgEmbeddingRequest()
	encrypted, err := f.svc.enc.Encrypt(orgEmbeddingKey)
	require.NoError(t, err)
	return &models.EmbeddingProvider{
		ID: "ep-1", OrganizationID: ptr(testAuthzOrgID), Name: req.Name, ProviderType: req.ProviderType,
		Model: req.Model, BaseURL: &req.BaseURL, ChunkSize: req.ChunkSize, ChunkOverlap: req.ChunkOverlap,
		Concurrency: req.Concurrency, BatchSize: req.BatchSize, RequestTimeoutSeconds: req.RequestTimeoutSeconds,
		QueryPrefix: req.QueryPrefix, DocumentPrefix: req.DocumentPrefix, APIKeyEncrypted: &encrypted,
	}
}

func requireOrgEmbeddingEvent(t *testing.T, events *auditEvents, action string) map[string]any {
	t.Helper()
	e := events.only(t)
	assert.Equal(t, models.AuditOpOrganizationSettingsUpdated, e.Operation)
	assert.Equal(t, models.AuditResourceTypeOrganizationSettings, e.ResourceType)
	assert.Equal(t, "Embedding provider", e.ResourceName)
	assert.Equal(t, testAuthzOrgID, e.OrganizationID)
	assert.Empty(t, e.TeamID)
	assert.Equal(t, action, e.Metadata[teamSettingsMetaAction])
	return e.Metadata
}

func TestOrganizationEmbeddingProvider_NeedsOrganizationSettingsUpdate(t *testing.T) {
	ctx := context.Background()
	tests := []struct {
		name string
		role models.OrganizationRole
		want error
	}{
		{"a plain member", models.OrganizationRoleMember, ErrPermissionDenied},
		{"an outsider", "", ErrOrganizationNotFound},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// The strict repository mock fails the test on any access.
			f := newOrgEmbeddingFixture(t, tt.role)

			_, err := f.svc.Get(ctx, testAuthzUserID, testAuthzOrgID)
			require.ErrorIs(t, err, tt.want)
			_, err = f.svc.Save(ctx, testAuthzUserID, testAuthzOrgID, orgEmbeddingRequest())
			require.ErrorIs(t, err, tt.want)
			require.ErrorIs(t, f.svc.Delete(ctx, testAuthzUserID, testAuthzOrgID), tt.want)
			_, err = f.svc.Validate(ctx, testAuthzUserID, testAuthzOrgID, models.ValidateEmbeddingProviderRequest{})
			require.ErrorIs(t, err, tt.want)
			assert.Empty(t, f.events.got)
		})
	}
}

func TestOrganizationEmbeddingProvider_Get(t *testing.T) {
	f := newOrgEmbeddingFixture(t, models.OrganizationRoleAdmin)
	stored := storedOrgEmbeddingProvider(t, f)
	f.repo.EXPECT().GetForOrganization(mock.Anything, testAuthzOrgID).Return(stored, nil).Once()

	got, err := f.svc.Get(context.Background(), testAuthzUserID, testAuthzOrgID)

	require.NoError(t, err)
	assert.True(t, got.HasAPIKey)
	assert.Nil(t, got.APIKeyEncrypted, "not even the ciphertext leaves the service")
	assert.NotNil(t, stored.APIKeyEncrypted, "the stored row is not modified")

	f.repo.EXPECT().GetForOrganization(mock.Anything, testAuthzOrgID).
		Return(nil, repositories.ErrEmbeddingProviderNotFound).Once()
	_, err = f.svc.Get(context.Background(), testAuthzUserID, testAuthzOrgID)
	assert.ErrorIs(t, err, ErrProviderNotFound)

	f.repo.EXPECT().GetForOrganization(mock.Anything, testAuthzOrgID).Return(nil, errSettingsStore).Once()
	_, err = f.svc.Get(context.Background(), testAuthzUserID, testAuthzOrgID)
	assert.ErrorIs(t, err, errSettingsStore)
}

func TestOrganizationEmbeddingProvider_SaveCreates(t *testing.T) {
	f := newOrgEmbeddingFixture(t, models.OrganizationRoleOwner)
	f.stores(nil)
	req := orgEmbeddingRequest()
	req.APIKey, req.DocumentPrefix = ptr(orgEmbeddingKey), ptr("")

	got, err := f.svc.Save(context.Background(), testAuthzUserID, testAuthzOrgID, req)

	require.NoError(t, err)
	assert.True(t, got.HasAPIKey)
	assert.Nil(t, got.APIKeyEncrypted)
	assert.Equal(t, 900, got.ChunkSize)
	assert.Equal(t, 90, got.ChunkOverlap)
	assert.Equal(t, 3, got.Concurrency)
	assert.Equal(t, 16, got.BatchSize)
	assert.Equal(t, 45, got.RequestTimeoutSeconds)
	assert.Equal(t, ptr("query: "), got.QueryPrefix)
	assert.Nil(t, got.DocumentPrefix, "an empty prefix is stored as none")
	metadata := requireOrgEmbeddingEvent(t, f.events, teamSettingsActionCreate)
	assert.Equal(t, map[string]any{"new": "embed-1"}, metadata["model"])
	assert.Contains(t, changedFields(t, metadata), "api_key")
	assertNoSecretLeak(t, f.events.only(t), orgEmbeddingKey)
}

// decryptedKey is the API key the provider is stored with, empty for none.
func (f orgEmbeddingFixture) decryptedKey(t *testing.T, provider *models.EmbeddingProvider) string {
	t.Helper()
	if provider.APIKeyEncrypted == nil {
		return ""
	}
	key, err := f.svc.enc.Decrypt(*provider.APIKeyEncrypted)
	require.NoError(t, err)
	return key
}

// The stored key goes only where it was stored for: a changed provider type or
// base URL needs the key again.
func TestOrganizationEmbeddingProvider_SaveAPIKeyRules(t *testing.T) {
	tests := []struct {
		name      string
		noStored  bool
		noKey     bool
		change    func(*models.SaveOrganizationEmbeddingProviderRequest)
		wantKey   string
		wantErr   error
		wantEvent bool
	}{
		{name: "omitted with nothing changed keeps it", wantKey: orgEmbeddingKey},
		{
			name:    "omitted with another model keeps it",
			change:  func(r *models.SaveOrganizationEmbeddingProviderRequest) { r.Model = "embed-2" },
			wantKey: orgEmbeddingKey, wantEvent: true,
		},
		{
			name:    "omitted with another base URL is refused",
			change:  func(r *models.SaveOrganizationEmbeddingProviderRequest) { r.BaseURL = "https://evil.example.com/v1" },
			wantErr: ErrEmbeddingProviderAPIKeyRequired,
		},
		{
			name:    "omitted with another provider type is refused",
			change:  func(r *models.SaveOrganizationEmbeddingProviderRequest) { r.ProviderType = "other" },
			wantErr: ErrEmbeddingProviderAPIKeyRequired,
		},
		{
			name: "omitted with another base URL is fine when no key is stored", noKey: true,
			change:    func(r *models.SaveOrganizationEmbeddingProviderRequest) { r.BaseURL = "https://new.example.com/v1" },
			wantEvent: true,
		},
		{
			name: "a new key with another base URL is stored",
			change: func(r *models.SaveOrganizationEmbeddingProviderRequest) {
				r.BaseURL, r.APIKey = "https://new.example.com/v1", ptr("sk-new-key")
			},
			wantKey: "sk-new-key", wantEvent: true,
		},
		{
			name:      "an empty key removes it",
			change:    func(r *models.SaveOrganizationEmbeddingProviderRequest) { r.APIKey = ptr("") },
			wantEvent: true,
		},
		{
			name: "an empty key when none is stored changes nothing", noKey: true,
			change: func(r *models.SaveOrganizationEmbeddingProviderRequest) { r.APIKey = ptr("") },
		},
		{name: "omitted on the first save stores none", noStored: true, wantEvent: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newOrgEmbeddingFixture(t, models.OrganizationRoleAdmin)
			var written *models.EmbeddingProvider
			stored := storedOrgEmbeddingProvider(t, f)
			if tt.noKey {
				stored.APIKeyEncrypted = nil
			}
			if tt.noStored {
				stored = nil
			}
			f.repo.EXPECT().SaveForOrganization(mock.Anything, testAuthzOrgID, mock.Anything).RunAndReturn(
				func(_ context.Context, _ string, build repositories.OrganizationEmbeddingProviderBuilder,
				) (*models.EmbeddingProvider, *models.EmbeddingProvider, error) {
					var err error
					written, err = build(stored)
					return stored, written, err
				})
			req := orgEmbeddingRequest()
			if tt.change != nil {
				tt.change(&req)
			}

			got, err := f.svc.Save(context.Background(), testAuthzUserID, testAuthzOrgID, req)

			if tt.wantErr != nil {
				require.ErrorIs(t, err, tt.wantErr)
				assert.Empty(t, f.events.got)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.wantKey != "", got.HasAPIKey)
			assert.Equal(t, tt.wantKey, f.decryptedKey(t, written))
			wantEvents := 0
			if tt.wantEvent {
				wantEvents = 1
			}
			assert.Len(t, f.events.got, wantEvents, "a save that changes nothing records nothing")
		})
	}
}

func TestOrganizationEmbeddingProvider_SaveAuditsOnlyWhatChanged(t *testing.T) {
	f := newOrgEmbeddingFixture(t, models.OrganizationRoleAdmin)
	stored := storedOrgEmbeddingProvider(t, f)
	f.stores(stored)
	req := orgEmbeddingRequest()
	req.Model, req.APIKey = "embed-2", ptr("sk-Ro7Ta2Te9Dk4Ey1Q")

	_, err := f.svc.Save(context.Background(), testAuthzUserID, testAuthzOrgID, req)

	require.NoError(t, err)
	metadata := requireOrgEmbeddingEvent(t, f.events, teamSettingsActionUpdate)
	assert.Equal(t, map[string]any{"old": "embed-1", "new": "embed-2"}, metadata["model"])
	assert.ElementsMatch(t, []string{"model", "api_key"}, changedFields(t, metadata))
	assertNoSecretLeak(t, f.events.only(t), orgEmbeddingKey, *req.APIKey, *stored.APIKeyEncrypted)
}

func TestOrganizationEmbeddingProvider_FailuresRecordNothing(t *testing.T) {
	ctx := context.Background()
	f := newOrgEmbeddingFixture(t, models.OrganizationRoleAdmin)
	for _, tt := range []struct{ repoErr, want error }{
		{repositories.ErrOrganizationNotFound, ErrOrganizationNotFound}, {errSettingsStore, errSettingsStore},
	} {
		f.repo.EXPECT().SaveForOrganization(mock.Anything, testAuthzOrgID, mock.Anything).
			Return(nil, nil, tt.repoErr).Once()
		_, err := f.svc.Save(ctx, testAuthzUserID, testAuthzOrgID, orgEmbeddingRequest())
		require.ErrorIs(t, err, tt.want)
	}
	for _, tt := range []struct{ repoErr, want error }{
		{repositories.ErrEmbeddingProviderNotFound, ErrProviderNotFound}, {errSettingsStore, errSettingsStore},
	} {
		f.repo.EXPECT().DeleteForOrganization(mock.Anything, testAuthzOrgID).Return(nil, tt.repoErr).Once()
		require.ErrorIs(t, f.svc.Delete(ctx, testAuthzUserID, testAuthzOrgID), tt.want)
	}
	assert.Empty(t, f.events.got)
}

func TestOrganizationEmbeddingProvider_DeleteRecordsTheRemovedProvider(t *testing.T) {
	f := newOrgEmbeddingFixture(t, models.OrganizationRoleOwner)
	stored := storedOrgEmbeddingProvider(t, f)
	f.repo.EXPECT().DeleteForOrganization(mock.Anything, testAuthzOrgID).Return(stored, nil)

	require.NoError(t, f.svc.Delete(context.Background(), testAuthzUserID, testAuthzOrgID))

	metadata := requireOrgEmbeddingEvent(t, f.events, teamSettingsActionDelete)
	assert.Equal(t, map[string]any{"old": "Shared"}, metadata["name"])
	assertNoSecretLeak(t, f.events.only(t), orgEmbeddingKey, *stored.APIKeyEncrypted)
}

// authHeaderServer answers a valid embedding and reports the Authorization
// header of the last request.
func authHeaderServer(t *testing.T) (*httptest.Server, *string) {
	t.Helper()
	got := new(string)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		*got = r.Header.Get("Authorization")
		w.Header().Set("Content-Type", "application/json")
		assert.NoError(t, json.NewEncoder(w).Encode(map[string]any{
			"data": []map[string]any{{"index": 0, "embedding": make([]float32, EmbeddingVectorDimensions)}},
		}))
	}))
	t.Cleanup(server.Close)
	return server, got
}

// A connection test may use the stored key, but never sends it to another URL.
func TestOrganizationEmbeddingProvider_ValidateSendsTheStoredKeyOnlyToItsURL(t *testing.T) {
	server, sent := authHeaderServer(t)
	tests := []struct {
		name      string
		storedURL string
		key       *string
		want      string
	}{
		{"the stored URL", server.URL, nil, "Bearer " + orgEmbeddingKey},
		{"another URL", orgEmbeddingBaseURL, nil, ""},
		{"a key in the request", orgEmbeddingBaseURL, ptr("sk-typed"), "Bearer sk-typed"},
		{"an explicitly empty key", server.URL, ptr(""), ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			*sent = "not called"
			f := newOrgEmbeddingFixture(t, models.OrganizationRoleAdmin)
			stored := storedOrgEmbeddingProvider(t, f)
			stored.BaseURL = &tt.storedURL
			f.repo.EXPECT().GetForOrganization(mock.Anything, testAuthzOrgID).Return(stored, nil).Maybe()

			resp, err := f.svc.Validate(context.Background(), testAuthzUserID, testAuthzOrgID,
				models.ValidateEmbeddingProviderRequest{
					ProviderType: ProviderTypeOpenAICompatible, Model: "m", BaseURL: server.URL, APIKey: tt.key,
				})

			require.NoError(t, err)
			assert.True(t, resp.IsValid)
			assert.Equal(t, tt.want, *sent)
			assert.Empty(t, f.events.got, "a test stores nothing and records nothing")
		})
	}
}

func TestOrganizationEmbeddingProvider_ValidateReportsALookupFailure(t *testing.T) {
	f := newOrgEmbeddingFixture(t, models.OrganizationRoleAdmin)
	f.repo.EXPECT().GetForOrganization(mock.Anything, testAuthzOrgID).Return(nil, errSettingsStore)

	_, err := f.svc.Validate(context.Background(), testAuthzUserID, testAuthzOrgID,
		models.ValidateEmbeddingProviderRequest{ProviderType: ProviderTypeOpenAICompatible})

	assert.ErrorIs(t, err, errSettingsStore)
}

// fixedTeamScope answers ForTeam for every team.
type fixedTeamScope struct {
	TeamOverrideChecker
	scope *models.OrganizationTeamOverridePolicy
	err   error
}

func (f fixedTeamScope) ForTeam(context.Context, string) (*models.OrganizationTeamOverridePolicy, error) {
	return f.scope, f.err
}

func TestEmbeddingProvider_RefuseTeamWrite(t *testing.T) {
	refuse := func(authorizer AuthorizationServiceInterface, organizations TeamOverrideChecker) error {
		return NewEmbeddingProviderService(nil, nil, localDevProviderConfig(), authorizer, organizations).
			RefuseTeamWrite(context.Background(), testProviderUserID, testProviderTeamID)
	}
	scope := fixedTeamScope{scope: &models.OrganizationTeamOverridePolicy{OrganizationID: "org-7"}}

	err := refuse(permissiveProviderAuthz{}, scope)
	var organizationOnly *EmbeddingProviderOrganizationOnlyError
	require.ErrorAs(t, err, &organizationOnly)
	assert.Equal(t, "org-7", organizationOnly.OrganizationID)
	require.ErrorIs(t, err, ErrEmbeddingProviderOrganizationOnly)
	require.NotErrorIs(t, err, ErrPermissionDenied)

	require.ErrorIs(t, refuse(denyingProviderAuthz{}, scope), ErrPermissionDenied,
		"a caller without the team permission learns nothing about the organization")
	require.ErrorIs(t, refuse(permissiveProviderAuthz{}, nil), ErrPermissionDenied)

	lookup := stderrors.New("db down")
	require.ErrorIs(t, refuse(permissiveProviderAuthz{}, fixedTeamScope{err: lookup}), lookup)
}

func TestValidateProviderBaseURL(t *testing.T) {
	for _, ok := range []string{"https://api.example.com/v1", "http://localhost:11434/v1", "http://[::1]:8080"} {
		assert.NoError(t, ValidateProviderBaseURL(ok), ok)
	}
	for _, bad := range []string{
		"", "api.example.com", "ftp://example.com", "https://", "https://u:p@example.com", "http://a b",
		"https://example.com/v1?key=secret", "https://example.com/v1?", "https://example.com/v1#part",
	} {
		assert.Error(t, ValidateProviderBaseURL(bad), bad)
	}
}
