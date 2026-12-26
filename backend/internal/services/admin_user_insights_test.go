package services

import (
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/vibexp/vibexp/internal/models"
)

func TestPivotUserResourceCounts_TotalsTeamsAndProjects(t *testing.T) {
	teamA, teamB := uuid.NewString(), uuid.NewString()
	projA1, projA2 := uuid.NewString(), uuid.NewString()

	got := pivotUserResourceCounts([]models.AdminUserResourceCountRow{
		{ResourceType: models.AdminResourceTypeAgent, TeamID: teamA, TeamName: "Alpha", IsMember: true, Count: 1},
		{ResourceType: models.AdminResourceTypeComment, TeamID: teamA, TeamName: "Alpha", IsMember: true, Count: 4},
		{
			ResourceType: models.AdminResourceTypePrompt, TeamID: teamA, TeamName: "Alpha", IsMember: true,
			ProjectID: &projA1, ProjectName: strPtr("One"), Count: 3,
		},
		{
			ResourceType: models.AdminResourceTypeMemory, TeamID: teamA, TeamName: "Alpha", IsMember: true,
			ProjectID: &projA1, ProjectName: strPtr("One"), Count: 2,
		},
		{
			ResourceType: models.AdminResourceTypeBlueprint, TeamID: teamA, TeamName: "Alpha", IsMember: true,
			ProjectID: &projA2, ProjectName: nil, Count: 1,
		},
		{ResourceType: models.AdminResourceTypeFeedItem, TeamID: teamB, TeamName: "Beta", Count: 5},
		{
			ResourceType: models.AdminResourceTypeArtifact, TeamID: teamB, TeamName: "Beta",
			ProjectID: strPtr(uuid.NewString()), ProjectName: strPtr("Two"), Count: 6,
		},
		{ResourceType: models.AdminResourceTypeFeed, TeamID: teamB, TeamName: "Beta", Count: 1},
		{ResourceType: models.AdminResourceTypeAttachment, TeamID: teamB, TeamName: "Beta", Count: 2},
		{ResourceType: "unknown", TeamID: teamB, TeamName: "Beta", Count: 99},
	})

	assert.Equal(t, models.AdminResourceCounts{
		Prompts: 3, Memories: 2, Artifacts: 6, Blueprints: 1, Agents: 1,
		Feeds: 1, FeedItems: 5, Comments: 4, Attachments: 2, Total: 25,
	}, got.Totals, "an unknown type must not leak into Total")

	require.Len(t, got.Teams, 2)
	alpha, beta := got.Teams[0], got.Teams[1]
	assert.Equal(t, "Alpha", alpha.TeamName)
	assert.True(t, alpha.IsMember)
	assert.Equal(t, int64(11), alpha.Counts.Total)
	assert.False(t, beta.IsMember)
	assert.Equal(t, int64(14), beta.Counts.Total)
	assert.Equal(t, got.Totals.Total, alpha.Counts.Total+beta.Counts.Total)

	require.Len(t, alpha.Projects, 2)
	assert.Equal(t, models.AdminUserProjectResourceCounts{
		ProjectID: projA1, ProjectName: "One",
		Counts: models.AdminProjectResourceCounts{Prompts: 3, Memories: 2},
	}, alpha.Projects[0])
	assert.Equal(t, "", alpha.Projects[1].ProjectName, "a missing project name degrades to empty")
	assert.Equal(t, int64(1), alpha.Projects[1].Counts.Blueprints)
	require.Len(t, beta.Projects, 1)
	assert.Equal(t, int64(6), beta.Projects[0].Counts.Artifacts)
}

func TestPivotUserResourceCounts_NoResourcesHasEmptyTeams(t *testing.T) {
	got := pivotUserResourceCounts(nil)

	require.NotNil(t, got.Teams)
	assert.Empty(t, got.Teams)
}

func TestFillUserCreation_GapFillsEveryTypeAndBucket(t *testing.T) {
	jul, aug, sep := time.Date(2026, 7, 1, 0, 0, 0, 0, time.UTC),
		time.Date(2026, 8, 1, 0, 0, 0, 0, time.UTC), time.Date(2026, 9, 1, 0, 0, 0, 0, time.UTC)

	series := fillUserCreation([]time.Time{jul, aug, sep}, []models.AdminGrowthCount{
		{Entity: models.AdminResourceTypePrompt, Bucket: jul, Count: 2},
		{Entity: models.AdminResourceTypeMemory, Bucket: jul, Count: 1},
		{Entity: models.AdminResourceTypeArtifact, Bucket: sep, Count: 3},
		{Entity: models.AdminResourceTypeBlueprint, Bucket: sep, Count: 4},
		{Entity: models.AdminResourceTypeAgent, Bucket: sep, Count: 5},
		{Entity: models.AdminResourceTypeFeed, Bucket: sep, Count: 6},
		{Entity: models.AdminResourceTypeFeedItem, Bucket: sep, Count: 7},
		{Entity: models.AdminResourceTypeComment, Bucket: sep, Count: 8},
		{Entity: models.AdminResourceTypeAttachment, Bucket: sep, Count: 9},
		// A bucket outside the range is dropped, not appended.
		{Entity: models.AdminResourceTypePrompt, Bucket: time.Date(2025, 1, 1, 0, 0, 0, 0, time.UTC), Count: 1},
		{Entity: "unknown", Bucket: jul, Count: 99},
	})

	require.Len(t, series, 3)
	assert.Equal(t, models.AdminUserCreationPoint{Bucket: jul, Prompts: 2, Memories: 1}, series[0])
	assert.Equal(t, models.AdminUserCreationPoint{Bucket: aug}, series[1], "an empty bucket is all zeros")
	assert.Equal(t, models.AdminUserCreationPoint{
		Bucket: sep, Artifacts: 3, Blueprints: 4, Agents: 5, Feeds: 6, FeedItems: 7, Comments: 8, Attachments: 9,
	}, series[2])
}
