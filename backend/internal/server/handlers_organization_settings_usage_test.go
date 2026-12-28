package server

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	apierrors "github.com/vibexp/vibexp/internal/errors"
	"github.com/vibexp/vibexp/internal/models"
	"github.com/vibexp/vibexp/internal/services"
	svcmocks "github.com/vibexp/vibexp/internal/services/mocks"
)

func TestGetOrganizationSettingsTeamUsage_SuccessAndConformsToSpec(t *testing.T) {
	const (
		orgID  = "11111111-1111-4111-8111-111111111111"
		teamID = "22222222-2222-4222-8222-222222222222"
		defID  = "33333333-3333-4333-8333-333333333333"
	)
	svc := svcmocks.NewMockOrganizationSettingsUsageServiceInterface(t)

	hasDefault := true
	hasSettings := true
	svc.EXPECT().GetUsage(mock.Anything, orgTestUserID, orgID).Return(&models.OrganizationSettingsTeamUsage{
		NothingLeftToMove: false,
		ModelProviders: models.OrganizationSettingGroupUsage{
			OrganizationHasValue:   true,
			OrganizationHasDefault: &hasDefault,
			Switched:               false,
			NothingLeftToMove:      false,
			Teams: models.JSONArray[models.OrganizationSettingTeamUsage]{
				{TeamID: teamID, TeamName: "Core", InUse: true, ItemCount: 2},
			},
			PrivateWorkspacesCount: 3,
		},
		Search: models.OrganizationSettingGroupUsage{
			Switched: true, NothingLeftToMove: true,
			Teams: models.JSONArray[models.OrganizationSettingTeamUsage]{},
		},
		AISummary: models.OrganizationSettingGroupUsage{
			NothingLeftToMove: true,
			Teams:             models.JSONArray[models.OrganizationSettingTeamUsage]{},
		},
		Email: models.OrganizationSettingGroupUsage{
			NothingLeftToMove: true,
			Teams:             models.JSONArray[models.OrganizationSettingTeamUsage]{},
		},
		GitHub: models.OrganizationSettingGroupUsage{
			Switched: true, NothingLeftToMove: true,
			Teams: models.JSONArray[models.OrganizationSettingTeamUsage]{},
		},
		Freshness: models.OrganizationSettingGroupUsage{
			NothingLeftToMove: false,
			Teams: models.JSONArray[models.OrganizationSettingTeamUsage]{
				{TeamID: teamID, TeamName: "Core", InUse: true, ItemCount: 1, HasSettings: &hasSettings},
			},
		},
		Statuses: models.OrganizationLegacyDefinitionsGroupUsage{
			OrganizationHasValue: true,
			NothingLeftToMove:    false,
			Teams: models.JSONArray[models.OrganizationLegacyDefinitionTeamUsage]{
				{
					TeamID:          teamID,
					TeamName:        "Core",
					DefinitionCount: 1,
					ResourceCount:   5,
					Definitions: models.JSONArray[models.OrganizationLegacyDefinitionItem]{
						{ID: defID, ResourceType: "artifact", Slug: "review", Name: "In Review", ResourceCount: 5},
					},
				},
			},
			PrivateWorkspacesCount: 1,
		},
		ArtifactTypes: models.OrganizationLegacyDefinitionsGroupUsage{
			NothingLeftToMove: true,
			Teams:             models.JSONArray[models.OrganizationLegacyDefinitionTeamUsage]{},
		},
	}, nil).Once()

	rec := serveOrgSettingsContainer(
		t,
		&organizationSettingsContainer{usage: svc},
		orgTestUserID,
		http.MethodGet,
		"/api/v1/organizations/"+orgID+"/settings/team-usage",
		"",
	)
	require.Equal(t, http.StatusOK, rec.Code, "body: %s", rec.Body.String())

	rawBody := rec.Body.String()
	// Acceptance criterion 4: no secret/key/password field in response.
	for _, forbidden := range []string{"api_key", "secret", "password", "private_key", "encrypted"} {
		assert.NotContains(t, rawBody, forbidden)
	}

	var decoded map[string]any
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &decoded))
	assert.Equal(t, false, decoded["nothing_left_to_move"])
	mp := decoded["model_providers"].(map[string]any)
	assert.Equal(t, float64(3), mp["private_workspaces_count"])
	assert.Equal(t, true, mp["organization_has_default"])
}

func TestGetOrganizationSettingsTeamUsage_AuthorizationErrors(t *testing.T) {
	const orgID = "11111111-1111-4111-8111-111111111111"

	cases := []struct {
		name       string
		svcErr     error
		wantStatus int
	}{
		{"plain member gets 403", services.ErrPermissionDenied, http.StatusForbidden},
		{"non-member gets 404", services.ErrOrganizationNotFound, http.StatusNotFound},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			svc := svcmocks.NewMockOrganizationSettingsUsageServiceInterface(t)
			svc.EXPECT().GetUsage(mock.Anything, orgTestUserID, orgID).Return(nil, tc.svcErr).Once()

			rec := serveOrgSettingsContainer(
				t,
				&organizationSettingsContainer{usage: svc},
				orgTestUserID,
				http.MethodGet,
				"/api/v1/organizations/"+orgID+"/settings/team-usage",
				"",
			)
			require.Equal(t, tc.wantStatus, rec.Code)
		})
	}
}

func TestOrganizationSettingsError_CopyPatternErrors(t *testing.T) {
	t.Run("private workspace or foreign team maps to 404", func(t *testing.T) {
		err := organizationSettingsError(services.ErrOrganizationCopySourceTeamNotFound)
		var apiErr *apierrors.APIError
		require.ErrorAs(t, err, &apiErr)
		assert.Equal(t, http.StatusNotFound, apiErr.Status)
		assert.Equal(t, apierrors.CodeResourceNotFound, apiErr.Code)
	})

	t.Run("existing org setting without replace maps to 409", func(t *testing.T) {
		err := organizationSettingsError(&services.OrganizationSettingAlreadyExistsError{Setting: "search settings"})
		var apiErr *apierrors.APIError
		require.ErrorAs(t, err, &apiErr)
		assert.Equal(t, http.StatusConflict, apiErr.Status)
		assert.Equal(t, apierrors.CodeOrganizationSettingAlreadyExists, apiErr.Code)
	})

	t.Run("source team with no stored setting maps to 404", func(t *testing.T) {
		err := organizationSettingsError(&services.SourceTeamSettingNotFoundError{Setting: "search settings"})
		var apiErr *apierrors.APIError
		require.ErrorAs(t, err, &apiErr)
		assert.Equal(t, http.StatusNotFound, apiErr.Status)
		assert.Equal(t, apierrors.CodeSourceTeamSettingNotFound, apiErr.Code)
	})
}
