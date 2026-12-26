package notifications_test

import (
	"context"
	"errors"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/vibexp/vibexp/internal/models"
	"github.com/vibexp/vibexp/internal/repositories"
	repomocks "github.com/vibexp/vibexp/internal/repositories/mocks"
	"github.com/vibexp/vibexp/internal/services/notifications"
)

func newDigestRunnerWithOrg(
	digestRepo *repomocks.MockNotificationDigestQueueRepository,
	notifRepo *repomocks.MockNotificationRepository,
	userRepo *repomocks.MockUserRepository,
	teamRepo *repomocks.MockTeamRepository,
	orgRepo *repomocks.MockOrganizationRepository,
	prefRepo *repomocks.MockUserPreferencesRepository,
	emailSvc notifications.DigestEmailSender,
) *notifications.DigestRunner {
	return notifications.NewDigestRunner(notifications.DigestRunnerDeps{
		DigestRepo: digestRepo,
		NotifRepo:  notifRepo,
		UserRepo:   userRepo,
		TeamRepo:   teamRepo,
		OrgRepo:    orgRepo,
		PrefRepo:   prefRepo,
		EmailSvc:   emailSvc,
		Renderer:   notifications.NewTemplateRenderer("https://app.example.com", noSiteInfo{}),
		AppMetrics: nil,
		Logger:     slog.New(slog.DiscardHandler),
	})
}

func emailEnabledPrefs() *models.UserPreferences {
	return &models.UserPreferences{
		Preferences: models.Preferences{
			Notifications: models.NotificationPreferences{
				Channels: models.NotificationChannelPreferences{Email: true},
			},
		},
	}
}

// A user in two organizations with multiple teams in the same organization
// receives ONE digest per organization, grouped by team inside each email,
// sent through that organization's sender, with organization-tagged links.
func TestDigestRunner_Run_GroupedByOrganizationThenTeam(t *testing.T) {
	ctx := context.Background()
	now := time.Now().UTC()
	const userID = "user-two-orgs"

	digestRepo := repomocks.NewMockNotificationDigestQueueRepository(t)
	notifRepo := repomocks.NewMockNotificationRepository(t)
	userRepo := repomocks.NewMockUserRepository(t)
	teamRepo := repomocks.NewMockTeamRepository(t)
	orgRepo := repomocks.NewMockOrganizationRepository(t)
	prefRepo := repomocks.NewMockUserPreferencesRepository(t)
	emailSvc := &mockDigestEmailSender{}

	pending := []*models.NotificationDigestQueueRow{
		{ID: "r1", UserID: userID, NotificationID: "n1", ScheduledFor: now.Add(-time.Hour)},
		{ID: "r2", UserID: userID, NotificationID: "n2", ScheduledFor: now.Add(-time.Hour)},
		{ID: "r3", UserID: userID, NotificationID: "n3", ScheduledFor: now.Add(-time.Hour)},
	}
	notifs := []*models.Notification{
		{
			ID: "n1", RecipientUserID: userID, TeamID: "team-eng",
			Title: "Eng post", ActionURL: "https://app.example.com/feed-items/i1",
		},
		{
			ID: "n2", RecipientUserID: userID, TeamID: "team-design",
			Title: "Design post", ActionURL: "https://app.example.com/feed-items/i2",
		},
		{
			ID: "n3", RecipientUserID: userID, TeamID: "team-beta",
			Title: "Beta post", ActionURL: "https://app.example.com/feed-items/i3",
		},
	}

	setupAdvisoryLock(digestRepo, ctx)
	digestRepo.EXPECT().FetchPending(ctx, now).Return(pending, nil)
	userRepo.EXPECT().GetByID(ctx, userID).
		Return(&models.User{ID: userID, Name: "Ada", Email: "ada@example.com"}, nil)
	prefRepo.EXPECT().GetByUserID(ctx, userID).Return(emailEnabledPrefs(), nil)
	notifRepo.EXPECT().GetByIDsForUser(ctx, userID, []string{"n1", "n2", "n3"}).Return(notifs, nil)

	// team-eng and team-design both belong to org-acme; team-beta belongs to org-globex.
	teamRepo.EXPECT().GetByID(ctx, "team-eng").
		Return(&models.Team{ID: "team-eng", OrganizationID: "org-acme", Name: "Engineering"}, nil)
	teamRepo.EXPECT().GetByID(ctx, "team-design").
		Return(&models.Team{ID: "team-design", OrganizationID: "org-acme", Name: "Design"}, nil)
	teamRepo.EXPECT().GetByID(ctx, "team-beta").
		Return(&models.Team{ID: "team-beta", OrganizationID: "org-globex", Name: "Beta"}, nil)

	orgRepo.EXPECT().GetByID(ctx, "org-acme").
		Return(&models.Organization{ID: "org-acme", Name: "Acme Corp", Status: models.OrganizationStatusActive}, nil)
	orgRepo.EXPECT().GetMember(ctx, "org-acme", userID).
		Return(&models.OrganizationMember{OrganizationID: "org-acme", UserID: userID}, nil)

	orgRepo.EXPECT().GetByID(ctx, "org-globex").
		Return(&models.Organization{ID: "org-globex", Name: "Globex", Status: models.OrganizationStatusActive}, nil)
	orgRepo.EXPECT().GetMember(ctx, "org-globex", userID).
		Return(&models.OrganizationMember{OrganizationID: "org-globex", UserID: userID}, nil)

	// org-acme's two teams share ONE digest send and ONE MarkSent call.
	digestRepo.EXPECT().MarkSent(ctx, []string{"r1", "r2"}, now).Return(nil)
	digestRepo.EXPECT().MarkSent(ctx, []string{"r3"}, now).Return(nil)

	runner := newDigestRunnerWithOrg(digestRepo, notifRepo, userRepo, teamRepo, orgRepo, prefRepo, emailSvc)
	require.NoError(t, runner.Run(ctx, now))

	require.Equal(t, 2, emailSvc.calls, "two organizations => exactly two digest emails")

	acme := emailSvc.sendForOrg("org-acme")
	globex := emailSvc.sendForOrg("org-globex")
	require.NotNil(t, acme)
	require.NotNil(t, globex)

	assert.Equal(t, "Your vibexp daily digest - Acme Corp", acme.subject)
	assert.Contains(t, acme.html, "Acme Corp")
	assert.Contains(t, acme.html, "Design")
	assert.Contains(t, acme.html, "Engineering")
	assert.Contains(t, acme.html, "Eng post")
	assert.Contains(t, acme.html, "Design post")
	assert.NotContains(t, acme.html, "Beta post")
	// Design sorts before Engineering alphabetically inside Acme's digest.
	assert.Less(t, strings.Index(acme.html, "Design"), strings.Index(acme.html, "Engineering"))
	assert.Contains(t, acme.html, "https://app.example.com/feed-items/i1?organization=org-acme")
	assert.Contains(t, acme.html, "https://app.example.com/feed-items/i2?organization=org-acme")

	assert.Equal(t, "Your vibexp daily digest - Globex", globex.subject)
	assert.Contains(t, globex.html, "Globex")
	assert.Contains(t, globex.html, "Beta post")
	assert.NotContains(t, globex.html, "Eng post")
	assert.Contains(t, globex.html, "https://app.example.com/feed-items/i3?organization=org-globex")
}

// Notifications from an organization the user has left (or a team moved to an
// organization the user does not belong to) are NOT delivered, and their queue
// rows are drained without affecting the user's remaining active organization.
func TestDigestRunner_Run_SkipsFormerOrganizationMembership(t *testing.T) {
	ctx := context.Background()
	now := time.Now().UTC()
	const userID = "user-left-org"

	digestRepo := repomocks.NewMockNotificationDigestQueueRepository(t)
	notifRepo := repomocks.NewMockNotificationRepository(t)
	userRepo := repomocks.NewMockUserRepository(t)
	teamRepo := repomocks.NewMockTeamRepository(t)
	orgRepo := repomocks.NewMockOrganizationRepository(t)
	prefRepo := repomocks.NewMockUserPreferencesRepository(t)
	emailSvc := &mockDigestEmailSender{}

	pending := []*models.NotificationDigestQueueRow{
		{ID: "r-left", UserID: userID, NotificationID: "n-left", ScheduledFor: now.Add(-time.Hour)},
		{ID: "r-keep", UserID: userID, NotificationID: "n-keep", ScheduledFor: now.Add(-time.Hour)},
	}
	notifs := []*models.Notification{
		{ID: "n-left", RecipientUserID: userID, TeamID: "team-old", Title: "Secret old org post"},
		{ID: "n-keep", RecipientUserID: userID, TeamID: "team-active", Title: "Current org post"},
	}

	setupAdvisoryLock(digestRepo, ctx)
	digestRepo.EXPECT().FetchPending(ctx, now).Return(pending, nil)
	userRepo.EXPECT().GetByID(ctx, userID).
		Return(&models.User{ID: userID, Name: "Ada", Email: "ada@example.com"}, nil)
	prefRepo.EXPECT().GetByUserID(ctx, userID).Return(emailEnabledPrefs(), nil)
	notifRepo.EXPECT().GetByIDsForUser(ctx, userID, []string{"n-left", "n-keep"}).Return(notifs, nil)

	teamRepo.EXPECT().GetByID(ctx, "team-old").
		Return(&models.Team{ID: "team-old", OrganizationID: "org-left", Name: "Old Team"}, nil)
	teamRepo.EXPECT().GetByID(ctx, "team-active").
		Return(&models.Team{ID: "team-active", OrganizationID: "org-keep", Name: "Active Team"}, nil)

	orgRepo.EXPECT().GetByID(ctx, "org-left").
		Return(&models.Organization{ID: "org-left", Name: "Left Org", Status: models.OrganizationStatusActive}, nil)
	orgRepo.EXPECT().GetMember(ctx, "org-left", userID).
		Return(nil, repositories.ErrOrganizationMemberNotFound)

	orgRepo.EXPECT().GetByID(ctx, "org-keep").
		Return(&models.Organization{ID: "org-keep", Name: "Keep Org", Status: models.OrganizationStatusActive}, nil)
	orgRepo.EXPECT().GetMember(ctx, "org-keep", userID).
		Return(&models.OrganizationMember{OrganizationID: "org-keep", UserID: userID}, nil)

	// r-left is drained without emailing; r-keep is emailed and marked sent.
	digestRepo.EXPECT().MarkSent(ctx, []string{"r-left"}, now).Return(nil)
	digestRepo.EXPECT().MarkSent(ctx, []string{"r-keep"}, now).Return(nil)

	runner := newDigestRunnerWithOrg(digestRepo, notifRepo, userRepo, teamRepo, orgRepo, prefRepo, emailSvc)
	require.NoError(t, runner.Run(ctx, now))

	require.Equal(t, 1, emailSvc.calls)
	keep := emailSvc.sendForOrg("org-keep")
	require.NotNil(t, keep)
	assert.Contains(t, keep.html, "Current org post")
	assert.NotContains(t, keep.html, "Secret old org post")
}

// Notifications from a suspended organization are NOT delivered and their rows
// are drained rather than emailed.
func TestDigestRunner_Run_SkipsSuspendedOrganization(t *testing.T) {
	ctx := context.Background()
	now := time.Now().UTC()
	const userID = "user-suspended-org"

	digestRepo := repomocks.NewMockNotificationDigestQueueRepository(t)
	notifRepo := repomocks.NewMockNotificationRepository(t)
	userRepo := repomocks.NewMockUserRepository(t)
	teamRepo := repomocks.NewMockTeamRepository(t)
	orgRepo := repomocks.NewMockOrganizationRepository(t)
	prefRepo := repomocks.NewMockUserPreferencesRepository(t)
	emailSvc := &mockDigestEmailSender{}

	pending := []*models.NotificationDigestQueueRow{
		{ID: "r-susp", UserID: userID, NotificationID: "n-susp", ScheduledFor: now.Add(-time.Hour)},
	}
	notifs := []*models.Notification{
		{ID: "n-susp", RecipientUserID: userID, TeamID: "team-susp", Title: "Suspended post"},
	}

	setupAdvisoryLock(digestRepo, ctx)
	digestRepo.EXPECT().FetchPending(ctx, now).Return(pending, nil)
	userRepo.EXPECT().GetByID(ctx, userID).
		Return(&models.User{ID: userID, Name: "Ada", Email: "ada@example.com"}, nil)
	prefRepo.EXPECT().GetByUserID(ctx, userID).Return(emailEnabledPrefs(), nil)
	notifRepo.EXPECT().GetByIDsForUser(ctx, userID, []string{"n-susp"}).Return(notifs, nil)

	teamRepo.EXPECT().GetByID(ctx, "team-susp").
		Return(&models.Team{ID: "team-susp", OrganizationID: "org-susp", Name: "Susp Team"}, nil)
	orgRepo.EXPECT().GetByID(ctx, "org-susp").
		Return(&models.Organization{ID: "org-susp", Name: "Suspended Org", Status: models.OrganizationStatusSuspended}, nil)

	digestRepo.EXPECT().MarkSent(ctx, []string{"r-susp"}, now).Return(nil)

	runner := newDigestRunnerWithOrg(digestRepo, notifRepo, userRepo, teamRepo, orgRepo, prefRepo, emailSvc)
	require.NoError(t, runner.Run(ctx, now))

	assert.Zero(t, emailSvc.calls, "suspended organization must not receive digest emails")
}

// A transient DB error checking membership leaves the row pending for retry
// rather than sending or draining it.
func TestDigestRunner_Run_TransientMembershipErrorRetries(t *testing.T) {
	ctx := context.Background()
	now := time.Now().UTC()
	const userID = "user-transient"

	digestRepo := repomocks.NewMockNotificationDigestQueueRepository(t)
	notifRepo := repomocks.NewMockNotificationRepository(t)
	userRepo := repomocks.NewMockUserRepository(t)
	teamRepo := repomocks.NewMockTeamRepository(t)
	orgRepo := repomocks.NewMockOrganizationRepository(t)
	prefRepo := repomocks.NewMockUserPreferencesRepository(t)
	emailSvc := &mockDigestEmailSender{}

	pending := []*models.NotificationDigestQueueRow{
		{ID: "r-retry", UserID: userID, NotificationID: "n-retry", ScheduledFor: now.Add(-time.Hour)},
	}
	notifs := []*models.Notification{
		{ID: "n-retry", RecipientUserID: userID, TeamID: "team-a", Title: "Retry me"},
	}

	setupAdvisoryLock(digestRepo, ctx)
	digestRepo.EXPECT().FetchPending(ctx, now).Return(pending, nil)
	userRepo.EXPECT().GetByID(ctx, userID).
		Return(&models.User{ID: userID, Name: "Ada", Email: "ada@example.com"}, nil)
	prefRepo.EXPECT().GetByUserID(ctx, userID).Return(emailEnabledPrefs(), nil)
	notifRepo.EXPECT().GetByIDsForUser(ctx, userID, []string{"n-retry"}).Return(notifs, nil)

	teamRepo.EXPECT().GetByID(ctx, "team-a").
		Return(&models.Team{ID: "team-a", OrganizationID: "org-a", Name: "Alpha"}, nil)
	orgRepo.EXPECT().GetByID(ctx, "org-a").
		Return(&models.Organization{ID: "org-a", Name: "Org A", Status: models.OrganizationStatusActive}, nil)
	orgRepo.EXPECT().GetMember(ctx, "org-a", userID).
		Return(nil, errors.New("connection reset"))

	// MarkSent must NOT be called: row stays pending for the next run.
	runner := newDigestRunnerWithOrg(digestRepo, notifRepo, userRepo, teamRepo, orgRepo, prefRepo, emailSvc)
	require.NoError(t, runner.Run(ctx, now))

	assert.Zero(t, emailSvc.calls)
}
