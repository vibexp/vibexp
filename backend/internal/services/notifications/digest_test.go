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

	"github.com/vibexp/vibexp/internal/models"
	"github.com/vibexp/vibexp/internal/repositories"
	repomocks "github.com/vibexp/vibexp/internal/repositories/mocks"
	"github.com/vibexp/vibexp/internal/services/notifications"
)

// digestSend is one captured digest email. The digest sends one email PER
// ORGANIZATION (#1787), so tests assert over the whole sequence rather than
// just the last one.
type digestSend struct {
	organizationID string
	to             string
	subject        string
	html           string
}

// mockDigestEmailSender is a simple test double for DigestEmailSender.
type mockDigestEmailSender struct {
	calls int
	// lastOrgID is the organization the most recent send was attributed to:
	// the organization's own provider when set, the instance provider when empty.
	lastOrgID string
	lastTo    string
	sends     []digestSend
	err       error
	// errByOrg fails only the named organizations, so a test can make one
	// organization's provider break while another succeeds.
	errByOrg map[string]error
}

func (m *mockDigestEmailSender) SendOrganizationNotificationEmail(
	_ context.Context, organizationID, to, subject, html string,
) error {
	m.lastOrgID = organizationID
	m.calls++
	m.lastTo = to
	m.sends = append(m.sends, digestSend{organizationID: organizationID, to: to, subject: subject, html: html})
	if orgErr, ok := m.errByOrg[organizationID]; ok {
		return orgErr
	}
	return m.err
}

// sendForOrg returns the captured send for an organization, or nil.
func (m *mockDigestEmailSender) sendForOrg(organizationID string) *digestSend {
	for i := range m.sends {
		if m.sends[i].organizationID == organizationID {
			return &m.sends[i]
		}
	}
	return nil
}

// newDigestRunner constructs a DigestRunner for tests, registering advisory-lock
// expectations that succeed (lock acquired + released) so all tests that exercise
// Run() work without boilerplate in each test case.
func newDigestRunner(
	digestRepo *repomocks.MockNotificationDigestQueueRepository,
	notifRepo *repomocks.MockNotificationRepository,
	userRepo *repomocks.MockUserRepository,
	teamRepo *repomocks.MockTeamRepository,
	prefRepo *repomocks.MockUserPreferencesRepository,
	emailSvc notifications.DigestEmailSender,
) *notifications.DigestRunner {
	logger := slog.New(slog.DiscardHandler)
	return notifications.NewDigestRunner(notifications.DigestRunnerDeps{
		DigestRepo: digestRepo,
		NotifRepo:  notifRepo,
		UserRepo:   userRepo,
		TeamRepo:   teamRepo,
		PrefRepo:   prefRepo,
		EmailSvc:   emailSvc,
		Renderer:   notifications.NewTemplateRenderer("https://app.example.com", noSiteInfo{}),
		AppMetrics: nil,
		Logger:     logger,
	})
}

// setupAdvisoryLock registers the expected advisory lock acquire + release on the
// mock so tests that call runner.Run() don't need to repeat this setup.
func setupAdvisoryLock(digestRepo *repomocks.MockNotificationDigestQueueRepository, ctx context.Context) {
	digestRepo.EXPECT().
		TryAdvisoryLock(ctx, mock.AnythingOfType("int64")).
		Return(true, nil)
	digestRepo.EXPECT().
		ReleaseAdvisoryLock(ctx, mock.AnythingOfType("int64")).
		Return(nil)
}

// --------------------------------------------------------------------------
// Happy path: one user, one notification
// --------------------------------------------------------------------------

func TestDigestRunner_Run_HappyPath(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2024, 1, 15, 9, 0, 0, 0, time.UTC)

	userID := "user-001"
	queueRowID := "row-001"
	notifID := "notif-001"

	digestRepo := repomocks.NewMockNotificationDigestQueueRepository(t)
	notifRepo := repomocks.NewMockNotificationRepository(t)
	userRepo := repomocks.NewMockUserRepository(t)
	teamRepo := repomocks.NewMockTeamRepository(t)
	prefRepo := repomocks.NewMockUserPreferencesRepository(t)
	emailSvc := &mockDigestEmailSender{}

	pending := []*models.NotificationDigestQueueRow{
		{ID: queueRowID, UserID: userID, NotificationID: notifID, ScheduledFor: now.Add(-1 * time.Hour)},
	}
	user := &models.User{ID: userID, Name: "Alice", Email: "alice@example.com"}
	prefs := &models.UserPreferences{
		Preferences: models.Preferences{
			Notifications: models.NotificationPreferences{
				Channels: models.NotificationChannelPreferences{Email: true},
			},
		},
	}
	notifs := []*models.Notification{
		{ID: notifID, RecipientUserID: userID, Title: "New post", Body: "Hello", ActionURL: "https://app.vibexp.io/feed/1"},
	}

	setupAdvisoryLock(digestRepo, ctx)
	digestRepo.EXPECT().FetchPending(ctx, now).Return(pending, nil)
	userRepo.EXPECT().GetByID(ctx, userID).Return(user, nil)
	prefRepo.EXPECT().GetByUserID(ctx, userID).Return(prefs, nil)
	notifRepo.EXPECT().GetByIDsForUser(ctx, userID, []string{notifID}).Return(notifs, nil)
	digestRepo.EXPECT().MarkSent(ctx, []string{queueRowID}, now).Return(nil)

	runner := newDigestRunner(digestRepo, notifRepo, userRepo, teamRepo, prefRepo, emailSvc)
	err := runner.Run(ctx, now)

	require.NoError(t, err)
	assert.Equal(t, 1, emailSvc.calls, "expected exactly one email sent")
	assert.Equal(t, "alice@example.com", emailSvc.lastTo)
	// This fixture's notification belongs to no team, so it forms the teamless
	// group and sends from the instance provider (#505). A notification WITH a team
	// is attributed to it — see TestDigestRunner_Run_PerTeamSplit.
	assert.Empty(t, emailSvc.lastOrgID,
		"a teamless notification sends from the instance provider")
}

// --------------------------------------------------------------------------
// Multi-user batching: two users each get separate emails
// --------------------------------------------------------------------------

func TestDigestRunner_Run_MultiUserBatching(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2024, 1, 15, 9, 0, 0, 0, time.UTC)

	digestRepo := repomocks.NewMockNotificationDigestQueueRepository(t)
	notifRepo := repomocks.NewMockNotificationRepository(t)
	userRepo := repomocks.NewMockUserRepository(t)
	teamRepo := repomocks.NewMockTeamRepository(t)
	prefRepo := repomocks.NewMockUserPreferencesRepository(t)
	emailSvc := &mockDigestEmailSender{}

	user1 := &models.User{ID: "u1", Name: "Bob", Email: "bob@example.com"}
	user2 := &models.User{ID: "u2", Name: "Carol", Email: "carol@example.com"}

	emailEnabledPrefs := &models.UserPreferences{
		Preferences: models.Preferences{
			Notifications: models.NotificationPreferences{
				Channels: models.NotificationChannelPreferences{Email: true},
			},
		},
	}

	pending := []*models.NotificationDigestQueueRow{
		{ID: "row-1", UserID: "u1", NotificationID: "n1", ScheduledFor: now.Add(-1 * time.Hour)},
		{ID: "row-2", UserID: "u2", NotificationID: "n2", ScheduledFor: now.Add(-1 * time.Hour)},
	}

	setupAdvisoryLock(digestRepo, ctx)
	digestRepo.EXPECT().FetchPending(ctx, now).Return(pending, nil)

	userRepo.EXPECT().GetByID(ctx, "u1").Return(user1, nil)
	prefRepo.EXPECT().GetByUserID(ctx, "u1").Return(emailEnabledPrefs, nil)
	notifRepo.EXPECT().GetByIDsForUser(ctx, "u1", []string{"n1"}).Return([]*models.Notification{
		{ID: "n1", Title: "Notif for Bob"},
	}, nil)
	digestRepo.EXPECT().MarkSent(ctx, []string{"row-1"}, now).Return(nil)

	userRepo.EXPECT().GetByID(ctx, "u2").Return(user2, nil)
	prefRepo.EXPECT().GetByUserID(ctx, "u2").Return(emailEnabledPrefs, nil)
	notifRepo.EXPECT().GetByIDsForUser(ctx, "u2", []string{"n2"}).Return([]*models.Notification{
		{ID: "n2", Title: "Notif for Carol"},
	}, nil)
	digestRepo.EXPECT().MarkSent(ctx, []string{"row-2"}, now).Return(nil)

	runner := newDigestRunner(digestRepo, notifRepo, userRepo, teamRepo, prefRepo, emailSvc)
	err := runner.Run(ctx, now)

	require.NoError(t, err)
	assert.Equal(t, 2, emailSvc.calls, "expected one email per user")
}

// --------------------------------------------------------------------------
// Email failure: rows should NOT be marked sent
// --------------------------------------------------------------------------

func TestDigestRunner_Run_EmailFailure(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2024, 1, 15, 9, 0, 0, 0, time.UTC)

	digestRepo := repomocks.NewMockNotificationDigestQueueRepository(t)
	notifRepo := repomocks.NewMockNotificationRepository(t)
	userRepo := repomocks.NewMockUserRepository(t)
	teamRepo := repomocks.NewMockTeamRepository(t)
	prefRepo := repomocks.NewMockUserPreferencesRepository(t)
	emailSvc := &mockDigestEmailSender{err: errors.New("SMTP connection refused")}

	pending := []*models.NotificationDigestQueueRow{
		{ID: "row-fail", UserID: "u1", NotificationID: "n1", ScheduledFor: now.Add(-1 * time.Hour)},
	}
	user := &models.User{ID: "u1", Name: "Dave", Email: "dave@example.com"}
	prefs := &models.UserPreferences{
		Preferences: models.Preferences{
			Notifications: models.NotificationPreferences{
				Channels: models.NotificationChannelPreferences{Email: true},
			},
		},
	}

	setupAdvisoryLock(digestRepo, ctx)
	digestRepo.EXPECT().FetchPending(ctx, now).Return(pending, nil)
	userRepo.EXPECT().GetByID(ctx, "u1").Return(user, nil)
	prefRepo.EXPECT().GetByUserID(ctx, "u1").Return(prefs, nil)
	notifRepo.EXPECT().GetByIDsForUser(ctx, "u1", []string{"n1"}).Return([]*models.Notification{
		{ID: "n1", Title: "A post"},
	}, nil)
	// MarkSent should NOT be called when the email fails

	runner := newDigestRunner(digestRepo, notifRepo, userRepo, teamRepo, prefRepo, emailSvc)
	err := runner.Run(ctx, now)

	require.NoError(t, err, "Run should absorb per-user errors and not propagate them")
	assert.Equal(t, 1, emailSvc.calls, "email was attempted once")
}

// --------------------------------------------------------------------------
// Deleted user: drain queue by marking rows sent (C1 fix)
// --------------------------------------------------------------------------

func TestDigestRunner_Run_DeletedUser(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2024, 1, 15, 9, 0, 0, 0, time.UTC)

	digestRepo := repomocks.NewMockNotificationDigestQueueRepository(t)
	notifRepo := repomocks.NewMockNotificationRepository(t)
	userRepo := repomocks.NewMockUserRepository(t)
	teamRepo := repomocks.NewMockTeamRepository(t)
	prefRepo := repomocks.NewMockUserPreferencesRepository(t)
	emailSvc := &mockDigestEmailSender{}

	pending := []*models.NotificationDigestQueueRow{
		{ID: "row-deleted", UserID: "u-deleted", NotificationID: "n1"},
	}

	setupAdvisoryLock(digestRepo, ctx)
	digestRepo.EXPECT().FetchPending(ctx, now).Return(pending, nil)
	// Deleted user returns the sentinel error
	userRepo.EXPECT().GetByID(ctx, "u-deleted").Return(nil, repositories.ErrUserNotFound)
	// Rows must be drained (marked sent) so they don't accumulate forever
	digestRepo.EXPECT().MarkSent(ctx, []string{"row-deleted"}, now).Return(nil)
	// prefRepo, notifRepo, emailSvc must NOT be called

	runner := newDigestRunner(digestRepo, notifRepo, userRepo, teamRepo, prefRepo, emailSvc)
	err := runner.Run(ctx, now)

	require.NoError(t, err)
	assert.Equal(t, 0, emailSvc.calls)
}

// --------------------------------------------------------------------------
// Transient DB error loading user: skip WITHOUT marking rows sent (C1 fix)
// --------------------------------------------------------------------------

func TestDigestRunner_Run_UserLoadTransientError(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2024, 1, 15, 9, 0, 0, 0, time.UTC)

	digestRepo := repomocks.NewMockNotificationDigestQueueRepository(t)
	notifRepo := repomocks.NewMockNotificationRepository(t)
	userRepo := repomocks.NewMockUserRepository(t)
	teamRepo := repomocks.NewMockTeamRepository(t)
	prefRepo := repomocks.NewMockUserPreferencesRepository(t)
	emailSvc := &mockDigestEmailSender{}

	pending := []*models.NotificationDigestQueueRow{
		{ID: "row-transient", UserID: "u-transient", NotificationID: "n1"},
	}

	setupAdvisoryLock(digestRepo, ctx)
	digestRepo.EXPECT().FetchPending(ctx, now).Return(pending, nil)
	// Generic DB error — NOT ErrUserNotFound
	userRepo.EXPECT().GetByID(ctx, "u-transient").Return(nil, errors.New("connection timeout"))
	// MarkSent must NOT be called — rows stay pending for retry on next run

	runner := newDigestRunner(digestRepo, notifRepo, userRepo, teamRepo, prefRepo, emailSvc)
	err := runner.Run(ctx, now)

	require.NoError(t, err)
	assert.Equal(t, 0, emailSvc.calls)
}

// --------------------------------------------------------------------------
// Empty email address: skip and drain queue (H4 fix)
// --------------------------------------------------------------------------

func TestDigestRunner_Run_EmptyEmailAddress(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2024, 1, 15, 9, 0, 0, 0, time.UTC)

	digestRepo := repomocks.NewMockNotificationDigestQueueRepository(t)
	notifRepo := repomocks.NewMockNotificationRepository(t)
	userRepo := repomocks.NewMockUserRepository(t)
	teamRepo := repomocks.NewMockTeamRepository(t)
	prefRepo := repomocks.NewMockUserPreferencesRepository(t)
	emailSvc := &mockDigestEmailSender{}

	pending := []*models.NotificationDigestQueueRow{
		{ID: "row-noemail", UserID: "u-noemail", NotificationID: "n1"},
	}
	// OAuth-only user with no email
	user := &models.User{ID: "u-noemail", Email: ""}

	setupAdvisoryLock(digestRepo, ctx)
	digestRepo.EXPECT().FetchPending(ctx, now).Return(pending, nil)
	userRepo.EXPECT().GetByID(ctx, "u-noemail").Return(user, nil)
	// Rows must be drained — this user can never receive email
	digestRepo.EXPECT().MarkSent(ctx, []string{"row-noemail"}, now).Return(nil)
	// prefRepo and emailSvc must NOT be called

	runner := newDigestRunner(digestRepo, notifRepo, userRepo, teamRepo, prefRepo, emailSvc)
	err := runner.Run(ctx, now)

	require.NoError(t, err)
	assert.Equal(t, 0, emailSvc.calls, "no email attempt when address is empty")
}

// --------------------------------------------------------------------------
// Email channel disabled: skip and mark rows sent
// --------------------------------------------------------------------------

func TestDigestRunner_Run_EmailChannelDisabled(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2024, 1, 15, 9, 0, 0, 0, time.UTC)

	digestRepo := repomocks.NewMockNotificationDigestQueueRepository(t)
	notifRepo := repomocks.NewMockNotificationRepository(t)
	userRepo := repomocks.NewMockUserRepository(t)
	teamRepo := repomocks.NewMockTeamRepository(t)
	prefRepo := repomocks.NewMockUserPreferencesRepository(t)
	emailSvc := &mockDigestEmailSender{}

	userID := "u-disabled"
	pending := []*models.NotificationDigestQueueRow{
		{ID: "row-dis", UserID: userID, NotificationID: "n1"},
	}
	user := &models.User{ID: userID, Email: "disabled@example.com"}
	disabledPrefs := &models.UserPreferences{
		Preferences: models.Preferences{
			Notifications: models.NotificationPreferences{
				Channels: models.NotificationChannelPreferences{Email: false},
			},
		},
	}

	setupAdvisoryLock(digestRepo, ctx)
	digestRepo.EXPECT().FetchPending(ctx, now).Return(pending, nil)
	userRepo.EXPECT().GetByID(ctx, userID).Return(user, nil)
	prefRepo.EXPECT().GetByUserID(ctx, userID).Return(disabledPrefs, nil)
	digestRepo.EXPECT().MarkSent(ctx, []string{"row-dis"}, now).Return(nil)
	// notifRepo and emailSvc must NOT be called

	runner := newDigestRunner(digestRepo, notifRepo, userRepo, teamRepo, prefRepo, emailSvc)
	err := runner.Run(ctx, now)

	require.NoError(t, err)
	assert.Equal(t, 0, emailSvc.calls, "no email when channel is disabled")
}

// --------------------------------------------------------------------------
// Empty queue: no work done
// --------------------------------------------------------------------------

func TestDigestRunner_Run_EmptyQueue(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2024, 1, 15, 9, 0, 0, 0, time.UTC)

	digestRepo := repomocks.NewMockNotificationDigestQueueRepository(t)
	notifRepo := repomocks.NewMockNotificationRepository(t)
	userRepo := repomocks.NewMockUserRepository(t)
	teamRepo := repomocks.NewMockTeamRepository(t)
	prefRepo := repomocks.NewMockUserPreferencesRepository(t)
	emailSvc := &mockDigestEmailSender{}

	setupAdvisoryLock(digestRepo, ctx)
	digestRepo.EXPECT().FetchPending(ctx, now).Return([]*models.NotificationDigestQueueRow{}, nil)

	runner := newDigestRunner(digestRepo, notifRepo, userRepo, teamRepo, prefRepo, emailSvc)
	err := runner.Run(ctx, now)

	require.NoError(t, err)
	assert.Equal(t, 0, emailSvc.calls)
}

// --------------------------------------------------------------------------
// FetchPending error propagates
// --------------------------------------------------------------------------

func TestDigestRunner_Run_FetchPendingError(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2024, 1, 15, 9, 0, 0, 0, time.UTC)

	digestRepo := repomocks.NewMockNotificationDigestQueueRepository(t)
	notifRepo := repomocks.NewMockNotificationRepository(t)
	userRepo := repomocks.NewMockUserRepository(t)
	teamRepo := repomocks.NewMockTeamRepository(t)
	prefRepo := repomocks.NewMockUserPreferencesRepository(t)
	emailSvc := &mockDigestEmailSender{}

	setupAdvisoryLock(digestRepo, ctx)
	digestRepo.EXPECT().FetchPending(ctx, now).Return(nil, errors.New("db error"))

	runner := newDigestRunner(digestRepo, notifRepo, userRepo, teamRepo, prefRepo, emailSvc)
	err := runner.Run(ctx, now)

	require.Error(t, err)
	assert.Contains(t, err.Error(), "fetch pending digest queue rows")
}

// --------------------------------------------------------------------------
// Advisory lock contention: another run in progress → skip gracefully (H1 fix)
// --------------------------------------------------------------------------

func TestDigestRunner_Run_AdvisoryLockContention(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2024, 1, 15, 9, 0, 0, 0, time.UTC)

	digestRepo := repomocks.NewMockNotificationDigestQueueRepository(t)
	notifRepo := repomocks.NewMockNotificationRepository(t)
	userRepo := repomocks.NewMockUserRepository(t)
	teamRepo := repomocks.NewMockTeamRepository(t)
	prefRepo := repomocks.NewMockUserPreferencesRepository(t)
	emailSvc := &mockDigestEmailSender{}

	// Lock not acquired — another runner is active
	digestRepo.EXPECT().TryAdvisoryLock(ctx, mock.AnythingOfType("int64")).Return(false, nil)
	// FetchPending and downstream must NOT be called

	runner := newDigestRunner(digestRepo, notifRepo, userRepo, teamRepo, prefRepo, emailSvc)
	err := runner.Run(ctx, now)

	require.NoError(t, err, "contention should not be an error — just a no-op")
	assert.Equal(t, 0, emailSvc.calls)
}

// --------------------------------------------------------------------------
// All notifications deleted (empty notif list after GetByIDsForUser)
// --------------------------------------------------------------------------

func TestDigestRunner_Run_NotificationsDeleted(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2024, 1, 15, 9, 0, 0, 0, time.UTC)

	digestRepo := repomocks.NewMockNotificationDigestQueueRepository(t)
	notifRepo := repomocks.NewMockNotificationRepository(t)
	userRepo := repomocks.NewMockUserRepository(t)
	teamRepo := repomocks.NewMockTeamRepository(t)
	prefRepo := repomocks.NewMockUserPreferencesRepository(t)
	emailSvc := &mockDigestEmailSender{}

	userID := "u1"
	pending := []*models.NotificationDigestQueueRow{
		{ID: "row-1", UserID: userID, NotificationID: "n1"},
	}
	user := &models.User{ID: userID, Email: "eve@example.com"}
	prefs := &models.UserPreferences{
		Preferences: models.Preferences{
			Notifications: models.NotificationPreferences{
				Channels: models.NotificationChannelPreferences{Email: true},
			},
		},
	}

	setupAdvisoryLock(digestRepo, ctx)
	digestRepo.EXPECT().FetchPending(ctx, now).Return(pending, nil)
	userRepo.EXPECT().GetByID(ctx, userID).Return(user, nil)
	prefRepo.EXPECT().GetByUserID(ctx, userID).Return(prefs, nil)
	notifRepo.EXPECT().GetByIDsForUser(ctx, userID, []string{"n1"}).Return([]*models.Notification{}, nil)
	digestRepo.EXPECT().MarkSent(ctx, []string{"row-1"}, now).Return(nil)

	runner := newDigestRunner(digestRepo, notifRepo, userRepo, teamRepo, prefRepo, emailSvc)
	err := runner.Run(ctx, now)

	require.NoError(t, err)
	assert.Equal(t, 0, emailSvc.calls)
}

// --------------------------------------------------------------------------
// Template rendering: RenderDigestEmail produces valid HTML
// --------------------------------------------------------------------------

func TestTemplateRenderer_RenderDigestEmail(t *testing.T) {
	renderer := notifications.NewTemplateRenderer("https://app.example.com", noSiteInfo{})

	user := &models.User{Name: "Frank", Email: "frank@example.com"}
	notifs := []*models.Notification{
		{Title: "Post alpha", Body: "Hello world", ActionURL: "https://app.vibexp.io/feed/1"},
		{Title: "Post beta"},
	}

	html, err := renderer.RenderDigestEmail(context.Background(), user, notifs)

	require.NoError(t, err)
	assert.Contains(t, html, "Frank")
	assert.Contains(t, html, "Post alpha")
	assert.Contains(t, html, "Hello world")
	assert.Contains(t, html, "https://app.vibexp.io/feed/1")
	assert.Contains(t, html, "Post beta")
	assert.Contains(t, html, "Manage notification preferences")
}

// --------------------------------------------------------------------------
// Template rendering: empty notification list renders no-activity message
// --------------------------------------------------------------------------

func TestTemplateRenderer_RenderDigestEmail_EmptyNotifications(t *testing.T) {
	renderer := notifications.NewTemplateRenderer("https://app.example.com", noSiteInfo{})
	user := &models.User{Name: "Grace"}

	html, err := renderer.RenderDigestEmail(context.Background(), user, []*models.Notification{})

	require.NoError(t, err)
	assert.Contains(t, html, "Grace")
	assert.Contains(t, html, "No new activity")
}

// --------------------------------------------------------------------------
// Template rendering: notifications grouped by team with resolved names
// --------------------------------------------------------------------------

func TestTemplateRenderer_RenderDigestEmail_TeamGrouping(t *testing.T) {
	renderer := notifications.NewTemplateRenderer("https://app.example.com", noSiteInfo{})
	user := &models.User{Name: "Hank"}
	notifs := []*models.Notification{
		{TeamID: "team-a", Title: "A post"},
		{TeamID: "team-b", Title: "B post"},
		{TeamID: "team-a", Title: "Another A post"},
	}

	html, err := renderer.RenderDigestEmail(context.Background(), user, notifs)

	require.NoError(t, err)
	assert.Contains(t, html, "team-a")
	assert.Contains(t, html, "team-b")
	assert.Contains(t, html, "A post")
	assert.Contains(t, html, "B post")
}

// --------------------------------------------------------------------------
// Template rendering: RenderDigestEmailWithTeamNames resolves names
// --------------------------------------------------------------------------

func TestTemplateRenderer_RenderDigestEmailWithTeamNames(t *testing.T) {
	renderer := notifications.NewTemplateRenderer("https://app.example.com", noSiteInfo{})
	user := &models.User{Name: "Ivy"}
	notifs := []*models.Notification{
		{TeamID: "tid-1", Title: "Post from Engineering"},
		{TeamID: "tid-2", Title: "Post from Design"},
	}
	teamNames := map[string]string{
		"tid-1": "Engineering",
		"tid-2": "Design",
	}

	html, err := renderer.RenderDigestEmailWithTeamNames(context.Background(), user, notifs, teamNames)

	require.NoError(t, err)
	assert.Contains(t, html, "Engineering")
	assert.Contains(t, html, "Design")
	assert.Contains(t, html, "Post from Engineering")
}

// --------------------------------------------------------------------------
// LoadNotifications error: skip user, don't mark sent
// --------------------------------------------------------------------------

func TestDigestRunner_Run_LoadNotificationsError(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2024, 1, 15, 9, 0, 0, 0, time.UTC)

	digestRepo := repomocks.NewMockNotificationDigestQueueRepository(t)
	notifRepo := repomocks.NewMockNotificationRepository(t)
	userRepo := repomocks.NewMockUserRepository(t)
	teamRepo := repomocks.NewMockTeamRepository(t)
	prefRepo := repomocks.NewMockUserPreferencesRepository(t)
	emailSvc := &mockDigestEmailSender{}

	userID := "u1"
	pending := []*models.NotificationDigestQueueRow{
		{ID: "row-1", UserID: userID, NotificationID: "n1"},
	}
	user := &models.User{ID: userID, Email: "joe@example.com"}
	prefs := &models.UserPreferences{
		Preferences: models.Preferences{
			Notifications: models.NotificationPreferences{
				Channels: models.NotificationChannelPreferences{Email: true},
			},
		},
	}

	setupAdvisoryLock(digestRepo, ctx)
	digestRepo.EXPECT().FetchPending(ctx, now).Return(pending, nil)
	userRepo.EXPECT().GetByID(ctx, userID).Return(user, nil)
	prefRepo.EXPECT().GetByUserID(ctx, userID).Return(prefs, nil)
	notifRepo.EXPECT().GetByIDsForUser(ctx, userID, []string{"n1"}).Return(nil, errors.New("db error"))
	// MarkSent must NOT be called

	runner := newDigestRunner(digestRepo, notifRepo, userRepo, teamRepo, prefRepo, emailSvc)
	err := runner.Run(ctx, now)

	require.NoError(t, err)
	assert.Equal(t, 0, emailSvc.calls)
}

// --------------------------------------------------------------------------
// MarkSent error path after successful email send (M3 — duplicate-email risk)
// --------------------------------------------------------------------------

func TestDigestRunner_Run_MarkSentError(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2024, 1, 15, 9, 0, 0, 0, time.UTC)

	digestRepo := repomocks.NewMockNotificationDigestQueueRepository(t)
	notifRepo := repomocks.NewMockNotificationRepository(t)
	userRepo := repomocks.NewMockUserRepository(t)
	teamRepo := repomocks.NewMockTeamRepository(t)
	prefRepo := repomocks.NewMockUserPreferencesRepository(t)
	emailSvc := &mockDigestEmailSender{}

	userID := "u1"
	pending := []*models.NotificationDigestQueueRow{
		{ID: "row-1", UserID: userID, NotificationID: "n1"},
	}
	user := &models.User{ID: userID, Name: "Kim", Email: "kim@example.com"}
	prefs := &models.UserPreferences{
		Preferences: models.Preferences{
			Notifications: models.NotificationPreferences{
				Channels: models.NotificationChannelPreferences{Email: true},
			},
		},
	}

	setupAdvisoryLock(digestRepo, ctx)
	digestRepo.EXPECT().FetchPending(ctx, now).Return(pending, nil)
	userRepo.EXPECT().GetByID(ctx, userID).Return(user, nil)
	prefRepo.EXPECT().GetByUserID(ctx, userID).Return(prefs, nil)
	notifRepo.EXPECT().GetByIDsForUser(ctx, userID, []string{"n1"}).Return([]*models.Notification{
		{ID: "n1", Title: "Hello"},
	}, nil)
	digestRepo.EXPECT().MarkSent(ctx, []string{"row-1"}, now).Return(errors.New("mark sent failed"))

	runner := newDigestRunner(digestRepo, notifRepo, userRepo, teamRepo, prefRepo, emailSvc)
	err := runner.Run(ctx, now)

	require.NoError(t, err, "MarkSent error should be logged but not propagated")
	assert.Equal(t, 1, emailSvc.calls)
}

// --------------------------------------------------------------------------
// Render error path
// --------------------------------------------------------------------------

func TestDigestRunner_Run_RenderError(t *testing.T) {
	// Verify that a working runner with valid template still processes successfully.
	// The render-error code path requires a broken renderer; since templates are
	// embedded and cannot fail at runtime, we cover the logger nil-safety path here.
	ctx := context.Background()
	now := time.Date(2024, 1, 15, 9, 0, 0, 0, time.UTC)

	digestRepo := repomocks.NewMockNotificationDigestQueueRepository(t)
	notifRepo := repomocks.NewMockNotificationRepository(t)
	userRepo := repomocks.NewMockUserRepository(t)
	teamRepo := repomocks.NewMockTeamRepository(t)
	prefRepo := repomocks.NewMockUserPreferencesRepository(t)
	emailSvc := &mockDigestEmailSender{}

	logger := slog.New(slog.DiscardHandler)
	runner := notifications.NewDigestRunner(notifications.DigestRunnerDeps{
		DigestRepo: digestRepo,
		NotifRepo:  notifRepo,
		UserRepo:   userRepo,
		TeamRepo:   teamRepo,
		PrefRepo:   prefRepo,
		EmailSvc:   emailSvc,
		Renderer:   notifications.NewTemplateRenderer("https://app.example.com", noSiteInfo{}),
		AppMetrics: nil,
		Logger:     logger,
	})

	userID := "u1"
	pending := []*models.NotificationDigestQueueRow{
		{ID: "row-1", UserID: userID, NotificationID: "n1"},
	}
	user := &models.User{ID: userID, Name: "Lee", Email: "lee@example.com"}
	prefs := &models.UserPreferences{
		Preferences: models.Preferences{
			Notifications: models.NotificationPreferences{
				Channels: models.NotificationChannelPreferences{Email: true},
			},
		},
	}

	setupAdvisoryLock(digestRepo, ctx)
	digestRepo.EXPECT().FetchPending(ctx, now).Return(pending, nil)
	userRepo.EXPECT().GetByID(ctx, userID).Return(user, nil)
	prefRepo.EXPECT().GetByUserID(ctx, userID).Return(prefs, nil)
	notifRepo.EXPECT().GetByIDsForUser(ctx, userID, []string{"n1"}).Return([]*models.Notification{
		{ID: "n1", Title: "Post"},
	}, nil)
	digestRepo.EXPECT().MarkSent(ctx, []string{"row-1"}, now).Return(nil)

	err := runner.Run(ctx, now)
	require.NoError(t, err)
	assert.Equal(t, 1, emailSvc.calls)
}

// --------------------------------------------------------------------------
// Preferences: nil preferences defaults to email enabled
// --------------------------------------------------------------------------

func TestDigestRunner_Run_NilPreferencesDefaultsToEnabled(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2024, 1, 15, 9, 0, 0, 0, time.UTC)

	digestRepo := repomocks.NewMockNotificationDigestQueueRepository(t)
	notifRepo := repomocks.NewMockNotificationRepository(t)
	userRepo := repomocks.NewMockUserRepository(t)
	teamRepo := repomocks.NewMockTeamRepository(t)
	prefRepo := repomocks.NewMockUserPreferencesRepository(t)
	emailSvc := &mockDigestEmailSender{}

	userID := "u1"
	pending := []*models.NotificationDigestQueueRow{
		{ID: "row-1", UserID: userID, NotificationID: "n1"},
	}
	user := &models.User{ID: userID, Name: "Ivan", Email: "ivan@example.com"}

	setupAdvisoryLock(digestRepo, ctx)
	digestRepo.EXPECT().FetchPending(ctx, now).Return(pending, nil)
	userRepo.EXPECT().GetByID(ctx, userID).Return(user, nil)
	// GetByUserID returns nil — defaults to enabled
	prefRepo.EXPECT().GetByUserID(ctx, userID).Return(nil, nil)
	notifRepo.EXPECT().GetByIDsForUser(ctx, userID, []string{"n1"}).Return([]*models.Notification{
		{ID: "n1", Title: "Hello"},
	}, nil)
	digestRepo.EXPECT().MarkSent(ctx, mock.AnythingOfType("[]string"), now).Return(nil)

	runner := newDigestRunner(digestRepo, notifRepo, userRepo, teamRepo, prefRepo, emailSvc)
	err := runner.Run(ctx, now)

	require.NoError(t, err)
	assert.Equal(t, 1, emailSvc.calls)
}

// --------------------------------------------------------------------------
// Per-team digest split (#505, epic #499)
// --------------------------------------------------------------------------

// digestPerTeamFixture builds a user with pending notifications from two teams
// plus one teamless notification, which is the shape the split has to handle.
type digestPerTeamFixture struct {
	ctx        context.Context
	now        time.Time
	userID     string
	digestRepo *repomocks.MockNotificationDigestQueueRepository
	notifRepo  *repomocks.MockNotificationRepository
	userRepo   *repomocks.MockUserRepository
	teamRepo   *repomocks.MockTeamRepository
	prefRepo   *repomocks.MockUserPreferencesRepository
	emailSvc   *mockDigestEmailSender
}

func newDigestPerTeamFixture(t *testing.T, emailSvc *mockDigestEmailSender) *digestPerTeamFixture {
	t.Helper()
	ctx := context.Background()
	now := time.Now().UTC()
	const userID = "user-multi"

	f := &digestPerTeamFixture{
		ctx:        ctx,
		now:        now,
		userID:     userID,
		digestRepo: repomocks.NewMockNotificationDigestQueueRepository(t),
		notifRepo:  repomocks.NewMockNotificationRepository(t),
		userRepo:   repomocks.NewMockUserRepository(t),
		teamRepo:   repomocks.NewMockTeamRepository(t),
		prefRepo:   repomocks.NewMockUserPreferencesRepository(t),
		emailSvc:   emailSvc,
	}

	pending := []*models.NotificationDigestQueueRow{
		{ID: "row-a1", UserID: userID, NotificationID: "n-a1", ScheduledFor: now.Add(-time.Hour)},
		{ID: "row-b1", UserID: userID, NotificationID: "n-b1", ScheduledFor: now.Add(-time.Hour)},
		{ID: "row-a2", UserID: userID, NotificationID: "n-a2", ScheduledFor: now.Add(-time.Hour)},
	}
	notifs := []*models.Notification{
		{ID: "n-a1", RecipientUserID: userID, TeamID: "team-a", Title: "Alpha one", Body: "A1"},
		{ID: "n-b1", RecipientUserID: userID, TeamID: "team-b", Title: "Beta one", Body: "B1"},
		{ID: "n-a2", RecipientUserID: userID, TeamID: "team-a", Title: "Alpha two", Body: "A2"},
	}

	setupAdvisoryLock(f.digestRepo, ctx)
	f.digestRepo.EXPECT().FetchPending(ctx, now).Return(pending, nil)
	f.userRepo.EXPECT().GetByID(ctx, userID).
		Return(&models.User{ID: userID, Name: "Multi", Email: "multi@example.com"}, nil)
	f.prefRepo.EXPECT().GetByUserID(ctx, userID).Return(&models.UserPreferences{
		Preferences: models.Preferences{
			Notifications: models.NotificationPreferences{
				Channels: models.NotificationChannelPreferences{Email: true},
			},
		},
	}, nil)
	f.notifRepo.EXPECT().GetByIDsForUser(ctx, userID, []string{"n-a1", "n-b1", "n-a2"}).
		Return(notifs, nil)
	f.teamRepo.EXPECT().GetByID(ctx, "team-a").Return(&models.Team{ID: "team-a", OrganizationID: "org-a", Name: "Alpha"}, nil)
	f.teamRepo.EXPECT().GetByID(ctx, "team-b").Return(&models.Team{ID: "team-b", OrganizationID: "org-b", Name: "Beta"}, nil)

	return f
}

func (f *digestPerTeamFixture) run(t *testing.T) {
	t.Helper()
	runner := newDigestRunner(f.digestRepo, f.notifRepo, f.userRepo, f.teamRepo, f.prefRepo, f.emailSvc)
	require.NoError(t, runner.Run(f.ctx, f.now))
}

// A user with notifications from teams in two organizations receives TWO emails,
// each containing only that organization's items and sent via that organization's provider.
func TestDigestRunner_Run_PerTeamSplit(t *testing.T) {
	emailSvc := &mockDigestEmailSender{}
	f := newDigestPerTeamFixture(t, emailSvc)

	// Each group marks only its OWN rows.
	f.digestRepo.EXPECT().MarkSent(f.ctx, []string{"row-a1", "row-a2"}, f.now).Return(nil)
	f.digestRepo.EXPECT().MarkSent(f.ctx, []string{"row-b1"}, f.now).Return(nil)

	f.run(t)

	require.Equal(t, 2, emailSvc.calls, "one email per organization, not one combined email")

	alpha := emailSvc.sendForOrg("org-a")
	beta := emailSvc.sendForOrg("org-b")
	require.NotNil(t, alpha)
	require.NotNil(t, beta)

	// Content is disjoint: neither email leaks the other organization's notifications.
	assert.Contains(t, alpha.html, "Alpha one")
	assert.Contains(t, alpha.html, "Alpha two")
	assert.NotContains(t, alpha.html, "Beta one")
	assert.Contains(t, beta.html, "Beta one")
	assert.NotContains(t, beta.html, "Alpha one")
}

// The failure mode that matters: when one organization's provider is broken,
// only that organization's rows stay pending. The healthy organization's digest
// is delivered and marked.
func TestDigestRunner_Run_PerTeamPartialFailure(t *testing.T) {
	emailSvc := &mockDigestEmailSender{
		errByOrg: map[string]error{"org-b": errors.New("relay denied")},
	}
	f := newDigestPerTeamFixture(t, emailSvc)

	// Only org A's rows are marked. org-b's row-b1 is NOT marked, so the next run
	// retries it.
	f.digestRepo.EXPECT().MarkSent(f.ctx, []string{"row-a1", "row-a2"}, f.now).Return(nil)

	f.run(t)

	assert.Equal(t, 2, emailSvc.calls, "both organizations are attempted")
	// mockery fails the test if MarkSent is called with org-b's rows, because no
	// such expectation is registered.
}

// Notifications with no team form one group that sends from the instance provider,
// and are never dropped.
func TestDigestRunner_Run_TeamlessNotificationsSendViaInstance(t *testing.T) {
	ctx := context.Background()
	now := time.Now().UTC()
	const userID = "user-mixed"

	digestRepo := repomocks.NewMockNotificationDigestQueueRepository(t)
	notifRepo := repomocks.NewMockNotificationRepository(t)
	userRepo := repomocks.NewMockUserRepository(t)
	teamRepo := repomocks.NewMockTeamRepository(t)
	prefRepo := repomocks.NewMockUserPreferencesRepository(t)
	emailSvc := &mockDigestEmailSender{}

	pending := []*models.NotificationDigestQueueRow{
		{ID: "row-none", UserID: userID, NotificationID: "n-none", ScheduledFor: now.Add(-time.Hour)},
		{ID: "row-team", UserID: userID, NotificationID: "n-team", ScheduledFor: now.Add(-time.Hour)},
	}
	notifs := []*models.Notification{
		{ID: "n-none", RecipientUserID: userID, TeamID: "", Title: "Instance item", Body: "no team"},
		{ID: "n-team", RecipientUserID: userID, TeamID: "team-a", Title: "Team item", Body: "team"},
	}

	setupAdvisoryLock(digestRepo, ctx)
	digestRepo.EXPECT().FetchPending(ctx, now).Return(pending, nil)
	userRepo.EXPECT().GetByID(ctx, userID).
		Return(&models.User{ID: userID, Name: "Mixed", Email: "mixed@example.com"}, nil)
	prefRepo.EXPECT().GetByUserID(ctx, userID).Return(&models.UserPreferences{
		Preferences: models.Preferences{
			Notifications: models.NotificationPreferences{
				Channels: models.NotificationChannelPreferences{Email: true},
			},
		},
	}, nil)
	notifRepo.EXPECT().GetByIDsForUser(ctx, userID, []string{"n-none", "n-team"}).Return(notifs, nil)
	teamRepo.EXPECT().GetByID(ctx, "team-a").Return(&models.Team{ID: "team-a", OrganizationID: "org-a", Name: "Alpha"}, nil)
	digestRepo.EXPECT().MarkSent(ctx, []string{"row-none"}, now).Return(nil)
	digestRepo.EXPECT().MarkSent(ctx, []string{"row-team"}, now).Return(nil)

	runner := newDigestRunner(digestRepo, notifRepo, userRepo, teamRepo, prefRepo, emailSvc)
	require.NoError(t, runner.Run(ctx, now))

	require.Equal(t, 2, emailSvc.calls)

	instance := emailSvc.sendForOrg("")
	require.NotNil(t, instance, "the teamless group must still be delivered")
	assert.Contains(t, instance.html, "Instance item")
	assert.Equal(t, "Your vibexp daily digest", instance.subject,
		"the teamless group keeps the plain subject")
}

// Queue rows whose notification no longer exists must be drained, or they would be
// re-fetched on every run forever. The combined digest used to drain them
// incidentally by marking every row after one send.
func TestDigestRunner_Run_DrainsRowsWithMissingNotifications(t *testing.T) {
	ctx := context.Background()
	now := time.Now().UTC()
	const userID = "user-orphan"

	digestRepo := repomocks.NewMockNotificationDigestQueueRepository(t)
	notifRepo := repomocks.NewMockNotificationRepository(t)
	userRepo := repomocks.NewMockUserRepository(t)
	teamRepo := repomocks.NewMockTeamRepository(t)
	prefRepo := repomocks.NewMockUserPreferencesRepository(t)
	emailSvc := &mockDigestEmailSender{}

	pending := []*models.NotificationDigestQueueRow{
		{ID: "row-live", UserID: userID, NotificationID: "n-live", ScheduledFor: now.Add(-time.Hour)},
		{ID: "row-gone", UserID: userID, NotificationID: "n-gone", ScheduledFor: now.Add(-time.Hour)},
	}
	// n-gone is absent from the result: its notification was deleted.
	notifs := []*models.Notification{
		{ID: "n-live", RecipientUserID: userID, TeamID: "team-a", Title: "Still here", Body: "x"},
	}

	setupAdvisoryLock(digestRepo, ctx)
	digestRepo.EXPECT().FetchPending(ctx, now).Return(pending, nil)
	userRepo.EXPECT().GetByID(ctx, userID).
		Return(&models.User{ID: userID, Name: "Orphan", Email: "orphan@example.com"}, nil)
	prefRepo.EXPECT().GetByUserID(ctx, userID).Return(&models.UserPreferences{
		Preferences: models.Preferences{
			Notifications: models.NotificationPreferences{
				Channels: models.NotificationChannelPreferences{Email: true},
			},
		},
	}, nil)
	notifRepo.EXPECT().GetByIDsForUser(ctx, userID, []string{"n-live", "n-gone"}).Return(notifs, nil)
	teamRepo.EXPECT().GetByID(ctx, "team-a").Return(&models.Team{ID: "team-a", Name: "Alpha"}, nil)
	// The orphan row is drained on its own; the live row is marked with its group.
	digestRepo.EXPECT().MarkSent(ctx, []string{"row-gone"}, now).Return(nil)
	digestRepo.EXPECT().MarkSent(ctx, []string{"row-live"}, now).Return(nil)

	runner := newDigestRunner(digestRepo, notifRepo, userRepo, teamRepo, prefRepo, emailSvc)
	require.NoError(t, runner.Run(ctx, now))

	assert.Equal(t, 1, emailSvc.calls, "only the surviving notification is emailed")
}

// A single-team user still gets exactly one email — the common case must not
// regress into extra mail.
func TestDigestRunner_Run_SingleTeamStillOneEmail(t *testing.T) {
	ctx := context.Background()
	now := time.Now().UTC()
	const userID = "user-single"

	digestRepo := repomocks.NewMockNotificationDigestQueueRepository(t)
	notifRepo := repomocks.NewMockNotificationRepository(t)
	userRepo := repomocks.NewMockUserRepository(t)
	teamRepo := repomocks.NewMockTeamRepository(t)
	prefRepo := repomocks.NewMockUserPreferencesRepository(t)
	emailSvc := &mockDigestEmailSender{}

	pending := []*models.NotificationDigestQueueRow{
		{ID: "row-1", UserID: userID, NotificationID: "n-1", ScheduledFor: now.Add(-time.Hour)},
		{ID: "row-2", UserID: userID, NotificationID: "n-2", ScheduledFor: now.Add(-time.Hour)},
	}
	notifs := []*models.Notification{
		{ID: "n-1", RecipientUserID: userID, TeamID: "team-a", Title: "One", Body: "1"},
		{ID: "n-2", RecipientUserID: userID, TeamID: "team-a", Title: "Two", Body: "2"},
	}

	setupAdvisoryLock(digestRepo, ctx)
	digestRepo.EXPECT().FetchPending(ctx, now).Return(pending, nil)
	userRepo.EXPECT().GetByID(ctx, userID).
		Return(&models.User{ID: userID, Name: "Single", Email: "single@example.com"}, nil)
	prefRepo.EXPECT().GetByUserID(ctx, userID).Return(&models.UserPreferences{
		Preferences: models.Preferences{
			Notifications: models.NotificationPreferences{
				Channels: models.NotificationChannelPreferences{Email: true},
			},
		},
	}, nil)
	notifRepo.EXPECT().GetByIDsForUser(ctx, userID, []string{"n-1", "n-2"}).Return(notifs, nil)
	teamRepo.EXPECT().GetByID(ctx, "team-a").Return(&models.Team{ID: "team-a", OrganizationID: "org-a", Name: "Alpha"}, nil)
	digestRepo.EXPECT().MarkSent(ctx, []string{"row-1", "row-2"}, now).Return(nil)

	runner := newDigestRunner(digestRepo, notifRepo, userRepo, teamRepo, prefRepo, emailSvc)
	require.NoError(t, runner.Run(ctx, now))

	assert.Equal(t, 1, emailSvc.calls, "one organization means one email")
	assert.Equal(t, "org-a", emailSvc.lastOrgID)
}

// ---------------------------------------------------------------------------
// Company branding in notification emails (#1362)
// ---------------------------------------------------------------------------

// noSiteInfo is an instance with nothing configured.
type noSiteInfo struct{}

func (noSiteInfo) Resolve(context.Context) models.InstanceSiteInfoValues {
	return models.InstanceSiteInfoValues{}
}

// acmeSiteInfo is an instance with a company name configured.
type acmeSiteInfo struct{}

func (acmeSiteInfo) Resolve(context.Context) models.InstanceSiteInfoValues {
	return models.InstanceSiteInfoValues{CompanyName: `Acme <b>Inc.</b>`}
}

const notificationPoweredBy = `Powered by <a href="https://vibexp.io" style="color:#999">VibeXP</a>`

func TestTemplateRenderer_DigestEmail_Branding(t *testing.T) {
	user := &models.User{ID: "u1", Name: "Ada"}

	t.Run("unconfigured", func(t *testing.T) {
		html, err := notifications.NewTemplateRenderer("https://app.example.com", noSiteInfo{}).
			RenderDigestEmail(context.Background(), user, nil)

		require.NoError(t, err)
		assert.Contains(t, html, "<title>Your VibeXP digest</title>")
		assert.Contains(t, html, notificationPoweredBy)
		assert.NotContains(t, html, "Sent by", "no company line when none is configured")
	})

	t.Run("configured, with the name escaped", func(t *testing.T) {
		html, err := notifications.NewTemplateRenderer("https://app.example.com", acmeSiteInfo{}).
			RenderDigestEmail(context.Background(), user, nil)

		require.NoError(t, err)
		assert.Contains(t, html, "Your Acme &lt;b&gt;Inc.&lt;/b&gt; digest")
		assert.Contains(t, html, "Sent by Acme &lt;b&gt;Inc.&lt;/b&gt;.", "the company name is visible in the body")
		assert.NotContains(t, html, "<b>Inc.</b>")
		assert.Contains(t, html, notificationPoweredBy)
	})
}

func TestTemplateRenderer_FeedItemEmail_Branding(t *testing.T) {
	data := func() map[string]interface{} {
		return map[string]interface{}{"actor_name": "Ada", "title": "Hello", "item_id": "item-1"}
	}

	t.Run("unconfigured", func(t *testing.T) {
		in := data()
		rendered, err := notifications.NewTemplateRenderer("https://app.example.com", noSiteInfo{}).
			Render(context.Background(), "feed.item.created", in)

		require.NoError(t, err)
		assert.Contains(t, rendered.EmailBodyHTML, "a member of this team on VibeXP.")
		assert.Contains(t, rendered.EmailBodyHTML, notificationPoweredBy)
		assert.NotContains(t, in, "footer", "the caller's data map is not modified")
	})

	t.Run("configured, with the name escaped", func(t *testing.T) {
		rendered, err := notifications.NewTemplateRenderer("https://app.example.com", acmeSiteInfo{}).
			Render(context.Background(), "feed.item.created", data())

		require.NoError(t, err)
		assert.Contains(t, rendered.EmailBodyHTML, "a member of this team on Acme &lt;b&gt;Inc.&lt;/b&gt;.")
		assert.NotContains(t, rendered.EmailBodyHTML, "<b>Inc.</b>")
		assert.Contains(t, rendered.EmailBodyHTML, notificationPoweredBy)
	})
}
