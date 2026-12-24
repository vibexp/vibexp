package services

import (
	"context"

	"github.com/vibexp/vibexp/internal/models"
	"github.com/vibexp/vibexp/internal/services/audit"
)

// recordOrganizationSettingsChange records change as one
// organization.settings.updated event, with the metadata shape of
// team.settings.updated. label names the settings surface to a reader of the
// log. Call it only after the write has committed; it never fails the caller,
// and a nil recorder records nothing. change.TeamID is not used.
func recordOrganizationSettingsChange(
	ctx context.Context, recorder audit.Recorder, organizationID, label string, change teamSettingsChange,
) {
	audit.SafeRecord(ctx, recorder, audit.Event{
		Operation:      models.AuditOpOrganizationSettingsUpdated,
		Actor:          auditActorID(change.ActorID),
		OrganizationID: organizationID,
		ResourceType:   models.AuditResourceTypeOrganizationSettings,
		ResourceName:   label,
		Metadata:       teamSettingsChangeMetadata(change),
	})
}
