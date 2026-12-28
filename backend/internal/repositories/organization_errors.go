package repositories

import (
	"fmt"

	"github.com/vibexp/vibexp/internal/models"
)

// TeamOverrideReenableError is returned by ReplaceTeamOverridePolicy when a
// request attempts to turn one or more switched-off setting groups back on
// (#1994).
type TeamOverrideReenableError struct {
	Groups []models.OrganizationSettingGroup
}

// Error implements error.
func (e *TeamOverrideReenableError) Error() string {
	return fmt.Sprintf("%s: %v", ErrTeamOverrideReenableNotAllowed.Error(), e.Groups)
}

// Unwrap makes errors.Is(err, ErrTeamOverrideReenableNotAllowed) hold.
func (e *TeamOverrideReenableError) Unwrap() error {
	return ErrTeamOverrideReenableNotAllowed
}
