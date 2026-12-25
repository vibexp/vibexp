package services

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"strings"
	"time"

	"github.com/vibexp/vibexp/internal/authz"
	"github.com/vibexp/vibexp/internal/models"
	"github.com/vibexp/vibexp/internal/repositories"
	"github.com/vibexp/vibexp/pkg/events"
)

// MaxMemoryTitleLength is the documented `maxLength` of `memories.title` in
// schemas/memories.yaml, in runes, matching the varchar(255) column added by
// migration 017.
const MaxMemoryTitleLength = 255

// ErrInvalidMemoryTitle is returned by a create/update whose `title` exceeds
// MaxMemoryTitleLength. Like ErrInvalidLabels it is a sentinel rather than a
// handler-side check because the six MCP write tools call the services, so the
// documented limit has to be enforced where both transports pass -- the
// `validate:` struct tags on this domain are inert (nothing calls
// validate.Struct on it) and the generated binder ignores `maxLength`.
var ErrInvalidMemoryTitle = errors.New("invalid title")

// validateMemoryTitle rejects an over-long title. A nil title (absent, or an
// explicit null) is valid: the field is optional and nullable.
//
// The length is measured on the TRIMMED value, because that is what
// normalizeMemoryTitle stores -- measuring the raw string would 400 a title
// that fits the column perfectly well once its stray whitespace is gone.
func validateMemoryTitle(title *string) error {
	if title == nil {
		return nil
	}
	if n := len([]rune(strings.TrimSpace(*title))); n > MaxMemoryTitleLength {
		return fmt.Errorf("%w: title may be at most %d characters, got %d",
			ErrInvalidMemoryTitle, MaxMemoryTitleLength, n)
	}
	return nil
}

// normalizeMemoryTitle collapses an empty or whitespace-only title to nil, so a
// memory is either genuinely titled or `title: null` -- never `""`, which the
// SPA would render as a blank heading instead of falling back to the first
// markdown heading.
func normalizeMemoryTitle(title *string) *string {
	if title == nil {
		return nil
	}
	trimmed := strings.TrimSpace(*title)
	if trimmed == "" {
		return nil
	}
	return &trimmed
}

type MemoryService struct {
	repo              repositories.MemoryRepository
	teamService       TeamServiceInterface
	authz             AuthorizationServiceInterface
	eventManager      events.EventPublisher
	contentVersionSvc ContentVersionServiceInterface
	commentRepo       repositories.CommentRepository
	relationRepo      repositories.RelationRepository
	freshnessClearer  FreshnessClearer
	freshnessRepo     repositories.ResourceFreshnessRepository
	statuses          statusValidator
	projectRepo       repositories.ProjectRepository
	logger            *slog.Logger
}

// Ensure MemoryService implements MemoryServiceInterface
var _ MemoryServiceInterface = (*MemoryService)(nil)

// MemoryServiceDeps groups the dependencies injected into MemoryService.
// Wire fills it via wire.Struct (see the container ProviderSet).
type MemoryServiceDeps struct {
	Repo              repositories.MemoryRepository
	TeamService       TeamServiceInterface
	Authz             AuthorizationServiceInterface
	EventManager      events.EventPublisher
	ContentVersionSvc ContentVersionServiceInterface
	CommentRepo       repositories.CommentRepository
	RelationRepo      repositories.RelationRepository
	FreshnessClearer  FreshnessClearer
	FreshnessRepo     repositories.ResourceFreshnessRepository
	ProjectRepo       repositories.ProjectRepository
	Logger            *slog.Logger
	// StatusCatalog resolves the team's custom statuses (#1266). Without one
	// the service accepts the system statuses only.
	StatusCatalog StatusCatalogServiceInterface
}

// NewMemoryService creates a new MemoryService.
func NewMemoryService(deps MemoryServiceDeps) *MemoryService {
	return &MemoryService{
		repo:              deps.Repo,
		teamService:       deps.TeamService,
		authz:             deps.Authz,
		eventManager:      deps.EventManager,
		contentVersionSvc: deps.ContentVersionSvc,
		commentRepo:       deps.CommentRepo,
		relationRepo:      deps.RelationRepo,
		freshnessClearer:  deps.FreshnessClearer,
		freshnessRepo:     deps.FreshnessRepo,
		projectRepo:       deps.ProjectRepo,
		logger:            deps.Logger,
		statuses:          statusValidator{catalog: deps.StatusCatalog},
	}
}

type MemoryFilters struct {
	// Freshness narrows the list to stale resources ("stale") or is empty for
	// no freshness filtering (issue #735).
	Freshness string
	Search    string
	// Labels narrows the list to resources carrying at least one of these
	// labels, from the comma-separated `labels` query parameter (issue #910).
	Labels []string
	// MetadataFilter is the parsed `metadata` query parameter (epic #519).
	MetadataFilter repositories.MetadataFilter
	Status         *string
	UserID         string
	TeamID         string
	ProjectID      *string
	SortBy         string
	SortOrder      string
	Page           int
	Limit          int
}

func (s *MemoryService) CreateMemory(
	ctx context.Context, userID, teamID string, req *models.CreateMemoryRequest,
) (*models.Memory, error) {
	// Only authorization takes the caller's ctx; the rest stays as before (#1541).
	bgCtx := context.Background()

	// Creating a resource is open to any team member (epic #220), but the caller
	// must still BE one — the middleware proves tenancy, this proves the role.
	if authzErr := s.authz.Can(ctx, userID, teamID, authz.ResourceCreate); authzErr != nil {
		return nil, authzErr
	}

	// Reject an over-limit label list before anything else: the documented
	// maxItems/maxLength are enforced nowhere else (issue #910).
	if err := validateLabels(req.Labels); err != nil {
		return nil, err
	}
	if err := validateMemoryTitle(req.Title); err != nil {
		return nil, err
	}
	// Status is checked here so the MCP tools get the REST answer (#912),
	// against the team's own catalog (#1266).
	if err := s.statuses.ValidateOptional(
		bgCtx, teamID, models.StatusResourceTypeMemory, req.Status,
	); err != nil {
		return nil, err
	}

	// Checked here so that the MCP tool is covered too, not only the REST handler.
	if err := checkProjectInTeam(
		bgCtx, s.projectRepo, s.logger, userID, teamID, req.ProjectID,
	); err != nil {
		return nil, err
	}

	// Default to active when no status is supplied (mirrors artifact create).
	status := models.MemoryStatusActive
	if req.Status != nil && *req.Status != "" {
		status = *req.Status
	}

	// A legacy client (the SPA and every pre-#910 MCP client) still sends its
	// taxonomy as metadata.tags; fold it into labels so the "no tags key in
	// memory metadata" invariant holds for old and new clients alike.
	labels, metadata, _ := foldLegacyMemoryTags(req.Labels, req.Metadata)

	now := time.Now()
	memory := &models.Memory{
		UserID:    userID,
		TeamID:    teamID,
		ProjectID: req.ProjectID,
		Title:     normalizeMemoryTitle(req.Title),
		Text:      req.Text,
		Status:    status,
		Metadata:  metadata,
		Labels:    labels,
		CreatedAt: now,
		UpdatedAt: now,
	}

	if memory.Metadata == nil {
		memory.Metadata = make(map[string]interface{})
	}

	if err := s.writeMemory(bgCtx, memory, s.repo.Create); err != nil {
		return nil, err
	}

	// Publish memory created event using project_id as project identifier
	if s.eventManager != nil {
		// The event payloads carry a plain string; "" means untitled, which is
		// exactly what the embedding context header treats as "no header".
		event := events.NewMemoryCreatedEvent(
			memory.ID, memory.UserID, memory.ProjectID, derefString(memory.Title), memory.Text, memory.CreatedAt)
		if err := s.eventManager.Publish(bgCtx, event); err != nil {
			s.logger.With("error", err).Warn("Failed to publish memory created event")
		}
	}

	return memory, nil
}

func (s *MemoryService) GetMemory(userID, teamID, memoryID string) (*models.Memory, error) {
	ctx := context.Background()
	return s.repo.GetByID(ctx, userID, teamID, memoryID)
}

func (s *MemoryService) ListMemories(userID string, filters MemoryFilters) (*models.MemoryListResponse, error) {
	ctx := context.Background()

	if filters.Page == 0 {
		filters.Page = 1
	}
	if filters.Limit == 0 {
		filters.Limit = 50
	}

	// An unknown status filter is rejected rather than answered with an empty
	// page: a typo and "nothing has that status" must not look alike (#1266).
	if err := s.statuses.ValidateOptional(
		ctx, filters.TeamID, models.StatusResourceTypeMemory, filters.Status,
	); err != nil {
		return nil, err
	}

	repoFilters := repositories.MemoryFilters{
		Freshness:      freshnessFilter(filters.Freshness),
		Search:         filters.Search,
		MetadataFilter: filters.MetadataFilter,
		Labels:         filters.Labels,
		Status:         filters.Status,
		TeamID:         filters.TeamID,
		ProjectID:      filters.ProjectID,
		SortBy:         filters.SortBy,
		SortOrder:      filters.SortOrder,
		Page:           filters.Page,
		Limit:          filters.Limit,
	}

	memories, totalCount, err := s.repo.List(ctx, userID, repoFilters)
	if err != nil {
		return nil, err
	}

	totalPages := int(math.Ceil(float64(totalCount) / float64(filters.Limit)))

	return &models.MemoryListResponse{
		Memories:   memories,
		TotalCount: totalCount,
		Page:       filters.Page,
		PerPage:    filters.Limit,
		TotalPages: totalPages,
	}, nil
}

func (s *MemoryService) UpdateMemory(
	ctx context.Context, userID, teamID, memoryID string, req *models.UpdateMemoryRequest,
) (*models.Memory, error) {
	// Only authorization takes the caller's ctx; the rest stays as before (#1541).
	bgCtx := context.Background()

	// Get existing memory (team-scoped — enforces tenancy)
	memory, err := s.repo.GetByID(bgCtx, userID, teamID, memoryID)
	if err != nil {
		return nil, err
	}

	return s.applyAndPersistMemoryUpdate(ctx, userID, memory, req, models.ActorTypeHuman, nil)
}

// applyAndPersistMemoryUpdate applies the update request to an already-loaded memory,
// snapshots the pre-update text when it changed, persists the memory, and publishes the
// updated event. The memory must already have been loaded through an authorization-enforcing
// team-scoped lookup. actorType and changeSummary describe the content-version snapshot:
// human edits pass (ActorTypeHuman, nil); a restore passes (ActorTypeSystem, "Restored Version N").
// changeSummary is an internal snapshot attribute only — it is never read from
// UpdateMemoryRequest, so the memory update API exposes no user-facing change-summary field
// (parity with artifacts and blueprints). The memory's Text field is the versioned content.
// applyMemoryUpdates copies the provided fields onto the memory. TeamID is
// deliberately absent: it is immutable, so team reassignment cannot happen
// through an update.
func applyMemoryUpdates(memory *models.Memory, req *models.UpdateMemoryRequest) {
	if req.Text != nil {
		memory.Text = *req.Text
	}
	// Three-state title (issue #911): an absent key leaves it alone, an explicit
	// null clears it, a value sets it. OptionalString is what carries the
	// difference; a *string would collapse the first two.
	if req.Title.Set {
		memory.Title = normalizeMemoryTitle(req.Title.Value)
	}
	labels, metadata, hasTaxonomy := foldLegacyMemoryTags(req.Labels, req.Metadata)
	if req.Metadata != nil {
		memory.Metadata = metadata
	}
	if hasTaxonomy {
		memory.Labels = labels
	}
	if req.ProjectID != nil {
		// The loaded resource came from the DETAIL read, which resolves `project`
		// via a LEFT JOIN (#929). Moving the resource to another project invalidates
		// that summary, so drop it rather than answer with a `project` that
		// contradicts the `project_id` beside it. The next detail GET re-resolves it.
		memory.ProjectID = *req.ProjectID
		memory.Project = nil
	}
	// An empty status is treated as "unchanged" (omitempty parity), so a partial
	// update never clears an existing status back to the default.
	if req.Status != nil && *req.Status != "" {
		memory.Status = *req.Status
	}

	memory.UpdatedAt = time.Now()
}

func (s *MemoryService) applyAndPersistMemoryUpdate(
	ctx context.Context, userID string, memory *models.Memory, req *models.UpdateMemoryRequest,
	actorType string, changeSummary *string,
) (*models.Memory, error) {
	// Any member may update any memory, including another member's (epic #220
	// decision D1 — uniform update). No behavior change: this domain already
	// allowed it; the rule now simply says so.
	//
	// Gated HERE rather than in UpdateMemory so RestoreMemoryVersion — which
	// reaches this helper directly and is just as much a write — cannot slip past
	// it. Same placement as the artifact/blueprint helpers.
	if authzErr := s.authz.Can(ctx, userID, memory.TeamID, authz.ResourceUpdateAny); authzErr != nil {
		return nil, authzErr
	}

	// Only authorization takes the caller's ctx; the rest stays as before (#1541).
	bgCtx := context.Background()

	// Reject an over-limit label list before anything else: the documented
	// maxItems/maxLength are enforced nowhere else (issue #910).
	if err := validateLabels(req.Labels); err != nil {
		return nil, err
	}
	if err := validateMemoryTitle(req.Title.Value); err != nil {
		return nil, err
	}
	// Status is checked here so the MCP tools get the REST answer (#912),
	// against the catalog of the memory's own team (#1266).
	if err := s.statuses.ValidateOptional(
		bgCtx, memory.TeamID, models.StatusResourceTypeMemory, req.Status,
	); err != nil {
		return nil, err
	}

	if err := checkProjectMove(
		bgCtx, s.projectRepo, s.logger, userID, memory.TeamID, memory.ProjectID, req.ProjectID,
	); err != nil {
		return nil, err
	}

	// Note: team_id cannot be changed via update (removed from UpdateMemoryRequest)
	// Team reassignment is forbidden to prevent cross-team resource moves

	// Snapshot the prior text before the update mutates it, so a version history is
	// built whenever the text actually changes.
	oldContent := memory.Text

	applyMemoryUpdates(memory, req)

	// Best-effort content-version snapshot: record the pre-update text when it changed.
	// A snapshot failure must not fail the update (mirrors event publishing).
	if s.contentVersionSvc != nil && oldContent != memory.Text {
		if err := s.contentVersionSvc.SnapshotIfChanged(bgCtx, SnapshotRequest{
			ResourceType:  "memory",
			ResourceID:    memory.ID,
			TeamID:        memory.TeamID,
			UserID:        userID,
			OldContent:    oldContent,
			NewContent:    memory.Text,
			ChangeSummary: changeSummary,
			ActorType:     actorType,
			Origin:        req.WriteOrigin,
		}); err != nil {
			s.logger.With("error", err).Warn("Failed to snapshot memory content version")
		}
	}

	if err := s.writeMemory(bgCtx, memory, s.repo.Update); err != nil {
		return nil, err
	}

	clearFreshnessAfterEdit(bgCtx, s.freshnessClearer, s.logger,
		memory.TeamID, "memory", memory.ID)

	// Publish memory updated event using project_id as project identifier
	if s.eventManager != nil {
		event := events.NewMemoryUpdatedEvent(
			memory.ID, memory.UserID, memory.ProjectID, derefString(memory.Title), memory.Text, memory.UpdatedAt)
		if err := s.eventManager.Publish(bgCtx, event); err != nil {
			s.logger.With("error", err).Warn("Failed to publish memory updated event")
		}
	}

	return memory, nil
}

// ListMemoryVersions returns the content-version history for a memory, newest-first.
// The memory is loaded through the authorization-enforcing team-scoped lookup before its
// versions are read; the resolved memory's TeamID scopes the version query.
func (s *MemoryService) ListMemoryVersions(
	userID, teamID, memoryID string,
) ([]*models.ContentVersion, error) {
	ctx := context.Background()
	memory, err := s.repo.GetByID(ctx, userID, teamID, memoryID)
	if err != nil {
		return nil, err
	}
	return s.contentVersionSvc.ListVersions(ctx, memory.TeamID, "memory", memory.ID)
}

// GetMemoryVersion returns a single content version of a memory by version number.
func (s *MemoryService) GetMemoryVersion(
	userID, teamID, memoryID string, versionNumber int,
) (*models.ContentVersion, error) {
	ctx := context.Background()
	memory, err := s.repo.GetByID(ctx, userID, teamID, memoryID)
	if err != nil {
		return nil, err
	}
	return s.contentVersionSvc.GetVersion(ctx, memory.TeamID, "memory", memory.ID, versionNumber)
}

// RestoreMemoryVersion restores a memory's text to the given version by applying it through
// the shared update path, which snapshots the pre-restore text as a new version.
func (s *MemoryService) RestoreMemoryVersion(
	ctx context.Context, userID, teamID, memoryID string, versionNumber int, origin *models.WriteOrigin,
) (*models.Memory, error) {
	// Only authorization takes the caller's ctx; the rest stays as before (#1541).
	bgCtx := context.Background()
	memory, err := s.repo.GetByID(bgCtx, userID, teamID, memoryID)
	if err != nil {
		return nil, err
	}

	target, err := s.contentVersionSvc.Restore(bgCtx, memory.TeamID, "memory", memory.ID, versionNumber)
	if err != nil {
		return nil, err
	}

	// A restore is a system-authored edit: the pre-restore text is snapshotted with a
	// default "Restored Version N" summary so the timeline reads clearly.
	restoreSummary := fmt.Sprintf("Restored Version %d", versionNumber)
	return s.applyAndPersistMemoryUpdate(
		ctx, userID, memory, &models.UpdateMemoryRequest{Text: &target, WriteOrigin: origin},
		models.ActorTypeSystem, &restoreSummary,
	)
}

func (s *MemoryService) DeleteMemory(ctx context.Context, userID, teamID, memoryID string) error {
	// Only authorization takes the caller's ctx; the rest stays as before (#1541).
	bgCtx := context.Background()

	// Fetch first to learn who created the memory: delete is own-vs-any (members
	// delete only what they authored; Admin+ delete anyone's), and the repository
	// no longer carries that decision in its SQL. This fetch is also what now
	// surfaces a missing memory.
	memory, err := s.repo.GetByID(bgCtx, userID, teamID, memoryID)
	if err != nil {
		return err
	}

	if authzErr := s.authz.CanActOnResource(
		ctx, userID, teamID, memory.UserID,
		authz.ResourceDeleteOwn, authz.ResourceDeleteAny,
	); authzErr != nil {
		return authzErr
	}

	if err := s.repo.Delete(bgCtx, userID, teamID, memoryID); err != nil {
		return err
	}

	s.deleteMemoryComments(bgCtx, teamID, memoryID)
	s.deleteMemoryRelations(bgCtx, teamID, memoryID)
	s.deleteMemoryFreshness(bgCtx, teamID, memoryID)

	return nil
}

// deleteMemoryComments removes a memory's comments after it is deleted.
// Best-effort: a failure is logged but does not fail the completed delete.
func (s *MemoryService) deleteMemoryComments(ctx context.Context, teamID, memoryID string) {
	if s.commentRepo == nil {
		return
	}
	if _, err := s.commentRepo.DeleteByResource(
		ctx, teamID, models.CommentResourceTypeMemory, memoryID,
	); err != nil {
		s.logger.With(
			"service", "memory",
			"team_id", teamID,
			"memory_id", memoryID,
			"error", fmt.Sprintf("%+v", err),
		).Warn("Failed to delete comments for deleted memory")
	}
}

// deleteMemoryRelations removes every relation the memory appears on (either
// endpoint) after it is deleted. Best-effort, like the comment cascade.
func (s *MemoryService) deleteMemoryRelations(ctx context.Context, teamID, memoryID string) {
	if s.relationRepo == nil {
		return
	}
	if _, err := s.relationRepo.DeleteByResource(
		ctx, teamID, models.RelationResourceTypeMemory, memoryID,
	); err != nil {
		s.logger.With(
			"service", "memory",
			"team_id", teamID,
			"memory_id", memoryID,
			"error", fmt.Sprintf("%+v", err),
		).Warn("Failed to delete relations for deleted memory")
	}
}

// deleteMemoryFreshness clears a memory's freshness state after it is deleted.
// resource_freshness.resource_id carries no FK — one column cannot reference
// four resource tables — so this cascade is the only thing that removes the
// row; without it the state outlives its resource forever (#762). Best-effort,
// like the comment and relation cascades above.
//
// It deliberately writes NO freshness audit entry. The audit log is read as
// the history OF a resource, so an entry whose subject no longer exists cannot
// be rendered and would surface in the analytics reads (#734) as activity. If
// deletion ever needs to be visible it belongs in a resource-lifecycle log.
//
// The repository method is not team-scoped (resource ids are UUIDs and unique
// across teams); teamID is carried only for the log line.
func (s *MemoryService) deleteMemoryFreshness(ctx context.Context, teamID, memoryID string) {
	if s.freshnessRepo == nil {
		return
	}
	if _, err := s.freshnessRepo.DeleteByResource(ctx, "memory", memoryID); err != nil {
		s.logger.With(
			"service", "memory",
			"team_id", teamID,
			"memory_id", memoryID,
			"error", fmt.Sprintf("%+v", err),
		).Warn("Failed to clear freshness state for deleted memory")
	}
}

// writeMemory runs the repository's Create or Update and then confirms the
// status the memory now carries: a custom status deleted while the write was
// in flight is replaced by the default, in the row and in memory (#1332). An
// update rewrites the whole row, so this applies whether or not the request
// set the status.
func (s *MemoryService) writeMemory(
	ctx context.Context, memory *models.Memory, write func(context.Context, *models.Memory) error,
) error {
	if err := write(ctx, memory); err != nil {
		return err
	}
	return s.statuses.ConfirmAfterWrite(
		ctx, s.logger, memory.TeamID, models.StatusResourceTypeMemory, memory.ID, &memory.Status)
}
