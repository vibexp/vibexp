package server

import (
	"context"
	"errors"

	apierrors "github.com/vibexp/vibexp/internal/errors"
	"github.com/vibexp/vibexp/internal/models"
	organizationsgen "github.com/vibexp/vibexp/internal/server/gen/organizations"
	teamsettingsgen "github.com/vibexp/vibexp/internal/server/gen/teamsettings"
	"github.com/vibexp/vibexp/internal/services"
)

// Search and AI summary profiles of an organization (#1757, epic #1727). The
// profile and request schemas are those of the team settings. The generated
// search types of the two domains are identical and convert into each other, so
// their field mapping stays with the team handlers; the AI summary types each
// have their own enum type for the style and are mapped here.

// GetOrganizationSearchSettings handles
// GET /api/v1/organizations/{organization_id}/settings/search
func (o *organizationsStrictServer) GetOrganizationSearchSettings(
	ctx context.Context, request organizationsgen.GetOrganizationSearchSettingsRequestObject,
) (organizationsgen.GetOrganizationSearchSettingsResponseObject, error) {
	userID, err := authedUserID(ctx)
	if err != nil {
		return nil, err
	}
	view, err := o.s.container.OrganizationSearchSettingsService().Get(ctx, userID, request.OrganizationId.String())
	if err != nil {
		return nil, organizationProfileError(err)
	}
	return organizationsgen.GetOrganizationSearchSettings200JSONResponse(toGenOrganizationSearchSettings(view)), nil
}

// UpdateOrganizationSearchSettings handles
// PUT /api/v1/organizations/{organization_id}/settings/search
func (o *organizationsStrictServer) UpdateOrganizationSearchSettings(
	ctx context.Context, request organizationsgen.UpdateOrganizationSearchSettingsRequestObject,
) (organizationsgen.UpdateOrganizationSearchSettingsResponseObject, error) {
	userID, err := authedUserID(ctx)
	if err != nil {
		return nil, err
	}
	if request.Body == nil {
		return nil, apierrors.NewBadRequestError(completeBodyMsgRequired)
	}
	body := teamsettingsgen.UpdateTeamSearchSettingsJSONRequestBody(*request.Body)
	view, err := o.s.container.OrganizationSearchSettingsService().Update(
		ctx, userID, request.OrganizationId.String(), valuesFromGenRequest(&body))
	if err != nil {
		return nil, organizationProfileError(err)
	}
	return organizationsgen.UpdateOrganizationSearchSettings200JSONResponse(toGenOrganizationSearchSettings(view)), nil
}

// ResetOrganizationSearchSettings handles
// DELETE /api/v1/organizations/{organization_id}/settings/search
func (o *organizationsStrictServer) ResetOrganizationSearchSettings(
	ctx context.Context, request organizationsgen.ResetOrganizationSearchSettingsRequestObject,
) (organizationsgen.ResetOrganizationSearchSettingsResponseObject, error) {
	userID, err := authedUserID(ctx)
	if err != nil {
		return nil, err
	}
	if err := o.s.container.OrganizationSearchSettingsService().Reset(
		ctx, userID, request.OrganizationId.String()); err != nil {
		return nil, organizationProfileError(err)
	}
	return organizationsgen.ResetOrganizationSearchSettings204Response{}, nil
}

// CopyOrganizationSearchSettingsFromTeam handles
// POST /api/v1/organizations/{organization_id}/settings/search/copy-from-team
func (o *organizationsStrictServer) CopyOrganizationSearchSettingsFromTeam(
	ctx context.Context, request organizationsgen.CopyOrganizationSearchSettingsFromTeamRequestObject,
) (organizationsgen.CopyOrganizationSearchSettingsFromTeamResponseObject, error) {
	userID, err := authedUserID(ctx)
	if err != nil {
		return nil, err
	}
	if request.Body == nil {
		return nil, apierrors.NewBadRequestError(completeBodyMsgRequired)
	}
	view, err := o.s.container.OrganizationSearchSettingsService().CopyFromTeam(
		ctx, userID, request.OrganizationId.String(), copyTeamSettingInput(request.Body),
	)
	if err != nil {
		return nil, organizationProfileError(err)
	}
	return organizationsgen.CopyOrganizationSearchSettingsFromTeam200JSONResponse(
		toGenOrganizationSearchSettings(view),
	), nil
}

func toGenOrganizationSearchSettings(
	view *models.OrganizationSearchSettingsView,
) organizationsgen.OrganizationSearchSettings {
	return organizationsgen.OrganizationSearchSettings{
		Source:           organizationsgen.OrganizationSearchSettingsSource(view.Source),
		Values:           organizationsgen.TeamSearchSettingsValues(toGenTeamSearchSettingsValues(view.Values)),
		InstanceDefaults: organizationsgen.TeamSearchSettingsValues(toGenTeamSearchSettingsValues(view.InstanceDefaults)),
	}
}

// GetOrganizationAISummarySettings handles
// GET /api/v1/organizations/{organization_id}/settings/ai-summary
func (o *organizationsStrictServer) GetOrganizationAISummarySettings(
	ctx context.Context, request organizationsgen.GetOrganizationAISummarySettingsRequestObject,
) (organizationsgen.GetOrganizationAISummarySettingsResponseObject, error) {
	userID, err := authedUserID(ctx)
	if err != nil {
		return nil, err
	}
	view, err := o.s.container.OrganizationAISummarySettingsService().Get(ctx, userID, request.OrganizationId.String())
	if err != nil {
		return nil, organizationProfileError(err)
	}
	return organizationsgen.GetOrganizationAISummarySettings200JSONResponse(toGenOrganizationAISummarySettings(view)), nil
}

// UpdateOrganizationAISummarySettings handles
// PUT /api/v1/organizations/{organization_id}/settings/ai-summary
func (o *organizationsStrictServer) UpdateOrganizationAISummarySettings(
	ctx context.Context, request organizationsgen.UpdateOrganizationAISummarySettingsRequestObject,
) (organizationsgen.UpdateOrganizationAISummarySettingsResponseObject, error) {
	userID, err := authedUserID(ctx)
	if err != nil {
		return nil, err
	}
	if request.Body == nil {
		return nil, apierrors.NewBadRequestError(completeBodyMsgRequired)
	}
	view, err := o.s.container.OrganizationAISummarySettingsService().Update(
		ctx, userID, request.OrganizationId.String(), models.TeamAISummarySettingsValues{
			Enabled:         request.Body.Enabled,
			ModelProviderID: uuidPtrToStringPtr(request.Body.ModelProviderId),
			TopN:            request.Body.TopN,
			Style:           string(request.Body.Style),
			MaxOutputTokens: request.Body.MaxOutputTokens,
		})
	if err != nil {
		return nil, organizationProfileError(err)
	}
	return organizationsgen.UpdateOrganizationAISummarySettings200JSONResponse(
		toGenOrganizationAISummarySettings(view)), nil
}

// ResetOrganizationAISummarySettings handles
// DELETE /api/v1/organizations/{organization_id}/settings/ai-summary
func (o *organizationsStrictServer) ResetOrganizationAISummarySettings(
	ctx context.Context, request organizationsgen.ResetOrganizationAISummarySettingsRequestObject,
) (organizationsgen.ResetOrganizationAISummarySettingsResponseObject, error) {
	userID, err := authedUserID(ctx)
	if err != nil {
		return nil, err
	}
	if err := o.s.container.OrganizationAISummarySettingsService().Reset(
		ctx, userID, request.OrganizationId.String()); err != nil {
		return nil, organizationProfileError(err)
	}
	return organizationsgen.ResetOrganizationAISummarySettings204Response{}, nil
}

// CopyOrganizationAISummarySettingsFromTeam handles
// POST /api/v1/organizations/{organization_id}/settings/ai-summary/copy-from-team
func (o *organizationsStrictServer) CopyOrganizationAISummarySettingsFromTeam(
	ctx context.Context, request organizationsgen.CopyOrganizationAISummarySettingsFromTeamRequestObject,
) (organizationsgen.CopyOrganizationAISummarySettingsFromTeamResponseObject, error) {
	userID, err := authedUserID(ctx)
	if err != nil {
		return nil, err
	}
	if request.Body == nil {
		return nil, apierrors.NewBadRequestError(completeBodyMsgRequired)
	}
	res, err := o.s.container.OrganizationAISummarySettingsService().CopyFromTeam(
		ctx, userID, request.OrganizationId.String(), copyTeamSettingInput(request.Body),
	)
	if err != nil {
		return nil, organizationProfileError(err)
	}
	return organizationsgen.CopyOrganizationAISummarySettingsFromTeam200JSONResponse{
		Settings:           toGenOrganizationAISummarySettings(res.Settings),
		ProviderMapping:    organizationsgen.AISummaryProviderMapping(res.ProviderMapping),
		SourceProviderName: res.SourceProviderName,
		MappedProviderId:   parseOptionalUUID(res.MappedProviderID),
	}, nil
}

func copyTeamSettingInput(body *organizationsgen.CopyTeamSettingRequest) services.OrganizationSettingsCopyInput {
	return services.OrganizationSettingsCopyInput{
		SourceTeamID: body.SourceTeamId.String(),
		Replace:      body.Replace != nil && *body.Replace,
	}
}

func toGenOrganizationAISummarySettings(
	view *models.OrganizationAISummarySettingsView,
) organizationsgen.OrganizationAISummarySettings {
	return organizationsgen.OrganizationAISummarySettings{
		Source:           organizationsgen.OrganizationAISummarySettingsSource(view.Source),
		Values:           toGenOrganizationAISummaryValues(view.Values),
		InstanceDefaults: toGenOrganizationAISummaryValues(view.InstanceDefaults),
	}
}

func toGenOrganizationAISummaryValues(
	values models.TeamAISummarySettingsValues,
) organizationsgen.TeamAISummarySettingsValues {
	return organizationsgen.TeamAISummarySettingsValues{
		Enabled:         values.Enabled,
		ModelProviderId: parseOptionalUUID(values.ModelProviderID),
		TopN:            values.TopN,
		Style:           organizationsgen.TeamAISummarySettingsValuesStyle(values.Style),
		MaxOutputTokens: values.MaxOutputTokens,
	}
}

// organizationProfileError maps a rejected profile to a 400; whatever is left
// goes through organizationSettingsError.
func organizationProfileError(err error) error {
	if errors.Is(err, services.ErrInvalidSearchSettings) || errors.Is(err, services.ErrInvalidAISummarySettings) {
		return apierrors.NewBadRequestError(err.Error())
	}
	return organizationSettingsError(err)
}
