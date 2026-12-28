package server

import (
	"context"
	"errors"
	"net/http"
	"strings"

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
	organizationFreshnessSettingsPathSuffix = "/settings/freshness"
	organizationFreshnessRulePathPart       = "/settings/freshness/rules/"
	organizationFreshnessRulesPathSuffix    = organizationFreshnessSettingsPathSuffix + "/rules"
)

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
	if r.Method == http.MethodPost && strings.HasSuffix(path, organizationEmbeddingSwitchPathSuffix) {
		return startEmbeddingSwitchBody, true
	}
	if r.Method == http.MethodPost && strings.HasSuffix(path, organizationFreshnessRulesPathSuffix) {
		return organizationFreshnessNewRuleBody, true
	}
	if r.Method != http.MethodPut {
		return completeBody{}, false
	}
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
	}
	return completeBody{}, false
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
	var reenableErr *services.TeamOverrideReenableError
	switch {
	case errors.Is(err, services.ErrOrganizationNotFound), errors.Is(err, repositories.ErrOrganizationNotFound):
		return apierrors.NewResourceNotFoundError("organization", "Organization not found")
	case errors.Is(err, services.ErrPermissionDenied):
		return apierrors.NewForbiddenError("You do not have permission to change this organization's settings")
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
