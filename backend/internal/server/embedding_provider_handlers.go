package server

import (
	"context"
	stderrors "errors"
	"fmt"
	"net/http"
	"unicode/utf8"

	"github.com/go-chi/chi/v5"

	"github.com/vibexp/vibexp/internal/errors"
	"github.com/vibexp/vibexp/internal/models"
	"github.com/vibexp/vibexp/internal/services"
)

// maxEmbeddingPrefixLen caps query_prefix / document_prefix. They are prepended
// to every embedded query and document chunk, so a short instruction prefix is
// all that is intended; the cap keeps a stray large value from bloating every
// embed request.
const maxEmbeddingPrefixLen = 256

// appendRequestLimitErrors appends a range validation error for a batch_size or
// request_timeout_seconds outside the bounds the spec, the validate tags and the
// DB CHECKs share (#1665). A nil pointer (field omitted) is skipped. Shared by
// the save and connection-test handlers so both agree, and so an out-of-range
// value answers a 400 naming the field rather than a 500 from the CHECK
// constraint.
func appendRequestLimitErrors(
	ve []errors.ValidationError, batchSize, requestTimeoutSeconds *int,
) []errors.ValidationError {
	ve = appendIntRangeError(ve, fieldProviderBatchSize, batchSize,
		models.EmbeddingBatchSizeMin, models.EmbeddingBatchSizeMax)
	return appendIntRangeError(ve, fieldProviderRequestTimeout, requestTimeoutSeconds,
		models.EmbeddingRequestTimeoutSecondsMin, models.EmbeddingRequestTimeoutSecondsMax)
}

func appendIntRangeError(
	ve []errors.ValidationError, field string, value *int, minValue, maxValue int,
) []errors.ValidationError {
	if value == nil || (*value >= minValue && *value <= maxValue) {
		return ve
	}
	return append(ve, errors.ValidationError{
		Field:      field,
		Message:    fmt.Sprintf("Field '%s' must be between %d and %d", field, minValue, maxValue),
		Code:       "INVALID_RANGE",
		Constraint: fmt.Sprintf("%d-%d", minValue, maxValue),
	})
}

// appendPrefixLengthErrors appends a max-length validation error for each
// instruction prefix that exceeds maxEmbeddingPrefixLen. A nil pointer (field
// omitted) is skipped. Length is counted in characters (runes), matching the OpenAPI
// maxLength and the frontend validation — not bytes — so a multi-byte prefix is
// accepted up to the same documented limit.
func appendPrefixLengthErrors(
	ve []errors.ValidationError, queryPrefix, documentPrefix *string,
) []errors.ValidationError {
	if queryPrefix != nil && utf8.RuneCountInString(*queryPrefix) > maxEmbeddingPrefixLen {
		ve = append(ve, errors.NewMaxLengthError(fieldProviderQueryPrefix, maxEmbeddingPrefixLen))
	}
	if documentPrefix != nil && utf8.RuneCountInString(*documentPrefix) > maxEmbeddingPrefixLen {
		ve = append(ve, errors.NewMaxLengthError(fieldProviderDocumentPrefix, maxEmbeddingPrefixLen))
	}
	return ve
}

// enqueueTeamReembed generates the embeddings a team is missing, in the
// background and through the concurrency-bounded embedding path (#142):
// EmbeddingBackfillService republishes each entity's `.created` event, which the
// inline, per-provider-bounded EmbeddingWorker consumes, so a large regeneration
// never fans out unbounded onto the event bus.
//
// A per-team in-flight guard drops overlapping calls, so a repeated reprocess
// click never stacks duplicate bursts for the same team.
func (s *Server) enqueueTeamReembed(teamID string) {
	logger := s.logger.With(
		"service", serverLogServiceName,
		"component", "embedding-reembed",
		"team_id", teamID,
	)

	if _, inFlight := s.reembedInFlight.LoadOrStore(teamID, struct{}{}); inFlight {
		logger.Info("Team re-embed already in flight; skipping duplicate enqueue")
		return
	}

	go func() {
		defer s.reembedInFlight.Delete(teamID)
		result, err := s.container.EmbeddingBackfillService().Backfill(
			context.Background(),
			services.EmbeddingBackfillRequest{All: true, TeamID: teamID, MissingOnly: true},
		)
		if err != nil {
			logger.With("error", fmt.Sprintf("%+v", err)).
				Error("Background team re-embed failed")
			return
		}
		// The 202 response carries no counters, so this log line is the only place
		// the outcome is attributable to the team that triggered it. The counts are
		// PUBLISHES, not embeddings written — the service logs an embedding-coverage
		// snapshot separately (#755).
		logger.With(
			"total_seen", result.TotalSeen,
			"total_published", result.TotalPublished,
			"total_failed", result.TotalFailed,
		).Info("Background team re-embed published its events (generation is async)")
	}()
}

func (s *Server) logEmbeddingProviderError(
	handler, userID, providerID string,
	err error,
	msg string,
) {
	fields := []any{
		"service", serverLogServiceName,
		"handler", handler,
		"user_id", userID,
		"error", fmt.Sprintf("%+v", err),
	}
	if providerID != "" {
		fields = append(fields, "provider_id", providerID)
	}
	s.logger.With(fields...).Error(msg)
}

func (s *Server) handleGetEmbeddingCoverage(w http.ResponseWriter, r *http.Request) {
	userID := r.Context().Value(contextKeyUserID).(string)
	teamID := chi.URLParam(r, "team_id")

	s.logger.With(
		"service", serverLogServiceName,
		"handler", "handleGetEmbeddingCoverage",
		"user_id", userID,
	).Info("Embedding coverage request received")

	coverage, err := s.container.EmbeddingStatusService().GetCoverage(r.Context(), teamID)
	if err != nil {
		s.logger.With(
			"service", serverLogServiceName,
			"handler", "handleGetEmbeddingCoverage",
			"user_id", userID,
			"error", fmt.Sprintf("%+v", err),
		).Error("Failed to get embedding coverage")
		errors.WriteJSONError(w, r, errors.NewDatabaseError(
			"Failed to retrieve embedding coverage. Please try again later.",
		))
		return
	}

	writeOK(w, coverage, s.logger)
}

// handleReprocessEmbeddingProvider handles POST .../embedding-providers/{id}/reprocess.
// It re-drives embedding generation for the team's entities that are still missing
// an embedding, through the concurrency-bounded path (#142), and returns 202
// immediately — generation runs in the background and is idempotent
// (delete-then-insert per entity). The provider {id} must be one of the team's own
// legacy providers, but the work is team-scoped: reprocess enqueues the team's
// entity set, generated via the provider the team embeds with. A per-team
// in-flight guard makes repeat calls safe (no double fan-out).
func (s *Server) handleReprocessEmbeddingProvider(w http.ResponseWriter, r *http.Request) {
	userID := r.Context().Value(contextKeyUserID).(string)
	teamID := chi.URLParam(r, "team_id")
	providerID := chi.URLParam(r, "id")

	s.logger.With(
		"service", serverLogServiceName,
		"handler", "handleReprocessEmbeddingProvider",
		"user_id", userID,
		"provider_id", providerID,
	).Info("Embedding provider reprocess request received")

	// A team-wide re-embed spends the team's provider budget, so it is gated
	// like the settings that cause it (#464).
	if !s.requireProviderManagePermission(w, r, userID, teamID) {
		return
	}

	if providerID == "" {
		apiErr := errors.NewProviderValidationError(
			msgProviderIDRequiredInPath,
			[]errors.ValidationError{errors.NewRequiredFieldError("id")},
		)
		errors.WriteJSONError(w, r, apiErr)
		return
	}

	// Confirm the provider exists and belongs to the team before enqueuing, so a
	// bad id returns 404 rather than silently starting a team-wide re-embed.
	if _, err := s.container.EmbeddingProviderService().GetEmbeddingProvider(r.Context(), teamID, providerID); err != nil {
		s.logEmbeddingProviderError(
			"handleReprocessEmbeddingProvider", userID, providerID, err,
			"Failed to load provider for reprocess",
		)
		if stderrors.Is(err, services.ErrProviderNotFound) {
			errors.WriteJSONError(w, r, errors.NewProviderNotFoundError(providerID))
			return
		}
		errors.WriteJSONError(w, r, errors.NewDatabaseError(
			fmt.Sprintf("Failed to retrieve embedding provider '%s'. Please try again later.", providerID),
		))
		return
	}

	s.enqueueTeamReembed(teamID)

	writeJSON(w, http.StatusAccepted, map[string]interface{}{
		"status":  "accepted",
		"message": "Reprocessing missing embeddings for this team in the background.",
	}, s.logger)
}

// handleClearEmbeddings handles DELETE .../settings/embedding-providers/embeddings.
// It permanently deletes every stored embedding for the team (a destructive
// truncate) and returns 200 with the number of rows removed. Unlike reprocess it
// deletes directly via the repository and deliberately does NOT re-enqueue
// generation — the team's content stays unembedded until a later reprocess or an
// identity-changing provider update re-embeds it. The work is team-scoped
// (team middleware validates {team_id}); only the authenticated team's rows are
// touched.
func (s *Server) handleClearEmbeddings(w http.ResponseWriter, r *http.Request) {
	userID := r.Context().Value(contextKeyUserID).(string)
	teamID := chi.URLParam(r, "team_id")

	s.logger.With(
		"service", serverLogServiceName,
		"handler", "handleClearEmbeddings",
		"user_id", userID,
		"team_id", teamID,
	).Info("Clear embeddings request received")

	// Destructive: this deletes every embedding the team has. Owner/admin only (#464).
	if !s.requireProviderManagePermission(w, r, userID, teamID) {
		return
	}

	deleted, err := s.container.EmbeddingRepository().DeleteByTeam(r.Context(), teamID)
	if err != nil {
		s.logger.With(
			"service", serverLogServiceName,
			"handler", "handleClearEmbeddings",
			"user_id", userID,
			"team_id", teamID,
			"error", fmt.Sprintf("%+v", err),
		).Error("Failed to clear team embeddings")
		errors.WriteJSONError(w, r, errors.NewDatabaseError(
			"Failed to clear embeddings. Please try again later.",
		))
		return
	}

	s.logger.With(
		"service", serverLogServiceName,
		"handler", "handleClearEmbeddings",
		"user_id", userID,
		"team_id", teamID,
		"deleted", deleted,
	).Info("Cleared team embeddings")

	writeOK(w, models.ClearEmbeddingsResponse{DeletedCount: deleted}, s.logger)
}
