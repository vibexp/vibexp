package notifications

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sort"
	"time"

	"github.com/vibexp/vibexp/internal/models"
	"github.com/vibexp/vibexp/internal/observability/metrics"
	"github.com/vibexp/vibexp/internal/repositories"
)

// digestEmailSubject is the base subject line for daily digest emails, and the
// complete subject for the teamless (instance-level) group. An organization's
// digest appends its organization name (see digestSubjectForOrganization) so a
// user receiving digests from several organizations can tell them apart.
const digestEmailSubject = "Your vibexp daily digest"

// DigestEmailSender is a narrow interface for sending digest notification emails.
// services.EmailService satisfies this interface.
type DigestEmailSender interface {
	SendOrganizationNotificationEmail(ctx context.Context, organizationID, to, subject, htmlBody string) error
}

// DigestRunner flushes the notification_digest_queue by grouping pending rows
// by user and then by organization (with teams grouped inside each digest),
// rendering one summary email per organization, sending it through that
// organization's email provider, and marking the rows sent. It is invoked via
// HTTP POST /internal/jobs/notifications/digest, protected by Cloud Scheduler +
// OIDC (same pattern as the retention job).
type DigestRunner struct {
	digestRepo repositories.NotificationDigestQueueRepository
	notifRepo  repositories.NotificationRepository
	userRepo   repositories.UserRepository
	teamRepo   repositories.TeamRepository
	orgRepo    repositories.OrganizationRepository
	prefRepo   repositories.UserPreferencesRepository
	emailSvc   DigestEmailSender
	renderer   *TemplateRenderer
	appMetrics *metrics.Metrics
	logger     *slog.Logger
}

// DigestRunnerDeps groups the dependencies injected into DigestRunner.
type DigestRunnerDeps struct {
	DigestRepo repositories.NotificationDigestQueueRepository
	NotifRepo  repositories.NotificationRepository
	UserRepo   repositories.UserRepository
	TeamRepo   repositories.TeamRepository
	OrgRepo    repositories.OrganizationRepository
	PrefRepo   repositories.UserPreferencesRepository
	EmailSvc   DigestEmailSender
	Renderer   *TemplateRenderer
	AppMetrics *metrics.Metrics
	Logger     *slog.Logger
}

// NewDigestRunner creates a new DigestRunner.
func NewDigestRunner(deps DigestRunnerDeps) *DigestRunner {
	return &DigestRunner{
		digestRepo: deps.DigestRepo,
		notifRepo:  deps.NotifRepo,
		userRepo:   deps.UserRepo,
		teamRepo:   deps.TeamRepo,
		orgRepo:    deps.OrgRepo,
		prefRepo:   deps.PrefRepo,
		emailSvc:   deps.EmailSvc,
		renderer:   deps.Renderer,
		appMetrics: deps.AppMetrics,
		logger:     deps.Logger,
	}
}

// digestAdvisoryLockKey is the PostgreSQL advisory lock key for the digest runner.
// Only one Run invocation may proceed at a time, preventing concurrent schedulers from
// double-sending emails. The value must remain stable across application versions.
const digestAdvisoryLockKey int64 = 7_481_293_001

// Run processes all pending digest queue rows whose scheduled_for < now.
// Each user gets at most one email per organization (plus one for any teamless
// notifications), containing all their pending notifications for that
// organization grouped by team. An advisory lock is held for the duration of
// the run to prevent concurrent executions.
func (d *DigestRunner) Run(ctx context.Context, now time.Time) error {
	start := time.Now()

	// Acquire a Postgres advisory lock to ensure only one digest run executes at a time.
	// pg_try_advisory_lock is non-blocking: if the lock is held by another session the
	// function returns false immediately rather than waiting.
	locked, err := d.digestRepo.TryAdvisoryLock(ctx, digestAdvisoryLockKey)
	if err != nil {
		return fmt.Errorf("acquire digest advisory lock: %w", err)
	}
	if !locked {
		d.logger.Info("digest: another run is in progress, skipping")
		return nil
	}
	defer func() {
		if releaseErr := d.digestRepo.ReleaseAdvisoryLock(ctx, digestAdvisoryLockKey); releaseErr != nil {
			d.logger.With("error", releaseErr.Error()).Warn("digest: failed to release advisory lock")
		}
	}()

	pending, err := d.digestRepo.FetchPending(ctx, now)
	if err != nil {
		return fmt.Errorf("fetch pending digest queue rows: %w", err)
	}

	d.appMetrics.RecordDigestQueueDepth(ctx, len(pending))

	if len(pending) == 0 {
		d.appMetrics.RecordDigestRunnerDuration(ctx, time.Since(start))
		return nil
	}

	byUser := groupQueueRowsByUser(pending)
	// Sort user IDs for deterministic processing order, matching the ORDER BY user_id
	// used in FetchPending and making test behaviour predictable.
	userIDs := make([]string, 0, len(byUser))
	for uid := range byUser {
		userIDs = append(userIDs, uid)
	}
	sort.Strings(userIDs)
	for _, userID := range userIDs {
		d.processUserDigest(ctx, userID, byUser[userID], now)
	}

	d.appMetrics.RecordDigestRunnerDuration(ctx, time.Since(start))
	return nil
}

// processUserDigest handles digest delivery for a single user.
// Any error is logged but does not abort other users.
//
// Retry semantics: rows are only marked sent after a successful email send or an
// explicit skip (channel disabled, empty email, empty notification list, deleted
// team/org, suspended org, or removed org membership). If an error occurs (DB
// transient, SMTP failure) rows remain pending so the next run retries them.
// Template wording is deliberately neutral ("recent activity") to avoid implying
// a specific time window, since retries may include older items.
func (d *DigestRunner) processUserDigest(
	ctx context.Context,
	userID string,
	items []*models.NotificationDigestQueueRow,
	now time.Time,
) {
	user, err := d.userRepo.GetByID(ctx, userID)
	if err != nil {
		if errors.Is(err, repositories.ErrUserNotFound) {
			// User was deleted — drain the queue so rows don't accumulate forever.
			d.logger.With("user_id", userID).Info("digest: user not found, marking rows sent to drain queue")
			d.markSent(ctx, rowIDs(items), now)
		} else {
			// Transient DB error — skip without marking sent so next run retries.
			d.logger.With(
				"user_id", userID,
				"error", err.Error(),
			).Warn("digest: transient error loading user, will retry next run")
		}
		return
	}

	// Guard against legacy or OAuth-only users with no email address.
	// Mark rows sent to drain the queue; they will never be deliverable.
	if user.Email == "" {
		d.logger.With("user_id", userID).Info("digest: user has no email address, skipping and draining queue")
		d.markSent(ctx, rowIDs(items), now)
		d.appMetrics.RecordDigestEmailSent(ctx, "skipped")
		return
	}

	if !d.emailChannelEnabled(ctx, userID) {
		d.markSent(ctx, rowIDs(items), now)
		d.appMetrics.RecordDigestEmailSent(ctx, "skipped")
		return
	}

	notifs, ok := d.loadNotifications(ctx, userID, items)
	if !ok {
		return
	}

	if len(notifs) == 0 {
		d.markSent(ctx, rowIDs(items), now)
		return
	}

	d.sendDigestEmail(ctx, user, items, notifs, now)
}

// loadNotifications fetches notification details for the given queue rows.
// Returns (notifications, true) on success; (nil, false) on error (already logged).
// On error rows remain pending — the next run will retry them along with new ones.
// Template wording intentionally avoids "since your last digest" to stay accurate on retries.
func (d *DigestRunner) loadNotifications(
	ctx context.Context,
	userID string,
	items []*models.NotificationDigestQueueRow,
) ([]*models.Notification, bool) {
	notifs, err := d.notifRepo.GetByIDsForUser(ctx, userID, notificationIDs(items))
	if err != nil {
		d.logger.With(
			"user_id", userID,
			"error", err.Error(),
		).Error("digest: failed to load notifications for user")
		return nil, false
	}
	return notifs, true
}

// digestRowDisposition describes what to do with a team or organization's rows
// after resolving team/organization state and membership.
type digestRowDisposition int

const (
	digestDispositionSend digestRowDisposition = iota
	digestDispositionDrain
	digestDispositionRetry
)

type resolvedDigestTeam struct {
	organizationID string
	name           string
	disposition    digestRowDisposition
}

type resolvedDigestOrg struct {
	name        string
	disposition digestRowDisposition
}

// digestOrganizationGroup is one organization's slice of a user's pending
// digest: the queue rows and the notifications they point at, which all belong
// to teams of the same organization (or have no team when organizationID == "").
type digestOrganizationGroup struct {
	// organizationID is empty for notifications that belong to no team; that
	// group sends from the instance provider.
	organizationID   string
	organizationName string
	rows             []*models.NotificationDigestQueueRow
	notifs           []*models.Notification
	teamNames        map[string]string
}

// sendDigestEmail sends ONE EMAIL PER ORGANIZATION, with notifications grouped
// by team inside each email and delivered via that organization's email provider.
//
// Each group renders, sends and marks its OWN rows, so an organization whose
// provider is broken leaves only its own rows pending for the next run. Rows
// belonging to deleted notifications/teams, suspended organizations, or
// organizations the user has left are drained without sending.
func (d *DigestRunner) sendDigestEmail(
	ctx context.Context,
	user *models.User,
	items []*models.NotificationDigestQueueRow,
	notifs []*models.Notification,
	now time.Time,
) {
	groups, drainRows := d.groupDigestByOrganization(ctx, user.ID, items, notifs)

	// Drain rows whose notification/team/org is gone, suspended, or no longer
	// accessible to the user so they are not re-fetched on every run forever.
	if len(drainRows) > 0 {
		d.logger.With(
			"user_id", user.ID,
			"row_count", len(drainRows),
		).Info("digest: draining inaccessible or orphaned queue rows")
		d.markSent(ctx, rowIDs(drainRows), now)
	}

	for _, group := range groups {
		d.sendOrganizationDigestEmail(ctx, user, group, now)
	}
}

// sendOrganizationDigestEmail renders and sends one organization's digest, then
// marks that organization's rows sent.
//
// If MarkSent fails after a successful send, a warning is logged so ops can detect
// potential duplicate-email risk on the next run.
func (d *DigestRunner) sendOrganizationDigestEmail(
	ctx context.Context,
	user *models.User,
	group digestOrganizationGroup,
	now time.Time,
) {
	// Sort notifications by team display name (then team ID) stably so each team
	// forms one contiguous section in deterministic order while preserving
	// chronological order within each team.
	sortedNotifs := make([]*models.Notification, len(group.notifs))
	copy(sortedNotifs, group.notifs)
	sort.SliceStable(sortedNotifs, func(i, j int) bool {
		ni, nj := group.teamNames[sortedNotifs[i].TeamID], group.teamNames[sortedNotifs[j].TeamID]
		if ni != nj {
			return ni < nj
		}
		return sortedNotifs[i].TeamID < sortedNotifs[j].TeamID
	})

	htmlBody, err := d.renderer.RenderOrganizationDigestEmail(
		ctx, user, group.organizationID, group.organizationName, sortedNotifs, group.teamNames,
	)
	if err != nil {
		d.logger.With(
			"user_id", user.ID,
			"organization_id", group.organizationID,
			"error", err.Error(),
		).Error("digest: failed to render digest email")
		d.appMetrics.RecordDigestEmailSent(ctx, "failed")
		return
	}

	// Empty organizationID (teamless group) sends from the instance provider.
	if sendErr := d.emailSvc.SendOrganizationNotificationEmail(
		ctx, group.organizationID, user.Email,
		digestSubjectForOrganization(group.organizationName), htmlBody,
	); sendErr != nil {
		d.logger.With(
			"user_id", user.ID,
			"organization_id", group.organizationID,
			"error", sendErr.Error(),
		).Warn("digest: send failed")
		d.appMetrics.RecordDigestEmailSent(ctx, "failed")
		return
	}

	// Email sent successfully — mark THIS GROUP's rows sent. Marking only the
	// group's own rows keeps one organization's failure from suppressing another
	// organization's retry (or marking rows whose email never went out).
	if markErr := d.digestRepo.MarkSent(ctx, rowIDs(group.rows), now); markErr != nil {
		d.logger.With(
			"user_id", user.ID,
			"organization_id", group.organizationID,
			"row_count", len(group.rows),
			"error", markErr.Error(),
		).Warn("digest: email sent but failed to mark rows sent — duplicate email risk on next run")
		d.appMetrics.RecordDigestEmailSent(ctx, "sent")
		return
	}

	d.appMetrics.RecordDigestEmailSent(ctx, "sent")
}

// digestSubjectForOrganization names the organization in the subject so a user
// receiving digests from several organizations can tell them apart. The
// teamless (instance-level) group keeps the plain subject.
//
// The separator is deliberately ASCII so an ASCII organization name does not
// require MIME encoded-word handling.
func digestSubjectForOrganization(orgName string) string {
	if orgName == "" {
		return digestEmailSubject
	}
	return digestEmailSubject + " - " + orgName
}

// groupDigestByOrganization buckets a user's queue rows by the organization of
// each notification's team (with "" for teamless notifications), returning the
// groups in deterministic order (sorted by organization ID, so the teamless
// group comes first) plus any rows that should be drained without sending.
//
// Rows whose team or organization hits a transient lookup error are omitted
// from both groups and drainRows so the next digest run retries them.
func (d *DigestRunner) groupDigestByOrganization(
	ctx context.Context,
	userID string,
	items []*models.NotificationDigestQueueRow,
	notifs []*models.Notification,
) (groups []digestOrganizationGroup, drainRows []*models.NotificationDigestQueueRow) {
	byID := make(map[string]*models.Notification, len(notifs))
	for _, n := range notifs {
		byID[n.ID] = n
	}

	teams := make(map[string]resolvedDigestTeam)
	orgs := make(map[string]resolvedDigestOrg)

	rowsByOrg := make(map[string][]*models.NotificationDigestQueueRow)
	notifsByOrg := make(map[string][]*models.Notification)
	teamNamesByOrg := make(map[string]map[string]string)

	for _, row := range items {
		notif, ok := byID[row.NotificationID]
		if !ok {
			drainRows = append(drainRows, row)
			continue
		}

		orgID, teamName, disposition := d.resolveNotificationDestination(ctx, userID, notif.TeamID, teams, orgs)
		switch disposition {
		case digestDispositionDrain:
			drainRows = append(drainRows, row)
		case digestDispositionRetry:
		case digestDispositionSend:
			rowsByOrg[orgID] = append(rowsByOrg[orgID], row)
			notifsByOrg[orgID] = append(notifsByOrg[orgID], notif)
			if notif.TeamID != "" {
				if teamNamesByOrg[orgID] == nil {
					teamNamesByOrg[orgID] = make(map[string]string)
				}
				teamNamesByOrg[orgID][notif.TeamID] = teamName
			}
		}
	}

	return buildOrderedOrgGroups(rowsByOrg, notifsByOrg, teamNamesByOrg, orgs), drainRows
}

func buildOrderedOrgGroups(
	rowsByOrg map[string][]*models.NotificationDigestQueueRow,
	notifsByOrg map[string][]*models.Notification,
	teamNamesByOrg map[string]map[string]string,
	orgs map[string]resolvedDigestOrg,
) []digestOrganizationGroup {
	orgIDs := make([]string, 0, len(rowsByOrg))
	for orgID := range rowsByOrg {
		orgIDs = append(orgIDs, orgID)
	}
	sort.Strings(orgIDs)

	groups := make([]digestOrganizationGroup, 0, len(orgIDs))
	for _, orgID := range orgIDs {
		groups = append(groups, digestOrganizationGroup{
			organizationID:   orgID,
			organizationName: orgs[orgID].name,
			rows:             rowsByOrg[orgID],
			notifs:           notifsByOrg[orgID],
			teamNames:        teamNamesByOrg[orgID],
		})
	}
	return groups
}

// resolveNotificationDestination resolves a notification's team and organization
// (using per-run caches) and checks that the organization is active and the
// recipient is still an active member of it.
func (d *DigestRunner) resolveNotificationDestination(
	ctx context.Context,
	userID string,
	teamID string,
	teams map[string]resolvedDigestTeam,
	orgs map[string]resolvedDigestOrg,
) (orgID, teamName string, disposition digestRowDisposition) {
	if teamID == "" {
		return "", "", digestDispositionSend
	}

	resolvedTeam, cached := teams[teamID]
	if !cached {
		resolvedTeam = d.lookupDigestTeam(ctx, teamID)
		teams[teamID] = resolvedTeam
	}
	if resolvedTeam.disposition != digestDispositionSend {
		return "", "", resolvedTeam.disposition
	}

	orgID = resolvedTeam.organizationID
	if orgID == "" {
		return "", resolvedTeam.name, digestDispositionSend
	}

	resolvedOrg, orgCached := orgs[orgID]
	if !orgCached {
		resolvedOrg = d.lookupDigestOrg(ctx, orgID, userID)
		orgs[orgID] = resolvedOrg
	}
	if resolvedOrg.disposition != digestDispositionSend {
		return "", "", resolvedOrg.disposition
	}

	return orgID, resolvedTeam.name, digestDispositionSend
}

func (d *DigestRunner) lookupDigestTeam(ctx context.Context, teamID string) resolvedDigestTeam {
	team, err := d.teamRepo.GetByID(ctx, teamID)
	if err != nil {
		if errors.Is(err, repositories.ErrTeamNotFound) {
			return resolvedDigestTeam{disposition: digestDispositionDrain}
		}
		d.logger.With(
			"team_id", teamID,
			"error", err.Error(),
		).Warn("digest: transient error loading team, will retry next run")
		return resolvedDigestTeam{disposition: digestDispositionRetry}
	}

	name := team.Name
	if name == "" {
		name = teamID
	}
	return resolvedDigestTeam{
		organizationID: team.OrganizationID,
		name:           name,
		disposition:    digestDispositionSend,
	}
}

func (d *DigestRunner) lookupDigestOrg(ctx context.Context, orgID, userID string) resolvedDigestOrg {
	if d.orgRepo == nil {
		return resolvedDigestOrg{disposition: digestDispositionSend}
	}

	org, err := d.orgRepo.GetByID(ctx, orgID)
	if err != nil {
		if errors.Is(err, repositories.ErrOrganizationNotFound) {
			return resolvedDigestOrg{disposition: digestDispositionDrain}
		}
		d.logger.With(
			"organization_id", orgID,
			"error", err.Error(),
		).Warn("digest: transient error loading organization, will retry next run")
		return resolvedDigestOrg{disposition: digestDispositionRetry}
	}
	if org.Status != models.OrganizationStatusActive {
		return resolvedDigestOrg{disposition: digestDispositionDrain}
	}

	if _, err := d.orgRepo.GetMember(ctx, orgID, userID); err != nil {
		if errors.Is(err, repositories.ErrOrganizationMemberNotFound) {
			return resolvedDigestOrg{disposition: digestDispositionDrain}
		}
		d.logger.With(
			"organization_id", orgID,
			"user_id", userID,
			"error", err.Error(),
		).Warn("digest: transient error checking organization membership, will retry next run")
		return resolvedDigestOrg{disposition: digestDispositionRetry}
	}

	return resolvedDigestOrg{
		name:        org.Name,
		disposition: digestDispositionSend,
	}
}

// emailChannelEnabled returns true when the user's global email channel toggle is on.
// Defaults to true when preferences cannot be loaded.
func (d *DigestRunner) emailChannelEnabled(ctx context.Context, userID string) bool {
	prefs, err := d.prefRepo.GetByUserID(ctx, userID)
	if err != nil || prefs == nil {
		return true
	}
	return prefs.Preferences.Notifications.Channels.Email
}

// markSent updates sent_at for the given row IDs, logging on error.
func (d *DigestRunner) markSent(ctx context.Context, ids []string, now time.Time) {
	if err := d.digestRepo.MarkSent(ctx, ids, now); err != nil {
		d.logger.With(
			"row_count", len(ids),
			"error", err.Error(),
		).Error("digest: failed to mark rows sent")
	}
}

// groupQueueRowsByUser groups digest queue rows by their UserID.
func groupQueueRowsByUser(
	rows []*models.NotificationDigestQueueRow,
) map[string][]*models.NotificationDigestQueueRow {
	groups := make(map[string][]*models.NotificationDigestQueueRow, len(rows))
	for _, r := range rows {
		groups[r.UserID] = append(groups[r.UserID], r)
	}
	return groups
}

// notificationIDs extracts NotificationID values from queue rows.
func notificationIDs(rows []*models.NotificationDigestQueueRow) []string {
	ids := make([]string, 0, len(rows))
	for _, r := range rows {
		ids = append(ids, r.NotificationID)
	}
	return ids
}

// rowIDs extracts the queue row IDs.
func rowIDs(rows []*models.NotificationDigestQueueRow) []string {
	ids := make([]string, 0, len(rows))
	for _, r := range rows {
		ids = append(ids, r.ID)
	}
	return ids
}
