package container

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"github.com/vibexp/vibexp/internal/config"
	"github.com/vibexp/vibexp/internal/container/providers"
	"github.com/vibexp/vibexp/internal/database"
	"github.com/vibexp/vibexp/internal/external"
	"github.com/vibexp/vibexp/internal/repositories"
	"github.com/vibexp/vibexp/internal/scheduler"
	"github.com/vibexp/vibexp/internal/services"
	"github.com/vibexp/vibexp/internal/services/activities"
	"github.com/vibexp/vibexp/internal/services/audit"
	"github.com/vibexp/vibexp/internal/services/notifications"
	"github.com/vibexp/vibexp/internal/services/resourceaccess"
	"github.com/vibexp/vibexp/pkg/events"
)

// accountEmailDrainTimeout is how long shutdown waits for account emails that
// are being sent before cancelling them.
const accountEmailDrainTimeout = 5 * time.Second

// WireContainer is the Wire-based implementation of the Container interface
type WireContainer struct {
	db     *database.DB
	config *config.Config
	logger *slog.Logger

	// Repositories
	userRepo                repositories.UserRepository
	apiKeyRepo              repositories.APIKeyRepository
	promptRepo              repositories.PromptRepository
	promptRefRepo           repositories.PromptReferenceRepository
	promptGalleryRepo       repositories.PromptGalleryRepository
	promptShareRepo         repositories.PromptShareRepository
	artifactRepo            repositories.ArtifactRepository
	specLibraryRepo         repositories.BlueprintRepository
	embeddingProviderRepo   repositories.EmbeddingProviderRepository
	modelProviderRepo       repositories.ModelProviderRepository
	githubAppConfigRepo     repositories.GitHubAppConfigRepository
	activityRepo            repositories.ActivityRepository
	resourceAccessRepo      repositories.ResourceAccessRepository
	agentRepo               repositories.AgentRepository
	agentExecutionRepo      repositories.AgentExecutionRepository
	agentExecutionEventRepo repositories.AgentExecutionEventRepository
	memoryRepo              repositories.MemoryRepository
	embeddingRepo           repositories.EmbeddingRepository
	backofficeRepo          repositories.BackofficeRepository
	userPreferencesRepo     repositories.UserPreferencesRepository
	teamRepo                repositories.TeamRepository
	teamSettingsAuditRepo   repositories.TeamSettingsAuditRepository
	teamMemberRepo          repositories.TeamMemberRepository
	projectRepo             repositories.ProjectRepository
	webhookEventRepo        repositories.WebhookEventRepository
	githubInstallationRepo  repositories.GitHubInstallationRepository
	feedRepo                repositories.FeedRepository
	feedItemRepo            repositories.FeedItemRepository
	feedItemReplyRepo       repositories.FeedItemReplyRepository
	notifRepo               repositories.NotificationRepository
	notifDeliveryRepo       repositories.NotificationDeliveryRepository
	notifDigestQueueRepo    repositories.NotificationDigestQueueRepository

	// Services
	authService              services.AuthServiceInterface
	apiAccessService         services.APIAccessServiceInterface
	apiKeyService            services.APIKeyServiceInterface
	promptService            services.PromptServiceInterface
	promptGalleryService     services.PromptGalleryServiceInterface
	promptShareService       *services.PromptShareService
	artifactService          services.ArtifactServiceInterface
	attachmentService        services.AttachmentServiceInterface
	typeService              services.TypeServiceInterface
	statusCatalogService     services.StatusCatalogServiceInterface
	statusManagementService  services.StatusManagementServiceInterface
	resourceLockService      services.ResourceLockServiceInterface
	specLibraryService       services.BlueprintServiceInterface
	embeddingProviderService services.EmbeddingProviderServiceInterface
	modelProviderService     services.ModelProviderServiceInterface
	githubAppConfigService   services.GitHubAppConfigServiceInterface
	emailService             services.EmailServiceInterface
	activityService          activities.ActivityService
	resourceAccessService    resourceaccess.ResourceAccessService
	resourceWriteService     resourceaccess.ResourceWriteService
	auditRecorder            audit.Recorder
	// instanceSettingsAuditObserver is held so Wire builds it: building it
	// registers it with the database handle (#1515).
	instanceSettingsAuditObserver    repositories.InstanceSettingsAuditObserver
	agentService                     services.AgentServiceInterface
	agentCardFetcher                 services.CardFetcher
	agentInvocationService           services.AgentInvocationServiceInterface
	memoryService                    services.MemoryServiceInterface
	embeddingService                 services.EmbeddingServiceInterface
	searchService                    services.Searcher
	searchSummaryService             services.SearchSummaryServiceInterface
	aiSummaryAvailability            services.AISummaryAvailabilityResolver
	teamEmailProviderService         services.TeamEmailProviderServiceInterface
	emailSenderResolver              services.EmailSenderResolver
	teamSearchSettingsService        services.TeamSearchSettingsServiceInterface
	teamAISummarySettingsService     services.TeamAISummarySettingsServiceInterface
	teamSettingsAuditService         services.TeamSettingsAuditServiceInterface
	freshnessService                 services.FreshnessServiceInterface
	metadataCatalogService           services.MetadataCatalogServiceInterface
	knowledgePulseService            services.KnowledgePulseServiceInterface
	environmentService               *services.EnvironmentService
	backofficeService                services.UsageAndGrowthGetter
	adminService                     services.AdminServiceInterface
	embeddingBackfillService         services.EmbeddingBackfiller
	embeddingStatusService           services.EmbeddingCoverageGetter
	userPreferencesService           services.UserPreferencesServiceInterface
	authorizationService             services.AuthorizationServiceInterface
	teamAccessResolver               services.TeamAccessResolver
	organizationService              services.OrganizationServiceInterface
	organizationMemberService        services.OrganizationMemberServiceInterface
	organizationMemberAccountService services.OrganizationMemberAccountServiceInterface
	organizationTeamViewService      services.OrganizationTeamViewServiceInterface
	organizationTeamSharingService   services.OrganizationTeamSharingServiceInterface
	organizationInvitationService    services.OrganizationInvitationServiceInterface
	adminOrganizationService         services.AdminOrganizationServiceInterface
	teamOverridePolicyService        services.TeamOverridePolicyServiceInterface
	organizationSettingsUsageService services.OrganizationSettingsUsageServiceInterface

	organizationModelProviderService     services.OrganizationModelProviderServiceInterface
	organizationFreshnessService         services.OrganizationFreshnessServiceInterface
	organizationSearchSettingsService    services.OrganizationSearchSettingsServiceInterface
	organizationAISummarySettingsService services.OrganizationAISummarySettingsServiceInterface
	organizationEmailProviderService     services.OrganizationEmailProviderServiceInterface
	organizationGitHubAppService         services.OrganizationGitHubAppServiceInterface

	organizationStatusService services.OrganizationStatusServiceInterface
	organizationTypeService   services.OrganizationTypeServiceInterface

	teamService             services.TeamServiceInterface
	projectService          services.ProjectServiceInterface
	projectMigrationService services.ProjectMigrationServiceInterface
	githubAppService        services.GitHubAppServiceInterface
	feedService             services.FeedServiceInterface
	feedItemService         services.FeedItemServiceInterface
	feedItemReplyService    services.FeedItemReplyServiceInterface
	commentService          services.CommentServiceInterface
	relationService         services.RelationServiceInterface
	relationSeedService     services.RelationSeedServiceInterface
	notificationService     notifications.NotificationServiceInterface
	digestRunner            *notifications.DigestRunner
	scheduler               *scheduler.Scheduler
	schedulerRegistry       *scheduler.Registry

	// Instance settings (#1188, #1189)
	instanceSettingsAuditRepo    repositories.InstanceSettingsAuditRepository
	instanceEmailProviderService services.InstanceEmailProviderServiceInterface

	// Legacy config.yaml imports run at boot (#1190)
	instanceEmailProviderRepo repositories.InstanceEmailProviderRepository
	encryptionService         services.EncryptionServiceInterface

	// Instance search + AI summary settings (#1200)
	instanceSearchSettingsService    services.InstanceSearchSettingsServiceInterface
	instanceAISummarySettingsService services.InstanceAISummarySettingsServiceInterface

	// Instance site info: company branding (#1353)
	instanceSiteInfoService services.InstanceSiteInfoServiceInterface

	// Instance audit-log settings: retention and client-info capture (#1512)
	instanceAuditSettingsService services.InstanceAuditSettingsServiceInterface
	auditPurgeService            services.AuditPurger
	workspacePurgeService        services.WorkspacePurger
	organizationPurgeService     services.OrganizationPurger
	accountPurgeService          services.AccountPurger
	// Instance audit log read side (#1516)
	adminAuditService services.AdminAuditServiceInterface

	// Legacy config.yaml search:/ai_summary: imports run at boot (#1201)
	instanceSearchSettingsRepo    repositories.InstanceSearchSettingsRepository
	instanceAISummarySettingsRepo repositories.InstanceAISummarySettingsRepository

	// Legacy config.yaml auth provider/allowlist import run at boot (#1232)
	instanceAuthProviderRepo  repositories.InstanceAuthProviderRepository
	instanceAuthAllowlistRepo repositories.InstanceAuthAllowlistRepository

	// Instance admins: root (config) + DB-granted (#1233)
	instanceAdminResolver     services.InstanceAdminResolver
	instanceAdminRepo         repositories.InstanceAdminRepository
	instanceProviderAdminRepo repositories.InstanceProviderAdminRepository
	// Organization roles that follow from being an instance admin (#1731)
	organizationRoleService *services.OrganizationRoleService

	// Access allowlist resolved from the database at runtime (#1235)
	accessAllowlistResolver services.AccessAllowlistResolver
	// Instance authentication policy resolved from the database at runtime (#1429)
	authPolicyResolver services.AuthPolicyResolver
	// Email and password sign-in (#1431)
	passwordAuthService services.PasswordAuthServiceInterface
	// Self-service account (#1437)
	accountService services.AccountServiceInterface
	// One-time account links: password setup and reset (#1432)
	accountTokenService           services.AccountTokenServiceInterface
	invitationRegistrationService services.InvitationRegistrationServiceInterface
	// Server-side cookie sessions (#1646)
	sessionStore services.SessionStoreInterface
	// Emailing account links, and the background runners its sends use (#1433)
	accountLinkMailer services.AccountLinkMailerInterface
	// Instance-admin management of how accounts sign in (#1436)
	adminAccountService services.AdminAccountServiceInterface
	accountEmailRunners *services.AccountEmailRunners
	// First-run authentication setup mode (#1236)
	setupModeService services.SetupModeService

	// Instance authentication settings admin API (#1238)
	instanceAuthSettingsService services.InstanceAuthSettingsServiceInterface

	// External dependencies
	identityProviderResolver services.IdentityProviderResolver
	smtpClient               external.EmailSender

	// Event system
	eventSystemDeps *providers.EventSystemDeps

	// Async worker pools (drained on Close)
	resourceAccessWorkerPool *events.WorkerPool

	// Organization-owned settings (epic #1727)
	organizationEmbeddingProviderService services.OrganizationEmbeddingProviderServiceInterface
}

// The container is assembled by wire.Struct(new(WireContainer), "*") in the
// injector (see wire.go): Wire fills every field by type directly in the
// generated injector, which lives in this package and may therefore set the
// unexported fields. This replaces the previous hand-written 80+-parameter
// NewWireContainer constructor.

// NotificationRepository returns the notification repository
func (c *WireContainer) NotificationRepository() repositories.NotificationRepository {
	return c.notifRepo
}

// NotificationDeliveryRepository returns the notification delivery repository
func (c *WireContainer) NotificationDeliveryRepository() repositories.NotificationDeliveryRepository {
	return c.notifDeliveryRepo
}

// NotificationDigestQueueRepository returns the notification digest queue repository
func (c *WireContainer) NotificationDigestQueueRepository() repositories.NotificationDigestQueueRepository {
	return c.notifDigestQueueRepo
}

// NotificationService returns the notification service
func (c *WireContainer) NotificationService() notifications.NotificationServiceInterface {
	return c.notificationService
}

// DigestRunner returns the notification digest runner
func (c *WireContainer) DigestRunner() *notifications.DigestRunner {
	return c.digestRunner
}

// Scheduler returns the in-process scheduler engine.
func (c *WireContainer) Scheduler() *scheduler.Scheduler {
	return c.scheduler
}

// SchedulerRegistry returns the scheduler's job registry; features register
// their job handlers on it at startup.
func (c *WireContainer) SchedulerRegistry() *scheduler.Registry {
	return c.schedulerRegistry
}

// Repository methods
func (c *WireContainer) UserRepository() repositories.UserRepository {
	return c.userRepo
}

func (c *WireContainer) APIKeyRepository() repositories.APIKeyRepository {
	return c.apiKeyRepo
}

func (c *WireContainer) PromptRepository() repositories.PromptRepository {
	return c.promptRepo
}

func (c *WireContainer) PromptGalleryRepository() repositories.PromptGalleryRepository {
	return c.promptGalleryRepo
}

func (c *WireContainer) PromptShareRepository() repositories.PromptShareRepository {
	return c.promptShareRepo
}

func (c *WireContainer) ArtifactRepository() repositories.ArtifactRepository {
	return c.artifactRepo
}

func (c *WireContainer) BlueprintRepository() repositories.BlueprintRepository {
	return c.specLibraryRepo
}

func (c *WireContainer) EmbeddingProviderRepository() repositories.EmbeddingProviderRepository {
	return c.embeddingProviderRepo
}

func (c *WireContainer) ModelProviderRepository() repositories.ModelProviderRepository {
	return c.modelProviderRepo
}

func (c *WireContainer) GitHubAppConfigRepository() repositories.GitHubAppConfigRepository {
	return c.githubAppConfigRepo
}

func (c *WireContainer) ActivityRepository() repositories.ActivityRepository {
	return c.activityRepo
}

func (c *WireContainer) ResourceAccessRepository() repositories.ResourceAccessRepository {
	return c.resourceAccessRepo
}

func (c *WireContainer) AgentRepository() repositories.AgentRepository {
	return c.agentRepo
}

func (c *WireContainer) AgentExecutionRepository() repositories.AgentExecutionRepository {
	return c.agentExecutionRepo
}

func (c *WireContainer) AgentExecutionEventRepository() repositories.AgentExecutionEventRepository {
	return c.agentExecutionEventRepo
}

func (c *WireContainer) MemoryRepository() repositories.MemoryRepository {
	return c.memoryRepo
}

func (c *WireContainer) EmbeddingRepository() repositories.EmbeddingRepository {
	return c.embeddingRepo
}

func (c *WireContainer) BackofficeRepository() repositories.BackofficeRepository {
	return c.backofficeRepo
}

func (c *WireContainer) UserPreferencesRepository() repositories.UserPreferencesRepository {
	return c.userPreferencesRepo
}

func (c *WireContainer) TeamRepository() repositories.TeamRepository {
	return c.teamRepo
}

// InstanceSettingsAuditRepository returns the instance settings audit log repository.
func (c *WireContainer) InstanceSettingsAuditRepository() repositories.InstanceSettingsAuditRepository {
	return c.instanceSettingsAuditRepo
}

// OrganizationRoleService returns the service that gives instance admins their
// organization role (#1731).
func (c *WireContainer) OrganizationRoleService() *services.OrganizationRoleService {
	return c.organizationRoleService
}

// InstanceAdminResolver returns the instance admin resolver (#1233).
func (c *WireContainer) InstanceAdminResolver() services.InstanceAdminResolver {
	return c.instanceAdminResolver
}

// AccessAllowlistResolver returns the access allowlist resolver (#1235).
func (c *WireContainer) AccessAllowlistResolver() services.AccessAllowlistResolver {
	return c.accessAllowlistResolver
}

// AuthPolicyResolver returns the authentication policy resolver (#1429).
func (c *WireContainer) AuthPolicyResolver() services.AuthPolicyResolver {
	return c.authPolicyResolver
}

// AccountService returns the self-service account service (#1437).
func (c *WireContainer) AccountService() services.AccountServiceInterface {
	return c.accountService
}

// PasswordAuthService returns the email and password sign-in service (#1431).
func (c *WireContainer) PasswordAuthService() services.PasswordAuthServiceInterface {
	return c.passwordAuthService
}

// AccountTokenService returns the one-time account link service (#1432).
func (c *WireContainer) AccountTokenService() services.AccountTokenServiceInterface {
	return c.accountTokenService
}

// SessionStore returns the store of server-side cookie sessions (#1646).
func (c *WireContainer) SessionStore() services.SessionStoreInterface {
	return c.sessionStore
}

// InvitationRegistrationService returns the public side of invitations: the
// preview of a link and password registration through it (#1435).
func (c *WireContainer) InvitationRegistrationService() services.InvitationRegistrationServiceInterface {
	return c.invitationRegistrationService
}

// AdminAccountService returns the service through which instance admins give
// accounts their way in (#1436).
func (c *WireContainer) AdminAccountService() services.AdminAccountServiceInterface {
	return c.adminAccountService
}

// AccountLinkMailer returns the service that emails account links (#1433).
func (c *WireContainer) AccountLinkMailer() services.AccountLinkMailerInterface {
	return c.accountLinkMailer
}

// SetupModeService returns the authentication setup-mode service (#1236).
func (c *WireContainer) SetupModeService() services.SetupModeService {
	return c.setupModeService
}

// TeamSettingsAuditRepository returns the team settings audit log repository.
func (c *WireContainer) TeamSettingsAuditRepository() repositories.TeamSettingsAuditRepository {
	return c.teamSettingsAuditRepo
}

func (c *WireContainer) TeamMemberRepository() repositories.TeamMemberRepository {
	return c.teamMemberRepo
}

func (c *WireContainer) ProjectRepository() repositories.ProjectRepository {
	return c.projectRepo
}

func (c *WireContainer) WebhookEventRepository() repositories.WebhookEventRepository {
	return c.webhookEventRepo
}

func (c *WireContainer) GitHubInstallationRepository() repositories.GitHubInstallationRepository {
	return c.githubInstallationRepo
}

func (c *WireContainer) FeedRepository() repositories.FeedRepository {
	return c.feedRepo
}

func (c *WireContainer) FeedItemRepository() repositories.FeedItemRepository {
	return c.feedItemRepo
}

func (c *WireContainer) FeedItemReplyRepository() repositories.FeedItemReplyRepository {
	return c.feedItemReplyRepo
}

// Service methods
func (c *WireContainer) AuthService() services.AuthServiceInterface {
	return c.authService
}

// APIAccessService returns the service that revokes a user's non-browser
// access (#1449). It is not on the Container interface yet: it has no HTTP
// caller until the password-reset flag (#1432) and the account-claim hook
// (#1431) use it.
func (c *WireContainer) APIAccessService() services.APIAccessServiceInterface {
	return c.apiAccessService
}

func (c *WireContainer) APIKeyService() services.APIKeyServiceInterface {
	return c.apiKeyService
}

func (c *WireContainer) PromptService() services.PromptServiceInterface {
	return c.promptService
}

func (c *WireContainer) PromptGalleryService() services.PromptGalleryServiceInterface {
	return c.promptGalleryService
}

func (c *WireContainer) PromptShareService() services.PromptShareServiceInterface {
	return c.promptShareService
}

func (c *WireContainer) ArtifactService() services.ArtifactServiceInterface {
	return c.artifactService
}

func (c *WireContainer) AttachmentService() services.AttachmentServiceInterface {
	return c.attachmentService
}

func (c *WireContainer) TypeService() services.TypeServiceInterface {
	return c.typeService
}

func (c *WireContainer) StatusCatalogService() services.StatusCatalogServiceInterface {
	return c.statusCatalogService
}

func (c *WireContainer) StatusManagementService() services.StatusManagementServiceInterface {
	return c.statusManagementService
}

func (c *WireContainer) ResourceLockService() services.ResourceLockServiceInterface {
	return c.resourceLockService
}

func (c *WireContainer) BlueprintService() services.BlueprintServiceInterface {
	return c.specLibraryService
}

func (c *WireContainer) EmbeddingProviderService() services.EmbeddingProviderServiceInterface {
	return c.embeddingProviderService
}

func (c *WireContainer) ModelProviderService() services.ModelProviderServiceInterface {
	return c.modelProviderService
}

func (c *WireContainer) GitHubAppConfigService() services.GitHubAppConfigServiceInterface {
	return c.githubAppConfigService
}

func (c *WireContainer) EmailService() services.EmailServiceInterface {
	return c.emailService
}

func (c *WireContainer) ActivityService() activities.ActivityService {
	return c.activityService
}

func (c *WireContainer) ResourceAccessService() resourceaccess.ResourceAccessService {
	return c.resourceAccessService
}

func (c *WireContainer) ResourceWriteService() resourceaccess.ResourceWriteService {
	return c.resourceWriteService
}

// AuditRecorder returns the instance audit log recorder (#1511).
func (c *WireContainer) AuditRecorder() audit.Recorder {
	return c.auditRecorder
}

func (c *WireContainer) AgentService() services.AgentServiceInterface {
	return c.agentService
}

func (c *WireContainer) AgentCardFetcher() services.CardFetcher {
	return c.agentCardFetcher
}

func (c *WireContainer) AgentInvocationService() services.AgentInvocationServiceInterface {
	return c.agentInvocationService
}

func (c *WireContainer) MemoryService() services.MemoryServiceInterface {
	return c.memoryService
}

func (c *WireContainer) EmbeddingService() services.EmbeddingServiceInterface {
	return c.embeddingService
}

// InstanceEmailProviderService returns the instance email provider service.
func (c *WireContainer) InstanceEmailProviderService() services.InstanceEmailProviderServiceInterface {
	return c.instanceEmailProviderService
}

// InstanceAuthSettingsService returns the instance authentication settings service.
func (c *WireContainer) InstanceAuthSettingsService() services.InstanceAuthSettingsServiceInterface {
	return c.instanceAuthSettingsService
}

// InstanceSiteInfoService returns the instance site info service.
func (c *WireContainer) InstanceSiteInfoService() services.InstanceSiteInfoServiceInterface {
	return c.instanceSiteInfoService
}

// InstanceAuditSettingsService returns the instance audit-log settings service.
func (c *WireContainer) InstanceAuditSettingsService() services.InstanceAuditSettingsServiceInterface {
	return c.instanceAuditSettingsService
}

// AccountPurgeService returns the purge of accounts without an organization.
func (c *WireContainer) AccountPurgeService() services.AccountPurger {
	return c.accountPurgeService
}

// OrganizationPurgeService returns the purge of the organizations due for
// deletion.
func (c *WireContainer) OrganizationPurgeService() services.OrganizationPurger {
	return c.organizationPurgeService
}

// WorkspacePurgeService returns the purge of removed members' workspaces.
func (c *WireContainer) WorkspacePurgeService() services.WorkspacePurger {
	return c.workspacePurgeService
}

// AuditPurgeService returns the audit retention purge service.
func (c *WireContainer) AuditPurgeService() services.AuditPurger {
	return c.auditPurgeService
}

// AdminAuditService returns the admin audit log service.
func (c *WireContainer) AdminAuditService() services.AdminAuditServiceInterface {
	return c.adminAuditService
}

// InstanceSearchSettingsService returns the instance search settings service.
func (c *WireContainer) InstanceSearchSettingsService() services.InstanceSearchSettingsServiceInterface {
	return c.instanceSearchSettingsService
}

// InstanceAISummarySettingsService returns the instance AI summary settings service.
func (c *WireContainer) InstanceAISummarySettingsService() services.InstanceAISummarySettingsServiceInterface {
	return c.instanceAISummarySettingsService
}

// TeamEmailProviderService returns the team email provider service.
func (c *WireContainer) TeamEmailProviderService() services.TeamEmailProviderServiceInterface {
	return c.teamEmailProviderService
}

// EmailSenderResolver returns the send-time email sender resolver, which picks a
// team's own provider or falls back to the instance one.
func (c *WireContainer) EmailSenderResolver() services.EmailSenderResolver {
	return c.emailSenderResolver
}

func (c *WireContainer) TeamSearchSettingsService() services.TeamSearchSettingsServiceInterface {
	return c.teamSearchSettingsService
}

// TeamAISummarySettingsService returns the team AI summary settings service.
func (c *WireContainer) TeamAISummarySettingsService() services.TeamAISummarySettingsServiceInterface {
	return c.teamAISummarySettingsService
}

// TeamSettingsAuditService returns the team settings audit log service.
func (c *WireContainer) TeamSettingsAuditService() services.TeamSettingsAuditServiceInterface {
	return c.teamSettingsAuditService
}

// FreshnessService returns the freshness rules + settings service.
func (c *WireContainer) FreshnessService() services.FreshnessServiceInterface {
	return c.freshnessService
}

func (c *WireContainer) MetadataCatalogService() services.MetadataCatalogServiceInterface {
	return c.metadataCatalogService
}

// KnowledgePulseService returns the Knowledge Pulse service.
func (c *WireContainer) KnowledgePulseService() services.KnowledgePulseServiceInterface {
	return c.knowledgePulseService
}

func (c *WireContainer) SearchService() services.Searcher {
	return c.searchService
}

// SearchSummaryService returns the search summary service (#1073).
func (c *WireContainer) SearchSummaryService() services.SearchSummaryServiceInterface {
	return c.searchSummaryService
}

// AISummaryAvailability returns the AI summary availability resolver (#1074).
func (c *WireContainer) AISummaryAvailability() services.AISummaryAvailabilityResolver {
	return c.aiSummaryAvailability
}

func (c *WireContainer) EnvironmentService() *services.EnvironmentService {
	return c.environmentService
}

func (c *WireContainer) BackofficeService() services.UsageAndGrowthGetter {
	return c.backofficeService
}

func (c *WireContainer) AdminService() services.AdminServiceInterface {
	return c.adminService
}

// EmbeddingBackfillService returns the embedding backfill service.
func (c *WireContainer) EmbeddingBackfillService() services.EmbeddingBackfiller {
	return c.embeddingBackfillService
}

// EmbeddingStatusService returns the embedding status (coverage) service.
func (c *WireContainer) EmbeddingStatusService() services.EmbeddingCoverageGetter {
	return c.embeddingStatusService
}

func (c *WireContainer) UserPreferencesService() services.UserPreferencesServiceInterface {
	return c.userPreferencesService
}

func (c *WireContainer) AuthorizationService() services.AuthorizationServiceInterface {
	return c.authorizationService
}

// TeamAccessResolver returns the resolver behind every team access check
func (c *WireContainer) TeamAccessResolver() services.TeamAccessResolver {
	return c.teamAccessResolver
}

// OrganizationService returns the service that reads a user's organizations
func (c *WireContainer) OrganizationService() services.OrganizationServiceInterface {
	return c.organizationService
}

// OrganizationMemberService returns the service behind the member directory and
// organization roles
func (c *WireContainer) OrganizationMemberService() services.OrganizationMemberServiceInterface {
	return c.organizationMemberService
}

// OrganizationMemberAccountService returns the service behind what organization
// administrators see of a member and do for their sign-in
func (c *WireContainer) OrganizationMemberAccountService() services.OrganizationMemberAccountServiceInterface {
	return c.organizationMemberAccountService
}

// OrganizationTeamViewService returns the service behind what organization
// administrators see of the organization's teams and projects
func (c *WireContainer) OrganizationTeamViewService() services.OrganizationTeamViewServiceInterface {
	return c.organizationTeamViewService
}

// OrganizationTeamSharingService returns the service behind intra-organization
// team sharing (#1705).
func (c *WireContainer) OrganizationTeamSharingService() services.OrganizationTeamSharingServiceInterface {
	return c.organizationTeamSharingService
}

// OrganizationInvitationService returns the service behind organization invitations
func (c *WireContainer) OrganizationInvitationService() services.OrganizationInvitationServiceInterface {
	return c.organizationInvitationService
}

// AdminOrganizationService returns the service behind what instance admins do
// with organizations
func (c *WireContainer) AdminOrganizationService() services.AdminOrganizationServiceInterface {
	return c.adminOrganizationService
}

// TeamOverridePolicyService returns the service behind an organization's team
// override policy
func (c *WireContainer) TeamOverridePolicyService() services.TeamOverridePolicyServiceInterface {
	return c.teamOverridePolicyService
}

// OrganizationSettingsUsageService returns the service reporting which teams
// still use their own settings (#1995).
func (c *WireContainer) OrganizationSettingsUsageService() services.OrganizationSettingsUsageServiceInterface {
	return c.organizationSettingsUsageService
}

// OrganizationModelProviderService returns the service behind the model
// providers an organization owns
func (c *WireContainer) OrganizationModelProviderService() services.OrganizationModelProviderServiceInterface {
	return c.organizationModelProviderService
}

// OrganizationGitHubAppService returns the service behind an organization's
// GitHub App.
func (c *WireContainer) OrganizationGitHubAppService() services.OrganizationGitHubAppServiceInterface {
	return c.organizationGitHubAppService
}

// OrganizationEmailProviderService returns the service behind an organization's
// email provider (#1758).
func (c *WireContainer) OrganizationEmailProviderService() services.OrganizationEmailProviderServiceInterface {
	return c.organizationEmailProviderService
}

// OrganizationStatusService returns the service behind an organization's custom
// statuses
func (c *WireContainer) OrganizationStatusService() services.OrganizationStatusServiceInterface {
	return c.organizationStatusService
}

// OrganizationTypeService returns the service behind an organization's custom
// types
func (c *WireContainer) OrganizationTypeService() services.OrganizationTypeServiceInterface {
	return c.organizationTypeService
}

// OrganizationEmbeddingProviderService returns the service behind an
// organization's embedding provider
func (c *WireContainer) OrganizationEmbeddingProviderService() services.OrganizationEmbeddingProviderServiceInterface {
	return c.organizationEmbeddingProviderService
}

// OrganizationFreshnessService returns the organization freshness service.
func (c *WireContainer) OrganizationFreshnessService() services.OrganizationFreshnessServiceInterface {
	return c.organizationFreshnessService
}

// OrganizationSearchSettingsService returns the organization search settings service.
func (c *WireContainer) OrganizationSearchSettingsService() services.OrganizationSearchSettingsServiceInterface {
	return c.organizationSearchSettingsService
}

// OrganizationAISummarySettingsService returns the organization AI summary settings service.
func (c *WireContainer) OrganizationAISummarySettingsService() services.OrganizationAISummarySettingsServiceInterface {
	return c.organizationAISummarySettingsService
}

func (c *WireContainer) TeamService() services.TeamServiceInterface {
	return c.teamService
}

func (c *WireContainer) ProjectService() services.ProjectServiceInterface {
	return c.projectService
}

func (c *WireContainer) ProjectMigrationService() services.ProjectMigrationServiceInterface {
	return c.projectMigrationService
}

func (c *WireContainer) GitHubAppService() services.GitHubAppServiceInterface {
	return c.githubAppService
}

func (c *WireContainer) FeedService() services.FeedServiceInterface {
	return c.feedService
}

func (c *WireContainer) FeedItemService() services.FeedItemServiceInterface {
	return c.feedItemService
}

func (c *WireContainer) FeedItemReplyService() services.FeedItemReplyServiceInterface {
	return c.feedItemReplyService
}

func (c *WireContainer) CommentService() services.CommentServiceInterface {
	return c.commentService
}

func (c *WireContainer) RelationService() services.RelationServiceInterface {
	return c.relationService
}

func (c *WireContainer) RelationSeedService() services.RelationSeedServiceInterface {
	return c.relationSeedService
}

// External dependencies
// IdentityProviderResolver returns the runtime sign-in provider resolver (#1234).
func (c *WireContainer) IdentityProviderResolver() services.IdentityProviderResolver {
	return c.identityProviderResolver
}

func (c *WireContainer) EmailSender() external.EmailSender {
	return c.smtpClient
}

// Legacy method for database access
func (c *WireContainer) Database() *database.DB {
	return c.db
}

// EventManager returns the event manager
func (c *WireContainer) EventManager() events.EventPublisher {
	if c.eventSystemDeps != nil {
		return c.eventSystemDeps.EventManager
	}
	return nil
}

// StartEventListeners launches the event listeners whose background loops are
// deliberately not started at construction (the embedding dispatcher's durable
// queue poller, #820), now that the database is migrated and ready.
func (c *WireContainer) StartEventListeners() {
	c.eventSystemDeps.StartListeners()
}

// RunStartupImports imports the deprecated config.yaml email: (#1190),
// search: and ai_summary: (#1201) sections, and the auth provider and
// allowlist keys (#1232), into their instance settings tables when nothing is
// stored, and logs the deprecation and ignored-section warnings. It then makes
// the instance admins owners of a default organization without one (#1731).
// It never fails boot.
func (c *WireContainer) RunStartupImports(ctx context.Context) {
	services.ImportLegacyEmailConfig(ctx, services.LegacyEmailImportDeps{
		Repo:   c.instanceEmailProviderRepo,
		Audit:  c.instanceSettingsAuditRepo,
		Enc:    c.encryptionService,
		Logger: c.logger,
	}, c.config.LegacyEmail, c.config.Auth.InstanceAdmins)
	services.ImportLegacySearchSettings(ctx, c.instanceSearchSettingsRepo, c.config.Search.InstanceValues(), c.logger)
	services.ImportLegacyAISummarySettings(ctx, c.instanceAISummarySettingsRepo,
		c.config.AISummary.InstanceValues(), c.config.AISummary.LegacyCeilingsSet(), c.logger)
	services.ImportLegacyAuthConfig(ctx, services.LegacyAuthImportDeps{
		ProviderRepo:  c.instanceAuthProviderRepo,
		AllowlistRepo: c.instanceAuthAllowlistRepo,
		Enc:           c.encryptionService,
		Logger:        c.logger,
	}, c.config.Auth)
	c.organizationRoleService.SeedDefaultOrganizationOwners(ctx, services.InstanceAdminSources{
		Admins:         c.instanceAdminResolver,
		Users:          c.userRepo,
		Grants:         c.instanceAdminRepo,
		ProviderAdmins: c.instanceProviderAdminRepo,
	})
}

// Close cleans up resources
func (c *WireContainer) Close() error {
	// Stop event manager
	if c.eventSystemDeps != nil && c.eventSystemDeps.EventManager != nil {
		if err := c.eventSystemDeps.EventManager.Stop(); err != nil {
			c.logger.Error(
				"Failed to stop event manager",
				"service", "vibexp-api",
				"error", fmt.Sprintf("%+v", err),
			)
		}
		// Drain concurrency-managed listeners (e.g. the embedding dispatcher's
		// per-provider workers) now that the bus is no longer producing events.
		c.eventSystemDeps.ShutdownListeners()
	}

	// Drain the resource-access worker pool (best-effort flush of buffered
	// access events) in the same shutdown phase as the event manager.
	if c.resourceAccessWorkerPool != nil {
		c.resourceAccessWorkerPool.Stop()
	}

	// Let account emails that are being sent finish, briefly, then cancel
	// them. They hold no state that a cancelled send corrupts.
	if c.accountEmailRunners != nil {
		drainCtx, cancel := context.WithTimeout(context.Background(), accountEmailDrainTimeout)
		c.accountEmailRunners.Shutdown(drainCtx)
		cancel()
	}

	// Stop the scheduler loop and wait for an in-flight job handler rather
	// than interrupting it mid-write.
	if c.scheduler != nil {
		c.scheduler.Close()
	}

	return nil
}
