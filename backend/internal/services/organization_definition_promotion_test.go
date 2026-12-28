package services

import (
	"context"
	"log/slog"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/vibexp/vibexp/internal/models"
	"github.com/vibexp/vibexp/internal/repositories"
	"github.com/vibexp/vibexp/internal/repositories/mocks"
)

func TestOrganizationStatusService_PromoteAndPreview(t *testing.T) {
	ctx := context.Background()

	t.Run("member is refused on preview and promote", func(t *testing.T) {
		repo := mocks.NewMockOrganizationStatusRepository(t)
		events := &auditEvents{}
		svc := NewOrganizationStatusService(
			repo, organizationAuthorizer(t, models.OrganizationRoleMember), events, slog.New(slog.DiscardHandler),
		)

		_, err := svc.PreviewPromote(ctx, testAuthzUserID, testAuthzOrgID, models.StatusResourceTypePrompt, "in-review")
		require.ErrorIs(t, err, ErrPermissionDenied)
		_, err = svc.Promote(ctx, PromoteOrganizationStatusParams{
			OrganizationID: testAuthzOrgID, UserID: testAuthzUserID,
			ResourceType: models.StatusResourceTypePrompt, Slug: "in-review",
		})
		require.ErrorIs(t, err, ErrPermissionDenied)
		assert.Empty(t, events.got)
	})

	t.Run("validation rejects unsupported resource_type, bad/reserved slug, and blank explicit name", func(t *testing.T) {
		repo := mocks.NewMockOrganizationStatusRepository(t)
		svc := NewOrganizationStatusService(
			repo, organizationAuthorizer(t, models.OrganizationRoleAdmin), &auditEvents{}, slog.New(slog.DiscardHandler),
		)

		_, err := svc.PreviewPromote(ctx, testAuthzUserID, testAuthzOrgID, "unknown", "in-review")
		require.ErrorIs(t, err, ErrStatusResourceTypeUnsupported)
		_, err = svc.PreviewPromote(ctx, testAuthzUserID, testAuthzOrgID, models.StatusResourceTypePrompt, "BAD SLUG")
		require.ErrorIs(t, err, ErrStatusSlugInvalid)
		_, err = svc.PreviewPromote(ctx, testAuthzUserID, testAuthzOrgID, models.StatusResourceTypePrompt, "draft")
		require.ErrorIs(t, err, ErrStatusReserved)

		blank := "   "
		_, err = svc.Promote(ctx, PromoteOrganizationStatusParams{
			OrganizationID: testAuthzOrgID, UserID: testAuthzUserID,
			ResourceType: models.StatusResourceTypePrompt, Slug: "in-review", Name: &blank,
		})
		require.ErrorIs(t, err, ErrStatusNameRequired)
	})

	t.Run("preview returns repo preview and maps org not found", func(t *testing.T) {
		repo := mocks.NewMockOrganizationStatusRepository(t)
		svc := NewOrganizationStatusService(
			repo, organizationAuthorizer(t, models.OrganizationRoleAdmin), &auditEvents{}, slog.New(slog.DiscardHandler),
		)
		want := &models.PromoteOrganizationDefinitionPreview{
			ResourceType:       models.StatusResourceTypePrompt,
			Slug:               "in-review",
			SuggestedName:      "In Review",
			HasNameConflict:    true,
			DistinctNames:      models.JSONArray[string]{"In Review", "Needs Review"},
			TotalResourceCount: 4,
			AffectedTeams: models.JSONArray[models.PromoteDefinitionAffectedTeam]{
				{TeamID: "t1", TeamName: "Alpha", DefinitionID: "d1", CurrentName: "In Review", ResourceCount: 3},
				{TeamID: "t2", TeamName: "Beta", DefinitionID: "d2", CurrentName: "Needs Review", ResourceCount: 1},
			},
		}
		repo.EXPECT().PreviewPromote(mock.Anything, testAuthzOrgID, models.StatusResourceTypePrompt, "in-review").
			Return(want, nil).Once()

		got, err := svc.PreviewPromote(ctx, testAuthzUserID, testAuthzOrgID, models.StatusResourceTypePrompt, "in-review")
		require.NoError(t, err)
		assert.Equal(t, want, got)

		repo.EXPECT().PreviewPromote(mock.Anything, testAuthzOrgID, models.StatusResourceTypePrompt, "missing").
			Return(nil, repositories.ErrOrganizationNotFound).Once()
		_, err = svc.PreviewPromote(ctx, testAuthzUserID, testAuthzOrgID, models.StatusResourceTypePrompt, "missing")
		require.ErrorIs(t, err, ErrOrganizationNotFound)
	})

	t.Run("promote audits promotion and maps limit error", func(t *testing.T) {
		repo := mocks.NewMockOrganizationStatusRepository(t)
		events := &auditEvents{}
		svc := NewOrganizationStatusService(
			repo, organizationAuthorizer(t, models.OrganizationRoleOwner), events, slog.New(slog.DiscardHandler),
		)
		chosen := "  Org Review  "
		repo.EXPECT().Promote(mock.Anything, mock.MatchedBy(func(s *models.TeamStatus) bool {
			return s.OrganizationID == testAuthzOrgID && s.ResourceType == models.StatusResourceTypePrompt &&
				s.Slug == "in-review" && s.Name == "Org Review"
		}), MaxCustomStatusesPerResourceType).Return(&models.OrganizationStatusPromotionResult{
			Status: &models.TeamStatus{
				ID: "org-status-1", OrganizationID: testAuthzOrgID,
				ResourceType: models.StatusResourceTypePrompt, Slug: "in-review", Name: "Org Review",
			},
			PromotedTeamsCount:    2,
			PromotedTeamIDs:       []string{"t1", "t2"},
			PromotedTeamNames:     []string{"Alpha", "Beta"},
			AffectedResourceCount: 5,
		}, nil).Once()

		res, err := svc.Promote(ctx, PromoteOrganizationStatusParams{
			OrganizationID: testAuthzOrgID, UserID: testAuthzUserID,
			ResourceType: models.StatusResourceTypePrompt, Slug: "in-review", Name: &chosen,
		})
		require.NoError(t, err)
		assert.Equal(t, 2, res.PromotedTeamsCount)
		assert.Equal(t, 5, res.AffectedResourceCount)
		assert.Equal(t, 5, res.Status.UsageCount)
		assert.Equal(t, "Org Review", res.Status.Name)

		event := events.only(t)
		assert.Equal(t, models.AuditOpOrganizationSettingsUpdated, event.Operation)
		assert.Equal(t, teamSettingsActionPromote, event.Metadata["action"])
		assert.Equal(t, teamSettingsSurfaceCustomStatuses, event.Metadata["surface"])
		assert.Equal(t, 2, event.Metadata[teamSettingsMetaPromotedTeamsCount])
		assert.Equal(t, []string{"t1", "t2"}, event.Metadata[teamSettingsMetaPromotedTeamIDs])
		assert.Equal(t, []string{"Alpha", "Beta"}, event.Metadata[teamSettingsMetaPromotedTeamNames])
		assert.Equal(t, 5, event.Metadata[teamSettingsMetaAffectedResourceCount])

		events.got = nil
		repo.EXPECT().Promote(mock.Anything, mock.Anything, MaxCustomStatusesPerResourceType).
			Return(nil, repositories.ErrTeamStatusLimitReached).Once()
		_, err = svc.Promote(ctx, PromoteOrganizationStatusParams{
			OrganizationID: testAuthzOrgID, UserID: testAuthzUserID,
			ResourceType: models.StatusResourceTypePrompt, Slug: "another-slug",
		})
		require.ErrorIs(t, err, ErrOrganizationStatusLimitReached)
		assert.Empty(t, events.got)
	})
}

func TestOrganizationTypeService_PromoteAndPreview(t *testing.T) {
	ctx := context.Background()

	t.Run("member is refused and bad inputs rejected", func(t *testing.T) {
		memberSvc := NewOrganizationTypeService(
			mocks.NewMockOrganizationTypeRepository(t),
			organizationAuthorizer(t, models.OrganizationRoleMember), &auditEvents{},
		)
		_, err := memberSvc.PreviewPromote(ctx, testAuthzUserID, testAuthzOrgID, "artifacts", "rfc")
		require.ErrorIs(t, err, ErrPermissionDenied)
		_, err = memberSvc.Promote(ctx, PromoteOrganizationTypeParams{
			OrganizationID: testAuthzOrgID, UserID: testAuthzUserID, ResourceType: "artifacts", Slug: "rfc",
		})
		require.ErrorIs(t, err, ErrPermissionDenied)

		adminSvc := NewOrganizationTypeService(
			mocks.NewMockOrganizationTypeRepository(t),
			organizationAuthorizer(t, models.OrganizationRoleAdmin), &auditEvents{},
		)
		_, err = adminSvc.PreviewPromote(ctx, testAuthzUserID, testAuthzOrgID, "prompts", "rfc")
		require.ErrorIs(t, err, ErrTypeResourceTypeUnsupported)
		_, err = adminSvc.PreviewPromote(ctx, testAuthzUserID, testAuthzOrgID, "artifacts", "NOT VALID")
		require.ErrorIs(t, err, ErrTypeSlugInvalid)
		empty := ""
		_, err = adminSvc.Promote(ctx, PromoteOrganizationTypeParams{
			OrganizationID: testAuthzOrgID, UserID: testAuthzUserID,
			ResourceType: "artifacts", Slug: "rfc", Name: &empty,
		})
		require.ErrorIs(t, err, ErrTypeNameRequired)
	})

	t.Run("preview and promote succeed and write audit event", func(t *testing.T) {
		repo := mocks.NewMockOrganizationTypeRepository(t)
		events := &auditEvents{}
		svc := NewOrganizationTypeService(
			repo, organizationAuthorizer(t, models.OrganizationRoleAdmin), events,
		)
		preview := &models.PromoteOrganizationDefinitionPreview{
			ResourceType:       "artifacts",
			Slug:               "rfc",
			SuggestedName:      "RFC",
			HasNameConflict:    false,
			DistinctNames:      models.JSONArray[string]{"RFC"},
			TotalResourceCount: 2,
			AffectedTeams: models.JSONArray[models.PromoteDefinitionAffectedTeam]{
				{TeamID: "t1", TeamName: "Alpha", DefinitionID: "d1", CurrentName: "RFC", ResourceCount: 2},
			},
		}
		repo.EXPECT().PreviewPromote(mock.Anything, testAuthzOrgID, "artifacts", "rfc").Return(preview, nil).Once()
		got, err := svc.PreviewPromote(ctx, testAuthzUserID, testAuthzOrgID, "artifacts", "rfc")
		require.NoError(t, err)
		assert.Equal(t, preview, got)

		repo.EXPECT().Promote(mock.Anything, mock.MatchedBy(func(item *models.Type) bool {
			return item.OrganizationID == testAuthzOrgID && item.ResourceType == "artifacts" &&
				item.Slug == "rfc" && item.Name == ""
		})).Return(&models.OrganizationTypePromotionResult{
			Type: &models.Type{
				ID: "org-type-1", OrganizationID: testAuthzOrgID,
				ResourceType: "artifacts", Slug: "rfc", Name: "RFC",
			},
			PromotedTeamsCount:    1,
			PromotedTeamIDs:       []string{"t1"},
			PromotedTeamNames:     []string{"Alpha"},
			AffectedResourceCount: 2,
		}, nil).Once()

		res, err := svc.Promote(ctx, PromoteOrganizationTypeParams{
			OrganizationID: testAuthzOrgID, UserID: testAuthzUserID, ResourceType: "artifacts", Slug: "rfc",
		})
		require.NoError(t, err)
		assert.Equal(t, 1, res.PromotedTeamsCount)
		assert.Equal(t, 2, res.AffectedResourceCount)
		assert.Equal(t, "RFC", res.Type.Name)

		event := events.only(t)
		assert.Equal(t, models.AuditOpOrganizationSettingsUpdated, event.Operation)
		assert.Equal(t, teamSettingsActionPromote, event.Metadata["action"])
		assert.Equal(t, teamSettingsSurfaceCustomTypes, event.Metadata["surface"])
		assert.Equal(t, "org-type-1", event.Metadata[teamSettingsMetaTypeID])
		assert.Equal(t, "rfc", event.Metadata[teamSettingsMetaTypeSlug])
		assert.Equal(t, 1, event.Metadata[teamSettingsMetaPromotedTeamsCount])
		assert.Equal(t, 2, event.Metadata[teamSettingsMetaAffectedResourceCount])
	})
}
