package services

import (
	"context"
	"io"
	"time"

	"github.com/vibexp/vibexp/internal/auth/idp"
	"github.com/vibexp/vibexp/internal/models"
	"github.com/vibexp/vibexp/internal/repositories"
	"github.com/vibexp/vibexp/internal/services/projectmigration"
)

// AuthServiceInterface defines the interface for authentication operations.
// JWT-based authentication is removed; sessions are managed via the session
// package (AES-GCM encrypted httpOnly cookies).
type AuthServiceInterface interface {
	// EnabledProviders returns the enabled login providers in the
	// admin-defined sort order. The error is non-nil only when the providers
	// could not be resolved.
	EnabledProviders(ctx context.Context) ([]ProviderInfo, error)
	// GetLoginURL returns the authorization URL for the provider with slug, or
	// an empty string when no such provider is enabled. flow carries the PKCE
	// verifier and nonce generated for this sign-in.
	GetLoginURL(ctx context.Context, state, slug string, flow idp.FlowParams) (string, error)
	// HandleCallback exchanges the authorization code using the provider with
	// slug, looks up/creates the user, and returns the user, IDP tokens, and
	// whether the user is newly created. An unknown or disabled slug returns
	// ErrIdentityProviderUnavailable; a failure to resolve the providers
	// returns ErrIdentityProvidersUnresolvable. flow must be the FlowParams
	// GetLoginURL was given; an ID token whose nonce does not match yields an
	// error wrapping idp.ErrNonceMismatch.
	HandleCallback(ctx context.Context, code, slug string, flow idp.FlowParams) (*models.User, *idp.Tokens, bool, error)
	// RefreshTokens exchanges a refresh token for new access/refresh tokens
	// using the provider with slug (the one the session was issued by).
	RefreshTokens(ctx context.Context, provider, refreshToken string) (*idp.Tokens, *idp.Claims, error)
	// RevokeRefreshToken revokes refreshToken at the provider with slug (the
	// one the session was issued by) through its RFC 7009 revocation endpoint
	// (#1649). A provider that cannot revoke returns
	// idp.ErrRevocationUnsupported.
	RevokeRefreshToken(ctx context.Context, slug, refreshToken string) error
	// ApplyRefreshedRoleMapping re-applies the role mapping of the provider
	// with slug to userID from the claims a successful RefreshTokens returned
	// (#1648). No claim set observed changes nothing; a provider without a
	// mapping costs no read or write.
	ApplyRefreshedRoleMapping(ctx context.Context, slug, userID string, claims *idp.Claims) error
	// ProvisionFromClaims resolves or creates a user from upstream IdP claims,
	// used by the embedded OAuth Authorization Server's login leg (issue #31).
	ProvisionFromClaims(ctx context.Context, providerName string, claims *idp.Claims) (*models.User, error)
	// RevokeUserSessions ends every cookie session of the user by bumping their
	// session epoch, and returns the new epoch so the caller can re-issue its own
	// cookie under it (#1428). API keys and MCP/OAuth tokens are not affected.
	// Returns repositories.ErrUserNotFound when the user does not exist.
	RevokeUserSessions(ctx context.Context, userID string) (int64, error)
	// HandleDevLogin creates or retrieves a dev user by email (dev env only).
	// The caller is responsible for creating the session cookie.
	HandleDevLogin(ctx context.Context, email, name string) (*models.User, error)
	// GetUserByID retrieves a user by their internal ID.
	GetUserByID(ctx context.Context, userID string) (*models.User, error)
}

// APIKeyServiceInterface defines the interface for API key operations
type APIKeyServiceInterface interface {
	// GenerateAPIKey creates a new API key with multi-integration support
	GenerateAPIKey(
		ctx context.Context, userID, name string, integrationCodes []string,
	) (*models.APIKey, string, error)
	// GenerateAPIKeyLegacy is deprecated, use GenerateAPIKey instead
	GenerateAPIKeyLegacy(
		ctx context.Context, userID, name, usageType string,
	) (*models.APIKey, string, error)
	GetAPIKeysByUserID(ctx context.Context, userID string) ([]models.APIKey, error)
	ValidateAPIKey(ctx context.Context, key string) (*models.APIKey, error)
	ValidateAPIKeyForIntegration(ctx context.Context, key, integrationCode string) (*models.APIKey, error)
	DeleteAPIKey(ctx context.Context, userID, apiKeyID string) error
}

// PromptServiceInterface defines the interface for prompt operations
type PromptServiceInterface interface {
	CreatePrompt(ctx context.Context, userID, teamID string, req *models.CreatePromptRequest) (*models.Prompt, error)
	GetPrompt(userID, teamID, promptID string) (*models.Prompt, error)
	GetPromptBySlug(userID, teamID, slug string) (*models.Prompt, error)
	ListPrompts(userID string, filters PromptFilters) (*models.PromptListResponse, error)
	UpdatePromptBySlug(
		ctx context.Context, userID, teamID, slug string, req *models.UpdatePromptRequest,
	) (*models.Prompt, error)
	UpdatePrompt(
		ctx context.Context, userID, teamID, promptID string, req *models.UpdatePromptRequest,
	) (*models.Prompt, error)
	DeletePromptBySlug(ctx context.Context, userID, teamID, slug string) error
	DeletePrompt(ctx context.Context, userID, teamID, promptID string) error
	RenderPrompt(
		userID, teamID, slug string, placeholders map[string]string, opts RenderOptions,
	) (*models.RenderPromptResponse, error)
	RenderPromptBody(teamID, body string) (string, error)
	GetPromptPlaceholders(userID, teamID, slug string) ([]string, error)
	ExtractAllPlaceholders(teamID, body string, visitedRefs map[string]bool) ([]string, error)
	GetPromptDependencies(userID, teamID, promptID string) (*models.PromptDependenciesResponse, error)
	GetPromptDependenciesBySlug(userID, teamID, slug string) (*models.PromptDependenciesResponse, error)
	GetUserLabels(userID string) ([]string, error)
	// ListPromptVersions returns the content-version history (newest-first) for a prompt
	// identified by slug. The prompt is loaded through the authorization-enforcing
	// team-scoped lookup before its versions are read.
	ListPromptVersions(userID, teamID, slug string) ([]*models.ContentVersion, error)
	// GetPromptVersion returns a single content version of a prompt by version number.
	GetPromptVersion(
		userID, teamID, slug string, versionNumber int,
	) (*models.ContentVersion, error)
	// RestorePromptVersion restores a prompt's raw Body template to the given version,
	// returning the updated prompt. origin is how the restore request arrived
	// (#1418); it is stamped on the snapshot of the pre-restore body. Nil for
	// an internal caller.
	RestorePromptVersion(
		ctx context.Context, userID, teamID, slug string, versionNumber int, origin *models.WriteOrigin,
	) (*models.Prompt, error)
}

// PromptShareServiceInterface defines the interface for prompt sharing operations
type PromptShareServiceInterface interface {
	CreateShare(userID, teamID, promptSlug string, req *models.CreateShareRequest) (*models.ShareResponse, error)
	GetShare(userID, teamID, promptSlug string) (*models.ShareResponse, error)
	DeleteShare(userID, teamID, promptSlug string) error
	GetSharedPrompt(token string, userEmail *string) (*models.SharedPromptResponse, error)
}

// ArtifactServiceInterface defines the interface for artifact operations
type ArtifactServiceInterface interface {
	CreateArtifact(ctx context.Context, userID, teamID string, req *models.CreateArtifactRequest) (*models.Artifact, error)
	GetArtifactByProjectIDAndSlug(userID, projectID, slug string) (*models.Artifact, error)
	// GetArtifactByProjectIDAndSlugInTeam retrieves an artifact scoped to a single team the user
	// belongs to, so a caller cannot reach an artifact in another of their teams via team_id.
	GetArtifactByProjectIDAndSlugInTeam(userID, teamID, projectID, slug string) (*models.Artifact, error)
	// GetArtifactByIDInTeam retrieves an artifact by id scoped to a single team the user
	// belongs to. Backs the attachment owner authorizer for owner_type="artifact".
	GetArtifactByIDInTeam(userID, teamID, artifactID string) (*models.Artifact, error)
	ListArtifacts(userID string, filters ArtifactFilters) (*models.ArtifactListResponse, error)
	ListArtifactsByProject(userID, projectID string, filters ArtifactFilters,
	) (*models.ArtifactListResponse, error)
	// ListArtifactsByProjectCrossTeam lists artifacts for a project across all teams the user owns.
	// No TeamID is required — uses user_id ownership (mirrors GetArtifactByProjectIDAndSlug semantics).
	ListArtifactsByProjectCrossTeam(userID, projectID string, filters ArtifactFilters,
	) (*models.ArtifactListResponse, error)
	UpdateArtifactByProjectIDAndSlug(
		ctx context.Context, userID, projectID, slug string, req *models.UpdateArtifactRequest,
	) (*models.Artifact, error)
	// UpdateArtifactByProjectIDAndSlugInTeam updates an artifact scoped to a single team the user
	// belongs to, enforcing the artifact lives in teamID before applying the update.
	UpdateArtifactByProjectIDAndSlugInTeam(ctx context.Context, userID, teamID, projectID, slug string,
		req *models.UpdateArtifactRequest) (*models.Artifact, error)
	// DeleteArtifactByProjectIDAndSlug resolves the artifact by team membership (not creator
	// user_id) before the delete.own/delete.any authorization check, so an Admin/Owner can
	// delete another member's artifact (#258).
	DeleteArtifactByProjectIDAndSlug(ctx context.Context, userID, teamID, projectID, slug string) error
	GetArtifactStats(userID, teamID string) (*models.ArtifactStatsResponse, error)
	// ListArtifactVersionsInTeam returns the content-version history (newest-first) for a
	// team-scoped artifact identified by project and slug.
	ListArtifactVersionsInTeam(userID, teamID, projectID, slug string) ([]*models.ContentVersion, error)
	// GetArtifactVersionInTeam returns a single content version of a team-scoped artifact.
	GetArtifactVersionInTeam(
		userID, teamID, projectID, slug string, versionNumber int,
	) (*models.ContentVersion, error)
	// RestoreArtifactVersionInTeam restores a team-scoped artifact's content to the given
	// version, returning the updated artifact. origin is how the restore request
	// arrived (#1418); it is stamped on the snapshot of the pre-restore content.
	// Nil for an internal caller.
	RestoreArtifactVersionInTeam(
		ctx context.Context, userID, teamID, projectID, slug string, versionNumber int, origin *models.WriteOrigin,
	) (*models.Artifact, error)
}

// AttachmentServiceInterface defines generic, polymorphic file-attachment
// operations keyed by (ownerType, ownerID). It validates file type and size
// limits, stores the binary in object storage, and persists metadata. It has no
// artifact-specific knowledge — owner type is a parameter — so future resources
// can adopt attachments without changing this interface.
type AttachmentServiceInterface interface {
	// Upload validates and stores a single file for the given owner, returning
	// the persisted attachment metadata.
	Upload(ctx context.Context, params UploadAttachmentParams) (*models.Attachment, error)
	// List returns all attachments for (ownerType, ownerID) plus their total size.
	List(ctx context.Context, ownerType, ownerID string) (*models.AttachmentListResponse, error)
	// Get returns a single attachment scoped to (ownerType, ownerID), or
	// repositories.ErrAttachmentNotFound.
	Get(ctx context.Context, ownerType, ownerID, attachmentID string) (*models.Attachment, error)
	// GetByIDInTeam returns a single attachment scoped to teamID only (its owner
	// is read from the stored row), for the universal attachments endpoint where
	// item operations are keyed by the attachment id. Returns
	// repositories.ErrAttachmentNotFound when no such row exists in the team.
	GetByIDInTeam(ctx context.Context, teamID, attachmentID string) (*models.Attachment, error)
	// Download opens the binary stream for an attachment. The caller must Close
	// the returned reader.
	Download(ctx context.Context, attachment *models.Attachment) (io.ReadCloser, error)
	// Delete removes a single attachment (object + metadata) scoped to
	// (ownerType, ownerID).
	Delete(ctx context.Context, ownerType, ownerID, attachmentID string) error
	// DeleteAllForOwner removes every attachment (objects + metadata) for an
	// owner. Mirrors EmbeddingService.DeleteEmbeddingsByEntity; called from the
	// owning resource's delete path.
	DeleteAllForOwner(ctx context.Context, ownerType, ownerID string) error
}

// StatusCatalogServiceInterface answers which statuses a team may use for a
// resource type (epic #1263): the type's system statuses, defined in Go, plus
// the rows of its organization (#1760) and its own in `team_statuses`. It is read-only and authorizes
// nothing -- whether the caller may see the team is the caller's concern --
// and every method returns ErrStatusResourceTypeUnsupported for a resource
// type that has no status catalog.
type StatusCatalogServiceInterface interface {
	// List returns the catalog for (teamID, resourceType): the system statuses
	// in their declared order, then the organization's custom statuses, then the
	// team's.
	List(ctx context.Context, teamID, resourceType string) ([]CatalogStatus, error)
	// IsAllowed reports whether status is in that catalog. An empty status is
	// not: "not supplied" is the caller's to default.
	IsAllowed(ctx context.Context, teamID, resourceType, status string) (bool, error)
	// AllowedSlugs returns the catalog's slugs, in List order.
	AllowedSlugs(ctx context.Context, teamID, resourceType string) ([]string, error)
	// ConfirmCustom reports whether status can still be stored on a resource
	// of (teamID, resourceType), and is meant to be asked AFTER the write that
	// stored it (#1332). A system status is confirmed without a query. A
	// custom one costs a locking read that waits out a concurrent delete of
	// that status, so the answer is false exactly when the delete's
	// reassignment may have missed the write.
	ConfirmCustom(ctx context.Context, teamID, resourceType, status string) (bool, error)
	// ReassignDeleted moves the resource off a status ConfirmCustom reported
	// gone and returns the status it now carries: the default of its type.
	ReassignDeleted(
		ctx context.Context, teamID, resourceType, resourceID, status string,
	) (string, error)
}

// TypeServiceInterface defines the resource-type-agnostic, team-customizable
// type taxonomy operations. System defaults are global and read-only; custom
// types belong to a team. It has no artifact-specific knowledge in its
// signatures — resourceType is a parameter — so future resources can adopt
// custom types without changing this interface.
type TypeServiceInterface interface {
	// List returns every type visible to the team for resourceType: the global
	// system defaults, then its organization's types, then its own.
	List(ctx context.Context, teamID, resourceType string) ([]models.Type, error)
	// CreateCustom validates and creates a team-owned custom type. It returns a
	// validation sentinel (ErrType*) for bad input, or
	// repositories.ErrTypeAlreadyExists when the slug collides with a global
	// default or an existing team type, as repositories.ErrTypeInOrganization
	// when it collides with a type of the team's organization.
	CreateCustom(ctx context.Context, params CreateTypeParams) (*models.Type, error)
	// Delete removes a team-owned custom type by id and atomically reassigns the
	// resources that referenced it to the resource's system default. It returns
	// repositories.ErrTypeNotFound when the id does not match a deletable
	// (non-system, team-owned) row, and a *repositories.LockedResourcesError,
	// changing nothing, while a locked artifact uses the type.
	Delete(ctx context.Context, teamID, id string) error
	// ValidateType reports whether (resourceType, slug) is a type visible to the
	// team — a global default, or a custom type of its organization or its own.
	ValidateType(ctx context.Context, teamID, resourceType, slug string) (bool, error)
	// CopyFromTeam merges another team's custom types into params.TeamID and
	// returns what was added and what was skipped (epic #827).
	//
	// It authorizes both teams through AuthorizeCrossTeamCopy, destination
	// first, and is the only TypeService operation that does — the rest rely on
	// the tenancy middleware, which never sees the source team. Global system
	// defaults and the types of the source's organization are excluded from the
	// source set, a slug the destination already
	// uses is skipped rather than failing the copy, and the whole action writes
	// exactly one team-settings audit entry.
	//
	// It returns ErrCopySourceRequired or ErrCopySourceIsDestination for a bad
	// source, and an ErrPermissionDenied-wrapped error — identical for either
	// team — when the caller is not a member of both.
	CopyFromTeam(ctx context.Context, params CopyTypesParams) (*CopyTypesResult, error)
}

// CopyTypesParams carries the inputs for a cross-team custom-types copy.
// TeamID is the DESTINATION; SourceTeamID is where the types come from.
type CopyTypesParams struct {
	TeamID       string
	SourceTeamID string
	UserID       string
}

// SkippedType names a source type the copy left alone because the destination
// already has that slug for the resource.
type SkippedType struct {
	ResourceType string
	Slug         string
}

// CopyTypesResult reports the outcome of a cross-team custom-types copy. Both
// slices are always non-nil, so a caller can serialize them as JSON arrays
// without a nil check.
type CopyTypesResult struct {
	// Added holds the rows created in the destination team — the destination's
	// own ids and timestamps, not the source's.
	Added []models.Type
	// Skipped holds the source types whose slug was already taken.
	Skipped []SkippedType
}

// CreateTypeParams carries the inputs for creating a team-owned custom type.
type CreateTypeParams struct {
	TeamID       string
	UserID       string
	ResourceType string
	Slug         string
	Name         string
}

// EmbeddingProviderServiceInterface defines the interface for embedding provider operations
type EmbeddingProviderServiceInterface interface {
	CreateEmbeddingProvider(ctx context.Context, teamID, userID string, req models.CreateEmbeddingProviderRequest,
	) (*models.EmbeddingProvider, error)
	GetEmbeddingProvidersByTeamID(ctx context.Context, teamID string,
	) ([]models.EmbeddingProviderResponse, error)
	GetEmbeddingProvider(ctx context.Context, teamID, providerID string,
	) (*models.EmbeddingProviderResponse, error)
	UpdateEmbeddingProvider(ctx context.Context, teamID, userID, providerID string,
		req models.UpdateEmbeddingProviderRequest) (*models.EmbeddingProvider, error)
	DeleteEmbeddingProvider(ctx context.Context, teamID, userID, providerID string) error
	GetDefaultEmbeddingProvider(ctx context.Context, teamID string) (*models.EmbeddingProvider, error)
	// ValidateEmbeddingProvider probes a caller-supplied base_url, so it takes
	// teamID/userID: it is authorized like a mutation and SSRF-guarded (#464).
	ValidateEmbeddingProvider(ctx context.Context, teamID, userID string,
		req models.ValidateEmbeddingProviderRequest,
	) (*models.ValidateEmbeddingProviderResponse, error)
	// ResolveActiveProvider resolves a team's embedding provider used by the
	// embedding pipeline (document + query embedding). Returns (nil, nil) when the
	// team has none configured so embedding silently no-ops. See
	// ActiveEmbeddingProviderResolver.
	ResolveActiveProvider(ctx context.Context, teamID string) (*ResolvedEmbeddingProvider, error)
	// CopyFromTeam copies one provider out of another team into this one (#831,
	// epic #827), moving the stored API key as ciphertext and never decrypting
	// it. Authorized with authz.TeamUpdate on BOTH teams, destination first.
	//
	// The copy is always written non-default, which is NOT the same as inert —
	// see CopyEmbeddingProviderActivation for the verdict it returns.
	CopyFromTeam(ctx context.Context, params CopyEmbeddingProviderParams,
	) (*CopyEmbeddingProviderResult, error)
}

// CopyEmbeddingProviderParams is the input to
// EmbeddingProviderServiceInterface.CopyFromTeam (#831, epic #827).
//
// TeamID is the DESTINATION — the team named in the URL — and SourceTeamID the
// team the provider is read from. Every pointer field is an optional override of
// the source row's value; nil means "copy the source's".
type CopyEmbeddingProviderParams struct {
	TeamID           string
	SourceTeamID     string
	SourceProviderID string
	UserID           string

	Name                  *string
	ProviderType          *string
	Model                 *string
	BaseURL               *string
	ChunkSize             *int
	ChunkOverlap          *int
	Concurrency           *int
	BatchSize             *int
	RequestTimeoutSeconds *int
	QueryPrefix           *string
	DocumentPrefix        *string
	Configuration         *map[string]interface{}
}

// CopyEmbeddingProviderActivation reports what a copy did to the destination
// team's search (#831).
//
// A copy is always written is_default = false, but the active provider is
// resolved as "the default-flagged one, else the most recently updated one"
// (EmbeddingProviderRepository.GetActiveProvider), so a non-default copy becomes
// active the moment the destination team has no default set. Mixing embedding
// models across one vector index raises no error — it just degrades search — so
// this verdict is the only signal that anything happened.
type CopyEmbeddingProviderActivation struct {
	// BecomesActive is true when the copy is now the provider the embedding
	// pipeline will use for this team.
	BecomesActive bool
	// DisplacedModel is the model that was active before the copy, when the copy
	// displaced it. Nil when the copy did not become active, or the team had no
	// provider at all. It may equal the copy's own model.
	DisplacedModel *string
	// DisplacedEmbeddedResources is how many of the team's resources hold an
	// embedding under DisplacedModel — the vectors that stop matching new queries
	// until the team re-embeds.
	DisplacedEmbeddedResources int64
	// ModelChanged reports whether the copy actually moved the team to a
	// different embedding model. It is what decides whether a re-embed must WIPE
	// the stored vectors (incomparable) or merely fill gaps, and is deliberately
	// not part of the API payload: the caller reads the two fields it is derived
	// from.
	ModelChanged bool
}

// CopyEmbeddingProviderResult is what CopyFromTeam returns: the row it created
// plus the activation verdict.
type CopyEmbeddingProviderResult struct {
	Provider   *models.EmbeddingProvider
	Activation CopyEmbeddingProviderActivation
}

// ModelProviderServiceInterface defines the interface for model provider
// operations (per-team, bring-your-own OpenAI-compatible LLM config). Issue #110
// ships only config storage + a validate probe; no runtime consumer is wired.
// GitHubAppConfigServiceInterface owns a team's own GitHub App credentials
// (#478). Every mutating method is gated on authz.TeamSettingsUpdate
// (owner/admin) -- an App registration is team configuration, not team identity
// -- and so is ValidateAppConfig, which makes the server perform an
// authenticated outbound call on the team's behalf.
type GitHubAppConfigServiceInterface interface {
	// CreateAppConfig registers the team's App. The webhook secret is generated
	// server-side and disclosed exactly once, in the returned payload.
	CreateAppConfig(ctx context.Context, teamID, userID string,
		req models.CreateGitHubAppConfigRequest) (*models.GitHubAppConfigCreated, error)
	// GetAppConfig returns the config with has_* masks in place of secrets.
	GetAppConfig(ctx context.Context, teamID string) (*models.GitHubAppConfigResponse, error)
	UpdateAppConfig(ctx context.Context, teamID, userID string,
		req models.UpdateGitHubAppConfigRequest) (*models.GitHubAppConfigResponse, error)
	DeleteAppConfig(ctx context.Context, teamID, userID string) error
	// ValidateAppConfig proves the stored credentials work by calling GET /app.
	// A failed probe is reported in the response body, not as an error.
	ValidateAppConfig(ctx context.Context, teamID, userID string,
	) (*models.ValidateGitHubAppResponse, error)
	RotateWebhookToken(ctx context.Context, teamID, userID string,
	) (*models.GitHubAppConfigResponse, error)
	// ResolveWebhookToken maps an inbound webhook token to its App and secret.
	// Unauthenticated by design: the public webhook route has no session, so the
	// token routes and the secret authenticates.
	ResolveWebhookToken(ctx context.Context, token string) (*WebhookDeliveryTarget, error)
	// RotateWebhookSecret is the recovery path for a lost webhook secret, which
	// is never readable after its one disclosure.
	RotateWebhookSecret(ctx context.Context, teamID, userID string,
	) (*models.GitHubAppConfigCreated, error)
}

type ModelProviderServiceInterface interface {
	CreateModelProvider(ctx context.Context, teamID, userID string, req models.CreateModelProviderRequest,
	) (*models.ModelProvider, error)
	// GetModelProvidersByTeamID returns the team's own providers only.
	GetModelProvidersByTeamID(ctx context.Context, teamID string,
	) ([]models.ModelProviderResponse, error)
	// ListForTeam returns the team's own providers and then its organization's,
	// marked as inherited and without their base URL and configuration (#1754).
	ListForTeam(ctx context.Context, teamID string) ([]models.ModelProviderResponse, error)
	// GetModelProvider returns one provider of that list. Every failure is
	// ErrModelProviderNotFound; it also wraps repositories.ErrModelProviderNotFound
	// when the provider is missing rather than unreadable.
	GetModelProvider(ctx context.Context, teamID, providerID string,
	) (*models.ModelProviderResponse, error)
	UpdateModelProvider(ctx context.Context, teamID, userID, providerID string,
		req models.UpdateModelProviderRequest) (*models.ModelProvider, error)
	DeleteModelProvider(ctx context.Context, teamID, userID, providerID string) error
	GetDefaultModelProvider(ctx context.Context, teamID string) (*models.ModelProvider, error)
	// ValidateModelProvider probes a caller-supplied base_url, so it takes
	// teamID/userID: it is authorized like a mutation and SSRF-guarded (#464).
	ValidateModelProvider(ctx context.Context, teamID, userID string,
		req models.ValidateModelProviderRequest,
	) (*models.ValidateModelProviderResponse, error)
	// ListProviderModels lists a provider's models from inline connection details
	// (#1070). Authorized and SSRF-guarded exactly like ValidateModelProvider; a
	// blank api_key with a provider_id reuses that provider's stored key, and an
	// unknown provider_id is ErrModelProviderNotFound, also when it is a provider
	// of the team's organization.
	ListProviderModels(ctx context.Context, teamID, userID string,
		req models.ListProviderModelsRequest,
	) (*models.ProviderModelList, error)
	// CopyFromTeam copies one provider out of another team into this one,
	// credential included (#830, epic #827). The stored ciphertext is moved
	// across without being decrypted, and exactly one team-settings audit entry
	// is written.
	//
	// It returns ErrCopySourceRequired or ErrCopySourceIsDestination for a bad
	// source, an ErrPermissionDenied-wrapped error — identical for either team —
	// when the caller cannot manage provider settings in both,
	// ErrModelProviderNotFound when the source team has no such provider, and
	// ErrModelProviderAlreadyExists when a caller-supplied name is taken.
	CopyFromTeam(ctx context.Context, params CopyModelProviderParams,
	) (*models.ModelProvider, error)
}

// CopyModelProviderParams carries the inputs for a cross-team model-provider
// copy. TeamID is the DESTINATION; SourceTeamID/SourceProviderID identify the
// row being copied.
//
// Every field from Name down is an OPTIONAL override of the source row's value:
// nil copies the source verbatim. NameGenerated is not a field — an omitted
// Name is what licenses the service to disambiguate with a "(copy N)" suffix,
// whereas a supplied one is used verbatim and collides as
// ErrModelProviderAlreadyExists.
type CopyModelProviderParams struct {
	TeamID           string
	SourceTeamID     string
	SourceProviderID string
	UserID           string

	Name          *string
	ProviderType  *string
	Model         *string
	BaseURL       *string
	Configuration *map[string]interface{}
}

// InstanceEmailProviderServiceInterface defines the operations on the
// instance's own outbound email provider (#1188, epic #1185).
//
// There is no authorization inside: instance-admin gating is the admin route
// middleware (epic decision 6). actorUserID is used only for the audit entry
// and as the default test recipient.
type InstanceEmailProviderServiceInterface interface {
	// Get returns the effective configuration. It never reports not-found: an
	// unconfigured instance is Configured false. It never returns the secret.
	Get(ctx context.Context) (*models.InstanceEmailProviderEffective, error)
	// Upsert validates, encrypts and stores the configuration and appends one
	// redacted audit entry. An omitted secret keeps the stored one when the
	// provider type is unchanged; a type change requires a new secret, except
	// onto SMTP, where an omitted secret is an unauthenticated relay (#1208).
	Upsert(ctx context.Context, actorUserID string,
		req models.UpsertInstanceEmailProviderRequest) (*models.InstanceEmailProviderEffective, error)
	// Delete removes the configuration and appends one redacted audit entry.
	// Deleting when nothing is stored writes no entry and returns
	// repositories.ErrInstanceEmailProviderNotFound.
	Delete(ctx context.Context, actorUserID string) error
	// Test sends a test message with the submitted configuration, or the stored
	// one when the request carries none. A build or delivery failure is
	// reported in the result, not as an error.
	Test(ctx context.Context, actorUserID string,
		req models.TestInstanceEmailProviderRequest) (*models.TeamEmailProviderTestResult, error)
}

// TeamEmailProviderServiceInterface defines the operations on a team's own
// outbound email provider (#502, epic #499).
//
// Upsert, Delete and Test are authorized with authz.TeamUpdate before any
// repository or network access; Get is not role-gated (team membership is checked
// by middleware and the secret never leaves the server).
type TeamEmailProviderServiceInterface interface {
	// Get returns the team's provider, or repositories.ErrTeamEmailProviderNotFound
	// when the team inherits the instance provider.
	Get(ctx context.Context, userID, teamID string) (*models.TeamEmailProvider, error)
	// GetEffective reports the configuration in force — the team's own provider
	// or the instance fallback. It never reports not-found: inheriting the
	// instance provider is a valid state, not an absence.
	GetEffective(ctx context.Context, userID, teamID string) (*models.TeamEmailProviderEffective, error)
	// Upsert validates, encrypts and stores the team's provider. An omitted
	// secret keeps the stored one; an empty secret is a validation error.
	Upsert(ctx context.Context, userID, teamID string,
		req models.UpsertTeamEmailProviderRequest) (*models.TeamEmailProvider, error)
	// EffectiveFromProvider builds the effective view from a row the caller
	// already holds, so a write can describe its own result without re-reading.
	EffectiveFromProvider(provider *models.TeamEmailProvider) *models.TeamEmailProviderEffective
	// Delete removes the team's provider, reverting it to the instance provider.
	Delete(ctx context.Context, userID, teamID string) error
	// Test sends a real message using the configuration in the request rather
	// than the stored row, so credentials can be verified before saving. The
	// recipient is always the acting user's own account email — never
	// caller-supplied — and a delivery failure is reported in the result, not as
	// an error.
	Test(ctx context.Context, userID, teamID string,
		req models.TestTeamEmailProviderRequest) (*models.TeamEmailProviderTestResult, error)
}

// EmailServiceInterface defines the interface for email operations
type EmailServiceInterface interface {
	// SendSupportRequest is instance mail by design: /api/v1/support has no team
	// context, and support correspondence belongs to the operator, so it always
	// sends from the instance provider and takes no team ID.
	SendSupportRequest(ctx context.Context, userName, userEmail string, req *models.SupportRequest) error
	// SendTeamInvitation sends as the inviting team when it has its own provider.
	SendTeamInvitation(ctx context.Context, teamID string,
		invitation *models.TeamInvitation, teamName, inviterName string) error
	// SendOrganizationInvitation sends from the instance: an organization has no
	// email provider of its own. teamNames are the teams the invitee joins.
	SendOrganizationInvitation(ctx context.Context, invitation *models.OrganizationInvitation,
		organizationName, inviterName string, teamNames []string) error
	// SendNotificationEmail sends a transactional notification email on behalf of
	// teamID; an empty teamID resolves to the instance sender.
	SendNotificationEmail(ctx context.Context, teamID, to, subject, htmlBody string) error
}

// AgentServiceInterface defines the interface for agent operations
type AgentServiceInterface interface {
	CreateAgent(ctx context.Context, userID, teamID string, req *models.CreateAgentRequest) (*models.Agent, error)
	GetAgentByID(ctx context.Context, userID, teamID, agentID string) (*models.Agent, error)
	ListAgents(ctx context.Context, userID string, filters AgentFilters) (*models.AgentListResponse, error)
	UpdateAgent(ctx context.Context, userID, teamID, agentID string, req *models.UpdateAgentRequest,
	) (*models.Agent, error)
	UpdateAgentCredentials(ctx context.Context, userID, teamID, agentID string,
		req *models.UpdateAgentCredentialsRequest) error
	DeleteAgent(ctx context.Context, userID, teamID, agentID string) error
	GetAgentStats(ctx context.Context, userID, teamID string) (*models.AgentStatsResponse, error)
	StartExecution(ctx context.Context, userID, teamID, agentID string, req *models.CreateAgentExecutionRequest,
	) (*models.AgentExecution, error)
	CompleteExecution(ctx context.Context, userID, executionID string, req *models.UpdateAgentExecutionRequest,
	) (*models.AgentExecution, error)
	GetExecution(ctx context.Context, userID, executionID string) (*models.AgentExecution, error)
	ListExecutions(ctx context.Context, userID string, filters AgentExecutionFilters,
	) ([]models.AgentExecution, int, error)
}

// EncryptionServiceInterface defines the interface for encryption operations
type EncryptionServiceInterface interface {
	Encrypt(plaintext string) (string, error)
	Decrypt(ciphertext string) (string, error)
}

// MemoryServiceInterface defines the interface for memory operations
type MemoryServiceInterface interface {
	CreateMemory(ctx context.Context, userID, teamID string, req *models.CreateMemoryRequest) (*models.Memory, error)
	GetMemory(userID, teamID, memoryID string) (*models.Memory, error)
	ListMemories(userID string, filters MemoryFilters) (*models.MemoryListResponse, error)
	UpdateMemory(
		ctx context.Context, userID, teamID, memoryID string, req *models.UpdateMemoryRequest,
	) (*models.Memory, error)
	DeleteMemory(ctx context.Context, userID, teamID, memoryID string) error
	// ListMemoryVersions returns the content-version history (newest-first) for a memory
	// identified by id. The memory is loaded through the authorization-enforcing
	// team-scoped lookup before its versions are read.
	ListMemoryVersions(userID, teamID, memoryID string) ([]*models.ContentVersion, error)
	// GetMemoryVersion returns a single content version of a memory by version number.
	GetMemoryVersion(
		userID, teamID, memoryID string, versionNumber int,
	) (*models.ContentVersion, error)
	// RestoreMemoryVersion restores a memory's text to the given version, returning the
	// updated memory. origin is how the restore request arrived (#1418); it is
	// stamped on the snapshot of the pre-restore text. Nil for an internal caller.
	RestoreMemoryVersion(
		ctx context.Context, userID, teamID, memoryID string, versionNumber int, origin *models.WriteOrigin,
	) (*models.Memory, error)
}

// PromptGalleryServiceInterface defines the interface for prompt gallery operations
type PromptGalleryServiceInterface interface {
	GetCategories() ([]models.PromptGalleryCategory, error)
	ListPrompts(category, search string, tags []string, page, limit int) (*models.PromptGalleryListResponse, error)
	GetPromptByID(promptID string) (*models.PromptGalleryTemplate, error)
	TrackPromptUsage(userID string, req *models.PromptGalleryUsageRequest) error
}

// UsageAndGrowthGetter defines the interface for back office operations
type UsageAndGrowthGetter interface {
	GetUsageAndGrowth(ctx context.Context, fromDate, toDate *time.Time) (*models.UsageAndGrowthResponse, error)
}

// BlueprintServiceInterface defines the interface for blueprint operations
type BlueprintServiceInterface interface {
	CreateBlueprint(
		ctx context.Context, userID, teamID string, req *models.CreateBlueprintRequest,
	) (*models.Blueprint, error)
	// GetBlueprintByProjectIDAndSlugInTeam retrieves a blueprint scoped to a single team the user
	// belongs to (by membership, not creator user_id), so any member can open it (#258).
	GetBlueprintByProjectIDAndSlugInTeam(userID, teamID, projectID, slug string) (*models.Blueprint, error)
	GetBlueprintByIDInTeam(userID, teamID, blueprintID string) (*models.Blueprint, error)
	ListBlueprints(userID string, filters BlueprintFilters) (*models.BlueprintListResponse, error)
	ListBlueprintsByProject(userID, projectID string, filters BlueprintFilters,
	) (*models.BlueprintListResponse, error)
	// UpdateBlueprintByProjectIDAndSlugInTeam updates a blueprint scoped to a single team the user
	// belongs to, so resource.update.any (D1) reaches the update path for a non-creator member (#258).
	UpdateBlueprintByProjectIDAndSlugInTeam(ctx context.Context, userID, teamID, projectID, slug string,
		req *models.UpdateBlueprintRequest) (*models.Blueprint, error)
	// DeleteBlueprintByProjectIDAndSlug resolves the blueprint by team membership (not creator
	// user_id) before the delete.own/delete.any authorization check, so an Admin/Owner can
	// delete another member's blueprint (#258).
	DeleteBlueprintByProjectIDAndSlug(ctx context.Context, userID, teamID, projectID, slug string) error
	GetBlueprintStats(userID string) (*models.BlueprintStatsResponse, error)
	// ListBlueprintVersionsInTeam returns the content-version history (newest-first) for a
	// team-scoped blueprint identified by project and slug. The blueprint is loaded through the
	// team-membership lookup before its versions are read, so any member can view them (#258).
	ListBlueprintVersionsInTeam(userID, teamID, projectID, slug string) ([]*models.ContentVersion, error)
	// GetBlueprintVersionInTeam returns a single content version of a team-scoped blueprint.
	GetBlueprintVersionInTeam(
		userID, teamID, projectID, slug string, versionNumber int,
	) (*models.ContentVersion, error)
	// RestoreBlueprintVersionInTeam restores a team-scoped blueprint's content to the given
	// version, returning the updated blueprint. origin is how the restore request
	// arrived (#1418); it is stamped on the snapshot of the pre-restore content.
	// Nil for an internal caller.
	RestoreBlueprintVersionInTeam(
		ctx context.Context, userID, teamID, projectID, slug string, versionNumber int, origin *models.WriteOrigin,
	) (*models.Blueprint, error)
}

// UserPreferencesServiceInterface defines the interface for user preferences operations
type UserPreferencesServiceInterface interface {
	GetPreferences(ctx context.Context, userID string) (*models.PreferencesResponse, error)
	UpdatePreferences(
		ctx context.Context,
		userID string,
		req models.UpdatePreferencesRequest,
	) (*models.PreferencesResponse, error)
	// GetAdminSavedFilters returns the caller's saved filter presets for one
	// admin list and the version to send back when replacing them (#1147).
	GetAdminSavedFilters(
		ctx context.Context, userID, list string,
	) ([]models.AdminSavedFilterPreset, int64, error)
	// ReplaceAdminSavedFilters validates and replaces the caller's presets for
	// one admin list. Invalid input returns *ErrAdminSavedFiltersInvalid; a stale
	// version returns repositories.ErrUserPreferencesVersionConflict.
	ReplaceAdminSavedFilters(
		ctx context.Context, userID, list string, presets []models.AdminSavedFilterPreset, expectedVersion int64,
	) ([]models.AdminSavedFilterPreset, int64, error)
}

// TeamServiceInterface defines the interface for team operations
type TeamServiceInterface interface {
	CreateDefaultTeam(ctx context.Context, userID string) (*models.Team, error)
	GetTeamByOwnerID(ctx context.Context, ownerID string) (*models.Team, error)
	// CreateTeam creates a team in an organization where the user holds
	// org.team.create. It returns ErrOrganizationRequired when the request has to
	// name one, and repositories.ErrOrganizationMemberNotFound when the requested
	// owner is not a member of it.
	CreateTeam(ctx context.Context, userID string, req *models.CreateTeamRequest) (*models.Team, error)
	// ListOrganizationTeams returns a page of the organization's teams, without
	// private workspaces, and how many match. It requires org.team.manage.
	ListOrganizationTeams(
		ctx context.Context, userID, organizationID string, filter repositories.OrganizationTeamFilter,
	) ([]models.OrganizationTeam, int, error)
	GetTeam(ctx context.Context, userID, teamID string) (*models.Team, error)
	UpdateTeam(ctx context.Context, userID, teamID string, req *models.UpdateTeamRequest) (*models.Team, error)
	DeleteTeam(ctx context.Context, userID, teamID string) error
	ListTeams(ctx context.Context, userID string, page, pageSize int) (*models.TeamListResponse, error)
	IsUserMemberOfTeam(ctx context.Context, userID, teamID string) (bool, error)
	GetTeamMembers(ctx context.Context, userID, teamID string, page, pageSize int) (*models.TeamMembersListResponse, error)
	// AddTeamMembers adds members of the team's organization to the team, as
	// member or admin, and notifies them. Either all of them are added or nobody:
	// repositories.ErrOrganizationMemberNotFound when someone is not in the
	// organization, repositories.ErrTeamMemberExists when someone is in the team
	// already. Private workspaces are refused.
	AddTeamMembers(
		ctx context.Context, userID, teamID string, targetUserIDs []string, role models.TeamMemberRole,
	) ([]models.TeamMemberDetail, error)
	RemoveTeamMember(ctx context.Context, userID, teamID, memberUserID string) error
	// UpdateMemberRole changes targetUserID's role between member and admin.
	// Admin+; the team owner's role cannot be changed and owner cannot be
	// assigned (use TransferOwnership).
	UpdateMemberRole(
		ctx context.Context, userID, teamID, targetUserID string, newRole models.TeamMemberRole,
	) (*models.TeamMemberDetail, error)
	// TransferOwnership makes newOwnerID the team owner and demotes the caller
	// to admin, transactionally. Owner-only; the target must be a member and
	// personal workspaces are excluded.
	TransferOwnership(ctx context.Context, userID, teamID, newOwnerID string) (*models.Team, error)
	// GetTeamStats returns team-wide resource counts (projects, prompts, artifacts,
	// blueprints, memories, feed_items). Team membership is validated by the caller.
	GetTeamStats(ctx context.Context, teamID string) (*models.TeamStatsResponse, error)
	// GetTeamResourceCreationMetrics returns sparse per-day creation counts per
	// resource type (prompts, artifacts, blueprints, memories, projects) for the
	// team, counting rows created at or after `since`. The handler zero-fills it.
	GetTeamResourceCreationMetrics(
		ctx context.Context, teamID string, since time.Time,
	) ([]models.TeamResourceCreationCount, error)
	// GetTeamFeedCreationMetrics returns sparse per-day creation counts for feeds
	// and feed_items belonging to the team, counting rows created at or after
	// `since`. The handler zero-fills it into a continuous daily series.
	GetTeamFeedCreationMetrics(
		ctx context.Context, teamID string, since time.Time,
	) ([]models.TeamFeedCreationCount, error)
}

// ProjectServiceInterface defines the interface for project operations
type ProjectServiceInterface interface {
	CreateProject(ctx context.Context, userID, teamID string, req *models.CreateProjectRequest) (*models.Project, error)
	GetProjectBySlug(teamID, userID, slug string) (*models.Project, error)
	// GetProjectBySlugOrID resolves ref as a slug, falling back to a project ID
	// within teamID when no slug matches and ref is a UUID.
	GetProjectBySlugOrID(teamID, userID, ref string) (*models.Project, error)
	ListProjects(userID string, filters ProjectFilters) (*models.ProjectListResponse, error)
	UpdateProject(
		ctx context.Context, teamID, userID, slug string, req *models.UpdateProjectRequest,
	) (*models.Project, error)
	// DeleteProject deletes the project and, by cascade, every resource in it.
	// It returns a *repositories.LockedResourcesError, deleting nothing, while
	// the project holds a locked prompt, blueprint or artifact.
	DeleteProject(ctx context.Context, teamID, userID, slug string) error
	// GetProjectStats returns resource counts for the project identified by teamID + slug.
	GetProjectStats(teamID, userID, slug string) (*models.ProjectStatsResponse, error)
	// GetProjectResourceCreationMetrics returns sparse per-day creation counts per
	// resource type (prompts, artifacts, blueprints, memories) for the project,
	// counting rows created at or after `since`. The handler zero-fills the result.
	GetProjectResourceCreationMetrics(
		teamID, userID, slug string, since time.Time,
	) ([]models.ProjectResourceCreationCount, error)
}

// ProjectFilters represents filters for project queries
type ProjectFilters struct {
	Search    string
	SortBy    string
	SortOrder string
	TeamID    string
	Page      int
	Limit     int
}

// FeedServiceInterface defines the interface for feed operations
type FeedServiceInterface interface {
	CreateFeed(ctx context.Context, userID, teamID string, req *models.CreateFeedRequest) (*models.Feed, error)
	GetFeed(ctx context.Context, userID, teamID, feedID string) (*models.Feed, error)
	ListFeeds(ctx context.Context, userID string, filters FeedFilters) (*models.FeedListResponse, error)
	// ListFeedsForMCP returns feeds enriched with last_post_at for the MCP list-feeds tool.
	// It does NOT alter the REST API response shape.
	ListFeedsForMCP(ctx context.Context, userID string, filters FeedFilters) (*models.MCPFeedListResponse, error)
	UpdateFeed(ctx context.Context, userID, teamID, feedID string, req *models.UpdateFeedRequest) (*models.Feed, error)
	DeleteFeed(ctx context.Context, userID, teamID, feedID string) error
}

// FeedItemServiceInterface defines the interface for feed item operations
type FeedItemServiceInterface interface {
	CreateFeedItem(
		ctx context.Context, userID, teamID, feedID string, req *models.CreateFeedItemRequest,
	) (*models.FeedItem, error)
	GetFeedItem(ctx context.Context, userID, teamID, itemID string) (*models.FeedItem, error)
	ListFeedItems(ctx context.Context, userID string, filters FeedItemFilters) (*models.FeedItemListResponse, error)
	ArchiveFeedItem(ctx context.Context, userID, teamID, itemID string) error
	UnarchiveFeedItem(ctx context.Context, userID, teamID, itemID string) error
	DeleteFeedItem(ctx context.Context, userID, teamID, itemID string) error
	// EnrichWithReplyCounts annotates each FeedItem in the slice with its reply count.
	// A single bulk COUNT query is used to avoid N+1 queries.
	EnrichWithReplyCounts(ctx context.Context, teamID string, items []models.FeedItem) ([]models.FeedItem, error)
}

// FeedItemReplyServiceInterface defines the interface for feed item reply operations
type FeedItemReplyServiceInterface interface {
	CreateReply(
		ctx context.Context, userID, teamID, feedItemID string, req *models.CreateFeedItemReplyRequest,
	) (*models.FeedItemReply, error)
	GetReply(ctx context.Context, userID, teamID, replyID string) (*models.FeedItemReply, error)
	ListReplies(
		ctx context.Context, userID, teamID, feedItemID string, page, limit int,
	) (*models.FeedItemReplyListResponse, error)
	// ListReplyPosters returns the (reply_id, posted_by_user_id) pairs for every reply on
	// feedItemID, after verifying team membership. Used by the delete handler to clean up
	// each reply's embedding row (keyed by its poster) before a feed item is hard-deleted.
	ListReplyPosters(
		ctx context.Context, userID, teamID, feedItemID string,
	) ([]repositories.FeedItemReplyPoster, error)
}

// CommentServiceInterface is the service surface for team-visible resource
// comments (issue #273). Create is open to any team member; Update is strictly
// author-only (no role may edit another's comment); Delete is own-vs-any
// (members delete their own, Admin+ delete any). Comments are never embedded or
// exposed over MCP by construction.
type CommentServiceInterface interface {
	// Create adds a comment on a resource, after checking the caller may create
	// resources in the team and that the target resource exists in the team.
	Create(
		ctx context.Context, userID, teamID string, req *models.CreateCommentRequest,
	) (*models.Comment, error)
	// Update edits a comment's content. Only the comment's author may edit it.
	Update(
		ctx context.Context, userID, teamID, commentID string, req *models.UpdateCommentRequest,
	) (*models.Comment, error)
	// Delete removes a comment: the author may delete their own; Admin/Owner may
	// delete any comment in the team.
	Delete(ctx context.Context, userID, teamID, commentID string) error
	// ListByResource returns a page of a resource's comments, newest-first, for a
	// team member.
	ListByResource(
		ctx context.Context, userID, teamID, resourceType, resourceID string, page, limit int,
	) (*models.CommentListResponse, error)
	// ListRecentByTeam returns the team's most recent comment activity, each row
	// enriched with its resource's resolved title and link fields.
	ListRecentByTeam(
		ctx context.Context, userID, teamID string, limit int,
	) ([]models.CommentActivity, error)
}

// RelationServiceInterface is the typed-resource-relations service: it creates,
// confirms, deletes, and lists directed edges between the four resource types,
// authorizing every mutation through the AuthorizationService and validating
// endpoint types, self-links, and same-project constraints.
type RelationServiceInterface interface {
	// Create adds a typed edge between two resources, after validating the
	// endpoint types against the relation-type matrix, rejecting self-links and
	// cross-project links, checking the caller may create resources in the team,
	// and confirming both endpoints exist. Creation is idempotent: a duplicate
	// edge returns the existing row. The bool reports whether a new edge was
	// created (true) or an existing one was returned (false), so the REST layer
	// can answer 201 vs 200. The edge's initial status follows the tiered-trust
	// rule (see models.InitialRelationStatus).
	Create(
		ctx context.Context, userID, teamID string, req *models.CreateRelationRequest,
	) (*models.Relation, bool, error)
	// Confirm flips a suggested edge to confirmed (recording the caller), after
	// checking the caller may update any resource. Confirming an already-confirmed
	// edge returns ErrRelationAlreadyConfirmed.
	Confirm(ctx context.Context, userID, teamID, relationID string) (*models.Relation, error)
	// Delete removes an edge: the creator may delete their own; Admin/Owner may
	// delete any edge in the team (own-vs-any).
	Delete(ctx context.Context, userID, teamID, relationID string) error
	// ListByResource returns a page of the relations touching a resource (both
	// directions), newest-first, for a team member.
	ListByResource(
		ctx context.Context, userID, teamID, resourceType, resourceID string, page, limit int,
	) (*models.RelationListResponse, error)
}

// FeedFilters represents filters for feed service queries
type FeedFilters struct {
	TeamID string
	Search string
	Page   int
	Limit  int
}

// FeedItemFilters represents filters for feed item service queries
type FeedItemFilters struct {
	TeamID          string
	FeedID          *string
	ProjectID       *string
	AIAssistantName *string
	Archived        *bool
	Search          string
	Page            int
	Limit           int
}

// ProjectMigrationServiceInterface defines the interface for project resource migration operations.
type ProjectMigrationServiceInterface interface {
	// GetInventory returns the count and list of all resources in the given project.
	GetInventory(ctx context.Context, userID, teamID, projectID string) (*projectmigration.MigrationInventory, error)
	// Migrate moves the selected resources from sourceProjectID to req.DestinationProjectID
	// within the same team. The operation is always a MOVE (not a copy).
	Migrate(
		ctx context.Context,
		userID, teamID, sourceProjectID string,
		req *projectmigration.MigrationRequest,
	) (*projectmigration.MigrationResult, error)
}

// Searcher defines the interface for team-scoped semantic search operations.
type Searcher interface {
	// Search embeds the query, runs a semantic search scoped to teamID over the
	// requested resource types (or all four when empty), and returns a paginated,
	// relevance-ranked response.
	Search(ctx context.Context, teamID string, req *models.SearchRequest) (*models.SearchResultsResponse, error)
}

// SourceDocumentSearcher runs the team's search and returns the matching rows,
// each carrying the resource's full body. It is Searcher's choke point exposed
// for consumers that need the documents rather than excerpts — the search
// summary (#1073) — so they inherit its tenancy, filters, ranking and keyword
// fallback instead of re-implementing them.
type SourceDocumentSearcher interface {
	SearchRows(ctx context.Context, teamID string, req *models.SearchRequest) ([]models.SearchResultRow, error)
}

// GitHubAppServiceInterface defines the interface for GitHub App operations
type GitHubAppServiceInterface interface {
	GetInstallationStatus(ctx context.Context, teamID string) (*models.GitHubInstallationStatus, error)
	// HandleInstallationCallback processes the GitHub App installation callback.
	// code is the authorization code GitHub appends to the post-install
	// redirect; it is exchanged for a user access token to establish that the
	// caller has access to installationID before anything is stored (#463).
	// Returns (reconnected, error) where reconnected=true indicates the same team reconnected an existing installation.
	HandleInstallationCallback(
		ctx context.Context, userID, teamID string, installationID int64, code string,
	) (bool, error)
	GetRepositories(ctx context.Context, teamID, userID string, page int) (*models.GitHubRepositoriesResponse, error)
	GetAccessibleRepoURLs(ctx context.Context, teamID string) (map[string]bool, error)
	DisconnectInstallation(ctx context.Context, userID, teamID string) error
	RefreshInstallationToken(ctx context.Context, teamID string) error
	// HandleWebhookEvent processes a delivery, scoped to the App it arrived for.
	// installation_id is unique per App, not globally (#477), so appConfigID is
	// what keeps a delivery from mutating another team's installation.
	HandleWebhookEvent(
		ctx context.Context, appConfigID, eventType string, installationID int64, action string,
	) error
	ImportProjectFromRepository(ctx context.Context, userID, teamID string, repoID int64) (*models.Project, bool, error)
	ImportBlueprintsFromRepository(
		ctx context.Context, userID, teamID string, repoID int64,
	) (*models.BlueprintImportReport, error)
}
