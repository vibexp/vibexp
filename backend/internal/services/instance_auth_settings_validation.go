package services

import (
	"errors"
	"fmt"
	"net/mail"
	"net/url"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/vibexp/vibexp/internal/models"
)

// ErrInvalidInstanceAuthProvider is wrapped by every
// ValidateInstanceAuthProvider failure, together with a *SettingsFieldError
// naming the field at fault.
var ErrInvalidInstanceAuthProvider = errors.New("invalid instance auth provider")

// ErrInvalidInstanceAuthAllowlist is wrapped by every
// ValidateInstanceAuthAllowlist failure, together with a *SettingsFieldError
// naming the list at fault and a message quoting the offending entry.
var ErrInvalidInstanceAuthAllowlist = errors.New("invalid instance auth allowlist")

// ErrInvalidInstanceAuthPolicy is wrapped by every ValidateInstanceAuthPolicy
// failure, together with a *SettingsFieldError naming the field at fault.
var ErrInvalidInstanceAuthPolicy = errors.New("invalid instance auth policy")

// ValidateInstanceAuthPolicy checks an authentication policy before it is
// stored: the registration mode must be one of models.RegistrationMode*. The
// database holds the same rule as a CHECK; this is what gives the caller a
// message naming the field.
func ValidateInstanceAuthPolicy(p models.InstanceAuthPolicy) error {
	if !models.ValidRegistrationMode(p.RegistrationMode) {
		return fmt.Errorf("%w: %w", ErrInvalidInstanceAuthPolicy,
			settingsInvalidValueError([]string{"registration_mode"},
				"registration_mode must be one of %s, %s, got %q",
				models.RegistrationModeOpen, models.RegistrationModeInviteOnly, p.RegistrationMode))
	}
	return nil
}

// instanceAuthProviderSlugPattern is a provider slug: lower-case, url-safe,
// 1–63 characters, not starting with a hyphen. It mirrors the CHECK on
// instance_auth_providers.slug (migration 019_consolidated); change both together.
var instanceAuthProviderSlugPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,62}$`)

// instanceAuthDomainLabel is one DNS label of an allowlisted email domain.
var instanceAuthDomainLabel = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)

// maxInstanceAuthDomainLength is the longest DNS name (RFC 1035).
const maxInstanceAuthDomainLength = 253

// ValidateInstanceAuthProvider checks a provider before it is stored, by the
// same rules for the admin API (#1238) and the boot-time import (#1232): a
// known type, a url-safe slug, a display name and client id, and an issuer URL
// on exactly the OIDC providers — an absolute https:// URL (http:// only for
// localhost / 127.0.0.1) with no query or fragment, and a role mapping only on
// OIDC providers (validateInstanceAuthRoleMapping). It does not inspect the
// client secret, which is ciphertext by the time a provider reaches storage.
func ValidateInstanceAuthProvider(p models.InstanceAuthProvider) error {
	if !p.Type.Valid() {
		return invalidInstanceAuthProvider("type", "type must be one of google, github, oidc, got %q", p.Type)
	}
	if !instanceAuthProviderSlugPattern.MatchString(p.Slug) {
		return invalidInstanceAuthProvider("slug",
			"slug must be 1-63 lower-case letters, digits or hyphens, not starting with a hyphen, got %q", p.Slug)
	}
	if strings.TrimSpace(p.DisplayName) == "" {
		return invalidInstanceAuthProvider("display_name", "display_name is required")
	}
	if strings.TrimSpace(p.ClientID) == "" {
		return invalidInstanceAuthProvider("client_id", "client_id is required")
	}
	if err := validateInstanceAuthIssuerURL(p.Type, p.IssuerURL); err != nil {
		return err
	}
	return validateInstanceAuthRoleMapping(p.Type, p.RolesClaim, p.AdminValues)
}

// Bounds of a provider's role mapping (#1643). The API spec publishes the same
// numbers (schemas/admin.yaml); change both together. The entry cap is checked
// on the submitted list, before exact duplicates are dropped, so it means what
// the spec's maxItems says.
const (
	maxInstanceAuthRolesClaimLength = 255
	maxInstanceAuthAdminValues      = 50
	maxInstanceAuthAdminValueLength = 255
)

// NormalizeInstanceAuthRoleMapping is the stored form of a submitted role
// mapping: the claim trimmed, with a blank claim meaning the mapping is off
// (nil), and the admin values de-duplicated exactly (case-sensitive), keeping
// the first occurrence's position. Values are never trimmed or case-folded, so
// a stored value is byte for byte what was entered; whitespace around one is
// rejected by validation instead. The returned slice is never nil. It fails only
// when more values are submitted than the cap allows, counted before duplicates
// are dropped.
func NormalizeInstanceAuthRoleMapping(rolesClaim *string, adminValues []string) (*string, []string, error) {
	if len(adminValues) > maxInstanceAuthAdminValues {
		return nil, nil, tooManyInstanceAuthAdminValues(len(adminValues))
	}
	values := make([]string, 0, len(adminValues))
	seen := make(map[string]struct{}, len(adminValues))
	for _, value := range adminValues {
		if _, dup := seen[value]; dup {
			continue
		}
		seen[value] = struct{}{}
		values = append(values, value)
	}
	return trimmedOrNil(rolesClaim), values, nil
}

func tooManyInstanceAuthAdminValues(n int) error {
	return invalidInstanceAuthProvider("admin_values",
		"admin_values must have at most %d entries, got %d", maxInstanceAuthAdminValues, n)
}

// validateInstanceAuthRoleMapping checks a normalized role mapping: only an
// OIDC provider may carry one, admin_values is non-empty exactly when
// roles_claim is set, the claim is a well-formed dotted path and each value is
// a bounded, non-blank string with no surrounding whitespace. The database
// holds the oidc-only and claim-iff-values rules as CHECKs (migration 024_consolidated).
func validateInstanceAuthRoleMapping(
	providerType models.InstanceAuthProviderType, rolesClaim *string, adminValues []string,
) error {
	if providerType != models.InstanceAuthProviderOIDC {
		if rolesClaim != nil {
			return invalidInstanceAuthProvider("roles_claim", "roles_claim is only allowed for oidc providers")
		}
		if len(adminValues) > 0 {
			return invalidInstanceAuthProvider("admin_values", "admin_values is only allowed for oidc providers")
		}
		return nil
	}
	if rolesClaim == nil {
		if len(adminValues) > 0 {
			return invalidInstanceAuthProvider("admin_values", "admin_values requires roles_claim")
		}
		return nil
	}
	if err := validateInstanceAuthRolesClaim(*rolesClaim); err != nil {
		return err
	}
	return validateInstanceAuthAdminValues(adminValues)
}

// validateInstanceAuthRolesClaim checks a claim path. The grammar is
// deliberately permissive: a URL-namespaced claim (https://example.com/roles)
// contains dots too, so only a structurally broken path is rejected.
func validateInstanceAuthRolesClaim(claim string) error {
	if claim == "" || utf8.RuneCountInString(claim) > maxInstanceAuthRolesClaimLength {
		return invalidInstanceAuthProvider("roles_claim",
			"roles_claim must be 1-%d characters", maxInstanceAuthRolesClaimLength)
	}
	if strings.IndexFunc(claim, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }) >= 0 {
		return invalidInstanceAuthProvider("roles_claim",
			"roles_claim must not contain whitespace or control characters, got %q", claim)
	}
	if strings.HasPrefix(claim, ".") || strings.HasSuffix(claim, ".") || strings.Contains(claim, "..") {
		return invalidInstanceAuthProvider("roles_claim",
			"roles_claim must be a dotted path with no empty segment, got %q", claim)
	}
	return nil
}

// validateInstanceAuthAdminValues checks the admin values of a set claim.
func validateInstanceAuthAdminValues(values []string) error {
	if len(values) == 0 {
		return invalidInstanceAuthProvider("admin_values", "admin_values is required when roles_claim is set")
	}
	if len(values) > maxInstanceAuthAdminValues {
		return tooManyInstanceAuthAdminValues(len(values))
	}
	for _, value := range values {
		if strings.TrimSpace(value) == "" || utf8.RuneCountInString(value) > maxInstanceAuthAdminValueLength {
			return invalidInstanceAuthProvider("admin_values",
				"each admin_values entry must be 1-%d characters and not blank, got %q",
				maxInstanceAuthAdminValueLength, value)
		}
		if strings.TrimSpace(value) != value {
			return invalidInstanceAuthProvider("admin_values",
				"admin_values entries must not start or end with whitespace, got %q", value)
		}
	}
	return nil
}

// validateInstanceAuthIssuerURL enforces "issuer URL iff OIDC" and the URL's
// shape.
func validateInstanceAuthIssuerURL(providerType models.InstanceAuthProviderType, issuer *string) error {
	if providerType != models.InstanceAuthProviderOIDC {
		if issuer != nil {
			return invalidInstanceAuthProvider("issuer_url", "issuer_url is only allowed for oidc providers")
		}
		return nil
	}
	if issuer == nil || strings.TrimSpace(*issuer) == "" {
		return invalidInstanceAuthProvider("issuer_url", "issuer_url is required for oidc providers")
	}

	return validateInstanceAuthIssuerShape(*issuer)
}

// validateInstanceAuthIssuerShape checks a present issuer: absolute, no
// credentials, query or fragment, https (http only on a loopback host).
func validateInstanceAuthIssuerShape(issuer string) error {
	u, err := url.Parse(issuer)
	if err != nil || u.Host == "" || u.Opaque != "" {
		return invalidInstanceAuthProvider("issuer_url", "issuer_url must be an absolute URL, got %q", issuer)
	}
	if u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" {
		return invalidInstanceAuthProvider("issuer_url",
			"issuer_url must not carry credentials, a query or a fragment, got %q", issuer)
	}
	if u.Scheme == "https" || (u.Scheme == "http" && isInstanceAuthLoopbackHost(u.Hostname())) {
		return nil
	}
	return invalidInstanceAuthProvider("issuer_url",
		"issuer_url must use https (http is allowed only for localhost), got %q", issuer)
}

// isInstanceAuthLoopbackHost reports whether host is one of the local hosts a
// plain-http issuer is allowed on (local development only).
func isInstanceAuthLoopbackHost(host string) bool {
	return strings.EqualFold(host, "localhost") || host == "127.0.0.1"
}

func invalidInstanceAuthProvider(field, format string, args ...any) error {
	return fmt.Errorf("%w: %w", ErrInvalidInstanceAuthProvider,
		settingsInvalidValueError([]string{field}, format, args...))
}

// ValidateInstanceAuthAllowlist validates and normalizes an allowlist, by the
// same rules for the admin API (#1238) and the boot-time import (#1232), and
// returns the lists to store. Every entry is trimmed and lower-cased;
// duplicates are dropped case-insensitively, keeping the first occurrence's
// position; blank entries are skipped, the way a blank entry in a
// comma-separated env var is. A domain must be a DNS name of at least two
// labels (no leading "@"); an email must be a bare address. The first invalid
// entry fails the whole allowlist, quoted in the error. The returned slices are
// never nil.
func ValidateInstanceAuthAllowlist(domains, emails []string) (normDomains, normEmails []string, err error) {
	normDomains, err = normalizeInstanceAuthAllowlistEntries("domains", domains, isInstanceAuthDomain)
	if err != nil {
		return nil, nil, err
	}
	normEmails, err = normalizeInstanceAuthAllowlistEntries("emails", emails, isInstanceAuthEmail)
	if err != nil {
		return nil, nil, err
	}
	return normDomains, normEmails, nil
}

// normalizeInstanceAuthAllowlistEntries trims, lower-cases, validates and
// dedupes one list.
func normalizeInstanceAuthAllowlistEntries(
	field string, entries []string, valid func(string) bool,
) ([]string, error) {
	normalized := make([]string, 0, len(entries))
	seen := make(map[string]struct{}, len(entries))
	for _, entry := range entries {
		value := strings.ToLower(strings.TrimSpace(entry))
		if value == "" {
			continue
		}
		if !valid(value) {
			return nil, fmt.Errorf("%w: %w", ErrInvalidInstanceAuthAllowlist,
				settingsInvalidValueError([]string{field}, "%s contains an invalid entry %q", field, entry))
		}
		if _, dup := seen[value]; dup {
			continue
		}
		seen[value] = struct{}{}
		normalized = append(normalized, value)
	}
	return normalized, nil
}

// isInstanceAuthDomain reports whether a normalized value is an email domain:
// a DNS name of at least two labels.
func isInstanceAuthDomain(domain string) bool {
	if len(domain) > maxInstanceAuthDomainLength {
		return false
	}
	labels := strings.Split(domain, ".")
	if len(labels) < 2 {
		return false
	}
	for _, label := range labels {
		if !instanceAuthDomainLabel.MatchString(label) {
			return false
		}
	}
	return true
}

// isInstanceAuthEmail reports whether a normalized value is a bare email
// address (no display name, no angle brackets) whose domain is an email domain.
func isInstanceAuthEmail(email string) bool {
	addr, err := mail.ParseAddress(email)
	if err != nil || addr.Name != "" || addr.Address != email {
		return false
	}
	at := strings.LastIndexByte(email, '@')
	return at > 0 && isInstanceAuthDomain(email[at+1:])
}
