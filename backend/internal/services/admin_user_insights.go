package services

import (
	"time"

	"github.com/vibexp/vibexp/internal/models"
)

// Member insights (#1135): the pivoting and gap-filling behind what an
// organization's administrators see of a member
// (OrganizationMemberAccountService). The repository returns sparse rows;
// everything shaped for the API happens here. The instance-wide reads these
// were written for are gone (#1783).

// pivotUserResourceCounts folds the sparse (type, team, project) rows into
// totals and a team → project tree. Rows arrive ordered by team then project,
// so appending in arrival order preserves that order.
func pivotUserResourceCounts(rows []models.AdminUserResourceCountRow) models.AdminUserInsights {
	insights := models.AdminUserInsights{Teams: make([]models.AdminUserTeamResourceCounts, 0)}
	teamIdx := make(map[string]int)
	projectIdx := make(map[string]int)

	for _, row := range rows {
		ti, ok := teamIdx[row.TeamID]
		if !ok {
			insights.Teams = append(insights.Teams, models.AdminUserTeamResourceCounts{
				TeamID:   row.TeamID,
				TeamName: row.TeamName,
				IsMember: row.IsMember,
				Projects: make([]models.AdminUserProjectResourceCounts, 0),
			})
			ti = len(insights.Teams) - 1
			teamIdx[row.TeamID] = ti
		}
		team := &insights.Teams[ti]

		addResourceCount(&insights.Totals, row.ResourceType, row.Count)
		addResourceCount(&team.Counts, row.ResourceType, row.Count)

		if row.ProjectID == nil {
			continue
		}
		pi, ok := projectIdx[*row.ProjectID]
		if !ok {
			name := ""
			if row.ProjectName != nil {
				name = *row.ProjectName
			}
			team.Projects = append(team.Projects, models.AdminUserProjectResourceCounts{
				ProjectID:   *row.ProjectID,
				ProjectName: name,
			})
			pi = len(team.Projects) - 1
			projectIdx[*row.ProjectID] = pi
		}
		addProjectResourceCount(&team.Projects[pi].Counts, row.ResourceType, row.Count)
	}
	return insights
}

// addResourceCount adds n to the per-type field for resourceType and to Total.
// An unknown type is ignored rather than counted in Total alone, so Total
// always equals the sum of the nine fields.
func addResourceCount(c *models.AdminResourceCounts, resourceType string, n int64) {
	var field *int64
	switch resourceType {
	case models.AdminResourceTypePrompt:
		field = &c.Prompts
	case models.AdminResourceTypeMemory:
		field = &c.Memories
	case models.AdminResourceTypeArtifact:
		field = &c.Artifacts
	case models.AdminResourceTypeBlueprint:
		field = &c.Blueprints
	case models.AdminResourceTypeAgent:
		field = &c.Agents
	case models.AdminResourceTypeFeed:
		field = &c.Feeds
	case models.AdminResourceTypeFeedItem:
		field = &c.FeedItems
	case models.AdminResourceTypeComment:
		field = &c.Comments
	case models.AdminResourceTypeAttachment:
		field = &c.Attachments
	default:
		return
	}
	*field += n
	c.Total += n
}

// addProjectResourceCount adds n to the project-scoped field for resourceType.
func addProjectResourceCount(c *models.AdminProjectResourceCounts, resourceType string, n int64) {
	switch resourceType {
	case models.AdminResourceTypePrompt:
		c.Prompts += n
	case models.AdminResourceTypeMemory:
		c.Memories += n
	case models.AdminResourceTypeArtifact:
		c.Artifacts += n
	case models.AdminResourceTypeBlueprint:
		c.Blueprints += n
	}
}

// fillUserCreation pivots sparse (type, bucket, count) rows into one point per
// bucket, every type present as an explicit 0 when it had no rows.
func fillUserCreation(buckets []time.Time, rows []models.AdminGrowthCount) []models.AdminUserCreationPoint {
	byBucket := make(map[time.Time]*models.AdminUserCreationPoint, len(buckets))
	points := make([]models.AdminUserCreationPoint, len(buckets))
	for i, b := range buckets {
		points[i] = models.AdminUserCreationPoint{Bucket: b}
		byBucket[b] = &points[i]
	}

	for _, row := range rows {
		point, ok := byBucket[row.Bucket.UTC()]
		if !ok {
			// Only possible if the SQL and Go bucketing disagreed; see fillGrowth.
			continue
		}
		if field := userCreationField(point, row.Entity); field != nil {
			*field = row.Count
		}
	}
	return points
}

// userCreationField returns the per-type counter of p for resourceType, or nil
// for an unknown type.
func userCreationField(p *models.AdminUserCreationPoint, resourceType string) *int64 {
	switch resourceType {
	case models.AdminResourceTypePrompt:
		return &p.Prompts
	case models.AdminResourceTypeMemory:
		return &p.Memories
	case models.AdminResourceTypeArtifact:
		return &p.Artifacts
	case models.AdminResourceTypeBlueprint:
		return &p.Blueprints
	case models.AdminResourceTypeAgent:
		return &p.Agents
	case models.AdminResourceTypeFeed:
		return &p.Feeds
	case models.AdminResourceTypeFeedItem:
		return &p.FeedItems
	case models.AdminResourceTypeComment:
		return &p.Comments
	case models.AdminResourceTypeAttachment:
		return &p.Attachments
	default:
		return nil
	}
}
