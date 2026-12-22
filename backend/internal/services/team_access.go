package services

import (
	"context"
	"errors"
	"fmt"

	"github.com/vibexp/vibexp/internal/models"
	"github.com/vibexp/vibexp/internal/repositories"
)

// TeamAccessLevel is how far a user gets into a team before any permission is
// checked.
type TeamAccessLevel string

const (
	// TeamAccessNone is no access. It covers a user who is not in the team, a
	// team that does not exist, and every user of a suspended organization;
	// callers must not tell the client which.
	TeamAccessNone TeamAccessLevel = "none"
	// TeamAccessMember is team membership, in any role.
	TeamAccessMember TeamAccessLevel = "member"
)

// TeamAccess is the resolved access of one user to one team.
type TeamAccess struct {
	UserID string
	TeamID string
	Level  TeamAccessLevel
	// Role is the team role, "" unless Level is TeamAccessMember.
	Role models.TeamMemberRole
}

// IsMember reports whether the user is a member of the team.
func (a TeamAccess) IsMember() bool { return a.Level == TeamAccessMember }

// TeamAccessResolver answers "what is this user to this team" for every caller
// that has to know: the HTTP middleware, AuthorizationService and MCP. It is the
// only place that decides it (#1733).
type TeamAccessResolver interface {
	// ResolveTeamAccess returns the user's access to the team. No access is a
	// result (TeamAccessNone), not an error: an error always means the lookup
	// itself failed.
	ResolveTeamAccess(ctx context.Context, userID, teamID string) (TeamAccess, error)
}

// MembershipTeamAccessResolver resolves access from the team_members row.
type MembershipTeamAccessResolver struct {
	members repositories.TeamMemberRepository
}

var _ TeamAccessResolver = (*MembershipTeamAccessResolver)(nil)

// NewTeamAccessResolver creates a MembershipTeamAccessResolver.
func NewTeamAccessResolver(members repositories.TeamMemberRepository) *MembershipTeamAccessResolver {
	return &MembershipTeamAccessResolver{members: members}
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
		return none, nil
	}
	if err != nil {
		return none, fmt.Errorf("failed to resolve team access: %w", err)
	}
	if member == nil || member.OrganizationStatus == models.OrganizationStatusSuspended {
		return none, nil
	}
	return TeamAccess{UserID: userID, TeamID: teamID, Level: TeamAccessMember, Role: member.Role}, nil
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
