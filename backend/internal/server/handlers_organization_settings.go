package server

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/google/uuid"

	apierrors "github.com/vibexp/vibexp/internal/errors"
	"github.com/vibexp/vibexp/internal/models"
	"github.com/vibexp/vibexp/internal/repositories"
	organizationsgen "github.com/vibexp/vibexp/internal/server/gen/organizations"
	"github.com/vibexp/vibexp/internal/services"
)

// Organization-owned settings (epic #1727). The operations belong to the
// Organizations domain and are served by organizationsStrictServer.

// organizationTeamOverridesPathSuffix ends the path of the team override
// policy, under /api/v1/organizations/{organization_id}.
const organizationTeamOverridesPathSuffix = "/settings/overrides"

// The same for the search and AI summary profiles (#1757).
const (
	organizationSearchSettingsPathSuffix    = "/settings/search"
	organizationAISummarySettingsPathSuffix = "/settings/ai-summary"
)

// The same for the freshness settings, and what the path of one rule contains (#1761).
const (
	organizationFreshnessSettingsPathSuffix  = "/settings/freshness"
	organizationFreshnessRulePathPart        = "/settings/freshness/rules/"
	organizationFreshnessRulesPathSuffix     = organizationFreshnessSettingsPathSuffix + "/rules"
	organizationFreshnessRulesCopyPathSuffix = organizationFreshnessRulesPathSuffix + "/copy-from-team"
	organizationModelProvidersCopyPathSuffix = "/settings/model-providers/copy-from-team"
	organizationGitHubMoveFromTeamPathSuffix = "/settings/integrations/github/app/move-from-team"
	organizationCopyFromTeamPathSuffix       = "/copy-from-team"
)

const organizationCopySourceTeamField = "source_team_id"

var copyTeamSettingBody = completeBody{
	required: []string{organizationCopySourceTeamField},
	optional: []string{"replace"},
}

var moveTeamGitHubAppBody = completeBody{
	required: []string{organizationCopySourceTeamField},
}

var copyModelProvidersBody = completeBody{
	required: []string{organizationCopySourceTeamField},
	optional: []string{"provider_ids", "replace"},
}

var copyFreshnessRulesBody = completeBody{
	required: []string{organizationCopySourceTeamField},
	optional: []string{"whole_team_target", "rule_ids"},
}

// teamOverrideBodyFields are the fields a replacement policy must name: one per
// setting group, as the spec's OrganizationTeamOverridePolicy lists them.
var teamOverrideBodyFields = func() []string {
	groups := models.AllOrganizationSettingGroups()
	fields := make([]string, 0, len(groups))
	for _, group := range groups {
		fields = append(fields, string(group))
	}
	return fields
}()

// organizationSettingsBody names the bodies of the Organizations domain that
// must be sent in full, for requireCompleteBody.
func organizationSettingsBody(r *http.Request) (completeBody, bool) {
	path := completeBodyPath(r)
	switch r.Method {
	case http.MethodPost:
		return organizationSettingsPostBody(path)
	case http.MethodPut:
		return organizationSettingsPutBody(path)
	default:
		return completeBody{}, false
	}
}

func organizationSettingsPostBody(path string) (completeBody, bool) {
	switch {
	case strings.HasSuffix(path, organizationEmbeddingSwitchPathSuffix):
		return startEmbeddingSwitchBody, true
	case strings.HasSuffix(path, organizationFreshnessRulesPathSuffix):
		return organizationFreshnessNewRuleBody, true
	case strings.HasSuffix(path, organizationFreshnessRulesCopyPathSuffix):
		return copyFreshnessRulesBody, true
	case strings.HasSuffix(path, organizationModelProvidersCopyPathSuffix):
		return copyModelProvidersBody, true
	case strings.HasSuffix(path, organizationGitHubMoveFromTeamPathSuffix):
		return moveTeamGitHubAppBody, true
	case strings.HasSuffix(path, organizationCopyFromTeamPathSuffix):
		return copyTeamSettingBody, true
	default:
		return completeBody{}, false
	}
}

func organizationSettingsPutBody(path string) (completeBody, bool) {
	switch {
	case strings.HasSuffix(path, organizationTeamOverridesPathSuffix):
		return completeBody{required: teamOverrideBodyFields}, true
	case strings.HasSuffix(path, organizationEmbeddingProviderPathSuffix):
		return organizationEmbeddingProviderBody, true
	case strings.HasSuffix(path, organizationSearchSettingsPathSuffix):
		return completeBody{required: searchSettingsBodyFields}, true
	case strings.HasSuffix(path, organizationAISummarySettingsPathSuffix):
		return completeBody{required: aiSummarySettingsBodyFields, nullable: aiSummarySettingsNullableFields}, true
	case strings.HasSuffix(path, organizationFreshnessSettingsPathSuffix):
		return freshnessSettingsBody, true
	case strings.Contains(path, organizationFreshnessRulePathPart):
		return organizationFreshnessRuleBody, true
	case strings.HasSuffix(path, organizationTeamSharingPathSuffix):
		return organizationTeamSharingBody, true
	default:
		return completeBody{}, false
	}
}

// GetOrganizationTeamOverridePolicy handles
// GET /api/v1/organizations/{organization_id}/settings/overrides
func (o *organizationsStrictServer) GetOrganizationTeamOverridePolicy(
	ctx context.Context, request organizationsgen.GetOrganizationTeamOverridePolicyRequestObject,
) (organizationsgen.GetOrganizationTeamOverridePolicyResponseObject, error) {
	userID, err := authedUserID(ctx)
	if err != nil {
		return nil, err
	}
	policy, err := o.s.container.TeamOverridePolicyService().Get(ctx, userID, request.OrganizationId.String())
	if err != nil {
		return nil, organizationSettingsError(err)
	}
	return organizationsgen.GetOrganizationTeamOverridePolicy200JSONResponse(toGenTeamOverridePolicy(policy)), nil
}

// UpdateOrganizationTeamOverridePolicy handles
// PUT /api/v1/organizations/{organization_id}/settings/overrides
func (o *organizationsStrictServer) UpdateOrganizationTeamOverridePolicy(
	ctx context.Context, request organizationsgen.UpdateOrganizationTeamOverridePolicyRequestObject,
) (organizationsgen.UpdateOrganizationTeamOverridePolicyResponseObject, error) {
	userID, err := authedUserID(ctx)
	if err != nil {
		return nil, err
	}
	if request.Body == nil {
		return nil, apierrors.NewBadRequestError(completeBodyMsgRequired)
	}
	policy, err := o.s.container.TeamOverridePolicyService().Update(
		ctx, userID, request.OrganizationId.String(), teamOverridePolicyFromGen(*request.Body))
	if err != nil {
		return nil, organizationSettingsError(err)
	}
	return organizationsgen.UpdateOrganizationTeamOverridePolicy200JSONResponse(toGenTeamOverridePolicy(policy)), nil
}

// GetOrganizationSettingsTeamUsage handles
// GET /api/v1/organizations/{organization_id}/settings/team-usage
func (o *organizationsStrictServer) GetOrganizationSettingsTeamUsage(
	ctx context.Context, request organizationsgen.GetOrganizationSettingsTeamUsageRequestObject,
) (organizationsgen.GetOrganizationSettingsTeamUsageResponseObject, error) {
	userID, err := authedUserID(ctx)
	if err != nil {
		return nil, err
	}
	usage, err := o.s.container.OrganizationSettingsUsageService().GetUsage(
		ctx, userID, request.OrganizationId.String(),
	)
	if err != nil {
		return nil, organizationSettingsError(err)
	}
	resp, err := toGenOrganizationSettingsTeamUsage(usage)
	if err != nil {
		return nil, err
	}
	return organizationsgen.GetOrganizationSettingsTeamUsage200JSONResponse(resp), nil
}

func toGenOrganizationSettingsTeamUsage(
	u *models.OrganizationSettingsTeamUsage,
) (organizationsgen.OrganizationSettingsTeamUsage, error) {
	mp, err := toGenSettingGroupUsage(u.ModelProviders)
	if err != nil {
		return organizationsgen.OrganizationSettingsTeamUsage{}, err
	}
	search, err := toGenSettingGroupUsage(u.Search)
	if err != nil {
		return organizationsgen.OrganizationSettingsTeamUsage{}, err
	}
	aiSummary, err := toGenSettingGroupUsage(u.AISummary)
	if err != nil {
		return organizationsgen.OrganizationSettingsTeamUsage{}, err
	}
	email, err := toGenSettingGroupUsage(u.Email)
	if err != nil {
		return organizationsgen.OrganizationSettingsTeamUsage{}, err
	}
	github, err := toGenSettingGroupUsage(u.GitHub)
	if err != nil {
		return organizationsgen.OrganizationSettingsTeamUsage{}, err
	}
	freshness, err := toGenSettingGroupUsage(u.Freshness)
	if err != nil {
		return organizationsgen.OrganizationSettingsTeamUsage{}, err
	}
	statuses, err := toGenLegacyDefinitionsGroupUsage(u.Statuses)
	if err != nil {
		return organizationsgen.OrganizationSettingsTeamUsage{}, err
	}
	artifactTypes, err := toGenLegacyDefinitionsGroupUsage(u.ArtifactTypes)
	if err != nil {
		return organizationsgen.OrganizationSettingsTeamUsage{}, err
	}
	return organizationsgen.OrganizationSettingsTeamUsage{
		NothingLeftToMove: u.NothingLeftToMove,
		ModelProviders:    mp,
		Search:            search,
		AiSummary:         aiSummary,
		Email:             email,
		Github:            github,
		Freshness:         freshness,
		Statuses:          statuses,
		ArtifactTypes:     artifactTypes,
	}, nil
}

func toGenSettingGroupUsage(
	g models.OrganizationSettingGroupUsage,
) (organizationsgen.OrganizationSettingGroupUsage, error) {
	teams := make([]organizationsgen.OrganizationSettingTeamUsage, 0, len(g.Teams))
	for _, t := range g.Teams {
		teamUUID, err := uuid.Parse(t.TeamID)
		if err != nil {
			return organizationsgen.OrganizationSettingGroupUsage{}, fmt.Errorf("invalid team id %q: %w", t.TeamID, err)
		}
		teams = append(teams, organizationsgen.OrganizationSettingTeamUsage{
			TeamId:      teamUUID,
			TeamName:    t.TeamName,
			InUse:       t.InUse,
			ItemCount:   t.ItemCount,
			HasSettings: t.HasSettings,
		})
	}
	return organizationsgen.OrganizationSettingGroupUsage{
		OrganizationHasValue:   g.OrganizationHasValue,
		OrganizationHasDefault: g.OrganizationHasDefault,
		Switched:               g.Switched,
		NothingLeftToMove:      g.NothingLeftToMove,
		Teams:                  teams,
		PrivateWorkspacesCount: g.PrivateWorkspacesCount,
	}, nil
}

func toGenLegacyDefinitionsGroupUsage(
	g models.OrganizationLegacyDefinitionsGroupUsage,
) (organizationsgen.OrganizationLegacyDefinitionsGroupUsage, error) {
	teams := make([]organizationsgen.OrganizationLegacyDefinitionTeamUsage, 0, len(g.Teams))
	for _, t := range g.Teams {
		teamUUID, err := uuid.Parse(t.TeamID)
		if err != nil {
			return organizationsgen.OrganizationLegacyDefinitionsGroupUsage{}, fmt.Errorf(
				"invalid team id %q: %w", t.TeamID, err,
			)
		}
		defs := make([]organizationsgen.OrganizationLegacyDefinitionItem, 0, len(t.Definitions))
		for _, d := range t.Definitions {
			defUUID, err := uuid.Parse(d.ID)
			if err != nil {
				return organizationsgen.OrganizationLegacyDefinitionsGroupUsage{}, fmt.Errorf(
					"invalid definition id %q: %w", d.ID, err,
				)
			}
			defs = append(defs, organizationsgen.OrganizationLegacyDefinitionItem{
				Id:            defUUID,
				ResourceType:  d.ResourceType,
				Slug:          d.Slug,
				Name:          d.Name,
				ResourceCount: d.ResourceCount,
			})
		}
		teams = append(teams, organizationsgen.OrganizationLegacyDefinitionTeamUsage{
			TeamId:          teamUUID,
			TeamName:        t.TeamName,
			DefinitionCount: t.DefinitionCount,
			ResourceCount:   t.ResourceCount,
			Definitions:     defs,
		})
	}
	return organizationsgen.OrganizationLegacyDefinitionsGroupUsage{
		OrganizationHasValue:   g.OrganizationHasValue,
		NothingLeftToMove:      g.NothingLeftToMove,
		Teams:                  teams,
		PrivateWorkspacesCount: g.PrivateWorkspacesCount,
	}, nil
}

func toGenTeamOverridePolicy(policy models.TeamOverridePolicy) organizationsgen.OrganizationTeamOverridePolicy {
	return organizationsgen.OrganizationTeamOverridePolicy{
		ModelProviders: policy.Allows(models.OrganizationSettingGroupModelProviders),
		Search:         policy.Allows(models.OrganizationSettingGroupSearch),
		AiSummary:      policy.Allows(models.OrganizationSettingGroupAISummary),
		Email:          policy.Allows(models.OrganizationSettingGroupEmail),
		Github:         policy.Allows(models.OrganizationSettingGroupGitHub),
		Freshness:      policy.Allows(models.OrganizationSettingGroupFreshness),
	}
}

func teamOverridePolicyFromGen(body organizationsgen.OrganizationTeamOverridePolicy) models.TeamOverridePolicy {
	return models.TeamOverridePolicy{
		models.OrganizationSettingGroupModelProviders: body.ModelProviders,
		models.OrganizationSettingGroupSearch:         body.Search,
		models.OrganizationSettingGroupAISummary:      body.AiSummary,
		models.OrganizationSettingGroupEmail:          body.Email,
		models.OrganizationSettingGroupGitHub:         body.Github,
		models.OrganizationSettingGroupFreshness:      body.Freshness,
	}
}

// organizationSettingsError maps what an organization settings service returns
// to an API error. Anything it does not name is returned as is and becomes a
// logged 500. A non-member's denial wraps both ErrOrganizationNotFound and
// ErrPermissionDenied, so the 404 is checked first.
func organizationSettingsError(err error) error {
	var (
		reenableErr      *services.TeamOverrideReenableError
		alreadyExistsErr *services.OrganizationSettingAlreadyExistsError
		sourceNotFound   *services.SourceTeamSettingNotFoundError
	)
	switch {
	case errors.Is(err, services.ErrOrganizationNotFound), errors.Is(err, repositories.ErrOrganizationNotFound):
		return apierrors.NewResourceNotFoundError("organization", "Organization not found")
	case errors.Is(err, services.ErrPermissionDenied):
		return apierrors.NewForbiddenError("You do not have permission to change this organization's settings")
	case errors.Is(err, services.ErrOrganizationCopySourceTeamNotFound):
		return apierrors.NewResourceNotFoundError("team", "Source team not found in this organization")
	case errors.As(err, &alreadyExistsErr):
		return apierrors.NewOrganizationSettingAlreadyExistsError(alreadyExistsErr.Setting)
	case errors.As(err, &sourceNotFound):
		return apierrors.NewSourceTeamSettingNotFoundError(sourceNotFound.Setting)
	case errors.As(err, &reenableErr):
		groups := make([]string, 0, len(reenableErr.Groups))
		for _, g := range reenableErr.Groups {
			groups = append(groups, string(g))
		}
		return apierrors.NewTeamOverrideSwitchIrreversibleError(groups)
	}
	return err
}

// teamOverrideRefusedError maps the refusal of TeamOverrideChecker to the one
// API error every team settings surface answers with (#1753): 403
// TEAM_OVERRIDE_NOT_ALLOWED, naming the setting group and the organization.
// The second result is false for any other error, which the caller maps itself.
func teamOverrideRefusedError(err error) (*apierrors.APIError, bool) {
	var refused *services.TeamOverrideRefusedError
	if !errors.As(err, &refused) {
		return nil, false
	}
	return apierrors.NewTeamOverrideNotAllowedError(string(refused.Group), refused.OrganizationID), true
}
