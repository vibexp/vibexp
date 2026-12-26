package services

import (
	"context"
	"errors"
	"log/slog"
	"slices"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/vibexp/vibexp/internal/logging/logtest"
	"github.com/vibexp/vibexp/internal/models"
	"github.com/vibexp/vibexp/internal/repositories"
	"github.com/vibexp/vibexp/internal/repositories/mocks"
)

type adminOrgs struct {
	repo *mocks.MockAdminOrganizationRepository
	// members are those of the organization "org".
	members *orgMembers
	email   *MockEmailService
	audit   *auditEvents
	logs    *logtest.Recorder
	svc     *AdminOrganizationService
}

func newAdminOrgs(t *testing.T, allowed []string) *adminOrgs {
	t.Helper()
	logger, logs := logtest.New()
	f := &adminOrgs{
		repo: mocks.NewMockAdminOrganizationRepository(t), email: &MockEmailService{}, audit: &auditEvents{}, logs: logs,
	}
	users := mocks.NewMockUserRepository(t)
	users.EXPECT().GetByID(mock.Anything, "root").Return(&models.User{Name: "Ada"}, nil).Maybe()
	for _, id := range []string{"ann", "ben", "cy"} {
		users.EXPECT().GetByEmail(mock.Anything, id+"@example.com").Return(&models.User{ID: id}, nil).Maybe()
	}
	users.EXPECT().GetByEmail(mock.Anything, mock.Anything).Return(nil, repositories.ErrUserNotFound).Maybe()
	f.members = newOrgMembers(t, map[string]models.OrganizationRole{})
	f.svc = NewAdminOrganizationService(AdminOrganizationServiceDeps{
		Organizations: f.repo, Members: f.members.repo, Users: users, Email: f.email,
		Allowlist: newStaticAllowlistResolver(logger, allowed), Audit: f.audit, Logger: logger,
	})
	return f
}

func acmeRequest() AdminOrganizationCreateRequest {
	return AdminOrganizationCreateRequest{Name: "Acme", Slug: "acme", OwnerEmail: " Owner@Example.com"}
}

func TestAdminOrganization_Create(t *testing.T) {
	for name, sendErr := range map[string]error{"email sent": nil, "email failed": errors.New("smtp down")} {
		t.Run(name, func(t *testing.T) {
			f := newAdminOrgs(t, nil)
			f.repo.EXPECT().Create(mock.Anything, mock.Anything, mock.Anything).RunAndReturn(
				func(_ context.Context, org *models.Organization, inv *models.OrganizationInvitation) error {
					org.ID, inv.ID, inv.OrganizationID = "org", "inv", "org"
					return nil
				}).Once()
			f.email.On("SendOrganizationInvitation", mock.Anything, mock.Anything, "Acme", "Ada", []string(nil)).
				Return(sendErr).Once()

			got, err := f.svc.Create(context.Background(), "root", acmeRequest())

			require.NoError(t, err)
			f.email.AssertExpectations(t)
			assert.Equal(t, "acme", got.Organization.Slug)
			assert.Equal(t, "root", *got.Organization.CreatedBy)
			assert.Equal(t, "owner@example.com", got.Invitation.InviteeEmail)
			assert.Equal(t, roleOwner, got.Invitation.Role)
			assert.Equal(t, []models.AdminOrganizationPendingOwner{
				{Email: "owner@example.com", ExpiresAt: got.Invitation.ExpiresAt},
			}, got.Organization.PendingOwnerInvitations)
			assert.NotEmpty(t, got.Invitation.Token, "the link can be passed on, also when the email failed")
			assert.WithinDuration(t, time.Now().Add(7*24*time.Hour), got.Invitation.ExpiresAt, time.Minute)
			failures := slices.DeleteFunc(f.logs.AllEntries(), func(e *logtest.Entry) bool { return e.Level != slog.LevelError })
			assert.Equal(t, sendErr != nil, len(failures) == 1, "a failure is logged")

			require.Len(t, f.audit.got, 2)
			created, invited := f.audit.got[0], f.audit.got[1]
			assert.Equal(t, models.AuditOpAdminOrganizationCreated, created.Operation)
			assert.Empty(t, created.OrganizationID, "an instance-level event")
			assert.Equal(t, "org", created.ResourceID)
			assert.Equal(t, "root", *created.Actor.UserID)
			assert.Equal(t, map[string]any{"slug": "acme", "owner_email": "owner@example.com"}, created.Metadata)
			assert.Equal(t, models.AuditOpOrganizationInviteSent, invited.Operation)
			assert.Equal(t, "org", invited.OrganizationID)
			for _, event := range f.audit.got {
				assert.NotContains(t, event.Metadata, "token")
			}
		})
	}
}

func TestAdminOrganization_CreateRefused(t *testing.T) {
	t.Run("an address off the allowlist", func(t *testing.T) {
		f := newAdminOrgs(t, []string{"elsewhere.com"})
		_, err := f.svc.Create(context.Background(), "root", acmeRequest())
		var notAllowed *InviteesNotAllowedError
		require.ErrorAs(t, err, &notAllowed)
		assert.Empty(t, f.audit.got)
	})
	t.Run("a taken slug", func(t *testing.T) {
		f := newAdminOrgs(t, nil)
		f.repo.EXPECT().Create(mock.Anything, mock.Anything, mock.Anything).
			Return(repositories.ErrOrganizationSlugTaken).Once()
		_, err := f.svc.Create(context.Background(), "root", acmeRequest())
		require.ErrorIs(t, err, repositories.ErrOrganizationSlugTaken)
		assert.Empty(t, f.audit.got)
	})
}

func TestAdminOrganization_ListClampsThePage(t *testing.T) {
	f := newAdminOrgs(t, nil)
	f.repo.EXPECT().List(mock.Anything, 100, 200).Return([]models.AdminOrganization{}, 201, nil).Once()

	got, err := f.svc.List(context.Background(), 3, 5000)

	require.NoError(t, err)
	assert.Equal(t, models.AdminOrganizationList{
		Organizations: []models.AdminOrganization{}, TotalCount: 201, Page: 3, PerPage: 100,
	}, got)
}

func TestAdminOrganization_Rename(t *testing.T) {
	f := newAdminOrgs(t, nil)
	f.repo.EXPECT().Rename(mock.Anything, "org", "New").Return("Old", nil).Once()
	f.repo.EXPECT().Rename(mock.Anything, "org", "New").Return("New", nil).Once()
	f.repo.EXPECT().Rename(mock.Anything, "unknown", "New").Return("", repositories.ErrOrganizationNotFound).Once()
	f.repo.EXPECT().Get(mock.Anything, "org").Return(&models.AdminOrganization{}, nil).Twice()

	for range 2 {
		_, err := f.svc.Rename(context.Background(), "root", "org", "New")
		require.NoError(t, err)
	}
	_, err := f.svc.Rename(context.Background(), "root", "unknown", "New")
	require.ErrorIs(t, err, repositories.ErrOrganizationNotFound)

	event := f.audit.only(t)
	assert.Equal(t, models.AuditOpAdminOrganizationUpdated, event.Operation)
	assert.Empty(t, event.OrganizationID)
	assert.Equal(t, map[string]any{"name": map[string]any{"old": "Old", "new": "New"}}, event.Metadata)
}
