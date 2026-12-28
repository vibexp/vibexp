package services

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/vibexp/vibexp/internal/authz"
	"github.com/vibexp/vibexp/internal/models"
	repomocks "github.com/vibexp/vibexp/internal/repositories/mocks"
)

type stubOrgSettingsAuthorizer struct {
	err       error
	lastPerm  authz.OrganizationPermission
	lastOrgID string
	lastUser  string
}

func (s *stubOrgSettingsAuthorizer) Can(
	_ context.Context, userID, organizationID string, permission authz.OrganizationPermission,
) error {
	s.lastUser = userID
	s.lastOrgID = organizationID
	s.lastPerm = permission
	return s.err
}

func (s *stubOrgSettingsAuthorizer) Authorize(
	ctx context.Context, userID, organizationID string, permission authz.OrganizationPermission,
) (models.OrganizationRole, error) {
	if err := s.Can(ctx, userID, organizationID, permission); err != nil {
		return "", err
	}
	return models.OrganizationRoleOwner, nil
}

func (s *stubOrgSettingsAuthorizer) Allows(
	ctx context.Context, userID, organizationID string, permission authz.OrganizationPermission,
) (bool, error) {
	err := s.Can(ctx, userID, organizationID, permission)
	return err == nil, err
}

func TestOrganizationSettingsUsageService_GetUsage_RequiresOrgSettingsUpdate(t *testing.T) {
	const (
		orgID  = "11111111-1111-4111-8111-111111111111"
		userID = "22222222-2222-4222-8222-222222222222"
	)

	cases := []struct {
		name    string
		authErr error
		wantErr error
	}{
		{"plain member refused", ErrPermissionDenied, ErrPermissionDenied},
		{"non-member gets not found", ErrOrganizationNotFound, ErrOrganizationNotFound},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			usageRepo := repomocks.NewMockOrganizationSettingsUsageRepository(t)
			orgRepo := repomocks.NewMockOrganizationRepository(t)
			authzSvc := &stubOrgSettingsAuthorizer{err: tc.authErr}

			svc := NewOrganizationSettingsUsageService(usageRepo, orgRepo, authzSvc)
			got, err := svc.GetUsage(context.Background(), userID, orgID)
			require.ErrorIs(t, err, tc.wantErr)
			assert.Nil(t, got)
			assert.Equal(t, authz.OrganizationSettingsUpdate, authzSvc.lastPerm)
		})
	}
}

func TestOrganizationSettingsUsageService_GetUsage_SwitchedVsUnswitchedAndEmpty(t *testing.T) {
	const (
		orgID   = "11111111-1111-4111-8111-111111111111"
		userID  = "22222222-2222-4222-8222-222222222222"
		teamAID = "33333333-3333-4333-8333-333333333333"
		teamBID = "44444444-4444-4444-8444-444444444444"
		defID   = "55555555-5555-4555-8555-555555555555"
	)

	policyJSON := json.RawMessage(
		`{"model_providers":true,"search":false,"ai_summary":true,"email":true,"github":false,"freshness":true}`,
	)

	usageRepo := repomocks.NewMockOrganizationSettingsUsageRepository(t)
	orgRepo := repomocks.NewMockOrganizationRepository(t)
	authzSvc := &stubOrgSettingsAuthorizer{}

	orgRepo.EXPECT().GetByID(mock.Anything, orgID).Return(&models.Organization{
		ID:                 orgID,
		AllowTeamOverrides: policyJSON,
	}, nil).Once()

	hasSettings := true
	usageRepo.EXPECT().GetSnapshot(mock.Anything, orgID).Return(&models.OrganizationSettingsUsageSnapshot{
		OrgHasModelProviders:   true,
		OrgHasDefaultModelProv: true,
		OrgHasSearch:           true,
		OrgHasGitHub:           false,
		OrgHasStatuses:         true,
		ModelProviderTeams: []models.OrganizationSettingTeamUsage{
			{TeamID: teamAID, TeamName: "Alpha", ItemCount: 2},
		},
		SearchTeams: []models.OrganizationSettingTeamUsage{
			{TeamID: teamAID, TeamName: "Alpha", ItemCount: 1},
		},
		FreshnessTeams: []models.OrganizationSettingTeamUsage{
			{TeamID: teamBID, TeamName: "Beta", ItemCount: 3, HasSettings: &hasSettings},
		},
		StatusTeams: []models.OrganizationLegacyDefinitionTeamUsage{
			{
				TeamID:          teamAID,
				TeamName:        "Alpha",
				DefinitionCount: 1,
				ResourceCount:   4,
				Definitions: models.JSONArray[models.OrganizationLegacyDefinitionItem]{
					{ID: defID, ResourceType: "artifact", Slug: "review", Name: "In Review", ResourceCount: 4},
				},
			},
		},
		PrivateModelProviders: 2,
		PrivateEmail:          1,
		PrivateArtifactTypes:  1,
	}, nil).Once()

	svc := NewOrganizationSettingsUsageService(usageRepo, orgRepo, authzSvc)
	got, err := svc.GetUsage(context.Background(), userID, orgID)
	require.NoError(t, err)
	assert.Equal(t, authz.OrganizationSettingsUpdate, authzSvc.lastPerm)

	// Overall still has work left.
	assert.False(t, got.NothingLeftToMove)

	// model_providers: unswitched, org has value & default, 1 shared team in use, 2 private.
	assert.True(t, got.ModelProviders.OrganizationHasValue)
	require.NotNil(t, got.ModelProviders.OrganizationHasDefault)
	assert.True(t, *got.ModelProviders.OrganizationHasDefault)
	assert.False(t, got.ModelProviders.Switched)
	assert.False(t, got.ModelProviders.NothingLeftToMove)
	require.Len(t, got.ModelProviders.Teams, 1)
	assert.True(t, got.ModelProviders.Teams[0].InUse)
	assert.Equal(t, 2, got.ModelProviders.Teams[0].ItemCount)
	assert.Equal(t, 2, got.ModelProviders.PrivateWorkspacesCount)

	// search: switched, team still has dormant row so in_use=false and nothing_left_to_move=true.
	assert.True(t, got.Search.Switched)
	assert.True(t, got.Search.NothingLeftToMove)
	require.Len(t, got.Search.Teams, 1)
	assert.False(t, got.Search.Teams[0].InUse)

	// ai_summary: unswitched, no shared teams and no private workspaces => nothing left to move.
	assert.False(t, got.AISummary.Switched)
	assert.True(t, got.AISummary.NothingLeftToMove)
	assert.Empty(t, got.AISummary.Teams)

	// email: unswitched, 0 shared teams but 1 private workspace => still something to switch.
	assert.False(t, got.Email.Switched)
	assert.False(t, got.Email.NothingLeftToMove)
	assert.Equal(t, 1, got.Email.PrivateWorkspacesCount)

	// github: switched and empty => nothing left to move.
	assert.True(t, got.GitHub.Switched)
	assert.True(t, got.GitHub.NothingLeftToMove)

	// freshness: preserves HasSettings.
	require.Len(t, got.Freshness.Teams, 1)
	require.NotNil(t, got.Freshness.Teams[0].HasSettings)
	assert.True(t, *got.Freshness.Teams[0].HasSettings)
	assert.True(t, got.Freshness.Teams[0].InUse)

	// statuses: 1 shared team with legacy status.
	assert.True(t, got.Statuses.OrganizationHasValue)
	assert.False(t, got.Statuses.NothingLeftToMove)
	require.Len(t, got.Statuses.Teams, 1)
	assert.Equal(t, 4, got.Statuses.Teams[0].ResourceCount)

	// artifact_types: only private workspace has legacy types => nothing_left_to_move=true, count=1.
	assert.True(t, got.ArtifactTypes.NothingLeftToMove)
	assert.Equal(t, 1, got.ArtifactTypes.PrivateWorkspacesCount)
}

func TestOrganizationSettingsUsageService_GetUsage_NothingLeftToMove(t *testing.T) {
	const (
		orgID  = "11111111-1111-4111-8111-111111111111"
		userID = "22222222-2222-4222-8222-222222222222"
	)

	usageRepo := repomocks.NewMockOrganizationSettingsUsageRepository(t)
	orgRepo := repomocks.NewMockOrganizationRepository(t)
	authzSvc := &stubOrgSettingsAuthorizer{}

	orgRepo.EXPECT().GetByID(mock.Anything, orgID).Return(&models.Organization{
		ID:                 orgID,
		AllowTeamOverrides: json.RawMessage(`{}`),
	}, nil).Once()
	usageRepo.EXPECT().GetSnapshot(mock.Anything, orgID).Return(&models.OrganizationSettingsUsageSnapshot{}, nil).Once()

	svc := NewOrganizationSettingsUsageService(usageRepo, orgRepo, authzSvc)
	got, err := svc.GetUsage(context.Background(), userID, orgID)
	require.NoError(t, err)
	assert.True(t, got.NothingLeftToMove)
	assert.True(t, got.ModelProviders.NothingLeftToMove)
	assert.True(t, got.Search.NothingLeftToMove)
	assert.True(t, got.AISummary.NothingLeftToMove)
	assert.True(t, got.Email.NothingLeftToMove)
	assert.True(t, got.GitHub.NothingLeftToMove)
	assert.True(t, got.Freshness.NothingLeftToMove)
	assert.True(t, got.Statuses.NothingLeftToMove)
	assert.True(t, got.ArtifactTypes.NothingLeftToMove)
}
