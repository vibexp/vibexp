package services

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/samber/lo"

	"github.com/vibexp/vibexp/internal/authz"
	"github.com/vibexp/vibexp/internal/models"
	"github.com/vibexp/vibexp/internal/repositories"
	"github.com/vibexp/vibexp/pkg/events"
)

// escapedAtSentinel temporarily replaces escaped "@@" sequences during prompt
// rendering so they survive reference expansion before being restored as "@".
const escapedAtSentinel = "\x00ESCAPED_AT\x00"

var (
	// placeholderRegex matches a {{placeholder_key}} pattern.
	placeholderRegex = regexp.MustCompile(`\{\{([^}]+)\}\}`)
)

type PromptService struct {
	repo              repositories.PromptRepository
	refRepo           repositories.PromptReferenceRepository
	teamShareRepo     repositories.TeamShareRepository
	teamAccess        TeamAccessResolver
	promptShareRepo   repositories.PromptShareRepository
	userRepo          repositories.UserRepository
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

// Ensure PromptService implements PromptServiceInterface
var _ PromptServiceInterface = (*PromptService)(nil)

// PromptServiceDeps groups the dependencies injected into PromptService.
type PromptServiceDeps struct {
	Repo              repositories.PromptRepository
	RefRepo           repositories.PromptReferenceRepository
	TeamShareRepo     repositories.TeamShareRepository
	TeamAccess        TeamAccessResolver
	PromptShareRepo   repositories.PromptShareRepository
	UserRepo          repositories.UserRepository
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

func NewPromptService(deps PromptServiceDeps) *PromptService {
	return &PromptService{
		repo:              deps.Repo,
		refRepo:           deps.RefRepo,
		teamShareRepo:     deps.TeamShareRepo,
		teamAccess:        deps.TeamAccess,
		promptShareRepo:   deps.PromptShareRepo,
		userRepo:          deps.UserRepo,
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

type PromptFilters struct {
	// Freshness narrows the list to stale resources ("stale") or is empty for
	// no freshness filtering (issue #735).
	Freshness string
	Status    string
	Search    string
	UserID    string
	TeamID    string
	MCPExpose *bool
	IsShared  *bool
	Labels    []string
	ProjectID *string
	SortBy    string
	SortOrder string
	Page      int
	Limit     int

	// ExcludeStatuses drops prompts carrying any of the listed statuses; empty
	// means no exclusion. It is not validated against the status catalog: it
	// is set by the server itself (MCP prompt exposure), never from a request.
	ExcludeStatuses []string

	// Locked narrows the list by lock state (issue #1288): true returns only
	// locked resources, false only unlocked ones, nil applies no filter.
	Locked *bool
}

// publishPromptCreatedEvent publishes a prompt.created event with rendered body
func (s *PromptService) publishPromptCreatedEvent(ctx context.Context, prompt *models.Prompt) {
	if s.eventManager == nil {
		return
	}

	// Fetch user email for the event payload
	userEmail := ""
	if s.userRepo != nil {
		user, err := s.userRepo.GetByID(ctx, prompt.UserID)
		if err != nil {
			s.logger.With("error", err).Warn("Failed to fetch user email for prompt created event")
		} else {
			userEmail = user.Email
		}
	}

	// Render the prompt body to resolve all @references and {{placeholders}}
	renderedBody, err := s.RenderPromptBody(prompt.TeamID, prompt.Body)
	if err != nil {
		s.logger.With(
			"prompt_id", prompt.ID,
			"error", fmt.Sprintf("%+v", err),
		).
			Warn("Failed to render prompt for event, sending raw body instead")
		renderedBody = prompt.Body
	}

	event := events.NewPromptCreatedEvent(events.PromptCreatedPayload{
		PromptID:    prompt.ID,
		UserID:      prompt.UserID,
		Email:       userEmail,
		ProjectName: "default",
		Slug:        prompt.Slug,
		Title:       prompt.Name,
		Description: prompt.Description,
		Body:        renderedBody,
		CreatedAt:   prompt.CreatedAt,
	})
	if err := s.eventManager.Publish(ctx, event); err != nil {
		s.logger.With("error", err).Warn("Failed to publish prompt created event")
	}
}

// resolvePromptStatus validates a create request's status against the team's
// prompt statuses and applies the documented default. It runs in the SERVICE
// so the MCP tools get the same rejection the REST handlers give (#912), and
// before the project lookup because it needs nothing but the team.
func (s *PromptService) resolvePromptStatus(ctx context.Context, teamID, status string) (string, error) {
	if err := s.statuses.Validate(ctx, teamID, models.StatusResourceTypePrompt, status); err != nil {
		return "", err
	}
	if status == "" {
		return models.PromptStatusDraft, nil
	}
	return status, nil
}

// CreatePrompt creates a prompt in teamID. Only its authorization check takes
// the caller's ctx; the rest stays on a background context, as before (#1541).
func (s *PromptService) CreatePrompt(
	ctx context.Context, userID, teamID string, req *models.CreatePromptRequest) (*models.Prompt, error) {
	bgCtx := context.Background()

	// Team ID comes from URL path and is already validated by middleware
	finalTeamID := teamID

	// Creating a resource is open to any team member (epic #220), but the caller
	// must still BE one — the middleware proves tenancy, this proves the role
	// grants the action. Checked before the project validation below so an
	// unauthorized caller cannot probe which projects exist.
	if authzErr := s.authz.Can(ctx, userID, finalTeamID, authz.ResourceCreate); authzErr != nil {
		return nil, authzErr
	}

	status, err := s.resolvePromptStatus(bgCtx, finalTeamID, req.Status)
	if err != nil {
		return nil, err
	}

	// Validate that the project exists and belongs to the prompt's team
	if err := s.validateProjectInTeam(bgCtx, userID, finalTeamID, req.ProjectID); err != nil {
		return nil, err
	}

	// Default mcp_expose to true if not specified
	mcpExpose := true
	if req.MCPExpose != nil {
		mcpExpose = *req.MCPExpose
	}

	// Initialize labels, default to empty array if not provided
	labels := req.Labels
	if labels == nil {
		labels = []string{}
	}

	prompt := &models.Prompt{
		Name:        req.Name,
		Slug:        req.Slug,
		Description: req.Description,
		Body:        req.Body,
		UserID:      userID,
		TeamID:      finalTeamID,
		ProjectID:   req.ProjectID,
		Status:      status,
		MCPExpose:   mcpExpose,
		Labels:      labels,
		CreatedAt:   time.Now(),
		UpdatedAt:   time.Now(),
	}

	if err := s.writePrompt(bgCtx, prompt, s.repo.Create, "Failed to create prompt"); err != nil {
		return nil, err
	}

	// Extract and store references from the prompt body
	if err := s.updatePromptReferences(bgCtx, prompt.TeamID, prompt.ID, prompt.Body); err != nil {
		s.logger.With("error", err).Warn("Failed to update prompt references")
		// Don't fail the creation, just log the warning
	}

	// Publish prompt created event with rendered body
	s.publishPromptCreatedEvent(bgCtx, prompt)

	s.logger.With(
		"prompt_id", prompt.ID,
		"user_id", userID,
		"slug", prompt.Slug,
	).Info("Prompt created successfully")

	return prompt, nil
}

func (s *PromptService) GetPrompt(userID, teamID, promptID string) (*models.Prompt, error) {
	ctx := context.Background()

	prompt, err := s.repo.GetByID(ctx, userID, teamID, promptID)
	if err != nil {
		s.logger.With("error", err).Error("Failed to get prompt")
		return nil, err
	}

	return prompt, nil
}

func (s *PromptService) GetPromptBySlug(userID, teamID, slug string) (*models.Prompt, error) {
	ctx := context.Background()

	prompt, err := s.repo.GetBySlug(ctx, userID, teamID, slug)
	if err != nil {
		// Check if this is a "not found" error
		if errors.Is(err, repositories.ErrPromptNotFound) {
			s.logger.With(
				"user_id", userID,
				"team_id", teamID,
				"slug", slug,
			).Warn("Prompt not found by slug")
			// Propagate the sentinel so handlers can errors.Is it to a 404.
			return nil, repositories.ErrPromptNotFound
		}

		// For other errors (database errors, etc.), log as ERROR
		s.logger.With(
			"user_id", userID,
			"team_id", teamID,
			"slug", slug,
			"error", fmt.Sprintf("%+v", err),
		).
			Error("Failed to get prompt by slug")
		return nil, err
	}

	return prompt, nil
}

func (s *PromptService) ListPrompts(userID string, filters PromptFilters) (*models.PromptListResponse, error) {
	ctx := context.Background()

	if filters.Page < 1 {
		filters.Page = 1
	}
	if filters.Limit < 1 || filters.Limit > 100 {
		filters.Limit = 20
	}

	// An unknown status filter is rejected rather than answered with an empty
	// page: a typo and "nothing has that status" must not look alike (#1266).
	if err := s.statuses.Validate(
		ctx, filters.TeamID, models.StatusResourceTypePrompt, filters.Status,
	); err != nil {
		return nil, err
	}

	// Convert service filters to repository filters
	repoFilters := repositories.PromptFilters{
		Freshness: freshnessFilter(filters.Freshness),
		Status:    filters.Status,
		Search:    filters.Search,
		TeamID:    filters.TeamID,
		MCPExpose: filters.MCPExpose,
		IsShared:  filters.IsShared,
		Labels:    filters.Labels,
		ProjectID: filters.ProjectID,
		SortBy:    filters.SortBy,
		SortOrder: filters.SortOrder,
		Page:      filters.Page,
		Limit:     filters.Limit,

		ExcludeStatuses: filters.ExcludeStatuses,

		Locked: filters.Locked,
	}

	prompts, totalCount, err := s.repo.List(ctx, userID, repoFilters)
	if err != nil {
		s.logger.With("error", err).Error("Failed to list prompts")
		return nil, fmt.Errorf("failed to list prompts: %w", err)
	}

	totalPages := int(math.Ceil(float64(totalCount) / float64(filters.Limit)))

	return &models.PromptListResponse{
		Prompts:    prompts,
		TotalCount: totalCount,
		Page:       filters.Page,
		PerPage:    filters.Limit,
		TotalPages: totalPages,
	}, nil
}

func (s *PromptService) UpdatePromptBySlug(
	ctx context.Context,
	userID, teamID, slug string, req *models.UpdatePromptRequest,
) (*models.Prompt, error) {
	existingPrompt, err := s.GetPromptBySlug(userID, teamID, slug)
	if err != nil {
		return nil, err
	}

	return s.UpdatePrompt(ctx, userID, teamID, existingPrompt.ID, req)
}

func (s *PromptService) UpdatePrompt(
	ctx context.Context,
	userID, teamID, promptID string, req *models.UpdatePromptRequest,
) (*models.Prompt, error) {
	return s.updatePromptInternal(ctx, userID, teamID, promptID, req, models.ActorTypeHuman, nil)
}

// updatePromptInternal applies an update request to a prompt, snapshotting the prior raw Body
// template as a content version when the body changed, then persisting and publishing the
// updated event. actorType and changeSummary describe the snapshot: human edits pass
// (ActorTypeHuman, nil); a restore passes (ActorTypeSystem, "Restored Version N").
// changeSummary is an internal snapshot attribute only — it is never read from
// UpdatePromptRequest, so the prompt update API exposes no user-facing change-summary field
// (parity with artifacts/blueprints/memory). The versioned content is the raw Body template
// (placeholders and @slug references), not any rendered output. Only the
// authorization check takes the caller's ctx; the rest stays on a background
// context, as before (#1541).
func (s *PromptService) updatePromptInternal(
	ctx context.Context, userID, teamID, promptID string, req *models.UpdatePromptRequest,
	actorType string, changeSummary *string,
) (*models.Prompt, error) {
	bgCtx := context.Background()

	// First get the existing prompt
	existingPrompt, err := s.repo.GetByID(bgCtx, userID, teamID, promptID)
	if err != nil {
		return nil, err
	}

	// Any member may update any prompt, including another member's (epic #220
	// decision D1 — uniform update). This is not a relaxation in practice: the
	// repository's `user_id` check compared the stored owner against itself, so
	// it always passed; the rule now simply says what it does.
	if authzErr := s.authz.Can(ctx, userID, teamID, authz.ResourceUpdateAny); authzErr != nil {
		return nil, authzErr
	}

	// A locked prompt keeps its frozen fields (#1289). A restore reaches here
	// with only the body set, so it stays allowed.
	if lockErr := guardLockedPromptUpdate(existingPrompt, req); lockErr != nil {
		return nil, lockErr
	}

	// The catalog is the PROMPT's team's, read off the loaded row rather than
	// the caller-supplied id (#1266).
	if statusErr := s.statuses.ValidateOptional(
		bgCtx, existingPrompt.TeamID, models.StatusResourceTypePrompt, req.Status,
	); statusErr != nil {
		return nil, statusErr
	}

	// Check if there are any updates to apply
	if !hasPromptUpdates(req) {
		return existingPrompt, nil
	}

	// Note: team_id cannot be changed via update (removed from UpdatePromptRequest)
	// Team reassignment is forbidden to prevent cross-team resource moves

	// A prompt may only move to a project of its own team
	if projErr := checkProjectMove(
		bgCtx, s.projectRepo, s.logger,
		userID, existingPrompt.TeamID, existingPrompt.ProjectID, req.ProjectID,
	); projErr != nil {
		return nil, projErr
	}

	// A prompt with an active share link (or depended on by one in its team)
	// cannot add a shared-team prompt reference (#1712).
	if req.Body != nil {
		if shareErr := s.guardShareLinkCrossTeamReference(
			bgCtx, existingPrompt.TeamID, existingPrompt.ID, existingPrompt.Slug, *req.Body,
		); shareErr != nil {
			return nil, shareErr
		}
	}

	updatedPrompt := buildUpdatedPrompt(existingPrompt, req)

	s.snapshotPromptBody(bgCtx, userID, existingPrompt, updatedPrompt, actorType, changeSummary, req.WriteOrigin)

	if err = s.writePrompt(bgCtx, updatedPrompt, s.repo.Update, "Failed to update prompt"); err != nil {
		return nil, err
	}

	// Update references if body changed
	if req.Body != nil {
		if err := s.updatePromptReferences(bgCtx, updatedPrompt.TeamID, updatedPrompt.ID, updatedPrompt.Body); err != nil {
			s.logger.With("error", err).Warn("Failed to update prompt references")
			// Don't fail the update, just log the warning
		}
	}

	clearFreshnessAfterEdit(bgCtx, s.freshnessClearer, s.logger,
		updatedPrompt.TeamID, "prompt", updatedPrompt.ID)

	s.publishPromptUpdatedEvent(bgCtx, updatedPrompt)

	s.logger.With(
		"prompt_id", updatedPrompt.ID,
		"user_id", userID,
	).Info("Prompt updated successfully")

	return updatedPrompt, nil
}

// hasPromptUpdates reports whether the update request carries at least one field to apply.
func hasPromptUpdates(req *models.UpdatePromptRequest) bool {
	return req.Name != nil || req.Slug != nil || req.Description != nil ||
		req.Body != nil || req.ProjectID != nil || req.Status != nil || req.MCPExpose != nil || req.Labels != nil
}

// buildUpdatedPrompt copies the existing prompt and applies the requested field
// updates. TeamID is preserved (immutable after creation).
func buildUpdatedPrompt(existingPrompt *models.Prompt, req *models.UpdatePromptRequest) *models.Prompt {
	updatedPrompt := &models.Prompt{
		ID:          existingPrompt.ID,
		Name:        existingPrompt.Name,
		Slug:        existingPrompt.Slug,
		Description: existingPrompt.Description,
		Body:        existingPrompt.Body,
		ProjectID:   existingPrompt.ProjectID,
		Status:      existingPrompt.Status,
		MCPExpose:   existingPrompt.MCPExpose,
		Labels:      existingPrompt.Labels,
		UserID:      existingPrompt.UserID,
		TeamID:      existingPrompt.TeamID, // Preserve team_id (immutable after creation)
		CreatedAt:   existingPrompt.CreatedAt,
		UpdatedAt:   time.Now(),
		Version:     existingPrompt.Version,
		// An update never takes or releases a lock, so the answer keeps the one
		// the row carries; without it a locked prompt would read as unlocked.
		Lock: existingPrompt.Lock,
	}

	// Apply updates
	if req.Name != nil {
		updatedPrompt.Name = *req.Name
	}
	if req.Slug != nil {
		updatedPrompt.Slug = *req.Slug
	}
	if req.Description != nil {
		updatedPrompt.Description = *req.Description
	}
	if req.Body != nil {
		updatedPrompt.Body = *req.Body
	}
	if req.ProjectID != nil {
		// Defensive, unlike its three siblings: this path loads through
		// PromptRepository.GetByID, which did NOT gain #929's project LEFT JOIN
		// (only GetBySlug, the one the detail GET uses, did), so `Project` is
		// already nil here. Kept so the invariant holds if GetByID is ever joined
		// too — a moved prompt must never answer with the project it left.
		updatedPrompt.ProjectID = *req.ProjectID
		updatedPrompt.Project = nil
	}
	// An empty status is "unchanged", never a clear -- see applyArtifactUpdates
	// for why writing "" into a required enum field is not an option (#912).
	if req.Status != nil && *req.Status != "" {
		updatedPrompt.Status = *req.Status
	}
	if req.MCPExpose != nil {
		updatedPrompt.MCPExpose = *req.MCPExpose
	}
	if req.Labels != nil {
		updatedPrompt.Labels = req.Labels
	}

	return updatedPrompt
}

// snapshotPromptBody records a best-effort content-version snapshot of the prior raw
// Body template when it changed. A snapshot failure must not fail the update (mirrors
// event publishing), so it is logged and swallowed.
func (s *PromptService) snapshotPromptBody(
	ctx context.Context, userID string,
	existingPrompt, updatedPrompt *models.Prompt,
	actorType string, changeSummary *string, origin *models.WriteOrigin,
) {
	if s.contentVersionSvc == nil || existingPrompt.Body == updatedPrompt.Body {
		return
	}
	if snapErr := s.contentVersionSvc.SnapshotIfChanged(ctx, SnapshotRequest{
		ResourceType:  "prompt",
		ResourceID:    updatedPrompt.ID,
		TeamID:        updatedPrompt.TeamID,
		UserID:        userID,
		OldContent:    existingPrompt.Body,
		NewContent:    updatedPrompt.Body,
		ChangeSummary: changeSummary,
		ActorType:     actorType,
		Origin:        origin,
	}); snapErr != nil {
		s.logger.With("error", snapErr).Warn("Failed to snapshot prompt content version")
	}
}

// publishPromptUpdatedEvent publishes the prompt updated event with the rendered body
// (all @references and {{placeholders}} resolved, for embedding generation). Rendering
// or publish failures are logged and swallowed — the update already succeeded.
func (s *PromptService) publishPromptUpdatedEvent(
	ctx context.Context, updatedPrompt *models.Prompt,
) {
	if s.eventManager == nil {
		return
	}

	// Render same-team @references for embedding generation, never inlining
	// cross-team @prompt:team-slug/slug bodies so shared-team plaintext is
	// never copied into this team's embeddings (#1712).
	renderedBody := updatedPrompt.Body
	rendered, err := s.renderPromptBodyLocalOnly(updatedPrompt.TeamID, updatedPrompt.Body)
	if err != nil {
		// If rendering fails (e.g., missing placeholders or circular refs), log warning but continue
		// We'll send the raw body instead
		s.logger.With(
			"prompt_id", updatedPrompt.ID,
			"error", fmt.Sprintf("%+v", err),
		).
			Warn("Failed to render prompt for event, sending raw body instead")
	} else {
		renderedBody = rendered
	}

	event := events.NewPromptUpdatedEvent(events.PromptUpdatedPayload{
		PromptID:    updatedPrompt.ID,
		UserID:      updatedPrompt.UserID,
		ProjectName: "default",
		Slug:        updatedPrompt.Slug,
		Title:       updatedPrompt.Name,
		Description: updatedPrompt.Description,
		Body:        renderedBody,
		UpdatedAt:   updatedPrompt.UpdatedAt,
	})
	if err := s.eventManager.Publish(ctx, event); err != nil {
		s.logger.With("error", err).Warn("Failed to publish prompt updated event")
	}
}

// ListPromptVersions returns the content-version history for a prompt, newest-first.
// The prompt is loaded through the authorization-enforcing team-scoped lookup before its
// versions are read; the resolved prompt's TeamID scopes the version query.
func (s *PromptService) ListPromptVersions(
	userID, teamID, slug string,
) ([]*models.ContentVersion, error) {
	prompt, err := s.GetPromptBySlug(userID, teamID, slug)
	if err != nil {
		return nil, err
	}
	return s.contentVersionSvc.ListVersions(context.Background(), prompt.TeamID, "prompt", prompt.ID)
}

// GetPromptVersion returns a single content version of a prompt by version number.
func (s *PromptService) GetPromptVersion(
	userID, teamID, slug string, versionNumber int,
) (*models.ContentVersion, error) {
	prompt, err := s.GetPromptBySlug(userID, teamID, slug)
	if err != nil {
		return nil, err
	}
	return s.contentVersionSvc.GetVersion(context.Background(), prompt.TeamID, "prompt", prompt.ID, versionNumber)
}

// RestorePromptVersion restores a prompt's raw Body template to the given version by applying
// it through the shared update path, which snapshots the pre-restore body as a new version.
// The restore is non-destructive (the current body is preserved as a snapshot) and re-applies
// the raw template verbatim, so placeholders and @slug references survive the round-trip.
func (s *PromptService) RestorePromptVersion(
	ctx context.Context,
	userID, teamID, slug string, versionNumber int, origin *models.WriteOrigin,
) (*models.Prompt, error) {
	prompt, err := s.GetPromptBySlug(userID, teamID, slug)
	if err != nil {
		return nil, err
	}

	target, err := s.contentVersionSvc.Restore(context.Background(), prompt.TeamID, "prompt", prompt.ID, versionNumber)
	if err != nil {
		return nil, err
	}

	// A restore is a system-authored edit: the pre-restore body is snapshotted with a
	// default "Restored Version N" summary so the timeline reads clearly.
	restoreSummary := fmt.Sprintf("Restored Version %d", versionNumber)
	return s.updatePromptInternal(
		ctx, userID, teamID, prompt.ID, &models.UpdatePromptRequest{Body: &target, WriteOrigin: origin},
		models.ActorTypeSystem, &restoreSummary,
	)
}

func (s *PromptService) DeletePromptBySlug(ctx context.Context, userID, teamID, slug string) error {
	existingPrompt, err := s.GetPromptBySlug(userID, teamID, slug)
	if err != nil {
		return err
	}

	// Hand the already-loaded prompt straight through: the own-vs-any check needs
	// its owner, and re-fetching it by ID would be a second identical read.
	return s.deleteFetchedPrompt(ctx, userID, teamID, existingPrompt)
}

func (s *PromptService) DeletePrompt(ctx context.Context, userID, teamID, promptID string) error {
	// Only authorization takes the caller's ctx; the rest stays as before (#1541).
	bgCtx := context.Background()

	// Fetch first to learn who created the prompt: delete is own-vs-any (members
	// delete only what they authored; Admin+ delete anyone's), and the
	// repository no longer carries that decision in its SQL.
	existingPrompt, err := s.repo.GetByID(bgCtx, userID, teamID, promptID)
	if err != nil {
		return err
	}

	return s.deleteFetchedPrompt(ctx, userID, teamID, existingPrompt)
}

// deleteFetchedPrompt authorizes and deletes a prompt the caller has already
// loaded, so the slug path does not pay for a second identical read.
func (s *PromptService) deleteFetchedPrompt(
	ctx context.Context, userID, teamID string, existingPrompt *models.Prompt,
) error {
	if authzErr := s.authz.CanActOnResource(
		ctx, userID, teamID, existingPrompt.UserID,
		authz.ResourceDeleteOwn, authz.ResourceDeleteAny,
	); authzErr != nil {
		return authzErr
	}

	// Only authorization takes the caller's ctx; the rest stays as before (#1541).
	bgCtx := context.Background()

	// A locked prompt cannot be deleted by anyone, owners and admins included
	// (#1289); it has to be unlocked first.
	if lockErr := guardLockedDelete(models.RelationResourceTypePrompt, existingPrompt.Lock); lockErr != nil {
		return lockErr
	}

	promptID := existingPrompt.ID

	// Check if the prompt has dependents (is being used by other prompts)
	hasDependents, err := s.refRepo.HasDependents(bgCtx, promptID)
	if err != nil {
		s.logger.With("error", err).Error("Failed to check prompt dependencies")
		return fmt.Errorf("failed to check prompt dependencies: %w", err)
	}

	if hasDependents {
		// Get the list of dependent prompts for the error message
		dependents, depErr := s.refRepo.GetPromptsUsingPrompt(bgCtx, userID, promptID)
		if depErr != nil {
			s.logger.With("error", depErr).Error("Failed to get dependent prompts")
			return fmt.Errorf("cannot delete prompt: it is being used by other prompts")
		}

		var dependentNames []string
		for _, dep := range dependents {
			dependentNames = append(dependentNames, dep.Name)
		}

		return fmt.Errorf(
			"cannot delete prompt: it is being used by %d other prompt(s): %s",
			len(dependents),
			strings.Join(dependentNames, ", "),
		)
	}

	err = s.repo.Delete(bgCtx, userID, teamID, promptID)
	if err != nil {
		s.logger.With("error", err).Error("Failed to delete prompt")
		return err
	}

	s.deletePromptComments(bgCtx, teamID, promptID)
	s.deletePromptRelations(bgCtx, teamID, promptID)
	s.deletePromptFreshness(bgCtx, teamID, promptID)

	s.logger.With(
		"prompt_id", promptID,
		"user_id", userID,
		"team_id", teamID,
	).Info("Prompt deleted successfully")

	return nil
}

// deletePromptComments removes a prompt's comments after it is deleted.
// Best-effort: a failure is logged but does not fail the completed delete.
func (s *PromptService) deletePromptComments(ctx context.Context, teamID, promptID string) {
	if s.commentRepo == nil {
		return
	}
	if _, err := s.commentRepo.DeleteByResource(
		ctx, teamID, models.CommentResourceTypePrompt, promptID,
	); err != nil {
		s.logger.With(
			"service", "prompt",
			"team_id", teamID,
			"prompt_id", promptID,
			"error", fmt.Sprintf("%+v", err),
		).Warn("Failed to delete comments for deleted prompt")
	}
}

// deletePromptRelations removes every relation the prompt appears on (either
// endpoint) after it is deleted. Best-effort, like the comment cascade.
func (s *PromptService) deletePromptRelations(ctx context.Context, teamID, promptID string) {
	if s.relationRepo == nil {
		return
	}
	if _, err := s.relationRepo.DeleteByResource(
		ctx, teamID, models.RelationResourceTypePrompt, promptID,
	); err != nil {
		s.logger.With(
			"service", "prompt",
			"team_id", teamID,
			"prompt_id", promptID,
			"error", fmt.Sprintf("%+v", err),
		).Warn("Failed to delete relations for deleted prompt")
	}
}

// deletePromptFreshness clears a prompt's freshness state after it is deleted.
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
func (s *PromptService) deletePromptFreshness(ctx context.Context, teamID, promptID string) {
	if s.freshnessRepo == nil {
		return
	}
	if _, err := s.freshnessRepo.DeleteByResource(ctx, "prompt", promptID); err != nil {
		s.logger.With(
			"service", "prompt",
			"team_id", teamID,
			"prompt_id", promptID,
			"error", fmt.Sprintf("%+v", err),
		).Warn("Failed to clear freshness state for deleted prompt")
	}
}

func (s *PromptService) RenderPrompt(
	userID, teamID, slug string, placeholders map[string]string, opts RenderOptions,
) (*models.RenderPromptResponse, error) {
	prompt, err := s.GetPromptBySlug(userID, teamID, slug)
	if err != nil {
		return nil, err
	}

	rootSlug := prompt.Slug
	if rootSlug == "" {
		rootSlug = slug
	}
	visited := map[string]bool{refVisitKey(prompt.TeamID, rootSlug): true}

	// The root was loaded membership-checked; its bare @references resolve
	// within the team that owns it (#1100), and explicit @prompt:team-slug/slug
	// references resolve among teams shared with that team that userID can
	// directly read (#1712).
	return s.renderPromptWithState(userID, prompt.TeamID, prompt.Body, placeholders, opts, visited, false)
}

// RenderPromptBody resolves same-team @references in an already-loaded prompt
// body within the prompt's owning team, returning the rendered text. It exists
// for embedding generation (the create-event path and embedding backfill), so
// it deliberately leaves cross-team @prompt:team-slug/slug references literal
// instead of copying another team's plaintext into this team's embeddings (#1712).
// Shared prompts are already indexed under their own team (#1709).
func (s *PromptService) RenderPromptBody(teamID, body string) (string, error) {
	return s.renderPromptBodyLocalOnly(teamID, body)
}

// renderPromptBodyLocalOnly renders body resolving only same-team references
// (cross-team @prompt:team-slug/slug references are never expanded). Used by
// embedding generation and PromptShareService so shared-team plaintext never
// leaks through embeddings or prompt share links (#1712).
func (s *PromptService) renderPromptBodyLocalOnly(teamID, body string) (string, error) {
	rendered, err := s.renderPromptWithState("", teamID, body, nil, RenderOptions{}, make(map[string]bool), true)
	if err != nil {
		return "", err
	}
	return rendered.RenderedBody, nil
}

func (s *PromptService) renderPromptWithState(
	callerUserID, teamID, body string,
	placeholders map[string]string,
	opts RenderOptions,
	initialVisited map[string]bool,
	disallowCrossTeam bool,
) (*models.RenderPromptResponse, error) {
	expander := &referenceExpander{
		s:                 s,
		rootTeamID:        teamID,
		strict:            opts.Strict,
		disallowCrossTeam: disallowCrossTeam,
		shared: sharedTeamLookup{
			repo:         s.teamShareRepo,
			teamAccess:   s.teamAccess,
			callerUserID: callerUserID,
		},
	}
	expanded, err := expander.expand(teamID, body, initialVisited)
	if err != nil {
		return nil, err
	}
	if opts.Strict && len(expander.unresolved) > 0 {
		return nil, &ErrUnresolvedReferences{Slugs: expander.unresolved}
	}

	// Restore escaped @@ as a literal @ only once expansion is complete, so an
	// escape inside a referenced body is never picked up as a reference.
	expanded = strings.ReplaceAll(expanded, escapedAtSentinel, "@")

	return &models.RenderPromptResponse{
		RenderedBody: substitutePlaceholders(expanded, placeholders),
		// Missing keys come from the template, not the output, so a supplied value
		// that itself contains {{x}} never reports x as missing (#1098).
		PlaceholdersMissing: missingPlaceholderKeys(expanded, placeholders),
		ReferencesUsed:      lo.Uniq(expander.used),
		Warnings:            expander.warnings,
	}, nil
}

// sharedTeamLookup resolves shared source teams for a given target team within
// the same non-suspended organization, caching results for the duration of a
// single render, placeholder extraction, or reference-graph update (#1712).
// When callerUserID is non-empty, cross-team targets are also verified against
// teamAccess so a share reader of team A cannot transitively read team B's
// prompts unless the caller directly has read access to team B.
type sharedTeamLookup struct {
	repo          repositories.TeamShareRepository
	teamAccess    TeamAccessResolver
	callerUserID  string
	bySlug        map[string]map[string]string
	byID          map[string]map[string]bool
	callerCanRead map[string]bool
}

func (l *sharedTeamLookup) load(ctx context.Context, targetTeamID string) error {
	if l.repo == nil {
		return nil
	}
	if l.bySlug != nil {
		if _, ok := l.bySlug[targetTeamID]; ok {
			return nil
		}
	} else {
		l.bySlug = make(map[string]map[string]string)
		l.byID = make(map[string]map[string]bool)
	}
	teams, err := l.repo.ListSharedSourceTeams(ctx, targetTeamID, nil)
	if err != nil {
		return fmt.Errorf("failed to list shared source teams: %w", err)
	}
	slugs := make(map[string]string, len(teams))
	ids := make(map[string]bool, len(teams))
	for _, t := range teams {
		slugs[t.Slug] = t.ID
		ids[t.ID] = true
	}
	l.bySlug[targetTeamID] = slugs
	l.byID[targetTeamID] = ids
	return nil
}

// resolve looks up sourceTeamSlug among teams actively shared with targetTeamID.
func (l *sharedTeamLookup) resolve(ctx context.Context, targetTeamID, sourceTeamSlug string) (string, bool, error) {
	if l.repo == nil {
		return "", false, nil
	}
	if err := l.load(ctx, targetTeamID); err != nil {
		return "", false, err
	}
	id, ok := l.bySlug[targetTeamID][sourceTeamSlug]
	return id, ok, nil
}

// isSharedWith reports whether sourceTeamID is actively shared with targetTeamID.
func (l *sharedTeamLookup) isSharedWith(ctx context.Context, targetTeamID, sourceTeamID string) (bool, error) {
	if l.repo == nil {
		return false, nil
	}
	if err := l.load(ctx, targetTeamID); err != nil {
		return false, err
	}
	return l.byID[targetTeamID][sourceTeamID], nil
}

// callerCanReadTarget checks that callerUserID directly has content-read
// access to targetTeamID (cached per target team). Fails closed if callerUserID
// is set but no TeamAccessResolver is wired (#1712).
func (l *sharedTeamLookup) callerCanReadTarget(ctx context.Context, targetTeamID string) (bool, error) {
	if l.callerUserID == "" {
		return true, nil
	}
	if l.teamAccess == nil {
		return false, nil
	}
	if l.callerCanRead == nil {
		l.callerCanRead = make(map[string]bool)
	}
	if allowed, checked := l.callerCanRead[targetTeamID]; checked {
		return allowed, nil
	}
	access, err := l.teamAccess.ResolveTeamAccess(ctx, l.callerUserID, targetTeamID)
	if err != nil {
		return false, fmt.Errorf("failed to resolve team access: %w", err)
	}
	allowed := access.CanReadContent()
	l.callerCanRead[targetTeamID] = allowed
	return allowed, nil
}

// resolveRefTeam resolves the team ID for ref relative to currentTeamID.
// Bare references stay in currentTeamID; explicit @prompt:team-slug/slug
// references resolve among teams actively shared with currentTeamID and, when
// nested inside a referenced shared prompt, must also be rootTeamID or shared
// with rootTeamID so unshared third-party teams cannot be exposed transitively (#1712).
// When callerUserID is set, the caller must also directly have read access to
// targetTeamID so a share reader of rootTeamID cannot transitively read a team
// shared only with rootTeamID.
func (l *sharedTeamLookup) resolveRefTeam(
	ctx context.Context, rootTeamID, currentTeamID string, ref promptRef,
) (string, bool, error) {
	if !ref.isCrossTeam() {
		return currentTeamID, true, nil
	}
	targetTeamID, ok, err := l.resolve(ctx, currentTeamID, ref.TeamSlug)
	if err != nil || !ok {
		return "", false, err
	}
	if currentTeamID != rootTeamID && targetTeamID != rootTeamID {
		allowed, rootErr := l.isSharedWith(ctx, rootTeamID, targetTeamID)
		if rootErr != nil || !allowed {
			return "", false, rootErr
		}
	}
	if targetTeamID != rootTeamID {
		canRead, accessErr := l.callerCanReadTarget(ctx, targetTeamID)
		if accessErr != nil || !canRead {
			return "", false, accessErr
		}
	}
	return targetTeamID, true, nil
}

// referenceExpander resolves @references among the prompts of each prompt's
// owning team (#1100) and, for explicit @prompt:team-slug/slug references,
// among teams actively shared with that team in the same organization (#1712).
// The caller has already checked access to the root.
//
// An explicit @prompt:slug (or @prompt:team-slug/slug) always resolves; when it
// does not, it is reported (a warning, or an unresolved slug that fails a strict
// render). A legacy bare @slug expands only when it resolves and is otherwise
// plain text, since it is as likely an email, handle or git@host remote as a
// reference; in strict mode it is never resolved at all (#1097).
type referenceExpander struct {
	s                 *PromptService
	rootTeamID        string
	strict            bool
	disallowCrossTeam bool
	shared            sharedTeamLookup
	used              []string
	warnings          []string
	unresolved        []string
}

// expand returns body with its references spliced in by span, so @ab never
// rewrites the @ab prefix of a sibling @abc. Escaped @@ sequences are left as
// escapedAtSentinel in the returned body.
func (e *referenceExpander) expand(currentTeamID, body string, visitedRefs map[string]bool) (string, error) {
	body = strings.ReplaceAll(body, "@@", escapedAtSentinel)

	var out strings.Builder
	last := 0
	for _, ref := range parsePromptReferences(body) {
		if !ref.Explicit && e.strict {
			continue // strict mode never resolves a bare @word
		}

		refBody, resolved, err := e.resolve(currentTeamID, ref, visitedRefs)
		if err != nil {
			return "", err
		}
		if !resolved {
			continue // keep the reference text as-is
		}

		out.WriteString(body[last:ref.Start])
		out.WriteString(refBody)
		last = ref.End
	}
	out.WriteString(body[last:])

	return out.String(), nil
}

// resolveTargetTeam resolves the team ID for ref relative to currentTeamID.
// Bare references stay in currentTeamID; explicit @prompt:team-slug/slug
// references resolve among teams actively shared with currentTeamID and, when
// nested inside a referenced shared prompt, must also be the root team or
// shared with the root team so unshared third-party teams cannot be exposed
// transitively (#1712).
func (e *referenceExpander) resolveTargetTeam(currentTeamID string, ref promptRef) (string, bool, error) {
	if ref.isCrossTeam() && e.disallowCrossTeam {
		return "", false, nil
	}
	return e.shared.resolveRefTeam(context.Background(), e.rootTeamID, currentTeamID, ref)
}

func (e *referenceExpander) recordUnresolved(ref promptRef) {
	if !ref.Explicit {
		return
	}
	display := ref.display()
	e.warnings = append(e.warnings, fmt.Sprintf("Reference not found: %s%s", explicitRefPrefix, display))
	if !slices.Contains(e.unresolved, display) {
		e.unresolved = append(e.unresolved, display)
	}
}

// resolve looks ref up in the resolved team and returns its recursively
// expanded body. resolved is false when the team is not shared or the prompt
// does not exist; an explicit reference is then reported identically in both
// cases (exposing nothing about unshared teams), while a legacy @word is plain
// text and raises no warning.
func (e *referenceExpander) resolve(
	currentTeamID string, ref promptRef, visitedRefs map[string]bool,
) (string, bool, error) {
	targetTeamID, ok, err := e.resolveTargetTeam(currentTeamID, ref)
	if err != nil {
		return "", false, err
	}
	if !ok {
		e.recordUnresolved(ref)
		return "", false, nil
	}

	visitKey := refVisitKey(targetTeamID, ref.Slug)
	if visitedRefs[visitKey] {
		return "", false, fmt.Errorf("circular reference detected for prompt: %s", ref.display())
	}

	refPrompt, err := e.s.repo.GetBySlugInTeam(context.Background(), targetTeamID, ref.Slug)
	if err != nil {
		if !errors.Is(err, repositories.ErrPromptNotFound) {
			return "", false, fmt.Errorf("failed to get referenced prompt %s: %w", ref.display(), err)
		}
		e.recordUnresolved(ref)
		return "", false, nil
	}

	// Record the reference before its nested ones, so references_used lists
	// the tree in pre-order.
	e.used = append(e.used, ref.display())

	// Recursively expand the referenced prompt inside its own team, marking
	// (targetTeamID, slug) as visited for cross-team cycle detection.
	refBody, err := e.expand(targetTeamID, refPrompt.Body, visitedWith(visitedRefs, visitKey))
	if err != nil {
		return "", false, fmt.Errorf("failed to render referenced prompt %s: %w", ref.display(), err)
	}
	return refBody, true, nil
}

func (s *PromptService) GetPromptPlaceholders(userID, teamID, slug string) ([]string, error) {
	prompt, err := s.GetPromptBySlug(userID, teamID, slug)
	if err != nil {
		return nil, err
	}

	rootSlug := prompt.Slug
	if rootSlug == "" {
		rootSlug = slug
	}
	visited := map[string]bool{refVisitKey(prompt.TeamID, rootSlug): true}
	return s.extractAllPlaceholders(
		prompt.TeamID, prompt.TeamID, prompt.Body, visited,
		&sharedTeamLookup{repo: s.teamShareRepo, teamAccess: s.teamAccess, callerUserID: userID},
	)
}

// ExtractAllPlaceholders collects the {{placeholder}} keys of body and of every
// prompt it @references, resolving bare references within teamID and explicit
// @prompt:team-slug/slug references among teams actively shared with teamID (#1712).
func (s *PromptService) ExtractAllPlaceholders(teamID, body string, visitedRefs map[string]bool) ([]string, error) {
	return s.extractAllPlaceholders(teamID, teamID, body, visitedRefs, &sharedTeamLookup{repo: s.teamShareRepo})
}

func (s *PromptService) extractAllPlaceholders(
	rootTeamID, currentTeamID, body string, visitedRefs map[string]bool, shared *sharedTeamLookup,
) ([]string, error) {
	// Handle escaped @@ sequences first (replace temporarily to avoid matching them)
	bodyForExtraction := strings.ReplaceAll(body, "@@", escapedAtSentinel)
	allPlaceholders := appendUniquePlaceholders(nil, extractPlaceholderKeys(bodyForExtraction))

	for _, ref := range parsePromptReferences(bodyForExtraction) {
		refPlaceholders, err := s.extractPlaceholdersForRef(rootTeamID, currentTeamID, ref, visitedRefs, shared)
		if err != nil {
			return nil, err
		}
		allPlaceholders = appendUniquePlaceholders(allPlaceholders, refPlaceholders)
	}

	return allPlaceholders, nil
}

func (s *PromptService) extractPlaceholdersForRef(
	rootTeamID, currentTeamID string, ref promptRef, visitedRefs map[string]bool, shared *sharedTeamLookup,
) ([]string, error) {
	ctx := context.Background()
	targetTeamID, ok, err := shared.resolveRefTeam(ctx, rootTeamID, currentTeamID, ref)
	if err != nil || !ok {
		return nil, err
	}

	visitKey := refVisitKey(targetTeamID, ref.Slug)
	if visitedRefs[visitKey] || (targetTeamID == rootTeamID && visitedRefs[ref.Slug]) {
		return nil, nil // Skip circular references
	}

	refPrompt, err := s.repo.GetBySlugInTeam(ctx, targetTeamID, ref.Slug)
	if err != nil {
		if errors.Is(err, repositories.ErrPromptNotFound) {
			return nil, nil // Skip missing references
		}
		return nil, fmt.Errorf("failed to get referenced prompt %s: %w", ref.display(), err)
	}

	refPlaceholders, err := s.extractAllPlaceholders(
		rootTeamID, targetTeamID, refPrompt.Body, visitedWith(visitedRefs, visitKey), shared,
	)
	if err != nil {
		return nil, fmt.Errorf("failed to extract placeholders from referenced prompt %s: %w", ref.display(), err)
	}
	return refPlaceholders, nil
}

// guardShareLinkCrossTeamReference refuses an update that introduces a direct
// or transitive shared-team prompt reference while the prompt (or any same-team
// prompt depending on it) has an active prompt share link (#1712).
func (s *PromptService) guardShareLinkCrossTeamReference(
	ctx context.Context, teamID, promptID, promptSlug, newBody string,
) error {
	if s.promptShareRepo == nil {
		return nil
	}
	bodyForParse := strings.ReplaceAll(newBody, "@@", escapedAtSentinel)
	refs := parsePromptReferences(bodyForParse)
	if len(refs) == 0 {
		return nil
	}

	hasDirectCrossTeam := false
	for _, ref := range refs {
		if ref.isCrossTeam() {
			hasDirectCrossTeam = true
			break
		}
	}

	hasActiveShare, err := s.promptShareRepo.HasActiveShareInDependencyChain(ctx, promptID)
	if err != nil {
		return fmt.Errorf("failed to check active prompt share links: %w", err)
	}
	if !hasActiveShare {
		return nil
	}

	if hasDirectCrossTeam {
		return fmt.Errorf("%w: delete the active share link before adding a shared-team prompt reference",
			ErrPromptShareCrossTeamReference)
	}

	hasTransitiveCrossTeam, err := s.referencesSharedPrompt(ctx, teamID, promptSlug, newBody)
	if err != nil {
		return fmt.Errorf("failed to inspect prompt references: %w", err)
	}
	if hasTransitiveCrossTeam {
		return fmt.Errorf("%w: delete the active share link before adding a shared-team prompt reference",
			ErrPromptShareCrossTeamReference)
	}
	return nil
}

// referencesSharedPrompt reports whether body or any same-team prompt reachable
// from it via @prompt:slug / @slug references contains an unescaped cross-team
// reference (@prompt:team-slug/slug) (#1712).
func (s *PromptService) referencesSharedPrompt(
	ctx context.Context, teamID, rootSlug, body string,
) (bool, error) {
	visited := make(map[string]bool)
	if rootSlug != "" {
		visited[rootSlug] = true
	}
	return s.walkLocalRefsForCrossTeam(ctx, teamID, body, visited)
}

func (s *PromptService) walkLocalRefsForCrossTeam(
	ctx context.Context, teamID, body string, visited map[string]bool,
) (bool, error) {
	bodyForParse := strings.ReplaceAll(body, "@@", escapedAtSentinel)
	refs := parsePromptReferences(bodyForParse)
	for _, ref := range refs {
		if ref.isCrossTeam() {
			return true, nil
		}
	}
	for _, ref := range refs {
		if visited[ref.Slug] {
			continue
		}
		visited[ref.Slug] = true
		refPrompt, err := s.repo.GetBySlugInTeam(ctx, teamID, ref.Slug)
		if err != nil {
			if errors.Is(err, repositories.ErrPromptNotFound) {
				continue
			}
			return false, fmt.Errorf("failed to get referenced prompt %s: %w", ref.Slug, err)
		}
		found, err := s.walkLocalRefsForCrossTeam(ctx, teamID, refPrompt.Body, visited)
		if err != nil || found {
			return found, err
		}
	}
	return false, nil
}

// substitutePlaceholders replaces every {{placeholder_key}} pattern that has a value
// in placeholders; patterns without a value remain in the body as-is.
func substitutePlaceholders(body string, placeholders map[string]string) string {
	// A single pass: inserted values are never rescanned, so a value containing
	// {{other}} stays literal even when other is also supplied (#1102).
	return placeholderRegex.ReplaceAllStringFunc(body, func(placeholder string) string {
		key := strings.TrimSpace(placeholder[2 : len(placeholder)-2])
		if value, exists := placeholders[key]; exists {
			return value
		}
		return placeholder // no value: keep the placeholder as-is
	})
}

// extractPlaceholderKeys returns the trimmed {{placeholder}} keys found in body, in order.
func extractPlaceholderKeys(body string) []string {
	matches := placeholderRegex.FindAllStringSubmatch(body, -1)
	keys := make([]string, 0, len(matches))
	for _, match := range matches {
		if len(match) < 2 {
			continue
		}
		keys = append(keys, strings.TrimSpace(match[1]))
	}
	return keys
}

// missingPlaceholderKeys returns the deduplicated {{placeholder}} keys in body that
// have no entry in placeholders. An empty-string value counts as filled, matching
// substitutePlaceholders, which substitutes on key existence.
func missingPlaceholderKeys(body string, placeholders map[string]string) []string {
	var missing []string
	for _, key := range extractPlaceholderKeys(body) {
		if _, exists := placeholders[key]; !exists && !slices.Contains(missing, key) {
			missing = append(missing, key)
		}
	}
	return missing
}

// appendUniquePlaceholders appends each value not already present in dst, preserving order.
func appendUniquePlaceholders(dst, values []string) []string {
	for _, v := range values {
		if !slices.Contains(dst, v) {
			dst = append(dst, v)
		}
	}
	return dst
}

// visitedWith returns a copy of visited with slug marked as visited, leaving the
// original map untouched so sibling references do not see each other's paths.
func visitedWith(visited map[string]bool, slug string) map[string]bool {
	next := make(map[string]bool, len(visited)+1)
	for k, v := range visited {
		next[k] = v
	}
	next[slug] = true
	return next
}

// updatePromptReferences extracts references from prompt body and updates the
// database. Bare references resolve within teamID (#1100); explicit
// @prompt:team-slug/slug references resolve among teams actively shared with
// teamID in the same organization (#1712). Edges to unshared teams are never stored.
func (s *PromptService) updatePromptReferences(ctx context.Context, teamID, promptID, body string) error {
	// First, delete existing references for this prompt
	if err := s.refRepo.DeleteByPromptID(ctx, promptID); err != nil {
		return fmt.Errorf("failed to delete existing references: %w", err)
	}

	// Handle escaped @@ sequences first (replace temporarily to avoid matching them)
	bodyForExtraction := strings.ReplaceAll(body, "@@", escapedAtSentinel)

	type refTarget struct {
		teamSlug string
		slug     string
	}
	seenTargets := make(map[refTarget]bool)
	targets := make([]refTarget, 0)
	for _, ref := range parsePromptReferences(bodyForExtraction) {
		target := refTarget{teamSlug: ref.TeamSlug, slug: ref.Slug}
		if !seenTargets[target] {
			seenTargets[target] = true
			targets = append(targets, target)
		}
	}

	if len(targets) == 0 {
		return nil // No references to store
	}

	shared := sharedTeamLookup{repo: s.teamShareRepo}
	seenPromptIDs := make(map[string]bool)
	references := make([]models.PromptReference, 0, len(targets))
	for _, target := range targets {
		targetTeamID := teamID
		display := target.slug
		if target.teamSlug != "" {
			display = target.teamSlug + "/" + target.slug
			resolvedTeamID, ok, err := shared.resolve(ctx, teamID, target.teamSlug)
			if err != nil {
				return err
			}
			if !ok {
				continue // Unshared or unknown team: never store an edge
			}
			targetTeamID = resolvedTeamID
		}

		// Get the referenced prompt's ID from the resolved team
		refPrompt, err := s.repo.GetBySlugInTeam(ctx, targetTeamID, target.slug)
		if err != nil {
			// If referenced prompt doesn't exist, log warning but continue
			s.logger.With(
				"prompt_id", promptID,
				"referenced_slug", display,
				"error", fmt.Sprintf("%+v", err),
			).
				Warn("Referenced prompt not found, skipping reference")
			continue
		}
		if refPrompt.ID == promptID || seenPromptIDs[refPrompt.ID] {
			continue // a self-reference or duplicate edge is not stored
		}
		seenPromptIDs[refPrompt.ID] = true

		references = append(references, models.PromptReference{
			PromptID:           promptID,
			ReferencedPromptID: refPrompt.ID,
			CreatedAt:          time.Now(),
		})
	}

	// Create the references in batch
	if len(references) > 0 {
		if err := s.refRepo.CreateBatch(ctx, references); err != nil {
			return fmt.Errorf("failed to create references: %w", err)
		}
	}

	return nil
}

// GetPromptDependencies returns the dependency information for a prompt
func (s *PromptService) GetPromptDependencies(
	userID, teamID, promptID string,
) (*models.PromptDependenciesResponse, error) {
	ctx := context.Background()

	// Get prompts that use this prompt (used by)
	usedBy, err := s.refRepo.GetPromptsUsingPrompt(ctx, userID, promptID)
	if err != nil {
		s.logger.With("error", err).Error("Failed to get prompts using this prompt")
		return nil, fmt.Errorf("failed to get prompt dependencies: %w", err)
	}

	// Get prompts that this prompt uses (uses)
	uses, err := s.refRepo.GetPromptsUsedByPrompt(ctx, userID, promptID)
	if err != nil {
		s.logger.With("error", err).Error("Failed to get prompts used by this prompt")
		return nil, fmt.Errorf("failed to get prompt dependencies: %w", err)
	}

	return &models.PromptDependenciesResponse{
		UsedBy: usedBy,
		Uses:   uses,
	}, nil
}

// GetPromptDependenciesBySlug returns the dependency information for a prompt by slug
func (s *PromptService) GetPromptDependenciesBySlug(
	userID, teamID, slug string,
) (*models.PromptDependenciesResponse, error) {
	prompt, err := s.GetPromptBySlug(userID, teamID, slug)
	if err != nil {
		return nil, err
	}

	return s.GetPromptDependencies(userID, teamID, prompt.ID)
}

// GetLabels implements PromptServiceInterface.
func (s *PromptService) GetLabels(ctx context.Context, teamID, userID string) ([]string, error) {
	labels, err := s.repo.GetLabels(ctx, teamID, userID)
	if err != nil {
		s.logger.With("error", err).Error("Failed to get prompt labels")
		return nil, fmt.Errorf("failed to get prompt labels: %w", err)
	}

	return labels, nil
}

// validateProjectInTeam requires a project_id and applies the shared
// checkProjectInTeam to it. Any member may use any project of the team, as for
// artifacts, blueprints and memories (#1540).
func (s *PromptService) validateProjectInTeam(ctx context.Context, userID, teamID, projectID string) error {
	if projectID == "" {
		return fmt.Errorf("project_id is required")
	}

	return checkProjectInTeam(ctx, s.projectRepo, s.logger, userID, teamID, projectID)
}

// writePrompt runs the repository's Create or Update, logging failure under
// the given message, and then confirms the status the prompt now carries: a
// custom status deleted while the write was in flight is replaced by the
// default, in the row and in prompt (#1332). An update rewrites the whole row,
// so this applies whether or not the request set the status.
func (s *PromptService) writePrompt(
	ctx context.Context, prompt *models.Prompt,
	write func(context.Context, *models.Prompt) error, failure string,
) error {
	if err := write(ctx, prompt); err != nil {
		s.logger.With("error", err).Error(failure)
		return err
	}
	return s.statuses.ConfirmAfterWrite(
		ctx, s.logger, prompt.TeamID, models.StatusResourceTypePrompt, prompt.ID, &prompt.Status)
}
