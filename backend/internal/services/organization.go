package services

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/vibexp/vibexp/internal/contextkeys"
	"github.com/vibexp/vibexp/internal/models"
	"github.com/vibexp/vibexp/internal/repositories"
)

// ErrOrganizationNotFound is returned for an organization that does not exist
// and for one the caller is not a member of, so the two cannot be told apart.
var ErrOrganizationNotFound = errors.New("organization not found")

// ErrOrganizationSuspended is returned for an API key of a suspended
// organization. The key is valid, and works again once it is reactivated.
var ErrOrganizationSuspended = errors.New("organization is suspended")

// OrganizationServiceInterface reads the organizations a user belongs to. To a
// credential bound to one organization, the user's others do not exist.
type OrganizationServiceInterface interface {
	// ListForUser returns the user's organizations, the default one first. It
	// includes suspended ones, so that a member can learn why they are shut out.
	ListForUser(ctx context.Context, userID string) ([]models.UserOrganization, error)
	// GetForUser returns one of the user's organizations, or
	// ErrOrganizationNotFound when the user is not a member of it or it is
	// suspended.
	GetForUser(ctx context.Context, userID, organizationID string) (*models.UserOrganization, error)
	// SetLast remembers the organization as the one the user was last in, where
	// their next sign-in takes them. Returns ErrOrganizationNotFound when the user
	// is not a member of it or it is suspended.
	SetLast(ctx context.Context, userID, organizationID string) error
}

// OrganizationService implements OrganizationServiceInterface.
type OrganizationService struct {
	organizations repositories.OrganizationRepository
}

var _ OrganizationServiceInterface = (*OrganizationService)(nil)

// NewOrganizationService creates a new OrganizationService.
func NewOrganizationService(organizations repositories.OrganizationRepository) *OrganizationService {
	return &OrganizationService{organizations: organizations}
}

// ListForUser implements OrganizationServiceInterface.
func (s *OrganizationService) ListForUser(ctx context.Context, userID string) ([]models.UserOrganization, error) {
	organizations, err := s.organizations.ListForUser(ctx, userID)
	if err != nil {
		return nil, err
	}
	return slices.DeleteFunc(organizations, func(o models.UserOrganization) bool {
		return !contextkeys.CredentialAllowsOrganization(ctx, o.ID)
	}), nil
}

// GetForUser implements OrganizationServiceInterface.
func (s *OrganizationService) GetForUser(
	ctx context.Context, userID, organizationID string,
) (*models.UserOrganization, error) {
	if !contextkeys.CredentialAllowsOrganization(ctx, organizationID) {
		return nil, ErrOrganizationNotFound
	}
	member, err := activeOrganizationMember(ctx, s.organizations, organizationID, userID)
	if err != nil {
		return nil, err
	}
	org, err := s.organizations.GetByID(ctx, organizationID)
	if errors.Is(err, repositories.ErrOrganizationNotFound) {
		return nil, ErrOrganizationNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("get organization: %w", err)
	}
	return &models.UserOrganization{Organization: *org, Role: member.Role, DefaultTeamID: member.DefaultTeamID}, nil
}

// SetLast implements OrganizationServiceInterface.
func (s *OrganizationService) SetLast(ctx context.Context, userID, organizationID string) error {
	if !contextkeys.CredentialAllowsOrganization(ctx, organizationID) {
		return ErrOrganizationNotFound
	}
	err := s.organizations.SetLastOrganization(ctx, organizationID, userID)
	if errors.Is(err, repositories.ErrOrganizationMemberNotFound) {
		return ErrOrganizationNotFound
	}
	return err
}

// activeOrganizationMember returns the user's membership, or
// ErrOrganizationNotFound when they have none or the organization is suspended.
func activeOrganizationMember(
	ctx context.Context, organizations repositories.OrganizationRepository, organizationID, userID string,
) (*models.OrganizationMember, error) {
	member, err := organizations.GetMember(ctx, organizationID, userID)
	if errors.Is(err, repositories.ErrOrganizationMemberNotFound) {
		return nil, ErrOrganizationNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("get organization membership: %w", err)
	}
	if member.OrganizationStatus == models.OrganizationStatusSuspended {
		return nil, ErrOrganizationNotFound
	}
	return member, nil
}
