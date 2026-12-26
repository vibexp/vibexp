package models

import "time"

// InstanceCounts holds instance-wide totals for the top-level entities, as
// surfaced by the admin stats endpoint (GET /api/v1/admin/stats). These are
// unscoped COUNT(*) totals across all users/teams, distinct from the
// user-scoped counts used elsewhere.
type InstanceCounts struct {
	Users     int64
	Teams     int64
	Prompts   int64
	Artifacts int64
	Memories  int64
}

// LocalSignInMethod is how AdminUserSignIn.Methods names a password. It is
// the value password sign-in reports as its provider elsewhere
// (services.LocalSignInProvider).
const LocalSignInMethod = "password" // gitleaks:allow (a method name, not a credential)

// AdminUserSignIn is an account's sign-in state as an instance admin sees it
// (#1436): which methods it has, and whether it can be used at all yet.
type AdminUserSignIn struct {
	// Methods are the account's sign-in methods: "password" when it has a
	// password (disabled or not), and each identity provider it is linked to,
	// sorted. Internal bookkeeping identities (the dev login, the legacy Google
	// alias) are not listed.
	Methods []string
	// HasPassword is whether the account has a password.
	HasPassword bool
	// PasswordDisabled is whether an administrator disabled that password.
	PasswordDisabled bool
	// PendingSetup is whether the account has no way in yet: no password and
	// no linked identity of any kind. Derived, not a status. Always false for
	// a retired (deleted) account, which has neither but is not waiting to be
	// set up (#1831).
	PendingSetup bool
}

// AdminResourceCounts counts resources per type, plus their sum: those a user
// authored on a user row (#1133), those in the team on a team row (#1138).
type AdminResourceCounts struct {
	Prompts     int64
	Memories    int64
	Artifacts   int64
	Blueprints  int64
	Agents      int64
	Feeds       int64
	FeedItems   int64
	Comments    int64
	Attachments int64
	Total       int64
}

// AdminUserOrganization is an organization an account is an active member of,
// as an instance admin sees it: by name, without the account's role in it or
// anything the organization holds (#1783).
type AdminUserOrganization struct {
	ID   string
	Name string
}

// AdminUserDetail is an account as an instance admin sees it
// (GET /api/v1/admin/users/{id}, POST /api/v1/admin/users/lookup): identity
// fields, sign-in state and the organizations it belongs to. It names no team,
// no project and no other member of those organizations.
type AdminUserDetail struct {
	ID          string
	Email       string
	Name        string
	IDPProvider *string
	Status      string
	CreatedAt   time.Time
	// EmailVerifiedAt is users.email_verified_at: root admin power, and with it
	// the protection from suspension and deletion, needs it set (#1467).
	EmailVerifiedAt *time.Time
	// Organizations are the organizations of the account's active memberships,
	// by name; never nil.
	Organizations []AdminUserOrganization
	// SignIn is how the user can sign in (#1436).
	SignIn AdminUserSignIn
}

// AdminTeamOwner is the owning user of a team, as shown in the admin team views.
type AdminTeamOwner struct {
	ID    string
	Email string
	Name  string
}

// AdminExtendedCounts holds instance-wide totals for every top-level entity, as
// surfaced by the admin dashboard overview (GET /api/v1/admin/dashboard/overview).
// It is a superset of InstanceCounts, which stays as-is so the legacy
// /admin/stats endpoint keeps its shape.
type AdminExtendedCounts struct {
	Users      int64
	Teams      int64
	Projects   int64
	Prompts    int64
	Artifacts  int64
	Memories   int64
	Blueprints int64
	Agents     int64
	Feeds      int64
	APIKeys    int64
}

// AdminBreakdownBucket is one value of a grouped status/type column plus its
// row count. A NULL column value is reported as an empty string.
type AdminBreakdownBucket struct {
	Value string
	Count int64
}

// AdminEntityBreakdown is a GROUP BY over one status/type column of one entity
// table, most frequent value first.
type AdminEntityBreakdown struct {
	Entity  string
	Field   string
	Buckets []AdminBreakdownBucket
}

// AdminTableStat is an approximate row count for one table, taken from
// pg_stat_user_tables.n_live_tup rather than an exact COUNT(*).
type AdminTableStat struct {
	Table         string
	EstimatedRows int64
}

// AdminSystemHealth is the instance's storage health: total database size plus
// per-table estimated row counts.
type AdminSystemHealth struct {
	DatabaseSizeBytes int64
	Tables            []AdminTableStat
}

// AdminDashboardOverview is the full overview payload: totals, breakdowns,
// system health, and the running app version.
type AdminDashboardOverview struct {
	Counts       AdminExtendedCounts
	Breakdowns   []AdminEntityBreakdown
	SystemHealth AdminSystemHealth
	Version      string
}

// AdminGrowthPoint is the number of rows created per entity within one bucket.
type AdminGrowthPoint struct {
	Bucket    time.Time
	Users     int64
	Teams     int64
	Projects  int64
	Prompts   int64
	Artifacts int64
	Memories  int64
}

// AdminGrowthCount is one repository row of the growth aggregate: how many rows
// of one entity fall in one bucket. The service pivots these into
// AdminGrowthPoint and gap-fills the missing buckets.
type AdminGrowthCount struct {
	Entity string
	Bucket time.Time
	Count  int64
}

// AdminCountPoint is a single count within one bucket.
type AdminCountPoint struct {
	Bucket time.Time
	Count  int64
}

// AdminSourcePoint is a count for one access source within one bucket.
type AdminSourcePoint struct {
	Bucket time.Time
	Source string
	Count  int64
}

// AdminDataWindow states the earliest instant for which each TTL-pruned event
// source still holds data, so a client can tell "no activity" apart from
// "pruned".
type AdminDataWindow struct {
	SignInsEarliestRetainedAt        time.Time
	AccessBySourceEarliestRetainedAt time.Time
}

// AdminTimeseries is the full bucketed-metrics payload. Every series is
// gap-filled across the whole range — no sparse buckets reach the client.
type AdminTimeseries struct {
	From           time.Time
	To             time.Time
	Granularity    string
	Growth         []AdminGrowthPoint
	SignIns        []AdminCountPoint
	AccessBySource []AdminSourcePoint
	DataWindow     AdminDataWindow
}

// AdminDeleteBlocker is one reason a user cannot be hard-deleted: a SHARED team
// they own that still has other members. Deleting the user would cascade through
// teams_owner_id_fkey and destroy that team along with every member's data in
// it, so the delete is refused and this list is returned instead.
type AdminDeleteBlocker struct {
	TeamID      string
	TeamName    string
	MemberCount int64
}

// AdminProjectTeam is the team a project belongs to, as shown in the admin
// project views.
type AdminProjectTeam struct {
	ID   string
	Name string
	Slug string
}

// AdminProjectListItem is one row of a project listing for administrators
// (GET /api/v1/organizations/{organization_id}/projects).
//
// Owner is the project's own user_id (its creator), NOT the owning team's
// owner_id — projects carries both team_id and user_id and the two can differ.
type AdminProjectListItem struct {
	ID        string
	Name      string
	Slug      string
	Team      AdminProjectTeam
	Owner     AdminTeamOwner
	CreatedAt time.Time
	UpdatedAt time.Time
	// ResourceCounts are the five project-scoped counts, identical to the
	// detail view's.
	ResourceCounts AdminProjectResourceCounts
	// LastResourceCreatedAt is when the project's most recent project-scoped
	// resource was created; nil for a project with none.
	LastResourceCreatedAt *time.Time
}

// AdminProjectList is a page of the admin project listing plus pagination
// metadata computed over the filtered set.
type AdminProjectList struct {
	Projects   []AdminProjectListItem
	TotalCount int
	Page       int
	PerPage    int
	TotalPages int
}

// AdminProjectResourceCounts is how many of each resource type live in a project.
//
// It covers exactly the four types that ARE project-scoped. `agents` and `feeds`
// are deliberately absent: neither table has a project_id column (they are
// team-scoped), so reporting a count for them would imply "this project has no
// agents" when the truth is "agents do not belong to projects".
type AdminProjectResourceCounts struct {
	Prompts    int64
	Artifacts  int64
	Memories   int64
	Blueprints int64
	FeedItems  int64
	// Total is the sum of the five project-scoped counts above.
	Total int64
}

// AdminProjectDetail is a project as its administrators read it. The
// organization's view (GET /api/v1/organizations/{organization_id}/projects/{project_id})
// leaves the description, the repository and the homepage out.
type AdminProjectDetail struct {
	ID             string
	Name           string
	Slug           string
	Description    string
	GitURL         string
	Homepage       string
	Team           AdminProjectTeam
	Owner          AdminTeamOwner
	ResourceCounts AdminProjectResourceCounts
	CreatedAt      time.Time
	UpdatedAt      time.Time
}

// Admin user detail insights (#1135). Every type below carries counts, ids and
// timestamps only — never a resource title, slug or body.

// Resource type names used by the user insights rows and the timeline. They
// are the singular forms the AdminUserTimelineEvent.resource_type enum uses.
const (
	AdminResourceTypePrompt     = "prompt"
	AdminResourceTypeMemory     = "memory"
	AdminResourceTypeArtifact   = "artifact"
	AdminResourceTypeBlueprint  = "blueprint"
	AdminResourceTypeAgent      = "agent"
	AdminResourceTypeFeed       = "feed"
	AdminResourceTypeFeedItem   = "feed_item"
	AdminResourceTypeComment    = "comment"
	AdminResourceTypeAttachment = "attachment"
)

// AdminUserResourceCountRow is one sparse (type, team, project) count of the
// resources a user authored. ProjectID/ProjectName are nil for the types that
// are not attributed to a project.
type AdminUserResourceCountRow struct {
	ResourceType string
	TeamID       string
	TeamName     string
	IsMember     bool
	ProjectID    *string
	ProjectName  *string
	Count        int64
}

// AdminUserProjectResourceCounts is what a user authored in one project.
type AdminUserProjectResourceCounts struct {
	ProjectID   string
	ProjectName string
	Counts      AdminProjectResourceCounts
}

// AdminUserTeamResourceCounts is what a user authored in one team.
type AdminUserTeamResourceCounts struct {
	TeamID   string
	TeamName string
	IsMember bool
	Counts   AdminResourceCounts
	Projects []AdminUserProjectResourceCounts
}

// AdminUserInsights is the per-type count breakdown for one user
// (GET /api/v1/organizations/{organization_id}/members/{user_id}/insights).
type AdminUserInsights struct {
	UserID string
	Totals AdminResourceCounts
	Teams  []AdminUserTeamResourceCounts
}

// AdminUserCreationPoint is how many resources of each type a user created in
// one bucket.
type AdminUserCreationPoint struct {
	Bucket      time.Time
	Prompts     int64
	Memories    int64
	Artifacts   int64
	Blueprints  int64
	Agents      int64
	Feeds       int64
	FeedItems   int64
	Comments    int64
	Attachments int64
}

// AdminUserCreationMetrics is the gap-filled creation series for one user.
type AdminUserCreationMetrics struct {
	From        time.Time
	To          time.Time
	Granularity string
	Series      []AdminUserCreationPoint
}

// AdminUserAccessMetrics is the gap-filled per-source access series for one
// user (#1136).
type AdminUserAccessMetrics struct {
	From           time.Time
	To             time.Time
	Granularity    string
	AccessBySource []AdminSourcePoint
}

// AdminProjectCreationPoint counts the resources of each project-scoped type
// created in a project within one bucket (#1145).
type AdminProjectCreationPoint struct {
	Bucket     time.Time
	Prompts    int64
	Memories   int64
	Artifacts  int64
	Blueprints int64
	FeedItems  int64
}

// AdminProjectCreationMetrics is the gap-filled creation series for one project.
type AdminProjectCreationMetrics struct {
	From        time.Time
	To          time.Time
	Granularity string
	Series      []AdminProjectCreationPoint
}

// AdminProjectAccessMetrics is the gap-filled per-source access series for one
// project, attributed by each resource's current project.
type AdminProjectAccessMetrics struct {
	From           time.Time
	To             time.Time
	Granularity    string
	AccessBySource []AdminSourcePoint
}

// AdminProjectConfig is the configuration that applies to one project: the
// freshness rules scoped to it and the team-wide rules of its team.
type AdminProjectConfig struct {
	ProjectRules  []*FreshnessRule
	TeamWideRules []*FreshnessRule
}
