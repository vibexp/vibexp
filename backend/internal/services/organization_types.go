package services

import (
	"context"

	"github.com/vibexp/vibexp/internal/authz"
	"github.com/vibexp/vibexp/internal/models"
	"github.com/vibexp/vibexp/internal/repositories"
	"github.com/vibexp/vibexp/internal/services/audit"
)

// CreateOrganizationTypeParams carries the inputs for creating a type every team
// of an organization inherits.
type CreateOrganizationTypeParams struct {
	OrganizationID string
	UserID         string
	ResourceType   string
	Slug           string
	Name           string
}

// OrganizationTypeServiceInterface manages the custom types an organization
// defines for all of its teams (#1760). The rules for a slug and a name are those
// of TypeServiceInterface.
//
// Every method needs org.settings.update and returns the errors of
// OrganizationAuthorizationServiceInterface.Authorize without it. Each successful
// write records one organization.settings.updated event after it committed.
type OrganizationTypeServiceInterface interface {
	// List returns the system types of resourceType, then the organization's.
	List(ctx context.Context, userID, organizationID, resourceType string) ([]models.Type, error)
	// Create returns an ErrType* validation sentinel for bad input,
	// repositories.ErrTypeAlreadyExists when a system type or the organization
	// already has the slug, and a *repositories.SlugUsedByTeamsError when a team
	// does. A private workspace that has it does not count and keeps its own type.
	Create(ctx context.Context, params CreateOrganizationTypeParams) (*models.Type, error)
	// Delete removes the type and moves the resources that use it, in every team,
	// to the system default. It returns repositories.ErrTypeNotFound, and a
	// *repositories.LockedResourcesCountError, changing nothing, while a locked
	// artifact uses the type.
	Delete(ctx context.Context, userID, organizationID, id string) error
}

// OrganizationTypeService implements OrganizationTypeServiceInterface.
type OrganizationTypeService struct {
	repo  repositories.OrganizationTypeRepository
	authz OrganizationAuthorizationServiceInterface
	audit audit.Recorder
}

var _ OrganizationTypeServiceInterface = (*OrganizationTypeService)(nil)

// NewOrganizationTypeService creates the service; a nil recorder audits nothing.
func NewOrganizationTypeService(
	repo repositories.OrganizationTypeRepository, authorizer OrganizationAuthorizationServiceInterface,
	recorder audit.Recorder,
) *OrganizationTypeService {
	return &OrganizationTypeService{repo: repo, authz: authorizer, audit: recorder}
}

// List implements OrganizationTypeServiceInterface.
func (s *OrganizationTypeService) List(
	ctx context.Context, userID, organizationID, resourceType string,
) ([]models.Type, error) {
	if err := s.authorize(ctx, userID, organizationID); err != nil {
		return nil, err
	}
	if _, ok := resourceTypeDefaultSlug[resourceType]; !ok {
		return nil, ErrTypeResourceTypeUnsupported
	}
	return s.repo.List(ctx, organizationID, resourceType)
}

// Create implements OrganizationTypeServiceInterface.
func (s *OrganizationTypeService) Create(
	ctx context.Context, params CreateOrganizationTypeParams,
) (*models.Type, error) {
	if err := s.authorize(ctx, params.UserID, params.OrganizationID); err != nil {
		return nil, err
	}
	if _, ok := resourceTypeDefaultSlug[params.ResourceType]; !ok {
		return nil, ErrTypeResourceTypeUnsupported
	}
	if err := validateTypeSlug(params.Slug); err != nil {
		return nil, err
	}
	if err := validateTypeName(params.Name); err != nil {
		return nil, err
	}

	t := &models.Type{
		OrganizationID: params.OrganizationID,
		ResourceType:   params.ResourceType,
		Slug:           params.Slug,
		Name:           params.Name,
		CreatedBy:      params.UserID,
	}
	if err := s.repo.Create(ctx, t); err != nil {
		return nil, organizationNotFound(err)
	}
	s.record(ctx, params.OrganizationID, teamSettingsChange{
		ActorID: params.UserID, Action: teamSettingsActionCreate, After: customTypeAuditValues(t),
		Details: map[string]any{teamSettingsMetaTypeID: t.ID, teamSettingsMetaTypeSlug: t.Slug},
	})
	return t, nil
}

// Delete implements OrganizationTypeServiceInterface.
func (s *OrganizationTypeService) Delete(ctx context.Context, userID, organizationID, id string) error {
	if err := s.authorize(ctx, userID, organizationID); err != nil {
		return err
	}
	// "general" is the default of artifacts, the only resource with types today
	// (TypeService.Delete).
	deleted, reassigned, err := s.repo.DeleteCustom(ctx, organizationID, id, resourceTypeDefaultSlug["artifacts"])
	if err != nil {
		return organizationNotFound(err)
	}
	s.record(ctx, organizationID, teamSettingsChange{
		ActorID: userID, Action: teamSettingsActionDelete, Before: customTypeAuditValues(deleted),
		Details: map[string]any{
			teamSettingsMetaTypeID: deleted.ID, teamSettingsMetaTypeSlug: deleted.Slug,
			teamSettingsMetaReassignedCount: reassigned,
		},
	})
	return nil
}

func (s *OrganizationTypeService) authorize(ctx context.Context, userID, organizationID string) error {
	return s.authz.Can(ctx, userID, organizationID, authz.OrganizationSettingsUpdate)
}

func (s *OrganizationTypeService) record(ctx context.Context, organizationID string, change teamSettingsChange) {
	change.Surface = teamSettingsSurfaceCustomTypes
	recordOrganizationSettingsChange(ctx, s.audit, organizationID,
		teamSettingsSurfaceLabels[teamSettingsSurfaceCustomTypes], change)
}
