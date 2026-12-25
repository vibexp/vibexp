package services

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"fmt"
	"log/slog"
	"strings"

	"github.com/vibexp/vibexp/internal/models"
	"github.com/vibexp/vibexp/internal/repositories"
)

// fallbackInviterName is used in the invitation email when the inviter has no
// display name and no usable email address — never expose the raw user ID to
// recipients (it looks like spam/phishing).
const fallbackInviterName = "A teammate"

// normalizeInvitees returns the addresses in the form they are stored in
// (models.NormalizeEmail), without blanks and without repeats, in first-seen
// order.
func normalizeInvitees(emails []string) []string {
	seen := make(map[string]struct{}, len(emails))
	out := make([]string, 0, len(emails))
	for _, email := range emails {
		normalized := models.NormalizeEmail(email)
		if normalized == "" {
			continue
		}
		if _, dup := seen[normalized]; dup {
			continue
		}
		seen[normalized] = struct{}{}
		out = append(out, normalized)
	}
	return out
}

// inviteesOutsideAllowlist returns the addresses an active allowlist does not
// admit; a nil allowlist admits everyone.
func inviteesOutsideAllowlist(
	ctx context.Context, allowlist AccessAllowlistResolver, emails []string,
) ([]string, error) {
	if allowlist == nil {
		return nil, nil
	}
	var rejected []string
	for _, email := range emails {
		allowed, _, err := allowlist.IsEmailAllowed(ctx, email)
		if err != nil {
			return nil, fmt.Errorf("failed to evaluate the access allowlist: %w", err)
		}
		if !allowed {
			rejected = append(rejected, email)
		}
	}
	return rejected, nil
}

// inviterDisplayName looks up the inviter and returns a human-readable
// name suitable for the invitation email. It falls back through:
//  1. user.Name (trimmed) when set
//  2. the local-part of user.Email (the segment before "@")
//  3. fallbackInviterName ("A teammate")
//
// A failed lookup degrades to the constant fallback so a transient DB blip
// never blocks an invitation — and never lets the raw user UUID reach the
// recipient.
func inviterDisplayName(
	ctx context.Context, users repositories.UserRepository, logger *slog.Logger, userID string,
) string {
	user, err := users.GetByID(ctx, userID)
	if err != nil {
		logger.With(
			"service", logServiceVibeXPAPI,
			"user_id", userID,
			"error", fmt.Sprintf("%+v", err),
		).Warn("Failed to resolve inviter display name; using fallback")
		return fallbackInviterName
	}
	if user == nil {
		return fallbackInviterName
	}

	if name := strings.TrimSpace(user.Name); name != "" {
		return name
	}

	if local, _, ok := strings.Cut(strings.TrimSpace(user.Email), "@"); ok {
		if local = strings.TrimSpace(local); local != "" {
			return local
		}
	}

	return fallbackInviterName
}

// newInvitationToken generates a secure random token for invitations
func newInvitationToken() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", fmt.Errorf("failed to generate random token: %w", err)
	}
	// RawURLEncoding (unpadded) keeps the token free of reserved characters, so it
	// survives a URL path segment untouched. Padded URLEncoding emits a trailing
	// '=' that clients percent-encode to %3D (#251). Existing padded tokens still
	// resolve — the handlers decode the path parameter before lookup.
	return base64.RawURLEncoding.EncodeToString(b), nil
}
