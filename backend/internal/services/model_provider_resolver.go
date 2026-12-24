package services

import (
	"context"
	"errors"
	"fmt"

	"github.com/vibexp/vibexp/internal/models"
	"github.com/vibexp/vibexp/internal/repositories"
)

// ModelProviderResolver decides which model providers a team may use (#1754):
// its own while its organization allows overrides, and its organization's.
//
// It is the ownership check for every stored provider reference. A foreign key
// to model_providers proves that the provider exists, not that the team or the
// organization naming it may spend its credential (#1071).
type ModelProviderResolver struct {
	repo      repositories.ModelProviderRepository
	overrides TeamOverrideChecker
}

// NewModelProviderResolver creates a ModelProviderResolver.
func NewModelProviderResolver(
	repo repositories.ModelProviderRepository, overrides TeamOverrideChecker,
) *ModelProviderResolver {
	return &ModelProviderResolver{repo: repo, overrides: overrides}
}

// policy returns the team's organization and its override policy. A policy that
// cannot be read is an error, never a yes.
func (r *ModelProviderResolver) policy(
	ctx context.Context, teamID string,
) (*models.OrganizationTeamOverridePolicy, error) {
	if r.overrides == nil {
		return nil, fmt.Errorf("team override policy is not configured")
	}
	scope, err := r.overrides.ForTeam(ctx, teamID)
	if err != nil {
		return nil, fmt.Errorf("resolve the team override policy: %w", err)
	}
	return scope, nil
}

func teamModelProvidersAllowed(scope *models.OrganizationTeamOverridePolicy) bool {
	return scope.Policy.Allows(models.OrganizationSettingGroupModelProviders)
}

// Resolve returns the provider a completion for teamID runs on.
//
// A named provider must belong to the team or to its organization; any other id
// is ErrNoModelProvider and never falls back to another provider. The one
// exception is the team's own provider while overrides are off: it is ignored,
// as every team value is then, and the organization's default applies.
//
// Without a name it is the team's default when overrides are allowed, and the
// organization's default otherwise or when the team has none.
func (r *ModelProviderResolver) Resolve(
	ctx context.Context, teamID, providerID string,
) (*models.ModelProvider, error) {
	scope, err := r.policy(ctx, teamID)
	if err != nil {
		return nil, err
	}
	if providerID != "" {
		row, err := r.find(ctx, teamID, scope.OrganizationID, providerID)
		if errors.Is(err, repositories.ErrModelProviderNotFound) {
			return nil, fmt.Errorf("%w: provider %q is not configured for this team", ErrNoModelProvider, providerID)
		}
		if err != nil {
			return nil, fmt.Errorf("failed to load the model provider: %w", err)
		}
		if row.OrganizationID != nil || teamModelProvidersAllowed(scope) {
			return row, nil
		}
	}
	return r.defaultProvider(ctx, teamID, scope)
}

func (r *ModelProviderResolver) defaultProvider(
	ctx context.Context, teamID string, scope *models.OrganizationTeamOverridePolicy,
) (*models.ModelProvider, error) {
	// Each tier is only read when it can apply, so a team's default is not
	// looked up while it is ignored, nor the organization's while the team's wins.
	var own *models.ModelProvider
	if teamModelProvidersAllowed(scope) {
		row, err := r.repo.GetDefault(ctx, teamID)
		if err != nil && !errors.Is(err, repositories.ErrDefaultModelProviderNotFound) {
			return nil, fmt.Errorf("failed to load the default model provider: %w", err)
		}
		own = row
	}
	source := models.ResolveSettingSource(scope.Policy, models.OrganizationSettingGroupModelProviders,
		models.SettingTiers{Team: own != nil, Organization: true})
	if source == models.SettingSourceTeam {
		return own, nil
	}

	inherited, err := r.repo.GetDefaultForOrganization(ctx, scope.OrganizationID)
	if errors.Is(err, repositories.ErrDefaultModelProviderNotFound) {
		return nil, fmt.Errorf("%w: neither the team nor its organization has a default model provider it can use",
			ErrNoModelProvider)
	}
	if err != nil {
		return nil, fmt.Errorf("failed to load the organization's default model provider: %w", err)
	}
	return inherited, nil
}

// OwnedByTeamOrOrganization returns the provider when teamID or its
// organization owns it, and repositories.ErrModelProviderNotFound otherwise.
// It is about ownership only: with overrides off, a team's own provider passes
// although Resolve ignores it.
func (r *ModelProviderResolver) OwnedByTeamOrOrganization(
	ctx context.Context, teamID, providerID string,
) (*models.ModelProvider, error) {
	scope, err := r.policy(ctx, teamID)
	if err != nil {
		return nil, err
	}
	return r.find(ctx, teamID, scope.OrganizationID, providerID)
}

// OwnedByOrganization returns the provider when the organization itself owns
// it, and repositories.ErrModelProviderNotFound otherwise, also for a provider
// of one of the organization's teams. It is the check for a setting of the
// organization that names a provider.
func (r *ModelProviderResolver) OwnedByOrganization(
	ctx context.Context, organizationID, providerID string,
) (*models.ModelProvider, error) {
	return r.repo.GetByIDForOrganization(ctx, organizationID, providerID)
}

func (r *ModelProviderResolver) find(
	ctx context.Context, teamID, organizationID, providerID string,
) (*models.ModelProvider, error) {
	row, err := r.repo.GetByID(ctx, teamID, providerID)
	if errors.Is(err, repositories.ErrModelProviderNotFound) {
		return r.repo.GetByIDForOrganization(ctx, organizationID, providerID)
	}
	return row, err
}

// Available reports whether the team has a model provider it can use: one of
// its own while overrides are allowed, or one of its organization's. It is
// about existence, not health.
func (r *ModelProviderResolver) Available(ctx context.Context, teamID string) (bool, error) {
	scope, err := r.policy(ctx, teamID)
	if err != nil {
		return false, err
	}
	if teamModelProvidersAllowed(scope) {
		own, err := r.repo.Count(ctx, teamID)
		if err != nil {
			return false, fmt.Errorf("counting model providers: %w", err)
		}
		if own > 0 {
			return true, nil
		}
	}
	return r.organizationHasProvider(ctx, scope.OrganizationID)
}

func (r *ModelProviderResolver) organizationHasProvider(ctx context.Context, organizationID string) (bool, error) {
	count, err := r.repo.CountForOrganization(ctx, organizationID)
	if err != nil {
		return false, fmt.Errorf("counting the organization's model providers: %w", err)
	}
	return count > 0, nil
}
