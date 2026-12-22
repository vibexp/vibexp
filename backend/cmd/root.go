package cmd

import (
	"context"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"runtime/debug"
	"syscall"
	"time"

	"github.com/spf13/cobra"

	"github.com/vibexp/vibexp/internal/config"
	"github.com/vibexp/vibexp/internal/container"
	"github.com/vibexp/vibexp/internal/database"
	"github.com/vibexp/vibexp/internal/logging"
	"github.com/vibexp/vibexp/internal/scheduler"
	"github.com/vibexp/vibexp/internal/server"
	"github.com/vibexp/vibexp/internal/services"
)

// buildSHA and buildDate are set at build time via ldflags, e.g.:
//
//	go build -ldflags "-X github.com/vibexp/vibexp/cmd.buildSHA=abc1234 \
//	                    -X github.com/vibexp/vibexp/cmd.buildDate=2026-07-09T12:00:00Z"
//
// The release image (backend/Dockerfile + .github/workflows/release.yml) injects
// them so production builds are self-identifying; the default local build leaves
// them empty and falls back to the VCS build info, then the "dev"/"unknown"
// sentinels.
var (
	buildSHA  = ""
	buildDate = ""
)

// configPath is the --config flag value: the path to the config.yaml to load.
// Empty falls back to VIBEXP_CONFIG_FILE, then ./config.yaml (handled by config.Load).
var configPath string

var rootCmd = &cobra.Command{
	Use:   "vibexp",
	Short: "Vibexp.io - Web application with server endpoints",
	Long:  `Vibexp.io application that provides web server functionality with various endpoints.`,
	Run:   runServer,
}

func init() {
	rootCmd.PersistentFlags().StringVar(&configPath, "config", "",
		"path to the config.yaml file (default: $VIBEXP_CONFIG_FILE or ./config.yaml)")
}

func Execute() {
	if err := rootCmd.Execute(); err != nil {
		slog.Error("Failed to execute command", "error", err)
		os.Exit(1)
	}
}

func runServer(cmd *cobra.Command, args []string) {
	cfg := loadConfiguration()
	logger := configureLogger(cfg)
	logDeprecationWarnings(cfg, logger)
	db := initializeDatabase(cfg, logger)
	defer closeDatabase(db, logger)

	runMigrations(db, logger)
	srv := server.New(cfg.Server.Port, db, cfg.Security.APIKeyCommon, cfg, logger)

	ctx, cancel := setupShutdownContext(logger)
	defer cancel()
	defer closeContainer(srv.Container(), logger)

	// Import the deprecated config.yaml sections into the database before
	// anything can send mail (#1190).
	runStartupImports(ctx, srv.Container())

	// Mint and log the setup URL when no identity provider is enabled (#1236),
	// or on every boot under auth.recovery_mode (#1237). It runs after the
	// imports so providers imported from config.yaml count.
	warnRecoveryMode(cfg, logger)
	ensureSetupToken(ctx, srv.Container().SetupModeService(), logger)

	// Name every root admin account that holds no root admin power because its
	// email is unverified (#1467), so an upgraded operator sees why.
	services.WarnUnverifiedRootAdmins(
		ctx, srv.Container().InstanceAdminResolver(), srv.Container().UserRepository(), logger)

	// Start the in-process scheduler after the DB is migrated and ready. It is
	// stopped (draining any in-flight job) by closeContainer on shutdown.
	startScheduler(ctx, srv.Container().Scheduler(), cfg, logger)

	// Start the event listeners that own background loops -- the embedding
	// dispatcher's durable queue poller (#820), whose first sweep resumes work a
	// previous process left outstanding. Same reason as the scheduler: it must
	// not run until the DB is migrated. closeContainer drains it on shutdown.
	srv.Container().StartEventListeners()

	// The opt-in profiling listener (#1277) lives on its own port and stops
	// once the main server has returned.
	pprofSrv := startPprof(ctx, cfg, logger)
	defer stopPprof(pprofSrv, logger)

	startServer(ctx, srv, logger)
}

func loadConfiguration() *config.Config {
	cfg, err := config.Load(configPath)
	if err != nil {
		// Use the default slog logger for bootstrap errors (config not yet available)
		slog.Error("Failed to load configuration", "error", err)
		os.Exit(1)
	}

	resolveReleaseMetadata(cfg)

	return cfg
}

// logDeprecationWarnings logs, on every boot, each deprecated key the loaded
// config.yaml still sets (#1232). The loader collects them but has no logger.
func logDeprecationWarnings(cfg *config.Config, logger *slog.Logger) {
	for _, warning := range cfg.DeprecationWarnings {
		logger.Warn(warning)
	}
}

// resolveReleaseMetadata fills in server.release_sha / server.release_date from
// the strongest available source. Each field follows the same precedence:
//
//	config value → ldflags build var → runtime/debug VCS info → sentinel
//
// The sentinels ("dev" for the SHA, "unknown" for the date) match the config
// defaults, so a config value only wins when it is a real override.
func resolveReleaseMetadata(cfg *config.Config) {
	vcsRevision, vcsTime := vcsBuildInfo()
	cfg.Server.ReleaseSHA = resolveReleaseValue(cfg.Server.ReleaseSHA, buildSHA, vcsRevision, "dev")
	cfg.Server.ReleaseDate = resolveReleaseValue(cfg.Server.ReleaseDate, buildDate, vcsTime, "unknown")
}

// resolveReleaseValue applies the release-metadata precedence for one field.
// The config value wins unless it is empty or still the sentinel default; then
// the ldflags value, then the VCS build-info value, then the sentinel.
func resolveReleaseValue(current, ldflag, vcs, sentinel string) string {
	if current != "" && current != sentinel {
		return current
	}
	if ldflag != "" {
		return ldflag
	}
	if vcs != "" {
		return vcs
	}
	return sentinel
}

// vcsBuildInfo returns the VCS revision and commit time recorded by the Go
// toolchain (via -buildvcs). Both are empty when the build carries no VCS info,
// e.g. the container build stage, which has no .git.
func vcsBuildInfo() (revision, buildTime string) {
	info, ok := debug.ReadBuildInfo()
	if !ok {
		return "", ""
	}
	for _, s := range info.Settings {
		switch s.Key {
		case "vcs.revision":
			revision = s.Value
		case "vcs.time":
			buildTime = s.Value
		}
	}
	return revision, buildTime
}

func configureLogger(cfg *config.Config) *slog.Logger {
	logger := logging.New(logging.Config{
		Format: cfg.Server.LogFormat,
		Level:  cfg.Server.LogLevel,
	})
	// Make this the process-wide default so code logging via slog's package-level
	// functions (and the context-logger fallback) shares the same configuration.
	slog.SetDefault(logger)

	logger.Info("Starting server",
		"port", cfg.Server.Port,
		"log_level", cfg.Server.LogLevel,
		"log_format", cfg.Server.LogFormat,
		"release_sha", cfg.Server.ReleaseSHA,
		"release_date", cfg.Server.ReleaseDate,
	)

	return logger
}

func initializeDatabase(cfg *config.Config, logger *slog.Logger) *database.DB {
	db, err := database.NewConnection(cfg)
	if err != nil {
		logger.Error("Failed to connect to database - database connection is required", "error", err)
		os.Exit(1)
	}
	logger.Info("Database connection established")
	return db
}

func closeDatabase(db *database.DB, logger *slog.Logger) {
	if err := db.Close(); err != nil {
		logger.Error("Failed to close database connection", "error", err)
	}
}

func runMigrations(db *database.DB, logger *slog.Logger) {
	if err := db.RunMigrations(); err != nil {
		logger.Error("Failed to run database migrations", "error", err)
		os.Exit(1)
	}
	logger.Info("Database migrations completed successfully")
}

func setupShutdownContext(logger *slog.Logger) (context.Context, context.CancelFunc) {
	// #nosec G118 -- cancel is returned to caller who owns its lifecycle
	ctx, cancel := context.WithCancel(context.Background())
	sigChan := make(chan os.Signal, 1)
	signal.Notify(sigChan, syscall.SIGINT, syscall.SIGTERM)

	go func() {
		<-sigChan
		logger.Info("Received shutdown signal, starting graceful shutdown")
		cancel()
	}()

	return ctx, cancel
}

func closeContainer(c container.Container, logger *slog.Logger) {
	logger.Info("Closing container resources (event manager, etc.)")
	if err := c.Close(); err != nil {
		logger.Error("Failed to close container", "error", err)
	}
}

// startupImportTimeout bounds the boot-time config.yaml imports (one primary-key
// read and at most one insert and one audit append each) and the seeding of the
// default organization's owners (one read per instance admin).
const startupImportTimeout = 30 * time.Second

// startupImporter is the slice of container.Container runStartupImports needs,
// so the hook is unit-testable without the ~60-method container.
type startupImporter interface {
	RunStartupImports(ctx context.Context)
}

// runStartupImports runs the container's one-release config.yaml → database
// bridges (#1190) under a bounded context. They never fail boot.
func runStartupImports(ctx context.Context, c startupImporter) {
	importCtx, cancel := context.WithTimeout(ctx, startupImportTimeout)
	defer cancel()
	c.RunStartupImports(importCtx)
}

// warnRecoveryMode logs, on every boot, that auth.recovery_mode is forcing
// setup mode on (#1237), so the flag is never left set unnoticed.
func warnRecoveryMode(cfg *config.Config, logger *slog.Logger) {
	if !cfg.Auth.RecoveryMode {
		return
	}
	logger.Warn("Authentication recovery mode is ON (auth.recovery_mode / AUTH_SETTINGS_RECOVERY_MODE): " +
		"setup mode is forced on and a new setup URL is issued on every boot. The configured identity " +
		"providers keep working. Remove the flag and restart once sign-in works again")
}

// setupTokenBooter is the slice of services.SetupModeService ensureSetupToken
// needs.
type setupTokenBooter interface {
	EnsureTokenAtBoot(ctx context.Context) (setupURL string, minted bool, err error)
}

// ensureSetupToken mints the first-run setup token when the instance is in
// authentication setup mode; the service logs the setup URL. It never fails
// boot: when the state cannot be read (the database is briefly unavailable, say)
// nothing is minted and the next boot tries again.
func ensureSetupToken(ctx context.Context, setup setupTokenBooter, logger *slog.Logger) {
	setupCtx, cancel := context.WithTimeout(ctx, startupImportTimeout)
	defer cancel()
	if _, _, err := setup.EnsureTokenAtBoot(setupCtx); err != nil {
		logger.Error("Could not determine whether authentication setup is required; no setup token was minted",
			"error", err)
	}
}

// startScheduler launches the in-process scheduler loop unless it is disabled
// by config, reporting whether it started. The loop runs until ctx is
// cancelled; closeContainer then waits for any in-flight job.
//
// It takes the *scheduler.Scheduler rather than the container so the
// enabled=false gate is unit-testable: container.Container is a ~60-method
// interface with no generated mock, while a Scheduler is constructible from a
// mocked repository. Callers pass Container().Scheduler(), a plain getter.
func startScheduler(
	ctx context.Context, sched *scheduler.Scheduler, cfg *config.Config, logger *slog.Logger,
) bool {
	if !cfg.Scheduler.Enabled {
		logger.Info("Scheduler disabled by config (scheduler.enabled=false)")
		return false
	}
	sched.Start(ctx)
	logger.Info("Scheduler started",
		"tick_interval", cfg.Scheduler.TickInterval.String(),
		"job_timeout", cfg.Scheduler.JobTimeout.String(),
		"due_limit", cfg.Scheduler.DueLimit,
	)
	return true
}

// pprofShutdownTimeout bounds how long shutdown waits for an in-flight profile
// request (a CPU profile runs for its requested number of seconds).
const pprofShutdownTimeout = 5 * time.Second

// startPprof starts the opt-in profiling listener when server.pprof.enabled is
// set, and returns nil otherwise — with the default config nothing listens. A
// bind failure is logged and never fails boot: profiling is a diagnostic aid,
// and an address already in use must not take the API down with it.
func startPprof(ctx context.Context, cfg *config.Config, logger *slog.Logger) *server.PprofServer {
	if !cfg.Server.Pprof.Enabled {
		return nil
	}
	pprofSrv, err := server.StartPprofServer(ctx, cfg.Server.Pprof, logger)
	if err != nil {
		logger.Error("pprof listener did not start; continuing without profiling", "error", err)
		return nil
	}
	return pprofSrv
}

// stopPprof shuts the profiling listener down. It is a no-op when profiling
// never started.
func stopPprof(pprofSrv *server.PprofServer, logger *slog.Logger) {
	if pprofSrv == nil {
		return
	}
	// #nosec G118 -- runs after the shutdown context is already cancelled
	ctx, cancel := context.WithTimeout(context.Background(), pprofShutdownTimeout)
	defer cancel()
	if err := pprofSrv.Shutdown(ctx); err != nil {
		logger.Error("pprof listener shutdown error", "error", err)
		return
	}
	logger.Info("pprof listener stopped")
}

func startServer(ctx context.Context, srv *server.Server, logger *slog.Logger) {
	if err := srv.Start(ctx); err != nil {
		// http.ErrServerClosed is returned during graceful shutdown.
		// context.Canceled is returned when a shutdown signal is received.
		// Both are expected during normal operation, not actual errors.
		if err == http.ErrServerClosed || err == context.Canceled {
			logger.Info("Server shutting down gracefully")
		} else {
			logger.Error("Server failed", "error", err)
			os.Exit(1)
		}
	}
	logger.Info("Server stopped")
}
