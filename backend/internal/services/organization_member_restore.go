package services

import (
	"context"
	"fmt"

	"github.com/vibexp/vibexp/internal/authz"
	"github.com/vibexp/vibexp/internal/models"
	"github.com/vibexp/vibexp/internal/repositories"
	"github.com/vibexp/vibexp/internal/services/audit"
)

// RestoreMember implements OrganizationMemberServiceInterface.
func (s *OrganizationMemberService) RestoreMember(
	ctx context.Context, userID, organizationID, targetUserID string,
) (*models.OrganizationMemberDetail, error) {
	if err := s.authz.Can(ctx, userID, organizationID, authz.OrganizationMemberRemove); err != nil {
		return nil, err
	}
	restored, err := s.organizations.RestoreMember(ctx, repositories.OrganizationMemberRestore{
		OrganizationID: organizationID, ActorID: userID, UserID: targetUserID,
		Workspace: privateWorkspaceDraft(),
	}, checkRestore(userID))
	if err != nil {
		return nil, err
	}
	s.logger.Info("Organization member restored", "organization_id", organizationID, "user_id", targetUserID,
		"workspace_created", restored.WorkspaceCreated)
	audit.SafeRecord(ctx, s.audit, audit.Event{
		Operation: models.AuditOpOrganizationMemberRestored, Actor: auditActorID(userID),
		OrganizationID: organizationID,
		ResourceType:   models.AuditResourceTypeOrganizationMember,
		ResourceID:     targetUserID, ResourceName: restored.Email,
		Metadata: restoreMetadata(targetUserID, restored),
	})
	return s.organizations.GetMemberDetail(ctx, organizationID, targetUserID)
}

// restoreMetadata is the audit metadata of a restore; workspace_id is left out
// for a member who has no private workspace in the organization.
func restoreMetadata(targetUserID string, restored *models.RestoredOrganizationMember) map[string]any {
	metadata := map[string]any{
		auditMetaTargetUserID: targetUserID, auditMetaTargetEmail: restored.Email,
		auditMetaNewRole: string(restored.Role), "workspace_created": restored.WorkspaceCreated,
	}
	if restored.WorkspaceID != "" {
		metadata["workspace_id"] = restored.WorkspaceID
	}
	return metadata
}

// checkRestore decides a restore from the roles read under the lock, the
// caller's included: see planRoleUpdate. Restoring an owner makes them one
// again, which only an owner may do.
func checkRestore(actorID string) repositories.OrganizationRemovedMemberCheck {
	return func(current map[string]models.OrganizationRole, removedRole models.OrganizationRole) error {
		actorRole := current[actorID]
		if !authz.OrganizationAllowed(actorRole, authz.OrganizationMemberRemove) {
			return ErrPermissionDenied
		}
		if removedRole == models.OrganizationRoleOwner && actorRole != models.OrganizationRoleOwner {
			return ErrOrganizationOwnerOnly
		}
		return nil
	}
}

// TransferMemberWorkspace implements OrganizationMemberServiceInterface.
func (s *OrganizationMemberService) TransferMemberWorkspace(
	ctx context.Context, userID, organizationID, targetUserID, ownerID, name string,
) (*models.OrganizationTeam, error) {
	if err := s.authz.Can(ctx, userID, organizationID, authz.OrganizationMemberRemove); err != nil {
		return nil, err
	}
	if ownerID == "" {
		ownerID = userID
	}
	if ownerID == targetUserID {
		return nil, ErrInvalidTeamOwner
	}
	// The event is stored in the transfer's transaction: the organization's audit
	// log needs it to hide what happened while the workspace was private.
	event, err := audit.Prepare(ctx, s.audit, audit.Event{
		Operation: models.AuditOpOrganizationWorkspaceTransferred, Actor: auditActorID(userID),
		OrganizationID: organizationID, ResourceType: models.AuditResourceTypeTeam,
		Metadata: map[string]any{auditMetaTargetUserID: targetUserID, auditMetaOwnerID: ownerID},
	})
	if err != nil {
		return nil, fmt.Errorf("failed to prepare the audit event of a workspace transfer: %w", err)
	}
	var team *models.OrganizationTeam
	draft := &models.Team{OrganizationID: organizationID, Name: name}
	err = writeTeamWithUniqueSlug(ctx, s.teams, draft, func(ctx context.Context, draft *models.Team) error {
		var transferErr error
		team, transferErr = s.organizations.TransferMemberWorkspace(ctx, repositories.OrganizationWorkspaceTransfer{
			OrganizationID: organizationID, ActorID: userID, UserID: targetUserID, OwnerID: ownerID,
			Name: draft.Name, Slug: draft.Slug, Event: event,
		}, checkTransfer(userID, ownerID))
		return transferErr
	})
	if err != nil {
		return nil, err
	}
	// The transferred workspace's only member is its new owner.
	if team.OwnerID == userID {
		team.CallerRole = models.TeamMemberRoleOwner
	}
	setOrganizationTeamPermissions(team)
	s.logger.Info("Private workspace transferred", "organization_id", organizationID, "user_id", targetUserID,
		"team_id", team.ID)
	return team, nil
}

// checkTransfer decides a transfer from the roles read under the lock: the
// caller must still hold the permission and the new owner be an active member.
func checkTransfer(actorID, ownerID string) repositories.OrganizationRemovedMemberCheck {
	return func(current map[string]models.OrganizationRole, _ models.OrganizationRole) error {
		if !authz.OrganizationAllowed(current[actorID], authz.OrganizationMemberRemove) {
			return ErrPermissionDenied
		}
		if _, ok := current[ownerID]; !ok {
			return ErrInvalidTeamOwner
		}
		return nil
	}
}
