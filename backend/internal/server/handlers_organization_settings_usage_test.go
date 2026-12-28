package server

import (
	"encoding/json"
	"errors"
	"fmt"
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
	assert.Equal(t, true, mp["organization_has_value"])
	assert.Equal(t, true, mp["organization_has_default"])
	assert.Equal(t, false, mp["switched"])
	assert.Equal(t, false, mp["nothing_left_to_move"])
	assert.Equal(t, float64(3), mp["private_workspaces_count"])
	mpTeams := mp["teams"].([]any)
	require.Len(t, mpTeams, 1)
	mpTeam := mpTeams[0].(map[string]any)
	assert.Equal(t, teamID, mpTeam["team_id"])
	assert.Equal(t, "Core", mpTeam["team_name"])
	assert.Equal(t, true, mpTeam["in_use"])
	assert.Equal(t, float64(2), mpTeam["item_count"])

	freshness := decoded["freshness"].(map[string]any)
	freshTeams := freshness["teams"].([]any)
	require.Len(t, freshTeams, 1)
	freshTeam := freshTeams[0].(map[string]any)
	assert.Equal(t, true, freshTeam["has_settings"])
	assert.Equal(t, float64(1), freshTeam["item_count"])

	statuses := decoded["statuses"].(map[string]any)
	assert.Equal(t, true, statuses["organization_has_value"])
	assert.Equal(t, false, statuses["nothing_left_to_move"])
	assert.Equal(t, float64(1), statuses["private_workspaces_count"])
	statusTeams := statuses["teams"].([]any)
	require.Len(t, statusTeams, 1)
	statusTeam := statusTeams[0].(map[string]any)
	assert.Equal(t, teamID, statusTeam["team_id"])
	assert.Equal(t, float64(1), statusTeam["definition_count"])
	assert.Equal(t, float64(5), statusTeam["resource_count"])
	defs := statusTeam["definitions"].([]any)
	require.Len(t, defs, 1)
	def := defs[0].(map[string]any)
	assert.Equal(t, defID, def["id"])
	assert.Equal(t, "artifact", def["resource_type"])
	assert.Equal(t, "review", def["slug"])
	assert.Equal(t, "In Review", def["name"])
	assert.Equal(t, float64(5), def["resource_count"])
}

func TestGetOrganizationSettingsTeamUsage_ErrorCases(t *testing.T) {
	const orgID = "11111111-1111-4111-8111-111111111111"

	t.Run("plain member gets 403", func(t *testing.T) {
		svc := svcmocks.NewMockOrganizationSettingsUsageServiceInterface(t)
		svc.EXPECT().GetUsage(mock.Anything, orgTestUserID, orgID).Return(nil, services.ErrPermissionDenied).Once()

		rec := serveOrgSettingsContainer(
			t, &organizationSettingsContainer{usage: svc}, orgTestUserID,
			http.MethodGet, "/api/v1/organizations/"+orgID+"/settings/team-usage", "",
		)
		require.Equal(t, http.StatusForbidden, rec.Code)
	})

	t.Run("non-member wrapped denial gets 404", func(t *testing.T) {
		svc := svcmocks.NewMockOrganizationSettingsUsageServiceInterface(t)
		wrappedNonMember := fmt.Errorf("%w: %w", services.ErrPermissionDenied, services.ErrOrganizationNotFound)
		svc.EXPECT().GetUsage(mock.Anything, orgTestUserID, orgID).Return(nil, wrappedNonMember).Once()

		rec := serveOrgSettingsContainer(
			t, &organizationSettingsContainer{usage: svc}, orgTestUserID,
			http.MethodGet, "/api/v1/organizations/"+orgID+"/settings/team-usage", "",
		)
		require.Equal(t, http.StatusNotFound, rec.Code)
	})

	t.Run("malformed organization id gets 400", func(t *testing.T) {
		svc := svcmocks.NewMockOrganizationSettingsUsageServiceInterface(t)
		rec := serveOrgSettingsContainer(
			t, &organizationSettingsContainer{usage: svc}, orgTestUserID,
			http.MethodGet, "/api/v1/organizations/not-a-uuid/settings/team-usage", "",
		)
		require.Equal(t, http.StatusBadRequest, rec.Code)
	})

	t.Run("unauthenticated request gets 401", func(t *testing.T) {
		svc := svcmocks.NewMockOrganizationSettingsUsageServiceInterface(t)
		rec := serveOrgSettingsContainer(
			t, &organizationSettingsContainer{usage: svc}, "",
			http.MethodGet, "/api/v1/organizations/"+orgID+"/settings/team-usage", "",
		)
		require.Equal(t, http.StatusUnauthorized, rec.Code)
	})

	t.Run("unexpected service error gets 500 without leaking detail", func(t *testing.T) {
		svc := svcmocks.NewMockOrganizationSettingsUsageServiceInterface(t)
		svc.EXPECT().GetUsage(mock.Anything, orgTestUserID, orgID).
			Return(nil, errors.New("db password=secret-dsn connection refused")).Once()

		rec := serveOrgSettingsContainer(
			t, &organizationSettingsContainer{usage: svc}, orgTestUserID,
			http.MethodGet, "/api/v1/organizations/"+orgID+"/settings/team-usage", "",
		)
		require.Equal(t, http.StatusInternalServerError, rec.Code)
		assert.NotContains(t, rec.Body.String(), "secret-dsn")
	})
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
