package services

import (
	"context"
	"errors"
	"fmt"
	"log/slog"

	"github.com/vibexp/vibexp/internal/authz"
	"github.com/vibexp/vibexp/internal/models"
	"github.com/vibexp/vibexp/internal/repositories"
	"github.com/vibexp/vibexp/internal/services/audit"
)

// CreateOrganizationStatusParams carries the inputs for creating a status every
// team of an organization inherits.
type CreateOrganizationStatusParams struct {
	OrganizationID string
	UserID         string
	ResourceType   string
	Slug           string
	Name           string
}

// PromoteOrganizationStatusParams carries the inputs for promoting a legacy
// team status slug to the organization (#2000).
type PromoteOrganizationStatusParams struct {
	OrganizationID string
	UserID         string
	ResourceType   string
	Slug           string
	// Name overrides the display name when non-nil; required when multiple
	// shared teams define the slug with different display names.
	Name *string
}

// OrganizationStatusPromotion is the outcome of promoting a team status (#2000).
type OrganizationStatusPromotion struct {
	Status                *ManagedStatus
	PromotedTeamsCount    int
	AffectedResourceCount int
}

const (
	teamSettingsActionPromote             = "promote"
	teamSettingsMetaPromotedTeamsCount    = "promoted_teams_count"
	teamSettingsMetaPromotedTeamIDs       = "promoted_team_ids"
	teamSettingsMetaPromotedTeamNames     = "promoted_team_names"
	teamSettingsMetaAffectedResourceCount = "affected_resource_count"
)

// OrganizationStatusServiceInterface manages the custom statuses an organization
// defines for all of its teams (#1760). The rules for a slug, a name and the limit
// per resource type are those of StatusManagementServiceInterface.
//
// Every method needs org.settings.update and returns the errors of
// OrganizationAuthorizationServiceInterface.Authorize without it. Each successful
// write records one organization.settings.updated event after it committed.
type OrganizationStatusServiceInterface interface {
	// List returns the system statuses of resourceType, then the
	// organization's. UsageCount is over all teams of the organization: for a
	// custom status, what a delete would move.
	List(ctx context.Context, userID, organizationID, resourceType string) ([]ManagedStatus, error)
	// Create returns the errors of StatusManagementServiceInterface.Create, with
	// ErrOrganizationStatusLimitReached at the cap, and a
	// *repositories.SlugUsedByTeamsError when a team already has the slug. A
	// private workspace that has it does not count and keeps its own status.
	Create(ctx context.Context, params CreateOrganizationStatusParams) (*ManagedStatus, error)
	// Rename changes the display name; the slug is immutable. It returns
	// repositories.ErrTeamStatusNotFound for an id the organization does not have.
	// As in StatusManagementServiceInterface, a usage count that cannot be read
	// after the rename committed is reported as 0.
	Rename(ctx context.Context, userID, organizationID, id, name string) (*ManagedStatus, error)
	// Delete removes the status and moves the resources that carry it, in every
	// team, to the resource type's default. It returns
	// repositories.ErrTeamStatusNotFound, and a
	// *repositories.LockedResourcesCountError, changing nothing, while a locked
	// resource carries the status.
	Delete(ctx context.Context, userID, organizationID, id string) (*StatusDeletion, error)
	// PreviewPromote returns which shared teams and how many resources are
	// affected by promoting a legacy team status slug to the organization (#2000).
	PreviewPromote(
		ctx context.Context, userID, organizationID, resourceType, slug string,
	) (*models.PromoteOrganizationDefinitionPreview, error)
	// Promote turns a legacy team status into an organization status, removing
	// matching shared teams' rows atomically without modifying resources (#2000).
	Promote(ctx context.Context, params PromoteOrganizationStatusParams) (*OrganizationStatusPromotion, error)
}

// OrganizationStatusService implements OrganizationStatusServiceInterface.
type OrganizationStatusService struct {
	repo   repositories.OrganizationStatusRepository
	authz  OrganizationAuthorizationServiceInterface
	audit  audit.Recorder
	logger *slog.Logger
}

var _ OrganizationStatusServiceInterface = (*OrganizationStatusService)(nil)

// NewOrganizationStatusService creates the service; a nil recorder audits nothing.
func NewOrganizationStatusService(
	repo repositories.OrganizationStatusRepository, authorizer OrganizationAuthorizationServiceInterface,
	recorder audit.Recorder, logger *slog.Logger,
) *OrganizationStatusService {
	return &OrganizationStatusService{repo: repo, authz: authorizer, audit: recorder, logger: logger}
}

// List implements OrganizationStatusServiceInterface.
func (s *OrganizationStatusService) List(
	ctx context.Context, userID, organizationID, resourceType string,
) ([]ManagedStatus, error) {
	if err := s.authorize(ctx, userID, organizationID); err != nil {
		return nil, err
	}
	system, err := systemStatusesFor(resourceType)
	if err != nil {
		return nil, err
	}
	custom, err := s.repo.List(ctx, organizationID, resourceType)
	if err != nil {
		return nil, fmt.Errorf("list organization statuses: %w", err)
	}
	counts, err := s.repo.UsageCounts(ctx, organizationID, resourceType)
	if err != nil {
		return nil, fmt.Errorf("count organization status usage: %w", err)
	}

	catalog := composeStatusCatalog(resourceType, system, custom)
	statuses := make([]ManagedStatus, 0, len(catalog))
	for i := range catalog {
		statuses = append(statuses, ManagedStatus{
			CatalogStatus: catalog[i], ResourceType: resourceType, UsageCount: counts[catalog[i].Slug],
		})
	}
	return statuses, nil
}

// Create implements OrganizationStatusServiceInterface.
func (s *OrganizationStatusService) Create(
	ctx context.Context, params CreateOrganizationStatusParams,
) (*ManagedStatus, error) {
	if err := s.authorize(ctx, params.UserID, params.OrganizationID); err != nil {
		return nil, err
	}
	if _, err := systemStatusesFor(params.ResourceType); err != nil {
		return nil, err
	}
	if err := validateStatusSlug(params.Slug); err != nil {
		return nil, err
	}
	name, err := normalizeStatusName(params.Name)
	if err != nil {
		return nil, err
	}
	existing, err := s.repo.List(ctx, params.OrganizationID, params.ResourceType)
	if err != nil {
		return nil, fmt.Errorf("list organization statuses: %w", err)
	}
	if len(existing) >= MaxCustomStatusesPerResourceType {
		return nil, ErrOrganizationStatusLimitReached
	}

	row := &models.TeamStatus{
		OrganizationID: params.OrganizationID,
		ResourceType:   params.ResourceType,
		Slug:           params.Slug,
		Name:           name,
		CreatedBy:      optionalID(params.UserID),
	}
	if err := s.repo.Create(ctx, row); err != nil {
		return nil, organizationNotFound(err)
	}
	s.record(ctx, params.UserID, row, teamSettingsChange{
		Action: statusAuditActionCreated, After: statusAuditValues(row, row.Name),
	})
	// The resources of a team that had this slug before are its own, so a new
	// organization status is on no resource yet.
	return managedStatus(row, 0), nil
}

// Rename implements OrganizationStatusServiceInterface.
func (s *OrganizationStatusService) Rename(
	ctx context.Context, userID, organizationID, id, name string,
) (*ManagedStatus, error) {
	if err := s.authorize(ctx, userID, organizationID); err != nil {
		return nil, err
	}
	name, err := normalizeStatusName(name)
	if err != nil {
		return nil, err
	}
	renamed, err := s.repo.UpdateName(ctx, organizationID, id, name)
	if err != nil {
		return nil, err
	}
	row := renamed.Status
	if renamed.PreviousName != row.Name {
		s.record(ctx, userID, row, teamSettingsChange{
			Action: statusAuditActionRenamed,
			Before: statusAuditValues(row, renamed.PreviousName), After: statusAuditValues(row, row.Name),
		})
	}

	counts, err := s.repo.UsageCounts(ctx, organizationID, row.ResourceType)
	if err != nil {
		s.logger.Error("Organization status was renamed but its usage count could not be read",
			"organization_id", organizationID, "status_id", row.ID, "error", err)
	}
	return managedStatus(row, counts[row.Slug]), nil
}

// Delete implements OrganizationStatusServiceInterface.
func (s *OrganizationStatusService) Delete(
	ctx context.Context, userID, organizationID, id string,
) (*StatusDeletion, error) {
	if err := s.authorize(ctx, userID, organizationID); err != nil {
		return nil, err
	}
	// Only the row knows its resource type, which decides the default. It never
	// changes, and a row that disappears in between is not found by the delete.
	existing, err := s.repo.GetByID(ctx, organizationID, id)
	if err != nil {
		return nil, err
	}
	reassignTo := models.DefaultStatusFor(existing.ResourceType)
	if reassignTo == "" {
		return nil, fmt.Errorf("%w: %q", ErrStatusResourceTypeUnsupported, existing.ResourceType)
	}
	deleted, err := s.repo.DeleteAndReassign(ctx, organizationID, id, reassignTo)
	if err != nil {
		return nil, organizationNotFound(err)
	}
	s.record(ctx, userID, deleted.Status, teamSettingsChange{
		Action: statusAuditActionDeleted, Before: statusAuditValues(deleted.Status, deleted.Status.Name),
		Details: map[string]any{teamSettingsMetaReassignedCount: deleted.ReassignedCount, "reassigned_to": reassignTo},
	})
	return &StatusDeletion{ReassignedCount: deleted.ReassignedCount, ReassignedTo: reassignTo}, nil
}

// PreviewPromote implements OrganizationStatusServiceInterface (#2000).
func (s *OrganizationStatusService) PreviewPromote(
	ctx context.Context, userID, organizationID, resourceType, slug string,
) (*models.PromoteOrganizationDefinitionPreview, error) {
	if err := s.authorize(ctx, userID, organizationID); err != nil {
		return nil, err
	}
	if _, err := systemStatusesFor(resourceType); err != nil {
		return nil, err
	}
	if err := validateStatusSlug(slug); err != nil {
		return nil, err
	}
	preview, err := s.repo.PreviewPromote(ctx, organizationID, resourceType, slug)
	if err != nil {
		return nil, organizationNotFound(err)
	}
	return preview, nil
}

// Promote implements OrganizationStatusServiceInterface (#2000).
func (s *OrganizationStatusService) Promote(
	ctx context.Context, params PromoteOrganizationStatusParams,
) (*OrganizationStatusPromotion, error) {
	if err := s.authorize(ctx, params.UserID, params.OrganizationID); err != nil {
		return nil, err
	}
	if _, err := systemStatusesFor(params.ResourceType); err != nil {
		return nil, err
	}
	if err := validateStatusSlug(params.Slug); err != nil {
		return nil, err
	}
	var name string
	if params.Name != nil {
		var err error
		name, err = normalizeStatusName(*params.Name)
		if err != nil {
			return nil, err
		}
	}

	row := &models.TeamStatus{
		OrganizationID: params.OrganizationID,
		ResourceType:   params.ResourceType,
		Slug:           params.Slug,
		Name:           name,
		CreatedBy:      optionalID(params.UserID),
	}
	promoted, err := s.repo.Promote(ctx, row, MaxCustomStatusesPerResourceType)
	if err != nil {
		if errors.Is(err, repositories.ErrTeamStatusLimitReached) {
			return nil, ErrOrganizationStatusLimitReached
		}
		return nil, organizationNotFound(err)
	}
	s.record(ctx, params.UserID, promoted.Status, teamSettingsChange{
		Action: teamSettingsActionPromote,
		After:  statusAuditValues(promoted.Status, promoted.Status.Name),
		Details: map[string]any{
			teamSettingsMetaPromotedTeamsCount:    promoted.PromotedTeamsCount,
			teamSettingsMetaPromotedTeamIDs:       promoted.PromotedTeamIDs,
			teamSettingsMetaPromotedTeamNames:     promoted.PromotedTeamNames,
			teamSettingsMetaAffectedResourceCount: promoted.AffectedResourceCount,
		},
	})
	return &OrganizationStatusPromotion{
		Status:                managedStatus(promoted.Status, promoted.AffectedResourceCount),
		PromotedTeamsCount:    promoted.PromotedTeamsCount,
		AffectedResourceCount: promoted.AffectedResourceCount,
	}, nil
}

func (s *OrganizationStatusService) authorize(ctx context.Context, userID, organizationID string) error {
	return s.authz.Can(ctx, userID, organizationID, authz.OrganizationSettingsUpdate)
}

// record completes change with what every status event carries and records it.
func (s *OrganizationStatusService) record(
	ctx context.Context, userID string, row *models.TeamStatus, change teamSettingsChange,
) {
	change.ActorID = userID
	change.Surface = teamSettingsSurfaceCustomStatuses
	if change.Details == nil {
		change.Details = map[string]any{}
	}
	change.Details["status_id"] = row.ID
	recordOrganizationSettingsChange(ctx, s.audit, row.OrganizationID,
		teamSettingsSurfaceLabels[teamSettingsSurfaceCustomStatuses], change)
}

// statusAuditValues is the audited field allowlist of a custom status, with the
// name it had at the time.
func statusAuditValues(row *models.TeamStatus, name string) map[string]any {
	return map[string]any{teamSettingsMetaResourceType: row.ResourceType, "slug": row.Slug, "name": name}
}

// organizationNotFound turns the repository's not-found into the error the
// organization services answer with, and returns any other error as it is.
func organizationNotFound(err error) error {
	if errors.Is(err, repositories.ErrOrganizationNotFound) {
		return ErrOrganizationNotFound
	}
	return err
}
