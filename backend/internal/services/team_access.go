package services

import (
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"

	"github.com/vibexp/vibexp/internal/authz"
	"github.com/vibexp/vibexp/internal/contextkeys"
	"github.com/vibexp/vibexp/internal/models"
	"github.com/vibexp/vibexp/internal/repositories"
)

// TeamAccessLevel is how far a user gets into a team before any permission is
// checked.
type TeamAccessLevel string

const (
	// TeamAccessNone is no access. It covers a user who is not in the team, a
	// team that does not exist, a credential bound to another organization than
	// the team's, and every user of a suspended organization;
	// callers must not tell the client which.
	TeamAccessNone TeamAccessLevel = "none"
	// TeamAccessMember is team membership, in any role.
	TeamAccessMember TeamAccessLevel = "member"
	// TeamAccessShared is a non-member who has read-only access to the team via
	// an intra-organization team share (#1706). They hold no role and are
	// admitted only on operations marked ReaderAllowed in internal/authz.
	TeamAccessShared TeamAccessLevel = "shared"
	// TeamAccessManager is an organization owner or admin who is not in an
	// unshared team. They run it without seeing what it wrote: only operations
	// classified authz.SurfaceManagement admit them. Nobody manages a personal
	// team.
	TeamAccessManager TeamAccessLevel = "manager"
	// TeamAccessManagerShared is an organization owner or admin who is not in a
	// team that is also shared with them (#1706). They keep management access
	// (authz.SurfaceManagement and authz.RoleManager) and gain read-only content
	// access on operations marked ReaderAllowed.
	TeamAccessManagerShared TeamAccessLevel = "manager_shared"
)

// TeamAccess is the resolved access of one user to one team.
type TeamAccess struct {
	UserID string
	TeamID string
	Level  TeamAccessLevel
	// Role is the team role of a member, authz.RoleManager for a manager
	// (including TeamAccessManagerShared), and "" for a pure share reader or
	// without access.
	Role models.TeamMemberRole
}

// IsMember reports whether the user is a member of the team. Neither a manager
// nor a share reader is.
func (a TeamAccess) IsMember() bool { return a.Level == TeamAccessMember }

// IsManager reports whether the user manages the team without being in it
// (whether or not the team is also shared with them).
func (a TeamAccess) IsManager() bool {
	return a.Level == TeamAccessManager || a.Level == TeamAccessManagerShared
}

// IsShareReader reports whether the user has read-only access to the team via
// an intra-organization team share (whether or not they also manage the team).
func (a TeamAccess) IsShareReader() bool {
	return a.Level == TeamAccessShared || a.Level == TeamAccessManagerShared
}

// CanReadContent reports whether the user may read the team's content — either
// as a member or as a share reader.
func (a TeamAccess) CanReadContent() bool {
	return a.IsMember() || a.IsShareReader()
}

// TeamAccessResolver answers "what is this user to this team" for every caller
// that has to know: the HTTP middleware, AuthorizationService and MCP. It is the
// only place that decides it (#1733).
type TeamAccessResolver interface {
	// ResolveTeamAccess returns the user's access to the team. No access is a
	// result (TeamAccessNone), not an error: an error always means the lookup
	// itself failed.
	ResolveTeamAccess(ctx context.Context, userID, teamID string) (TeamAccess, error)
}

// MembershipTeamAccessResolver resolves access from the team_members row and,
// for someone without one, from their role in the team's organization and any
// intra-organization team share granting them read access (#1706).
type MembershipTeamAccessResolver struct {
	members repositories.TeamMemberRepository
	// teams and organizations are nil unless WithTeamManagers was given; then
	// neither manager nor share-reader access is resolved.
	teams         repositories.TeamRepository
	organizations repositories.OrganizationRepository
	// shares is nil unless WithTeamShares was given; then nobody gets
	// share-reader access.
	shares repositories.TeamShareRepository
}

var _ TeamAccessResolver = (*MembershipTeamAccessResolver)(nil)

// TeamAccessResolverOption customizes a MembershipTeamAccessResolver.
type TeamAccessResolverOption func(*MembershipTeamAccessResolver)

// WithTeamManagers makes the resolver recognize managers. Without it only
// members have access.
func WithTeamManagers(
	teams repositories.TeamRepository, organizations repositories.OrganizationRepository,
) TeamAccessResolverOption {
	return func(r *MembershipTeamAccessResolver) { r.teams, r.organizations = teams, organizations }
}

// WithTeamShares makes the resolver recognize share-reader access (#1706).
// Requires teams and organizations (via WithTeamManagers) to enforce the
// personal-workspace, credential-organization, and suspended-org checks.
func WithTeamShares(shares repositories.TeamShareRepository) TeamAccessResolverOption {
	return func(r *MembershipTeamAccessResolver) { r.shares = shares }
}

// NewTeamAccessResolver creates a MembershipTeamAccessResolver.
func NewTeamAccessResolver(
	members repositories.TeamMemberRepository, opts ...TeamAccessResolverOption,
) *MembershipTeamAccessResolver {
	r := &MembershipTeamAccessResolver{members: members}
	for _, opt := range opts {
		opt(r)
	}
	return r
}

// ResolveTeamAccess implements TeamAccessResolver. Access already resolved for
// the same user and team in this request is reused; nothing is cached across
// requests so removing a share or membership takes effect on the next request.
func (r *MembershipTeamAccessResolver) ResolveTeamAccess(
	ctx context.Context, userID, teamID string,
) (TeamAccess, error) {
	if access, ok := teamAccessFromContext(ctx, userID, teamID); ok {
		return access, nil
	}

	none := TeamAccess{UserID: userID, TeamID: teamID, Level: TeamAccessNone}
	member, err := r.members.GetByTeamAndUser(ctx, teamID, userID)
	if errors.Is(err, repositories.ErrTeamMemberNotFound) {
		return r.resolveNonMemberAccess(ctx, userID, teamID)
	}
	if err != nil {
		return none, fmt.Errorf("failed to resolve team access: %w", err)
	}
	if member == nil || member.OrganizationStatus == models.OrganizationStatusSuspended ||
		!contextkeys.CredentialAllowsOrganization(ctx, member.OrganizationID) {
		return none, nil
	}
	return TeamAccess{UserID: userID, TeamID: teamID, Level: TeamAccessMember, Role: member.Role}, nil
}

// resolveNonMemberAccess resolves manager and/or share-reader access for a user
// who is not in team_members for teamID. Manager and share-reader access are
// not mutually exclusive: an organization owner/admin who is not in a shared
// team gets TeamAccessManagerShared (both management and reader-allowed reads).
func (r *MembershipTeamAccessResolver) resolveNonMemberAccess(
	ctx context.Context, userID, teamID string,
) (TeamAccess, error) {
	none := TeamAccess{UserID: userID, TeamID: teamID, Level: TeamAccessNone}
	team, err := r.loadNonPersonalTeam(ctx, teamID)
	if err != nil || team == nil {
		return none, err
	}

	orgMember, err := r.loadActiveOrganizationMember(ctx, team.OrganizationID, userID)
	if err != nil || orgMember == nil {
		return none, err
	}

	isManager := authz.OrganizationAllowed(orgMember.Role, authz.OrganizationTeamManage)
	isReader, err := r.hasShareReadAccess(ctx, team.OrganizationID, teamID, userID)
	if err != nil {
		return none, err
	}
	return buildNonMemberAccess(userID, teamID, isManager, isReader), nil
}

func (r *MembershipTeamAccessResolver) loadNonPersonalTeam(
	ctx context.Context, teamID string,
) (*models.Team, error) {
	if r.teams == nil || r.organizations == nil {
		return nil, nil
	}
	team, err := r.teams.GetByID(ctx, teamID)
	if errors.Is(err, repositories.ErrTeamNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("failed to resolve team access: %w", err)
	}
	if team.IsPersonal || !contextkeys.CredentialAllowsOrganization(ctx, team.OrganizationID) {
		return nil, nil
	}
	return team, nil
}

func (r *MembershipTeamAccessResolver) loadActiveOrganizationMember(
	ctx context.Context, organizationID, userID string,
) (*models.OrganizationMember, error) {
	orgMember, err := r.organizations.GetMember(ctx, organizationID, userID)
	if errors.Is(err, repositories.ErrOrganizationMemberNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("failed to resolve team access: %w", err)
	}
	if orgMember.OrganizationStatus == models.OrganizationStatusSuspended {
		return nil, nil
	}
	return orgMember, nil
}

func (r *MembershipTeamAccessResolver) hasShareReadAccess(
	ctx context.Context, organizationID, teamID, userID string,
) (bool, error) {
	if r.shares == nil {
		return false, nil
	}
	allowed, err := r.shares.HasReadAccess(ctx, organizationID, teamID, userID)
	if err != nil {
		return false, fmt.Errorf("failed to resolve team access: %w", err)
	}
	return allowed, nil
}

func buildNonMemberAccess(userID, teamID string, isManager, isReader bool) TeamAccess {
	switch {
	case isManager && isReader:
		return TeamAccess{UserID: userID, TeamID: teamID, Level: TeamAccessManagerShared, Role: authz.RoleManager}
	case isManager:
		return TeamAccess{UserID: userID, TeamID: teamID, Level: TeamAccessManager, Role: authz.RoleManager}
	case isReader:
		return TeamAccess{UserID: userID, TeamID: teamID, Level: TeamAccessShared}
	default:
		return TeamAccess{UserID: userID, TeamID: teamID, Level: TeamAccessNone}
	}
}

type teamAccessContextKey struct{}

// WithTeamAccess returns a context carrying access, so later checks in the same
// request do not query it again. Only put it on a request-scoped context: on a
// longer-lived one a removed member would keep their access.
func WithTeamAccess(ctx context.Context, access TeamAccess) context.Context {
	return context.WithValue(ctx, teamAccessContextKey{}, access)
}

// sameTeamID compares two team identifiers, treating different textual
// encodings of the same UUID (for example uppercase or 32-char unhyphenated
// hex from a raw path parameter vs canonical lowercase from PostgreSQL or
// oapi-codegen) as equal, while falling back to exact string comparison for
// non-UUID identifiers used in unit tests.
func sameTeamID(a, b string) bool {
	if a == b {
		return true
	}
	ua, errA := uuid.Parse(a)
	ub, errB := uuid.Parse(b)
	return errA == nil && errB == nil && ua == ub
}

// teamAccessFromContext returns the access carried by ctx if it is for exactly
// this user and team. A request can name a second team (copying settings from
// another team), which must be resolved on its own.
func teamAccessFromContext(ctx context.Context, userID, teamID string) (TeamAccess, bool) {
	access, ok := ctx.Value(teamAccessContextKey{}).(TeamAccess)
	if !ok || access.UserID != userID || !sameTeamID(access.TeamID, teamID) {
		return TeamAccess{}, false
	}
	return access, true
}

// TeamAccessForTeam returns the TeamAccess already carried by ctx when it
// applies to teamID, without requiring the caller to know userID. Services
// such as SearchService use it to distinguish a member of teamID from a
// non-member admitted read-only (for example via a team share), preventing
// transitive shared-team expansion (#1709).
func TeamAccessForTeam(ctx context.Context, teamID string) (TeamAccess, bool) {
	access, ok := ctx.Value(teamAccessContextKey{}).(TeamAccess)
	if !ok || !sameTeamID(access.TeamID, teamID) {
		return TeamAccess{}, false
	}
	return access, true
}
