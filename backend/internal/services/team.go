package services

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/vibexp/vibexp/internal/authz"
	"github.com/vibexp/vibexp/internal/contextkeys"
	"github.com/vibexp/vibexp/internal/logging"
	"github.com/vibexp/vibexp/internal/models"
	"github.com/vibexp/vibexp/internal/repositories"
	"github.com/vibexp/vibexp/internal/services/audit"
)

// Structured-logging field values. logServiceVibeXPAPI names this API in log
// lines and is shared by the other services in this package that emit it.
const (
	logServiceVibeXPAPI     = "vibexp-api"
	logComponentTeamService = "team-service"
)

// TeamService implements the TeamServiceInterface
type TeamService struct {
	orgRepo        repositories.OrganizationRepository
	teamRepo       repositories.TeamRepository
	teamMemberRepo repositories.TeamMemberRepository
	userRepo       repositories.UserRepository
	authz          AuthorizationServiceInterface
	commentRepo    repositories.CommentRepository
	logger         *slog.Logger
	// audit records team changes (#1515); nil records nothing.
	audit audit.Recorder
	// notifications tells people they were added to a team; nil tells nobody.
	notifications   NotificationSender
	orgAuthz        OrganizationAuthorizationServiceInterface
	teamAccess      TeamAccessResolver
	teamShareRepo   repositories.TeamShareRepository
	frontendBaseURL string
}

// NewTeamService creates a new TeamService
func NewTeamService(
	orgRepo repositories.OrganizationRepository,
	teamRepo repositories.TeamRepository,
	teamMemberRepo repositories.TeamMemberRepository,
	userRepo repositories.UserRepository,
	authz AuthorizationServiceInterface,
	logger *slog.Logger,
	opts ...TeamServiceOption,
) *TeamService {
	if logger == nil {
		logger = logging.New(logging.Config{})
	}
	s := &TeamService{
		orgRepo:        orgRepo,
		teamRepo:       teamRepo,
		teamMemberRepo: teamMemberRepo,
		userRepo:       userRepo,
		authz:          authz,
		logger:         logger,
	}
	for _, opt := range opts {
		opt(s)
	}
	return s
}

// WithTeamCommentRepository lets the service delete a removed member's
// comments in the team; without it removal leaves their comments in place.
func WithTeamCommentRepository(commentRepo repositories.CommentRepository) TeamServiceOption {
	return func(s *TeamService) { s.commentRepo = commentRepo }
}

// WithTeamAccessResolver lets GetTeam and GetTeamMembers resolve share-reader
// and manager_shared access levels through the shared resolver (#1706).
func WithTeamAccessResolver(resolver TeamAccessResolver) TeamServiceOption {
	return func(s *TeamService) { s.teamAccess = resolver }
}

// WithTeamShareRepository lets GetTeam populate the read-only sharing summary
// on single-team detail responses (#1706) and lets ListTeams /
// ListTeamsInOrganization include teams shared with the caller (#1708).
func WithTeamShareRepository(shares repositories.TeamShareRepository) TeamServiceOption {
	return func(s *TeamService) { s.teamShareRepo = shares }
}

// organizationForPrivateWorkspace returns the ID of the default organization,
// which a new account joins while the instance has no other.
func (s *TeamService) organizationForPrivateWorkspace(ctx context.Context) (string, error) {
	org, err := s.orgRepo.GetDefault(ctx)
	if err != nil {
		return "", fmt.Errorf("failed to resolve the organization for a private workspace: %w", err)
	}
	return org.ID, nil
}

// The personal team every account gets.
const (
	personalTeamName        = "Private Workspace"
	personalTeamDescription = "Your personal workspace for individual projects and resources"
)

// privateWorkspaceDraft is the private workspace given to someone who joins an
// organization, or comes back to it after theirs was transferred.
func privateWorkspaceDraft() models.Team {
	return models.Team{Name: personalTeamName, Slug: models.PersonalTeamSlug, Description: personalTeamDescription}
}

// CreateDefaultTeam gives a new account its private workspace in the default
// organization. Returns repositories.ErrOrganizationMemberNotFound for one that
// is not a member of it: with several organizations a new account starts in none,
// and accepting an invitation creates the workspace (#1782). See
// EnsurePrivateWorkspace.
func (s *TeamService) CreateDefaultTeam(ctx context.Context, userID string) (*models.Team, error) {
	organizationID, err := s.organizationForPrivateWorkspace(ctx)
	if err != nil {
		return nil, err
	}
	return s.EnsurePrivateWorkspace(ctx, organizationID, userID)
}

// EnsurePrivateWorkspace creates the member's private workspace in the
// organization, or returns the one they have, and makes it their default team
// there when they have none. It is called twice for one account: an invitation
// registration creates the workspace itself, and the worker behind user.created
// then runs too.
func (s *TeamService) EnsurePrivateWorkspace(
	ctx context.Context, organizationID, userID string,
) (*models.Team, error) {
	now := time.Now()
	team := &models.Team{
		OrganizationID: organizationID,
		OwnerID:        userID,
		Name:           personalTeamName,
		Slug:           models.PersonalTeamSlug,
		Description:    personalTeamDescription,
		IsPersonal:     true, // Default teams are personal workspaces
		CreatedAt:      now,
		UpdatedAt:      now,
	}

	err := s.teamRepo.Create(ctx, team)
	if errors.Is(err, repositories.ErrPersonalTeamExists) {
		return s.existingDefaultTeam(ctx, organizationID, userID)
	}
	if errors.Is(err, repositories.ErrOrganizationMemberNotFound) {
		return nil, err
	}
	if err != nil {
		s.logger.With(
			"service", logServiceVibeXPAPI,
			"component", logComponentTeamService,
			"user_id", userID,
			"error", fmt.Sprintf("%+v", err),
		).Error("Failed to create default team")
		return nil, fmt.Errorf("failed to create default team: %w", err)
	}

	if err := s.orgRepo.SetMissingDefaultTeam(ctx, organizationID, userID, team.ID); err != nil {
		s.logger.With(
			"service", logServiceVibeXPAPI,
			"component", logComponentTeamService,
			"user_id", userID,
			"team_id", team.ID,
			"error", fmt.Sprintf("%+v", err),
		).Warn("Failed to update user's default team ID")

		// Don't return error here - the team was created successfully
	}

	s.logger.With(
		"service", logServiceVibeXPAPI,
		"component", logComponentTeamService,
		"user_id", userID,
		"team_id", team.ID,
	).
		Info("Default team created successfully")

	return team, nil
}

// existingDefaultTeam returns the user's private workspace, and makes it their
// default team when they have none: the first call may have stopped in between.
func (s *TeamService) existingDefaultTeam(ctx context.Context, organizationID, userID string) (*models.Team, error) {
	team, err := s.teamRepo.GetPersonal(ctx, organizationID, userID)
	if err != nil {
		return nil, err
	}
	if err := s.orgRepo.SetMissingDefaultTeam(ctx, organizationID, userID, team.ID); err != nil {
		return nil, err
	}
	return team, nil
}

// GetTeamByOwnerID retrieves the team owned by a user
func (s *TeamService) GetTeamByOwnerID(ctx context.Context, ownerID string) (*models.Team, error) {
	team, err := s.teamRepo.GetByOwnerID(ctx, ownerID)
	if err != nil {
		return nil, fmt.Errorf("failed to get team by owner ID: %w", err)
	}
	return team, nil
}

// CreateTeam creates a new team for a user
func (s *TeamService) CreateTeam(
	ctx context.Context, userID string, req *models.CreateTeamRequest,
) (*models.Team, error) {
	organizationID, err := organizationToCreateIn(ctx, s.orgRepo, userID, req.OrganizationID)
	if err != nil {
		return nil, err
	}
	if err := s.authorizeOrganization(ctx, userID, organizationID, authz.OrganizationTeamCreate); err != nil {
		return nil, err
	}
	ownerID := userID
	if req.OwnerID != "" {
		ownerID = req.OwnerID
	}

	now := time.Now()
	team := &models.Team{
		OrganizationID: organizationID,
		OwnerID:        ownerID,
		Name:           req.Name,
		Description:    req.Description,
		IsPersonal:     false, // Manually created teams are not personal workspaces
		CreatedAt:      now,
		UpdatedAt:      now,
	}

	if err := s.writeWithUniqueSlug(ctx, team, s.teamRepo.Create); err != nil {
		return nil, fmt.Errorf("failed to create team: %w", err)
	}

	s.logger.With(
		"service", logServiceVibeXPAPI,
		"component", logComponentTeamService,
		"user_id", userID,
		"team_id", team.ID,
	).
		Info("Team created successfully")

	// permissions is a required field, and an empty array would read as "you may
	// do nothing here" (#224). A creator who names another owner is not in the
	// team: they may manage it, because org.team.create comes with org.team.manage.
	role := models.TeamMemberRoleOwner
	if ownerID != userID {
		role = authz.RoleManager
	}
	setCallerRole(team, role)
	s.recordTeamEvent(ctx, userID, team, models.AuditOpTeamCreated, map[string]any{auditMetaOwnerID: ownerID})

	return team, nil
}

// setCallerRole records the caller's role on the team together with the
// permissions that role grants (#224) and the matching access level (#1706).
//
// Both runtime-only fields are set through this one function so they can never
// disagree on the wire: `permissions` is simply `role` expanded through the
// authz matrix, and a client that gates UI on it must be able to trust that.
// Never assign team.Role directly.
func setCallerRole(team *models.Team, role models.TeamMemberRole) {
	team.Role = string(role)
	team.Permissions = authz.RolePermissionStrings(role)
	switch role {
	case authz.RoleManager:
		team.Access = string(TeamAccessManager)
	case "":
		team.Access = ""
	default:
		team.Access = string(TeamAccessMember)
	}
}

// setCallerAccess records the resolved access level, role, and permissions on
// the team (#1706). A pure share reader gets access="shared", role="", and
// permissions=[].
func setCallerAccess(team *models.Team, access TeamAccess) {
	team.Access = string(access.Level)
	team.Role = string(access.Role)
	team.Permissions = authz.RolePermissionStrings(access.Role)
}

// authorizeTeam loads the team and checks that the caller's role grants perm.
//
// It replaces the former verifyTeamOwnership, which keyed off the
// teams.owner_id column and so admitted only the owner. team_members.role is
// now the sole authority (epic #220): owner_id is referential data, kept in
// sync by TransferOwnership. Callers pass the permission the operation needs,
// which is what lets team.update admit admins while team.delete does not — the
// matrix decides, not this function.
//
// The returned team carries the caller's Role populated, as before, because
// callers marshal it back to the client.
func (s *TeamService) authorizeTeam(
	ctx context.Context, userID, teamID string, perm authz.Permission,
) (*models.Team, error) {
	team, err := s.teamRepo.GetByID(ctx, teamID)
	if err != nil {
		return nil, ErrTeamNotFound
	}

	var (
		resolvedAccess TeamAccess
		hasAccess      bool
	)
	if s.teamAccess != nil {
		access, accessErr := s.teamAccess.ResolveTeamAccess(ctx, userID, teamID)
		if accessErr != nil {
			return nil, fmt.Errorf("failed to resolve team access: %w", accessErr)
		}
		resolvedAccess = access
		hasAccess = true
		ctx = WithTeamAccess(ctx, access)
	}

	// Authorize rather than Can: it hands back the role it already resolved
	// (or reuses resolvedAccess from ctx above), so populating team fields
	// below costs no second lookup.
	role, err := s.authz.Authorize(ctx, userID, teamID, perm)
	if errors.Is(err, errNotTeamMember) {
		return nil, ErrTeamNotFound // the answer for an unknown ID
	}
	if err != nil {
		return nil, err
	}
	if hasAccess {
		setCallerAccess(team, resolvedAccess)
	} else {
		setCallerRole(team, role)
	}

	return team, nil
}

// GetTeam retrieves a team by ID for a member, manager, or share reader (#1706).
func (s *TeamService) GetTeam(ctx context.Context, userID, teamID string) (*models.Team, error) {
	team, access, err := s.resolveViewerTeam(ctx, userID, teamID)
	if err != nil {
		return nil, err
	}
	setCallerAccess(team, access)
	if s.teamShareRepo != nil && !team.IsPersonal && (access.IsMember() || access.IsManager()) {
		sharing, shareErr := s.teamShareRepo.GetForTeam(ctx, team.OrganizationID, team.ID)
		if shareErr != nil && !errors.Is(shareErr, repositories.ErrTeamNotFound) {
			return nil, fmt.Errorf("failed to get team sharing: %w", shareErr)
		}
		if sharing != nil {
			team.Sharing = &models.TeamSharingSummary{
				Mode:        sharing.Mode,
				TargetCount: len(sharing.TargetTeamIDs),
			}
		}
	}

	return team, nil
}

// resolveViewerTeam loads teamID and resolves the caller's view access
// (member, manager, share reader, or manager_shared).
func (s *TeamService) resolveViewerTeam(ctx context.Context, userID, teamID string) (*models.Team, TeamAccess, error) {
	team, err := s.teamRepo.GetByID(ctx, teamID)
	if err != nil {
		return nil, TeamAccess{}, fmt.Errorf("team not found")
	}
	if !contextkeys.CredentialAllowsOrganization(ctx, team.OrganizationID) {
		return nil, TeamAccess{}, fmt.Errorf("team not found")
	}

	if s.teamAccess != nil {
		access, accessErr := s.teamAccess.ResolveTeamAccess(ctx, userID, team.ID)
		if accessErr != nil {
			return nil, TeamAccess{}, fmt.Errorf("failed to resolve team access: %w", accessErr)
		}
		if access.Level == TeamAccessNone {
			return nil, TeamAccess{}, fmt.Errorf("team not found")
		}
		return team, access, nil
	}

	role, err := s.viewerRole(ctx, userID, team.ID)
	if err != nil {
		return nil, TeamAccess{}, fmt.Errorf("team not found")
	}
	level := TeamAccessMember
	if role == authz.RoleManager {
		level = TeamAccessManager
	}
	return team, TeamAccess{UserID: userID, TeamID: team.ID, Level: level, Role: role}, nil
}

// viewerRole returns the role of someone who may see the team itself: a member's
// own, or authz.RoleManager.
func (s *TeamService) viewerRole(ctx context.Context, userID, teamID string) (models.TeamMemberRole, error) {
	member, err := s.teamMemberRepo.GetByTeamAndUser(ctx, teamID, userID)
	if err == nil {
		if member.OrganizationStatus == models.OrganizationStatusSuspended {
			return "", repositories.ErrTeamMemberNotFound
		}
		return member.Role, nil
	}
	if !errors.Is(err, repositories.ErrTeamMemberNotFound) {
		return "", err
	}
	// Not a member, so only a manager can hold this. Allows, not Can: someone
	// looking for a team they cannot see is not a denial to record.
	manager, allowsErr := s.authz.Allows(ctx, userID, teamID, authz.TeamUpdate)
	if allowsErr != nil {
		return "", allowsErr
	}
	if !manager {
		return "", err
	}
	return authz.RoleManager, nil
}

// UpdateTeam updates an existing team
func (s *TeamService) UpdateTeam(
	ctx context.Context, userID, teamID string, req *models.UpdateTeamRequest,
) (*models.Team, error) {
	// Load the team and authorize: updating team details is Admin+ (epic #220).
	team, err := s.authorizeTeam(ctx, userID, teamID, authz.TeamUpdate)
	if err != nil {
		return nil, err
	}
	before := *team // the request below overwrites the loaded team in place
	write := s.teamRepo.Update

	// Update fields if provided
	if req.Name != nil && *req.Name != "" {
		team.Name = *req.Name

		// The slug follows the name. A personal team's needs no uniqueness: a
		// lookup finds only the caller's own.
		if newSlug := generateSlug(team.Name); newSlug != team.Slug {
			team.Slug = newSlug
			if !team.IsPersonal {
				write = func(ctx context.Context, team *models.Team) error {
					return s.writeWithUniqueSlug(ctx, team, s.teamRepo.Update)
				}
			}
		}
	}

	if req.Description != nil {
		team.Description = *req.Description
	}

	team.UpdatedAt = time.Now()

	if err := write(ctx, team); err != nil {
		s.logger.With(
			"service", logServiceVibeXPAPI,
			"component", logComponentTeamService,
			"user_id", userID,
			"team_id", teamID,
			"error", fmt.Sprintf("%+v", err),
		).Error("Failed to update team")
		return nil, fmt.Errorf("failed to update team: %w", err)
	}

	s.logger.With(
		"service", logServiceVibeXPAPI,
		"component", logComponentTeamService,
		"user_id", userID,
		"team_id", teamID,
	).
		Info("Team updated successfully")
	s.recordTeamEvent(ctx, userID, team, models.AuditOpTeamUpdated, teamChanges(&before, team))

	return team, nil
}

// DeleteTeam deletes a team, with protection for default and personal teams.
func (s *TeamService) DeleteTeam(ctx context.Context, userID, teamID string) error {
	team, err := s.authorizeTeam(ctx, userID, teamID, authz.TeamDelete)
	if err != nil {
		return err
	}

	if team.IsPersonal {
		return NewCannotDeletePersonalWorkspaceError(teamID)
	}

	// The owner has to remove the other members first. A manager does not: the
	// database removes the memberships together with the team.
	if team.Role != string(authz.RoleManager) {
		if err := s.checkTeamDeletable(ctx, userID, team); err != nil {
			return err
		}
	}

	// The repo scopes the delete by owner_id, so pass the team's owner rather
	// than the caller, who may be a manager.
	if err := s.teamRepo.Delete(ctx, team.OwnerID, teamID); err != nil {
		s.logger.With(
			"service", logServiceVibeXPAPI,
			"component", logComponentTeamService,
			"user_id", userID,
			"team_id", teamID,
			"error", fmt.Sprintf("%+v", err),
		).Error("Failed to delete team")
		return fmt.Errorf("failed to delete team: %w", err)
	}

	s.logger.With(
		"service", logServiceVibeXPAPI,
		"component", logComponentTeamService,
		"user_id", userID,
		"team_id", teamID,
	).
		Info("Team deleted successfully")
	s.recordTeamEvent(ctx, userID, team, models.AuditOpTeamDeleted, nil)

	return nil
}

// checkTeamDeletable checks that the team is not its owner's default team in its
// organization and has no other members. The owner's own membership goes with
// the team, not before it: the delete can still fail.
func (s *TeamService) checkTeamDeletable(ctx context.Context, ownerID string, team *models.Team) error {
	teamID := team.ID
	membership, err := s.orgRepo.GetMember(ctx, team.OrganizationID, ownerID)
	if err != nil {
		s.logger.With(
			"service", logServiceVibeXPAPI,
			"component", logComponentTeamService,
			"user_id", ownerID,
			"error", fmt.Sprintf("%+v", err),
		).Error("Failed to get organization member")
		return fmt.Errorf("failed to verify default team: %w", err)
	}

	if membership.DefaultTeamID != nil && *membership.DefaultTeamID == teamID {
		return fmt.Errorf("cannot delete default team")
	}

	members, err := s.teamMemberRepo.GetByTeamID(ctx, teamID)
	if err != nil {
		s.logger.With(
			"service", logServiceVibeXPAPI,
			"component", logComponentTeamService,
			"team_id", teamID,
			"error", fmt.Sprintf("%+v", err),
		).Warn("Failed to get team members for deletion validation")
		return nil
	}

	if len(members) > 1 {
		return NewTeamHasMembersError(teamID, len(members))
	}

	return nil
}

// IsUserMemberOfTeam reports whether the user has member access to the team. It
// asks AuthorizationService, so it gives the same answer as every other check.
func (s *TeamService) IsUserMemberOfTeam(ctx context.Context, userID, teamID string) (bool, error) {
	err := s.authz.IsMember(ctx, userID, teamID)
	if errors.Is(err, ErrPermissionDenied) {
		return false, nil
	}
	return err == nil, err
}

// GetTeamMembers retrieves all members of a team with detailed user information
func (s *TeamService) GetTeamMembers(
	ctx context.Context, userID, teamID string, page, pageSize int,
) (*models.TeamMembersListResponse, error) {
	// Verify user has access to the team (member, manager, or share reader)
	team, _, err := s.resolveViewerTeam(ctx, userID, teamID)
	if err != nil {
		return nil, err
	}

	// Get team members
	members, err := s.teamMemberRepo.GetByTeamID(ctx, teamID)
	if err != nil {
		s.logger.With(
			"service", logServiceVibeXPAPI,
			"component", logComponentTeamService,
			"user_id", userID,
			"team_id", teamID,
			"error", fmt.Sprintf("%+v", err),
		).Error("Failed to get team members")
		return nil, fmt.Errorf("failed to get team members: %w", err)
	}

	// Fetch user details for each member
	memberDetails := s.fetchMemberDetails(ctx, members, team.OwnerID == userID)

	// Apply pagination
	paginatedDetails := s.paginateMembers(memberDetails, page, pageSize)

	return &models.TeamMembersListResponse{
		Members:    paginatedDetails,
		TotalCount: len(memberDetails),
		Page:       page,
		PageSize:   pageSize,
	}, nil
}

// fetchMemberDetails fetches user details for each team member
func (s *TeamService) fetchMemberDetails(
	ctx context.Context, members []models.TeamMember, includeInvitationStatus bool,
) []models.TeamMemberDetail {
	memberDetails := make([]models.TeamMemberDetail, 0, len(members))
	for _, member := range members {
		user, userErr := s.userRepo.GetByID(ctx, member.UserID)
		if userErr != nil {
			s.logger.With(
				"service", logServiceVibeXPAPI,
				"component", logComponentTeamService,
				"user_id", member.UserID,
				"error", fmt.Sprintf("%+v", userErr),
			).Warn("Failed to get user details for team member")
			continue // Skip this member if user not found
		}

		detail := models.TeamMemberDetail{
			UserID:   member.UserID,
			Email:    user.Email,
			Name:     user.Name,
			Role:     string(member.Role),
			JoinedAt: member.CreatedAt.Format(time.RFC3339),
		}

		// If user is owner, include invitation status
		if includeInvitationStatus {
			// For now, we'll mark all as "accepted" since they're in team_members table
			status := "accepted"
			detail.InvitationStatus = &status
		}

		memberDetails = append(memberDetails, detail)
	}
	return memberDetails
}

// paginateMembers applies pagination to member details
func (s *TeamService) paginateMembers(
	memberDetails []models.TeamMemberDetail, page, pageSize int,
) []models.TeamMemberDetail {
	totalCount := len(memberDetails)
	start := (page - 1) * pageSize
	end := start + pageSize

	switch {
	case start > totalCount:
		return []models.TeamMemberDetail{}
	case end > totalCount:
		return memberDetails[start:]
	default:
		return memberDetails[start:end]
	}
}

// UpdateMemberRole changes a member's role between member and admin.
//
// Ownership is deliberately not reachable here: a team has exactly one owner
// and it moves only through TransferOwnership, so newRole is restricted to
// member|admin and the current owner's row is untouchable — otherwise an admin
// could demote the owner and take over the team.
func (s *TeamService) UpdateMemberRole(
	ctx context.Context, userID, teamID, targetUserID string, newRole models.TeamMemberRole,
) (*models.TeamMemberDetail, error) {
	if newRole != models.TeamMemberRoleMember && newRole != models.TeamMemberRoleAdmin {
		return nil, ErrInvalidMemberRole
	}

	team, err := s.authorizeTeam(ctx, userID, teamID, authz.MemberRoleUpdate)
	if err != nil {
		return nil, err
	}

	if team.OwnerID == targetUserID {
		return nil, ErrCannotChangeOwnerRole
	}
	oldRole := s.memberRoleForAudit(ctx, teamID, targetUserID)

	if updateErr := s.teamMemberRepo.UpdateRole(ctx, teamID, targetUserID, newRole); updateErr != nil {
		if errors.Is(updateErr, repositories.ErrTeamMemberNotFound) {
			return nil, updateErr
		}
		s.logger.With(
			"service", logServiceVibeXPAPI,
			"component", logComponentTeamService,
			"user_id", userID,
			"team_id", teamID,
			"member_id", targetUserID,
			"error", fmt.Sprintf("%+v", updateErr),
		).Error("Failed to update team member role")
		return nil, fmt.Errorf("failed to update team member role: %w", updateErr)
	}

	member, err := s.teamMemberRepo.GetByTeamAndUser(ctx, teamID, targetUserID)
	if err != nil {
		return nil, fmt.Errorf("failed to load updated team member: %w", err)
	}

	user, err := s.userRepo.GetByID(ctx, targetUserID)
	if err != nil {
		return nil, fmt.Errorf("failed to load updated team member's user: %w", err)
	}

	s.logger.With(
		"service", logServiceVibeXPAPI,
		"component", logComponentTeamService,
		"user_id", userID,
		"team_id", teamID,
		"member_id", targetUserID,
		"new_role", string(newRole),
	).Info("Team member role updated successfully")
	s.recordMemberEvent(ctx, userID, team, models.AuditOpTeamMemberRoleChanged,
		roleChange(targetUserID, user.Email, oldRole, member.Role))

	return &models.TeamMemberDetail{
		UserID:   member.UserID,
		Email:    user.Email,
		Name:     user.Name,
		Role:     string(member.Role),
		JoinedAt: member.CreatedAt.Format(time.RFC3339),
	}, nil
}

// TransferOwnership hands the team to another member, demoting the caller to
// admin. Owner-only per the matrix; the repository applies all three writes in
// one transaction.
func (s *TeamService) TransferOwnership(
	ctx context.Context, userID, teamID, newOwnerID string,
) (*models.Team, error) {
	team, err := s.authorizeTeam(ctx, userID, teamID, authz.OwnershipTransfer)
	if err != nil {
		return nil, err
	}

	// A personal workspace has exactly one member by construction, so there is
	// nobody to transfer to and the workspace must stay with its user.
	if team.IsPersonal {
		return nil, NewPersonalWorkspaceError(teamID)
	}

	if newOwnerID == team.OwnerID {
		return nil, ErrAlreadyTeamOwner
	}

	// Verify the target is a member before touching anything: the repository
	// would also catch this, but only after opening a transaction, and this
	// gives the handler a clean 404 instead of a rollback path.
	if _, err := s.teamMemberRepo.GetByTeamAndUser(ctx, teamID, newOwnerID); err != nil {
		if errors.Is(err, repositories.ErrTeamMemberNotFound) {
			return nil, err
		}
		return nil, fmt.Errorf("failed to verify new owner membership: %w", err)
	}

	if err := s.teamRepo.TransferOwnership(ctx, teamID, team.OwnerID, newOwnerID); err != nil {
		if errors.Is(err, repositories.ErrTeamNotFound) || errors.Is(err, repositories.ErrTeamMemberNotFound) {
			return nil, err
		}
		s.logger.With(
			"service", logServiceVibeXPAPI,
			"component", logComponentTeamService,
			"user_id", userID,
			"team_id", teamID,
			"new_owner_id", newOwnerID,
			"error", fmt.Sprintf("%+v", err),
		).Error("Failed to transfer team ownership")
		return nil, fmt.Errorf("failed to transfer team ownership: %w", err)
	}

	s.logger.With(
		"service", logServiceVibeXPAPI,
		"component", logComponentTeamService,
		"user_id", userID,
		"team_id", teamID,
		"new_owner_id", newOwnerID,
	).Info("Team ownership transferred successfully")

	s.recordTeamEvent(ctx, userID, team, models.AuditOpTeamOwnershipTransferred, map[string]any{
		"from_user_id": team.OwnerID, "to_user_id": newOwnerID,
	})

	// Reflect the post-transfer state: the caller is now an admin.
	team.OwnerID = newOwnerID
	setCallerRole(team, models.TeamMemberRoleAdmin)

	return team, nil
}

// RemoveTeamMember removes a member from a team
func (s *TeamService) RemoveTeamMember(ctx context.Context, userID, teamID, memberUserID string) error {
	// Load the team and authorize: removing members is Admin+ (epic #220).
	team, err := s.authorizeTeam(ctx, userID, teamID, authz.MemberRemove)
	if err != nil {
		return err
	}

	// Cannot remove the owner — this is what keeps an admin from removing the
	// one role above them.
	if team.OwnerID == memberUserID {
		return ErrCannotRemoveTeamOwner
	}
	removed := s.memberForAudit(ctx, teamID, memberUserID) // gone after the delete

	// Remove the member
	if err := s.teamMemberRepo.Delete(ctx, teamID, memberUserID); err != nil {
		s.logger.With(
			"service", logServiceVibeXPAPI,
			"component", logComponentTeamService,
			"user_id", userID,
			"team_id", teamID,
			"member_id", memberUserID,
			"error", fmt.Sprintf("%+v", err),
		).Error("Failed to remove team member")
		return fmt.Errorf("failed to remove team member: %w", err)
	}

	// Delete the departing member's comments in this team (app-level cascade;
	// their comments elsewhere are untouched). Best-effort: a failure is logged
	// but does not fail the completed removal.
	if s.commentRepo != nil {
		if _, err := s.commentRepo.DeleteByUser(ctx, teamID, memberUserID); err != nil {
			s.logger.With(
				"service", logServiceVibeXPAPI,
				"component", logComponentTeamService,
				"team_id", teamID,
				"member_id", memberUserID,
				"error", fmt.Sprintf("%+v", err),
			).Warn("Failed to delete comments for removed team member")
		}
	}

	s.logger.With(
		"service", logServiceVibeXPAPI,
		"component", logComponentTeamService,
		"user_id", userID,
		"team_id", teamID,
		"member_id", memberUserID,
	).Info("Team member removed successfully")
	s.recordMemberEvent(ctx, userID, team, models.AuditOpTeamMemberRemoved, removed)

	return nil
}

// ListTeams retrieves all teams the user is a member of alongside teams shared
// with them within their active or credential-bound organization, with
// pagination (#1708).
func (s *TeamService) ListTeams(
	ctx context.Context, userID string, page, pageSize int,
) (*models.TeamListResponse, error) {
	return s.listTeams(ctx, userID, "", page, pageSize)
}

// ListTeamsInOrganization is ListTeams for one organization (member teams plus
// teams shared with the caller inside that organization). Nothing is listed for
// an organization that the user is not in, that the request's credential cannot
// reach, or that does not exist, so the three look the same.
func (s *TeamService) ListTeamsInOrganization(
	ctx context.Context, userID, organizationID string, page, pageSize int,
) (*models.TeamListResponse, error) {
	if organizationID == "" {
		return nil, ErrOrganizationNotFound
	}
	return s.listTeams(ctx, userID, organizationID, page, pageSize)
}

// teamListOrganization returns the organization a team list has to stay in, ""
// for every one of the user: the requested one, else the one the credential is
// bound to. reachable is false when the credential is bound to another one.
func teamListOrganization(ctx context.Context, requested string) (organizationID string, reachable bool, err error) {
	bound, isBound := contextkeys.GetCredentialOrganization(ctx)
	if isBound && bound == "" {
		return "", false, ErrOrganizationNotFound
	}
	if requested == "" {
		return bound, true, nil
	}
	return requested, contextkeys.CredentialAllowsOrganization(ctx, requested), nil
}

func (s *TeamService) listTeams(
	ctx context.Context, userID, organizationID string, page, pageSize int,
) (*models.TeamListResponse, error) {
	if page < 1 {
		page = 1
	}
	if pageSize < 1 {
		pageSize = 20
	}
	if pageSize > 100 {
		pageSize = 100
	}

	offset := (page - 1) * pageSize

	organizationID, reachable, err := teamListOrganization(ctx, organizationID)
	if err != nil {
		return nil, err
	}
	if !reachable {
		return &models.TeamListResponse{Page: page, PageSize: pageSize}, nil
	}
	memberTeams, memberTotal, err := s.teamRepo.ListByUserID(ctx, userID, organizationID, pageSize, offset)
	if err != nil {
		s.logger.With(
			"service", logServiceVibeXPAPI,
			"component", logComponentTeamService,
			"user_id", userID,
			"error", fmt.Sprintf("%+v", err),
		).Error("Failed to list teams")
		return nil, fmt.Errorf("failed to list teams: %w", err)
	}

	s.describeForCaller(ctx, userID, memberTeams)

	teams := memberTeams
	totalCount := memberTotal

	if s.teamShareRepo != nil {
		sharedTeams, sharedTotal, shareErr := s.listSharedTeamsPage(
			ctx, userID, organizationID, pageSize, offset, memberTeams, memberTotal,
		)
		if shareErr != nil {
			return nil, shareErr
		}
		teams = append(teams, sharedTeams...)
		totalCount += sharedTotal
	}

	return &models.TeamListResponse{
		Teams:      teams,
		TotalCount: totalCount,
		Page:       page,
		PageSize:   pageSize,
	}, nil
}

// listSharedTeamsPage fetches the slice of shared-only teams that follow the
// member teams on the requested page, deduplicating against memberTeams as
// defense-in-depth and stamping each entry with access=shared, empty role, and
// empty permissions (#1708).
func (s *TeamService) listSharedTeamsPage(
	ctx context.Context, userID, organizationID string,
	pageSize, offset int, memberTeams []models.Team, memberTotal int,
) ([]models.Team, int, error) {
	sharedLimit := max(pageSize-len(memberTeams), 0)
	sharedOffset := 0
	if offset > memberTotal {
		sharedOffset = offset - memberTotal
	}

	sharedTeams, sharedTotal, err := s.teamShareRepo.ListSharedWithUser(
		ctx, userID, organizationID, sharedLimit, sharedOffset,
	)
	if err != nil {
		s.logger.With(
			"service", logServiceVibeXPAPI,
			"component", logComponentTeamService,
			"user_id", userID,
			"error", fmt.Sprintf("%+v", err),
		).Error("Failed to list shared teams")
		return nil, 0, fmt.Errorf("failed to list shared teams: %w", err)
	}

	if len(sharedTeams) == 0 {
		return nil, sharedTotal, nil
	}

	memberIDs := make(map[string]struct{}, len(memberTeams))
	for i := range memberTeams {
		memberIDs[memberTeams[i].ID] = struct{}{}
	}
	filtered := make([]models.Team, 0, len(sharedTeams))
	for i := range sharedTeams {
		if _, isMember := memberIDs[sharedTeams[i].ID]; isMember {
			continue
		}
		filtered = append(filtered, sharedTeams[i])
	}
	dropped := len(sharedTeams) - len(filtered)
	s.describeSharedForCaller(ctx, userID, filtered)

	return filtered, max(sharedTotal-dropped, len(filtered)), nil
}

// describeForCaller fills in what a team list says about each member team
// besides its own record: the caller's role/permissions/access and the number
// of members. A failed lookup leaves the least privileged role or 0.
func (s *TeamService) describeForCaller(ctx context.Context, userID string, teams []models.Team) {
	for i := range teams {
		// Get user's role in this team
		member, err := s.teamMemberRepo.GetByTeamAndUser(ctx, teams[i].ID, userID)
		if err != nil {
			s.logger.With(
				"service", logServiceVibeXPAPI,
				"component", logComponentTeamService,
				"team_id", teams[i].ID,
				"user_id", userID,
				"error", fmt.Sprintf("%+v", err),
			).Warn("Failed to get team member role, setting to member")
			setCallerRole(&teams[i], models.TeamMemberRoleMember)
		} else {
			setCallerRole(&teams[i], member.Role)
		}

		teams[i].MemberCount = s.teamMemberCount(ctx, teams[i].ID)
	}
}

// describeSharedForCaller stamps each shared-only team with access=shared,
// empty role, empty permissions, no sharing summary, and its member count.
func (s *TeamService) describeSharedForCaller(ctx context.Context, userID string, teams []models.Team) {
	for i := range teams {
		setCallerAccess(&teams[i], TeamAccess{
			UserID: userID,
			TeamID: teams[i].ID,
			Level:  TeamAccessShared,
		})
		teams[i].Sharing = nil
		teams[i].MemberCount = s.teamMemberCount(ctx, teams[i].ID)
	}
}

func (s *TeamService) teamMemberCount(ctx context.Context, teamID string) int {
	members, err := s.teamMemberRepo.GetByTeamID(ctx, teamID)
	if err != nil {
		s.logger.With(
			"service", logServiceVibeXPAPI,
			"component", logComponentTeamService,
			"team_id", teamID,
			"error", fmt.Sprintf("%+v", err),
		).Warn("Failed to get team members count, setting to 0")
		return 0
	}
	return len(members)
}

// generateSlug creates a URL-friendly slug from a name
func generateSlug(name string) string {
	slug := strings.ToLower(name)
	slug = strings.ReplaceAll(slug, " ", "-")
	// Remove special characters, keep only alphanumeric and hyphens
	var result strings.Builder
	for _, r := range slug {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '-' {
			result.WriteRune(r)
		}
	}
	slug = result.String()
	// Remove consecutive hyphens
	for strings.Contains(slug, "--") {
		slug = strings.ReplaceAll(slug, "--", "-")
	}
	// Trim leading and trailing hyphens
	slug = strings.Trim(slug, "-")
	slug = withSlugSuffix(slug, "")
	if slug == "" {
		slug = "team"
	}
	return slug
}

// withSlugSuffix appends suffix to slug, shortening slug so the result fits.
func withSlugSuffix(slug, suffix string) string {
	if limit := models.MaxTeamSlugLength - len(suffix); len(slug) > limit {
		slug = strings.TrimRight(slug[:limit], "-")
	}
	return slug + suffix
}

// slugWriteAttempts bounds how often a write is repeated when another request
// takes the chosen slug first.
const slugWriteAttempts = 5

// writeWithUniqueSlug derives team's slug from its name, unique among the
// organization's shared teams, and writes the team. The database has the last
// word: if another request took the slug meanwhile, it picks the next one.
func (s *TeamService) writeWithUniqueSlug(
	ctx context.Context, team *models.Team, write func(context.Context, *models.Team) error,
) error {
	return writeTeamWithUniqueSlug(ctx, s.teamRepo, team, write)
}

// writeTeamWithUniqueSlug is TeamService.writeWithUniqueSlug over any team
// repository, for the services that turn something else into a team (#1747).
func writeTeamWithUniqueSlug(
	ctx context.Context, teams repositories.TeamRepository, team *models.Team,
	write func(context.Context, *models.Team) error,
) error {
	var err error
	for range slugWriteAttempts {
		if team.Slug, err = uniqueTeamSlug(ctx, teams, team); err != nil {
			return err
		}
		if err = write(ctx, team); !errors.Is(err, repositories.ErrTeamSlugTaken) {
			return err
		}
	}
	return err
}

// uniqueTeamSlug returns the slug of team's name, with the first free numeric
// suffix if another shared team of the organization has it or it is the one
// reserved for personal teams.
func uniqueTeamSlug(ctx context.Context, teams repositories.TeamRepository, team *models.Team) (string, error) {
	base := generateSlug(team.Name)
	slug := base
	for i := 1; i <= 100; i++ {
		if slug != models.PersonalTeamSlug {
			taken, err := teams.IsSlugTaken(ctx, team.OrganizationID, slug, team.ID)
			if err != nil {
				return "", err
			}
			if !taken {
				return slug, nil
			}
		}
		slug = withSlugSuffix(base, fmt.Sprintf("-%d", i))
	}
	return withSlugSuffix(base, fmt.Sprintf("-%d", time.Now().UnixNano())), nil
}

// GetTeamStats returns team-wide resource counts for the team analytics page.
// Team membership is validated by the caller (the handler) before this runs, so
// this is a thin pass-through to the repository.
func (s *TeamService) GetTeamStats(ctx context.Context, teamID string) (*models.TeamStatsResponse, error) {
	stats, err := s.teamRepo.GetTeamStats(ctx, teamID)
	if err != nil {
		return nil, fmt.Errorf("failed to get team stats: %w", err)
	}
	return stats, nil
}

// GetTeamResourceCreationMetrics returns sparse per-day creation counts per
// resource type (prompts, artifacts, blueprints, memories, projects) for the
// team, counting rows created at or after `since`. The handler zero-fills the
// result into a continuous daily series. Team membership is validated by the
// caller before this runs.
func (s *TeamService) GetTeamResourceCreationMetrics(
	ctx context.Context, teamID string, since time.Time,
) ([]models.TeamResourceCreationCount, error) {
	counts, err := s.teamRepo.GetTeamResourceCreationMetrics(ctx, teamID, since)
	if err != nil {
		return nil, fmt.Errorf("failed to get team resource creation metrics: %w", err)
	}
	return counts, nil
}

// GetTeamFeedCreationMetrics returns sparse per-day creation counts for feeds and
// feed_items belonging to the team, counting rows created at or after `since`. The
// handler zero-fills the result into a continuous daily series. Team membership is
// validated by the caller before this runs.
func (s *TeamService) GetTeamFeedCreationMetrics(
	ctx context.Context, teamID string, since time.Time,
) ([]models.TeamFeedCreationCount, error) {
	counts, err := s.teamRepo.GetTeamFeedCreationMetrics(ctx, teamID, since)
	if err != nil {
		return nil, fmt.Errorf("failed to get team feed creation metrics: %w", err)
	}
	return counts, nil
}
