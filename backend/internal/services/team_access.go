package services

import (
	"context"
	"errors"
	"fmt"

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
	// TeamAccessManager is an organization owner or admin who is not in the
	// team. They run it without seeing what it wrote: only operations classified
	// authz.SurfaceManagement admit them. Nobody manages a personal team.
	TeamAccessManager TeamAccessLevel = "manager"
)

// TeamAccess is the resolved access of one user to one team.
type TeamAccess struct {
	UserID string
	TeamID string
	Level  TeamAccessLevel
	// Role is the team role of a member, authz.RoleManager for a manager, and ""
	// without access.
	Role models.TeamMemberRole
}

// IsMember reports whether the user is a member of the team. A manager is not.
func (a TeamAccess) IsMember() bool { return a.Level == TeamAccessMember }

// IsManager reports whether the user manages the team without being in it.
func (a TeamAccess) IsManager() bool { return a.Level == TeamAccessManager }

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
// for someone without one, from their role in the team's organization.
type MembershipTeamAccessResolver struct {
	members repositories.TeamMemberRepository
	// teams and organizations are nil unless WithTeamManagers was given; then
	// nobody is a manager.
	teams         repositories.TeamRepository
	organizations repositories.OrganizationRepository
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
// the same user and team in this request is reused.
func (r *MembershipTeamAccessResolver) ResolveTeamAccess(
	ctx context.Context, userID, teamID string,
) (TeamAccess, error) {
	if access, ok := teamAccessFromContext(ctx, userID, teamID); ok {
		return access, nil
	}

	none := TeamAccess{UserID: userID, TeamID: teamID, Level: TeamAccessNone}
	member, err := r.members.GetByTeamAndUser(ctx, teamID, userID)
	if errors.Is(err, repositories.ErrTeamMemberNotFound) {
		manager, managerErr := r.isManager(ctx, userID, teamID)
		if managerErr != nil || !manager {
			return none, managerErr
		}
		return TeamAccess{UserID: userID, TeamID: teamID, Level: TeamAccessManager, Role: authz.RoleManager}, nil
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

// isManager reports whether a user who is not a member of the team manages it.
func (r *MembershipTeamAccessResolver) isManager(ctx context.Context, userID, teamID string) (bool, error) {
	if r.teams == nil || r.organizations == nil {
		return false, nil
	}
	team, err := r.teams.GetByID(ctx, teamID)
	if errors.Is(err, repositories.ErrTeamNotFound) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("failed to resolve team access: %w", err)
	}
	if team.IsPersonal || !contextkeys.CredentialAllowsOrganization(ctx, team.OrganizationID) {
		return false, nil
	}

	member, err := r.organizations.GetMember(ctx, team.OrganizationID, userID)
	if errors.Is(err, repositories.ErrOrganizationMemberNotFound) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("failed to resolve team access: %w", err)
	}
	if !authz.OrganizationAllowed(member.Role, authz.OrganizationTeamManage) {
		return false, nil
	}

	organization, err := r.organizations.GetByID(ctx, team.OrganizationID)
	if err != nil {
		return false, fmt.Errorf("failed to resolve team access: %w", err)
	}
	return organization.Status != models.OrganizationStatusSuspended, nil
}

type teamAccessContextKey struct{}

// WithTeamAccess returns a context carrying access, so later checks in the same
// request do not query it again. Only put it on a request-scoped context: on a
// longer-lived one a removed member would keep their access.
func WithTeamAccess(ctx context.Context, access TeamAccess) context.Context {
	return context.WithValue(ctx, teamAccessContextKey{}, access)
}

// teamAccessFromContext returns the access carried by ctx if it is for exactly
// this user and team. A request can name a second team (copying settings from
// another team), which must be resolved on its own.
func teamAccessFromContext(ctx context.Context, userID, teamID string) (TeamAccess, bool) {
	access, ok := ctx.Value(teamAccessContextKey{}).(TeamAccess)
	if !ok || access.UserID != userID || access.TeamID != teamID {
		return TeamAccess{}, false
	}
	return access, true
}
