package providers

import (
	"log/slog"

	"github.com/vibexp/vibexp/internal/database"
	"github.com/vibexp/vibexp/internal/repositories"
	"github.com/vibexp/vibexp/internal/repositories/postgres"
)

// ProvideUserRepository creates a new UserRepository
func ProvideUserRepository(db *database.DB) repositories.UserRepository {
	return postgres.NewUserRepository(db)
}

// ProvideUserCredentialRepository creates a new UserCredentialRepository
func ProvideUserCredentialRepository(db *database.DB) repositories.UserCredentialRepository {
	return postgres.NewUserCredentialRepository(db)
}

// ProvideAccountTokenRepository creates a new AccountTokenRepository
func ProvideAccountTokenRepository(db *database.DB) repositories.AccountTokenRepository {
	return postgres.NewAccountTokenRepository(db)
}

// ProvideUserSessionRepository creates the repository of server-side cookie
// sessions (#1646).
func ProvideUserSessionRepository(db *database.DB) repositories.UserSessionRepository {
	return postgres.NewUserSessionRepository(db)
}

// ProvideUserIdentityRepository creates a new UserIdentityRepository
func ProvideUserIdentityRepository(db *database.DB) repositories.UserIdentityRepository {
	return postgres.NewUserIdentityRepository(db)
}

// ProvideAPIAccessRepository creates a new APIAccessRepository
func ProvideAPIAccessRepository(db *database.DB) repositories.APIAccessRepository {
	return postgres.NewAPIAccessRepository(db)
}

// ProvideSignInMethodRepository creates the repository that removes sign-in
// methods, never the last usable one (#1437).
func ProvideSignInMethodRepository(db *database.DB) repositories.SignInMethodRepository {
	return postgres.NewSignInMethodRepository(db)
}

// ProvideAPIKeyRepository creates a new APIKeyRepository
func ProvideAPIKeyRepository(db *database.DB) repositories.APIKeyRepository {
	return postgres.NewAPIKeyRepository(db)
}

// ProvidePromptRepository creates a new PromptRepository
func ProvidePromptRepository(db *database.DB) repositories.PromptRepository {
	return postgres.NewPromptRepository(db)
}

// ProvidePromptReferenceRepository creates a new PromptReferenceRepository
func ProvidePromptReferenceRepository(db *database.DB) repositories.PromptReferenceRepository {
	return postgres.NewPromptReferenceRepository(db)
}

// ProvidePromptGalleryRepository creates a new PromptGalleryRepository
func ProvidePromptGalleryRepository(db *database.DB) repositories.PromptGalleryRepository {
	return postgres.NewPromptGalleryRepository(db)
}

// ProvidePromptShareRepository creates a new PromptShareRepository
func ProvidePromptShareRepository(db *database.DB) repositories.PromptShareRepository {
	return postgres.NewPromptShareRepository(db)
}

// ProvideArtifactRepository creates a new ArtifactRepository
func ProvideArtifactRepository(db *database.DB) repositories.ArtifactRepository {
	return postgres.NewArtifactRepository(db)
}

// ProvideAttachmentRepository creates a new AttachmentRepository
func ProvideAttachmentRepository(db *database.DB) repositories.AttachmentRepository {
	return postgres.NewAttachmentRepository(db)
}

// ProvideCommentRepository creates a new CommentRepository
func ProvideCommentRepository(db *database.DB) repositories.CommentRepository {
	return postgres.NewCommentRepository(db)
}

// ProvideRelationRepository creates a new RelationRepository
func ProvideRelationRepository(db *database.DB) repositories.RelationRepository {
	return postgres.NewRelationRepository(db)
}

// ProvideScheduleRepository creates a new ScheduleRepository
func ProvideScheduleRepository(db *database.DB) repositories.ScheduleRepository {
	return postgres.NewScheduleRepository(db)
}

// ProvideResourceLastAccessedRepository creates a new ResourceLastAccessedRepository
func ProvideResourceLastAccessedRepository(db *database.DB) repositories.ResourceLastAccessedRepository {
	return postgres.NewResourceLastAccessedRepository(db)
}

// ProvideResourceFreshnessRepository creates a new ResourceFreshnessRepository
func ProvideResourceFreshnessRepository(db *database.DB) repositories.ResourceFreshnessRepository {
	return postgres.NewResourceFreshnessRepository(db)
}

// ProvideFreshnessRuleRepository creates a new FreshnessRuleRepository
func ProvideFreshnessRuleRepository(db *database.DB) repositories.FreshnessRuleRepository {
	return postgres.NewFreshnessRuleRepository(db)
}

// ProvideTeamFreshnessSettingsRepository creates a new TeamFreshnessSettingsRepository
func ProvideTeamFreshnessSettingsRepository(db *database.DB) repositories.TeamFreshnessSettingsRepository {
	return postgres.NewTeamFreshnessSettingsRepository(db)
}

// ProvideFreshnessAuditRepository creates a new FreshnessAuditRepository
func ProvideFreshnessAuditRepository(db *database.DB) repositories.FreshnessAuditRepository {
	return postgres.NewFreshnessAuditRepository(db)
}

// ProvideTeamSettingsAuditRepository creates a new TeamSettingsAuditRepository
func ProvideTeamSettingsAuditRepository(db *database.DB) repositories.TeamSettingsAuditRepository {
	return postgres.NewTeamSettingsAuditRepository(db)
}

// ProvideResourceLockEventRepository creates a new ResourceLockEventRepository
func ProvideResourceLockEventRepository(db *database.DB) repositories.ResourceLockEventRepository {
	return postgres.NewResourceLockEventRepository(db)
}

// ProvideInstanceSettingsAuditRepository creates a new InstanceSettingsAuditRepository
func ProvideInstanceSettingsAuditRepository(db *database.DB) repositories.InstanceSettingsAuditRepository {
	return postgres.NewInstanceSettingsAuditRepository(db)
}

// ProvideFreshnessCandidateRepository creates a new FreshnessCandidateRepository
func ProvideFreshnessCandidateRepository(db *database.DB) repositories.FreshnessCandidateRepository {
	return postgres.NewFreshnessCandidateRepository(db)
}

// ProvideTypeRepository creates a new TypeRepository
func ProvideTypeRepository(db *database.DB) repositories.TypeRepository {
	return postgres.NewTypeRepository(db)
}

// ProvideTeamStatusRepository creates a new TeamStatusRepository
func ProvideTeamStatusRepository(db *database.DB) repositories.TeamStatusRepository {
	return postgres.NewTeamStatusRepository(db)
}

// ProvideOrganizationStatusRepository creates a new OrganizationStatusRepository
func ProvideOrganizationStatusRepository(db *database.DB) repositories.OrganizationStatusRepository {
	return postgres.NewOrganizationStatusRepository(db)
}

// ProvideOrganizationTypeRepository creates a new OrganizationTypeRepository
func ProvideOrganizationTypeRepository(db *database.DB) repositories.OrganizationTypeRepository {
	return postgres.NewOrganizationTypeRepository(db)
}

// ProvideBlueprintRepository creates a new BlueprintRepository
func ProvideBlueprintRepository(db *database.DB) repositories.BlueprintRepository {
	return postgres.NewBlueprintRepository(db)
}

// ProvideContentVersionRepository creates a new ContentVersionRepository
func ProvideContentVersionRepository(db *database.DB) repositories.ContentVersionRepository {
	return postgres.NewContentVersionRepository(db)
}

// ProvideEmbeddingProviderRepository creates a new EmbeddingProviderRepository
func ProvideEmbeddingProviderRepository(db *database.DB) repositories.EmbeddingProviderRepository {
	return postgres.NewEmbeddingProviderRepository(db)
}

// ProvideModelProviderRepository creates a new ModelProviderRepository
func ProvideModelProviderRepository(db *database.DB) repositories.ModelProviderRepository {
	return postgres.NewModelProviderRepository(db)
}

// ProvideGitHubAppConfigRepository creates a new GitHubAppConfigRepository
func ProvideGitHubAppConfigRepository(db *database.DB) repositories.GitHubAppConfigRepository {
	return postgres.NewGitHubAppConfigRepository(db)
}

// ProvideActivityRepository creates a new ActivityRepository
func ProvideActivityRepository(db *database.DB) repositories.ActivityRepository {
	return postgres.NewActivityRepository(db)
}

// ProvideResourceAccessRepository creates a new ResourceAccessRepository
func ProvideResourceAccessRepository(db *database.DB) repositories.ResourceAccessRepository {
	return postgres.NewResourceAccessRepository(db)
}

// ProvideResourceWriteEventRepository creates a new ResourceWriteEventRepository
func ProvideResourceWriteEventRepository(db *database.DB) repositories.ResourceWriteEventRepository {
	return postgres.NewResourceWriteEventRepository(db)
}

// ProvideAuditEventRepository creates the instance audit log repository.
func ProvideAuditEventRepository(db *database.DB) repositories.AuditEventRepository {
	return postgres.NewAuditEventRepository(db)
}

// ProvideAgentRepository creates a new AgentRepository
func ProvideAgentRepository(db *database.DB) repositories.AgentRepository {
	return postgres.NewAgentRepository(db)
}

// ProvideAgentExecutionRepository creates a new AgentExecutionRepository
func ProvideAgentExecutionRepository(db *database.DB) repositories.AgentExecutionRepository {
	return postgres.NewAgentExecutionRepository(db)
}

// ProvideAgentExecutionEventRepository creates a new AgentExecutionEventRepository
func ProvideAgentExecutionEventRepository(db *database.DB) repositories.AgentExecutionEventRepository {
	return postgres.NewAgentExecutionEventRepository(db)
}

// ProvideMemoryRepository creates a new MemoryRepository
func ProvideMemoryRepository(db *database.DB) repositories.MemoryRepository {
	return postgres.NewMemoryRepository(db)
}

// ProvideEmbeddingRepository creates a new EmbeddingRepository
func ProvideEmbeddingRepository(db *database.DB) repositories.EmbeddingRepository {
	return postgres.NewEmbeddingRepository(db)
}

// ProvideEmbeddingJobRepository creates a new EmbeddingJobRepository, the
// durable, leased queue of outstanding embedding work (issue #820).
func ProvideEmbeddingJobRepository(db *database.DB) repositories.EmbeddingJobRepository {
	return postgres.NewEmbeddingJobRepository(db)
}

// ProvideSearchRepository creates a new SearchRepository
func ProvideSearchRepository(db *database.DB) repositories.SearchRepository {
	return postgres.NewSearchRepository(db)
}

// ProvideEmbeddingBackfillRepository creates a new EmbeddingBackfillRepository
func ProvideEmbeddingBackfillRepository(db *database.DB) repositories.EmbeddingBackfillRepository {
	return postgres.NewEmbeddingBackfillRepository(db)
}

// ProvideBackofficeRepository creates a new BackofficeRepository
func ProvideBackofficeRepository(db *database.DB) repositories.BackofficeRepository {
	return postgres.NewBackofficeRepository(db)
}

// ProvideOrganizationMemberInsightsRepository creates a new
// OrganizationMemberInsightsRepository
func ProvideOrganizationMemberInsightsRepository(db *database.DB) repositories.OrganizationMemberInsightsRepository {
	return postgres.NewOrganizationMemberInsightsRepository(db)
}

// ProvideAdminRepository creates a new AdminRepository
func ProvideAdminRepository(db *database.DB) repositories.AdminRepository {
	return postgres.NewAdminRepository(db)
}

// ProvideUserPreferencesRepository creates a new UserPreferencesRepository
func ProvideUserPreferencesRepository(db *database.DB) repositories.UserPreferencesRepository {
	return postgres.NewUserPreferencesRepository(db)
}

// ProvideTeamEmailProviderRepository creates a new TeamEmailProviderRepository
func ProvideTeamEmailProviderRepository(db *database.DB) repositories.TeamEmailProviderRepository {
	return postgres.NewTeamEmailProviderRepository(db)
}

// ProvideOrganizationEmailProviderRepository creates the repository of the
// organizations' email providers (#1758).
func ProvideOrganizationEmailProviderRepository(db *database.DB) repositories.OrganizationEmailProviderRepository {
	return postgres.NewOrganizationEmailProviderRepository(db)
}

// ProvideInstanceEmailProviderRepository creates a new InstanceEmailProviderRepository
func ProvideInstanceEmailProviderRepository(db *database.DB) repositories.InstanceEmailProviderRepository {
	return postgres.NewInstanceEmailProviderRepository(db)
}

// ProvideInstanceAuditSettingsRepository creates a new
// InstanceAuditSettingsRepository (#1512).
func ProvideInstanceAuditSettingsRepository(db *database.DB) repositories.InstanceAuditSettingsRepository {
	return postgres.NewInstanceAuditSettingsRepository(db)
}

// ProvideInstanceSiteInfoRepository creates a new InstanceSiteInfoRepository
func ProvideInstanceSiteInfoRepository(db *database.DB) repositories.InstanceSiteInfoRepository {
	return postgres.NewInstanceSiteInfoRepository(db)
}

// ProvideInstanceSearchSettingsRepository creates a new InstanceSearchSettingsRepository
func ProvideInstanceSearchSettingsRepository(db *database.DB) repositories.InstanceSearchSettingsRepository {
	return postgres.NewInstanceSearchSettingsRepository(db)
}

// ProvideInstanceAISummarySettingsRepository creates a new InstanceAISummarySettingsRepository
func ProvideInstanceAISummarySettingsRepository(db *database.DB) repositories.InstanceAISummarySettingsRepository {
	return postgres.NewInstanceAISummarySettingsRepository(db)
}

// ProvideInstanceAuthProviderRepository creates a new InstanceAuthProviderRepository
func ProvideInstanceAuthProviderRepository(db *database.DB) repositories.InstanceAuthProviderRepository {
	return postgres.NewInstanceAuthProviderRepository(db)
}

// ProvideInstanceAuthSettingsVersionRepository creates the reader of the shared
// auth settings version, the cache key of the identity provider resolver.
func ProvideInstanceAuthSettingsVersionRepository(db *database.DB) repositories.InstanceAuthSettingsVersionRepository {
	return postgres.NewInstanceAuthSettingsVersionRepository(db)
}

// ProvideInstanceProviderAdminRepository creates a new
// InstanceProviderAdminRepository (#1644).
func ProvideInstanceProviderAdminRepository(db *database.DB) repositories.InstanceProviderAdminRepository {
	return postgres.NewInstanceProviderAdminRepository(db)
}

// ProvideInstanceAdminRepository creates a new InstanceAdminRepository (#1231).
func ProvideInstanceAdminRepository(db *database.DB) repositories.InstanceAdminRepository {
	return postgres.NewInstanceAdminRepository(db)
}

// ProvideInstanceAuthSetupRepository creates a new InstanceAuthSetupRepository
// (#1236): the first-run authentication setup state.
func ProvideInstanceAuthSetupRepository(db *database.DB) repositories.InstanceAuthSetupRepository {
	return postgres.NewInstanceAuthSetupRepository(db)
}

// ProvideInstanceAuthAllowlistRepository creates a new InstanceAuthAllowlistRepository
func ProvideInstanceAuthAllowlistRepository(db *database.DB) repositories.InstanceAuthAllowlistRepository {
	return postgres.NewInstanceAuthAllowlistRepository(db)
}

// ProvideInstanceAuthPolicyRepository creates a new InstanceAuthPolicyRepository
func ProvideInstanceAuthPolicyRepository(db *database.DB) repositories.InstanceAuthPolicyRepository {
	return postgres.NewInstanceAuthPolicyRepository(db)
}

// ProvideTeamSearchSettingsRepository creates a new TeamSearchSettingsRepository
func ProvideTeamSearchSettingsRepository(db *database.DB) repositories.TeamSearchSettingsRepository {
	return postgres.NewTeamSearchSettingsRepository(db)
}

// ProvideFreshnessScheduleRepository creates a new FreshnessScheduleRepository
func ProvideFreshnessScheduleRepository(db *database.DB) repositories.FreshnessScheduleRepository {
	return postgres.NewFreshnessScheduleRepository(db)
}

// ProvideOrganizationFreshnessRepository creates a new OrganizationFreshnessRepository
func ProvideOrganizationFreshnessRepository(db *database.DB) repositories.OrganizationFreshnessRepository {
	return postgres.NewOrganizationFreshnessRepository(db)
}

// ProvideOrganizationSettingsUsageRepository creates a new OrganizationSettingsUsageRepository
func ProvideOrganizationSettingsUsageRepository(db *database.DB) repositories.OrganizationSettingsUsageRepository {
	return postgres.NewOrganizationSettingsUsageRepository(db)
}

// ProvideOrganizationSearchSettingsRepository creates a new OrganizationSearchSettingsRepository
func ProvideOrganizationSearchSettingsRepository(
	db *database.DB,
) repositories.OrganizationSearchSettingsRepository {
	return postgres.NewOrganizationSearchSettingsRepository(db)
}

// ProvideOrganizationAISummarySettingsRepository creates a new OrganizationAISummarySettingsRepository
func ProvideOrganizationAISummarySettingsRepository(
	db *database.DB,
) repositories.OrganizationAISummarySettingsRepository {
	return postgres.NewOrganizationAISummarySettingsRepository(db)
}

// ProvideTeamAISummarySettingsRepository creates a new TeamAISummarySettingsRepository
func ProvideTeamAISummarySettingsRepository(db *database.DB) repositories.TeamAISummarySettingsRepository {
	return postgres.NewTeamAISummarySettingsRepository(db)
}

// ProvideKnowledgePulseRepository creates a new KnowledgePulseRepository
func ProvideKnowledgePulseRepository(db *database.DB) repositories.KnowledgePulseRepository {
	return postgres.NewKnowledgePulseRepository(db)
}

// ProvideMetadataCatalogRepository creates a new MetadataCatalogRepository
func ProvideMetadataCatalogRepository(db *database.DB) repositories.MetadataCatalogRepository {
	return postgres.NewMetadataCatalogRepository(db)
}

// ProvideAdminOrganizationRepository creates a new AdminOrganizationRepository
func ProvideAdminOrganizationRepository(db *database.DB) repositories.AdminOrganizationRepository {
	return postgres.NewAdminOrganizationRepository(db)
}

// ProvideOrganizationPurgeRepository creates a new OrganizationPurgeRepository
func ProvideOrganizationPurgeRepository(db *database.DB) repositories.OrganizationPurgeRepository {
	return postgres.NewOrganizationPurgeRepository(db)
}

// ProvideOrganizationInvitationRepository creates a new OrganizationInvitationRepository
func ProvideOrganizationInvitationRepository(db *database.DB) repositories.OrganizationInvitationRepository {
	return postgres.NewOrganizationInvitationRepository(db)
}

// ProvideOrganizationRepository creates a new OrganizationRepository
func ProvideOrganizationRepository(db *database.DB) repositories.OrganizationRepository {
	return postgres.NewOrganizationRepository(db)
}

// ProvideAccountPurgeRepository creates the account purge's repository (#1748).
func ProvideAccountPurgeRepository(db *database.DB) repositories.AccountPurgeRepository {
	return postgres.NewAccountPurgeRepository(db)
}

// ProvideTeamRepository creates a new TeamRepository
func ProvideTeamRepository(db *database.DB) repositories.TeamRepository {
	return postgres.NewTeamRepository(db)
}

// ProvideTeamMemberRepository creates a new TeamMemberRepository
func ProvideTeamMemberRepository(db *database.DB) repositories.TeamMemberRepository {
	return postgres.NewTeamMemberRepository(db)
}

// ProvideProjectRepository creates a new ProjectRepository
func ProvideProjectRepository(db *database.DB) repositories.ProjectRepository {
	return postgres.NewProjectRepository(db)
}

// ProvideWebhookEventRepository creates a new WebhookEventRepository
func ProvideWebhookEventRepository(db *database.DB) repositories.WebhookEventRepository {
	if db == nil {
		return nil
	}
	return postgres.NewWebhookEventRepository(db.DB)
}

// ProvideGitHubInstallationRepository creates a new GitHubInstallationRepository
func ProvideGitHubInstallationRepository(
	db *database.DB,
	logger *slog.Logger,
) repositories.GitHubInstallationRepository {
	if db == nil || db.DB == nil {
		return nil
	}
	return postgres.NewGitHubInstallationRepository(db.DB, logger)
}

// ProvideFeedRepository creates a new FeedRepository
func ProvideFeedRepository(db *database.DB) repositories.FeedRepository {
	return postgres.NewFeedRepository(db)
}

// ProvideFeedItemRepository creates a new FeedItemRepository
func ProvideFeedItemRepository(db *database.DB) repositories.FeedItemRepository {
	return postgres.NewFeedItemRepository(db)
}

// ProvideFeedItemReplyRepository creates a new FeedItemReplyRepository
func ProvideFeedItemReplyRepository(db *database.DB) repositories.FeedItemReplyRepository {
	return postgres.NewFeedItemReplyRepository(db)
}

// ProvideNotificationRepository creates a new NotificationRepository
func ProvideNotificationRepository(db *database.DB) repositories.NotificationRepository {
	return postgres.NewNotificationRepository(db)
}

// ProvideNotificationDeliveryRepository creates a new NotificationDeliveryRepository
func ProvideNotificationDeliveryRepository(db *database.DB) repositories.NotificationDeliveryRepository {
	return postgres.NewNotificationDeliveryRepository(db)
}

// ProvideNotificationDigestQueueRepository creates a new NotificationDigestQueueRepository
func ProvideNotificationDigestQueueRepository(db *database.DB) repositories.NotificationDigestQueueRepository {
	return postgres.NewNotificationDigestQueueRepository(db)
}

// ProvideEmbeddingSwitchRepository creates the repository of the moves of teams
// onto their organization's embedding provider (#1756).
func ProvideEmbeddingSwitchRepository(db *database.DB) repositories.EmbeddingSwitchRepository {
	return postgres.NewEmbeddingSwitchRepository(db)
}

// ProvideTeamShareRepository creates the repository behind intra-organization
// team sharing (#1705).
func ProvideTeamShareRepository(db *database.DB) repositories.TeamShareRepository {
	return postgres.NewTeamShareRepository(db)
}
