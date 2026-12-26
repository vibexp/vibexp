package postgres

import (
	"database/sql"

	"github.com/vibexp/vibexp/internal/models"
)

// Member insights (#1135), read by OrganizationMemberInsightsRepository for one
// organization's teams; the instance-wide reads are gone (#1783). Every query
// here is scoped by AUTHORSHIP (the author column of each table: user_id, or
// feeds.created_by_user_id, or feed_items.posted_by_user_id) and never by
// membership, so a former member's resources still count. No query selects a
// title, slug or body column: rows carry ids, types, names of teams/projects
// and timestamps only.
//
// The timestamp-family rules of admin_dashboard.go's header apply: `memories`
// is the one naive (`timestamp without time zone`) table among the nine, and
// feed_items has no created_at at all — its creation time is posted_at.

// adminUserResourceCountsQueryFmt counts a user's authored resources per
// (type, team, project). Only the four types with a NOT NULL project_id are
// attributed to a project; the others use NULL::uuid and count per team only.
// attachments.user_id is nullable (ON DELETE SET NULL), and a NULL author never
// equals $1, so those rows count for nobody.
//
// The single %[1]s narrows the joined teams: organizationTeamJoinFilter, for one
// organization's.
const adminUserResourceCountsQueryFmt = `
SELECT c.resource_type, c.team_id, t.name, (tm.user_id IS NOT NULL) AS is_member,
	c.project_id, p.name, c.n
FROM (
	SELECT 'prompt' AS resource_type, team_id, project_id, COUNT(*) AS n
		FROM prompts WHERE user_id = $1 GROUP BY team_id, project_id
	UNION ALL
	SELECT 'memory', team_id, project_id, COUNT(*)
		FROM memories WHERE user_id = $1 GROUP BY team_id, project_id
	UNION ALL
	SELECT 'artifact', team_id, project_id, COUNT(*)
		FROM artifacts WHERE user_id = $1 GROUP BY team_id, project_id
	UNION ALL
	SELECT 'blueprint', team_id, project_id, COUNT(*)
		FROM blueprints WHERE user_id = $1 GROUP BY team_id, project_id
	UNION ALL
	SELECT 'agent', team_id, NULL::uuid, COUNT(*)
		FROM agents WHERE user_id = $1 GROUP BY team_id
	UNION ALL
	SELECT 'feed', team_id, NULL::uuid, COUNT(*)
		FROM feeds WHERE created_by_user_id = $1 GROUP BY team_id
	UNION ALL
	SELECT 'feed_item', team_id, NULL::uuid, COUNT(*)
		FROM feed_items WHERE posted_by_user_id = $1 GROUP BY team_id
	UNION ALL
	SELECT 'comment', team_id, NULL::uuid, COUNT(*)
		FROM comments WHERE user_id = $1 GROUP BY team_id
	UNION ALL
	SELECT 'attachment', team_id, NULL::uuid, COUNT(*)
		FROM attachments WHERE user_id = $1 GROUP BY team_id
) c
JOIN teams t ON t.id = c.team_id%[1]s
LEFT JOIN projects p ON p.id = c.project_id AND p.team_id = c.team_id
LEFT JOIN team_members tm ON tm.team_id = c.team_id AND tm.user_id = $1
ORDER BY t.name, c.team_id, p.name NULLS FIRST, c.project_id, c.resource_type
`

func scanAdminUserResourceCount(rows *sql.Rows) (models.AdminUserResourceCountRow, error) {
	var c models.AdminUserResourceCountRow
	err := rows.Scan(&c.ResourceType, &c.TeamID, &c.TeamName, &c.IsMember, &c.ProjectID, &c.ProjectName, &c.Count)
	return c, err
}

// adminUserCreationQueryFmt counts a user's newly created resources per type per
// bucket. It follows adminGrowthQueryFmt: range predicates stay on the raw
// column of each branch and only the bucket expression is normalized. `$2`/`$3`
// bound the eight aware branches; the naive `memories` branch gets its own
// `$4`/`$5`, bound to the same instants in UTC, because a placeholder shared
// with a timestamptz column would be inferred as timestamptz and the
// `::timestamp` cast would then convert in the session timezone.
//
// %[1]s is the date_trunc unit from adminTruncUnit's allowlist. %[2]s narrows
// every branch to one organization's teams.
const adminUserCreationQueryFmt = `
SELECT resource_type, bucket, COUNT(*) AS count FROM (
	SELECT 'prompt' AS resource_type, date_trunc('%[1]s', created_at AT TIME ZONE 'UTC') AS bucket
		FROM prompts WHERE user_id = $1 AND created_at >= $2 AND created_at < $3%[2]s
	UNION ALL
	SELECT 'memory', date_trunc('%[1]s', created_at)
		FROM memories WHERE user_id = $1 AND created_at >= $4::timestamp AND created_at < $5::timestamp%[2]s
	UNION ALL
	SELECT 'artifact', date_trunc('%[1]s', created_at AT TIME ZONE 'UTC')
		FROM artifacts WHERE user_id = $1 AND created_at >= $2 AND created_at < $3%[2]s
	UNION ALL
	SELECT 'blueprint', date_trunc('%[1]s', created_at AT TIME ZONE 'UTC')
		FROM blueprints WHERE user_id = $1 AND created_at >= $2 AND created_at < $3%[2]s
	UNION ALL
	SELECT 'agent', date_trunc('%[1]s', created_at AT TIME ZONE 'UTC')
		FROM agents WHERE user_id = $1 AND created_at >= $2 AND created_at < $3%[2]s
	UNION ALL
	SELECT 'feed', date_trunc('%[1]s', created_at AT TIME ZONE 'UTC')
		FROM feeds WHERE created_by_user_id = $1 AND created_at >= $2 AND created_at < $3%[2]s
	UNION ALL
	SELECT 'feed_item', date_trunc('%[1]s', posted_at AT TIME ZONE 'UTC')
		FROM feed_items WHERE posted_by_user_id = $1 AND posted_at >= $2 AND posted_at < $3%[2]s
	UNION ALL
	SELECT 'comment', date_trunc('%[1]s', created_at AT TIME ZONE 'UTC')
		FROM comments WHERE user_id = $1 AND created_at >= $2 AND created_at < $3%[2]s
	UNION ALL
	SELECT 'attachment', date_trunc('%[1]s', created_at AT TIME ZONE 'UTC')
		FROM attachments WHERE user_id = $1 AND created_at >= $2 AND created_at < $3%[2]s
) g
GROUP BY resource_type, bucket
ORDER BY bucket, resource_type
`

// Per-user resource access (#1136). The query is keyed on
// resource_access_events.user_id with no membership check, and leads with the
// (user_id, created_at) predicate that idx_rae_user_created (migration
// 019_consolidated) serves. It selects no title, slug or body column.
// resource_access_events.created_at is the AWARE family.

// adminUserAccessBySourceQueryFmt is adminAccessBySourceQueryFmt scoped to one
// user. %[1]s is the date_trunc unit from adminTruncUnit's allowlist. %[2]s
// narrows the teams to one organization's.
const adminUserAccessBySourceQueryFmt = `
SELECT date_trunc('%[1]s', created_at AT TIME ZONE 'UTC') AS bucket, source, COUNT(*) AS count
FROM resource_access_events
WHERE user_id = $1 AND created_at >= $2 AND created_at < $3%[2]s
GROUP BY bucket, source
ORDER BY bucket, source
`
