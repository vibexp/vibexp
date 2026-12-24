package server

import (
	"context"
	"log/slog"
	"net/http"

	apierrors "github.com/vibexp/vibexp/internal/errors"
	"github.com/vibexp/vibexp/internal/services/activities"
)

// ActivityRecorder provides helper methods for recording activities
type ActivityRecorder struct {
	activityService activities.ActivityService
}

// NewActivityRecorder creates a new activity recorder
func NewActivityRecorder(activityService activities.ActivityService) *ActivityRecorder {
	return &ActivityRecorder{
		activityService: activityService,
	}
}

// RecordAuthActivity records authentication-related activities
func (ar *ActivityRecorder) RecordAuthActivity(
	ctx context.Context, userID, activityType string, sessionID *string,
	metadata map[string]interface{}, r *http.Request,
) {
	// Skip activity recording if service is not available (e.g., during tests)
	if ar.activityService == nil {
		slog.Debug("Activity service not available, skipping activity recording")
		return
	}

	sourceIP := clientIP(r)
	userAgent := r.UserAgent()

	if metadata == nil {
		metadata = make(map[string]interface{})
	}
	// A path can carry a bearer credential (an invitation token); the stored
	// activity must not.
	metadata["endpoint"] = apierrors.RedactSensitivePath(r.URL.Path)
	metadata["method"] = r.Method

	err := ar.activityService.RecordAuthActivity(
		ctx, userID, activityType, sessionID, metadata, &sourceIP, &userAgent,
	)
	if err != nil {
		slog.With("error", err).
			With(
				"user_id", userID,
				"activity_type", activityType,
			).
			Error("Failed to record auth activity")
	}
}

// resourceActivityParams groups the descriptive fields of a recorded resource
// activity so recording helpers stay within the parameter budget (go:S107).
type resourceActivityParams struct {
	userID string
	// teamID is the team the activity happened in, and through it the
	// organization (#1774). Empty for an activity that belongs to no team.
	teamID       string
	activityType string
	entityType   string
	entityID     *string
	description  string
	metadata     map[string]interface{}
}

// activityTeamID is the team of an activity as the activity service takes it:
// nil when there is none.
func activityTeamID(teamID string) *string {
	if teamID == "" {
		return nil
	}
	return &teamID
}

// RecordResourceActivity records resource management activities
func (ar *ActivityRecorder) RecordResourceActivity(
	ctx context.Context, p resourceActivityParams, r *http.Request,
) {
	// Skip activity recording if service is not available (e.g., during tests)
	if ar.activityService == nil {
		slog.Debug("Activity service not available, skipping activity recording")
		return
	}

	metadata := p.metadata
	if metadata == nil {
		metadata = make(map[string]interface{})
	}
	metadata["endpoint"] = r.URL.Path
	metadata["method"] = r.Method
	metadata["user_agent"] = r.UserAgent()
	metadata["source_ip"] = clientIP(r)

	_, err := ar.activityService.RecordActivity(ctx, p.userID, activities.CreateActivityRequest{
		ActivityType: p.activityType,
		EntityType:   p.entityType,
		EntityID:     p.entityID,
		Description:  p.description,
		Metadata:     metadata,
		TeamID:       activityTeamID(p.teamID),
	})
	if err != nil {
		slog.With("error", err).
			With(
				"user_id", p.userID,
				"activity_type", p.activityType,
				"entity_type", p.entityType,
			).
			Error("Failed to record resource activity")
	}
}

// RecordAPIKeyUsage records API key usage activities
func (ar *ActivityRecorder) RecordAPIKeyUsage(
	ctx context.Context, userID, apiKeyID, endpoint string, r *http.Request,
) {
	metadata := map[string]interface{}{
		"endpoint":   endpoint,
		"method":     r.Method,
		"user_agent": r.UserAgent(),
		"source_ip":  clientIP(r),
	}

	description := "API key used for " + endpoint

	ar.RecordResourceActivity(ctx, resourceActivityParams{
		userID:       userID,
		activityType: activities.ActivityTypeAPIKeyUsed,
		entityType:   activities.EntityTypeAPIKey,
		entityID:     &apiKeyID,
		description:  description,
		metadata:     metadata,
	}, r)
}

// Note: Removed automatic activity tracking middleware as we have explicit
// activity recording in individual handlers which provides more meaningful
// and specific activity tracking without noise or redundancy.

// Helper methods for activity recording in handlers

// promptActivityParams identifies the prompt an activity is recorded for.
// promptID is the UUID stored as entity_id; slug is kept in metadata for debugging.
type promptActivityParams struct {
	userID       string
	teamID       string
	activityType string
	promptID     string
	slug         string
	description  string
}

// recordPromptActivity records prompt-related activities.
func (s *Server) recordPromptActivity(
	ctx context.Context, p promptActivityParams, r *http.Request,
) {
	ar := NewActivityRecorder(s.activityService)
	ar.RecordResourceActivity(ctx, resourceActivityParams{
		userID:       p.userID,
		teamID:       p.teamID,
		activityType: p.activityType,
		entityType:   activities.EntityTypePrompt,
		entityID:     &p.promptID,
		description:  p.description,
		metadata: map[string]interface{}{
			"prompt_slug": p.slug,
		},
	}, r)
}

// artifactActivityParams identifies the artifact an activity is recorded for.
type artifactActivityParams struct {
	userID       string
	teamID       string
	activityType string
	artifactID   string
	projectName  string
	slug         string
	description  string
}

// recordArtifactActivity records artifact-related activities
func (s *Server) recordArtifactActivity(ctx context.Context, p artifactActivityParams, r *http.Request) {
	ar := NewActivityRecorder(s.activityService)
	ar.RecordResourceActivity(ctx, resourceActivityParams{
		userID:       p.userID,
		teamID:       p.teamID,
		activityType: p.activityType,
		entityType:   activities.EntityTypeArtifact,
		entityID:     &p.artifactID,
		description:  p.description,
		metadata: map[string]interface{}{
			"project_name":  p.projectName,
			"artifact_slug": p.slug,
		},
	}, r)
}

// recordAPIKeyActivity records API key-related activities
func (s *Server) recordAPIKeyActivity(
	ctx context.Context, userID, activityType,
	apiKeyID, description string, r *http.Request,
) {
	ar := NewActivityRecorder(s.activityService)
	ar.RecordResourceActivity(ctx, resourceActivityParams{
		userID:       userID,
		activityType: activityType,
		entityType:   activities.EntityTypeAPIKey,
		entityID:     &apiKeyID,
		description:  description,
	}, r)
}

// recordGitHubImportActivity records GitHub import-related activities. An empty
// entityID in p is normalized to a nil entity id on the recorded activity.
func (s *Server) recordGitHubImportActivity(
	ctx context.Context, p resourceActivityParams, r *http.Request,
) {
	ar := NewActivityRecorder(s.activityService)
	if p.entityID != nil && *p.entityID == "" {
		p.entityID = nil
	}
	ar.RecordResourceActivity(ctx, p, r)
}
