package services

import (
	"context"
	"errors"
	"fmt"

	"github.com/vibexp/vibexp/internal/authz"
	"github.com/vibexp/vibexp/internal/models"
	"github.com/vibexp/vibexp/internal/repositories"
)

// OrganizationSettingsUsageServiceInterface reports which teams in an
// organization still store their own settings, per setting group (#1995).
//
// Requires org.settings.update; non-members get ErrOrganizationNotFound and
// plain members get ErrPermissionDenied.
type OrganizationSettingsUsageServiceInterface interface {
	GetUsage(ctx context.Context, userID, organizationID string) (*models.OrganizationSettingsTeamUsage, error)
}

// OrganizationSettingsUsageService implements
// OrganizationSettingsUsageServiceInterface.
type OrganizationSettingsUsageService struct {
	usage         repositories.OrganizationSettingsUsageRepository
	organizations repositories.OrganizationRepository
	authz         OrganizationAuthorizationServiceInterface
}

var _ OrganizationSettingsUsageServiceInterface = (*OrganizationSettingsUsageService)(nil)

// NewOrganizationSettingsUsageService creates the service.
func NewOrganizationSettingsUsageService(
	usage repositories.OrganizationSettingsUsageRepository,
	organizations repositories.OrganizationRepository,
	authorizer OrganizationAuthorizationServiceInterface,
) *OrganizationSettingsUsageService {
	return &OrganizationSettingsUsageService{
		usage:         usage,
		organizations: organizations,
		authz:         authorizer,
	}
}

// GetUsage implements OrganizationSettingsUsageServiceInterface.
func (s *OrganizationSettingsUsageService) GetUsage(
	ctx context.Context, userID, organizationID string,
) (*models.OrganizationSettingsTeamUsage, error) {
	if err := s.authz.Can(ctx, userID, organizationID, authz.OrganizationSettingsUpdate); err != nil {
		return nil, err
	}
	org, err := s.organizations.GetByID(ctx, organizationID)
	if errors.Is(err, repositories.ErrOrganizationNotFound) {
		return nil, ErrOrganizationNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("get organization: %w", err)
	}
	policy, err := models.ParseTeamOverridePolicy(org.AllowTeamOverrides)
	if err != nil {
		return nil, fmt.Errorf("parse organization override policy: %w", err)
	}
	snap, err := s.usage.GetSnapshot(ctx, organizationID)
	if err != nil {
		return nil, fmt.Errorf("get organization settings usage: %w", err)
	}
	return assembleOrganizationSettingsUsage(policy, snap), nil
}

func assembleOrganizationSettingsUsage(
	policy models.TeamOverridePolicy, snap *models.OrganizationSettingsUsageSnapshot,
) *models.OrganizationSettingsTeamUsage {
	hasDefaultModelProv := snap.OrgHasDefaultModelProv
	usage := &models.OrganizationSettingsTeamUsage{
		ModelProviders: buildSwitchableGroupUsage(
			snap.OrgHasModelProviders, &hasDefaultModelProv,
			policy, models.OrganizationSettingGroupModelProviders,
			snap.ModelProviderTeams, snap.PrivateModelProviders,
		),
		Search: buildSwitchableGroupUsage(
			snap.OrgHasSearch, nil,
			policy, models.OrganizationSettingGroupSearch,
			snap.SearchTeams, snap.PrivateSearch,
		),
		AISummary: buildSwitchableGroupUsage(
			snap.OrgHasAISummary, nil,
			policy, models.OrganizationSettingGroupAISummary,
			snap.AISummaryTeams, snap.PrivateAISummary,
		),
		Email: buildSwitchableGroupUsage(
			snap.OrgHasEmail, nil,
			policy, models.OrganizationSettingGroupEmail,
			snap.EmailTeams, snap.PrivateEmail,
		),
		GitHub: buildSwitchableGroupUsage(
			snap.OrgHasGitHub, nil,
			policy, models.OrganizationSettingGroupGitHub,
			snap.GitHubTeams, snap.PrivateGitHub,
		),
		Freshness: buildSwitchableGroupUsage(
			snap.OrgHasFreshness, nil,
			policy, models.OrganizationSettingGroupFreshness,
			snap.FreshnessTeams, snap.PrivateFreshness,
		),
		Statuses: buildLegacyDefinitionsGroupUsage(
			snap.OrgHasStatuses, snap.StatusTeams, snap.PrivateStatuses,
		),
		ArtifactTypes: buildLegacyDefinitionsGroupUsage(
			snap.OrgHasArtifactTypes, snap.ArtifactTypeTeams, snap.PrivateArtifactTypes,
		),
	}
	usage.NothingLeftToMove = allSettingGroupsDone(usage)
	return usage
}

func allSettingGroupsDone(u *models.OrganizationSettingsTeamUsage) bool {
	return u.ModelProviders.NothingLeftToMove &&
		u.Search.NothingLeftToMove &&
		u.AISummary.NothingLeftToMove &&
		u.Email.NothingLeftToMove &&
		u.GitHub.NothingLeftToMove &&
		u.Freshness.NothingLeftToMove &&
		u.Statuses.NothingLeftToMove &&
		u.ArtifactTypes.NothingLeftToMove
}

func buildSwitchableGroupUsage(
	orgHasValue bool,
	orgHasDefault *bool,
	policy models.TeamOverridePolicy,
	group models.OrganizationSettingGroup,
	rawTeams []models.OrganizationSettingTeamUsage,
	privateCount int,
) models.OrganizationSettingGroupUsage {
	switched := !policy.Allows(group)
	teams := make(models.JSONArray[models.OrganizationSettingTeamUsage], 0, len(rawTeams))
	for _, t := range rawTeams {
		t.InUse = !switched
		teams = append(teams, t)
	}
	return models.OrganizationSettingGroupUsage{
		OrganizationHasValue:   orgHasValue,
		OrganizationHasDefault: orgHasDefault,
		Switched:               switched,
		NothingLeftToMove:      switched || (len(teams) == 0 && privateCount == 0),
		Teams:                  teams,
		PrivateWorkspacesCount: privateCount,
	}
}

func buildLegacyDefinitionsGroupUsage(
	orgHasValue bool,
	rawTeams []models.OrganizationLegacyDefinitionTeamUsage,
	privateCount int,
) models.OrganizationLegacyDefinitionsGroupUsage {
	teams := make(models.JSONArray[models.OrganizationLegacyDefinitionTeamUsage], 0, len(rawTeams))
	for _, t := range rawTeams {
		if t.Definitions == nil {
			t.Definitions = make(models.JSONArray[models.OrganizationLegacyDefinitionItem], 0)
		}
		teams = append(teams, t)
	}
	return models.OrganizationLegacyDefinitionsGroupUsage{
		OrganizationHasValue:   orgHasValue,
		NothingLeftToMove:      len(teams) == 0,
		Teams:                  teams,
		PrivateWorkspacesCount: privateCount,
	}
}
