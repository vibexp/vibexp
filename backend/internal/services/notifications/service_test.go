package notifications_test

import (
	"context"
	"errors"
	"log/slog"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/vibexp/vibexp/internal/contextkeys"
	"github.com/vibexp/vibexp/internal/models"
	"github.com/vibexp/vibexp/internal/repositories"
	repomocks "github.com/vibexp/vibexp/internal/repositories/mocks"
	"github.com/vibexp/vibexp/internal/services/notifications"
)

// mockChannel is a simple test double for notifications.Channel
type mockChannel struct {
	name   notifications.ChannelName
	result notifications.DeliveryResult
	calls  int
}

func (m *mockChannel) Name() notifications.ChannelName { return m.name }
func (m *mockChannel) Deliver(
	_ context.Context,
	_ *notifications.Notification,
	_ *models.User,
	_ *models.NotificationTypePreference,
) notifications.DeliveryResult {
	m.calls++
	return m.result
}

// errorChannel always returns a failure result (non-error, just failed status)
type errorChannel struct {
	name notifications.ChannelName
}

func (e *errorChannel) Name() notifications.ChannelName { return e.name }
func (e *errorChannel) Deliver(
	_ context.Context,
	_ *notifications.Notification,
	_ *models.User,
	_ *models.NotificationTypePreference,
) notifications.DeliveryResult {
	return notifications.DeliveryResult{
		Status: notifications.StatusFailed,
		Reason: "simulated channel failure",
	}
}

func newTestLogger() *slog.Logger {
	return slog.New(slog.DiscardHandler)
}

func makeNotifReq(dedupeKey string) *notifications.SendRequest {
	return &notifications.SendRequest{
		RecipientUserID: "user-123",
		TeamID:          "team-456",
		Type:            "feed.item.created",
		Category:        notifications.CategoryLow,
		Title:           "Test notification",
		Body:            "Test body",
		DedupeKey:       dedupeKey,
	}
}

func TestNotificationService_Send_HappyPath(t *testing.T) {
	ctx := context.Background()

	notifRepo := new(repomocks.MockNotificationRepository)
	deliveryRepo := new(repomocks.MockNotificationDeliveryRepository)
	prefRepo := new(repomocks.MockUserPreferencesRepository)
	userRepo := new(repomocks.MockUserRepository)

	sentResult := notifications.DeliveryResult{Status: notifications.StatusSent}
	ch := &mockChannel{name: notifications.ChannelInApp, result: sentResult}

	svc := notifications.NewNotificationService(
		notifRepo, deliveryRepo, prefRepo, userRepo,
		[]notifications.Channel{ch}, nil, newTestLogger(),
	)

	req := makeNotifReq("test-dedupe-1")

	notifRepo.On("Insert", ctx, mock.MatchedBy(func(n *models.Notification) bool {
		n.ID = "notif-id-1"
		n.CreatedAt = time.Now()
		return n.RecipientUserID == "user-123"
	})).Return(nil)

	testUser := &models.User{ID: "user-123", Email: "user@example.com"}
	userRepo.On("GetByID", ctx, "user-123").Return(testUser, nil)
	prefRepo.On("GetByUserID", ctx, "user-123").Return((*models.UserPreferences)(nil), nil)

	deliveryRepo.On("Insert", ctx, mock.AnythingOfType("*models.NotificationDelivery")).Return(nil)

	err := svc.Send(ctx, req)

	require.NoError(t, err)
	assert.Equal(t, 1, ch.calls, "channel should be called once")
	notifRepo.AssertExpectations(t)
	deliveryRepo.AssertExpectations(t)
}

func TestNotificationService_Send_Dedupe(t *testing.T) {
	ctx := context.Background()

	notifRepo := new(repomocks.MockNotificationRepository)
	deliveryRepo := new(repomocks.MockNotificationDeliveryRepository)
	prefRepo := new(repomocks.MockUserPreferencesRepository)
	userRepo := new(repomocks.MockUserRepository)

	sentResult := notifications.DeliveryResult{Status: notifications.StatusSent}
	ch := &mockChannel{name: notifications.ChannelInApp, result: sentResult}

	svc := notifications.NewNotificationService(
		notifRepo, deliveryRepo, prefRepo, userRepo,
		[]notifications.Channel{ch}, nil, newTestLogger(),
	)

	req := makeNotifReq("dedupe-key-xyz")

	// Insert returns nil but doesn't set ID (simulates ON CONFLICT DO NOTHING)
	notifRepo.On("Insert", ctx, mock.AnythingOfType("*models.Notification")).Return(nil)

	err := svc.Send(ctx, req)

	require.NoError(t, err)
	// Channel should NOT be called when ID is empty (dedupe hit)
	assert.Equal(t, 0, ch.calls, "channel should not be called on dedupe")
	// No delivery record should be inserted
	deliveryRepo.AssertNotCalled(t, "Insert", mock.Anything, mock.Anything)
}

func TestNotificationService_Send_ChannelError_DoesNotFail(t *testing.T) {
	ctx := context.Background()

	notifRepo := new(repomocks.MockNotificationRepository)
	deliveryRepo := new(repomocks.MockNotificationDeliveryRepository)
	prefRepo := new(repomocks.MockUserPreferencesRepository)
	userRepo := new(repomocks.MockUserRepository)

	failCh := &errorChannel{name: notifications.ChannelEmail}

	svc := notifications.NewNotificationService(
		notifRepo, deliveryRepo, prefRepo, userRepo,
		[]notifications.Channel{failCh}, nil, newTestLogger(),
	)

	req := makeNotifReq("key-1")

	notifRepo.On("Insert", ctx, mock.MatchedBy(func(n *models.Notification) bool {
		n.ID = "notif-id-2"
		return true
	})).Return(nil)

	testUser := &models.User{ID: "user-123"}
	userRepo.On("GetByID", ctx, "user-123").Return(testUser, nil)
	prefRepo.On("GetByUserID", ctx, "user-123").Return((*models.UserPreferences)(nil), nil)
	deliveryRepo.On("Insert", ctx, mock.AnythingOfType("*models.NotificationDelivery")).Return(nil)

	err := svc.Send(ctx, req)

	require.NoError(t, err, "Send should not fail when channel delivery fails")
	notifRepo.AssertExpectations(t)
}

func TestNotificationService_Send_InsertError(t *testing.T) {
	ctx := context.Background()

	notifRepo := new(repomocks.MockNotificationRepository)
	deliveryRepo := new(repomocks.MockNotificationDeliveryRepository)
	prefRepo := new(repomocks.MockUserPreferencesRepository)
	userRepo := new(repomocks.MockUserRepository)

	svc := notifications.NewNotificationService(
		notifRepo, deliveryRepo, prefRepo, userRepo,
		nil, nil, newTestLogger(),
	)

	req := makeNotifReq("")

	notifRepo.On("Insert", ctx, mock.AnythingOfType("*models.Notification")).
		Return(errors.New("db error"))

	err := svc.Send(ctx, req)

	assert.Error(t, err)
	assert.Contains(t, err.Error(), "insert notification")
}

func TestNotificationService_GetUnreadCount(t *testing.T) {
	ctx := context.Background()
	notifRepo := new(repomocks.MockNotificationRepository)

	svc := notifications.NewNotificationService(
		notifRepo, nil, nil, nil, nil, nil, newTestLogger(),
	)

	notifRepo.On("GetUnreadCount", ctx, "user-123", (*string)(nil)).Return(5, nil)

	count, err := svc.GetUnreadCount(ctx, "user-123")

	require.NoError(t, err)
	assert.Equal(t, 5, count)
}

func TestNotificationService_MarkRead(t *testing.T) {
	ctx := context.Background()
	notifRepo := new(repomocks.MockNotificationRepository)

	svc := notifications.NewNotificationService(
		notifRepo, nil, nil, nil, nil, nil, newTestLogger(),
	)

	notifRepo.On("MarkRead", ctx, "user-123", "notif-456", (*string)(nil)).Return(nil)

	err := svc.MarkRead(ctx, "user-123", "notif-456")
	require.NoError(t, err)
}

func TestNotificationService_MarkAllRead(t *testing.T) {
	ctx := context.Background()
	notifRepo := new(repomocks.MockNotificationRepository)

	svc := notifications.NewNotificationService(
		notifRepo, nil, nil, nil, nil, nil, newTestLogger(),
	)

	notifRepo.On("MarkAllRead", ctx, "user-123", (*string)(nil)).Return(nil)

	err := svc.MarkAllRead(ctx, "user-123")
	require.NoError(t, err)
}

func TestNotificationService_RunRetentionJob(t *testing.T) {
	ctx := context.Background()
	notifRepo := new(repomocks.MockNotificationRepository)

	svc := notifications.NewNotificationService(
		notifRepo, nil, nil, nil, nil, nil, newTestLogger(),
	)

	notifRepo.On("DeleteOlderThan", ctx, mock.AnythingOfType("time.Time")).Return(int64(42), nil)

	err := svc.RunRetentionJob(ctx)
	require.NoError(t, err)
	notifRepo.AssertExpectations(t)
}

func TestNotificationService_ListForUser(t *testing.T) {
	ctx := context.Background()
	notifRepo := new(repomocks.MockNotificationRepository)

	svc := notifications.NewNotificationService(
		notifRepo, nil, nil, nil, nil, nil, newTestLogger(),
	)

	expectedNotifs := []*models.Notification{
		{
			ID: "n1", RecipientUserID: "user-123", Title: "Test", CreatedAt: time.Now(),
			EntityRef: []byte(`{"entity_type":"team"}`),
		},
	}

	notifRepo.On("ListForUser", ctx, "user-123", mock.AnythingOfType("repositories.NotificationListFilters")).
		Return(expectedNotifs, nil)

	items, err := svc.ListForUser(ctx, "user-123", notifications.ListFilters{Limit: 10})

	require.NoError(t, err)
	assert.Len(t, items, 1)
	assert.Equal(t, "n1", items[0].ID)
	assert.Equal(t, map[string]any{"entity_type": "team"}, items[0].EntityRef)
}

// A credential bound to an organization reaches that one's notifications only.
func TestNotificationService_CredentialOrganization(t *testing.T) {
	organizationID := "org"
	ctx := contextkeys.WithCredentialOrganization(context.Background(), organizationID)
	notifRepo := repomocks.NewMockNotificationRepository(t)
	notifRepo.EXPECT().ListForUser(ctx, "user", repositories.NotificationListFilters{
		OrganizationID: &organizationID, Limit: 10,
	}).Return(nil, nil)
	notifRepo.EXPECT().GetUnreadCount(ctx, "user", &organizationID).Return(0, nil)
	notifRepo.EXPECT().MarkRead(ctx, "user", "id", &organizationID).Return(nil)
	notifRepo.EXPECT().MarkAllRead(ctx, "user", &organizationID).Return(nil)
	svc := notifications.NewNotificationService(notifRepo, nil, nil, nil, nil, nil, nil)

	_, err := svc.ListForUser(ctx, "user", notifications.ListFilters{Limit: 10})
	require.NoError(t, err)
	_, err = svc.GetUnreadCount(ctx, "user")
	require.NoError(t, err)
	require.NoError(t, svc.MarkRead(ctx, "user", "id"))
	require.NoError(t, svc.MarkAllRead(ctx, "user"))
}

func TestNotificationService_Send_OrganizationAccessChecks(t *testing.T) {
	ctx := context.Background()

	t.Run("suppresses delivery when user left the organization", func(t *testing.T) {
		notifRepo := repomocks.NewMockNotificationRepository(t)
		teamRepo := repomocks.NewMockTeamRepository(t)
		orgRepo := repomocks.NewMockOrganizationRepository(t)
		ch := &mockChannel{name: notifications.ChannelEmail, result: notifications.DeliveryResult{Status: notifications.StatusSent}}

		teamRepo.EXPECT().GetByID(ctx, "team-456").
			Return(&models.Team{ID: "team-456", OrganizationID: "org-1"}, nil)
		orgRepo.EXPECT().GetByID(ctx, "org-1").
			Return(&models.Organization{ID: "org-1", Status: models.OrganizationStatusActive}, nil)
		orgRepo.EXPECT().GetMember(ctx, "org-1", "user-123").
			Return(nil, repositories.ErrOrganizationMemberNotFound)

		svc := notifications.NewNotificationService(
			notifRepo, nil, nil, nil, []notifications.Channel{ch}, nil, newTestLogger(),
		).WithOrganizationAccess(teamRepo, orgRepo)

		require.NoError(t, svc.Send(ctx, makeNotifReq("k1")))
		assert.Zero(t, ch.calls, "no channel should be invoked for a former member")
	})

	t.Run("suppresses delivery when organization is suspended", func(t *testing.T) {
		notifRepo := repomocks.NewMockNotificationRepository(t)
		teamRepo := repomocks.NewMockTeamRepository(t)
		orgRepo := repomocks.NewMockOrganizationRepository(t)
		ch := &mockChannel{name: notifications.ChannelEmail, result: notifications.DeliveryResult{Status: notifications.StatusSent}}

		teamRepo.EXPECT().GetByID(ctx, "team-456").
			Return(&models.Team{ID: "team-456", OrganizationID: "org-1"}, nil)
		orgRepo.EXPECT().GetByID(ctx, "org-1").
			Return(&models.Organization{ID: "org-1", Status: models.OrganizationStatusSuspended}, nil)

		svc := notifications.NewNotificationService(
			notifRepo, nil, nil, nil, []notifications.Channel{ch}, nil, newTestLogger(),
		).WithOrganizationAccess(teamRepo, orgRepo)

		require.NoError(t, svc.Send(ctx, makeNotifReq("k2")))
		assert.Zero(t, ch.calls, "no channel should be invoked for a suspended org")
	})

	t.Run("delivers when user is an active member of an active organization", func(t *testing.T) {
		notifRepo := repomocks.NewMockNotificationRepository(t)
		deliveryRepo := repomocks.NewMockNotificationDeliveryRepository(t)
		prefRepo := repomocks.NewMockUserPreferencesRepository(t)
		userRepo := repomocks.NewMockUserRepository(t)
		teamRepo := repomocks.NewMockTeamRepository(t)
		orgRepo := repomocks.NewMockOrganizationRepository(t)
		ch := &mockChannel{name: notifications.ChannelEmail, result: notifications.DeliveryResult{Status: notifications.StatusSent}}

		teamRepo.EXPECT().GetByID(ctx, "team-456").
			Return(&models.Team{ID: "team-456", OrganizationID: "org-1"}, nil)
		orgRepo.EXPECT().GetByID(ctx, "org-1").
			Return(&models.Organization{ID: "org-1", Status: models.OrganizationStatusActive}, nil)
		orgRepo.EXPECT().GetMember(ctx, "org-1", "user-123").
			Return(&models.OrganizationMember{OrganizationID: "org-1", UserID: "user-123"}, nil)
		notifRepo.EXPECT().Insert(ctx, mock.AnythingOfType("*models.Notification")).RunAndReturn(
			func(_ context.Context, n *models.Notification) error {
				n.ID = "notif-ok"
				return nil
			},
		)
		userRepo.EXPECT().GetByID(ctx, "user-123").Return(&models.User{ID: "user-123", Email: "u@example.com"}, nil)
		prefRepo.EXPECT().GetByUserID(ctx, "user-123").Return(nil, nil)
		deliveryRepo.EXPECT().Insert(ctx, mock.AnythingOfType("*models.NotificationDelivery")).Return(nil)

		svc := notifications.NewNotificationService(
			notifRepo, deliveryRepo, prefRepo, userRepo, []notifications.Channel{ch}, nil, newTestLogger(),
		).WithOrganizationAccess(teamRepo, orgRepo)

		require.NoError(t, svc.Send(ctx, makeNotifReq("k3")))
		assert.Equal(t, 1, ch.calls)
	})
}
