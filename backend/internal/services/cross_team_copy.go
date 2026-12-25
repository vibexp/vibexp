package services

import (
	"context"
	"errors"
	"fmt"

	"github.com/vibexp/vibexp/internal/authz"
	"github.com/vibexp/vibexp/internal/repositories"
)

// ErrCopySourceRequired is returned when a cross-team copy names no source
// team. The handler maps it to 400.
var ErrCopySourceRequired = errors.New("source team is required")

// ErrCopySourceIsDestination is returned when a cross-team copy names the
// destination as its own source. The handler maps it to 400: the request is
// well-formed but meaningless — every slug would collide with itself and the
// whole set would be reported as skipped, which reads like a bug rather than a
// no-op.
var ErrCopySourceIsDestination = errors.New("source team must differ from the destination team")

// AuthorizeCrossTeamCopy authorizes copying settings from one team to another
// (epic #827). Custom types (#829) are what can still be copied.
//
// It is the first operation in the codebase that touches two teams in one
// request:
//
//   - Being a member, or managing the team without being in it, is required on
//     BOTH teams: that is what the destination's own create path asks for.
//   - The DESTINATION is evaluated first. ErrPermissionDenied does not
//     distinguish non-membership from insufficient role, so both teams deny
//     identically and a caller learns nothing about a team they do not belong
//     to — including whether it exists.
//   - The teams must be in one organization. A source team of another one is
//     denied like a team the caller cannot access, also to a member of both.
//
// A denial wraps ErrPermissionDenied; a storage failure is propagated
// unchanged, so an unreachable database surfaces as 500 rather than 403.
func AuthorizeCrossTeamCopy(
	ctx context.Context,
	authorizer AuthorizationServiceInterface,
	teams repositories.TeamRepository,
	userID, destinationTeamID, sourceTeamID string,
) error {
	if sourceTeamID == "" {
		return ErrCopySourceRequired
	}
	if sourceTeamID == destinationTeamID {
		return ErrCopySourceIsDestination
	}

	// Destination first — see the doc comment. Both branches return the same
	// sentinel, and neither names the team, so the two are indistinguishable to
	// the caller.
	if err := memberOrManager(ctx, authorizer, userID, destinationTeamID); err != nil {
		if errors.Is(err, ErrPermissionDenied) {
			return errCopyDenied
		}
		return err
	}
	if err := memberOrManager(ctx, authorizer, userID, sourceTeamID); err != nil {
		if errors.Is(err, ErrPermissionDenied) {
			return errCopyDenied
		}
		return err
	}

	destination, err := teams.GetByID(ctx, destinationTeamID)
	if err != nil {
		return fmt.Errorf("failed to load the destination team of a copy: %w", err)
	}
	source, err := teams.GetByID(ctx, sourceTeamID)
	if err != nil {
		return fmt.Errorf("failed to load the source team of a copy: %w", err)
	}
	if source.OrganizationID != destination.OrganizationID {
		return errCopyDenied
	}
	return nil
}

// errCopyDenied does not say which of the two teams is the reason.
var errCopyDenied = fmt.Errorf("%w: cross-team copy requires access to both teams", ErrPermissionDenied)

// memberOrManager returns nil for a member of the team in any role and for its
// manager.
func memberOrManager(ctx context.Context, authorizer AuthorizationServiceInterface, userID, teamID string) error {
	denied := authorizer.IsMember(ctx, userID, teamID)
	if !errors.Is(denied, ErrPermissionDenied) {
		return denied
	}
	// Not a member, so only a manager can hold this. Allows, not Can: the
	// answer picks a branch and must not record a denial.
	manager, err := authorizer.Allows(ctx, userID, teamID, authz.TeamSettingsUpdate)
	if err != nil {
		return err
	}
	if !manager {
		return denied
	}
	return nil
}
