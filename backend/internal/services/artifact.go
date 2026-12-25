package services

import (
	"context"
	"fmt"
	"log/slog"
	"math"
	"time"

	"github.com/vibexp/vibexp/internal/authz"
	"github.com/vibexp/vibexp/internal/models"
	"github.com/vibexp/vibexp/internal/repositories"
	"github.com/vibexp/vibexp/pkg/events"
)

type ArtifactService struct {
	repo              repositories.ArtifactRepository
	projectRepo       repositories.ProjectRepository
	teamService       TeamServiceInterface
	authz             AuthorizationServiceInterface
	eventManager      events.EventPublisher
	contentVersionSvc ContentVersionServiceInterface
	commentRepo       repositories.CommentRepository
	relationRepo      repositories.RelationRepository
	freshnessClearer  FreshnessClearer
	freshnessRepo     repositories.ResourceFreshnessRepository
	statuses          statusValidator
	logger            *slog.Logger
}

// Ensure ArtifactService implements ArtifactServiceInterface
var _ ArtifactServiceInterface = (*ArtifactService)(nil)

// ArtifactServiceDeps groups the dependencies injected into ArtifactService.
type ArtifactServiceDeps struct {
	Repo              repositories.ArtifactRepository
	ProjectRepo       repositories.ProjectRepository
	TeamService       TeamServiceInterface
	Authz             AuthorizationServiceInterface
	EventManager      events.EventPublisher
	Logger            *slog.Logger
	ContentVersionSvc ContentVersionServiceInterface
	CommentRepo       repositories.CommentRepository
	RelationRepo      repositories.RelationRepository
	FreshnessClearer  FreshnessClearer
	FreshnessRepo     repositories.ResourceFreshnessRepository
	// StatusCatalog resolves the team's custom statuses (#1266). Without one
	// the service accepts the system statuses only.
	StatusCatalog StatusCatalogServiceInterface
}

func NewArtifactService(deps ArtifactServiceDeps) *ArtifactService {
	return &ArtifactService{
		repo:              deps.Repo,
		projectRepo:       deps.ProjectRepo,
		teamService:       deps.TeamService,
		authz:             deps.Authz,
		eventManager:      deps.EventManager,
		contentVersionSvc: deps.ContentVersionSvc,
		commentRepo:       deps.CommentRepo,
		relationRepo:      deps.RelationRepo,
		freshnessClearer:  deps.FreshnessClearer,
		freshnessRepo:     deps.FreshnessRepo,
		logger:            deps.Logger,
		statuses:          statusValidator{catalog: deps.StatusCatalog},
	}
}

type ArtifactFilters struct {
	// Freshness narrows the list to stale resources ("stale") or is empty for
	// no freshness filtering (issue #735).
	Freshness string
	ProjectID string
	Status    string
	Type      string
	TeamID    string
	Search    string
	SortBy    string
	SortOrder string
	// Labels narrows the list to resources carrying at least one of these
	// labels, from the comma-separated `labels` query parameter (issue #910).
	Labels []string
	// MetadataFilter is the parsed `metadata` query parameter (epic #519).
	MetadataFilter repositories.MetadataFilter
	Page           int
	Limit          int

	// Locked narrows the list by lock state (issue #1288): true returns only
	// locked resources, false only unlocked ones, nil applies no filter.
	Locked *bool
}

// validateAndResolveTeamID validates team membership and returns the final team ID to use
func (s *ArtifactService) validateAndResolveTeamID(
	ctx context.Context, userID, defaultTeamID string, requestedTeamID *string,
) (string, error) {
	if requestedTeamID == nil || *requestedTeamID == "" {
		return defaultTeamID, nil
	}

	if s.teamService == nil {
		return *requestedTeamID, nil
	}

	isMember, err := s.teamService.IsUserMemberOfTeam(ctx, userID, *requestedTeamID)
	if err != nil {
		s.logger.With(
			"user_id", userID,
			"team_id", *requestedTeamID,
			"error", fmt.Sprintf("%+v", err),
		).
			Error("Failed to validate team membership")
		return "", fmt.Errorf("failed to validate team membership")
	}

	if !isMember {
		s.logger.With(
			"user_id", userID,
			"team_id", *requestedTeamID,
		).
			Warn("User attempted to create artifact in team they are not a member of")
		return "", fmt.Errorf("user is not a member of the specified team")
	}

	return *requestedTeamID, nil
}

// buildArtifactFromRequest assembles a new artifact, applying the defaults the
// API leaves optional (status, type, metadata).
func buildArtifactFromRequest(
	userID, teamID string, req *models.CreateArtifactRequest,
) *models.Artifact {
	status := req.Status
	if status == "" {
		status = models.ArtifactStatusActive
	}

	artifactType := req.Type
	if artifactType == "" {
		artifactType = "general"
	}

	metadata := req.Metadata
	if metadata == nil {
		metadata = make(map[string]interface{})
	}

	now := time.Now()
	return &models.Artifact{
		ProjectID:   req.ProjectID,
		Slug:        req.Slug,
		UserID:      userID,
		TeamID:      teamID,
		Content:     req.Content,
		Title:       req.Title,
		Description: req.Description,
		Status:      status,
		Type:        artifactType,
		Metadata:    metadata,
		Labels:      normalizeLabels(req.Labels),
		CreatedAt:   now,
		UpdatedAt:   now,
	}
}

func (s *ArtifactService) CreateArtifact(
	ctx context.Context,
	userID, teamID string, req *models.CreateArtifactRequest,
) (*models.Artifact, error) {
	// Only authorization takes the caller's ctx; the rest stays as before (#1541).
	bgCtx := context.Background()

	// Reject an over-limit label list before anything else: the documented
	// maxItems/maxLength are enforced nowhere else (issue #910).
	if err := validateLabels(req.Labels); err != nil {
		return nil, err
	}

	// Validate and resolve team ID
	finalTeamID, err := s.validateAndResolveTeamID(bgCtx, userID, teamID, nil)
	if err != nil {
		return nil, err
	}

	// Creating a resource is open to any team member (epic #220). Authorize the
	// RESOLVED team — that is where the artifact actually lands.
	if authzErr := s.authz.Can(ctx, userID, finalTeamID, authz.ResourceCreate); authzErr != nil {
		return nil, authzErr
	}

	// Status is checked here so the MCP tools get the REST answer (#912), and
	// against the RESOLVED team's catalog, after the authorization above: the
	// rejection lists that team's custom statuses (#1266).
	if statusErr := s.statuses.Validate(
		bgCtx, finalTeamID, models.StatusResourceTypeArtifact, req.Status,
	); statusErr != nil {
		return nil, statusErr
	}

	if projErr := checkProjectInTeam(
		bgCtx, s.projectRepo, s.logger, userID, finalTeamID, req.ProjectID,
	); projErr != nil {
		return nil, projErr
	}

	artifact := buildArtifactFromRequest(userID, finalTeamID, req)

	if err = s.insertArtifact(bgCtx, artifact); err != nil {
		return nil, err
	}

	// Publish artifact created event
	if s.eventManager != nil {
		event := events.NewArtifactCreatedEvent(events.ArtifactCreatedPayload{
			ArtifactID:  artifact.ID,
			UserID:      artifact.UserID,
			ProjectName: artifact.ProjectID,
			Slug:        artifact.Slug,
			Title:       artifact.Title,
			Description: artifact.Description,
			Type:        artifact.Type,
			Body:        artifact.Content,
			CreatedAt:   artifact.CreatedAt,
		})
		if err := s.eventManager.Publish(bgCtx, event); err != nil {
			s.logger.With("error", err).Warn("Failed to publish artifact created event")
		}
	}

	return artifact, nil
}

func (s *ArtifactService) GetArtifactByProjectIDAndSlug(userID, projectID, slug string) (*models.Artifact, error) {
	// Search across all user's teams
	artifact, err := s.repo.GetByProjectIDAndSlugCrossTeam(context.Background(), userID, projectID, slug)
	if err != nil {
		s.logger.With(
			"service", "artifact",
			"user_id", userID,
			"project_id", projectID,
			"slug", slug,
			"error", fmt.Sprintf("%+v", err),
		).Error("Failed to get artifact")
		return nil, err
	}

	return artifact, nil
}

// GetArtifactByProjectIDAndSlugInTeam retrieves an artifact scoped to a single team the
// user belongs to. Unlike GetArtifactByProjectIDAndSlug (which spans all of the user's
// teams), this enforces that the artifact lives in teamID, so a caller cannot reach an
// artifact in another of their teams by supplying a different team_id.
func (s *ArtifactService) GetArtifactByProjectIDAndSlugInTeam(
	userID, teamID, projectID, slug string,
) (*models.Artifact, error) {
	artifact, err := s.repo.GetByProjectIDAndSlug(context.Background(), userID, teamID, projectID, slug)
	if err != nil {
		s.logger.With(
			"service", "artifact",
			"user_id", userID,
			"team_id", teamID,
			"project_id", projectID,
			"slug", slug,
			"error", fmt.Sprintf("%+v", err),
		).Error("Failed to get artifact (team-scoped)")
		return nil, err
	}

	return artifact, nil
}

// GetArtifactByIDInTeam retrieves an artifact by its id, scoped to a single team the
// user belongs to. It backs the attachment owner authorizer for owner_type="artifact":
// the universal attachments endpoint carries the artifact id as owner_id, so access is
// verified by the same team-membership boundary as GetArtifactByProjectIDAndSlugInTeam.
func (s *ArtifactService) GetArtifactByIDInTeam(
	userID, teamID, artifactID string,
) (*models.Artifact, error) {
	artifact, err := s.repo.GetByID(context.Background(), userID, teamID, artifactID)
	if err != nil {
		s.logger.With(
			"service", "artifact",
			"user_id", userID,
			"team_id", teamID,
			"artifact_id", artifactID,
			"error", fmt.Sprintf("%+v", err),
		).Error("Failed to get artifact by id (team-scoped)")
		return nil, err
	}

	return artifact, nil
}

func (s *ArtifactService) ListArtifacts(userID string, filters ArtifactFilters) (*models.ArtifactListResponse, error) {
	// An unknown status filter is rejected rather than answered with an empty
	// page: a typo and "nothing has that status" must not look alike (#1266).
	if err := s.statuses.Validate(
		context.Background(), filters.TeamID, models.StatusResourceTypeArtifact, filters.Status,
	); err != nil {
		return nil, err
	}

	// Convert service filters to repository filters
	var projectID *string
	if filters.ProjectID != "" {
		projectID = &filters.ProjectID
	}

	var status *string
	if filters.Status != "" {
		status = &filters.Status
	}

	var artifactType *string
	if filters.Type != "" {
		artifactType = &filters.Type
	}

	repoFilters := repositories.ArtifactFilters{
		Freshness:      freshnessFilter(filters.Freshness),
		ProjectID:      projectID,
		Status:         status,
		Type:           artifactType,
		TeamID:         filters.TeamID,
		Search:         filters.Search,
		SortBy:         filters.SortBy,
		SortOrder:      filters.SortOrder,
		MetadataFilter: filters.MetadataFilter,
		Labels:         filters.Labels,
		Page:           filters.Page,
		Limit:          filters.Limit,

		Locked: filters.Locked,
	}

	artifacts, totalCount, err := s.repo.List(context.Background(), userID, repoFilters)
	if err != nil {
		s.logger.With(
			"service", "artifact",
			"user_id", userID,
			"error", fmt.Sprintf("%+v", err),
		).
			Error("Failed to list artifacts")
		return nil, err
	}

	// Calculate pagination
	totalPages := int(math.Ceil(float64(totalCount) / float64(filters.Limit)))

	return &models.ArtifactListResponse{
		Artifacts:  artifacts,
		TotalCount: totalCount,
		Page:       filters.Page,
		PerPage:    filters.Limit,
		TotalPages: totalPages,
	}, nil
}

func (s *ArtifactService) ListArtifactsByProject(
	userID, projectID string, filters ArtifactFilters,
) (*models.ArtifactListResponse, error) {
	filters.ProjectID = projectID
	return s.ListArtifacts(userID, filters)
}

// ListArtifactsByProjectCrossTeam lists artifacts for a project across all teams the user owns.
// No TeamID is required — uses user_id ownership (mirrors GetArtifactByProjectIDAndSlug semantics).
func (s *ArtifactService) ListArtifactsByProjectCrossTeam(
	userID, projectID string, filters ArtifactFilters,
) (*models.ArtifactListResponse, error) {
	var projectIDPtr *string
	if projectID != "" {
		projectIDPtr = &projectID
	}

	var status *string
	if filters.Status != "" {
		status = &filters.Status
	}

	var artifactType *string
	if filters.Type != "" {
		artifactType = &filters.Type
	}

	repoFilters := repositories.ArtifactFilters{
		Freshness:      freshnessFilter(filters.Freshness),
		ProjectID:      projectIDPtr,
		Status:         status,
		Type:           artifactType,
		Search:         filters.Search,
		SortBy:         filters.SortBy,
		SortOrder:      filters.SortOrder,
		MetadataFilter: filters.MetadataFilter,
		Labels:         filters.Labels,
		Page:           filters.Page,
		Limit:          filters.Limit,

		Locked: filters.Locked,
	}

	artifacts, totalCount, err := s.repo.ListCrossTeam(context.Background(), userID, repoFilters)
	if err != nil {
		s.logger.With(
			"service", "artifact",
			"user_id", userID,
			"project_id", projectID,
			"error", fmt.Sprintf("%+v", err),
		).Error("Failed to list artifacts (cross-team)")
		return nil, err
	}

	totalPages := int(math.Ceil(float64(totalCount) / float64(filters.Limit)))

	return &models.ArtifactListResponse{
		Artifacts:  artifacts,
		TotalCount: totalCount,
		Page:       filters.Page,
		PerPage:    filters.Limit,
		TotalPages: totalPages,
	}, nil
}

// applyArtifactUpdates applies update request fields to the artifact
func applyArtifactUpdates(artifact *models.Artifact, req *models.UpdateArtifactRequest) {
	if req.ProjectID != nil {
		// The loaded resource came from the DETAIL read, which resolves `project`
		// via a LEFT JOIN (#929). Moving the resource to another project invalidates
		// that summary, so drop it rather than answer with a `project` that
		// contradicts the `project_id` beside it. The next detail GET re-resolves it.
		artifact.ProjectID = *req.ProjectID
		artifact.Project = nil
	}
	if req.Slug != nil {
		artifact.Slug = *req.Slug
	}
	if req.Title != nil {
		artifact.Title = *req.Title
	}
	if req.Description != nil {
		artifact.Description = *req.Description
	}
	if req.Content != nil {
		artifact.Content = *req.Content
	}
	// An empty status is "unchanged", never a clear: `status` is a REQUIRED
	// response field constrained to ArtifactStatus, so writing "" would put a
	// value on the wire that neither generated client has a union member for
	// (#912). Same rule as applyMemoryUpdates.
	if req.Status != nil && *req.Status != "" {
		artifact.Status = *req.Status
	}
	if req.Type != nil {
		artifact.Type = *req.Type
	}
	if req.Metadata != nil {
		artifact.Metadata = req.Metadata
	}
	if req.Labels != nil {
		artifact.Labels = normalizeLabels(req.Labels)
	}
	artifact.UpdatedAt = time.Now()
}

//nolint:gocyclo // Artifact update requires validation of multiple optional fields
func (s *ArtifactService) UpdateArtifactByProjectIDAndSlug(
	ctx context.Context,
	userID, projectID, slug string, req *models.UpdateArtifactRequest,
) (*models.Artifact, error) {
	// First check if the artifact exists and get current data (across all user's teams)
	artifact, err := s.GetArtifactByProjectIDAndSlug(userID, projectID, slug)
	if err != nil {
		return nil, err
	}

	return s.applyAndPersistArtifactUpdate(ctx, userID, artifact, req, models.ActorTypeHuman)
}

// UpdateArtifactByProjectIDAndSlugInTeam updates an artifact scoped to a single team the
// user belongs to. Unlike UpdateArtifactByProjectIDAndSlug (which spans all of the user's
// teams), this enforces that the artifact lives in teamID before applying the update.
func (s *ArtifactService) UpdateArtifactByProjectIDAndSlugInTeam(
	ctx context.Context,
	userID, teamID, projectID, slug string, req *models.UpdateArtifactRequest,
) (*models.Artifact, error) {
	artifact, err := s.GetArtifactByProjectIDAndSlugInTeam(userID, teamID, projectID, slug)
	if err != nil {
		return nil, err
	}

	return s.applyAndPersistArtifactUpdate(ctx, userID, artifact, req, models.ActorTypeHuman)
}

// applyAndPersistArtifactUpdate applies the update request to an already-loaded artifact,
// persists it, and publishes the updated event. The artifact must already have been loaded
// through an authorization-enforcing lookup.
func (s *ArtifactService) applyAndPersistArtifactUpdate(
	ctx context.Context,
	userID string, artifact *models.Artifact, req *models.UpdateArtifactRequest, actorType string,
) (*models.Artifact, error) {
	// Any member may update any artifact, including another member's (epic #220
	// decision D1). Gated here rather than at the entry points so both the
	// team-scoped and cross-team lookups, and version restore, all funnel through
	// one check. artifact.TeamID is the artifact's own team.
	if authzErr := s.authz.Can(
		ctx, userID, artifact.TeamID, authz.ResourceUpdateAny,
	); authzErr != nil {
		return nil, authzErr
	}

	// A locked artifact keeps its frozen fields (#1289). A restore reaches here
	// with only the content set, so it stays allowed.
	if lockErr := guardLockedArtifactUpdate(artifact, req); lockErr != nil {
		return nil, lockErr
	}

	// Reject an over-limit label list before anything else: the documented
	// maxItems/maxLength are enforced nowhere else (issue #910).
	if err := validateLabels(req.Labels); err != nil {
		return nil, err
	}

	// Only authorization takes the caller's ctx; the rest stays as before (#1541).
	bgCtx := context.Background()

	// Status is checked here so the MCP tools get the REST answer (#912),
	// against the catalog of the artifact's own team (#1266).
	if err := s.statuses.ValidateOptional(
		bgCtx, artifact.TeamID, models.StatusResourceTypeArtifact, req.Status,
	); err != nil {
		return nil, err
	}

	if err := checkProjectMove(
		bgCtx, s.projectRepo, s.logger, userID, artifact.TeamID, artifact.ProjectID, req.ProjectID,
	); err != nil {
		return nil, err
	}

	// Note: team_id cannot be changed via update (removed from UpdateArtifactRequest)
	// Team reassignment is forbidden to prevent cross-team resource moves

	// Snapshot the prior content before the update mutates it, so a version
	// history is built whenever the content actually changes.
	oldContent := artifact.Content

	// Apply updates
	applyArtifactUpdates(artifact, req)

	// Best-effort content-version snapshot: record the pre-update content when it
	// changed. A snapshot failure must not fail the update (mirrors event publishing).
	if s.contentVersionSvc != nil && oldContent != artifact.Content {
		if err := s.contentVersionSvc.SnapshotIfChanged(bgCtx, SnapshotRequest{
			ResourceType:  "artifact",
			ResourceID:    artifact.ID,
			TeamID:        artifact.TeamID,
			UserID:        userID,
			OldContent:    oldContent,
			NewContent:    artifact.Content,
			ChangeSummary: req.ChangeSummary,
			ActorType:     actorType,
			Origin:        req.WriteOrigin,
		}); err != nil {
			s.logger.With("error", err).Warn("Failed to snapshot artifact content version")
		}
	}

	if err := s.saveArtifact(bgCtx, userID, artifact); err != nil {
		return nil, err
	}

	clearFreshnessAfterEdit(bgCtx, s.freshnessClearer, s.logger,
		artifact.TeamID, "artifact", artifact.ID)

	s.publishArtifactUpdatedEvent(bgCtx, artifact)

	return artifact, nil
}

// publishArtifactUpdatedEvent emits the artifact-updated event (best-effort; a
// publish failure is logged, never fatal). Extracted to keep the update path
// within the function-length budget, mirroring publishBlueprintUpdatedEvent.
func (s *ArtifactService) publishArtifactUpdatedEvent(ctx context.Context, artifact *models.Artifact) {
	if s.eventManager == nil {
		return
	}

	event := events.NewArtifactUpdatedEvent(events.ArtifactUpdatedPayload{
		ArtifactID:  artifact.ID,
		UserID:      artifact.UserID,
		ProjectName: artifact.ProjectID,
		Slug:        artifact.Slug,
		Title:       artifact.Title,
		Description: artifact.Description,
		Type:        artifact.Type,
		Body:        artifact.Content,
		UpdatedAt:   artifact.UpdatedAt,
	})
	if err := s.eventManager.Publish(ctx, event); err != nil {
		s.logger.With("error", err).Warn("Failed to publish artifact updated event")
	}
}

func (s *ArtifactService) DeleteArtifactByProjectIDAndSlug(
	ctx context.Context, userID, teamID, projectID, slug string,
) error {
	// Resolve team-scoped (by membership, not creator user_id) so an Admin/Owner can
	// reach another member's artifact and the delete.own/delete.any authorization below
	// actually runs — the owner-scoped getter returned 404 first, making delete.any dead (#258).
	artifact, err := s.GetArtifactByProjectIDAndSlugInTeam(userID, teamID, projectID, slug)
	if err != nil {
		return err
	}

	// Only authorization takes the caller's ctx; the rest stays as before (#1541).
	bgCtx := context.Background()

	// Delete is own-vs-any: members delete only what they authored, Admin+ delete
	// anyone's. The repository no longer carries that decision in its SQL.
	if authzErr := s.authz.CanActOnResource(
		ctx, userID, artifact.TeamID, artifact.UserID,
		authz.ResourceDeleteOwn, authz.ResourceDeleteAny,
	); authzErr != nil {
		return authzErr
	}

	// A locked artifact cannot be deleted by anyone, owners and admins included
	// (#1289); it has to be unlocked first.
	if lockErr := guardLockedDelete(models.RelationResourceTypeArtifact, artifact.Lock); lockErr != nil {
		return lockErr
	}

	err = s.repo.Delete(bgCtx, userID, artifact.TeamID, artifact.ID)
	if err != nil {
		s.logger.With(
			"service", "artifact",
			"user_id", userID,
			"project_id", projectID,
			"slug", slug,
			"error", fmt.Sprintf("%+v", err),
		).Error("Failed to delete artifact")
		return err
	}

	s.deleteArtifactComments(bgCtx, artifact.TeamID, artifact.ID)
	s.deleteArtifactRelations(bgCtx, artifact.TeamID, artifact.ID)
	s.deleteArtifactFreshness(bgCtx, artifact.TeamID, artifact.ID)

	return nil
}

// deleteArtifactComments removes an artifact's comments after it is deleted.
// Best-effort (like attachment/embedding cleanup): a failure is logged but does
// not fail the already-completed artifact delete.
func (s *ArtifactService) deleteArtifactComments(ctx context.Context, teamID, artifactID string) {
	if s.commentRepo == nil {
		return
	}
	if _, err := s.commentRepo.DeleteByResource(
		ctx, teamID, models.CommentResourceTypeArtifact, artifactID,
	); err != nil {
		s.logger.With(
			"service", "artifact",
			"team_id", teamID,
			"artifact_id", artifactID,
			"error", fmt.Sprintf("%+v", err),
		).Warn("Failed to delete comments for deleted artifact")
	}
}

// deleteArtifactRelations removes every relation the artifact appears on (either
// endpoint) after it is deleted. Best-effort, like the comment cascade.
func (s *ArtifactService) deleteArtifactRelations(ctx context.Context, teamID, artifactID string) {
	if s.relationRepo == nil {
		return
	}
	if _, err := s.relationRepo.DeleteByResource(
		ctx, teamID, models.RelationResourceTypeArtifact, artifactID,
	); err != nil {
		s.logger.With(
			"service", "artifact",
			"team_id", teamID,
			"artifact_id", artifactID,
			"error", fmt.Sprintf("%+v", err),
		).Warn("Failed to delete relations for deleted artifact")
	}
}

// deleteArtifactFreshness clears an artifact's freshness state after it is
// deleted. resource_freshness.resource_id carries no FK — one column cannot
// reference four resource tables — so this cascade is the only thing that
// removes the row; without it the state outlives its resource forever (#762).
// Best-effort, like the comment and relation cascades above.
//
// It deliberately writes NO freshness audit entry. The audit log is read as
// the history OF a resource, so an entry whose subject no longer exists cannot
// be rendered and would surface in the analytics reads (#734) as activity. If
// deletion ever needs to be visible it belongs in a resource-lifecycle log.
//
// The repository method is not team-scoped (resource ids are UUIDs and unique
// across teams); teamID is carried only for the log line.
func (s *ArtifactService) deleteArtifactFreshness(ctx context.Context, teamID, artifactID string) {
	if s.freshnessRepo == nil {
		return
	}
	if _, err := s.freshnessRepo.DeleteByResource(ctx, "artifact", artifactID); err != nil {
		s.logger.With(
			"service", "artifact",
			"team_id", teamID,
			"artifact_id", artifactID,
			"error", fmt.Sprintf("%+v", err),
		).Warn("Failed to clear freshness state for deleted artifact")
	}
}

// ListArtifactVersionsInTeam returns the content-version history for a team-scoped
// artifact, newest-first. The artifact is loaded through the authorization-enforcing
// team-scoped lookup before its versions are read.
func (s *ArtifactService) ListArtifactVersionsInTeam(
	userID, teamID, projectID, slug string,
) ([]*models.ContentVersion, error) {
	artifact, err := s.GetArtifactByProjectIDAndSlugInTeam(userID, teamID, projectID, slug)
	if err != nil {
		return nil, err
	}
	return s.contentVersionSvc.ListVersions(context.Background(), teamID, "artifact", artifact.ID)
}

// GetArtifactVersionInTeam returns a single content version of a team-scoped artifact.
func (s *ArtifactService) GetArtifactVersionInTeam(
	userID, teamID, projectID, slug string, versionNumber int,
) (*models.ContentVersion, error) {
	artifact, err := s.GetArtifactByProjectIDAndSlugInTeam(userID, teamID, projectID, slug)
	if err != nil {
		return nil, err
	}
	return s.contentVersionSvc.GetVersion(context.Background(), teamID, "artifact", artifact.ID, versionNumber)
}

// RestoreArtifactVersionInTeam restores a team-scoped artifact's content to the given
// version by applying it through the normal update path, which snapshots the pre-restore
// content as a new version.
func (s *ArtifactService) RestoreArtifactVersionInTeam(
	ctx context.Context,
	userID, teamID, projectID, slug string, versionNumber int, origin *models.WriteOrigin,
) (*models.Artifact, error) {
	artifact, err := s.GetArtifactByProjectIDAndSlugInTeam(userID, teamID, projectID, slug)
	if err != nil {
		return nil, err
	}

	target, err := s.contentVersionSvc.Restore(context.Background(), teamID, "artifact", artifact.ID, versionNumber)
	if err != nil {
		return nil, err
	}

	// A restore is a system-authored edit: the pre-restore content is snapshotted with a
	// default "Restored Version N" summary so the timeline reads clearly.
	restoreSummary := fmt.Sprintf("Restored Version %d", versionNumber)
	return s.applyAndPersistArtifactUpdate(ctx, userID, artifact, &models.UpdateArtifactRequest{
		Content:       &target,
		ChangeSummary: &restoreSummary,
		WriteOrigin:   origin,
	}, models.ActorTypeSystem)
}

func (s *ArtifactService) GetArtifactStats(userID, teamID string) (*models.ArtifactStatsResponse, error) {
	stats, err := s.repo.GetStats(context.Background(), userID, teamID)
	if err != nil {
		s.logger.With(
			"service", "artifact",
			"user_id", userID,
			"team_id", teamID,
			"error", fmt.Sprintf("%+v", err),
		).
			Error("Failed to get artifact stats")
		return nil, err
	}

	return stats, nil
}

// insertArtifact stores a new artifact and then confirms the status it stored:
// a custom status deleted while the insert was in flight is replaced by the
// default, in the row and in artifact (#1332).
func (s *ArtifactService) insertArtifact(ctx context.Context, artifact *models.Artifact) error {
	if err := s.repo.Create(ctx, artifact); err != nil {
		s.logger.With(
			"service", "artifact",
			"error", fmt.Sprintf("%+v", err),
		).Error("Failed to create artifact")
		return err
	}
	return s.statuses.ConfirmAfterWrite(
		ctx, s.logger, artifact.TeamID, models.StatusResourceTypeArtifact, artifact.ID, &artifact.Status)
}

// saveArtifact is insertArtifact for an update. The update rewrites the whole
// row, so the status is confirmed whether or not the request set it.
func (s *ArtifactService) saveArtifact(ctx context.Context, userID string, artifact *models.Artifact) error {
	if err := s.repo.Update(ctx, artifact); err != nil {
		s.logger.With(
			"service", "artifact",
			"user_id", userID,
			"project_id", artifact.ProjectID,
			"slug", artifact.Slug,
			"error", fmt.Sprintf("%+v", err),
		).Error("Failed to update artifact")
		return err
	}
	return s.statuses.ConfirmAfterWrite(
		ctx, s.logger, artifact.TeamID, models.StatusResourceTypeArtifact, artifact.ID, &artifact.Status)
}
