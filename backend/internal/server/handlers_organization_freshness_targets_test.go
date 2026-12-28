package server

import (
	"errors"
	"fmt"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"

	"github.com/vibexp/vibexp/internal/models"
	"github.com/vibexp/vibexp/internal/repositories"
	"github.com/vibexp/vibexp/internal/services"
	"github.com/vibexp/vibexp/internal/services/mocks"
)

const (
	orgFreshnessRulesCopyPath = orgFreshnessRulesPath + "/copy-from-team"
	orgFreshnessTargetTeamID  = "550e8400-e29b-41d4-a716-446655440011"
	orgFreshnessTargetProjID  = "550e8400-e29b-41d4-a716-446655440022"
	orgFreshnessCopyRuleID    = "550e8400-e29b-41d4-a716-446655440033"
)

func TestOrganizationFreshness_TargetedRuleHandlers(t *testing.T) {
	svc := mocks.NewMockOrganizationFreshnessServiceInterface(t)
	teamID := orgFreshnessTargetTeamID
	projID := orgFreshnessTargetProjID
	teamName := "Platform"
	projName := "Core"

	rule := &models.OrganizationFreshnessRule{
		ID:             testFreshnessRuleID,
		OrganizationID: orgTestID,
		TeamID:         &teamID,
		TeamName:       &teamName,
		ProjectID:      &projID,
		ProjectName:    &projName,
		ResourceTypes:  []string{"prompt"},
		Mediums:        []string{"web"},
		ThresholdDays:  30,
		Enabled:        true,
	}
	want := `{"id":"` + testFreshnessRuleID + `","organization_id":"` + orgTestID + `",` +
		`"team_id":"` + teamID + `","team_name":"Platform",` +
		`"project_id":"` + projID + `","project_name":"Core",` +
		`"resource_types":["prompt"],"mediums":["web"],"threshold_days":30,"enabled":true,` +
		`"created_at":"0001-01-01T00:00:00Z","updated_at":"0001-01-01T00:00:00Z"}`

	createBody := `{"team_id":"` + teamID + `","project_id":"` + projID +
		`","resource_types":["prompt"],"mediums":["web"],"threshold_days":30,"enabled":true}`
	svc.EXPECT().CreateRule(mock.Anything, orgTestUserID, orgTestID, services.FreshnessRuleInput{
		TeamID: &teamID, ProjectID: &projID,
		ResourceTypes: []string{"prompt"}, Mediums: []string{"web"}, ThresholdDays: 30, Enabled: true,
	}).Return(rule, nil).Once()

	rec := serveOrganizationFreshness(t, svc, orgTestUserID, http.MethodPost, orgFreshnessRulesPath, createBody)
	assert.Equal(t, http.StatusCreated, rec.Code, rec.Body.String())
	assert.JSONEq(t, want, rec.Body.String())

	// PUT with explicit null targets clears them back to all teams.
	untargeted := &models.OrganizationFreshnessRule{
		ID: testFreshnessRuleID, OrganizationID: orgTestID,
		ResourceTypes: []string{"prompt"}, Mediums: []string{"web"}, ThresholdDays: 30, Enabled: true,
	}
	updateBody := `{"team_id":null,"project_id":null,` +
		`"resource_types":["prompt"],"mediums":["web"],"threshold_days":30,"enabled":true}`
	svc.EXPECT().UpdateRule(mock.Anything, orgTestUserID, orgTestID, testFreshnessRuleID, services.FreshnessRuleInput{
		ResourceTypes: []string{"prompt"}, Mediums: []string{"web"}, ThresholdDays: 30, Enabled: true,
	}).Return(untargeted, nil).Once()

	rec = serveOrganizationFreshness(t, svc, orgTestUserID, http.MethodPut, orgFreshnessRulePath, updateBody)
	assert.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	assert.NotContains(t, rec.Body.String(), `"team_id"`)
	assert.NotContains(t, rec.Body.String(), `"project_id"`)
}

func TestOrganizationFreshness_CopyRulesFromTeamHandler(t *testing.T) {
	svc := mocks.NewMockOrganizationFreshnessServiceInterface(t)
	teamID := orgFreshnessTargetTeamID
	teamName := "Platform"
	copied := []*models.OrganizationFreshnessRule{{
		ID: testFreshnessRuleID, OrganizationID: orgTestID,
		TeamID: &teamID, TeamName: &teamName,
		ResourceTypes: []string{"prompt"}, Mediums: []string{}, ThresholdDays: 14, Enabled: true,
	}}

	svc.EXPECT().CopyRulesFromTeam(mock.Anything, orgTestUserID, orgTestID,
		services.CopyOrganizationFreshnessRulesInput{
			SourceTeamID:    teamID,
			WholeTeamTarget: models.FreshnessRuleCopyWholeTeamTargetAllTeams,
			RuleIDs:         []string{orgFreshnessCopyRuleID},
		}).Return(copied, nil).Once()

	body := `{"source_team_id":"` + teamID + `","whole_team_target":"all_teams","rule_ids":["` +
		orgFreshnessCopyRuleID + `"]}`
	rec := serveOrganizationFreshness(t, svc, orgTestUserID, http.MethodPost, orgFreshnessRulesCopyPath, body)
	assert.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	assert.Contains(t, rec.Body.String(), `"team_id":"`+teamID+`"`)
	assert.Contains(t, rec.Body.String(), `"team_name":"Platform"`)

	// Omitted optional fields default cleanly.
	svc.EXPECT().CopyRulesFromTeam(mock.Anything, orgTestUserID, orgTestID,
		services.CopyOrganizationFreshnessRulesInput{SourceTeamID: teamID}).Return(copied, nil).Once()
	rec = serveOrganizationFreshness(t, svc, orgTestUserID, http.MethodPost, orgFreshnessRulesCopyPath,
		`{"source_team_id":"`+teamID+`"}`)
	assert.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
}

func TestOrganizationFreshness_CopyRulesFromTeamErrors(t *testing.T) {
	body := `{"source_team_id":"` + orgFreshnessTargetTeamID + `"}`

	rec := serveOrganizationFreshness(t, mocks.NewMockOrganizationFreshnessServiceInterface(t),
		"", http.MethodPost, orgFreshnessRulesCopyPath, body)
	assert.Equal(t, http.StatusUnauthorized, rec.Code)

	rec = serveOrganizationFreshness(t, mocks.NewMockOrganizationFreshnessServiceInterface(t),
		orgTestUserID, http.MethodPost, orgFreshnessRulesCopyPath, `{}`)
	assert.Equal(t, http.StatusBadRequest, rec.Code)

	for _, badTarget := range []string{"", "everyone"} {
		rec = serveOrganizationFreshness(t, mocks.NewMockOrganizationFreshnessServiceInterface(t),
			orgTestUserID, http.MethodPost, orgFreshnessRulesCopyPath,
			`{"source_team_id":"`+orgFreshnessTargetTeamID+`","whole_team_target":"`+badTarget+`"}`)
		assert.Equal(t, http.StatusBadRequest, rec.Code, rec.Body.String())
		assert.Contains(t, rec.Body.String(), "whole_team_target")
	}

	for name, tt := range map[string]struct {
		err    error
		status int
	}{
		"forbidden":       {services.ErrPermissionDenied, http.StatusForbidden},
		"missing team":    {services.ErrOrganizationCopySourceTeamNotFound, http.StatusNotFound},
		"missing rules":   {&services.SourceTeamSettingNotFoundError{Setting: "freshness rules"}, http.StatusNotFound},
		"unknown rule_id": {repositories.ErrFreshnessRuleNotFound, http.StatusNotFound},
		"invalid target":  {fmt.Errorf("%w: bad target", services.ErrInvalidFreshnessRule), http.StatusBadRequest},
		"internal error":  {errors.New("secret-db-host-10.9.9.9"), http.StatusInternalServerError},
	} {
		t.Run(name, func(t *testing.T) {
			svc := mocks.NewMockOrganizationFreshnessServiceInterface(t)
			svc.EXPECT().CopyRulesFromTeam(mock.Anything, orgTestUserID, orgTestID, mock.Anything).
				Return(nil, tt.err).Once()
			rec := serveOrganizationFreshness(t, svc, orgTestUserID, http.MethodPost, orgFreshnessRulesCopyPath, body)
			assert.Equal(t, tt.status, rec.Code, rec.Body.String())
			assert.NotContains(t, rec.Body.String(), "secret-db-host-10.9.9.9")
		})
	}
}

func TestFreshness_InheritedTargetedOrganizationRule(t *testing.T) {
	teamID := testFreshnessTeamID
	teamName := "Platform"
	projID := orgFreshnessTargetProjID
	projName := "Core"
	inherited := &models.OrganizationFreshnessRule{
		ID:             testFreshnessRuleID,
		OrganizationID: orgTestID,
		TeamID:         &teamID,
		TeamName:       &teamName,
		ProjectID:      &projID,
		ProjectName:    &projName,
		ResourceTypes:  []string{"prompt"},
		Mediums:        []string{"web"},
		ThresholdDays:  14,
		Enabled:        true,
	}
	svc := mocks.NewMockFreshnessServiceInterface(t)
	svc.EXPECT().ListRules(mock.Anything, testFreshnessTeamID).Return(&models.TeamFreshnessRulesView{
		Source:            models.SettingSourceOrganization,
		OrganizationRules: []*models.OrganizationFreshnessRule{inherited},
	}, nil).Once()

	w := serveFreshness(t, svc, http.MethodGet, freshnessRulesPath, "")
	assert.Equal(t, http.StatusOK, w.Code, w.Body.String())
	assert.Contains(t, w.Body.String(), `"team_id":"`+teamID+`"`)
	assert.Contains(t, w.Body.String(), `"team_name":"Platform"`)
	assert.Contains(t, w.Body.String(), `"project_id":"`+projID+`"`)
	assert.Contains(t, w.Body.String(), `"project_name":"Core"`)
}
