package server

import (
	"context"
	"errors"

	"github.com/google/uuid"

	apierrors "github.com/vibexp/vibexp/internal/errors"
	"github.com/vibexp/vibexp/internal/models"
	"github.com/vibexp/vibexp/internal/repositories"
	organizationsgen "github.com/vibexp/vibexp/internal/server/gen/organizations"
	"github.com/vibexp/vibexp/internal/services"
)

// Freshness settings and rules of an organization (#1761, epic #1727).

// organizationFreshnessRuleBody is the complete replacement of a rule. As for a
// team rule, null mediums bind to the empty list, which means any medium.
// Optional team_id / project_id target one shared team or one project; null
// clears the target back to all teams.
var organizationFreshnessRuleBody = completeBody{
	required: []string{
		freshnessFieldResourceTypes, freshnessFieldMediums, freshnessFieldThreshold, freshnessFieldEnabled,
	},
	optional: []string{"team_id", "project_id"},
	nullable: []string{freshnessFieldMediums, "team_id", "project_id"},
}

// organizationFreshnessNewRuleBody is a new organization freshness rule.
var organizationFreshnessNewRuleBody = completeBody{
	required: []string{freshnessFieldResourceTypes, freshnessFieldThreshold},
	optional: []string{freshnessFieldMediums, freshnessFieldEnabled, "team_id", "project_id"},
	nullable: []string{freshnessFieldMediums, "team_id", "project_id"},
}

// GetOrganizationFreshnessSettings handles
// GET /api/v1/organizations/{organization_id}/settings/freshness
func (o *organizationsStrictServer) GetOrganizationFreshnessSettings(
	ctx context.Context, request organizationsgen.GetOrganizationFreshnessSettingsRequestObject,
) (organizationsgen.GetOrganizationFreshnessSettingsResponseObject, error) {
	userID, err := authedUserID(ctx)
	if err != nil {
		return nil, err
	}
	view, err := o.s.container.OrganizationFreshnessService().GetSettings(ctx, userID, request.OrganizationId.String())
	if err != nil {
		return nil, organizationFreshnessError(err)
	}
	return organizationsgen.GetOrganizationFreshnessSettings200JSONResponse(
		toGenOrganizationFreshnessSettings(view)), nil
}

// UpdateOrganizationFreshnessSettings handles
// PUT /api/v1/organizations/{organization_id}/settings/freshness
func (o *organizationsStrictServer) UpdateOrganizationFreshnessSettings(
	ctx context.Context, request organizationsgen.UpdateOrganizationFreshnessSettingsRequestObject,
) (organizationsgen.UpdateOrganizationFreshnessSettingsResponseObject, error) {
	userID, err := authedUserID(ctx)
	if err != nil {
		return nil, err
	}
	if request.Body == nil {
		return nil, apierrors.NewBadRequestError(completeBodyMsgRequired)
	}
	view, err := o.s.container.OrganizationFreshnessService().UpdateSettings(
		ctx, userID, request.OrganizationId.String(), models.FreshnessSettingsValues{
			IntervalSeconds:      int(request.Body.IntervalSeconds),
			ReversibilityEnabled: request.Body.ReversibilityEnabled,
		})
	if err != nil {
		return nil, organizationFreshnessError(err)
	}
	return organizationsgen.UpdateOrganizationFreshnessSettings200JSONResponse(
		toGenOrganizationFreshnessSettings(view)), nil
}

// ResetOrganizationFreshnessSettings handles
// DELETE /api/v1/organizations/{organization_id}/settings/freshness
func (o *organizationsStrictServer) ResetOrganizationFreshnessSettings(
	ctx context.Context, request organizationsgen.ResetOrganizationFreshnessSettingsRequestObject,
) (organizationsgen.ResetOrganizationFreshnessSettingsResponseObject, error) {
	userID, err := authedUserID(ctx)
	if err != nil {
		return nil, err
	}
	if err := o.s.container.OrganizationFreshnessService().ResetSettings(
		ctx, userID, request.OrganizationId.String()); err != nil {
		return nil, organizationFreshnessError(err)
	}
	return organizationsgen.ResetOrganizationFreshnessSettings204Response{}, nil
}

// CopyOrganizationFreshnessSettingsFromTeam handles
// POST /api/v1/organizations/{organization_id}/settings/freshness/copy-from-team
func (o *organizationsStrictServer) CopyOrganizationFreshnessSettingsFromTeam(
	ctx context.Context, request organizationsgen.CopyOrganizationFreshnessSettingsFromTeamRequestObject,
) (organizationsgen.CopyOrganizationFreshnessSettingsFromTeamResponseObject, error) {
	userID, err := authedUserID(ctx)
	if err != nil {
		return nil, err
	}
	if request.Body == nil {
		return nil, apierrors.NewBadRequestError(completeBodyMsgRequired)
	}
	view, err := o.s.container.OrganizationFreshnessService().CopySettingsFromTeam(
		ctx, userID, request.OrganizationId.String(), copyTeamSettingInput(request.Body),
	)
	if err != nil {
		return nil, organizationFreshnessError(err)
	}
	return organizationsgen.CopyOrganizationFreshnessSettingsFromTeam200JSONResponse(
		toGenOrganizationFreshnessSettings(view),
	), nil
}

// ListOrganizationFreshnessRules handles
// GET /api/v1/organizations/{organization_id}/settings/freshness/rules
func (o *organizationsStrictServer) ListOrganizationFreshnessRules(
	ctx context.Context, request organizationsgen.ListOrganizationFreshnessRulesRequestObject,
) (organizationsgen.ListOrganizationFreshnessRulesResponseObject, error) {
	userID, err := authedUserID(ctx)
	if err != nil {
		return nil, err
	}
	rules, err := o.s.container.OrganizationFreshnessService().ListRules(ctx, userID, request.OrganizationId.String())
	if err != nil {
		return nil, organizationFreshnessError(err)
	}
	out := make([]organizationsgen.OrganizationFreshnessRule, 0, len(rules))
	for _, rule := range rules {
		converted, err := toGenOrganizationFreshnessRule(rule)
		if err != nil {
			return nil, err
		}
		out = append(out, converted)
	}
	return organizationsgen.ListOrganizationFreshnessRules200JSONResponse{Rules: out}, nil
}

// CreateOrganizationFreshnessRule handles
// POST /api/v1/organizations/{organization_id}/settings/freshness/rules
func (o *organizationsStrictServer) CreateOrganizationFreshnessRule(
	ctx context.Context, request organizationsgen.CreateOrganizationFreshnessRuleRequestObject,
) (organizationsgen.CreateOrganizationFreshnessRuleResponseObject, error) {
	userID, err := authedUserID(ctx)
	if err != nil {
		return nil, err
	}
	if request.Body == nil {
		return nil, apierrors.NewBadRequestError(completeBodyMsgRequired)
	}
	input := services.FreshnessRuleInput{
		TeamID:        optionalUUIDString(request.Body.TeamId),
		ProjectID:     optionalUUIDString(request.Body.ProjectId),
		ResourceTypes: stringsOf(request.Body.ResourceTypes),
		ThresholdDays: int(request.Body.ThresholdDays),
		Enabled:       request.Body.Enabled == nil || *request.Body.Enabled,
	}
	if request.Body.Mediums != nil {
		input.Mediums = stringsOf(*request.Body.Mediums)
	}
	rule, err := o.s.container.OrganizationFreshnessService().CreateRule(
		ctx, userID, request.OrganizationId.String(), input)
	if err != nil {
		return nil, organizationFreshnessError(err)
	}
	body, err := toGenOrganizationFreshnessRule(rule)
	if err != nil {
		return nil, err
	}
	return organizationsgen.CreateOrganizationFreshnessRule201JSONResponse(body), nil
}

// CopyOrganizationFreshnessRulesFromTeam handles
// POST /api/v1/organizations/{organization_id}/settings/freshness/rules/copy-from-team
func (o *organizationsStrictServer) CopyOrganizationFreshnessRulesFromTeam(
	ctx context.Context, request organizationsgen.CopyOrganizationFreshnessRulesFromTeamRequestObject,
) (organizationsgen.CopyOrganizationFreshnessRulesFromTeamResponseObject, error) {
	userID, err := authedUserID(ctx)
	if err != nil {
		return nil, err
	}
	if request.Body == nil {
		return nil, apierrors.NewBadRequestError(completeBodyMsgRequired)
	}
	var wholeTeamTarget models.FreshnessRuleCopyWholeTeamTarget
	if request.Body.WholeTeamTarget != nil {
		wholeTeamTarget = models.FreshnessRuleCopyWholeTeamTarget(*request.Body.WholeTeamTarget)
	}
	var ruleIDs []string
	if request.Body.RuleIds != nil {
		ruleIDs = make([]string, 0, len(*request.Body.RuleIds))
		for _, id := range *request.Body.RuleIds {
			ruleIDs = append(ruleIDs, id.String())
		}
	}
	rules, err := o.s.container.OrganizationFreshnessService().CopyRulesFromTeam(
		ctx, userID, request.OrganizationId.String(), services.CopyOrganizationFreshnessRulesInput{
			SourceTeamID:    request.Body.SourceTeamId.String(),
			WholeTeamTarget: wholeTeamTarget,
			RuleIDs:         ruleIDs,
		})
	if err != nil {
		return nil, organizationFreshnessError(err)
	}
	out := make([]organizationsgen.OrganizationFreshnessRule, 0, len(rules))
	for _, rule := range rules {
		converted, convErr := toGenOrganizationFreshnessRule(rule)
		if convErr != nil {
			return nil, convErr
		}
		out = append(out, converted)
	}
	return organizationsgen.CopyOrganizationFreshnessRulesFromTeam200JSONResponse{Rules: out}, nil
}

// UpdateOrganizationFreshnessRule handles
// PUT /api/v1/organizations/{organization_id}/settings/freshness/rules/{rule_id}
func (o *organizationsStrictServer) UpdateOrganizationFreshnessRule(
	ctx context.Context, request organizationsgen.UpdateOrganizationFreshnessRuleRequestObject,
) (organizationsgen.UpdateOrganizationFreshnessRuleResponseObject, error) {
	userID, err := authedUserID(ctx)
	if err != nil {
		return nil, err
	}
	if request.Body == nil {
		return nil, apierrors.NewBadRequestError(completeBodyMsgRequired)
	}
	rule, err := o.s.container.OrganizationFreshnessService().UpdateRule(
		ctx, userID, request.OrganizationId.String(), request.RuleId.String(), services.FreshnessRuleInput{
			TeamID:        optionalUUIDString(request.Body.TeamId),
			ProjectID:     optionalUUIDString(request.Body.ProjectId),
			ResourceTypes: stringsOf(request.Body.ResourceTypes),
			Mediums:       stringsOf(request.Body.Mediums),
			ThresholdDays: int(request.Body.ThresholdDays),
			Enabled:       request.Body.Enabled,
		})
	if err != nil {
		return nil, organizationFreshnessError(err)
	}
	body, err := toGenOrganizationFreshnessRule(rule)
	if err != nil {
		return nil, err
	}
	return organizationsgen.UpdateOrganizationFreshnessRule200JSONResponse(body), nil
}

// DeleteOrganizationFreshnessRule handles
// DELETE /api/v1/organizations/{organization_id}/settings/freshness/rules/{rule_id}
func (o *organizationsStrictServer) DeleteOrganizationFreshnessRule(
	ctx context.Context, request organizationsgen.DeleteOrganizationFreshnessRuleRequestObject,
) (organizationsgen.DeleteOrganizationFreshnessRuleResponseObject, error) {
	userID, err := authedUserID(ctx)
	if err != nil {
		return nil, err
	}
	if err := o.s.container.OrganizationFreshnessService().DeleteRule(
		ctx, userID, request.OrganizationId.String(), request.RuleId.String()); err != nil {
		return nil, organizationFreshnessError(err)
	}
	return organizationsgen.DeleteOrganizationFreshnessRule204Response{}, nil
}

func toGenOrganizationFreshnessSettings(
	view *models.OrganizationFreshnessSettingsView,
) organizationsgen.OrganizationFreshnessSettings {
	return organizationsgen.OrganizationFreshnessSettings{
		Source:           organizationsgen.OrganizationFreshnessSettingsSource(view.Source),
		Values:           organizationsgen.FreshnessSettingsValues(toGenFreshnessSettingsValues(view.Values)),
		InstanceDefaults: organizationsgen.FreshnessSettingsValues(toGenFreshnessSettingsValues(view.Defaults)),
	}
}

func toGenOrganizationFreshnessRule(
	rule *models.OrganizationFreshnessRule,
) (organizationsgen.OrganizationFreshnessRule, error) {
	id, err := uuid.Parse(rule.ID)
	if err != nil {
		return organizationsgen.OrganizationFreshnessRule{}, err
	}
	organizationID, err := uuid.Parse(rule.OrganizationID)
	if err != nil {
		return organizationsgen.OrganizationFreshnessRule{}, err
	}
	teamID, err := parseOptionalGenUUID(rule.TeamID)
	if err != nil {
		return organizationsgen.OrganizationFreshnessRule{}, err
	}
	projectID, err := parseOptionalGenUUID(rule.ProjectID)
	if err != nil {
		return organizationsgen.OrganizationFreshnessRule{}, err
	}
	return organizationsgen.OrganizationFreshnessRule{
		Id:             id,
		OrganizationId: organizationID,
		TeamId:         teamID,
		TeamName:       rule.TeamName,
		ProjectId:      projectID,
		ProjectName:    rule.ProjectName,
		ResourceTypes:  enumsOf[organizationsgen.FreshnessRuleResourceType](rule.ResourceTypes),
		Mediums:        enumsOf[organizationsgen.FreshnessRuleMedium](rule.Mediums),
		ThresholdDays:  int32Bounded(rule.ThresholdDays),
		Enabled:        rule.Enabled,
		CreatedAt:      rule.CreatedAt,
		UpdatedAt:      rule.UpdatedAt,
	}, nil
}

func optionalUUIDString(id *uuid.UUID) *string {
	if id == nil {
		return nil
	}
	s := id.String()
	return &s
}

func parseOptionalGenUUID(raw *string) (*uuid.UUID, error) {
	if raw == nil || *raw == "" {
		return nil, nil
	}
	parsed, err := uuid.Parse(*raw)
	if err != nil {
		return nil, err
	}
	return &parsed, nil
}

// stringsOf and enumsOf convert between the lists of a generated enum type and
// plain strings. The result is never nil, so it serializes as `[]`.
func stringsOf[E ~string](values []E) []string {
	out := make([]string, 0, len(values))
	for _, value := range values {
		out = append(out, string(value))
	}
	return out
}

func enumsOf[E ~string](values []string) []E {
	out := make([]E, 0, len(values))
	for _, value := range values {
		out = append(out, E(value))
	}
	return out
}

// organizationFreshnessError maps a rejected rule or profile to a 400 and an
// unknown rule to a 404; whatever is left goes through organizationSettingsError.
func organizationFreshnessError(err error) error {
	switch {
	case errors.Is(err, repositories.ErrFreshnessRuleNotFound):
		return apierrors.NewResourceNotFoundError("freshness rule", freshnessMsgRuleNotFound)
	case errors.Is(err, services.ErrInvalidFreshnessRule), errors.Is(err, services.ErrInvalidFreshnessSettings):
		return apierrors.NewBadRequestError(err.Error())
	}
	return organizationSettingsError(err)
}
