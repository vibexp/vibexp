package services

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/vibexp/vibexp/internal/models"
	"github.com/vibexp/vibexp/internal/repositories"
)

func TestAdminOrganization_Lifecycle(t *testing.T) {
	now := time.Date(2026, 12, 26, 12, 0, 0, 0, time.UTC)
	later, past, in30Days := now.Add(time.Hour), now.Add(-time.Second), now.Add(30*24*time.Hour)
	const active, suspended = models.OrganizationStatusActive, models.OrganizationStatusSuspended
	type step = func(*AdminOrganizationService, context.Context, string, string) (*models.AdminOrganization, error)
	suspend, reactivate := step((*AdminOrganizationService).Suspend), step((*AdminOrganizationService).Reactivate)
	schedule, cancel := step((*AdminOrganizationService).ScheduleDeletion), step((*AdminOrganizationService).CancelDeletion)
	for _, tt := range []struct {
		name   string
		step   step
		before models.OrganizationLifecycle
		status models.OrganizationStatus
		purge  *time.Time
		err    error
		// events are the instance-level operation and the organization's own.
		events []models.AuditOperation
	}{
		{name: "suspend", step: suspend, before: models.OrganizationLifecycle{Status: active}, status: suspended,
			events: []models.AuditOperation{"admin.organization.suspended", "organization.suspended"}},
		{name: "suspend again", step: suspend, before: models.OrganizationLifecycle{Status: suspended, PurgeAfter: &later},
			status: suspended, purge: &later},
		{name: "suspend the default", step: suspend, before: models.OrganizationLifecycle{Status: active, IsDefault: true},
			err: ErrDefaultOrganizationPermanent},
		{name: "reactivate", step: reactivate, before: models.OrganizationLifecycle{Status: suspended}, status: active,
			events: []models.AuditOperation{"admin.organization.reactivated", "organization.reactivated"}},
		{name: "reactivate again", step: reactivate, before: models.OrganizationLifecycle{Status: active}, status: active},
		{name: "reactivate while a deletion is scheduled", step: reactivate,
			before: models.OrganizationLifecycle{Status: suspended, PurgeAfter: &later}, err: ErrOrganizationDeletionScheduled},
		{name: "schedule", step: schedule, before: models.OrganizationLifecycle{Status: suspended}, status: suspended,
			purge: &in30Days, events: []models.AuditOperation{
				"admin.organization.deletion_scheduled", "organization.deletion_scheduled"}},
		{name: "schedule again keeps the date", step: schedule,
			before: models.OrganizationLifecycle{Status: suspended, PurgeAfter: &later}, status: suspended, purge: &later},
		{name: "schedule while active", step: schedule, before: models.OrganizationLifecycle{Status: active},
			err: ErrOrganizationNotSuspended},
		{name: "schedule the default", step: schedule,
			before: models.OrganizationLifecycle{Status: active, IsDefault: true}, err: ErrDefaultOrganizationPermanent},
		{name: "cancel", step: cancel, before: models.OrganizationLifecycle{Status: suspended, PurgeAfter: &later},
			status: suspended, events: []models.AuditOperation{
				"admin.organization.deletion_cancelled", "organization.deletion_cancelled"}},
		{name: "cancel nothing", step: cancel, before: models.OrganizationLifecycle{Status: active}, status: active},
		{name: "cancel too late", step: cancel, before: models.OrganizationLifecycle{Status: suspended, PurgeAfter: &past},
			err: ErrOrganizationDeletionStarted},
		{name: "cancel at the last moment", step: cancel,
			before: models.OrganizationLifecycle{Status: suspended, PurgeAfter: &now}, err: ErrOrganizationDeletionStarted},
	} {
		t.Run(tt.name, func(t *testing.T) {
			f := newAdminOrgs(t, nil)
			tt.before.Name, tt.before.Now = "Acme", now
			f.repo.EXPECT().ChangeLifecycle(mock.Anything, "org", mock.Anything).RunAndReturn(func(
				_ context.Context, _ string, change func(models.OrganizationLifecycle) (models.OrganizationLifecycle, error),
			) (*models.OrganizationLifecycle, error) {
				after, err := change(tt.before)
				if err != nil {
					return nil, err
				}
				assert.Equal(t, tt.status, after.Status)
				assert.Equal(t, tt.purge, after.PurgeAfter)
				return &tt.before, nil
			}).Once()
			if tt.err == nil {
				f.repo.EXPECT().Get(mock.Anything, "org").Return(&models.AdminOrganization{}, nil).Once()
			}

			_, err := tt.step(f.svc, context.Background(), "root", "org")

			require.ErrorIs(t, err, tt.err)
			require.Len(t, f.audit.got, len(tt.events))
			for i, op := range tt.events {
				event := f.audit.got[i]
				assert.Equal(t, op, event.Operation)
				assert.Equal(t, []string{"", "org"}[i], event.OrganizationID, "the first one is instance-level")
				assert.Equal(t, "root", *event.Actor.UserID)
				assert.Equal(t, "Acme", event.ResourceName)
				if tt.purge != nil {
					assert.Equal(t, "2027-01-25T12:00:00Z", event.Metadata["purge_after"])
				}
			}
		})
	}
}

func acmeWithOwners(ids ...string) *models.AdminOrganization {
	org := &models.AdminOrganization{Organization: models.Organization{ID: "org", Name: "Acme"}}
	for _, id := range ids {
		org.Owners = append(org.Owners, models.AdminOrganizationOwner{UserID: id})
	}
	return org
}

func TestAdminOrganization_AppointMember(t *testing.T) {
	for name, tt := range map[string]struct {
		email  string
		demote bool
		want   map[string]models.OrganizationRole
	}{
		"beside the owners":     {"ben@example.com", false, map[string]models.OrganizationRole{"ann": roleOwner, "ben": roleOwner}},
		"instead of the owners": {"ben@example.com", true, map[string]models.OrganizationRole{"ann": roleAdmin, "ben": roleOwner}},
		"an owner, alone":       {"ann@example.com", true, map[string]models.OrganizationRole{"ann": roleOwner, "ben": roleMember}},
	} {
		t.Run(name, func(t *testing.T) {
			f := newAdminOrgs(t, nil)
			f.members.roles = map[string]models.OrganizationRole{"ann": roleOwner, "ben": roleMember}
			f.repo.EXPECT().Get(mock.Anything, "org").Return(acmeWithOwners("ann"), nil).Twice()

			got, err := f.svc.AppointOwner(context.Background(), "root", "org", " "+tt.email, tt.demote)

			require.NoError(t, err)
			assert.Nil(t, got.Invitation)
			assert.Equal(t, tt.want, f.members.roles)
			last := f.audit.got[len(f.audit.got)-1]
			assert.Equal(t, models.AuditOpAdminOrganizationOwnerAppointed, last.Operation)
			assert.Empty(t, last.OrganizationID)
			assert.Equal(t, map[string]any{
				"owner_email": tt.email, "invited": false, "demoted_current_owners": tt.demote,
			}, last.Metadata)
			for _, event := range f.audit.got[:len(f.audit.got)-1] {
				assert.Equal(t, models.AuditOpOrganizationMemberRoleChanged, event.Operation)
				assert.Equal(t, "org", event.OrganizationID)
				assert.Equal(t, "owner_appointed", event.Metadata["trigger"])
			}
		})
	}
}

func TestAdminOrganization_AppointByInvitation(t *testing.T) {
	// cy has an account without being a member, new has no account.
	for _, email := range []string{"cy@example.com", "new@example.com"} {
		f := newAdminOrgs(t, nil)
		f.repo.EXPECT().Get(mock.Anything, "org").Return(acmeWithOwners(), nil).Twice()
		f.repo.EXPECT().CreateOwnerInvitation(mock.Anything, "org", mock.Anything).RunAndReturn(
			func(_ context.Context, _ string, inv *models.OrganizationInvitation) ([]*models.OrganizationInvitation, error) {
				inv.ID, inv.OrganizationID = "inv", "org"
				return []*models.OrganizationInvitation{{ID: "old", OrganizationID: "org"}}, nil
			}).Once()
		f.email.On("SendOrganizationInvitation", mock.Anything, mock.Anything, "Acme", "Ada", []string(nil)).Return(nil).Once()

		got, err := f.svc.AppointOwner(context.Background(), "root", "org", email, false)

		require.NoError(t, err)
		f.email.AssertExpectations(t)
		assert.Equal(t, roleOwner, got.Invitation.Role)
		assert.NotEmpty(t, got.Invitation.Token)
		var ops []models.AuditOperation
		for _, event := range f.audit.got {
			ops = append(ops, event.Operation)
			assert.NotContains(t, event.Metadata, "token")
		}
		assert.Equal(t, []models.AuditOperation{models.AuditOpOrganizationInviteRevoked,
			models.AuditOpOrganizationInviteSent, models.AuditOpAdminOrganizationOwnerAppointed}, ops)
	}
}

func TestAdminOrganization_AppointRefused(t *testing.T) {
	f := newAdminOrgs(t, []string{"ann@example.com"})
	f.repo.EXPECT().Get(mock.Anything, "org").Return(acmeWithOwners("ann"), nil)
	f.repo.EXPECT().Get(mock.Anything, "gone").Return(nil, repositories.ErrOrganizationNotFound)

	_, err := f.svc.AppointOwner(context.Background(), "root", "org", "new@example.com", true)
	require.ErrorIs(t, err, ErrOwnersNeedSuccessor)
	_, err = f.svc.AppointOwner(context.Background(), "root", "org", "new@example.com", false)
	assert.Equal(t, &InviteesNotAllowedError{Emails: []string{"new@example.com"}}, err)
	_, err = f.svc.AppointOwner(context.Background(), "root", "gone", "ann@example.com", false)
	require.ErrorIs(t, err, repositories.ErrOrganizationNotFound)
	assert.Empty(t, f.audit.got)
}
