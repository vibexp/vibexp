package services

import (
	"context"
	"fmt"
	"log/slog"

	"github.com/vibexp/vibexp/internal/models"
	"github.com/vibexp/vibexp/internal/repositories"
	"github.com/vibexp/vibexp/internal/services/audit"
	"github.com/vibexp/vibexp/internal/storage"
)

// OrganizationPurger deletes the organizations whose scheduled deletion is due
// (#1780).
type OrganizationPurger interface {
	// Purge deletes every due organization with everything in it, the stored
	// objects of its attachments included. One that fails part-way is continued
	// on the next run and the others are still purged; failed counts them.
	// skipped is true, with nothing done, when another replica holds the purge
	// lock.
	Purge(ctx context.Context) (purged, failed int, skipped bool, err error)
}

// purgedCounts is what a purged organization held, in the audit event.
type purgedCounts struct {
	Members int64 `json:"members"`
	// Teams includes private workspaces.
	Teams     int   `json:"teams"`
	Projects  int64 `json:"projects"`
	Resources int64 `json:"resources"`
}

// OrganizationPurgeService implements OrganizationPurger.
type OrganizationPurgeService struct {
	purges        repositories.OrganizationPurgeRepository
	organizations repositories.AdminOrganizationRepository
	// store is nil when no attachment store is configured.
	store  storage.ObjectStore
	audit  audit.Recorder
	logger *slog.Logger
}

var _ OrganizationPurger = (*OrganizationPurgeService)(nil)

// NewOrganizationPurgeService creates the purge; a nil recorder audits nothing.
func NewOrganizationPurgeService(
	purges repositories.OrganizationPurgeRepository, organizations repositories.AdminOrganizationRepository,
	store storage.ObjectStore, recorder audit.Recorder, logger *slog.Logger,
) *OrganizationPurgeService {
	return &OrganizationPurgeService{
		purges: purges, organizations: organizations, store: store, audit: recorder, logger: logger,
	}
}

// Purge implements OrganizationPurger.
func (s *OrganizationPurgeService) Purge(ctx context.Context) (purged, failed int, skipped bool, err error) {
	acquired, release, err := s.purges.TryOrganizationPurgeLock(ctx)
	if err != nil {
		return 0, 0, false, fmt.Errorf("OrganizationPurgeService.Purge: %w", err)
	}
	if !acquired {
		return 0, 0, true, nil
	}
	defer func() {
		if releaseErr := release(); releaseErr != nil {
			s.logger.Warn("Failed to release the organization purge lock", "error", releaseErr)
		}
	}()

	due, err := s.purges.ListOrganizationsDueForPurge(ctx)
	if err != nil {
		return 0, 0, false, fmt.Errorf("OrganizationPurgeService.Purge: %w", err)
	}
	for _, organization := range due {
		done, purgeErr := s.purge(ctx, organization)
		if ctx.Err() != nil {
			return purged, failed, false, fmt.Errorf("OrganizationPurgeService.Purge: %w", ctx.Err())
		}
		switch {
		case purgeErr != nil:
			failed++
			s.logger.Warn("Failed to purge an organization", "organization_id", organization.ID, "error", purgeErr)
		case done:
			purged++
		}
	}
	return purged, failed, false, nil
}

func (s *OrganizationPurgeService) purge(
	ctx context.Context, organization models.PurgeDueOrganization,
) (bool, error) {
	// Counted before anything is deleted. A purge continued after a failure
	// counts what was left by then.
	before, err := s.organizations.Get(ctx, organization.ID)
	if err != nil {
		return false, err
	}
	teams, objects := 0, 0
	for {
		deleted := 0
		found, purgeErr := s.purges.PurgeNextTeam(ctx, organization.ID, func(keys []string) error {
			deleted = len(keys)
			if deleted > 0 && s.store == nil {
				s.logger.Warn("No attachment store is configured; the stored objects of a purged team are left in place",
					"organization_id", organization.ID, "objects", deleted)
			}
			return deleteStoredObjects(ctx, s.store, keys)
		})
		if purgeErr != nil {
			return false, purgeErr
		}
		if !found {
			break
		}
		teams++
		objects += deleted
	}
	done, err := s.purges.PurgeOrganization(ctx, organization.ID)
	if err != nil || !done {
		return false, err
	}
	// No actor: the system purges. No OrganizationID either: the event is about
	// the instance, and the organization's own log is gone.
	audit.SafeRecord(ctx, s.audit, audit.Event{
		Operation:    models.AuditOpInstanceOrganizationPurged,
		ResourceType: models.AuditResourceTypeOrganization, ResourceID: organization.ID, ResourceName: organization.Name,
		Metadata: map[string]any{
			"slug": organization.Slug, auditMetaAttachmentsDeleted: objects,
			"counts": purgedCounts{
				Members: before.Usage.Members, Teams: teams,
				Projects: before.Usage.Projects, Resources: before.Usage.Resources,
			},
		},
	})
	return true, nil
}
