package services

import (
	"context"
	"errors"
	"fmt"

	"github.com/vibexp/vibexp/internal/models"
	"github.com/vibexp/vibexp/internal/repositories"
)

// ErrOrganizationNotFound is returned for an organization that does not exist
// and for one the caller is not a member of, so the two cannot be told apart.
var ErrOrganizationNotFound = errors.New("organization not found")

// OrganizationServiceInterface reads the organizations a user belongs to.
type OrganizationServiceInterface interface {
	// ListForUser returns the user's organizations, the default one first.
	ListForUser(ctx context.Context, userID string) ([]models.UserOrganization, error)
	// GetForUser returns one of the user's organizations, or
	// ErrOrganizationNotFound when the user is not a member of it.
	GetForUser(ctx context.Context, userID, organizationID string) (*models.UserOrganization, error)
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
	return s.organizations.ListForUser(ctx, userID)
}

// GetForUser implements OrganizationServiceInterface.
func (s *OrganizationService) GetForUser(
	ctx context.Context, userID, organizationID string,
) (*models.UserOrganization, error) {
	member, err := s.organizations.GetMember(ctx, organizationID, userID)
	if errors.Is(err, repositories.ErrOrganizationMemberNotFound) {
		return nil, ErrOrganizationNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("get organization membership: %w", err)
	}
	org, err := s.organizations.GetByID(ctx, organizationID)
	if errors.Is(err, repositories.ErrOrganizationNotFound) {
		return nil, ErrOrganizationNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("get organization: %w", err)
	}
	return &models.UserOrganization{Organization: *org, Role: member.Role}, nil
}
