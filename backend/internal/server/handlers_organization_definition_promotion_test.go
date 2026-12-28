package server

import (
	"errors"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/vibexp/vibexp/internal/models"
	"github.com/vibexp/vibexp/internal/repositories"
	"github.com/vibexp/vibexp/internal/services"
)

const (
	orgStatusPromotePreviewPath = orgStatusesURL + "/promote-preview?resource_type=prompt&slug=in-review"
	orgStatusPromotePath        = orgStatusesURL + "/promote"
	orgTypePromotePreviewPath   = orgTypesURL + "/promote-preview?resource_type=artifacts&slug=rfc"
	orgTypePromotePath          = orgTypesURL + "/promote"
	promoteTeamID1              = "550e8400-e29b-41d4-a716-446655440101"
	promoteDefID1               = "550e8400-e29b-41d4-a716-446655440102"
)

func TestOrganizationDefinitions_PromoteStatusHandlers(t *testing.T) {
	c := newOrgDefinitionsContainer(t)
	preview := &models.PromoteOrganizationDefinitionPreview{
		ResourceType:       models.StatusResourceTypePrompt,
		Slug:               "in-review",
		SuggestedName:      "In Review",
		HasNameConflict:    true,
		DistinctNames:      models.JSONArray[string]{"In Review", "Needs Review"},
		TotalResourceCount: 3,
		AffectedTeams: models.JSONArray[models.PromoteDefinitionAffectedTeam]{
			{
				TeamID: promoteTeamID1, TeamName: "Alpha",
				DefinitionID: promoteDefID1, CurrentName: "In Review", ResourceCount: 3,
			},
		},
	}
	c.statuses.EXPECT().PreviewPromote(
		mock.Anything, orgTestUserID, orgTestID, models.StatusResourceTypePrompt, "in-review",
	).Return(preview, nil).Once()

	rec := serveOrgDefinition(t, c, orgTestUserID, http.MethodGet, orgStatusPromotePreviewPath, "")
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	assert.Contains(t, rec.Body.String(), `"has_name_conflict":true`)
	assert.Contains(t, rec.Body.String(), `"total_resource_count":3`)

	defID := orgDefinitionID
	chosen := "Org Review"
	c.statuses.EXPECT().Promote(mock.Anything, services.PromoteOrganizationStatusParams{
		OrganizationID: orgTestID, UserID: orgTestUserID,
		ResourceType: models.StatusResourceTypePrompt, Slug: "in-review", Name: &chosen,
	}).Return(&services.OrganizationStatusPromotion{
		Status: &services.ManagedStatus{
			CatalogStatus: services.CatalogStatus{
				ID: &defID, Slug: "in-review", Name: "Org Review",
				Source: models.DefinitionSourceOrganization,
			},
			ResourceType: models.StatusResourceTypePrompt,
			UsageCount:   3,
		},
		PromotedTeamsCount:    2,
		AffectedResourceCount: 3,
	}, nil).Once()

	rec = serveOrgDefinition(t, c, orgTestUserID, http.MethodPost, orgStatusPromotePath,
		`{"resource_type":"prompt","slug":"in-review","name":"Org Review"}`)
	require.Equal(t, http.StatusCreated, rec.Code, rec.Body.String())
	assert.Contains(t, rec.Body.String(), `"promoted_teams_count":2`)
	assert.Contains(t, rec.Body.String(), `"affected_resource_count":3`)

	// Omitted optional name is accepted.
	c.statuses.EXPECT().Promote(mock.Anything, services.PromoteOrganizationStatusParams{
		OrganizationID: orgTestID, UserID: orgTestUserID,
		ResourceType: models.StatusResourceTypePrompt, Slug: "in-review", Name: nil,
	}).Return(&services.OrganizationStatusPromotion{
		Status: &services.ManagedStatus{
			CatalogStatus: services.CatalogStatus{
				ID: &defID, Slug: "in-review", Name: "In Review",
				Source: models.DefinitionSourceOrganization,
			},
			ResourceType: models.StatusResourceTypePrompt,
			UsageCount:   1,
		},
		PromotedTeamsCount:    1,
		AffectedResourceCount: 1,
	}, nil).Once()

	rec = serveOrgDefinition(t, c, orgTestUserID, http.MethodPost, orgStatusPromotePath,
		`{"resource_type":"prompt","slug":"in-review"}`)
	require.Equal(t, http.StatusCreated, rec.Code, rec.Body.String())
}

func TestOrganizationDefinitions_PromoteTypeHandlers(t *testing.T) {
	c := newOrgDefinitionsContainer(t)
	preview := &models.PromoteOrganizationDefinitionPreview{
		ResourceType:       "artifacts",
		Slug:               "rfc",
		SuggestedName:      "RFC",
		HasNameConflict:    false,
		DistinctNames:      models.JSONArray[string]{"RFC"},
		TotalResourceCount: 2,
		AffectedTeams: models.JSONArray[models.PromoteDefinitionAffectedTeam]{
			{
				TeamID: promoteTeamID1, TeamName: "Alpha",
				DefinitionID: promoteDefID1, CurrentName: "RFC", ResourceCount: 2,
			},
		},
	}
	c.types.EXPECT().PreviewPromote(
		mock.Anything, orgTestUserID, orgTestID, "artifacts", "rfc",
	).Return(preview, nil).Once()

	rec := serveOrgDefinition(t, c, orgTestUserID, http.MethodGet, orgTypePromotePreviewPath, "")
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	assert.Contains(t, rec.Body.String(), `"suggested_name":"RFC"`)

	c.types.EXPECT().Promote(mock.Anything, services.PromoteOrganizationTypeParams{
		OrganizationID: orgTestID, UserID: orgTestUserID,
		ResourceType: "artifacts", Slug: "rfc", Name: nil,
	}).Return(&services.OrganizationTypePromotion{
		Type: &models.Type{
			ID: orgDefinitionID, OrganizationID: orgTestID,
			ResourceType: "artifacts", Slug: "rfc", Name: "RFC",
		},
		PromotedTeamsCount:    1,
		AffectedResourceCount: 2,
	}, nil).Once()

	rec = serveOrgDefinition(t, c, orgTestUserID, http.MethodPost, orgTypePromotePath,
		`{"resource_type":"artifacts","slug":"rfc"}`)
	require.Equal(t, http.StatusCreated, rec.Code, rec.Body.String())
	assert.Contains(t, rec.Body.String(), `"promoted_teams_count":1`)
	assert.Contains(t, rec.Body.String(), `"affected_resource_count":2`)
}

func TestOrganizationDefinitions_PromoteErrors(t *testing.T) {
	// Unauthenticated and malformed request bodies.
	rec := serveOrgDefinition(t, newOrgDefinitionsContainer(t), "", http.MethodGet, orgStatusPromotePreviewPath, "")
	assert.Equal(t, http.StatusUnauthorized, rec.Code)
	rec = serveOrgDefinition(t, newOrgDefinitionsContainer(t), "", http.MethodPost, orgStatusPromotePath,
		`{"resource_type":"prompt","slug":"in-review"}`)
	assert.Equal(t, http.StatusUnauthorized, rec.Code)
	rec = serveOrgDefinition(t, newOrgDefinitionsContainer(t), orgTestUserID, http.MethodPost, orgStatusPromotePath,
		`{"resource_type":"prompt","slug":"in-review","extra":true}`)
	assert.Equal(t, http.StatusBadRequest, rec.Code)
	rec = serveOrgDefinition(t, newOrgDefinitionsContainer(t), orgTestUserID, http.MethodPost, orgTypePromotePath,
		`{"resource_type":"artifacts"}`)
	assert.Equal(t, http.StatusBadRequest, rec.Code)

	// Missing required query params on both promote-preview endpoints return 400.
	for _, missingQueryURL := range []string{
		orgStatusesURL + "/promote-preview?slug=in-review",
		orgStatusesURL + "/promote-preview?resource_type=prompt",
		orgTypesURL + "/promote-preview?slug=rfc",
		orgTypesURL + "/promote-preview?resource_type=artifacts",
	} {
		rec = serveOrgDefinition(t, newOrgDefinitionsContainer(t), orgTestUserID, http.MethodGet, missingQueryURL, "")
		assert.Equal(t, http.StatusBadRequest, rec.Code, missingQueryURL)
	}

	for name, tt := range map[string]struct {
		err    error
		status int
	}{
		"forbidden":      {services.ErrPermissionDenied, http.StatusForbidden},
		"not found":      {repositories.ErrTeamStatusNotFound, http.StatusNotFound},
		"already exists": {repositories.ErrTeamStatusExists, http.StatusConflict},
		"name required":  {repositories.ErrDefinitionPromotionNameRequired, http.StatusBadRequest},
		"limit reached":  {services.ErrOrganizationStatusLimitReached, http.StatusBadRequest},
		"internal error": {errors.New("secret-db-detail-999"), http.StatusInternalServerError},
	} {
		t.Run("status promote: "+name, func(t *testing.T) {
			c := newOrgDefinitionsContainer(t)
			c.statuses.EXPECT().Promote(mock.Anything, mock.Anything).Return(nil, tt.err).Once()
			rec := serveOrgDefinition(t, c, orgTestUserID, http.MethodPost, orgStatusPromotePath,
				`{"resource_type":"prompt","slug":"in-review"}`)
			assert.Equal(t, tt.status, rec.Code, rec.Body.String())
			assert.NotContains(t, rec.Body.String(), "secret-db-detail-999")
		})
	}

	for name, tt := range map[string]struct {
		err    error
		status int
	}{
		"not found":      {repositories.ErrTypeNotFound, http.StatusNotFound},
		"already exists": {repositories.ErrTypeAlreadyExists, http.StatusConflict},
		"name required":  {repositories.ErrDefinitionPromotionNameRequired, http.StatusBadRequest},
		"internal error": {errors.New("secret-db-detail-888"), http.StatusInternalServerError},
	} {
		t.Run("type promote: "+name, func(t *testing.T) {
			c := newOrgDefinitionsContainer(t)
			c.types.EXPECT().Promote(mock.Anything, mock.Anything).Return(nil, tt.err).Once()
			rec := serveOrgDefinition(t, c, orgTestUserID, http.MethodPost, orgTypePromotePath,
				`{"resource_type":"artifacts","slug":"rfc"}`)
			assert.Equal(t, tt.status, rec.Code, rec.Body.String())
			assert.NotContains(t, rec.Body.String(), "secret-db-detail-888")
		})
	}
}
