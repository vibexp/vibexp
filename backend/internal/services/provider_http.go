package services

import (
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// Shared outbound-HTTP construction for the bring-your-own provider clients
// (embedding + model). Both take a caller-supplied base_url and connect to it,
// so both must go through the SSRF guard — the destination is attacker-chosen
// on any instance where a team member can edit provider settings (#464).

// Fixed categories for ValidateProviderResponse.Details.ErrorDetails.
//
// The raw error used to be echoed here, which handed the caller a precise
// success/failure oracle: "connection refused" vs "status 401" vs a DNS failure
// cleanly separates a closed port, an open port, and an authenticated service on
// the host's internal network. These categories tell an operator what to fix
// without distinguishing those cases; the real error is logged server-side (#464).
const (
	providerErrDestinationNotAllowed = "destination_not_allowed"
	providerErrMisconfigured         = "misconfigured_provider"
	providerErrUnauthorized          = "unauthorized"
	providerErrBadDimension          = "bad_dimension"
	providerErrConnectionFailed      = "connection_failed"
)

// logProviderValidationFailure records the real failure server-side, where the
// detail is useful, instead of returning it to the caller.
func logProviderValidationFailure(kind, baseURL string, err error) {
	slog.Warn("Provider validation probe failed",
		"provider_kind", kind,
		"base_url", baseURL,
		"error", err,
	)
}

// validateProviderBaseURLScheme rejects a base_url whose scheme is not http or
// https. Without this, schemes like file:// or gopher:// reach the transport and
// the dial-time guard (which only sees IPs) is not the right place to catch it.
func validateProviderBaseURLScheme(baseURL string) error {
	parsed, err := url.Parse(baseURL)
	if err != nil {
		return fmt.Errorf("invalid base_url: %w", err)
	}
	switch strings.ToLower(parsed.Scheme) {
	case "http", "https":
		return nil
	case "":
		return fmt.Errorf("base_url must include a scheme (http or https)")
	default:
		return fmt.Errorf("base_url scheme %q is not supported (use http or https)", parsed.Scheme)
	}
}

// ValidateProviderBaseURL rejects a base_url that could never be requested, and
// one that carries credentials: the URL is returned by the API and recorded in
// the audit log, so a secret belongs in the API key.
func ValidateProviderBaseURL(baseURL string) error {
	if err := validateProviderBaseURLScheme(baseURL); err != nil {
		return err
	}
	parsed, err := url.Parse(baseURL)
	if err != nil {
		return fmt.Errorf("invalid base_url: %w", err)
	}
	if parsed.Hostname() == "" {
		return fmt.Errorf("base_url must include a host")
	}
	if parsed.User != nil {
		return fmt.Errorf("base_url must not include credentials")
	}
	// Request paths are appended to the URL, so these could never work, and a
	// query is another place to put a key.
	if parsed.RawQuery != "" || parsed.ForceQuery || parsed.Fragment != "" {
		return fmt.Errorf("base_url must not include a query or a fragment")
	}
	return nil
}

// newProviderHTTPClient builds the HTTP client a provider uses to reach its
// configured base_url. The transport carries the guard's dial-time Control hook,
// so a hostname that resolves (or re-resolves) to a reserved range is refused at
// connect time — this is what covers DNS rebinding, and it applies to the stored
// provider's runtime traffic, not only the validate probe.
//
// It also covers REDIRECTS, which URL-level validation alone would miss: the
// client follows a 3xx with the same transport, so a public endpoint answering
// `302 Location: http://169.254.169.254/` still has to dial, and the hook
// rejects it there.
//
// A nil guard falls back to the fail-closed production policy rather than an
// unguarded client, so forgetting to thread one through cannot silently reopen
// the hole.
//
// The returned client is a cheap per-call-site wrapper: only its Timeout is its
// own (each call site keeps a distinct one — validation probes, completions,
// embeddings). The transport is the guard's shared one (#1082), so every
// provider built from the same guard pools connections instead of paying a
// fresh TCP+TLS handshake per construction. Nothing may mutate the returned
// client's Transport or call CloseIdleConnections on it — it is shared.
func newProviderHTTPClient(guard *ssrfGuard, timeout time.Duration) *http.Client {
	if guard == nil {
		guard = defaultSSRFGuard
	}
	return &http.Client{
		Timeout:   timeout,
		Transport: guard.sharedProviderTransport(),
	}
}

// isDuplicateProviderError reports whether a repository Create failure is the
// database's unique-constraint rejection rather than a real failure.
func isDuplicateProviderError(err error) bool {
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "already exists") ||
		strings.Contains(msg, "duplicate") ||
		strings.Contains(msg, "unique constraint")
}
