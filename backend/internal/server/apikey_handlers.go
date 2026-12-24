package server

import (
	"encoding/json"
	stderrors "errors"
	"fmt"
	"net/http"

	"github.com/go-chi/chi/v5"

	"github.com/vibexp/vibexp/internal/errors"
	"github.com/vibexp/vibexp/internal/models"
	"github.com/vibexp/vibexp/internal/repositories"
	"github.com/vibexp/vibexp/internal/services"
	"github.com/vibexp/vibexp/internal/services/activities"
)

const (
	apikeyMsgValidationFailed = "Request validation failed"
)

func (s *Server) handleCreateAPIKey(w http.ResponseWriter, r *http.Request) {
	userID := r.Context().Value(contextKeyUserID).(string)

	s.logger.With(
		"service", serverLogServiceName,
		"handler", "handleCreateAPIKey",
		"user_id", userID,
	).
		Info("API key creation request received")

	var req models.CreateAPIKeyRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		s.logAPIKeyError("handleCreateAPIKey", userID, "Failed to decode request body", err)
		apiErr := errors.NewBadRequestError("Invalid request body")
		errors.WriteJSONError(w, r, apiErr)
		return
	}

	if !s.validateAPIKeyName(w, r, userID, req.Name) {
		return
	}

	if !s.validateIntegrationCodes(w, r, userID, req.IntegrationCodes) {
		return
	}

	if !normalizeOptionalUUID(w, fieldOrganizationID, &req.OrganizationID) {
		return
	}

	apiKey, fullKey, err := s.container.APIKeyService().
		GenerateAPIKey(r.Context(), userID, req.OrganizationID, req.Name, req.IntegrationCodes)
	if stderrors.Is(err, services.ErrOrganizationNotFound) {
		errors.WriteJSONError(w, r, errors.NewResourceNotFoundError("organization", "Organization not found"))
		return
	}
	if stderrors.Is(err, services.ErrOrganizationRequired) {
		errors.WriteJSONError(w, r, errors.NewValidationError(
			"organization_id is required because you are in several organizations",
			[]errors.ValidationError{errors.NewRequiredFieldError(fieldOrganizationID)}))
		return
	}
	if err != nil {
		s.logger.With(
			"service", serverLogServiceName,
			"handler", "handleCreateAPIKey",
			"user_id", userID,
			"name", req.Name,
			"integrations", req.IntegrationCodes,
			"error", fmt.Sprintf("%+v", err),
		).Error("Failed to generate API key")
		apiErr := errors.NewInternalError("Failed to generate API key")
		errors.WriteJSONError(w, r, apiErr)
		return
	}

	s.logger.With(
		"service", serverLogServiceName,
		"handler", "handleCreateAPIKey",
		"user_id", userID,
		"api_key_id", apiKey.ID,
		"name", req.Name,
		"integrations", apiKey.Integrations,
	).Info("API key created successfully")

	s.recordAPIKeyActivity(
		r.Context(), userID, activities.ActivityTypeAPIKeyCreated,
		apiKey.ID, "Created new API key: "+req.Name, r,
	)
	s.auditAPIKey(r.Context(), models.AuditOpAuthAPIKeyCreated, apiKey.OrganizationID, apiKey.ID, apiKey.Name)
	if s.metrics != nil {
		s.metrics.RecordAPIKeyCreated(r.Context())
	}

	s.writeAPIKeyResponse(w, apiKey, fullKey)
}

func (s *Server) validateAPIKeyName(w http.ResponseWriter, r *http.Request, userID, name string) bool {
	if name == "" {
		s.logger.With(
			"service", serverLogServiceName,
			"handler", "handleCreateAPIKey",
			"user_id", userID,
		).
			Error("API key name is required")
		validationErrs := []errors.ValidationError{
			errors.NewRequiredFieldError("name"),
		}
		apiErr := errors.NewValidationError(apikeyMsgValidationFailed, validationErrs)
		errors.WriteJSONError(w, r, apiErr)
		return false
	}

	if len(name) > 255 {
		s.logger.With(
			"service", serverLogServiceName,
			"handler", "handleCreateAPIKey",
			"user_id", userID,
			"name_len", len(name),
		).Error("API key name too long")
		validationErrs := []errors.ValidationError{
			errors.NewMaxLengthError("name", 255),
		}
		apiErr := errors.NewValidationError(apikeyMsgValidationFailed, validationErrs)
		errors.WriteJSONError(w, r, apiErr)
		return false
	}

	return true
}

func (s *Server) validateIntegrationCodes(w http.ResponseWriter, r *http.Request, userID string, codes []string) bool {
	if len(codes) == 0 {
		s.logger.With(
			"service", serverLogServiceName,
			"handler", "handleCreateAPIKey",
			"user_id", userID,
		).
			Warn("No integration codes provided")
		apiErr := errors.NewValidationError(
			"At least one integration must be selected",
			[]errors.ValidationError{{Field: "integration_codes", Message: "required"}},
		)
		errors.WriteJSONError(w, r, apiErr)
		return false
	}

	// Validate each individual integration code
	validCodes := models.ValidIntegrationCodes()
	validCodesMap := make(map[string]bool)
	for _, code := range validCodes {
		validCodesMap[code] = true
	}

	for _, code := range codes {
		if !validCodesMap[code] {
			s.logger.With(
				"service", serverLogServiceName,
				"handler", "handleCreateAPIKey",
				"user_id", userID,
				"invalid_code", code,
				"valid_codes", validCodes,
			).Warn("Invalid integration code provided")
			apiErr := errors.NewValidationError(
				"Invalid integration code",
				[]errors.ValidationError{{
					Field:   "integration_codes",
					Message: "invalid integration code: " + code,
				}},
			)
			errors.WriteJSONError(w, r, apiErr)
			return false
		}
	}

	return true
}

func (s *Server) logAPIKeyError(handler, userID, msg string, err error) {
	s.logger.With(
		"service", serverLogServiceName,
		"handler", handler,
		"user_id", userID,
		"error", fmt.Sprintf("%+v", err),
	).
		Error(msg)
}

func (s *Server) writeAPIKeyResponse(w http.ResponseWriter, apiKey *models.APIKey, fullKey string) {
	response := models.CreateAPIKeyResponse{
		APIKey:    *apiKey,
		FullKey:   fullKey,
		KeyPrefix: apiKey.KeyPrefix,
	}

	writeOK(w, response, s.logger)
}

func (s *Server) handleListAPIKeys(w http.ResponseWriter, r *http.Request) {
	userID := r.Context().Value(contextKeyUserID).(string)

	s.logger.With(
		"service", serverLogServiceName,
		"handler", "handleListAPIKeys",
		"user_id", userID,
	).
		Info("API keys list request received")

	apiKeys, err := s.container.APIKeyService().GetAPIKeysByUserID(r.Context(), userID)
	if err != nil {
		s.logger.With(
			"service", serverLogServiceName,
			"handler", "handleListAPIKeys",
			"user_id", userID,
			"error", fmt.Sprintf("%+v", err),
		).Error("Failed to get API keys")
		apiErr := errors.NewInternalError("Failed to get API keys")
		errors.WriteJSONError(w, r, apiErr)
		return
	}

	writeOK(w, apiKeys, s.logger)
}

func (s *Server) handleDeleteAPIKey(w http.ResponseWriter, r *http.Request) {
	userID := r.Context().Value(contextKeyUserID).(string)
	apiKeyID := chi.URLParam(r, "id")

	s.logger.With(
		"service", serverLogServiceName,
		"handler", "handleDeleteAPIKey",
		"user_id", userID,
		"api_key_id", apiKeyID,
	).
		Info("API key deletion request received")

	if apiKeyID == "" {
		s.logger.With(
			"service", serverLogServiceName,
			"handler", "handleDeleteAPIKey",
			"user_id", userID,
		).
			Error("API key ID is required")
		validationErrs := []errors.ValidationError{
			errors.NewRequiredFieldError("id"),
		}
		apiErr := errors.NewValidationError(apikeyMsgValidationFailed, validationErrs)
		errors.WriteJSONError(w, r, apiErr)
		return
	}

	// A non-UUID id can never match a stored key; reject it before it reaches
	// Postgres, which would fail the uuid cast (22P02) and surface as a 500.
	if !isValidUUID(apiKeyID) {
		s.writeDeleteAPIKeyError(w, r, userID, apiKeyID, repositories.ErrAPIKeyNotFound)
		return
	}

	deleted := s.apiKeyForAudit(r.Context(), userID, apiKeyID) // gone after the delete
	if err := s.container.APIKeyService().DeleteAPIKey(r.Context(), userID, apiKeyID); err != nil {
		s.writeDeleteAPIKeyError(w, r, userID, apiKeyID, err)
		return
	}

	s.logger.With(
		"service", serverLogServiceName,
		"handler", "handleDeleteAPIKey",
		"user_id", userID,
		"api_key_id", apiKeyID,
	).
		Info("API key deleted successfully")

	// Record activity for API key deletion
	s.recordAPIKeyActivity(
		r.Context(), userID, activities.ActivityTypeAPIKeyDeleted,
		apiKeyID, "Deleted API key: "+apiKeyID, r,
	)
	s.auditAPIKey(r.Context(), models.AuditOpAuthAPIKeyRevoked, deleted.OrganizationID, apiKeyID, deleted.Name)

	writeNoContent(w)
}

// writeDeleteAPIKeyError answers a failed API key delete: a missing key is a
// 404 logged at INFO (an expected client condition), anything else a 500.
func (s *Server) writeDeleteAPIKeyError(w http.ResponseWriter, r *http.Request, userID, apiKeyID string, err error) {
	logger := s.logger.With(
		"service", serverLogServiceName,
		"handler", "handleDeleteAPIKey",
		"user_id", userID,
		"api_key_id", apiKeyID,
	)
	if stderrors.Is(err, repositories.ErrAPIKeyNotFound) {
		logger.Info("API key not found")
		errors.WriteJSONError(w, r, errors.NewResourceNotFoundError("api_key", "API key not found"))
		return
	}
	logger.With("error", fmt.Sprintf("%+v", err)).Error("Failed to delete API key")
	errors.WriteJSONError(w, r, errors.NewInternalError("Failed to delete API key"))
}
