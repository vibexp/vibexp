package services

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/vibexp/vibexp/internal/contextkeys"
	"github.com/vibexp/vibexp/internal/logging/logtest"
	"github.com/vibexp/vibexp/internal/models"
	"github.com/vibexp/vibexp/internal/repositories/mocks"
)

const (
	relSharedTargetTeamID = "shared-team-2"
	relSharedTargetProjID = "shared-project-2"
	relCredOrgID          = "org-1"
)

type stubTeamAccessResolver map[string]TeamAccess

func (s stubTeamAccessResolver) ResolveTeamAccess(
	_ context.Context, _, teamID string,
) (TeamAccess, error) {
	return s[teamID], nil
}

func TestRelationService_Create_CrossTeamSharedTarget(t *testing.T) {
	t.Run("links to a resource in an actively shared team without same-project constraint", func(t *testing.T) {
		repo := mocks.NewMockRelationRepository(t)
		shares := mocks.NewMockTeamShareRepository(t)
		logger, _ := logtest.New()

		orgID := relCredOrgID
		ctx := contextkeys.WithCredentialOrganization(context.Background(), orgID)
		shares.EXPECT().ListSharedSourceTeamIDs(mock.Anything, relTeamID, &orgID).
			Return([]string{relSharedTargetTeamID}, nil).Once()
		repo.EXPECT().ResourceProjectID(mock.Anything, relTeamID, models.RelationResourceTypeArtifact, relFromID).
			Return(relProject, true, nil).Once()
		repo.EXPECT().ResourceProjectID(mock.Anything, relSharedTargetTeamID, models.RelationResourceTypeBlueprint, relToID).
			Return(relSharedTargetProjID, true, nil).Once()
		targetID := relSharedTargetTeamID
		repo.EXPECT().Create(mock.Anything, mock.MatchedBy(func(rel *models.Relation) bool {
			return rel.TeamID == relTeamID &&
				rel.ProjectID == relProject &&
				rel.TargetTeamID != nil && *rel.TargetTeamID == relSharedTargetTeamID &&
				rel.FromID == relFromID && rel.ToID == relToID
		})).Return(&models.Relation{
			ID: relRelationID, TeamID: relTeamID, ProjectID: relProject,
			FromType: models.RelationResourceTypeArtifact, FromID: relFromID,
			ToType: models.RelationResourceTypeBlueprint, ToID: relToID,
			TargetTeamID: &targetID,
			RelationType: models.RelationTypeGovernedBy, Origin: models.RelationOriginHuman,
			Status: models.RelationStatusConfirmed,
		}, true, nil).Once()

		svc := NewRelationService(repo, nil, allowAllAuthz{}, logger, WithRelationTeamShares(shares))
		req := validRelationReq()
		req.TargetTeamID = relSharedTargetTeamID

		got, created, err := svc.Create(ctx, relCaller, relTeamID, req)
		require.NoError(t, err)
		assert.True(t, created)
		require.NotNil(t, got.TargetTeamID)
		assert.Equal(t, relSharedTargetTeamID, *got.TargetTeamID)
		assert.Equal(t, relTeamID, got.TeamID)
		assert.Equal(t, relProject, got.ProjectID)
	})

	t.Run("target_team_id equal to linking team stays on same-team path", func(t *testing.T) {
		repo := mocks.NewMockRelationRepository(t)
		shares := mocks.NewMockTeamShareRepository(t)
		logger, _ := logtest.New()

		repo.EXPECT().ResourceProjectID(mock.Anything, relTeamID, models.RelationResourceTypeArtifact, relFromID).
			Return(relProject, true, nil).Once()
		repo.EXPECT().ResourceProjectID(mock.Anything, relTeamID, models.RelationResourceTypeBlueprint, relToID).
			Return(relProject, true, nil).Once()
		repo.EXPECT().Create(mock.Anything, mock.MatchedBy(func(rel *models.Relation) bool {
			return rel.TargetTeamID == nil
		})).Return(&models.Relation{ID: relRelationID}, true, nil).Once()

		svc := NewRelationService(repo, nil, allowAllAuthz{}, logger, WithRelationTeamShares(shares))
		req := validRelationReq()
		req.TargetTeamID = relTeamID

		_, created, err := svc.Create(context.Background(), relCaller, relTeamID, req)
		require.NoError(t, err)
		assert.True(t, created)
		shares.AssertNotCalled(t, "ListSharedSourceTeamIDs", mock.Anything, mock.Anything, mock.Anything)
	})

	t.Run("rejects target team that is not shared with linking team", func(t *testing.T) {
		repo := mocks.NewMockRelationRepository(t)
		shares := mocks.NewMockTeamShareRepository(t)
		logger, _ := logtest.New()

		shares.EXPECT().ListSharedSourceTeamIDs(mock.Anything, relTeamID, (*string)(nil)).
			Return([]string{"some-other-shared-team"}, nil).Once()

		svc := NewRelationService(repo, nil, allowAllAuthz{}, logger, WithRelationTeamShares(shares))
		req := validRelationReq()
		req.TargetTeamID = relSharedTargetTeamID

		_, _, err := svc.Create(context.Background(), relCaller, relTeamID, req)
		assert.ErrorIs(t, err, ErrRelationTargetTeamNotShared)
		repo.AssertNotCalled(t, "ResourceProjectID", mock.Anything, mock.Anything, mock.Anything, mock.Anything)
		repo.AssertNotCalled(t, "Create", mock.Anything, mock.Anything)
	})

	t.Run("fails closed when teamShares is unwired", func(t *testing.T) {
		repo := mocks.NewMockRelationRepository(t)
		logger, _ := logtest.New()

		svc := NewRelationService(repo, nil, allowAllAuthz{}, logger)
		req := validRelationReq()
		req.TargetTeamID = relSharedTargetTeamID

		_, _, err := svc.Create(context.Background(), relCaller, relTeamID, req)
		assert.ErrorIs(t, err, ErrRelationTargetTeamNotShared)
		repo.AssertNotCalled(t, "Create", mock.Anything, mock.Anything)
	})

	t.Run("rejects missing target resource in shared team", func(t *testing.T) {
		repo := mocks.NewMockRelationRepository(t)
		shares := mocks.NewMockTeamShareRepository(t)
		logger, _ := logtest.New()

		shares.EXPECT().ListSharedSourceTeamIDs(mock.Anything, relTeamID, (*string)(nil)).
			Return([]string{relSharedTargetTeamID}, nil).Once()
		repo.EXPECT().ResourceProjectID(mock.Anything, relTeamID, models.RelationResourceTypeArtifact, relFromID).
			Return(relProject, true, nil).Once()
		repo.EXPECT().ResourceProjectID(mock.Anything, relSharedTargetTeamID, models.RelationResourceTypeBlueprint, relToID).
			Return("", false, nil).Once()

		svc := NewRelationService(repo, nil, allowAllAuthz{}, logger, WithRelationTeamShares(shares))
		req := validRelationReq()
		req.TargetTeamID = relSharedTargetTeamID

		_, _, err := svc.Create(context.Background(), relCaller, relTeamID, req)
		assert.ErrorIs(t, err, ErrRelationResourceNotFound)
		repo.AssertNotCalled(t, "Create", mock.Anything, mock.Anything)
	})
}

func TestRelationService_ListByResource_RedactsTransitiveCrossTeamTargetsForShareReader(t *testing.T) {
	const teamB = "shared-team-b"
	const teamC = "shared-team-c"

	repo := mocks.NewMockRelationRepository(t)
	logger, _ := logtest.New()

	teamBID := teamB
	teamCID := teamC
	projB := "proj-b"
	slugB := "secret-bp"
	nameB := "Secret Team B"
	projC := "proj-c"
	slugC := "visible-bp"
	nameC := "Visible Team C"

	repo.EXPECT().ListByResource(mock.Anything, relTeamID, models.RelationResourceTypeArtifact, relFromID, 1, 20).
		Return([]models.RelatedResource{
			{
				RelationID: "r1", RelationType: models.RelationTypeGovernedBy, Direction: models.RelationDirectionOutgoing,
				Origin: models.RelationOriginHuman, Status: models.RelationStatusConfirmed,
				ResourceType: models.RelationResourceTypeBlueprint, ResourceID: "bp-b",
				Title: "Secret Standards", ProjectID: &projB, Slug: &slugB,
				TargetTeamID: &teamBID, TargetTeamName: &nameB,
			},
			{
				RelationID: "r2", RelationType: models.RelationTypeGovernedBy, Direction: models.RelationDirectionOutgoing,
				Origin: models.RelationOriginHuman, Status: models.RelationStatusConfirmed,
				ResourceType: models.RelationResourceTypeBlueprint, ResourceID: "bp-c",
				Title: "Visible Standards", ProjectID: &projC, Slug: &slugC,
				TargetTeamID: &teamCID, TargetTeamName: &nameC,
			},
		}, 2, nil).Once()

	// Caller is a share reader of relTeamID and of teamC, but NOT of teamB.
	resolver := stubTeamAccessResolver{
		relTeamID: {Level: TeamAccessShared},
		teamB:     {Level: TeamAccessNone},
		teamC:     {Level: TeamAccessShared},
	}

	svc := NewRelationService(repo, nil, allowAllAuthz{}, logger, WithRelationTeamAccess(resolver))
	resp, err := svc.ListByResource(context.Background(), relCaller, relTeamID, models.RelationResourceTypeArtifact, relFromID, 1, 20)
	require.NoError(t, err)
	require.Len(t, resp.Related, 2)

	// teamB is redacted to unavailable with no title/link/team name exposed.
	assert.True(t, resp.Related[0].Unavailable)
	assert.Empty(t, resp.Related[0].Title)
	assert.Nil(t, resp.Related[0].ProjectID)
	assert.Nil(t, resp.Related[0].Slug)
	assert.Nil(t, resp.Related[0].TargetTeamID)
	assert.Nil(t, resp.Related[0].TargetTeamName)

	// teamC remains visible because caller has direct read access to teamC.
	assert.False(t, resp.Related[1].Unavailable)
	assert.Equal(t, "Visible Standards", resp.Related[1].Title)
	require.NotNil(t, resp.Related[1].TargetTeamName)
	assert.Equal(t, nameC, *resp.Related[1].TargetTeamName)
}

func TestRelationService_ListSharedTargetTeams(t *testing.T) {
	t.Run("returns shared teams for a team member", func(t *testing.T) {
		repo := mocks.NewMockRelationRepository(t)
		shares := mocks.NewMockTeamShareRepository(t)
		logger, _ := logtest.New()

		orgID := relCredOrgID
		ctx := contextkeys.WithCredentialOrganization(context.Background(), orgID)
		want := []models.SharedTeamRef{{ID: relSharedTargetTeamID, Name: "Platform", Slug: "platform"}}
		shares.EXPECT().ListSharedSourceTeams(mock.Anything, relTeamID, &orgID).Return(want, nil).Once()

		svc := NewRelationService(repo, nil, allowAllAuthz{}, logger, WithRelationTeamShares(shares))
		got, err := svc.ListSharedTargetTeams(ctx, relCaller, relTeamID)
		require.NoError(t, err)
		assert.Equal(t, want, got)
	})

	t.Run("denies callers without resource.create permission", func(t *testing.T) {
		repo := mocks.NewMockRelationRepository(t)
		shares := mocks.NewMockTeamShareRepository(t)
		logger, _ := logtest.New()

		svc := NewRelationService(repo, nil, authzForRole(t, ""), logger, WithRelationTeamShares(shares))
		_, err := svc.ListSharedTargetTeams(context.Background(), relCaller, relTeamID)
		assert.ErrorIs(t, err, ErrPermissionDenied)
		shares.AssertNotCalled(t, "ListSharedSourceTeams", mock.Anything, mock.Anything, mock.Anything)
	})
}
