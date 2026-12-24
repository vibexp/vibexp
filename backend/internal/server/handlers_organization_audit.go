package server

import (
	"context"
	"fmt"
	"time"

	"github.com/vibexp/vibexp/internal/models"
	admingen "github.com/vibexp/vibexp/internal/server/gen/admin"
	organizationsgen "github.com/vibexp/vibexp/internal/server/gen/organizations"
)

// An organization's audit log for its owners and admins (#1771): the listing
// and the CSV export of the instance audit log, read for one organization. The
// params, the cursor and the events go through the instance handlers' code, so
// the two cannot drift apart. The service checks org.audit.read.

// ListOrganizationAuditEvents handles
// GET /api/v1/organizations/{organization_id}/audit-events
func (o *organizationsStrictServer) ListOrganizationAuditEvents(
	ctx context.Context, request organizationsgen.ListOrganizationAuditEventsRequestObject,
) (organizationsgen.ListOrganizationAuditEventsResponseObject, error) {
	userID, err := authedUserID(ctx)
	if err != nil {
		return nil, err
	}
	filter, err := organizationAuditFilter(request.Params)
	if err != nil {
		return nil, err
	}
	events, next, err := o.s.container.AdminAuditService().
		ListForOrganization(ctx, userID, request.OrganizationId.String(), filter)
	if err != nil {
		return nil, organizationMemberError(err)
	}
	page, err := toGenAdminAuditEventPage(events, next)
	if err != nil {
		return nil, err
	}
	// Required array: never null.
	items := make([]organizationsgen.AdminAuditEvent, 0, len(page.Items))
	for i := range page.Items {
		items = append(items, toGenOrganizationAuditEvent(&page.Items[i]))
	}
	return organizationsgen.ListOrganizationAuditEvents200JSONResponse{
		Items: items, NextCursor: page.NextCursor,
	}, nil
}

// ExportOrganizationAuditEvents handles
// GET /api/v1/organizations/{organization_id}/audit-events/export
func (o *organizationsStrictServer) ExportOrganizationAuditEvents(
	ctx context.Context, request organizationsgen.ExportOrganizationAuditEventsRequestObject,
) (organizationsgen.ExportOrganizationAuditEventsResponseObject, error) {
	userID, err := authedUserID(ctx)
	if err != nil {
		return nil, err
	}
	params, err := adminExportParamsToList[
		organizationsgen.ExportOrganizationAuditEventsParams, organizationsgen.ListOrganizationAuditEventsParams,
	](request.Params)
	if err != nil {
		return nil, err
	}
	filter, err := organizationAuditFilter(params)
	if err != nil {
		return nil, err
	}
	organizationID := request.OrganizationId.String()
	exp, err := o.s.container.AdminAuditService().ExportForOrganization(ctx, userID, organizationID, filter)
	if err != nil {
		return nil, organizationMemberError(err)
	}

	body := (&adminStrictServer{s: o.s}).startAdminExport(ctx, adminExportRequest{
		list: auditExportList, params: request.Params, organizationID: organizationID,
	}, exp)
	return organizationsgen.ExportOrganizationAuditEvents200TextcsvResponse{
		Body: body,
		Headers: organizationsgen.ExportOrganizationAuditEvents200ResponseHeaders{
			ContentDisposition: fmt.Sprintf(
				`attachment; filename="organization-audit-%s.csv"`, time.Now().UTC().Format("20060102")),
			XExportTotalCount: int64(exp.TotalCount),
			XExportTruncated:  exp.Truncated,
		},
	}, nil
}

// organizationAuditFilter validates the params exactly like the instance list's.
func organizationAuditFilter(p organizationsgen.ListOrganizationAuditEventsParams) (models.AuditEventFilter, error) {
	return toAuditEventFilter(admingen.ListAdminAuditEventsParams{
		Limit:        p.Limit,
		Cursor:       p.Cursor,
		ActorUserId:  p.ActorUserId,
		TeamId:       p.TeamId,
		ProjectId:    p.ProjectId,
		Operation:    convertEnumParam[admingen.AdminAuditOperation](p.Operation),
		ResourceType: p.ResourceType,
		From:         p.From,
		To:           p.To,
		Source:       convertEnumParam[admingen.AdminAuditSource](p.Source),
		Outcome:      convertEnumParam[admingen.AdminAuditOutcome](p.Outcome),
		Q:            p.Q,
	})
}

// convertEnumParam converts a repeatable enum param between two domains'
// generated types of the same schema. Nil stays nil: no filter.
func convertEnumParam[T, F ~string](values *[]F) *[]T {
	if values == nil {
		return nil
	}
	out := make([]T, len(*values))
	for i, v := range *values {
		out[i] = T(v)
	}
	return &out
}

// toGenOrganizationAuditEvent copies an event into this domain's generated type
// of the same schema.
func toGenOrganizationAuditEvent(e *admingen.AdminAuditEvent) organizationsgen.AdminAuditEvent {
	return organizationsgen.AdminAuditEvent{
		Id:             e.Id,
		CreatedAt:      e.CreatedAt,
		ActorUserId:    e.ActorUserId,
		ActorEmail:     e.ActorEmail,
		ActorName:      e.ActorName,
		ActorType:      organizationsgen.AdminAuditActorType(e.ActorType),
		OrganizationId: e.OrganizationId,
		TeamId:         e.TeamId,
		TeamName:       e.TeamName,
		ProjectId:      e.ProjectId,
		ProjectName:    e.ProjectName,
		Operation:      organizationsgen.AdminAuditOperation(e.Operation),
		ResourceType:   e.ResourceType,
		ResourceId:     e.ResourceId,
		ResourceName:   e.ResourceName,
		Source:         organizationsgen.AdminAuditSource(e.Source),
		AssistantName:  e.AssistantName,
		ApiKeyId:       e.ApiKeyId,
		ApiKeyName:     e.ApiKeyName,
		Outcome:        organizationsgen.AdminAuditOutcome(e.Outcome),
		Ip:             e.Ip,
		UserAgent:      e.UserAgent,
		RequestId:      e.RequestId,
		Metadata:       e.Metadata,
	}
}
