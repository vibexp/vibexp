package services

import (
	"context"
	"errors"
	"fmt"

	"github.com/vibexp/vibexp/internal/authz"
	"github.com/vibexp/vibexp/internal/models"
	"github.com/vibexp/vibexp/internal/repositories"
)

// ErrOrganizationRequired is returned by CreateTeam when the caller is in
// several organizations and names none.
var ErrOrganizationRequired = errors.New("organization_id is required for a member of several organizations")

// WithOrganizationAuthorizer lets the service check organization permissions.
// Without it nobody holds any.
func WithOrganizationAuthorizer(authorizer OrganizationAuthorizationServiceInterface) TeamServiceOption {
	return func(s *TeamService) { s.orgAuthz = authorizer }
}

func (s *TeamService) authorizeOrganization(
	ctx context.Context, userID, organizationID string, perm authz.OrganizationPermission,
) error {
	if s.orgAuthz == nil {
		return fmt.Errorf("%w: organization permissions are not configured", ErrPermissionDenied)
	}
	return s.orgAuthz.Can(ctx, userID, organizationID, perm)
}

// organizationToCreateIn returns requested, or the user's only organization when
// it is empty.
func (s *TeamService) organizationToCreateIn(ctx context.Context, userID, requested string) (string, error) {
	if requested != "" {
		return requested, nil
	}
	organizations, err := s.orgRepo.ListForUser(ctx, userID)
	if err != nil {
		return "", fmt.Errorf("failed to resolve the organization for a new team: %w", err)
	}
	switch len(organizations) {
	case 0:
		return "", ErrOrganizationNotFound
	case 1:
		return organizations[0].ID, nil
	default:
		return "", ErrOrganizationRequired
	}
}

// ListOrganizationTeams implements TeamServiceInterface.
func (s *TeamService) ListOrganizationTeams(
	ctx context.Context, userID, organizationID string, filter repositories.OrganizationTeamFilter,
) ([]models.OrganizationTeam, int, error) {
	if err := s.authorizeOrganization(ctx, userID, organizationID, authz.OrganizationTeamManage); err != nil {
		return nil, 0, err
	}
	return s.teamRepo.ListByOrganization(ctx, organizationID, filter)
}
