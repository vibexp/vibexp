package services

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/vibexp/vibexp/internal/authz"
	"github.com/vibexp/vibexp/internal/models"
	"github.com/vibexp/vibexp/internal/repositories"
	"github.com/vibexp/vibexp/internal/services/notifications"
)

// MaxTeamMembersPerAdd limits one AddTeamMembers call.
const MaxTeamMembersPerAdd = 50

// ErrInvalidTeamMemberCount is returned by AddTeamMembers for no users or more
// than MaxTeamMembersPerAdd.
var ErrInvalidTeamMemberCount = fmt.Errorf("between 1 and %d users can be added at once", MaxTeamMembersPerAdd)

// addedMembersTimeout limits the work that follows the stored additions.
const addedMembersTimeout = 30 * time.Second

// NotificationSender is the part of the notification service TeamService uses.
type NotificationSender interface {
	Send(ctx context.Context, req *notifications.SendRequest) error
}

// WithTeamNotifications makes the service notify people added to a team, linking
// to the team under frontendBaseURL.
func WithTeamNotifications(sender NotificationSender, frontendBaseURL string) TeamServiceOption {
	return func(s *TeamService) {
		s.notifications = sender
		s.frontendBaseURL = strings.TrimRight(frontendBaseURL, "/")
	}
}

// AddTeamMembers implements TeamServiceInterface.
func (s *TeamService) AddTeamMembers(
	ctx context.Context, userID, teamID string, targetUserIDs []string, role models.TeamMemberRole,
) ([]models.TeamMemberDetail, error) {
	if role != models.TeamMemberRoleMember && role != models.TeamMemberRoleAdmin {
		return nil, ErrInvalidMemberRole
	}
	if len(targetUserIDs) == 0 || len(targetUserIDs) > MaxTeamMembersPerAdd {
		return nil, ErrInvalidTeamMemberCount
	}

	team, err := s.authorizeTeam(ctx, userID, teamID, authz.MemberAdd)
	if err != nil {
		return nil, err
	}
	if team.IsPersonal {
		return nil, NewPersonalWorkspaceError(teamID)
	}

	members := newTeamMembers(teamID, targetUserIDs, role)
	if err := s.teamMemberRepo.CreateAll(ctx, members); err != nil {
		if errors.Is(err, repositories.ErrOrganizationMemberNotFound) || errors.Is(err, repositories.ErrTeamMemberExists) {
			return nil, err
		}
		return nil, fmt.Errorf("failed to add team members: %w", err)
	}

	// They are in the team now. Someone who is not told now never is, so the rest
	// runs even when the request is gone.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), addedMembersTimeout)
	defer cancel()
	details := make([]models.TeamMemberDetail, 0, len(members))
	for _, member := range members {
		detail := s.addedMemberDetail(ctx, member)
		s.recordMemberEvent(ctx, userID, team, models.AuditOpTeamMemberAdded, auditMember{
			userID: member.UserID, email: detail.Email, metadata: map[string]any{"role": string(role)},
		})
		if member.UserID != userID {
			s.notifyMemberAdded(ctx, team, member)
		}
		details = append(details, detail)
	}
	return details, nil
}

// newTeamMembers returns one member per distinct user ID, in the given order.
func newTeamMembers(teamID string, userIDs []string, role models.TeamMemberRole) []*models.TeamMember {
	now := time.Now()
	seen := make(map[string]bool, len(userIDs))
	members := make([]*models.TeamMember, 0, len(userIDs))
	for _, id := range userIDs {
		if seen[id] {
			continue
		}
		seen[id] = true
		members = append(members, &models.TeamMember{
			TeamID: teamID, UserID: id, Role: role, CreatedAt: now, UpdatedAt: now,
		})
	}
	return members
}

// addedMemberDetail describes a member that is already stored, so a failed user
// lookup is logged and leaves the name and email empty instead of failing.
func (s *TeamService) addedMemberDetail(ctx context.Context, member *models.TeamMember) models.TeamMemberDetail {
	detail := models.TeamMemberDetail{
		UserID: member.UserID, Role: string(member.Role), JoinedAt: member.CreatedAt.Format(time.RFC3339),
	}
	user, err := s.userRepo.GetByID(ctx, member.UserID)
	if err != nil {
		s.logger.With("component", logComponentTeamService, "user_id", member.UserID, "error", err).
			Warn("Failed to load a user who was added to a team")
		return detail
	}
	detail.Email, detail.Name = user.Email, user.Name
	return detail
}

// notifyMemberAdded tells the added person. They are in the team either way, so
// a failure is only logged.
func (s *TeamService) notifyMemberAdded(ctx context.Context, team *models.Team, member *models.TeamMember) {
	if s.notifications == nil {
		return
	}
	req := &notifications.SendRequest{
		RecipientUserID: member.UserID,
		TeamID:          team.ID,
		Type:            models.NotificationTypeTeamMembershipCreated,
		Category:        notifications.CategoryHigh,
		Title:           fmt.Sprintf("You were added to the team %s", team.Name),
		Body:            fmt.Sprintf("Your role in the team is %s.", member.Role),
		EntityRef:       map[string]any{"entity_type": "team", "entity_id": team.ID},
		// The membership, so that being added again later notifies again.
		DedupeKey: fmt.Sprintf("%s:%s", models.NotificationTypeTeamMembershipCreated, member.ID),
	}
	if s.frontendBaseURL != "" {
		req.ActionURL = notifications.AppendOrganizationParam(
			s.frontendBaseURL+"/teams/"+team.ID, team.OrganizationID,
		)
	}
	if err := s.notifications.Send(ctx, req); err != nil {
		s.logger.With("component", logComponentTeamService, "team_id", team.ID, "user_id", member.UserID, "error", err).
			Warn("Failed to notify a user who was added to a team")
	}
}
