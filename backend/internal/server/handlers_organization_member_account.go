package server

import (
	"context"
	"errors"
	"net/http"

	"github.com/google/uuid"

	apierrors "github.com/vibexp/vibexp/internal/errors"
	"github.com/vibexp/vibexp/internal/models"
	organizationsgen "github.com/vibexp/vibexp/internal/server/gen/organizations"
	"github.com/vibexp/vibexp/internal/services"
)

// What an organization's administrators see of a member and do for their
// sign-in (#1772): the organization's counterpart of /api/v1/admin/users/{id}.

// GetOrganizationMember handles
// GET /api/v1/organizations/{organization_id}/members/{user_id}
func (o *organizationsStrictServer) GetOrganizationMember(
	ctx context.Context, request organizationsgen.GetOrganizationMemberRequestObject,
) (organizationsgen.GetOrganizationMemberResponseObject, error) {
	userID, err := authedUserID(ctx)
	if err != nil {
		return nil, err
	}
	profile, err := o.s.container.OrganizationMemberAccountService().
		GetProfile(ctx, userID, request.OrganizationId.String(), request.UserId.String())
	if err != nil {
		return nil, organizationMemberAccountError(err)
	}
	member, err := toGenOrganizationMember(&profile.Member)
	if err != nil {
		return nil, err
	}
	// Required array: never null.
	teams := make([]organizationsgen.OrganizationMemberTeam, 0, len(profile.Teams))
	for _, t := range profile.Teams {
		id, err := uuid.Parse(t.ID)
		if err != nil {
			return nil, err
		}
		teams = append(teams, organizationsgen.OrganizationMemberTeam{
			Id: id, Name: t.Name, Role: organizationsgen.OrganizationMemberTeamRole(t.Role),
		})
	}
	return organizationsgen.GetOrganizationMember200JSONResponse{
		Member: member, Teams: teams, NeedsSetup: profile.NeedsSetup,
	}, nil
}

// GetOrganizationMemberInsights handles
// GET /api/v1/organizations/{organization_id}/members/{user_id}/insights
func (o *organizationsStrictServer) GetOrganizationMemberInsights(
	ctx context.Context, request organizationsgen.GetOrganizationMemberInsightsRequestObject,
) (organizationsgen.GetOrganizationMemberInsightsResponseObject, error) {
	userID, err := authedUserID(ctx)
	if err != nil {
		return nil, err
	}
	insights, err := o.s.container.OrganizationMemberAccountService().
		GetInsights(ctx, userID, request.OrganizationId.String(), request.UserId.String())
	if err != nil {
		return nil, organizationMemberAccountError(err)
	}
	// Required array: never null.
	teams := make([]organizationsgen.OrganizationMemberTeamResourceCounts, 0, len(insights.Teams))
	for _, t := range insights.Teams {
		id, err := uuid.Parse(t.TeamID)
		if err != nil {
			return nil, err
		}
		teams = append(teams, organizationsgen.OrganizationMemberTeamResourceCounts{
			TeamId: id, TeamName: t.TeamName, IsMember: t.IsMember,
			Counts: organizationsgen.AdminResourceCounts(toGenAdminResourceCounts(t.Counts)),
		})
	}
	return organizationsgen.GetOrganizationMemberInsights200JSONResponse{
		UserId: request.UserId, Teams: teams,
		Totals: organizationsgen.AdminResourceCounts(toGenAdminResourceCounts(insights.Totals)),
	}, nil
}

// GetOrganizationMemberResourceCreationMetrics handles
// GET /api/v1/organizations/{organization_id}/members/{user_id}/resource-creation-metrics
func (o *organizationsStrictServer) GetOrganizationMemberResourceCreationMetrics(
	ctx context.Context, request organizationsgen.GetOrganizationMemberResourceCreationMetricsRequestObject,
) (organizationsgen.GetOrganizationMemberResourceCreationMetricsResponseObject, error) {
	userID, err := authedUserID(ctx)
	if err != nil {
		return nil, err
	}
	granularity, err := adminGranularityParam(request.Params.Granularity)
	if err != nil {
		return nil, err
	}
	metrics, err := o.s.container.OrganizationMemberAccountService().GetCreationMetrics(ctx, userID,
		request.OrganizationId.String(), request.UserId.String(), services.AdminTimeseriesQuery{
			From: request.Params.From, To: request.Params.To, Granularity: granularity,
		})
	if err != nil {
		return nil, organizationMemberAccountError(err)
	}
	// Required array: never null.
	series := make([]organizationsgen.AdminUserCreationPoint, 0, len(metrics.Series))
	for _, p := range toGenAdminUserCreationMetrics(metrics).Series {
		series = append(series, organizationsgen.AdminUserCreationPoint(p))
	}
	return organizationsgen.GetOrganizationMemberResourceCreationMetrics200JSONResponse{
		From: metrics.From, To: metrics.To,
		Granularity: organizationsgen.AdminUserResourceCreationMetricsGranularity(metrics.Granularity),
		Series:      series,
	}, nil
}

// GetOrganizationMemberResourceAccessMetrics handles
// GET /api/v1/organizations/{organization_id}/members/{user_id}/resource-access-metrics
func (o *organizationsStrictServer) GetOrganizationMemberResourceAccessMetrics(
	ctx context.Context, request organizationsgen.GetOrganizationMemberResourceAccessMetricsRequestObject,
) (organizationsgen.GetOrganizationMemberResourceAccessMetricsResponseObject, error) {
	userID, err := authedUserID(ctx)
	if err != nil {
		return nil, err
	}
	granularity, err := adminGranularityParam(request.Params.Granularity)
	if err != nil {
		return nil, err
	}
	metrics, err := o.s.container.OrganizationMemberAccountService().GetAccessMetrics(ctx, userID,
		request.OrganizationId.String(), request.UserId.String(), services.AdminTimeseriesQuery{
			From: request.Params.From, To: request.Params.To, Granularity: granularity,
		})
	if err != nil {
		return nil, organizationMemberAccountError(err)
	}
	// Required array: never null.
	points := make([]organizationsgen.AdminSourcePoint, 0, len(metrics.AccessBySource))
	for _, p := range metrics.AccessBySource {
		points = append(points, organizationsgen.AdminSourcePoint{Bucket: p.Bucket, Source: p.Source, Count: p.Count})
	}
	return organizationsgen.GetOrganizationMemberResourceAccessMetrics200JSONResponse{
		From: metrics.From, To: metrics.To,
		Granularity:        organizationsgen.AdminUserAccessMetricsGranularity(metrics.Granularity),
		AccessBySource:     points,
		EarliestRetainedAt: o.s.accessEventsEarliestRetainedAt(),
	}, nil
}

// EmailOrganizationMemberSetupLink handles
// POST /api/v1/organizations/{organization_id}/members/{user_id}/setup-link
func (o *organizationsStrictServer) EmailOrganizationMemberSetupLink(
	ctx context.Context, request organizationsgen.EmailOrganizationMemberSetupLinkRequestObject,
) (organizationsgen.EmailOrganizationMemberSetupLinkResponseObject, error) {
	link, err := o.emailMemberLink(ctx, request.OrganizationId, request.UserId, models.AccountTokenPurposeSetup)
	if err != nil {
		return nil, err
	}
	return organizationsgen.EmailOrganizationMemberSetupLink200JSONResponse(link), nil
}

// EmailOrganizationMemberResetLink handles
// POST /api/v1/organizations/{organization_id}/members/{user_id}/reset-link
func (o *organizationsStrictServer) EmailOrganizationMemberResetLink(
	ctx context.Context, request organizationsgen.EmailOrganizationMemberResetLinkRequestObject,
) (organizationsgen.EmailOrganizationMemberResetLinkResponseObject, error) {
	link, err := o.emailMemberLink(ctx, request.OrganizationId, request.UserId, models.AccountTokenPurposeReset)
	if err != nil {
		return nil, err
	}
	return organizationsgen.EmailOrganizationMemberResetLink200JSONResponse(link), nil
}

func (o *organizationsStrictServer) emailMemberLink(
	ctx context.Context, organizationID, targetUserID uuid.UUID, purpose string,
) (organizationsgen.OrganizationMemberLink, error) {
	userID, err := authedUserID(ctx)
	if err != nil {
		return organizationsgen.OrganizationMemberLink{}, err
	}
	expiresAt, err := o.s.container.OrganizationMemberAccountService().
		EmailLink(ctx, userID, organizationID.String(), targetUserID.String(), purpose)
	if err != nil {
		return organizationsgen.OrganizationMemberLink{}, organizationMemberAccountError(err)
	}
	return organizationsgen.OrganizationMemberLink{ExpiresAt: expiresAt.UTC()}, nil
}

// organizationMemberAccountError maps the service's own errors, and leaves the
// rest to organizationMemberError.
func organizationMemberAccountError(err error) error {
	var rangeErr *services.ErrAdminTimeseriesRange
	switch {
	case errors.As(err, &rangeErr):
		return apierrors.NewBadRequestError(rangeErr.Detail)
	case errors.Is(err, services.ErrOrganizationLinkOwnAccount):
		return apierrors.NewBadRequestError("You cannot send a link for your own account here")
	case errors.Is(err, services.ErrOrganizationLinkOwnerOnly):
		return apierrors.NewForbiddenError("Only an organization owner can send a link to an owner")
	case errors.Is(err, services.ErrAdminLocalSignInOff):
		return memberLinkRefusal(apierrors.CodeLocalSignInDisabled, http.StatusConflict,
			"Password sign-in is switched off on this instance")
	case errors.Is(err, services.ErrAccountEmailUnavailable):
		return memberLinkRefusal(apierrors.CodeEmailUnavailable, http.StatusConflict,
			"This instance cannot send email. Ask an instance administrator for a link")
	case errors.Is(err, services.ErrAccountLinkIneligible):
		return memberLinkRefusal(apierrors.CodeResourceConflict, http.StatusConflict,
			"This link cannot be sent for this account. An instance administrator can help")
	case errors.Is(err, services.ErrAccountLinkTooRecent):
		return memberLinkRefusal(apierrors.CodeRateLimitExceeded, http.StatusTooManyRequests,
			"A link was sent to this account a few minutes ago. Try again later")
	}
	return organizationMemberError(err)
}

func memberLinkRefusal(code string, status int, detail string) error {
	return apierrors.NewAPIError(code, apierrors.GetErrorTitle(code), detail, status)
}
