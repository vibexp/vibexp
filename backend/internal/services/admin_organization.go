package services

import (
	"context"
	"log/slog"
	"time"

	"github.com/vibexp/vibexp/internal/models"
	"github.com/vibexp/vibexp/internal/repositories"
	"github.com/vibexp/vibexp/internal/services/audit"
)

// auditMetaOwnerEmail is the audit metadata key of the invited first owner.
const auditMetaOwnerEmail = "owner_email"

// AdminOrganizationServiceInterface is what instance admins do with
// organizations (#1779). The route guard has checked that the caller is one.
type AdminOrganizationServiceInterface interface {
	// Create creates an organization and invites its first owner. A failure to
	// send the email is logged only: the invitation's link can be passed on.
	// Returns *InviteesNotAllowedError or repositories.ErrOrganizationSlugTaken,
	// and then nothing was created.
	Create(ctx context.Context, adminID string, req AdminOrganizationCreateRequest) (*AdminOrganizationCreated, error)
	// List returns a page of the organizations. page and limit are clamped like
	// those of every admin listing.
	List(ctx context.Context, page, limit int) (models.AdminOrganizationList, error)
	// Rename changes the name. Returns repositories.ErrOrganizationNotFound.
	Rename(ctx context.Context, adminID, organizationID, name string) (*models.AdminOrganization, error)
	AdminOrganizationLifecycle
	AdminTeamMover
}

// AdminOrganizationCreateRequest describes a new organization. The caller has
// validated the name, the slug and the form of the address.
type AdminOrganizationCreateRequest struct {
	Name, Slug, OwnerEmail string
}

// AdminOrganizationCreated is a new organization and its owner's invitation.
type AdminOrganizationCreated struct {
	Organization models.AdminOrganization
	Invitation   models.OrganizationInvitation
}

// AdminOrganizationServiceDeps groups the service's dependencies.
type AdminOrganizationServiceDeps struct {
	Organizations repositories.AdminOrganizationRepository
	// Members changes the roles when a member becomes an owner.
	Members repositories.OrganizationRepository
	Users   repositories.UserRepository
	Email   EmailServiceInterface
	// Allowlist is the access allowlist the owner's address must satisfy.
	Allowlist AccessAllowlistResolver
	Audit     audit.Recorder
	Logger    *slog.Logger
}

// AdminOrganizationService implements AdminOrganizationServiceInterface.
type AdminOrganizationService struct {
	deps AdminOrganizationServiceDeps
}

var _ AdminOrganizationServiceInterface = (*AdminOrganizationService)(nil)

// NewAdminOrganizationService creates the service.
func NewAdminOrganizationService(deps AdminOrganizationServiceDeps) *AdminOrganizationService {
	return &AdminOrganizationService{deps: deps}
}

// Create implements AdminOrganizationServiceInterface.
func (s *AdminOrganizationService) Create(
	ctx context.Context, adminID string, req AdminOrganizationCreateRequest,
) (*AdminOrganizationCreated, error) {
	email := models.NormalizeEmail(req.OwnerEmail)
	rejected, err := inviteesOutsideAllowlist(ctx, s.deps.Allowlist, []string{email})
	if err != nil {
		return nil, err
	}
	if len(rejected) > 0 {
		return nil, &InviteesNotAllowedError{Emails: rejected}
	}
	token, err := newInvitationToken()
	if err != nil {
		return nil, err
	}

	created := &AdminOrganizationCreated{
		Organization: models.AdminOrganization{
			Organization: models.Organization{Name: req.Name, Slug: req.Slug, CreatedBy: &adminID},
		},
		Invitation: models.OrganizationInvitation{
			InviterID: adminID, InviteeEmail: email, Role: models.OrganizationRoleOwner,
			Token: token, ExpiresAt: time.Now().Add(organizationInvitationLifetime),
		},
	}
	organization, invitation := &created.Organization.Organization, &created.Invitation
	if err = s.deps.Organizations.Create(ctx, organization, invitation); err != nil {
		return nil, err
	}
	created.Organization.PendingOwnerInvitations = []models.AdminOrganizationPendingOwner{
		{Email: invitation.InviteeEmail, ExpiresAt: invitation.ExpiresAt},
	}

	s.record(ctx, adminID, models.AuditOpAdminOrganizationCreated, organization.ID, organization.Name,
		map[string]any{"slug": organization.Slug, auditMetaOwnerEmail: email})
	// This one is in the new organization's own log.
	audit.SafeRecord(ctx, s.deps.Audit,
		organizationInvitationEvent(adminID, invitation, models.AuditOpOrganizationInviteSent, ""))

	s.sendOwnerInvitation(ctx, adminID, organization.Name, invitation)
	return created, nil
}

// sendOwnerInvitation emails the invitation. A failure is only logged: the
// response holds the link.
func (s *AdminOrganizationService) sendOwnerInvitation(
	ctx context.Context, adminID, organizationName string, invitation *models.OrganizationInvitation,
) {
	inviter := inviterDisplayName(ctx, s.deps.Users, s.deps.Logger, adminID)
	err := s.deps.Email.SendOrganizationInvitation(ctx, invitation, organizationName, inviter, nil)
	if err != nil {
		s.deps.Logger.Error("Failed to send the invitation of an organization's owner",
			"organization_id", invitation.OrganizationID, "invitation_id", invitation.ID, "error", err)
	}
}

// List implements AdminOrganizationServiceInterface.
func (s *AdminOrganizationService) List(
	ctx context.Context, page, limit int,
) (models.AdminOrganizationList, error) {
	page, limit = clampAdminPage(page, limit)
	organizations, total, err := s.deps.Organizations.List(ctx, limit, (page-1)*limit)
	if err != nil {
		return models.AdminOrganizationList{}, err
	}
	return models.AdminOrganizationList{
		Organizations: organizations, TotalCount: total, Page: page, PerPage: limit,
	}, nil
}

// Rename implements AdminOrganizationServiceInterface.
func (s *AdminOrganizationService) Rename(
	ctx context.Context, adminID, organizationID, name string,
) (*models.AdminOrganization, error) {
	oldName, err := s.deps.Organizations.Rename(ctx, organizationID, name)
	if err != nil {
		return nil, err
	}
	if oldName != name {
		s.record(ctx, adminID, models.AuditOpAdminOrganizationUpdated, organizationID, name,
			map[string]any{"name": map[string]any{"old": oldName, "new": name}})
	}
	return s.deps.Organizations.Get(ctx, organizationID)
}

// record writes an instance-level audit event: it has no OrganizationID, so it
// is not in the organization's own log.
func (s *AdminOrganizationService) record(
	ctx context.Context, adminID string, op models.AuditOperation, organizationID, name string, metadata map[string]any,
) {
	audit.SafeRecord(ctx, s.deps.Audit, audit.Event{
		Operation: op, Actor: auditActorID(adminID),
		ResourceType: models.AuditResourceTypeOrganization, ResourceID: organizationID, ResourceName: name,
		Metadata: metadata,
	})
}
