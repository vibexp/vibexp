package server

import (
	"context"
	"fmt"
	"io/fs"
	"log/slog"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"
	"github.com/go-chi/cors"
	"github.com/go-chi/httprate"
	"github.com/google/uuid"

	"github.com/vibexp/vibexp/internal/auth/authkit"
	"github.com/vibexp/vibexp/internal/auth/oauthserver"
	"github.com/vibexp/vibexp/internal/auth/session"
	"github.com/vibexp/vibexp/internal/authz"
	"github.com/vibexp/vibexp/internal/config"
	"github.com/vibexp/vibexp/internal/container"
	"github.com/vibexp/vibexp/internal/contextkeys"
	"github.com/vibexp/vibexp/internal/database"
	apierrors "github.com/vibexp/vibexp/internal/errors"
	"github.com/vibexp/vibexp/internal/observability/metrics"
	"github.com/vibexp/vibexp/internal/observability/tracing"
	"github.com/vibexp/vibexp/internal/repositories"
	"github.com/vibexp/vibexp/internal/repositories/postgres"
	"github.com/vibexp/vibexp/internal/server/gen"
	admingen "github.com/vibexp/vibexp/internal/server/gen/admin"
	artifactsgen "github.com/vibexp/vibexp/internal/server/gen/artifacts"
	blueprintsgen "github.com/vibexp/vibexp/internal/server/gen/blueprints"
	commentsgen "github.com/vibexp/vibexp/internal/server/gen/comments"
	embeddingprovidersgen "github.com/vibexp/vibexp/internal/server/gen/embeddingproviders"
	freshnessgen "github.com/vibexp/vibexp/internal/server/gen/freshness"
	memoriesgen "github.com/vibexp/vibexp/internal/server/gen/memories"
	metadatagen "github.com/vibexp/vibexp/internal/server/gen/metadata"
	modelprovidersgen "github.com/vibexp/vibexp/internal/server/gen/modelproviders"
	promptsgen "github.com/vibexp/vibexp/internal/server/gen/prompts"
	relationsgen "github.com/vibexp/vibexp/internal/server/gen/relations"
	searchsummarygen "github.com/vibexp/vibexp/internal/server/gen/searchsummary"
	statusesgen "github.com/vibexp/vibexp/internal/server/gen/statuses"
	teamrolesgen "github.com/vibexp/vibexp/internal/server/gen/teamroles"
	teamsettingsgen "github.com/vibexp/vibexp/internal/server/gen/teamsettings"
	typesgen "github.com/vibexp/vibexp/internal/server/gen/types"
	"github.com/vibexp/vibexp/internal/services"
	"github.com/vibexp/vibexp/internal/services/activities"
	"github.com/vibexp/vibexp/internal/services/resourceaccess"
)

// serverLogServiceName is the value of the "service" attribute attached to
// structured log records emitted by the server and its HTTP handlers.
const serverLogServiceName = "vibexp-api"

// Handler strings shared by several resource handlers in this package
// (deduplicated for SonarCloud go:S1192, issue #306 Phase 2).
const (
	errNotFoundFragment          = "not found"
	msgInvalidRequestBody        = "Invalid request body"
	msgDecodeRequestBodyFailed   = "Failed to decode request body"
	msgInvalidProjectIDFormat    = "Invalid project_id format"
	msgProviderIDRequiredInPath  = "Provider ID is required in the URL path"
	msgInvalidBodyWellFormedJSON = "Invalid request body. Please ensure the JSON is well-formed."
	msgRequestBodyRequired       = "Request body is required"
)

// Chi route patterns shared by several resource routers below.
const (
	routePatternSlug        = "/{slug}"
	routePatternSlugShare   = "/{slug}/share"
	routePatternStats       = "/stats"
	routePatternProjectSlug = "/{project_id}/{slug}"
	routePatternFeedID      = "/{feed_id}"
)

// HTTP server timeouts harden the service against slow-client resource exhaustion
// (Slowloris and slow-body attacks). They are fixed constants rather than config
// because the values are operational invariants tuned to the Cloud Run request
// budget, not per-environment settings.
const (
	serverReadHeaderTimeout = 10 * time.Second
	serverReadTimeout       = 30 * time.Second
	serverWriteTimeout      = 60 * time.Second
	serverIdleTimeout       = 120 * time.Second
)

// rateLimitByIP applies a per-IP httprate limiter to r only when limit is positive
// AND the deployment is not local development.
// Production config (config.Load) validates every limit to be >= 1, so the limiter is
// always active in production. A non-positive limit (an uninitialized zero-value Config,
// as used in most handler unit tests) disables the limiter so shared-IP test traffic is
// not throttled. localDev also disables it: local/dev/e2e traffic all originates from a
// single source IP and drives many fresh-user + resource-create requests in short bursts,
// which the per-IP limiter would (correctly, for production) read as abuse — producing 429s
// that made the Playwright e2e suite chronically flaky (#299). The bypass is gated on
// Config.IsLocalDevelopment() (localhost frontend.base_url — the same switch that enables
// the dev-login bypass), so any internet-facing deployment keeps the limiter on.
// clientIPMiddleware runs earlier in the chain and has already resolved the client IP
// under the trusted-proxy rule (#465), so the limiter keys on the resolved address the
// caller cannot forge. With no trusted proxies configured that is the peer address.
// Limits are applied per route group, never globally, so internal Pub/Sub job routes,
// Stripe/GitHub webhooks, and the /ping & /health probes are never throttled.
func rateLimitByIP(r chi.Router, limit int, localDev bool) {
	if limit < 1 || localDev {
		return
	}
	r.Use(httprate.LimitBy(limit, time.Minute, rateLimitKey))
}

// rateLimitKey derives the per-client bucket key for httprate. It uses the
// client IP resolved by clientIPMiddleware (trusted-proxy aware), falling back
// to the peer/RemoteAddr value when the middleware did not run (direct handler
// tests), and canonicalizes so IPv6 clients share a /64 bucket instead of
// rotating through a limitless supply of individual addresses.
func rateLimitKey(r *http.Request) (string, error) {
	return httprate.CanonicalizeIP(clientIP(r)), nil
}

// defaultMaxBodyBytes is the fallback request-body cap (1MiB) used when the configured
// limit is non-positive (e.g. a zero-value Config in tests). Production config is
// validated to be >= 1 at startup, so this only guards against an uninitialized value.
const defaultMaxBodyBytes int64 = 1 << 20

// maxBodySize returns a middleware that caps every request body at limit bytes by
// wrapping r.Body with http.MaxBytesReader. Reads beyond the limit fail with
// "http: request body too large", which handlers surface as 413. This is a
// defense-in-depth backstop; webhook handlers apply their own tighter
// per-route caps.
func maxBodySize(limit int64) func(http.Handler) http.Handler {
	if limit < 1 {
		limit = defaultMaxBodyBytes
	}
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Body != nil {
				r.Body = http.MaxBytesReader(w, r.Body, limit)
			}
			next.ServeHTTP(w, r)
		})
	}
}

type Server struct {
	router                *chi.Mux
	port                  string
	apiKey                string
	config                *config.Config
	container             container.Container
	activityService       activities.ActivityService
	resourceAccessService resourceaccess.ResourceAccessService
	metrics               *metrics.Metrics
	tracer                *tracing.Tracer
	logger                *slog.Logger
	sessionManager        *session.Manager
	// apiTokenVerifier validates AuthKit bearer JWTs on /api/v1/*. Nil when
	// API_OAUTH_ISSUER is unset, which disables the JWT branch in the auth
	// middleware (non-API-key bearer tokens then 401 as before).
	apiTokenVerifier *authkit.Verifier
	// attachmentAuthorizers is the allowlist of attachable owner types for the
	// universal /attachments endpoint. Each registered authorizer enforces the
	// owning resource's existing access boundary; adding a new attachable
	// resource type is exactly one Register call (see setupAttachmentAuthorizers).
	attachmentAuthorizers *services.AttachmentAuthorizerRegistry
	// oauthAS is the embedded OAuth 2.1 Authorization Server (issue #31). Nil when
	// OAUTH_AS_ISSUER_URL is unset, which leaves its routes unmounted.
	oauthAS *oauthserver.Service
	// reembedInFlight guards background team re-embeds so a rapid provider
	// change or a repeated reprocess click never stacks duplicate fan-outs for
	// the same team. Keyed by team_id; the value is present while a run is live
	// (see enqueueTeamReembed). Its zero value is ready to use.
	reembedInFlight sync.Map // map[string]struct{} keyed by team_id
	// relationSeedInFlight guards the one-shot per-team relation seed backfill so
	// concurrent trigger requests coalesce into a single run (issue #426). Keyed
	// by team_id (see enqueueTeamRelationSeed). Its zero value is ready to use.
	relationSeedInFlight sync.Map // map[string]struct{} keyed by team_id
	// spaFS is the embedded frontend build (contents of frontend/dist), served by
	// the SPA catch-all (handleSPA). It is nil in the default dev/CI build (the
	// frontend is NOT embedded, so the backend compiles and runs without a built
	// frontend/dist); release builds set it via the `embedfrontend` build tag.
	// See spa.go / spa_embed.go / spa_noembed.go.
	spaFS fs.FS
}

// initializeMetrics sets up OpenTelemetry metrics with the provided configuration
func initializeMetrics(cfg *config.Config, logger *slog.Logger) *metrics.Metrics {
	// Service version should be set via build-time variable: -ldflags "-X main.version=1.0.0"
	serviceVersion := "dev"
	if v := cfg.Server.ServiceVersion; v != "" {
		serviceVersion = v
	}

	appMetrics, err := metrics.New(
		serviceVersion,
		metrics.WithConfig(cfg),
		metrics.WithOTelEndpoint(cfg.OTel.Endpoint),
		metrics.WithExportInterval(cfg.OTel.ExportInterval),
		metrics.WithLogger(logger),
		// The Go runtime metrics (#1277) are exported by THIS instance only: it
		// is the one Start flushes on shutdown. The container builds a second
		// Metrics (providers.ProvideMetrics) that must not start them too, or
		// every go.* series would have two writers.
		metrics.WithRuntimeMetrics(),
	)
	if err != nil {
		logger.With(
			"service", serverLogServiceName,
			"error", fmt.Sprintf("%+v", err),
		).Warn("Failed to initialize metrics, continuing without metrics")
		return nil
	}

	logger.With(
		"service", serverLogServiceName,
		"version", serviceVersion,
		"otel_endpoint", cfg.OTel.Endpoint,
		"export_interval", cfg.OTel.ExportInterval.String(),
	).Info("OpenTelemetry metrics initialized successfully")

	return appMetrics
}

// initializeTracing sets up OpenTelemetry tracing with the provided configuration
func initializeTracing(cfg *config.Config, logger *slog.Logger) *tracing.Tracer {
	// Check if tracing is enabled
	if !cfg.OTel.TracingEnabled {
		logger.Info("OpenTelemetry tracing is disabled")
		return nil
	}

	// Service version should be set via build-time variable: -ldflags "-X main.version=1.0.0"
	serviceVersion := "dev"
	if v := cfg.Server.ServiceVersion; v != "" {
		serviceVersion = v
	}

	appTracer, err := tracing.New(
		serviceVersion,
		tracing.WithConfig(cfg),
		tracing.WithOTelEndpoint(cfg.OTel.Endpoint),
		tracing.WithSampleRatio(cfg.OTel.TraceSampleRatio),
	)
	if err != nil {
		logger.With(
			"error", fmt.Sprintf("%+v", err),
		).Warn("Failed to initialize tracing, continuing without tracing")
		return nil
	}

	logger.With(
		"version", serviceVersion,
		"otel_endpoint", cfg.OTel.Endpoint,
		"sample_ratio", cfg.OTel.TraceSampleRatio,
	).Info("OpenTelemetry tracing initialized successfully")

	return appTracer
}

//nolint:funlen // Server constructor initialises many subsystems; factoring them out reduces readability
func New(port string, db *database.DB, apiKey string, cfg *config.Config, logger *slog.Logger) *Server {
	r := chi.NewRouter()

	// Initialize OpenTelemetry metrics
	appMetrics := initializeMetrics(cfg, logger)

	// Initialize OpenTelemetry tracing
	appTracer := initializeTracing(cfg, logger)

	// Outermost panic recovery: must wrap every inner middleware so panics in OTel, RequestID,
	// and other outer-ring middleware also produce a single structured ERROR entry.
	// When panicLoggerMiddleware fires before RequestIDMiddleware, contextkeys.GetLoggerFromContext
	// falls through to the package fallback — still structured JSON, just without request_id/trace.
	r.Use(panicLoggerMiddleware(logger))

	// CORS middleware. ExposedHeaders includes the admin CSV export headers,
	// which a cross-origin dev SPA (Vite on another port) must read (#1537).
	r.Use(cors.Handler(cors.Options{
		AllowedOrigins:   cfg.Server.CORSAllowedOrigins,
		AllowedMethods:   []string{"GET", "POST", "PUT", "PATCH", "DELETE", "OPTIONS"},
		AllowedHeaders:   []string{"Accept", "Authorization", "Content-Type", "X-CSRF-Token"},
		ExposedHeaders:   []string{"Link", "Content-Disposition", "X-Export-Total-Count", "X-Export-Truncated"},
		AllowCredentials: true,
		MaxAge:           300, // Maximum value not ignored by any of major browsers
	}))

	// Security headers on every response (after CORS so preflight is unaffected).
	r.Use(securityHeadersMiddleware)

	// `/api/v1/.../<collection>/` resolves to the same route as the bare path.
	// Mounted on the ROOT router because chi's StripSlashes rewrites the route
	// path and must run before routing — a Group's middleware never sees a path
	// that matched no route. Scoped to the API prefix so the SPA catch-all, the
	// MCP endpoint and the OAuth AS routes are untouched. See
	// stripAPITrailingSlash (#800).
	r.Use(stripAPITrailingSlash)

	// Fix url.scheme for Cloud Run: TLS is terminated at the Cloud Run proxy and
	// forwarded to the container over plain HTTP. Correct the scheme before the
	// OTel middleware reads it so that url.scheme spans show "https" instead of "http".
	r.Use(func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if proto := r.Header.Get("X-Forwarded-Proto"); proto == "https" || proto == "http" {
				r.URL.Scheme = proto
			}
			next.ServeHTTP(w, r)
		})
	})

	// OpenTelemetry tracing middleware (must be before other middleware for accurate instrumentation)
	r.Use(tracing.HTTPMiddleware(appTracer))

	// OpenTelemetry metrics middleware (must be before other middleware to capture all requests)
	if appMetrics != nil {
		r.Use(metrics.MetricsMiddleware(appMetrics))
	}

	// Other middleware
	r.Use(RequestIDMiddleware(logger))     // Request ID (honors inbound X-Request-ID) + request-scoped logger
	r.Use(structuredRequestLogger(logger)) // Structured request-completion log (replaces middleware.Logger)
	// Inside everything above that records the status, outside the Timeout below.
	r.Use(apierrors.ClientClosedRequest)
	// Resolve the client IP, honouring X-Forwarded-For / X-Real-IP only from a
	// configured trusted proxy. Replaces chi's deprecated middleware.RealIP,
	// which trusted those headers from anyone and so let a directly-reachable
	// instance's rate limiter be bypassed outright (#465).
	trustedProxies := cfg.Server.ParsedTrustedProxies()
	warnIfProxyHeadersIgnored(logger, len(trustedProxies), cfg.IsLocalDevelopment())
	r.Use(clientIPMiddleware(trustedProxies))
	r.Use(userAgentMiddleware) // User-Agent in context for the audit log (#1511)
	r.Use(middleware.Timeout(60 * time.Second))
	r.Use(maxBodySize(cfg.Server.MaxBodySizeBytes)) // Global request-body cap (configurable, 1MiB default)
	r.Use(recordRoutedPath)                         // Keep last: see its comment

	c, err := container.InitializeContainer(db, cfg, logger)
	if err != nil {
		logger.With(
			"service", serverLogServiceName,
			"error", fmt.Sprintf("%+v", err),
		).Error("Failed to initialize container")
		os.Exit(1)
	}

	// Build the session manager. IsDevelopment uses FrontendBaseURL heuristic;
	// when SESSION_ENCRYPTION_KEY is empty (test/stub environments) the manager
	// is left nil and the handlers degrade gracefully.
	var sessMgr *session.Manager
	if cfg.Auth.SessionEncryptionKey != "" {
		envSvc := c.EnvironmentService()
		isLocal := envSvc != nil && envSvc.IsDevelopment()
		sessMgr, err = session.NewManager(cfg.Auth.SessionEncryptionKey, isLocal)
		if err != nil {
			logger.With(
				"service", serverLogServiceName,
				"error", fmt.Sprintf("%+v", err),
			).Error("Failed to initialize session manager")
			os.Exit(1)
		}
		logger.Info("Session manager initialized")
	} else {
		logger.Warn("SESSION_ENCRYPTION_KEY not set; session cookie auth disabled (stub/test mode)")
	}

	// Build the embedded Authorization Server first so both it and the API-surface
	// token verifier share the same handle: when the API trusts the AS as its
	// issuer, the verifier uses the AS's in-process keys (see newAPITokenVerifier).
	oauthAS := newOAuthAuthorizationServer(cfg, db, c, logger)

	s := &Server{
		router:                r,
		port:                  port,
		apiKey:                apiKey,
		config:                cfg,
		container:             c,
		activityService:       c.ActivityService(),
		resourceAccessService: c.ResourceAccessService(),
		metrics:               appMetrics,
		tracer:                appTracer,
		logger:                logger,
		sessionManager:        sessMgr,
		apiTokenVerifier:      newAPITokenVerifier(cfg, c, logger, oauthAS),
		attachmentAuthorizers: setupAttachmentAuthorizers(c),
		oauthAS:               oauthAS,
		spaFS:                 embeddedSPAFS(),
	}

	s.setupRoutes()
	return s
}

// newOAuthAuthorizationServer builds the embedded OAuth 2.1 Authorization Server
// (issue #31). It returns nil when OAUTH_AS_ISSUER_URL is unset, leaving the AS
// disabled and its routes unmounted. The AS never authenticates anyone itself: it
// stashes the authorize request as a user-less login session and the SPA binds the
// logged-in app user via the authenticated /api/v1/oauth/consent/attach endpoint
// (issue #54). That attach step re-checks the access allowlist (issue #217), which
// is why the AS needs the user repository and the container's access allowlist
// resolver, the one sign-in and the per-request check also use (#1235).
func newOAuthAuthorizationServer(
	cfg *config.Config, db *database.DB, c container.Container, logger *slog.Logger,
) *oauthserver.Service {
	if cfg.Auth.OAuthAS.IssuerURL == "" {
		return nil
	}
	svc := oauthserver.NewService(
		oauthserver.Config{
			Issuer:              cfg.Auth.OAuthAS.IssuerURL,
			ResourceURI:         cfg.MCP.ResourceURI,
			FrontendBaseURL:     cfg.Frontend.BaseURL,
			AccessTokenTTL:      cfg.Auth.OAuthAS.AccessTokenTTL,
			RefreshTokenTTL:     cfg.Auth.OAuthAS.RefreshTokenTTL,
			AuthCodeTTL:         cfg.Auth.OAuthAS.AuthCodeTTL,
			KeyRotationInterval: cfg.Auth.OAuthAS.KeyRotationInterval,
			CleanupInterval:     cfg.Auth.OAuthAS.CleanupInterval,
		},
		[]byte(cfg.Security.EncryptionKey),
		oauthserver.Dependencies{
			Clients:       postgres.NewOAuthClientRepository(db),
			Codes:         postgres.NewOAuthCodeRepository(db),
			AccessTokens:  postgres.NewOAuthAccessTokenRepository(db),
			RefreshTokens: postgres.NewOAuthRefreshTokenRepository(db),
			PKCE:          postgres.NewOAuthPKCERepository(db),
			SigningKeys:   postgres.NewOAuthSigningKeyRepository(db),
			LoginSessions: postgres.NewOAuthLoginSessionRepository(db),
			AccessPolicy:  newConsentAccessChecker(c),
			Organizations: c.OrganizationService(),
			Logger:        logger,
			Audit:         c.AuditRecorder(),
		},
	)
	logger.Info("Embedded OAuth 2.1 Authorization Server enabled", "issuer", cfg.Auth.OAuthAS.IssuerURL)
	return svc
}

// newConsentAccessChecker builds the attach-time access-allowlist re-check
// (#217) over the container's allowlist resolver, the same one sign-in and the
// per-request check use (#1235).
func newConsentAccessChecker(c container.Container) oauthserver.ConsentAccessChecker {
	return consentAccessPolicyAdapter{
		users:     c.UserRepository(),
		allowlist: c.AccessAllowlistResolver(),
	}
}

// setupAttachmentAuthorizers builds the owner-authorizer registry for the
// universal attachments endpoint. Registering an owner_type here is the only
// wiring a new attachable resource type needs — the universal routes, handlers,
// and AttachmentService stay untouched.
func setupAttachmentAuthorizers(c container.Container) *services.AttachmentAuthorizerRegistry {
	reg := services.NewAttachmentAuthorizerRegistry()
	reg.Register(ownerTypeArtifact, services.NewArtifactAttachmentAuthorizer(c.ArtifactService()))
	reg.Register(ownerTypePrompt, services.NewPromptAttachmentAuthorizer(c.PromptService()))
	reg.Register(ownerTypeBlueprint, services.NewBlueprintAttachmentAuthorizer(c.BlueprintService()))
	return reg
}

// newAPITokenVerifier builds the API-surface AuthKit JWT verifier. When
// API_OAUTH_ISSUER is empty it returns nil and the auth middleware keeps
// rejecting non-API-key bearer tokens, preserving pre-mobile behavior.
func newAPITokenVerifier(
	cfg *config.Config, c container.Container, logger *slog.Logger, oauthAS *oauthserver.Service,
) *authkit.Verifier {
	if cfg.Auth.APIAuth.Issuer == "" {
		return nil
	}

	verifier, err := authkit.New(
		context.Background(),
		cfg.Auth.APIAuth.Issuer,
		apiAudiencePolicy(cfg.Auth.APIAuth.Audiences, cfg.MCP.ResourceURI),
		apiUserResolver(cfg, oauthAS, c.UserRepository()),
		apiVerifierKeySetOptions(cfg, oauthAS)...,
	)
	if err != nil {
		logger.With(
			"service", serverLogServiceName,
			"error", fmt.Sprintf("%+v", err),
		).Error("Failed to initialize API OAuth token verifier")
		os.Exit(1)
	}
	logger.Info("API OAuth bearer JWT authentication enabled")
	return verifier
}

// apiVerifierKeySetOptions selects how the API-surface verifier obtains its
// verification keys. When the embedded Authorization Server is enabled AND the
// API issuer is that AS (the zero-config default wired by applyAPIOAuthDefaults),
// verify its tokens against the AS's in-process signing keys instead of fetching
// JWKS over HTTP from the public issuer URL — the same fix as the MCP resource
// server, so a self-hosted native-CLI login works even when the container
// publishes a host port different from the one it listens on. When the API issuer
// is an external IdP (api_oauth.issuer set to a different value), the keys must
// come from that IdP, so the default JWKS-over-HTTP path is kept.
func apiVerifierKeySetOptions(cfg *config.Config, oauthAS *oauthserver.Service) []authkit.Option {
	if apiIssuerIsEmbeddedAS(cfg, oauthAS) {
		return []authkit.Option{authkit.WithKeySet(authkit.NewLocalKeySet(oauthAS.VerificationPublicKeys))}
	}
	return nil
}

// apiUserResolver selects how the API-surface verifier turns a token's `sub`
// into a user (#1892). The embedded Authorization Server puts the VibeXP user
// ID there; for an external IdP it is that IdP's subject, which must never be
// read as a user ID.
func apiUserResolver(
	cfg *config.Config, oauthAS *oauthserver.Service, users repositories.UserRepository,
) authkit.UserResolver {
	if apiIssuerIsEmbeddedAS(cfg, oauthAS) {
		return embeddedASUserResolverAdapter{users: users}
	}
	return userResolverAdapter{users: users}
}

// apiIssuerIsEmbeddedAS reports whether /api/v1 trusts the embedded
// Authorization Server's tokens rather than an external IdP's.
func apiIssuerIsEmbeddedAS(cfg *config.Config, oauthAS *oauthserver.Service) bool {
	return oauthAS != nil && cfg.Auth.APIAuth.Issuer == cfg.Auth.OAuthAS.IssuerURL
}

// apiAudiencePolicy selects the audience policy for the API surface. A
// configured allow-list (at least one non-empty, trimmed entry — envconfig
// splits on commas without trimming, and stray commas yield empty entries)
// requires membership. Otherwise plain AuthKit PKCE tokens carry no aud claim,
// so the default accepts any audience EXCEPT the MCP resource URI — an MCP
// client's audience-bound token must not double as a full API credential.
func apiAudiencePolicy(raw []string, mcpResourceURI string) authkit.AudiencePolicy {
	audiences := make([]string, 0, len(raw))
	for _, a := range raw {
		if t := strings.TrimSpace(a); t != "" {
			audiences = append(audiences, t)
		}
	}
	if len(audiences) > 0 {
		return authkit.RequireAnyAudience(audiences)
	}
	return authkit.AllowAnyAudienceExcept(mcpResourceURI)
}

// Container returns the dependency injection container
// This is needed for graceful shutdown to close event manager and other resources
func (s *Server) Container() container.Container {
	return s.container
}

// ServeHTTP implements http.Handler interface, allowing the server to be used in tests
// This avoids exposing the internal router while still allowing testing
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.router.ServeHTTP(w, r)
}

func (s *Server) setupRoutes() {
	s.setupPublicRoutes()
	s.setupBackofficeRoutes()
	s.setupAuthRoutes()
	s.setupSetupRoutes()
	s.setupPasswordAuthRoutes()
	s.setupInvitationRegistrationRoutes()
	s.setupSiteInfoRoutes()
	s.setupProtectedRoutes()
	s.setupAdminRoutes()
	s.setupFlexibleAuthRoutes()
	// The SPA catch-all is registered LAST as the router's NotFound handler so it
	// can never shadow an API/MCP/OAuth route: chi only falls through to NotFound
	// when no route matched. Registering it via NotFound (rather than a GET "/*"
	// route) also keeps it out of the OpenAPI drift/payload-coverage gates, which
	// walk only the route tree. See spa.go.
	s.router.NotFound(s.handleSPA)
}

func (s *Server) setupBackofficeRoutes() {
	s.router.Route("/bo/v1", func(r chi.Router) {
		r.Use(s.backofficeAuthMiddleware)
		r.Route("/reports", func(r chi.Router) {
			r.Get("/usage-and-growth", s.handleBackofficeUsageAndGrowth)
		})
	})
}

func (s *Server) setupPublicRoutes() {
	s.router.Get("/ping", s.handlePing)
	s.router.Get("/health", s.handleHealth)
	s.router.Get("/favicon.ico", s.handleFavicon)
	// Public, unauthenticated OpenAPI spec (#139): the fully-bundled,
	// self-contained schema served from the embedded artifact (openapispec) so
	// external tooling can fetch the API contract from any running instance.
	// Intentionally undocumented-by-convention (allowlisted in the drift gate),
	// like /favicon.ico.
	s.router.Get("/openapi.yaml", s.handleOpenAPISpecYAML)
	s.router.Get("/openapi.json", s.handleOpenAPISpecJSON)
	// OAuth 2.1 resource-server discovery for the MCP endpoint. Both are public
	// (no auth): clients fetch them before they hold a token. RFC 9728 (PRM) and
	// the legacy AS-metadata probe path that older MCP clients hit.
	//
	// The PRM document is advertised ONLY when MCP auth is actually configured.
	// With no resource URI there is nothing valid to publish: serving a document
	// with empty `resource`/`authorization_servers` (as it once did) makes a client
	// fail with an opaque "Invalid OAuth error response" instead of a clear signal,
	// so the route is left unregistered and discovery 404s — the honest answer when
	// MCP auth is off. The AS-metadata probe path already 404s when unconfigured.
	if s.config.MCP.ResourceURI != "" {
		mcpMetadataPath, _ := deriveMCPMetadata(s.config.MCP.ResourceURI)
		s.router.Handle(mcpMetadataPath, s.mcpProtectedResourceMetadataHandler())
	} else {
		s.logger.Warn("MCP auth not configured (MCP_RESOURCE_URI empty); " +
			"protected-resource metadata not advertised and the MCP endpoint rejects all tokens")
	}
	s.router.Get(mcpAuthorizationServerMetadataPath, s.handleMCPAuthorizationServerMetadata)
	s.setupTestRoutes()
	// Per-App webhook delivery (#481): the routing token in the path selects
	// which App's secret the signature is verified against. Public and
	// unauthenticated by necessity — GitHub posts with no session.
	s.router.Post("/api/v1/webhooks/github/{token}", s.handleGitHubWebhookByToken)

	// The pre-#476 endpoints are retired, not redirected. Both verified against
	// the instance-wide secret that per-team Apps replace, so they cannot keep
	// working; 410 says so plainly instead of failing as a 401 that looks like a
	// secret mismatch. Keep for a release or two, then delete.
	s.router.Post("/api/v1/webhooks/github", s.handleRetiredGitHubWebhook)
	s.router.Post("/api/v1/integrations/github/webhook", s.handleRetiredGitHubWebhook)
	s.router.With(s.pubSubOIDCMiddleware).Post("/internal/jobs/notifications/retention", s.handleNotificationRetentionJob)
	s.router.With(s.pubSubOIDCMiddleware).Post("/internal/jobs/notifications/digest", s.handleNotificationDigestJob)
	s.router.With(s.pubSubOIDCMiddleware).Post("/internal/jobs/activities/retention", s.handleActivityRetentionJob)
	s.router.With(s.pubSubOIDCMiddleware).Post("/internal/jobs/access-events/retention", s.handleAccessEventsRetentionJob)
	s.setupOAuthASRoutes()
}

// setupOAuthASRoutes mounts the embedded OAuth 2.1 Authorization Server endpoints
// (issue #31) when it is enabled. Most are public: OAuth clients reach them before
// they hold a VibeXP token, and the protocol enforces its own authentication
// (PKCE, client/redirect validation, the consent CSRF token). Rate-limited per IP
// like the auth routes.
//
// The consent step is served as JSON under /api/v1/oauth/consent (issue #52): the
// browser is redirected to the SPA consent page, which renders it with the design
// system and calls these endpoints (same-origin in prod via the frontend /api
// proxy). All issuance/CSRF/redirect-validation stays server-side.
//
// The AS never authenticates anyone itself (issue #54): /authorize creates a
// user-less login session, and the SPA binds the logged-in app user via
// /api/v1/oauth/consent/attach — the ONE AS route behind the standard /api auth
// middleware (vx_session), so signing out gates MCP auth.
//
// Like the rest of the AS, these routes are mounted only when the AS is enabled,
// so they are absent (and thus undocumented-by-design, invisible to the OpenAPI
// drift/payload-coverage gates) when it is off.
func (s *Server) setupOAuthASRoutes() {
	if s.oauthAS == nil {
		return
	}
	// HTTPS is a MUST for the Authorization Server (issue #34). Enforce it on
	// every AS endpoint, exempting only local development (where the dev loop
	// and e2e stack serve plain HTTP on localhost).
	httpsOnly := requireHTTPSMiddleware(s.config.IsLocalDevelopment())
	s.router.With(httpsOnly).Get(oauthserver.MetadataPath, s.oauthAS.Metadata)
	s.router.Group(func(r chi.Router) {
		r.Use(httpsOnly)
		rateLimitByIP(r, s.config.RateLimit.AuthPerMinute, s.config.IsLocalDevelopment())
		r.Get(oauthserver.AuthorizePath, s.oauthAS.Authorize)
		r.With(s.optionalSessionMiddleware).Get(oauthserver.ConsentAPIPath, s.oauthAS.ConsentDetails)
		r.With(s.optionalSessionMiddleware).Post(oauthserver.ConsentAPIPath, s.oauthAS.ConsentDecision)
		// The attach endpoint binds the authenticated app user to the login session;
		// it requires a vx_session (standard /api auth middleware), unlike the rest
		// of the protocol-authenticated AS routes. An API key or token must not get
		// here: it would obtain a token that reaches further than it does.
		r.With(s.flexibleAuthMiddleware, requireCookieSession).Post(oauthserver.ConsentAttachPath, s.oauthAS.ConsentAttach)
		r.Post(oauthserver.TokenPath, s.oauthAS.Token)
		r.Post(oauthserver.RegisterPath, s.oauthAS.Register)
		r.Get(oauthserver.JWKSPath, s.oauthAS.JWKS)
	})
}

func (s *Server) setupSupportRoutes(r chi.Router) {
	r.Route("/api/v1/support", func(r chi.Router) {
		r.Post("/message", s.handleSupportMessage)
	})
}

func (s *Server) setupTestRoutes() {
	s.router.HandleFunc("/api/v1/prompts-invalid", func(w http.ResponseWriter, r *http.Request) {
		http.NotFound(w, r)
	})
}

func (s *Server) setupAuthRoutes() {
	s.router.Route("/api/v1/auth", func(r chi.Router) {
		// Strict per-IP rate limit: these are unauthenticated, abuse-prone endpoints.
		rateLimitByIP(r, s.config.RateLimit.AuthPerMinute, s.config.IsLocalDevelopment())

		// Identity-provider OAuth login routes
		r.Get("/providers", s.handleListProviders)
		r.Get("/login", s.handleLogin)
		r.Get("/callback", s.handleCallback)
		r.Post("/logout", s.handleLogout)

		// Dev login (development environment only)
		r.Post("/dev/login", s.handleDevLogin)
	})

	// /auth/me endpoint with flexible auth (supports both cookie session and API keys)
	s.router.Group(func(r chi.Router) {
		r.Use(s.flexibleAuthMiddleware)
		r.Get("/api/v1/auth/me", s.handleGetMe)
	})
}

// setupAdminRoutes mounts the instance-admin surface at /api/v1/admin behind
// adminRouteGuard. It chains optionalAuthMiddleware (populates the user when
// authenticated, but does NOT 401 when credentials are absent) with
// instanceAdminMiddleware, so that non-admin AND unauthenticated callers alike
// receive 404 — the surface is not advertised. The one exception is the
// authentication settings' provider and allowlist routes, which also admit a
// first-run setup session (#1238). The generated router carries the full
// /api/v1/admin/... paths.
func (s *Server) setupAdminRoutes() {
	strict := admingen.NewStrictHandlerWithOptions(
		&adminStrictServer{s: s},
		nil,
		admingen.StrictHTTPServerOptions{
			RequestErrorHandlerFunc:  s.adminBindErrorHandler,
			ResponseErrorHandlerFunc: s.adminResponseErrorHandler,
		},
	)
	s.router.Group(func(r chi.Router) {
		rateLimitByIP(r, s.config.RateLimit.APIPerMinute, s.config.IsLocalDevelopment())
		r.Use(s.adminRouteGuard)
		// Rejects request bodies carrying fields the operation's schema does not
		// declare — oapi-codegen ignores additionalProperties:false, so without
		// this an admin editing a user would silently drop the fields they
		// believe they changed (#455).
		r.Use(s.rejectUnknownAdminBodyFields)
		admingen.HandlerWithOptions(strict, admingen.ChiServerOptions{
			BaseRouter:       r,
			ErrorHandlerFunc: s.adminBindErrorHandler,
		})
	})
}

func (s *Server) setupProtectedRoutes() {
	// Cookie/API-key protected routes (web app: cookie session; CLI: API key)
	s.router.Group(func(r chi.Router) {
		// Moderate per-IP rate limit on the authenticated API surface. Applied here
		// (not globally) so webhooks, Pub/Sub job routes, and health/ping probes in
		// setupPublicRoutes are never throttled.
		rateLimitByIP(r, s.config.RateLimit.APIPerMinute, s.config.IsLocalDevelopment())
		r.Use(s.flexibleAuthMiddleware)
		s.setupAPIKeysRoutes(r)
		s.setupUserRoutes(r)
		s.setupSettingsRoutes(r)
		s.setupSupportRoutes(r)
		// Non-CLI resource routes
		s.setupPromptGalleryRoutes(r)
		s.setupActivitiesRoutes(r)
		s.setupAgentsRoutes(r)
		s.setupGitHubIntegrationRoutes(r)
		s.mountGitHubAppConfigRoutes(r)
		s.mountTeamEmailProviderRoutes(r)
		// CLI-accessible resources (previously in flexible auth group)
		s.setupPromptsRoutes(r)
		s.setupArtifactsRoutes(r)
		s.setupAttachmentsRoutes(r)
		s.setupTypesRoutes(r)
		s.setupStatusesRoutes(r)
		s.setupCommentsRoutes(r)
		s.setupRelationsRoutes(r)
		s.setupTeamSettingsRoutes(r)
		s.setupFreshnessRoutes(r)
		s.setupKnowledgePulseRoutes(r)
		s.setupMetadataRoutes(r)
		s.setupEmbeddingProvidersRoutes(r)
		s.setupBlueprintRoutes(r)
		s.setupMemoriesRoutes(r)
		s.setupProjectsRoutes(r)
		s.setupSearchRoutes(r)
		// Resource access analytics (free-tier accessible)
		s.setupResourceAccessMetricsRoutes(r)
		// Teams routes (web app and CLI)
		s.setupTeamsRoutes(r)
		s.setupTeamRolesRoutes(r)
		s.setupOrganizationsRoutes(r)
		// Self-service account: name, password, sign-in methods (#1437)
		s.setupAccountRoutes(r)
		s.setupCreationMetricsRoutes(r)
		// AI Feed routes (free-tier accessible)
		s.setupFeedsRoutes(r)
		// Notification routes
		s.setupNotificationsRoutes(r)
	})
}

func (s *Server) setupAPIKeysRoutes(r chi.Router) {
	r.Route("/api/v1/api-keys", func(r chi.Router) {
		r.With(s.refuseEmbeddedASToken).Post("/", s.handleCreateAPIKey)
		r.Get("/", s.handleListAPIKeys)
		r.Delete("/{id}", s.handleDeleteAPIKey)
	})
}

func (s *Server) setupUserRoutes(r chi.Router) {
	r.Route("/api/v1/user", func(r chi.Router) {
		r.Post("/onboarding/complete", s.handleMarkOnboardingCompleted)
	})
}

func (s *Server) setupSettingsRoutes(r chi.Router) {
	r.Route("/api/v1/settings", func(r chi.Router) {
		r.Route("/api-keys", func(r chi.Router) {
			r.With(s.refuseEmbeddedASToken).Post("/", s.handleCreateAPIKey)
			r.Get("/", s.handleListAPIKeys)
			r.Delete("/{id}", s.handleDeleteAPIKey)
		})
	})
	// Model providers are scoped to a team (issue #110); both the bare and the
	// settings mount validate team membership from the {team_id} path segment.
	s.setupModelProvidersRoutes(r)
	r.Route("/api/v1/preferences", s.setupPreferencesRoutes)
}

// setupModelProvidersRoutes mounts the model-provider domain (issue #110,
// converted to a strict server in #837) under a team-validated group: the
// twelve generated CRUD/validate operations across the bare and settings
// prefixes, plus the cross-team copy (#830, epic #827).
//
// Every route is registered at FULL LENGTH on one group rather than under two
// `r.Route("/api/v1/{team_id}/...")` prefix subrouters, because the generated
// handler registers ABSOLUTE paths — a prefix subrouter would turn them into
// /api/v1/{team_id}/settings/model-providers/api/v1/... and the route drift
// gate would report every documented operation as unserved. chi's radix trie
// resolves the static /copy and /validate segments alongside the /{id} routes
// (issue #182).
func (s *Server) setupModelProvidersRoutes(r chi.Router) {
	r.Group(func(gr chi.Router) {
		gr.Use(s.teamValidationMiddleware()) // Validate team_id from URL and team access
		s.mountModelProvidersHandlers(gr)
	})
}

// mountModelProvidersHandlers registers the domain's generated routes on an
// already-scoped router. Split out of setupModelProvidersRoutes so tests can
// exercise the real route tree without the tenancy middleware.
func (s *Server) mountModelProvidersHandlers(r chi.Router) {
	strict := modelprovidersgen.NewStrictHandlerWithOptions(
		&modelProvidersStrictServer{s: s},
		nil,
		modelprovidersgen.StrictHTTPServerOptions{
			RequestErrorHandlerFunc:  s.modelProvidersBindErrorHandler,
			ResponseErrorHandlerFunc: s.modelProvidersResponseErrorHandler,
		},
	)
	modelprovidersgen.HandlerWithOptions(strict, modelprovidersgen.ChiServerOptions{
		BaseRouter:       r,
		ErrorHandlerFunc: s.modelProvidersBindErrorHandler,
	})
}

func (s *Server) setupPreferencesRoutes(r chi.Router) {
	r.Get("/", s.handleGetPreferences)
	r.Put("/", s.handleUpdatePreferences)
}

// setupEmbeddingProvidersRoutes mounts the embedding-provider domain (issue #79,
// converted to a strict server in #472) under a team-validated group. The
// generated handler registers ABSOLUTE paths, so — unlike the chi handlers it
// replaced — it cannot be mounted inside an `r.Route("/api/v1/{team_id}/...")`
// prefix group; every route in this domain is therefore registered at full
// length on the same group, which is also what keeps chi's static-beats-param
// precedence (issue #182) working for /coverage and /embeddings.
func (s *Server) setupEmbeddingProvidersRoutes(r chi.Router) {
	r.Group(func(gr chi.Router) {
		gr.Use(s.teamValidationMiddleware()) // Validate team_id from URL and team access
		s.mountEmbeddingProvidersHandlers(gr)
	})
}

// mountEmbeddingProvidersHandlers registers the domain's routes on an
// already-scoped router: the twelve generated CRUD/validate operations plus the
// four maintenance routes that stay on chi handlers (they are already
// spec-covered, so #472 deliberately left them alone). Split out of
// setupEmbeddingProvidersRoutes so tests can exercise the real route tree
// without the tenancy middleware.
func (s *Server) mountEmbeddingProvidersHandlers(r chi.Router) {
	strict := embeddingprovidersgen.NewStrictHandlerWithOptions(
		&embeddingProvidersStrictServer{s: s},
		nil,
		embeddingprovidersgen.StrictHTTPServerOptions{
			RequestErrorHandlerFunc:  s.embeddingProvidersBindErrorHandler,
			ResponseErrorHandlerFunc: s.embeddingProvidersResponseErrorHandler,
		},
	)
	embeddingprovidersgen.HandlerWithOptions(strict, embeddingprovidersgen.ChiServerOptions{
		BaseRouter:       r,
		ErrorHandlerFunc: s.embeddingProvidersBindErrorHandler,
	})

	const (
		bare     = "/api/v1/{team_id}/embedding-providers"
		settings = "/api/v1/{team_id}/settings/embedding-providers"
	)
	r.Get(bare+"/coverage", s.handleGetEmbeddingCoverage)
	r.Get(settings+"/coverage", s.handleGetEmbeddingCoverage)
	r.Post(bare+"/{id}/reprocess", s.handleReprocessEmbeddingProvider)
	r.Post(settings+"/{id}/reprocess", s.handleReprocessEmbeddingProvider)
	// Clear-all-embeddings is a destructive maintenance action surfaced only in
	// the embedding settings UI, so it is registered on the settings mount alone.
	// The static "/embeddings" segment sits beside the "/{id}" routes; chi
	// matches the literal path first (issue #182).
	r.Delete(settings+"/embeddings", s.handleClearEmbeddings)
}

// setupResourceRoutes is now split between JWT-only and flexible auth groups
// This function is kept for reference but routes are set up directly in setupProtectedRoutes

func (s *Server) setupPromptsRoutes(r chi.Router) {
	r.Group(func(gr chi.Router) {
		gr.Use(s.teamValidationMiddleware()) // Validate team_id from URL and team access
		s.mountPromptsHandlers(gr)
	})

	// Public endpoint for shared prompts (optional auth)
	s.router.Route("/api/v1/shared/prompts", func(r chi.Router) {
		r.Use(s.optionalAuthMiddleware) // Allow both authenticated and unauthenticated access
		r.Get("/{token}", s.handleGetSharedPrompt)
	})
}

// mountPromptsHandlers registers the domain's routes on an already-scoped
// router: the two generated read operations (#777, epic #122) plus the ten that
// stay on chi handlers.
//
// Every route is registered at FULL LENGTH rather than inside an
// `r.Route("/api/v1/{team_id}/prompts")` prefix group, because the generated
// handler registers absolute paths and a prefix Mount at the same pattern would
// shadow them — the route-drift gate catches exactly that, reporting the
// documented GETs as unserved. Same shape as mountBlueprintsHandlers (#778).
//
// `/labels` still beats `/{slug}`, and the five `/{slug}/...` sub-routes are a
// segment deeper so they never compete with the detail route: chi is a radix
// trie and a static segment always wins over a param at the same position,
// whatever the registration order and whichever router registered it.
//
// Split out of setupPromptsRoutes so tests can exercise the real route tree
// without the tenancy middleware.
func (s *Server) mountPromptsHandlers(r chi.Router) {
	// recordResourceAccess wraps both generated operations, where the chi routes
	// wrapped only the detail one. That is not a behaviour change: the middleware
	// records nothing unless the handler calls SetAccessedResourceID, which only
	// GetPrompt does — a list response carries no single resource to attribute an
	// access to.
	r.Group(func(rr chi.Router) {
		rr.Use(s.recordResourceAccess(resourceTypePrompt))
		// Lock and unlock are this group's only writes; the audit log needs
		// their channel (#1513).
		rr.Use(s.annotateWriteSourceOnWrites)
		// An empty query value meant "no filter" to the chi parser these handlers
		// replaced; the generated binder would treat it as a present parameter
		// and 400. See dropEmptyQueryValues (#779).
		rr.Use(dropEmptyQueryValues)
		// mcp_expose and shared are the only boolean filters in the four
		// converted domains, and both the old parser and the spec's own
		// description IGNORE an unparseable value rather than rejecting it.
		rr.Use(dropUnparseableBoolQueryValues)
		strict := promptsgen.NewStrictHandlerWithOptions(
			&promptsStrictServer{s: s},
			nil,
			promptsgen.StrictHTTPServerOptions{
				RequestErrorHandlerFunc:  s.promptsBindErrorHandler,
				ResponseErrorHandlerFunc: s.promptsResponseErrorHandler,
			},
		)
		promptsgen.HandlerWithOptions(strict, promptsgen.ChiServerOptions{
			BaseRouter:       rr,
			ErrorHandlerFunc: s.promptsBindErrorHandler,
		})
	})

	const base = "/api/v1/{team_id}/prompts"
	r.With(s.annotateWriteSource).Post(base, s.handleCreatePrompt)
	r.Get(base+"/labels", s.handleGetPromptLabels)
	r.With(s.annotateWriteSource).Put(base+routePatternSlug, s.handleUpdatePrompt)
	r.With(s.annotateWriteSource).Delete(base+routePatternSlug, s.handleDeletePrompt)
	// Prompt content versions (generic content-versioning core, resource_type=prompt).
	r.Get(base+"/{slug}/versions", s.handleListPromptVersions)
	r.Get(base+"/{slug}/versions/{version_number}", s.handleGetPromptVersion)
	r.With(s.annotateWriteSource).
		Post(base+"/{slug}/versions/{version_number}/restore", s.handleRestorePromptVersion)
	r.Get(base+"/{slug}/placeholders", s.handleGetPromptPlaceholders)
	r.Get(base+"/{slug}/dependencies", s.handleGetPromptDependencies)
	r.Post(base+"/{slug}/render", s.handleRenderPrompt)
	r.Post(base+routePatternSlugShare, s.handleCreatePromptShare)
	r.Get(base+routePatternSlugShare, s.handleGetPromptShare)
	r.Delete(base+routePatternSlugShare, s.handleDeletePromptShare)
}

func (s *Server) setupPromptGalleryRoutes(r chi.Router) {
	r.Route("/api/v1/prompt-gallery", func(r chi.Router) {
		// Public GET endpoints - gallery browsing doesn't require authentication
		r.Group(func(r chi.Router) {
			r.Use(s.optionalAuthMiddleware)
			r.Get("/categories", s.handleGetPromptGalleryCategories)
			r.Get("/prompts", s.handleListPromptGalleryPrompts)
			r.Get("/prompts/{id}", s.handleGetPromptGalleryPrompt)
		})

		// Protected POST endpoints - usage tracking requires authentication
		r.Group(func(r chi.Router) {
			r.Post("/prompts/{id}/use", s.handleTrackPromptGalleryUsage)
		})
	})
}

func (s *Server) setupArtifactsRoutes(r chi.Router) {
	r.Group(func(gr chi.Router) {
		gr.Use(s.artifactTeamValidationMiddleware()) // Validate team_id from URL and team access
		s.mountArtifactsHandlers(gr)
	})
}

// mountArtifactsHandlers registers the domain's routes on an already-scoped
// router: the three generated read operations (#776, epic #122) plus the eleven
// that stay on chi handlers.
//
// Every route is registered at FULL LENGTH rather than inside an
// `r.Route("/api/v1/{team_id}/artifacts")` prefix group, because the generated
// handler registers absolute paths and a prefix Mount at the same pattern would
// shadow them — the route-drift gate catches exactly that, reporting the
// documented GETs as unserved. Same shape as mountMemoriesHandlers (#779).
//
// `/stats` still beats `/{project_id}`: chi is a radix trie and a static
// segment always wins over a param at the same position, whatever the
// registration order and whichever router registered it.
//
// Split out of setupArtifactsRoutes so tests can exercise the real route tree
// without the tenancy middleware.
func (s *Server) mountArtifactsHandlers(r chi.Router) {
	// recordResourceAccess wraps all three generated operations, where the chi
	// routes wrapped only the detail one. That is not a behaviour change: the
	// middleware records nothing unless the handler calls SetAccessedResourceID,
	// which only GetArtifact does — a list response carries no single resource
	// to attribute an access to.
	r.Group(func(rr chi.Router) {
		rr.Use(s.recordResourceAccess(resourceTypeArtifact))
		// Lock and unlock are this group's only writes; the audit log needs
		// their channel (#1513).
		rr.Use(s.annotateWriteSourceOnWrites)
		// An empty query value meant "no filter" to the chi parser these
		// handlers replaced; the generated binder would treat it as a present
		// parameter and 400. See dropEmptyQueryValues (#779).
		rr.Use(dropEmptyQueryValues)
		strict := artifactsgen.NewStrictHandlerWithOptions(
			&artifactsStrictServer{s: s},
			nil,
			artifactsgen.StrictHTTPServerOptions{
				RequestErrorHandlerFunc:  s.artifactsBindErrorHandler,
				ResponseErrorHandlerFunc: s.artifactsResponseErrorHandler,
			},
		)
		artifactsgen.HandlerWithOptions(strict, artifactsgen.ChiServerOptions{
			BaseRouter:       rr,
			ErrorHandlerFunc: s.artifactsBindErrorHandler,
		})
	})

	const base = "/api/v1/{team_id}/artifacts"
	r.With(s.annotateWriteSource).Post(base, s.handleCreateArtifact)
	r.Get(base+routePatternStats, s.handleGetArtifactStats)
	r.With(s.annotateWriteSource).Put(base+routePatternProjectSlug, s.handleUpdateArtifact)
	r.With(s.annotateWriteSource).Delete(base+routePatternProjectSlug, s.handleDeleteArtifact)
	// Artifact file attachments — DEPRECATED aliases of the universal
	// /api/v1/{team_id}/attachments endpoint (see setupAttachmentsRoutes).
	// Kept for one release so the frontend can cut over safely; remove once no
	// client uses the artifact-nested paths.
	r.Post(base+"/{project_id}/{slug}/attachments", s.handleUploadArtifactAttachment)
	r.Get(base+"/{project_id}/{slug}/attachments", s.handleListArtifactAttachments)
	r.Get(base+"/{project_id}/{slug}/attachments/{id}", s.handleDownloadArtifactAttachment)
	r.Delete(base+"/{project_id}/{slug}/attachments/{id}", s.handleDeleteArtifactAttachment)
	// Artifact content versions (generic content-versioning core, resource_type=artifact).
	r.Get(base+"/{project_id}/{slug}/versions", s.handleListArtifactVersions)
	r.Get(base+"/{project_id}/{slug}/versions/{version_number}", s.handleGetArtifactVersion)
	r.With(s.annotateWriteSource).
		Post(base+"/{project_id}/{slug}/versions/{version_number}/restore", s.handleRestoreArtifactVersion)
}

// setupAttachmentsRoutes registers the universal attachments endpoint. owner_type
// and owner_id are a collection filter (list) / creation attribute (upload) — never
// part of an item's identity — so get/delete are keyed only by the attachment id and
// authorized against the owner stored on the row. Same team-validation middleware
// as the artifact routes.
func (s *Server) setupAttachmentsRoutes(r chi.Router) {
	r.Route("/api/v1/{team_id}/attachments", func(r chi.Router) {
		r.Use(s.teamValidationMiddleware()) // Validate team_id from URL and team access
		r.Post("/", s.handleUploadAttachment)
		r.Get("/", s.handleListAttachments)
		r.Get("/{id}", s.handleDownloadAttachment)
		r.Delete("/{id}", s.handleDeleteAttachment)
	})
}

// setupTypesRoutes registers the resource-type-agnostic, team-customizable type
// (category) CRUD endpoints (#1846) under /api/v1/{team_id}/types. Like
// Notifications (#1713) the operations are served through oapi-codegen
// strict-server bindings — here in their own package (internal/server/gen/types)
// so this domain mounts independently of Notifications — wrapped in a group that
// applies the same team-scoped middleware (team membership) the
// hand-written team-scoped resources use.
func (s *Server) setupTypesRoutes(r chi.Router) {
	strict := typesgen.NewStrictHandlerWithOptions(
		&typesStrictServer{s: s},
		nil,
		typesgen.StrictHTTPServerOptions{
			RequestErrorHandlerFunc:  s.typesBindErrorHandler,
			ResponseErrorHandlerFunc: s.typesResponseErrorHandler,
		},
	)
	r.Group(func(gr chi.Router) {
		gr.Use(s.teamValidationMiddleware()) // Validate team_id from URL and team access
		typesgen.HandlerWithOptions(strict, typesgen.ChiServerOptions{
			BaseRouter:       gr,
			ErrorHandlerFunc: s.typesBindErrorHandler,
		})
	})
}

// setupStatusesRoutes mounts the generated Statuses strict-server handler: the
// team's custom resource statuses (epic #1263), under
// /api/v1/{team_id}/statuses. teamValidationMiddleware establishes membership
// of the URL's team, which is all the list requires; the writes are further
// authorized in the service (authz.TeamSettingsUpdate).
func (s *Server) setupStatusesRoutes(r chi.Router) {
	strict := statusesgen.NewStrictHandlerWithOptions(
		&statusesStrictServer{s: s},
		nil,
		statusesgen.StrictHTTPServerOptions{
			RequestErrorHandlerFunc:  s.statusesBindErrorHandler,
			ResponseErrorHandlerFunc: s.statusesResponseErrorHandler,
		},
	)
	r.Group(func(gr chi.Router) {
		gr.Use(s.teamValidationMiddleware()) // Validate team_id from URL and team access
		s.mountStatusesHandlers(gr, strict)
	})
}

// mountStatusesHandlers registers the Statuses routes and the body guard they
// rely on. It is separate from setupStatusesRoutes so the handler tests mount
// exactly what production does, minus the team middleware.
func (s *Server) mountStatusesHandlers(r chi.Router, strict statusesgen.ServerInterface) {
	r.Group(func(gr chi.Router) {
		gr.Use(rejectUnknownStatusBodyFields)
		statusesgen.HandlerWithOptions(strict, statusesgen.ChiServerOptions{
			BaseRouter:       gr,
			ErrorHandlerFunc: s.statusesBindErrorHandler,
		})
	})
}

// setupCommentsRoutes mounts the generated Comments strict-server handler under
// the team-scoped /api/v1/{team_id}/comments group (epic #272). REST-only — no
// MCP surface is registered for comments.
func (s *Server) setupCommentsRoutes(r chi.Router) {
	strict := commentsgen.NewStrictHandlerWithOptions(
		&commentsStrictServer{s: s},
		nil,
		commentsgen.StrictHTTPServerOptions{
			RequestErrorHandlerFunc:  s.commentsBindErrorHandler,
			ResponseErrorHandlerFunc: s.commentsResponseErrorHandler,
		},
	)
	r.Group(func(gr chi.Router) {
		gr.Use(s.teamValidationMiddleware()) // Validate team_id from URL and team access
		commentsgen.HandlerWithOptions(strict, commentsgen.ChiServerOptions{
			BaseRouter:       gr,
			ErrorHandlerFunc: s.commentsBindErrorHandler,
		})
	})
}

// setupTeamSettingsRoutes mounts the generated TeamSettings strict-server
// handler under a team-validated group (epic #487), mirroring
// setupRelationsRoutes. The tenancy middleware is what makes the SEARCH
// settings GET readable by any team member; the two writes and the settings
// audit read (#832) authorize team.settings.update further inside the service.
func (s *Server) setupTeamSettingsRoutes(r chi.Router) {
	strict := teamsettingsgen.NewStrictHandlerWithOptions(
		&teamSettingsStrictServer{s: s},
		nil,
		teamsettingsgen.StrictHTTPServerOptions{
			RequestErrorHandlerFunc:  s.teamSettingsBindErrorHandler,
			ResponseErrorHandlerFunc: s.teamSettingsResponseErrorHandler,
		},
	)
	r.Group(func(gr chi.Router) {
		gr.Use(s.teamValidationMiddleware()) // Validate team_id from URL and team access
		// The spec declares additionalProperties:false + all-required on the update
		// bodies; oapi-codegen enforces neither, so these do (see the middleware).
		// Both are path-scoped to their own domain — this group also serves the
		// settings audit read.
		gr.Use(s.requireCompleteSearchSettingsBody)
		gr.Use(s.requireCompleteAISummarySettingsBody)
		teamsettingsgen.HandlerWithOptions(strict, teamsettingsgen.ChiServerOptions{
			BaseRouter:       gr,
			ErrorHandlerFunc: s.teamSettingsBindErrorHandler,
		})
	})
}

// setupFreshnessRoutes mounts the generated Freshness strict-server handler
// under a team-validated group (epic #726), mirroring setupTeamSettingsRoutes.
// The tenancy middleware is what makes the two reads open to any team member;
// every write authorizes team.settings.update inside the service.
func (s *Server) setupFreshnessRoutes(r chi.Router) {
	strict := freshnessgen.NewStrictHandlerWithOptions(
		&freshnessStrictServer{s: s},
		nil,
		freshnessgen.StrictHTTPServerOptions{
			RequestErrorHandlerFunc:  s.freshnessBindErrorHandler,
			ResponseErrorHandlerFunc: s.freshnessResponseErrorHandler,
		},
	)
	r.Group(func(gr chi.Router) {
		gr.Use(s.teamValidationMiddleware()) // Validate team_id from URL and team access
		// The spec declares additionalProperties:false + all-required on both PUT
		// bodies; oapi-codegen enforces neither, so this does.
		gr.Use(s.requireCompleteFreshnessBody)
		freshnessgen.HandlerWithOptions(strict, freshnessgen.ChiServerOptions{
			BaseRouter:       gr,
			ErrorHandlerFunc: s.freshnessBindErrorHandler,
		})
	})
}

// setupMetadataRoutes mounts the generated Metadata strict-server handler under
// a team-validated group (epic #519), mirroring setupRelationsRoutes. Both
// operations are reads, so the tenancy middleware is the whole authorization
// story: any team member may discover the keys and values on rows they can
// already list.
func (s *Server) setupMetadataRoutes(r chi.Router) {
	strict := metadatagen.NewStrictHandlerWithOptions(
		&metadataStrictServer{s: s},
		nil,
		metadatagen.StrictHTTPServerOptions{
			RequestErrorHandlerFunc:  s.metadataBindErrorHandler,
			ResponseErrorHandlerFunc: s.metadataResponseErrorHandler,
		},
	)
	r.Group(func(gr chi.Router) {
		gr.Use(s.teamValidationMiddleware()) // Validate team_id from URL and team access
		metadatagen.HandlerWithOptions(strict, metadatagen.ChiServerOptions{
			BaseRouter:       gr,
			ErrorHandlerFunc: s.metadataBindErrorHandler,
		})
	})
}

// setupRelationsRoutes mounts the generated Relations strict-server handler
// under a team-validated group (epic #421), mirroring setupCommentsRoutes.
func (s *Server) setupRelationsRoutes(r chi.Router) {
	strict := relationsgen.NewStrictHandlerWithOptions(
		&relationsStrictServer{s: s},
		nil,
		relationsgen.StrictHTTPServerOptions{
			RequestErrorHandlerFunc:  s.relationsBindErrorHandler,
			ResponseErrorHandlerFunc: s.relationsResponseErrorHandler,
		},
	)
	r.Group(func(gr chi.Router) {
		gr.Use(s.teamValidationMiddleware()) // Validate team_id from URL and team access
		relationsgen.HandlerWithOptions(strict, relationsgen.ChiServerOptions{
			BaseRouter:       gr,
			ErrorHandlerFunc: s.relationsBindErrorHandler,
		})
	})
}

// artifactTeamValidationMiddleware validates team_id from URL path and team access for artifact operations
// This middleware reuses the same validation logic as prompts
func (s *Server) artifactTeamValidationMiddleware() func(http.Handler) http.Handler {
	return s.teamValidationMiddleware()
}

func (s *Server) setupBlueprintRoutes(r chi.Router) {
	r.Group(func(gr chi.Router) {
		gr.Use(s.teamValidationMiddleware()) // Validate team_id from URL and team access
		s.mountBlueprintsHandlers(gr)
	})
}

// mountBlueprintsHandlers registers the domain's routes on an already-scoped
// router: the three generated read operations (#778, epic #122) plus the seven
// that stay on chi handlers.
//
// Every route is registered at FULL LENGTH rather than inside an
// `r.Route("/api/v1/{team_id}/blueprints")` prefix group, because the generated
// handler registers absolute paths and a prefix Mount at the same pattern would
// shadow them — the route-drift gate catches exactly that, reporting the
// documented GETs as unserved. Same shape as mountArtifactsHandlers (#776).
//
// `/stats` still beats `/{project_id}`: chi is a radix trie and a static segment
// always wins over a param at the same position, whatever the registration
// order and whichever router registered it.
//
// Split out of setupBlueprintRoutes so tests can exercise the real route tree
// without the tenancy middleware.
func (s *Server) mountBlueprintsHandlers(r chi.Router) {
	// recordResourceAccess wraps all three generated operations, where the chi
	// routes wrapped only the detail one. That is not a behaviour change: the
	// middleware records nothing unless the handler calls SetAccessedResourceID,
	// which only GetBlueprint does — a list response carries no single resource
	// to attribute an access to.
	r.Group(func(rr chi.Router) {
		rr.Use(s.recordResourceAccess(resourceTypeBlueprint))
		// Lock and unlock are this group's only writes; the audit log needs
		// their channel (#1513).
		rr.Use(s.annotateWriteSourceOnWrites)
		// An empty query value meant "no filter" to the chi parser these
		// handlers replaced; the generated binder would treat it as a present
		// parameter and 400. See dropEmptyQueryValues (#779).
		rr.Use(dropEmptyQueryValues)
		strict := blueprintsgen.NewStrictHandlerWithOptions(
			&blueprintsStrictServer{s: s},
			nil,
			blueprintsgen.StrictHTTPServerOptions{
				RequestErrorHandlerFunc:  s.blueprintsBindErrorHandler,
				ResponseErrorHandlerFunc: s.blueprintsResponseErrorHandler,
			},
		)
		blueprintsgen.HandlerWithOptions(strict, blueprintsgen.ChiServerOptions{
			BaseRouter:       rr,
			ErrorHandlerFunc: s.blueprintsBindErrorHandler,
		})
	})

	const base = "/api/v1/{team_id}/blueprints"
	r.With(s.annotateWriteSource).Post(base, s.handleCreateBlueprint)
	r.Get(base+routePatternStats, s.handleGetBlueprintStats)
	r.With(s.annotateWriteSource).Put(base+routePatternProjectSlug, s.handleUpdateBlueprint)
	r.With(s.annotateWriteSource).Delete(base+routePatternProjectSlug, s.handleDeleteBlueprint)
	// Blueprint content versions (generic content-versioning core, resource_type=blueprint).
	r.Get(base+"/{project_id}/{slug}/versions", s.handleListBlueprintVersions)
	r.Get(base+"/{project_id}/{slug}/versions/{version_number}", s.handleGetBlueprintVersion)
	r.With(s.annotateWriteSource).
		Post(base+"/{project_id}/{slug}/versions/{version_number}/restore", s.handleRestoreBlueprintVersion)
}

func (s *Server) setupFeedsRoutes(r chi.Router) {
	// Feeds are free-tier accessible — intentionally no subscriptionMiddleware (issue #1128).
	// Feed CRUD — team-scoped
	r.Route("/api/v1/{team_id}/feeds", func(r chi.Router) {
		r.Use(s.teamValidationMiddleware())
		r.With(s.annotateWriteSource).Post("/", s.handleCreateFeed)
		r.Get("/", s.handleListFeeds)
		r.Get(routePatternFeedID, s.handleGetFeed)
		r.With(s.annotateWriteSource).Put(routePatternFeedID, s.handleUpdateFeed)
		r.With(s.annotateWriteSource).Delete(routePatternFeedID, s.handleDeleteFeed)

		// Items nested under a specific feed
		r.With(s.annotateWriteSource).Post("/{feed_id}/items", s.handleCreateFeedItem)
		r.Get("/{feed_id}/items", s.handleListFeedItemsByFeed)
	})

	// Cross-feed item list — team-scoped
	r.Route("/api/v1/{team_id}/feed-items", func(r chi.Router) {
		r.Use(s.teamValidationMiddleware())
		r.Get("/", s.handleListFeedItems)
		r.Get("/{item_id}", s.handleGetFeedItem)
		r.With(s.annotateWriteSource).Post("/{item_id}/archive", s.handleArchiveFeedItem)
		r.With(s.annotateWriteSource).Post("/{item_id}/unarchive", s.handleUnarchiveFeedItem)
		r.With(s.annotateWriteSource).Delete("/{item_id}", s.handleDeleteFeedItem)
		// Threaded replies
		r.Post("/{item_id}/replies", s.handleCreateFeedItemReply)
		r.Get("/{item_id}/replies", s.handleListFeedItemReplies)
	})
}

func (s *Server) setupNotificationsRoutes(r chi.Router) {
	// #1713 PoC: the four REST notification operations are mounted through
	// the oapi-codegen strict-server bindings (internal/server/gen) instead
	// of direct registrations — handler signatures are generated from
	// openapi.yaml, so payload-level spec drift is a compile error for this
	// domain. Middleware (rate limit, flexible auth) is inherited from the
	// protected group exactly as before.
	strict := gen.NewStrictHandlerWithOptions(
		&notificationsStrictServer{s: s},
		nil,
		gen.StrictHTTPServerOptions{
			RequestErrorHandlerFunc:  s.notificationsBindErrorHandler,
			ResponseErrorHandlerFunc: s.notificationsResponseErrorHandler,
		},
	)
	gen.HandlerWithOptions(strict, gen.ChiServerOptions{
		BaseRouter:       r,
		ErrorHandlerFunc: s.notificationsBindErrorHandler,
	})
}

func (s *Server) setupActivitiesRoutes(r chi.Router) {
	r.Route("/api/v1/activities", func(r chi.Router) {
		r.Get("/", s.handleActivitiesGet)
		r.Get(routePatternStats, s.handleActivitiesStatsGet)
		r.Get("/types", s.handleActivitiesTypesGet)
		r.Get("/entity-types", s.handleActivitiesEntityTypesGet)
		r.Get("/{id}", s.handleActivityGet)
		r.Post("/", s.handleActivityPost)
	})
}

func (s *Server) setupAgentsRoutes(r chi.Router) {
	r.Route("/api/v1/{team_id}/agents", func(r chi.Router) {
		r.Use(s.teamValidationMiddleware()) // Validate team_id from URL and team access
		r.Post("/", s.handleCreateAgent)
		r.Post("/preview-card", s.handlePreviewAgentCard)
		r.Get("/", s.handleListAgents)
		r.Get(routePatternStats, s.handleGetAgentStats)
		r.With(s.recordResourceAccess(resourceTypeAgent)).Get("/{id}", s.handleGetAgent)
		r.Put("/{id}", s.handleUpdateAgent)
		r.Put("/{id}/credentials", s.handleUpdateAgentCredentials)
		r.Delete("/{id}", s.handleDeleteAgent)
		r.Post("/{id}/execute", s.handleExecuteAgent)
		r.Post("/{id}/executions", s.handleStartAgentExecution)
		r.Get("/{id}/executions", s.handleListAgentExecutions)
		r.Get("/{id}/conversations", s.handleListAgentConversations)
		r.Put("/executions/{execution_id}", s.handleCompleteAgentExecution)
		r.Get("/executions/{execution_id}", s.handleGetAgentExecution)
		r.Post("/executions/{execution_id}/cancel", s.handleCancelExecution)
		r.Get("/executions/{id}/status", s.handleGetExecutionStatus)
		r.Get("/executions/{id}/events", s.handleGetExecutionEvents)
		r.Get("/conversations/{conversation_id}/executions", s.handleGetConversationExecutions)
	})
}

// agentTeamValidationMiddleware validates team_id from URL path and team access for agent operations
// This middleware reuses the same validation logic as prompts
// setupMemoriesRoutes mounts the memories domain: the two READ operations on the
// generated strict server (issue #779, epic #122) and everything else on its chi
// handler.
//
// The generated handler registers ABSOLUTE paths, so — as in
// setupEmbeddingProvidersRoutes — the converted operations cannot live inside an
// `r.Route("/api/v1/{team_id}/memories")` prefix group; the write and versions
// routes therefore keep their own group and both mounts carry the same tenancy
// middleware.
func (s *Server) setupMemoriesRoutes(r chi.Router) {
	r.Group(func(gr chi.Router) {
		gr.Use(s.memoryTeamValidationMiddleware()) // Validate team_id from URL and team access
		s.mountMemoriesHandlers(gr)
	})
}

// mountMemoriesHandlers registers the domain's routes on an already-scoped
// router: the two generated read operations plus the write and versions routes
// that stay on chi handlers (later slices of #122).
//
// Every route is registered at FULL LENGTH rather than inside an
// `r.Route("/api/v1/{team_id}/memories")` prefix group, because the generated
// handler registers absolute paths and a prefix Mount at the same pattern would
// shadow them — the route-drift gate catches exactly that, reporting the
// documented GET as unserved. Same shape as mountEmbeddingProvidersHandlers.
//
// Split out of setupMemoriesRoutes so tests can exercise the real route tree
// without the tenancy middleware.
func (s *Server) mountMemoriesHandlers(r chi.Router) {
	// recordResourceAccess wraps both generated operations, where the chi routes
	// wrapped only the detail one. That is not a behaviour change: the
	// middleware records nothing unless the handler calls SetAccessedResourceID,
	// which only GetMemory does — a list response carries no single resource to
	// attribute an access to.
	r.Group(func(rr chi.Router) {
		rr.Use(s.recordResourceAccess(resourceTypeMemory))
		rr.Use(dropEmptyQueryValues)
		strict := memoriesgen.NewStrictHandlerWithOptions(
			&memoriesStrictServer{s: s},
			nil,
			memoriesgen.StrictHTTPServerOptions{
				RequestErrorHandlerFunc:  s.memoriesBindErrorHandler,
				ResponseErrorHandlerFunc: s.memoriesResponseErrorHandler,
			},
		)
		memoriesgen.HandlerWithOptions(strict, memoriesgen.ChiServerOptions{
			BaseRouter:       rr,
			ErrorHandlerFunc: s.memoriesBindErrorHandler,
		})
	})

	const base = "/api/v1/{team_id}/memories"
	r.With(s.annotateWriteSource).Post(base, s.handleCreateMemory)
	r.With(s.annotateWriteSource).Put(base+"/{id}", s.handleUpdateMemory)
	r.With(s.annotateWriteSource).Delete(base+"/{id}", s.handleDeleteMemory)
	// Memory content versions
	r.Get(base+"/{id}/versions", s.handleListMemoryVersions)
	r.Get(base+"/{id}/versions/{version_number}", s.handleGetMemoryVersion)
	r.With(s.annotateWriteSource).
		Post(base+"/{id}/versions/{version_number}/restore", s.handleRestoreMemoryVersion)
}

// memoryTeamValidationMiddleware validates team_id from URL path and team access for memory operations
// This middleware reuses the same validation logic as prompts
func (s *Server) memoryTeamValidationMiddleware() func(http.Handler) http.Handler {
	return s.teamValidationMiddleware()
}

func (s *Server) setupSearchRoutes(r chi.Router) {
	r.Route("/api/v1/{team_id}/search", func(r chi.Router) {
		r.Use(s.teamValidationMiddleware()) // Validate team_id from URL and team access
		r.Post("/", s.handleSearch)
	})
	// The summary (#1073) is strict-server generated, and the generated handler
	// registers its ABSOLUTE path, so it cannot live inside the /search subrouter
	// above. It is mounted on its own team-validated group instead; chi prefers
	// the static /search/summary segment over that subrouter's catch-all.
	r.Group(func(gr chi.Router) {
		gr.Use(s.teamValidationMiddleware()) // Validate team_id from URL and team access
		s.mountSearchSummaryHandlers(gr)
	})
}

// mountSearchSummaryHandlers registers the search summary's generated route on
// an already-scoped router. Split out so tests can exercise the real route
// without the tenancy middleware.
func (s *Server) mountSearchSummaryHandlers(r chi.Router) {
	strict := searchsummarygen.NewStrictHandlerWithOptions(
		&searchSummaryStrictServer{s: s},
		nil,
		searchsummarygen.StrictHTTPServerOptions{
			RequestErrorHandlerFunc:  s.searchSummaryBindErrorHandler,
			ResponseErrorHandlerFunc: s.searchSummaryResponseErrorHandler,
		},
	)
	searchsummarygen.HandlerWithOptions(strict, searchsummarygen.ChiServerOptions{
		BaseRouter:       r,
		ErrorHandlerFunc: s.searchSummaryBindErrorHandler,
	})
}

// setupResourceAccessMetricsRoutes registers the read-only resource access
// analytics endpoint. It is intentionally free-tier (no subscriptionMiddleware),
// mirroring feeds — read analytics stays accessible to all team members.
func (s *Server) setupResourceAccessMetricsRoutes(r chi.Router) {
	r.Route("/api/v1/{team_id}/resource-access-metrics", func(r chi.Router) {
		r.Use(s.teamValidationMiddleware()) // Validate team_id from URL and team access
		r.Get("/", s.handleGetResourceAccessMetrics)
	})
}

func (s *Server) setupProjectsRoutes(r chi.Router) {
	r.Route("/api/v1/{team_id}/projects", func(r chi.Router) {
		r.Use(s.teamValidationMiddleware()) // Validate team_id from URL and team access
		r.With(s.annotateWriteSource).Post("/", s.handleCreateProject)
		r.Get("/", s.handleListProjects)
		r.Get("/{slug}/stats", s.handleGetProjectStats)
		r.With(s.recordResourceAccess(resourceTypeProject)).Get(routePatternSlug, s.handleGetProject)
		r.With(s.annotateWriteSource).Put(routePatternSlug, s.handleUpdateProject)
		r.With(s.annotateWriteSource).Delete(routePatternSlug, s.handleDeleteProject)

		// Project migration endpoints.
		r.Get("/{project_id}/migration/inventory", s.handleGetMigrationInventory)
		r.With(s.annotateWriteSource).Post("/{project_id}/migration", s.handleMigrateProject)
	})
}

// setupTeamRolesRoutes registers the role-management operations (#222, #1745):
// add members, change a member's role and transfer ownership. They are spec-first strict-server
// bound from their own `Team Roles` tag/package — see handlers_teamroles.go.
//
// Unlike setupTypesRoutes, no teamValidationMiddleware is mounted: it reads
// {team_id} while these routes use {id}, and chi forbids two wildcard names at
// the same position (the same constraint documented in setupTeamsRoutes below).
// Nothing is lost — AuthorizationService.Can resolves the caller's membership
// itself, so a non-member is denied with a 403 rather than slipping through,
// and the generated layer rejects a malformed team UUID with a 400.
//
// These absolute routes coexist with the r.Route("/api/v1/teams", ...) subtree
// registered below; chi resolves both correctly.
func (s *Server) setupTeamRolesRoutes(r chi.Router) {
	strict := teamrolesgen.NewStrictHandlerWithOptions(
		&teamRolesStrictServer{s: s},
		nil,
		teamrolesgen.StrictHTTPServerOptions{
			RequestErrorHandlerFunc:  s.teamRolesBindErrorHandler,
			ResponseErrorHandlerFunc: s.teamRolesResponseErrorHandler,
		},
	)
	teamrolesgen.HandlerWithOptions(strict, teamrolesgen.ChiServerOptions{
		BaseRouter:       r,
		ErrorHandlerFunc: s.teamRolesBindErrorHandler,
	})
}

func (s *Server) setupTeamsRoutes(r chi.Router) {
	r.Route("/api/v1/teams", func(r chi.Router) {
		r.Post("/", s.handleCreateTeam)
		r.Get("/", s.handleListTeams)
		r.Get("/{id}", s.handleGetTeam)
		r.Put("/{id}", s.handleUpdateTeam)
		r.Delete("/{id}", s.handleDeleteTeam)

		// Team analytics endpoints (read-only). Authorization is performed in the
		// handlers via validateTeamAccess rather than teamValidationMiddleware,
		// because these routes share the {id} path param and the middleware reads
		// {team_id} (chi forbids two wildcard names at the same position).
		r.Get("/{id}/stats", s.handleGetTeamStats)
		r.Get("/{id}/resource-access-metrics", s.handleGetTeamResourceAccessMetrics)
		r.Get("/{id}/feed-creation-metrics", s.handleGetTeamFeedCreationMetrics)
		r.Get("/{id}/top-accessed-resources", s.handleGetTeamTopAccessedResources)

		// Team members endpoints
		r.Route("/{id}/members", func(r chi.Router) {
			r.Get("/", s.handleGetTeamMembers)
			r.Delete("/{userId}", s.handleRemoveTeamMember)
		})

	})

	// Global invitation endpoints (no team ID required)
	r.Route("/api/v1/invitations", func(r chi.Router) {
		r.Get("/pending", s.handleGetPendingInvitations)
		// {token} routes registered AFTER fixed paths so chi matches "pending" first.
		r.Get("/{token}", s.handleGetInvitationByToken)
		r.Post("/{token}/accept", s.handleAcceptInvitation)
		r.Post("/{token}/reject", s.handleRejectInvitation)
	})
}

func (s *Server) setupGitHubIntegrationRoutes(r chi.Router) {
	r.Route("/api/v1/{team_id}/integrations/github", func(r chi.Router) {
		r.Use(s.teamValidationMiddleware())
		r.Get("/status", s.handleGitHubStatus)
		r.Get("/install-url", s.handleGitHubInstallURL)
		r.Post("/callback", s.handleGitHubCallback)
		r.Get("/repositories", s.handleGitHubRepositories)
		r.With(s.annotateWriteSource).Post("/repositories/{repo_id}/import-project", s.handleGitHubImportProject)
		r.With(s.annotateWriteSource).Post("/import-blueprints", s.handleGitHubImportBlueprints)
		r.Delete("/disconnect", s.handleGitHubDisconnect)
	})
}

// setupGitHubAppConfigRoutes registers the per-team GitHub App configuration
// operations (#479) onto an already-mounted router. It deliberately registers
// only the verbs — the prefix and teamValidationMiddleware are applied by the
// caller — so handler tests can mount this exact function and therefore cover
// the real route table rather than a hand-copied one. That is the provider
// convention (see setupModelProvidersRoutes).
func (s *Server) setupGitHubAppConfigRoutes(r chi.Router) {
	r.Get("/", s.handleGetGitHubAppConfig)
	r.Post("/", s.handleCreateGitHubAppConfig)
	r.Put("/", s.handleUpdateGitHubAppConfig)
	r.Delete("/", s.handleDeleteGitHubAppConfig)
	r.Post("/validate", s.handleValidateGitHubAppConfig)
	r.Post("/rotate-webhook-token", s.handleRotateGitHubAppWebhookToken)
}

// githubAppConfigMountPrefixes are the two paths the App configuration surface
// is served on: the integrations prefix groups it with the rest of the GitHub
// integration, and the settings prefix is what the SPA calls.
//
// The literal "/app" segment sits beside the integrations mount's existing
// "/status", "/install-url" and friends — chi matches literal path segments
// before wildcards, so there is no shadowing.
var githubAppConfigMountPrefixes = []string{
	"/api/v1/{team_id}/integrations/github/app",
	"/api/v1/{team_id}/settings/github-app",
}

// mountGitHubAppConfigRoutes applies the prefixes and team-membership
// middleware. The owner/admin check lives in the service, not here.
func (s *Server) mountGitHubAppConfigRoutes(r chi.Router) {
	for _, prefix := range githubAppConfigMountPrefixes {
		r.Route(prefix, func(r chi.Router) {
			r.Use(s.teamValidationMiddleware())
			s.setupGitHubAppConfigRoutes(r)
		})
	}
}

// setupTeamEmailProviderRoutes registers the per-team email provider operations
// (#503) onto an already-mounted router. It registers only the verbs — the prefix
// and teamValidationMiddleware are applied by the caller — so handler tests can
// mount this exact function and therefore cover the real route table rather than a
// hand-copied one. That is the provider convention.
func (s *Server) setupTeamEmailProviderRoutes(r chi.Router) {
	r.Get("/", s.handleGetTeamEmailProvider)
	r.Put("/", s.handleUpsertTeamEmailProvider)
	r.Delete("/", s.handleDeleteTeamEmailProvider)
	r.Post("/test", s.handleTestTeamEmailProvider)
}

// teamEmailProviderMountPrefixes are the two paths the email provider surface is
// served on: the bare prefix for CLI and API clients, and the settings prefix the
// SPA calls. A team has at most one provider, so this is a singleton
// sub-resource — there is no id segment and no list operation.
var teamEmailProviderMountPrefixes = []string{
	"/api/v1/{team_id}/email-provider",
	"/api/v1/{team_id}/settings/email-provider",
}

// mountTeamEmailProviderRoutes applies the prefixes and team-membership
// middleware. The owner/admin check lives in the service, not here, so GET stays
// available to any member while the writes are gated.
func (s *Server) mountTeamEmailProviderRoutes(r chi.Router) {
	for _, prefix := range teamEmailProviderMountPrefixes {
		r.Route(prefix, func(r chi.Router) {
			r.Use(s.teamValidationMiddleware())
			s.setupTeamEmailProviderRoutes(r)
		})
	}
}

// setupFlexibleAuthRoutes registers the authenticated endpoints that opt out of IP
// rate limiting. Since #649 removed the resource-usage group, the MCP mount is the
// only one left — it authenticates via AuthKit bearer JWTs, not the cookie-or-API-key
// flexibleAuthMiddleware the function is named for.
//
// These routes are intentionally NOT IP-rate-limited. The MCP mount is the reason:
// it opens a long-lived SSE stream plus rapid tool calls from authenticated
// automation clients, and a per-IP request-count limit tuned for the human-facing
// API (1000/min) would throttle that legitimate traffic. Abuse here is bounded by
// authentication (a valid API key or session is required) rather than by IP rate
// limiting.
func (s *Server) setupFlexibleAuthRoutes() {
	// MCP server endpoint - an OAuth 2.1 resource server (MCP authorization spec
	// 2025-06-18). It accepts only AuthKit-issued bearer JWTs minted for the MCP
	// resource audience; the legacy ?api_key query path and header API keys are not
	// honored here. This is a single user-scoped endpoint: there is no team in the
	// URL. Team-scoped tools take a required team_id parameter validated per call.
	// NOTE: the "/mcp/" route prefix is also referenced by the metrics middleware's
	// streaming-detection fallback (metrics.isStreamingResponse / mcpStreamRoutePrefix).
	// A GET here opens a long-lived SSE stream excluded from the latency histogram;
	// if this mount path changes, update mcpStreamRoutePrefix to match.
	s.setupMCPRoutes()
}

// teamValidationMiddleware validates team_id from URL path and team access
// This middleware extracts team_id from chi URL parameters, validates it's a valid UUID,
// checks team access, and puts the resolved access in the request context so
// permission checks further down do not look it up again.
// A member passes on every route. A manager passes where the route is
// classified authz.SurfaceManagement. A share reader passes where the route is
// marked ReaderAllowed. A manager who is also a share reader passes on either;
// everything else is refused like anyone who is not in the team (#1706).
func (s *Server) teamValidationMiddleware() func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			userID := r.Context().Value(contextKeyUserID).(string)
			teamID := chi.URLParam(r, "team_id")

			// Validate UUID format
			if _, err := uuid.Parse(teamID); err != nil {
				writeErrorResponse(w, r, "bad_request", "team_id must be a valid UUID", http.StatusBadRequest)
				return
			}

			// Validate team access
			access, err := s.container.TeamAccessResolver().ResolveTeamAccess(r.Context(), userID, teamID)
			if err != nil || !admitsRouteAccess(r, access) {
				writeErrorResponse(w, r, "access_denied", "Access denied", http.StatusForbidden)
				return
			}

			next.ServeHTTP(w, r.WithContext(services.WithTeamAccess(r.Context(), access)))
		})
	}
}

// admitsRouteAccess reports whether the resolved team access admits r.
func admitsRouteAccess(r *http.Request, access services.TeamAccess) bool {
	if access.IsMember() {
		return true
	}
	if !access.IsManager() && !access.IsShareReader() {
		return false
	}
	policy, ok := routeAccessPolicy(r)
	if !ok {
		return false
	}
	return (access.IsManager() && policy.Surface == authz.SurfaceManagement) ||
		(access.IsShareReader() && policy.ReaderAllowed)
}

type routedPathContextKey struct{}

// recordRoutedPath puts the path the root router is about to route on in the
// request context, for routeAccessPolicy. It must be the root router's last
// middleware: an earlier one may change that path (stripAPITrailingSlash), and
// chi overwrites it while descending.
func recordRoutedPath(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// The same choice chi makes in Mux.routeHTTP.
		path := r.URL.Path
		if r.URL.RawPath != "" {
			path = r.URL.RawPath
		}
		if current := chi.RouteContext(r.Context()); current != nil && current.RoutePath != "" {
			path = current.RoutePath
		}
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), routedPathContextKey{}, path)))
	})
}

// routeSurface returns the surface of the operation the request is for, or ""
// when it is not a classified team operation, which callers must refuse.
func routeSurface(r *http.Request) authz.Surface {
	policy, _ := routeAccessPolicy(r)
	return policy.Surface
}

// routeAccessPolicy returns the access policy of the operation the request is
// for, or ok=false when it is not a classified team operation, which callers
// must refuse.
//
// It matches the routed path against the whole router again: chi fills in the
// route pattern as it descends, so a middleware mounted on a prefix sees only
// that prefix.
func routeAccessPolicy(r *http.Request) (authz.OperationPolicy, bool) {
	current := chi.RouteContext(r.Context())
	path, recorded := r.Context().Value(routedPathContextKey{}).(string)
	if !recorded || current == nil || current.Routes == nil {
		return authz.OperationPolicy{}, false
	}
	matched := chi.NewRouteContext()
	if !current.Routes.Match(matched, r.Method, path) {
		return authz.OperationPolicy{}, false
	}
	pattern := matched.RoutePattern()
	// What chi is serving has to agree. If the two ever differ, the answer would
	// be about another route.
	if !strings.HasPrefix(pattern, strings.TrimSuffix(current.RoutePattern(), "/*")) {
		return authz.OperationPolicy{}, false
	}
	return authz.OperationAccess(r.Method, pattern)
}

func (s *Server) handlePing(w http.ResponseWriter, r *http.Request) {
	logger := contextkeys.GetLoggerFromContext(r.Context())
	logger.With(
		"handler", "handlePing",
		"user_agent", r.Header.Get("User-Agent"),
		"remote_ip", clientIP(r),
	).Info("Ping endpoint accessed")
	w.Header().Set("Content-Type", "text/plain")
	w.WriteHeader(http.StatusOK)
	if _, err := w.Write([]byte("pong")); err != nil {
		logger.With("error", err).Error("Failed to write response")
	}
}

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	logger := contextkeys.GetLoggerFromContext(r.Context())
	logger.With(
		"handler", "handleHealth",
		"user_agent", r.Header.Get("User-Agent"),
		"remote_ip", clientIP(r),
	).Info("Health endpoint accessed")

	sha := s.config.Server.ReleaseSHA
	if len(sha) > 8 {
		sha = sha[:8]
	}

	resp := struct {
		Status string `json:"status"`
		SHA    string `json:"sha"`
	}{Status: "healthy", SHA: sha}

	writeOK(w, resp, s.logger)
}

// startBackgroundWork starts what the server runs beside serving requests.
// Everything it starts stops when ctx ends.
func (s *Server) startBackgroundWork(ctx context.Context) error {
	// Ensure an active OAuth AS signing key exists and start periodic rotation,
	// tied to the server's shutdown context.
	if s.oauthAS != nil {
		if err := s.oauthAS.Start(ctx); err != nil {
			return fmt.Errorf("failed to start OAuth authorization server: %w", err)
		}
	}

	// Delete dead one-time account links hourly. Not part of the authorization
	// server: it runs whether or not that is enabled.
	go s.runAccountLinkSweep(ctx, accountLinkSweepInterval)
	// Delete expired server-side session rows hourly (#1646).
	go s.runSessionSweep(ctx, sessionSweepInterval)
	// Delete audit events past the retention daily (#1512).
	go s.runAuditPurge(ctx, auditPurgeInterval)
	// Delete removed members' private workspaces past their purge date daily (#1747).
	go s.runWorkspacePurge(ctx, workspacePurgeInterval)
	// Delete the organizations whose scheduled deletion is due daily (#1780).
	go s.runOrganizationPurge(ctx, organizationPurgeInterval)
	// Retire accounts with no organization membership past their purge date
	// daily (#1748).
	go s.runAccountPurge(ctx, accountPurgeInterval)
	return nil
}

func (s *Server) Start(ctx context.Context) error {
	if err := s.startBackgroundWork(ctx); err != nil {
		return err
	}

	srv := &http.Server{
		Addr:              ":" + s.port,
		Handler:           s.router,
		ReadHeaderTimeout: serverReadHeaderTimeout, // Prevent Slowloris attacks
		ReadTimeout:       serverReadTimeout,       // Bound total time to read the request
		WriteTimeout:      serverWriteTimeout,      // Bound total time to write the response
		IdleTimeout:       serverIdleTimeout,       // Bound keep-alive idle connections
	}

	go func() { // #nosec G118 -- ctx is already done when this runs; Background is correct for shutdown
		<-ctx.Done()
		s.logger.Info("Shutting down server...")

		// 8 seconds allows in-flight requests to complete and publish events before Container.Close() drains the event bus
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cancel()

		// Shutdown tracer first to flush any pending traces
		if s.tracer != nil {
			s.logger.Info("Shutting down tracer provider...")
			if err := s.tracer.Shutdown(shutdownCtx); err != nil {
				s.logger.Error("Tracer shutdown error", "error", err)
			}
		}

		// Shutdown metrics to flush any pending metrics
		if s.metrics != nil {
			s.logger.Info("Shutting down metrics provider...")
			if err := s.metrics.Shutdown(shutdownCtx); err != nil {
				s.logger.Error("Metrics shutdown error", "error", err)
			}
		}

		if err := srv.Shutdown(shutdownCtx); err != nil {
			s.logger.Error("Server shutdown error", "error", err)
		}
	}()

	s.logger.With("port", s.port).Info("Starting server")
	return srv.ListenAndServe()
}
