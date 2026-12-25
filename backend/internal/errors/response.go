package errors

import (
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"github.com/vibexp/vibexp/internal/contextkeys"
)

// neutralTypeURI is the RFC 9457 problem "type" that signals "no further
// information".
const neutralTypeURI = "about:blank"

// typeBaseURI is the base used to build the RFC 9457 "type" member of error
// responses, joined with the error code as "<base>/<code>". It defaults to the
// neutral "about:blank" (a valid problem "type" that signals "no further
// information"). Set it once at startup via SetTypeBaseURI (wired from
// config.ErrorTypeBaseURI) to point clients at hosted error-code docs.
//
// It is a package-level var rather than threaded through every constructor to
// keep the error constructors dependency-free; it is written exactly once
// during config load, before any request is served.
var typeBaseURI = neutralTypeURI

// SetTypeBaseURI configures the base URI used to build RFC 9457 "type" members.
// An empty value resets to the neutral "about:blank". Call this once at startup.
func SetTypeBaseURI(base string) {
	if base == "" {
		base = neutralTypeURI
	}
	typeBaseURI = base
}

// typeURI builds the RFC 9457 "type" URI for an error code. When the base is the
// neutral "about:blank" the code is not appended (about:blank is only meaningful
// on its own), otherwise the code is joined as "<base>/<code>".
func typeURI(code string) string {
	if typeBaseURI == neutralTypeURI {
		return neutralTypeURI
	}
	return typeBaseURI + "/" + code
}

// ValidationError represents a single validation error for a field
type ValidationError struct {
	Field      string `json:"field"`
	Message    string `json:"message"`
	Code       string `json:"code"`
	Constraint string `json:"constraint,omitempty"`
}

// APIError represents RFC 9457 compliant error response
type APIError struct {
	Type             string            `json:"type"`
	Title            string            `json:"title"`
	Status           int               `json:"status"`
	Detail           string            `json:"detail"`
	Code             string            `json:"code"`
	RequestID        string            `json:"request_id"`
	Timestamp        string            `json:"timestamp"`
	Instance         string            `json:"instance,omitempty"`
	ValidationErrors []ValidationError `json:"validation_errors,omitempty"`
	DuplicateEmails  []string          `json:"duplicate_emails,omitempty"`
	Metadata         map[string]any    `json:"metadata,omitempty"`
}

// Error makes *APIError satisfy the error interface so it can be returned
// directly from oapi-codegen strict-server handlers (and any other error
// path) instead of each domain wrapping it in a bespoke adapter type. The
// string is for logs only — the wire response is rendered by WriteJSONError
// as RFC 9457 application/problem+json, not from this value.
func (e *APIError) Error() string {
	return e.Code + ": " + e.Detail
}

// WriteJSONError writes an RFC 9457 compliant error response
func WriteJSONError(w http.ResponseWriter, r *http.Request, apiErr *APIError) {
	// Get request ID from context
	if apiErr.RequestID == "" {
		if reqID := contextkeys.GetRequestID(r.Context()); reqID != "" {
			apiErr.RequestID = reqID
		}
	}

	// Set timestamp if not already set
	if apiErr.Timestamp == "" {
		apiErr.Timestamp = time.Now().UTC().Format(time.RFC3339)
	}

	// Set instance to the request path if not already set
	if apiErr.Instance == "" {
		apiErr.Instance = RedactSensitivePath(r.URL.Path)
	}

	// Log the error with context logger at severity matching HTTP status.
	// 5xx → ERROR (server faults), 401/403/404 → INFO (expected client conditions),
	// other 4xx → WARN (client errors worth noting), others → INFO (defensive default).
	logger := contextkeys.GetLoggerFromContext(r.Context())
	logEvent := logger.With(
		"error_code", apiErr.Code,
		"error_detail", apiErr.Detail,
		"status", apiErr.Status,
		"instance", apiErr.Instance,
	)

	switch {
	case apiErr.Status >= 500 && clientClosed(w):
		logEvent.Info("Client closed the request before it was answered")
	case apiErr.Status >= 500:
		logEvent.Error(apiErr.Title)
	case apiErr.Status == http.StatusUnauthorized,
		apiErr.Status == http.StatusForbidden,
		apiErr.Status == http.StatusNotFound:
		logEvent.Info(apiErr.Title)
	case apiErr.Status >= 400:
		logEvent.Warn(apiErr.Title)
	default:
		logEvent.Info(apiErr.Title)
	}

	// Set content type and status code
	w.Header().Set("Content-Type", "application/problem+json")
	w.WriteHeader(apiErr.Status)

	// Write JSON response
	if err := json.NewEncoder(w).Encode(apiErr); err != nil {
		// If encoding fails, write a fallback error
		logger.Error("Failed to encode error response", "error", err)
		http.Error(w, "Internal Server Error", http.StatusInternalServerError)
	}
}

// NewAPIError creates a new APIError with required fields
func NewAPIError(code, title, detail string, status int) *APIError {
	return &APIError{
		Type:      typeURI(code),
		Title:     title,
		Status:    status,
		Detail:    detail,
		Code:      code,
		Timestamp: time.Now().UTC().Format(time.RFC3339),
	}
}

// githubWebhookPathPrefix is the per-App webhook route whose final path segment
// is an opaque routing token (#481).
const githubWebhookPathPrefix = "/api/v1/webhooks/github/"

// RedactSensitivePath strips secrets that live in a URL path.
//
// The GitHub webhook routing token grants the ability to submit
// signature-checked deliveries, so it is a credential sitting in a path
// segment. It must not reach an access log, an error-response `instance` field,
// or anything else that echoes the request path — all of which are widely
// readable and long-lived.
//
// It lives here rather than in the server package because BOTH the request
// logger and the error responder echo r.URL.Path, and one definition is what
// keeps them from diverging.
//
// An invitation token is one too (#1435): whoever holds it can read the
// invitation, and on a password-enabled instance create the invited account.
// Its segment is replaced and the rest of the path kept, so the log still says
// which invitation operation was called.
func RedactSensitivePath(path string) string {
	if strings.HasPrefix(path, githubWebhookPathPrefix) &&
		len(path) > len(githubWebhookPathPrefix) {
		return githubWebhookPathPrefix + redactedPathSegment
	}
	if rest, ok := strings.CutPrefix(path, invitationPathPrefix); ok && rest != "" {
		token, suffix, _ := strings.Cut(rest, "/")
		if token == invitationPendingSegment && suffix == "" {
			return path // GET /invitations/pending carries no token
		}
		if suffix != "" {
			return invitationPathPrefix + redactedPathSegment + "/" + suffix
		}
		return invitationPathPrefix + redactedPathSegment
	}
	return path
}

const (
	redactedPathSegment = "[redacted]"
	// invitationPathPrefix is the route prefix of the invitation operations
	// that carry the invitation token as the next path segment.
	invitationPathPrefix = "/api/v1/invitations/"
	// invitationPendingSegment is the one static segment under that prefix.
	invitationPendingSegment = "pending"
)
