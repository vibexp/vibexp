package server

import (
	"context"
	"errors"

	"github.com/google/uuid"

	apierrors "github.com/vibexp/vibexp/internal/errors"
	"github.com/vibexp/vibexp/internal/models"
	"github.com/vibexp/vibexp/internal/repositories"
	organizationsgen "github.com/vibexp/vibexp/internal/server/gen/organizations"
)

// GitHub App of an organization (#1759, epic #1727). The generated response
// types have no field for the private key or the client secret; the webhook
// secret is only in the response that registers the App.

// GetOrganizationGitHubStatus handles
// GET /api/v1/organizations/{organization_id}/settings/integrations/github/status
func (o *organizationsStrictServer) GetOrganizationGitHubStatus(
	ctx context.Context, request organizationsgen.GetOrganizationGitHubStatusRequestObject,
) (organizationsgen.GetOrganizationGitHubStatusResponseObject, error) {
	userID, err := authedUserID(ctx)
	if err != nil {
		return nil, err
	}
	status, err := o.s.container.OrganizationGitHubAppService().GetInstallationStatus(
		ctx, userID, request.OrganizationId.String())
	if err != nil {
		return nil, organizationGitHubError(err)
	}
	out := organizationsgen.GetOrganizationGitHubStatus200JSONResponse{Installed: status.Installed}
	if status.Installed {
		out.AccountLogin = &status.AccountLogin
		out.InstallationId = &status.InstallationID
		out.Suspended = &status.Suspended
		out.InstalledAt = &status.InstalledAt
	}
	return out, nil
}

// GetOrganizationGitHubInstallURL handles
// GET /api/v1/organizations/{organization_id}/settings/integrations/github/install-url
func (o *organizationsStrictServer) GetOrganizationGitHubInstallURL(
	ctx context.Context, request organizationsgen.GetOrganizationGitHubInstallURLRequestObject,
) (organizationsgen.GetOrganizationGitHubInstallURLResponseObject, error) {
	userID, err := authedUserID(ctx)
	if err != nil {
		return nil, err
	}
	organizationID := request.OrganizationId.String()
	app, err := o.s.container.OrganizationGitHubAppService().GetApp(ctx, userID, organizationID)
	if err != nil {
		return nil, organizationGitHubError(err)
	}
	return organizationsgen.GetOrganizationGitHubInstallURL200JSONResponse{
		InstallUrl: o.s.gitHubInstallURL(models.OrganizationGitHubAppOwner(organizationID), app),
	}, nil
}

// HandleOrganizationGitHubCallback handles
// POST /api/v1/organizations/{organization_id}/settings/integrations/github/callback
func (o *organizationsStrictServer) HandleOrganizationGitHubCallback(
	ctx context.Context, request organizationsgen.HandleOrganizationGitHubCallbackRequestObject,
) (organizationsgen.HandleOrganizationGitHubCallbackResponseObject, error) {
	userID, err := authedUserID(ctx)
	if err != nil {
		return nil, err
	}
	if request.Body == nil {
		return nil, apierrors.NewBadRequestError(msgInvalidBodyWellFormedJSON)
	}
	organizationID := request.OrganizationId.String()
	service := o.s.container.OrganizationGitHubAppService()

	// First, because it holds the permission check: what is wrong with the state
	// is not for somebody who may not connect at all.
	app, err := service.GetApp(ctx, userID, organizationID)
	if err != nil {
		return nil, organizationGitHubError(err)
	}

	owner := models.OrganizationGitHubAppOwner(organizationID)
	stateAppConfigID, apiErr := o.s.checkGitHubCallbackRequest(models.GitHubInstallCallbackRequest{
		InstallationID: request.Body.InstallationId, State: request.Body.State, Code: request.Body.Code,
	}, owner)
	if apiErr != nil {
		return nil, apiErr
	}
	if apiErr := o.s.checkGitHubCallbackAppConfig(owner, stateAppConfigID, app.ID); apiErr != nil {
		return nil, apiErr
	}

	reconnected, err := service.HandleInstallationCallback(
		ctx, userID, organizationID, request.Body.InstallationId, request.Body.Code)
	if err != nil {
		return nil, organizationGitHubError(err)
	}
	return organizationsgen.HandleOrganizationGitHubCallback201JSONResponse{Reconnected: reconnected}, nil
}

// DisconnectOrganizationGitHub handles
// DELETE /api/v1/organizations/{organization_id}/settings/integrations/github/disconnect
func (o *organizationsStrictServer) DisconnectOrganizationGitHub(
	ctx context.Context, request organizationsgen.DisconnectOrganizationGitHubRequestObject,
) (organizationsgen.DisconnectOrganizationGitHubResponseObject, error) {
	userID, err := authedUserID(ctx)
	if err != nil {
		return nil, err
	}
	err = o.s.container.OrganizationGitHubAppService().Disconnect(ctx, userID, request.OrganizationId.String())
	if err != nil && !errors.Is(err, repositories.ErrGitHubInstallationNotFound) {
		return nil, organizationGitHubError(err)
	}
	return organizationsgen.DisconnectOrganizationGitHub204Response{}, nil
}

// GetOrganizationGitHubApp handles
// GET /api/v1/organizations/{organization_id}/settings/integrations/github/app
func (o *organizationsStrictServer) GetOrganizationGitHubApp(
	ctx context.Context, request organizationsgen.GetOrganizationGitHubAppRequestObject,
) (organizationsgen.GetOrganizationGitHubAppResponseObject, error) {
	userID, err := authedUserID(ctx)
	if err != nil {
		return nil, err
	}
	app, err := o.s.container.OrganizationGitHubAppService().GetApp(ctx, userID, request.OrganizationId.String())
	if err != nil {
		return nil, organizationGitHubError(err)
	}
	out, err := toGenOrganizationGitHubApp(app)
	if err != nil {
		return nil, err
	}
	return organizationsgen.GetOrganizationGitHubApp200JSONResponse(out), nil
}

// CreateOrganizationGitHubApp handles
// POST /api/v1/organizations/{organization_id}/settings/integrations/github/app
func (o *organizationsStrictServer) CreateOrganizationGitHubApp(
	ctx context.Context, request organizationsgen.CreateOrganizationGitHubAppRequestObject,
) (organizationsgen.CreateOrganizationGitHubAppResponseObject, error) {
	userID, err := authedUserID(ctx)
	if err != nil {
		return nil, err
	}
	if request.Body == nil {
		return nil, apierrors.NewBadRequestError(msgInvalidBodyWellFormedJSON)
	}
	req := models.CreateGitHubAppConfigRequest{
		AppID:        request.Body.AppId,
		AppSlug:      request.Body.AppSlug,
		ClientID:     request.Body.ClientId,
		PrivateKey:   request.Body.PrivateKey,
		ClientSecret: request.Body.ClientSecret,
	}
	if validationErrs := validateCreateGitHubAppConfigRequest(req); len(validationErrs) > 0 {
		return nil, apierrors.NewValidationError("The GitHub App configuration is incomplete", validationErrs)
	}
	created, err := o.s.container.OrganizationGitHubAppService().CreateApp(
		ctx, userID, request.OrganizationId.String(), req)
	if err != nil {
		return nil, organizationGitHubError(err)
	}
	app, err := toGenOrganizationGitHubApp(&created.GitHubAppConfigResponse)
	if err != nil {
		return nil, err
	}
	return organizationsgen.CreateOrganizationGitHubApp200JSONResponse{
		Id:               app.Id,
		OrganizationId:   app.OrganizationId,
		AppId:            app.AppId,
		AppSlug:          app.AppSlug,
		ClientId:         app.ClientId,
		HasPrivateKey:    app.HasPrivateKey,
		HasClientSecret:  app.HasClientSecret,
		HasWebhookSecret: app.HasWebhookSecret,
		WebhookUrl:       app.WebhookUrl,
		CreatedAt:        app.CreatedAt,
		UpdatedAt:        app.UpdatedAt,
		Version:          app.Version,
		WebhookSecret:    created.WebhookSecret,
	}, nil
}

// UpdateOrganizationGitHubApp handles
// PUT /api/v1/organizations/{organization_id}/settings/integrations/github/app
func (o *organizationsStrictServer) UpdateOrganizationGitHubApp(
	ctx context.Context, request organizationsgen.UpdateOrganizationGitHubAppRequestObject,
) (organizationsgen.UpdateOrganizationGitHubAppResponseObject, error) {
	userID, err := authedUserID(ctx)
	if err != nil {
		return nil, err
	}
	if request.Body == nil {
		return nil, apierrors.NewBadRequestError(msgInvalidBodyWellFormedJSON)
	}
	app, err := o.s.container.OrganizationGitHubAppService().UpdateApp(
		ctx, userID, request.OrganizationId.String(), models.UpdateGitHubAppConfigRequest{
			AppID:        request.Body.AppId,
			AppSlug:      request.Body.AppSlug,
			ClientID:     request.Body.ClientId,
			PrivateKey:   request.Body.PrivateKey,
			ClientSecret: request.Body.ClientSecret,
		})
	if err != nil {
		return nil, organizationGitHubError(err)
	}
	out, err := toGenOrganizationGitHubApp(app)
	if err != nil {
		return nil, err
	}
	return organizationsgen.UpdateOrganizationGitHubApp200JSONResponse(out), nil
}

// DeleteOrganizationGitHubApp handles
// DELETE /api/v1/organizations/{organization_id}/settings/integrations/github/app
func (o *organizationsStrictServer) DeleteOrganizationGitHubApp(
	ctx context.Context, request organizationsgen.DeleteOrganizationGitHubAppRequestObject,
) (organizationsgen.DeleteOrganizationGitHubAppResponseObject, error) {
	userID, err := authedUserID(ctx)
	if err != nil {
		return nil, err
	}
	if err := o.s.container.OrganizationGitHubAppService().DeleteApp(
		ctx, userID, request.OrganizationId.String()); err != nil {
		return nil, organizationGitHubError(err)
	}
	return organizationsgen.DeleteOrganizationGitHubApp204Response{}, nil
}

// ValidateOrganizationGitHubApp handles
// POST /api/v1/organizations/{organization_id}/settings/integrations/github/app/validate
func (o *organizationsStrictServer) ValidateOrganizationGitHubApp(
	ctx context.Context, request organizationsgen.ValidateOrganizationGitHubAppRequestObject,
) (organizationsgen.ValidateOrganizationGitHubAppResponseObject, error) {
	userID, err := authedUserID(ctx)
	if err != nil {
		return nil, err
	}
	result, err := o.s.container.OrganizationGitHubAppService().ValidateApp(
		ctx, userID, request.OrganizationId.String())
	if err != nil {
		return nil, organizationGitHubError(err)
	}
	details := &organizationsgen.ValidateGitHubAppConfigDetails{ResponseTimeMs: &result.Details.ResponseTime}
	if result.Details.StatusCode != 0 {
		details.StatusCode = &result.Details.StatusCode
	}
	if result.Details.ErrorDetails != "" {
		category := organizationsgen.ValidateGitHubAppConfigDetailsErrorDetails(result.Details.ErrorDetails)
		details.ErrorDetails = &category
	}
	out := organizationsgen.ValidateOrganizationGitHubApp200JSONResponse{
		IsValid: result.IsValid, Message: result.Message, AppSlug: optionalString(result.AppSlug), Details: details,
	}
	if result.Permissions != nil {
		out.Permissions = &result.Permissions
	}
	return out, nil
}

// RotateOrganizationGitHubAppWebhookToken handles
// POST /api/v1/organizations/{organization_id}/settings/integrations/github/app/rotate-webhook-token
func (o *organizationsStrictServer) RotateOrganizationGitHubAppWebhookToken(
	ctx context.Context, request organizationsgen.RotateOrganizationGitHubAppWebhookTokenRequestObject,
) (organizationsgen.RotateOrganizationGitHubAppWebhookTokenResponseObject, error) {
	userID, err := authedUserID(ctx)
	if err != nil {
		return nil, err
	}
	app, err := o.s.container.OrganizationGitHubAppService().RotateWebhookToken(
		ctx, userID, request.OrganizationId.String())
	if err != nil {
		return nil, organizationGitHubError(err)
	}
	out, err := toGenOrganizationGitHubApp(app)
	if err != nil {
		return nil, err
	}
	return organizationsgen.RotateOrganizationGitHubAppWebhookToken200JSONResponse(out), nil
}

// GetOrganizationGitHubMigrationPreview handles
// GET /api/v1/organizations/{organization_id}/settings/integrations/github/migration-preview
func (o *organizationsStrictServer) GetOrganizationGitHubMigrationPreview(
	ctx context.Context, request organizationsgen.GetOrganizationGitHubMigrationPreviewRequestObject,
) (organizationsgen.GetOrganizationGitHubMigrationPreviewResponseObject, error) {
	userID, err := authedUserID(ctx)
	if err != nil {
		return nil, err
	}
	sourceTeamID := ""
	if request.Params.SourceTeamId != nil {
		sourceTeamID = request.Params.SourceTeamId.String()
	}
	preview, err := o.s.container.OrganizationGitHubAppService().GetMigrationPreview(
		ctx, userID, request.OrganizationId.String(), sourceTeamID)
	if err != nil {
		return nil, organizationGitHubError(err)
	}
	out, err := toGenOrganizationGitHubMigrationPreview(preview)
	if err != nil {
		return nil, err
	}
	return organizationsgen.GetOrganizationGitHubMigrationPreview200JSONResponse(out), nil
}

// MoveOrganizationGitHubAppFromTeam handles
// POST /api/v1/organizations/{organization_id}/settings/integrations/github/app/move-from-team
func (o *organizationsStrictServer) MoveOrganizationGitHubAppFromTeam(
	ctx context.Context, request organizationsgen.MoveOrganizationGitHubAppFromTeamRequestObject,
) (organizationsgen.MoveOrganizationGitHubAppFromTeamResponseObject, error) {
	userID, err := authedUserID(ctx)
	if err != nil {
		return nil, err
	}
	if request.Body == nil {
		return nil, apierrors.NewBadRequestError(completeBodyMsgRequired)
	}
	res, err := o.s.container.OrganizationGitHubAppService().MoveFromTeam(
		ctx, userID, request.OrganizationId.String(), request.Body.SourceTeamId.String())
	if err != nil {
		return nil, organizationGitHubError(err)
	}
	appOut, err := toGenOrganizationGitHubApp(res.App)
	if err != nil {
		return nil, err
	}
	instOut := organizationsgen.OrganizationGitHubInstallationStatus{Installed: res.Installation.Installed}
	if res.Installation.Installed {
		instOut.AccountLogin = &res.Installation.AccountLogin
		instOut.InstallationId = &res.Installation.InstallationID
		instOut.Suspended = &res.Installation.Suspended
		instOut.InstalledAt = &res.Installation.InstalledAt
	}
	return organizationsgen.MoveOrganizationGitHubAppFromTeam200JSONResponse{
		App:          appOut,
		Installation: instOut,
	}, nil
}

func toGenOrganizationGitHubMigrationPreview(
	preview *models.OrganizationGitHubMigrationPreview,
) (organizationsgen.OrganizationGitHubMigrationPreview, error) {
	repos := make([]organizationsgen.GitHubMigrationRepository, 0, len(preview.Repositories))
	for _, r := range preview.Repositories {
		repos = append(repos, organizationsgen.GitHubMigrationRepository{
			Id:       r.ID,
			Name:     r.Name,
			FullName: r.FullName,
			HtmlUrl:  r.HTMLURL,
			Private:  r.Private,
		})
	}
	affected := make([]organizationsgen.GitHubMigrationAffectedProject, 0, len(preview.AffectedProjects))
	for _, p := range preview.AffectedProjects {
		projectUUID, err := uuid.Parse(p.ProjectID)
		if err != nil {
			return organizationsgen.OrganizationGitHubMigrationPreview{}, err
		}
		teamUUID, err := uuid.Parse(p.TeamID)
		if err != nil {
			return organizationsgen.OrganizationGitHubMigrationPreview{}, err
		}
		affected = append(affected, organizationsgen.GitHubMigrationAffectedProject{
			ProjectId:   projectUUID,
			ProjectName: p.ProjectName,
			ProjectSlug: p.ProjectSlug,
			TeamId:      teamUUID,
			TeamName:    p.TeamName,
			GitUrl:      p.GitURL,
		})
	}
	return organizationsgen.OrganizationGitHubMigrationPreview{
		OrganizationHasApp:      preview.OrganizationHasApp,
		AppId:                   optionalString(preview.AppID),
		AppSlug:                 optionalString(preview.AppSlug),
		Installed:               preview.Installed,
		AccountLogin:            optionalString(preview.AccountLogin),
		SharedTeamsCount:        preview.SharedTeamsCount,
		Repositories:            repos,
		RepositoriesUnavailable: preview.RepositoriesUnavailable,
		AffectedProjects:        affected,
	}, nil
}

// organizationGitHubError maps the errors of the GitHub App and its
// installation, and everything else like the other organization settings.
func organizationGitHubError(err error) error {
	if apiErr := gitHubAppConfigAPIError(err); apiErr != nil {
		switch apiErr.Code {
		case apierrors.CodeGitHubAppNotConfigured:
			apiErr.Detail = "This organization has no GitHub App configured"
		case apierrors.CodeGitHubAppConfigExists:
			apiErr.Detail = "This organization already has a GitHub App configured"
		}
		return apiErr
	}
	if apiErr, ok := gitHubConnectError(err); ok {
		return apiErr
	}
	return organizationSettingsError(err)
}

func toGenOrganizationGitHubApp(
	app *models.GitHubAppConfigResponse,
) (organizationsgen.OrganizationGitHubAppConfig, error) {
	id, err := uuid.Parse(app.ID)
	if err != nil {
		return organizationsgen.OrganizationGitHubAppConfig{}, err
	}
	organizationID, err := uuid.Parse(app.OrganizationID)
	if err != nil {
		return organizationsgen.OrganizationGitHubAppConfig{}, err
	}
	return organizationsgen.OrganizationGitHubAppConfig{
		Id:               id,
		OrganizationId:   organizationID,
		AppId:            app.AppID,
		AppSlug:          app.AppSlug,
		ClientId:         app.ClientID,
		HasPrivateKey:    app.HasPrivateKey,
		HasClientSecret:  app.HasClientSecret,
		HasWebhookSecret: app.HasWebhookSecret,
		WebhookUrl:       app.WebhookURL,
		CreatedAt:        app.CreatedAt,
		UpdatedAt:        app.UpdatedAt,
		Version:          app.Version,
	}, nil
}
