package services

import (
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strings"
)

// explicitRefPrefix is the canonical prompt reference prefix: @prompt:<slug>
// or @prompt:<team-slug>/<slug> for a shared team's prompt (#1712).
const explicitRefPrefix = "@prompt:"

// ErrPromptShareCrossTeamReference is returned when a prompt share link and a
// shared-team prompt reference (@prompt:team-slug/slug) would coexist on the
// same prompt (#1712).
var ErrPromptShareCrossTeamReference = errors.New(
	"prompts that reference a shared team's prompt cannot have a share link",
)

var (
	// explicitRefRegex matches an explicit @prompt:slug or @prompt:team-slug/slug
	// reference (#1712). A match preceded by a word character (mail@prompt:x) is
	// literal text; that check lives in parsePromptReferences because Go's regexp
	// has no lookbehind.
	explicitRefRegex = regexp.MustCompile(`@prompt:(?:([a-zA-Z0-9_-]+)/)?([a-zA-Z0-9_-]+)`)
	// legacyRefRegex matches a bare @slug, the pre-#1097 reference syntax. It
	// also matches emails, handles and git@host remotes, which is why a legacy
	// reference only ever expands when it resolves (and never in strict mode).
	legacyRefRegex = regexp.MustCompile(`@([a-zA-Z0-9_-]+)`)
)

// RenderOptions tunes how a prompt is rendered.
type RenderOptions struct {
	// Strict resolves only explicit @prompt:slug (and @prompt:team-slug/slug)
	// references, leaving a bare @word as literal text, and fails the render
	// with ErrUnresolvedReferences when an explicit reference does not resolve (#1097).
	Strict bool
}

// ErrUnresolvedReferences is returned by a strict render when one or more
// explicit @prompt:slug (or @prompt:team-slug/slug) references do not resolve.
type ErrUnresolvedReferences struct {
	// Slugs are the unresolved references ("slug" or "team-slug/slug"),
	// deduplicated in first-occurrence order.
	Slugs []string
}

func (e *ErrUnresolvedReferences) Error() string {
	return fmt.Sprintf("unresolved prompt references: %s", strings.Join(e.Slugs, ", "))
}

// promptRef is one reference found in a prompt body.
type promptRef struct {
	// Start and End delimit the whole reference (@prompt:team-slug/slug,
	// @prompt:slug, or @slug) in the parsed body, as byte offsets suitable for
	// slicing.
	Start, End int
	// TeamSlug is non-empty for explicit cross-team references
	// (@prompt:team-slug/slug) and empty for same-team references (#1712).
	TeamSlug string
	Slug     string
	// Explicit is true for @prompt:... and false for a legacy bare @slug.
	Explicit bool
}

func (r promptRef) isCrossTeam() bool {
	return r.TeamSlug != ""
}

// display returns the canonical target string without the @prompt: prefix:
// "team-slug/slug" for a cross-team reference, or "slug" for a same-team one.
func (r promptRef) display() string {
	if r.TeamSlug != "" {
		return r.TeamSlug + "/" + r.Slug
	}
	return r.Slug
}

// refVisitKey uniquely identifies a prompt in a cycle-detection visited set so
// same-slug prompts in different teams never collide while cross-team cycles do.
func refVisitKey(teamID, slug string) string {
	return teamID + "\x00" + slug
}

// hasCrossTeamPromptReference reports whether body contains any unescaped
// explicit cross-team prompt reference (@prompt:team-slug/slug).
func hasCrossTeamPromptReference(body string) bool {
	bodyForParse := strings.ReplaceAll(body, "@@", escapedAtSentinel)
	for _, ref := range parsePromptReferences(bodyForParse) {
		if ref.isCrossTeam() {
			return true
		}
	}
	return false
}

// parsePromptReferences returns the references in body, ordered by position.
// The caller replaces escaped @@ sequences first, so an escape never parses as
// a reference. A legacy match never overlaps an explicit one: the bare
// "@prompt" prefix of an explicit reference is not itself a reference.
func parsePromptReferences(body string) []promptRef {
	explicit := explicitRefRegex.FindAllStringSubmatchIndex(body, -1)
	refs := make([]promptRef, 0, len(explicit))
	claimed := make(map[int]bool)

	for _, m := range explicit {
		if m[0] > 0 && isRefWordByte(body[m[0]-1]) {
			continue // mail@prompt:x is literal text, not a reference
		}
		var teamSlug string
		if m[2] >= 0 && m[3] >= 0 {
			teamSlug = body[m[2]:m[3]]
		}
		refs = append(refs, promptRef{
			Start:    m[0],
			End:      m[1],
			TeamSlug: teamSlug,
			Slug:     body[m[4]:m[5]],
			Explicit: true,
		})
		claimed[m[0]] = true
	}

	for _, m := range legacyRefRegex.FindAllStringSubmatchIndex(body, -1) {
		if claimed[m[0]] {
			continue
		}
		refs = append(refs, promptRef{Start: m[0], End: m[1], Slug: body[m[2]:m[3]]})
	}

	if len(refs) == 0 {
		return nil // no references is a nil slice, as before the pre-allocation
	}
	sort.Slice(refs, func(i, j int) bool { return refs[i].Start < refs[j].Start })
	return refs
}

// isRefWordByte reports whether b is a word character ([A-Za-z0-9_]).
func isRefWordByte(b byte) bool {
	return b == '_' || ('0' <= b && b <= '9') || ('a' <= b && b <= 'z') || ('A' <= b && b <= 'Z')
}
