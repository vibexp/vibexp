package server

import (
	"context"
	"errors"

	apierrors "github.com/vibexp/vibexp/internal/errors"
	"github.com/vibexp/vibexp/internal/models"
	admingen "github.com/vibexp/vibexp/internal/server/gen/admin"
	"github.com/vibexp/vibexp/internal/services"
	"github.com/vibexp/vibexp/internal/services/activities"
)

// Admin user edit + guarded hard delete handlers (#455).

// UpdateAdminUser changes a user's display name. Bodies carrying any other field
// are rejected before this runs, by rejectUnknownAdminBodyFields.
func (a *adminStrictServer) UpdateAdminUser(
	ctx context.Context, request admingen.UpdateAdminUserRequestObject,
) (admingen.UpdateAdminUserResponseObject, error) {
	if request.Body == nil {
		return nil, apierrors.NewBadRequestError(msgRequestBodyRequired)
	}
	targetID := request.Id.String()
	oldName := a.s.adminUserNameForAudit(ctx, targetID)

	detail, err := a.s.container.AdminService().UpdateUserName(ctx, targetID, request.Body.Name)
	var retiredErr *services.ErrAdminAccountRetired
	if errors.As(err, &retiredErr) {
		return nil, adminConflictError(retiredErr.Error())
	}
	if err != nil {
		a.s.logger.With(
			"service", serverLogServiceName, "handler", "UpdateAdminUser", "error", err,
		).Error("Failed to update admin user")
		return nil, apierrors.NewInternalError(adminMsgInternalError)
	}
	if detail == nil {
		return nil, apierrors.NewResourceNotFoundError("user", "User not found")
	}

	a.recordUserMutationActivity(ctx, activities.ActivityTypeAdminUserUpdated, targetID, detail.Email,
		map[string]interface{}{"new_name": detail.Name})
	a.s.auditAdminUserEvent(ctx, models.AuditOpAdminUserUpdated, targetID, detail.Email,
		map[string]any{"name": map[string]any{"old": oldName, "new": detail.Name}})

	genDetail, convErr := toGenAdminUserDetail(detail)
	if convErr != nil {
		return nil, a.logConversionFailure("UpdateAdminUser", convErr)
	}
	return admingen.UpdateAdminUser200JSONResponse(genDetail), nil
}

// DeleteAdminUser ends a user's account, unless one of the guards refuses.
func (a *adminStrictServer) DeleteAdminUser(
	ctx context.Context, request admingen.DeleteAdminUserRequestObject,
) (admingen.DeleteAdminUserResponseObject, error) {
	targetID := request.Id.String()

	// The service returns the deleted user's email: it already loaded the row for
	// its guards, and after the delete the row no longer has it, so the audit row
	// would otherwise name nobody.
	deleted, err := a.s.container.AdminService().DeleteUser(
		ctx, a.actingAdminID(ctx), targetID, a.s.container.InstanceAdminResolver().IsVerifiedRootAdmin,
	)
	if err != nil {
		return nil, a.mapDeleteError(err)
	}
	if deleted == nil {
		return nil, apierrors.NewResourceNotFoundError("user", "User not found")
	}

	a.recordUserMutationActivity(ctx, activities.ActivityTypeAdminUserDeleted, targetID, deleted.Email, nil)
	a.s.auditAdminUserEvent(ctx, models.AuditOpAdminUserDeleted, targetID, deleted.Email, nil)
	a.s.auditAccountTeamHandovers(ctx, targetID, deleted.Handovers)

	return admingen.DeleteAdminUser204Response{}, nil
}

// mapDeleteError turns every refusal into the operation's one documented 409, a
// problem document, and anything else into a logged 500. None of the refusals
// names a team: until #1783 the 409 listed the shared teams the user owned.
func (a *adminStrictServer) mapDeleteError(err error) error {
	var (
		selfErr    *services.ErrAdminDeleteSelf
		adminErr   *services.ErrAdminDeleteInstanceAdmin
		ownerErr   *services.ErrAdminDeleteOrganizationOwner
		teamErr    *services.ErrAdminDeleteNoTeamOwner
		deletedErr *services.ErrAdminDeleteAlreadyDeleted
	)
	if errors.As(err, &selfErr) || errors.As(err, &adminErr) || errors.As(err, &ownerErr) ||
		errors.As(err, &teamErr) || errors.As(err, &deletedErr) {
		return adminConflictError(err.Error())
	}

	a.s.logger.With(
		"service", serverLogServiceName, "handler", "DeleteAdminUser", "error", err,
	).Error("Failed to delete admin user")
	return apierrors.NewInternalError(adminMsgInternalError)
}

// recordUserMutationActivity writes the audit row for an edit or a delete.
//
// The ACTING ADMIN is the row's user_id. This is not cosmetic: deleting a user
// deletes their activities, so a row attributed to them would not outlive it.
func (a *adminStrictServer) recordUserMutationActivity(
	ctx context.Context, activityType, targetUserID, targetEmail string, extra map[string]interface{},
) {
	activityService := a.s.container.ActivityService()
	if activityService == nil {
		return
	}

	metadata := map[string]interface{}{
		"target_user_id": targetUserID,
		"target_email":   targetEmail,
	}
	for k, v := range extra {
		metadata[k] = v
	}

	err := activityService.RecordResourceActivity(
		ctx,
		a.actingAdminID(ctx),
		activityType,
		activities.EntityTypeUser,
		&targetUserID,
		"Instance admin modified a user account",
		metadata,
	)
	if err != nil {
		a.s.logger.With(
			"service", serverLogServiceName,
			"activity_type", activityType,
			"target_user_id", targetUserID,
			"error", err,
		).Error("Failed to record admin user mutation activity")
	}
}
