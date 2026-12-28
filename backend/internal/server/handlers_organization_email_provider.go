package server

import (
	"context"
	"errors"

	apierrors "github.com/vibexp/vibexp/internal/errors"
	"github.com/vibexp/vibexp/internal/models"
	organizationsgen "github.com/vibexp/vibexp/internal/server/gen/organizations"
	"github.com/vibexp/vibexp/internal/services"
)

// Email provider of an organization (#1758, epic #1727). The generated response
// types have no field for the credential, and nothing here reads it.

// organizationEmailProviderPathSuffix ends the path of the email provider,
// under /api/v1/organizations/{organization_id}.
const organizationEmailProviderPathSuffix = "/settings/email-provider"

// GetOrganizationEmailProvider handles
// GET /api/v1/organizations/{organization_id}/settings/email-provider
func (o *organizationsStrictServer) GetOrganizationEmailProvider(
	ctx context.Context, request organizationsgen.GetOrganizationEmailProviderRequestObject,
) (organizationsgen.GetOrganizationEmailProviderResponseObject, error) {
	userID, err := authedUserID(ctx)
	if err != nil {
		return nil, err
	}
	view, err := o.s.container.OrganizationEmailProviderService().Get(ctx, userID, request.OrganizationId.String())
	if err != nil {
		return nil, organizationEmailProviderError(err)
	}
	return organizationsgen.GetOrganizationEmailProvider200JSONResponse(toGenOrganizationEmailProvider(view)), nil
}

// UpsertOrganizationEmailProvider handles
// PUT /api/v1/organizations/{organization_id}/settings/email-provider
func (o *organizationsStrictServer) UpsertOrganizationEmailProvider(
	ctx context.Context, request organizationsgen.UpsertOrganizationEmailProviderRequestObject,
) (organizationsgen.UpsertOrganizationEmailProviderResponseObject, error) {
	userID, err := authedUserID(ctx)
	if err != nil {
		return nil, err
	}
	if request.Body == nil {
		return nil, apierrors.NewBadRequestError(msgInvalidBodyWellFormedJSON)
	}
	view, err := o.s.container.OrganizationEmailProviderService().Upsert(
		ctx, userID, request.OrganizationId.String(), emailProviderRequestFromGen(request.Body))
	if err != nil {
		return nil, organizationEmailProviderError(err)
	}
	return organizationsgen.UpsertOrganizationEmailProvider200JSONResponse(toGenOrganizationEmailProvider(view)), nil
}

// DeleteOrganizationEmailProvider handles
// DELETE /api/v1/organizations/{organization_id}/settings/email-provider
func (o *organizationsStrictServer) DeleteOrganizationEmailProvider(
	ctx context.Context, request organizationsgen.DeleteOrganizationEmailProviderRequestObject,
) (organizationsgen.DeleteOrganizationEmailProviderResponseObject, error) {
	userID, err := authedUserID(ctx)
	if err != nil {
		return nil, err
	}
	if err := o.s.container.OrganizationEmailProviderService().Delete(
		ctx, userID, request.OrganizationId.String()); err != nil {
		return nil, organizationEmailProviderError(err)
	}
	return organizationsgen.DeleteOrganizationEmailProvider204Response{}, nil
}

// TestOrganizationEmailProvider handles
// POST /api/v1/organizations/{organization_id}/settings/email-provider/test
func (o *organizationsStrictServer) TestOrganizationEmailProvider(
	ctx context.Context, request organizationsgen.TestOrganizationEmailProviderRequestObject,
) (organizationsgen.TestOrganizationEmailProviderResponseObject, error) {
	userID, err := authedUserID(ctx)
	if err != nil {
		return nil, err
	}
	if request.Body == nil {
		return nil, apierrors.NewBadRequestError(msgInvalidBodyWellFormedJSON)
	}
	result, err := o.s.container.OrganizationEmailProviderService().Test(
		ctx, userID, request.OrganizationId.String(), emailProviderRequestFromGen(request.Body))
	if err != nil {
		return nil, organizationEmailProviderError(err)
	}
	out := organizationsgen.TestOrganizationEmailProvider200JSONResponse{
		IsValid: result.Success, Message: result.Message, Recipient: result.Recipient,
	}
	if result.ErrorDetails != "" {
		category := organizationsgen.TeamEmailProviderTestDetailsErrorDetails(result.ErrorDetails)
		out.Details.ErrorDetails = &category
	}
	return out, nil
}

// CopyOrganizationEmailProviderFromTeam handles
// POST /api/v1/organizations/{organization_id}/settings/email-provider/copy-from-team
func (o *organizationsStrictServer) CopyOrganizationEmailProviderFromTeam(
	ctx context.Context, request organizationsgen.CopyOrganizationEmailProviderFromTeamRequestObject,
) (organizationsgen.CopyOrganizationEmailProviderFromTeamResponseObject, error) {
	userID, err := authedUserID(ctx)
	if err != nil {
		return nil, err
	}
	if request.Body == nil {
		return nil, apierrors.NewBadRequestError(completeBodyMsgRequired)
	}
	view, err := o.s.container.OrganizationEmailProviderService().CopyFromTeam(
		ctx, userID, request.OrganizationId.String(), copyTeamSettingInput(request.Body))
	if err != nil {
		return nil, organizationEmailProviderError(err)
	}
	return organizationsgen.CopyOrganizationEmailProviderFromTeam200JSONResponse(
		toGenOrganizationEmailProvider(view)), nil
}

// organizationEmailProviderError maps an invalid configuration to a 400 naming
// the fields, and everything else like the other organization settings.
func organizationEmailProviderError(err error) error {
	if errors.Is(err, services.ErrTeamEmailProviderValidation) {
		return apierrors.NewOrganizationEmailProviderValidationError(
			"The email provider configuration is invalid", teamEmailProviderValidationErrors(err))
	}
	return organizationSettingsError(err)
}

func emailProviderRequestFromGen(
	body *organizationsgen.UpsertTeamEmailProviderRequest,
) models.UpsertTeamEmailProviderRequest {
	req := models.UpsertTeamEmailProviderRequest{
		ProviderType: string(body.ProviderType),
		Secret:       body.Secret,
		FromAddress:  string(body.FromAddress),
		FromName:     body.FromName,
		ReplyTo:      emailPtrToString(body.ReplyTo),
	}
	if body.Settings == nil {
		return req
	}
	if smtp := body.Settings.Smtp; smtp != nil {
		req.Settings.SMTP = &models.SMTPProviderSettings{
			Host: smtp.Host, Port: smtp.Port, Username: optionalStringValue(smtp.Username),
		}
		if smtp.TlsMode != nil {
			req.Settings.SMTP.TLSMode = string(*smtp.TlsMode)
		}
	}
	if mailgun := body.Settings.Mailgun; mailgun != nil {
		req.Settings.Mailgun = &models.MailgunProviderSettings{
			Domain: mailgun.Domain, BaseURL: optionalStringValue(mailgun.BaseUrl),
		}
	}
	if postmark := body.Settings.Postmark; postmark != nil {
		req.Settings.Postmark = &models.PostmarkProviderSettings{MessageStream: optionalStringValue(postmark.MessageStream)}
	}
	return req
}

func toGenOrganizationEmailProvider(
	view *models.OrganizationEmailProviderView,
) organizationsgen.OrganizationEmailProviderResponse {
	out := organizationsgen.OrganizationEmailProviderResponse{
		Source:               organizationsgen.OrganizationEmailProviderSourceInstance,
		EffectiveFromAddress: view.EffectiveFromAddress,
	}
	p := view.Provider
	if p == nil {
		return out
	}
	healthy := p.IsHealthy()
	out.Configured = true
	out.Source = organizationsgen.OrganizationEmailProviderSourceOrganization
	out.ProviderType = &p.ProviderType
	out.Settings = toGenOrganizationEmailSettings(view.Settings)
	out.HasCredential = p.SecretEncrypted != ""
	out.FromAddress = &p.FromAddress
	out.FromName = p.FromName
	out.ReplyTo = p.ReplyTo
	out.IsHealthy = &healthy
	out.LastSuccessAt = p.LastSuccessAt
	out.LastError = p.LastError
	out.LastErrorAt = p.LastErrorAt
	out.UpdatedAt = &p.UpdatedAt
	return out
}

func toGenOrganizationEmailSettings(s *models.TeamEmailProviderSettings) *organizationsgen.TeamEmailProviderSettings {
	if s == nil {
		return nil
	}
	out := &organizationsgen.TeamEmailProviderSettings{}
	if s.SMTP != nil {
		mode := organizationsgen.SMTPTLSMode(effectiveSMTPTLSMode(s.SMTP.TLSMode))
		out.Smtp = &organizationsgen.SMTPProviderSettings{
			Host: s.SMTP.Host, Port: s.SMTP.Port, Username: optionalString(s.SMTP.Username), TlsMode: &mode,
		}
	}
	if s.Mailgun != nil {
		out.Mailgun = &organizationsgen.MailgunProviderSettings{
			Domain: s.Mailgun.Domain, BaseUrl: optionalString(s.Mailgun.BaseURL),
		}
	}
	if s.Postmark != nil {
		out.Postmark = &organizationsgen.PostmarkProviderSettings{MessageStream: optionalString(s.Postmark.MessageStream)}
	}
	return out
}
