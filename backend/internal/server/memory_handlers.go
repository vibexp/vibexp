package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"

	"github.com/vibexp/vibexp/internal/models"
	"github.com/vibexp/vibexp/internal/repositories"
	"github.com/vibexp/vibexp/internal/services"
	"github.com/vibexp/vibexp/internal/services/activities"
	"github.com/vibexp/vibexp/internal/services/resourceaccess"
)

const (
	// serverLogServiceName tags memory handler log entries.

	memoryMsgNotFound         = "Memory not found"
	memoryMsgInvalidProjectID = "project_id must be a valid UUID"
	// memoriesMsgInternalError is the opaque message the strict read handlers
	// return for anything unexpected; details go to the log, never to the client.
	memoriesMsgInternalError = "Internal server error"
)

// handleCreateMemoryError handles errors from CreateMemory and writes appropriate responses
func (s *Server) handleCreateMemoryError(w http.ResponseWriter, userID string, err error) {
	// Denials are benign client errors: handled before the ERROR log and before
	// any matching below, which ErrPermissionDenied's text matches nowhere — it
	// would otherwise fall through to a 500.
	if errors.Is(err, services.ErrPermissionDenied) {
		s.logger.With("service", serverLogServiceName, "handler", "handleCreateMemory", "user_id", userID).
			Warn("Forbidden memory write attempt")
		writeErrorResponse(
			w, nil, "forbidden",
			"You do not have permission to create memories in this team", http.StatusForbidden,
		)
		return
	}

	if errors.Is(err, services.ErrInvalidLabels) || errors.Is(err, services.ErrInvalidMemoryTitle) ||
		errors.Is(err, services.ErrInvalidStatus) {
		writeErrorResponse(w, nil, "validation_error", err.Error(), http.StatusBadRequest)
		return
	}

	s.logger.With(
		"service", serverLogServiceName,
		"handler", "handleCreateMemory",
		"user_id", userID,
		"error", fmt.Sprintf("%+v", err),
	).Error("Failed to create memory")

	writeErrorResponse(w, nil, "internal_error", "Failed to create memory", http.StatusInternalServerError)
}

func (s *Server) handleCreateMemory(w http.ResponseWriter, r *http.Request) {
	userID := r.Context().Value(contextKeyUserID).(string)
	teamID := chi.URLParam(r, "team_id") // Already validated by middleware

	s.logger.With(
		"service", serverLogServiceName,
		"handler", "handleCreateMemory",
		"user_id", userID,
		"team_id", teamID,
	).Info("Create memory request received")

	var req models.CreateMemoryRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		s.logMemoryError("handleCreateMemory", userID, "", err, "Failed to decode request body")
		writeErrorResponse(w, nil, "bad_request", "Invalid request body", http.StatusBadRequest)
		return
	}

	if req.ProjectID == "" {
		writeErrorResponse(w, nil, "validation_error", "project_id is required", http.StatusBadRequest)
		return
	}

	if !isValidUUID(req.ProjectID) {
		writeErrorResponse(w, nil, "validation_error", memoryMsgInvalidProjectID, http.StatusBadRequest)
		return
	}

	if req.Text == "" {
		writeErrorResponse(w, nil, "validation_error", "Text is required", http.StatusBadRequest)
		return
	}

	if !s.validateProjectBelongsToTeam(r.Context(), w, userID, teamID, req.ProjectID) {
		return
	}

	memory, err := s.container.MemoryService().CreateMemory(r.Context(), userID, teamID, &req)
	if err != nil {
		s.handleCreateMemoryError(w, userID, err)
		return
	}

	s.recordResourceWrite(r.Context(), userID, models.WriteActionCreate, writtenMemory(teamID, memory))
	s.recordAuditWrite(r.Context(),
		auditRecord(teamID, resourceTypeMemory, auditVerbCreate, memory.ID, memoryAuditState(memory)))
	s.recordMemoryActivity(r.Context(), memoryActivityParams{
		userID: userID, teamID: teamID, activityType: activities.ActivityTypeMemoryCreated,
		memoryID: memory.ID, description: "Created new memory",
	}, r)

	// Record metrics
	if s.metrics != nil {
		s.metrics.RecordMemoryCreated(r.Context())
	}

	writeCreated(w, memory, s.logger)
}

func (s *Server) logMemoryError(handler, userID, memoryID string, err error, msg string) {
	fields := []any{
		"service", serverLogServiceName,
		"handler", handler,
		"user_id", userID,
		"error", fmt.Sprintf("%+v", err),
	}
	if memoryID != "" {
		fields = append(fields, "memory_id", memoryID)
	}
	s.logger.With(fields...).Error(msg)
}

// allowedMemorySortFields contains the allowlisted sort fields for memories
var allowedMemorySortFields = map[string]bool{
	"text": true, "updated_at": true, "created_at": true,
}

func (s *Server) handleUpdateMemory(w http.ResponseWriter, r *http.Request) {
	userID := r.Context().Value(contextKeyUserID).(string)
	teamID := chi.URLParam(r, "team_id") // Already validated by middleware
	memoryID := chi.URLParam(r, "id")

	s.logger.With(
		"service", serverLogServiceName,
		"handler", "handleUpdateMemory",
		"user_id", userID,
		"team_id", teamID,
		"memory_id", memoryID,
	).Info("Update memory request received")

	var req models.UpdateMemoryRequest
	if decodeErr := json.NewDecoder(r.Body).Decode(&req); decodeErr != nil {
		s.logMemoryError("handleUpdateMemory", userID, memoryID, decodeErr, "Failed to decode request body")
		writeErrorResponse(w, nil, "bad_request", "Invalid request body", http.StatusBadRequest)
		return
	}

	if !s.validateUpdateMemoryRequest(w, &req) {
		return
	}

	if req.ProjectID != nil {
		if !s.validateProjectBelongsToTeam(r.Context(), w, userID, teamID, *req.ProjectID) {
			return
		}
	}

	before := s.memoryAuditBefore(userID, teamID, memoryID)
	req.WriteOrigin = resourceaccess.WriteOriginFromContext(r.Context())
	memory, err := s.container.MemoryService().UpdateMemory(r.Context(), userID, teamID, memoryID, &req)
	if err != nil {
		s.handleUpdateMemoryError(w, userID, memoryID, err)
		return
	}

	s.recordResourceWrite(r.Context(), userID, models.WriteActionUpdate, writtenMemory(teamID, memory))
	s.recordAuditWrite(r.Context(),
		s.auditUpdatedWrite(userID, teamID, resourceTypeMemory, memory.ID, before, memoryAuditState(memory)))
	s.recordMemoryActivity(r.Context(), memoryActivityParams{
		userID: userID, teamID: teamID, activityType: activities.ActivityTypeMemoryUpdated,
		memoryID: memoryID, description: "Updated memory",
	}, r)

	writeOK(w, memory, s.logger)
}

// updateMemoryRequestIsEmpty reports whether the body carries no edit at all.
//
// `title` counts as a field on its own: renaming a memory without touching its
// text is a normal edit, and `{"title": null}` (clear it) is one too -- which
// is exactly why Title is an OptionalString rather than a *string (issue #911).
// Split out of validateUpdateMemoryRequest to keep it inside golangci's
// cyclomatic-complexity budget.
func updateMemoryRequestIsEmpty(req *models.UpdateMemoryRequest) bool {
	return req.Text == nil && req.Metadata == nil && req.ProjectID == nil &&
		req.Status == nil && !req.Title.Set
}

func (s *Server) validateUpdateMemoryRequest(w http.ResponseWriter, req *models.UpdateMemoryRequest) bool {
	if updateMemoryRequestIsEmpty(req) {
		writeErrorResponse(
			w, nil, "validation_error",
			"At least one field (title, text, metadata, project_id, or status) must be provided",
			http.StatusBadRequest,
		)
		return false
	}

	if req.Text != nil && *req.Text == "" {
		writeErrorResponse(w, nil, "validation_error", "Text cannot be empty", http.StatusBadRequest)
		return false
	}

	if req.ProjectID != nil && !isValidUUID(*req.ProjectID) {
		writeErrorResponse(w, nil, "validation_error", memoryMsgInvalidProjectID, http.StatusBadRequest)
		return false
	}

	return true
}

func (s *Server) handleUpdateMemoryError(w http.ResponseWriter, userID, memoryID string, err error) {
	// Denials are benign client errors: handled before the ERROR log and before
	// any matching below, which ErrPermissionDenied's text matches nowhere — it
	// would otherwise fall through to a 500.
	if errors.Is(err, services.ErrPermissionDenied) {
		s.logger.With("service", serverLogServiceName, "handler", "handleUpdateMemory", "user_id", userID).
			Warn("Forbidden memory write attempt")
		writeErrorResponse(w, nil, "forbidden", "You do not have permission to update this memory", http.StatusForbidden)
		return
	}

	if errors.Is(err, services.ErrInvalidLabels) || errors.Is(err, services.ErrInvalidMemoryTitle) ||
		errors.Is(err, services.ErrInvalidStatus) {
		writeErrorResponse(w, nil, "validation_error", err.Error(), http.StatusBadRequest)
		return
	}

	s.logger.With(
		"service", serverLogServiceName,
		"handler", "handleUpdateMemory",
		"user_id", userID,
		"memory_id", memoryID,
		"error", fmt.Sprintf("%+v", err),
	).Error("Failed to update memory")

	if errors.Is(err, repositories.ErrMemoryNotFound) {
		writeErrorResponse(w, nil, "not_found", memoryMsgNotFound, http.StatusNotFound)
		return
	}

	writeErrorResponse(w, nil, "internal_error", "Failed to update memory", http.StatusInternalServerError)
}

func (s *Server) handleDeleteMemory(w http.ResponseWriter, r *http.Request) {
	userID := r.Context().Value(contextKeyUserID).(string)
	teamID := chi.URLParam(r, "team_id") // Already validated by middleware
	memoryID := chi.URLParam(r, "id")

	s.logger.With(
		"service", serverLogServiceName,
		"handler", "handleDeleteMemory",
		"user_id", userID,
		"team_id", teamID,
		"memory_id", memoryID,
	).Info("Delete memory request received")

	before := s.memoryAuditBefore(userID, teamID, memoryID) // its title is gone after the delete
	// Delete the memory
	err := s.container.MemoryService().DeleteMemory(r.Context(), userID, teamID, memoryID)
	if err != nil {
		if errors.Is(err, services.ErrPermissionDenied) {
			s.logger.With("service", serverLogServiceName, "handler", "handleDeleteMemory", "user_id", userID).
				Warn("Forbidden memory delete attempt")
			writeErrorResponse(
				w, nil, "forbidden",
				"You can only delete memories you created; team admins can delete any", http.StatusForbidden,
			)
			return
		}

		s.logger.With(
			"service", serverLogServiceName,
			"handler", "handleDeleteMemory",
			"user_id", userID,
			"memory_id", memoryID,
			"error", fmt.Sprintf("%+v", err),
		).Error("Failed to delete memory")

		if errors.Is(err, repositories.ErrMemoryNotFound) {
			writeErrorResponse(w, nil, "not_found", memoryMsgNotFound, http.StatusNotFound)
			return
		}

		writeErrorResponse(w, nil, "internal_error", "Failed to delete memory", http.StatusInternalServerError)
		return
	}

	// Delete associated embeddings (if any exist)
	err = s.container.EmbeddingService().DeleteEmbeddingsByEntity("memory", memoryID)
	if err != nil {
		// Log the error but don't fail the deletion - embeddings might not exist
		s.logger.With(
			"service", serverLogServiceName,
			"handler", "handleDeleteMemory",
			"user_id", userID,
			"memory_id", memoryID,
			"error", fmt.Sprintf("%+v", err),
		).Warn("Failed to delete memory embeddings (non-fatal)")
	}

	s.recordAuditWrite(r.Context(), auditDelete(teamID, resourceTypeMemory, memoryID, before))
	// Record activity for memory deletion
	s.recordMemoryActivity(r.Context(), memoryActivityParams{
		userID: userID, teamID: teamID, activityType: activities.ActivityTypeMemoryDeleted,
		memoryID: memoryID, description: "Deleted memory",
	}, r)

	// Record metrics
	if s.metrics != nil {
		s.metrics.RecordMemoryDeleted(r.Context())
	}

	writeNoContent(w)
}

// validateProjectBelongsToTeam checks that the given projectID is accessible by userID
// and that its team_id matches the expected teamID. Returns false and writes an error
// response if the check fails.
func (s *Server) validateProjectBelongsToTeam(
	ctx context.Context, w http.ResponseWriter, userID, teamID, projectID string,
) bool {
	project, err := s.container.ProjectRepository().GetByID(ctx, userID, projectID)
	if err != nil {
		if errors.Is(err, repositories.ErrProjectNotFoundForRepo) ||
			strings.Contains(err.Error(), "not found") {
			writeErrorResponse(w, nil, "not_found", "Project not found", http.StatusNotFound)
			return false
		}
		s.logger.With(
			"service", serverLogServiceName,
			"user_id", userID,
			"project_id", projectID,
			"error", fmt.Sprintf("%+v", err),
		).Error("Failed to validate project ownership")
		writeErrorResponse(w, nil, "internal_error", "Failed to validate project", http.StatusInternalServerError)
		return false
	}
	if project.TeamID != teamID {
		writeErrorResponse(w, nil, "forbidden", "project does not belong to this team", http.StatusForbidden)
		return false
	}
	return true
}

// handleListMemoryVersions returns the content-version history (newest-first) for a memory.
func (s *Server) handleListMemoryVersions(w http.ResponseWriter, r *http.Request) {
	userID := r.Context().Value(contextKeyUserID).(string)
	teamID := chi.URLParam(r, "team_id") // Already validated by middleware
	memoryID := chi.URLParam(r, "id")

	s.logger.With(
		"service", serverLogServiceName,
		"handler", "handleListMemoryVersions",
		"user_id", userID,
		"team_id", teamID,
		"memory_id", memoryID,
	).Info("List memory versions request received")

	versions, err := s.container.MemoryService().ListMemoryVersions(userID, teamID, memoryID)
	if err != nil {
		s.handleMemoryVersionError(w, userID, memoryID, err)
		return
	}

	writeOK(w, models.MemoryVersionListResponse{Versions: versions}, s.logger)
}

// handleGetMemoryVersion returns a single content-version snapshot of a memory.
func (s *Server) handleGetMemoryVersion(w http.ResponseWriter, r *http.Request) {
	userID := r.Context().Value(contextKeyUserID).(string)
	teamID := chi.URLParam(r, "team_id") // Already validated by middleware
	memoryID := chi.URLParam(r, "id")

	versionNumber, ok := s.parseVersionNumber(w, chi.URLParam(r, "version_number"))
	if !ok {
		return
	}

	s.logger.With(
		"service", serverLogServiceName,
		"handler", "handleGetMemoryVersion",
		"user_id", userID,
		"team_id", teamID,
		"memory_id", memoryID,
		"version_number", versionNumber,
	).Info("Get memory version request received")

	version, err := s.container.MemoryService().GetMemoryVersion(userID, teamID, memoryID, versionNumber)
	if err != nil {
		s.handleMemoryVersionError(w, userID, memoryID, err)
		return
	}

	writeOK(w, version, s.logger)
}

// handleRestoreMemoryVersion restores a memory's text to the given version. The pre-restore
// text is snapshotted as a new (system-authored) version.
func (s *Server) handleRestoreMemoryVersion(w http.ResponseWriter, r *http.Request) {
	userID := r.Context().Value(contextKeyUserID).(string)
	teamID := chi.URLParam(r, "team_id") // Already validated by middleware
	memoryID := chi.URLParam(r, "id")

	versionNumber, ok := s.parseVersionNumber(w, chi.URLParam(r, "version_number"))
	if !ok {
		return
	}

	s.logger.With(
		"service", serverLogServiceName,
		"handler", "handleRestoreMemoryVersion",
		"user_id", userID,
		"team_id", teamID,
		"memory_id", memoryID,
		"version_number", versionNumber,
	).Info("Restore memory version request received")

	memory, err := s.container.MemoryService().RestoreMemoryVersion(
		r.Context(), userID, teamID, memoryID, versionNumber, resourceaccess.WriteOriginFromContext(r.Context()),
	)
	if err != nil {
		s.handleMemoryVersionError(w, userID, memoryID, err)
		return
	}

	// A restore is an update that arrived through a channel like any other
	// (#1418): recorded, it is not an unknown write in the metrics.
	s.recordResourceWrite(r.Context(), userID, models.WriteActionUpdate, writtenMemory(teamID, memory))
	s.recordAuditWrite(r.Context(),
		auditRestored(teamID, resourceTypeMemory, memory.ID, memoryAuditState(memory), versionNumber))
	s.recordMemoryActivity(r.Context(), memoryActivityParams{
		userID: userID, teamID: teamID, activityType: activities.ActivityTypeMemoryUpdated,
		memoryID: memoryID, description: "Restored memory",
	}, r)

	writeOK(w, memory, s.logger)
}

// handleMemoryVersionError maps content-version lookup errors to HTTP responses,
// distinguishing a missing memory/version (404) from other failures (500).
func (s *Server) handleMemoryVersionError(w http.ResponseWriter, userID, memoryID string, err error) {
	s.logger.With(
		"service", serverLogServiceName,
		"handler", "memoryVersion",
		"user_id", userID,
		"memory_id", memoryID,
		"error", fmt.Sprintf("%+v", err),
	).Error("Failed to process memory version request")

	if errors.Is(err, repositories.ErrMemoryNotFound) || strings.Contains(err.Error(), "not found") {
		writeErrorResponse(w, nil, "not_found", "Not found", http.StatusNotFound)
		return
	}

	writeErrorResponse(w, nil, "internal_error", "Failed to process memory version request",
		http.StatusInternalServerError)
}

// memoryActivityParams identifies the memory an activity is recorded for.
type memoryActivityParams struct {
	userID       string
	teamID       string
	activityType string
	memoryID     string
	description  string
}

// recordMemoryActivity records an activity related to memory operations
func (s *Server) recordMemoryActivity(ctx context.Context, p memoryActivityParams, r *http.Request) {
	userAgent := r.Header.Get("User-Agent")
	sourceIP := clientIP(r)

	req := activities.CreateActivityRequest{
		ActivityType: p.activityType,
		EntityType:   activities.EntityTypeMemory,
		EntityID:     &p.memoryID,
		Description:  p.description,
		UserAgent:    &userAgent,
		SourceIP:     &sourceIP,
		SessionID:    nil, // We'll implement session tracking later
		TeamID:       activityTeamID(p.teamID),
	}

	_, err := s.container.ActivityService().RecordActivity(ctx, p.userID, req)
	if err != nil {
		s.logger.With(
			"service", serverLogServiceName,
			"user_id", p.userID,
			"activity_type", p.activityType,
			"entity_id", p.memoryID,
			"error", fmt.Sprintf("%+v", err),
		).Error("Failed to record memory activity")
	}
}
