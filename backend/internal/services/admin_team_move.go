package services

import (
	"context"
	"errors"
	"slices"

	"github.com/vibexp/vibexp/internal/models"
	"github.com/vibexp/vibexp/internal/services/audit"
)

// Refusals of AdminTeamMover, beside those of the repository.
var (
	ErrTeamMoveSameOrganization = errors.New("the team is in this organization already")
	// ErrTeamMoveNobodyStays: no member of the team is in the destination.
	ErrTeamMoveNobodyStays = errors.New("no member of the team is in the destination")
	// ErrTeamMoveOwnerNeeded: the owner leaves and no admin of the team stays.
	ErrTeamMoveOwnerNeeded = errors.New("a new owner has to be named")
	// ErrTeamMoveOwnerNotStaying: a new owner must keep access, never get it.
	ErrTeamMoveOwnerNotStaying = errors.New("the new owner is not a member of the team who stays")
	// ErrTeamMoveOwnerStays: a move does not replace an owner who stays.
	ErrTeamMoveOwnerStays = errors.New("the owner of the team stays")
)

// AdminTeamMove is a move an instance admin asks for.
type AdminTeamMove struct {
	TeamID, FromOrganizationID, ToOrganizationID string
	// Slug and NewOwnerID are optional.
	Slug, NewOwnerID string
	DryRun           bool
}

// AdminTeamMover moves a team to another organization (#1784).
type AdminTeamMover interface {
	// MoveTeam reports what the move did or, for a dry run, would do.
	MoveTeam(ctx context.Context, adminID string, move AdminTeamMove) (*models.TeamMove, error)
}

// MoveTeam implements AdminTeamMover.
func (s *AdminOrganizationService) MoveTeam(
	ctx context.Context, adminID string, move AdminTeamMove,
) (*models.TeamMove, error) {
	if move.FromOrganizationID == move.ToOrganizationID {
		return nil, ErrTeamMoveSameOrganization
	}
	moved, err := s.deps.Organizations.MoveTeam(ctx, models.TeamMoveRequest{
		TeamID: move.TeamID, FromOrganizationID: move.FromOrganizationID, ToOrganizationID: move.ToOrganizationID,
		Slug: move.Slug, RequestedBy: adminID, DryRun: move.DryRun,
	}, func(members []models.TeamMoveMember) (string, error) {
		return ownerOfMovedTeam(members, move.NewOwnerID)
	})
	if err != nil {
		return nil, err
	}
	if !move.DryRun {
		s.recordTeamMove(ctx, adminID, move, moved)
	}
	return moved, nil
}

// ownerOfMovedTeam keeps an owner who stays. Otherwise it is the requested
// person or, without one, the admin of the team who joined first; members come
// in that order. It never picks someone who had no access: an instance admin
// could make themselves the owner that way.
func ownerOfMovedTeam(members []models.TeamMoveMember, requestedID string) (string, error) {
	staying := slices.DeleteFunc(slices.Clone(members), func(m models.TeamMoveMember) bool { return !m.Stays })
	first := func(matches func(models.TeamMoveMember) bool) string {
		if i := slices.IndexFunc(staying, matches); i >= 0 {
			return staying[i].UserID
		}
		return ""
	}
	if len(staying) == 0 {
		return "", ErrTeamMoveNobodyStays
	}
	ownerID := first(func(m models.TeamMoveMember) bool { return m.Role == models.TeamMemberRoleOwner })
	if requestedID != "" {
		switch {
		case first(func(m models.TeamMoveMember) bool { return m.UserID == requestedID }) == "":
			return "", ErrTeamMoveOwnerNotStaying
		case ownerID != "" && ownerID != requestedID:
			return "", ErrTeamMoveOwnerStays
		}
		return requestedID, nil
	}
	if ownerID != "" {
		return ownerID, nil
	}
	adminID := first(func(m models.TeamMoveMember) bool { return m.Role == models.TeamMemberRoleAdmin })
	if adminID != "" {
		return adminID, nil
	}
	return "", ErrTeamMoveOwnerNeeded
}

// recordTeamMove records the move at instance level and in the logs of both
// organizations.
func (s *AdminOrganizationService) recordTeamMove(
	ctx context.Context, adminID string, move AdminTeamMove, moved *models.TeamMove,
) {
	lostAccess := 0
	for _, member := range moved.Members {
		if !member.Stays {
			lostAccess++
		}
	}
	for _, event := range []struct {
		operation      models.AuditOperation
		organizationID string
	}{
		{models.AuditOpAdminTeamMoved, ""},
		{models.AuditOpTeamMovedOut, move.FromOrganizationID},
		{models.AuditOpTeamMovedIn, move.ToOrganizationID},
	} {
		recorded := audit.Event{
			Operation: event.operation, Actor: auditActorID(adminID), OrganizationID: event.organizationID,
			ResourceType: models.AuditResourceTypeTeam, ResourceID: move.TeamID, ResourceName: moved.TeamName,
			Metadata: map[string]any{
				"previous_owner_id": moved.PreviousOwnerID, auditMetaOwnerID: moved.OwnerID,
				"members_without_access": lostAccess,
			},
		}
		if event.organizationID != "" {
			recorded.TeamID, recorded.TeamName = move.TeamID, moved.TeamName
		} else { // no organization learns about the other one from its own log
			recorded.Metadata["from_organization_id"] = move.FromOrganizationID
			recorded.Metadata["from_organization"] = moved.FromOrganizationName
			recorded.Metadata["to_organization_id"] = move.ToOrganizationID
			recorded.Metadata["to_organization"] = moved.ToOrganizationName
		}
		audit.SafeRecord(ctx, s.deps.Audit, recorded)
	}
}
