package config

import (
	"bytes"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/vibexp/vibexp/internal/models"
)

// Note: tests that use t.Setenv must not be parallelised.

// validTestEncryptionKey is a 32-byte key so Load() passes encryption-key
// validation; tests exercising the key specifically override it.
const validTestEncryptionKey = "12345678901234567890123456789012"

// baseValidYAML is the minimal config.yaml that loads successfully: it supplies
// the only field without a default and validate hook (the encryption key); the
// rest come from defaults().
const baseValidYAML = `
security:
  encryption_key: "` + validTestEncryptionKey + `"
`

// parityYAML is a representative, fully-populated config.yaml for the parity
// test. Values deliberately differ from the code defaults so the test proves the
// file overrides them, and it exercises every section, both slice spellings
// (comma string and YAML list), and duration/int/float/bool coercion. It is an
// inline constant rather than a testdata/ fixture because the repo .gitignore
// excludes all testdata/ directories.
const parityYAML = `
server:
  port: "9090"
  log_level: debug
  log_format: text
  service_version: "1.2.3"
  release_sha: "abc1234"
  release_date: "2026-06-30"
  max_body_size_bytes: 2097152
  cors_allowed_origins: "https://a.example.com,https://b.example.com"
  error_type_base_uri: "https://errors.example.com"
database:
  host: db.example.com
  port: "6543"
  user: appuser
  password: "s3cret"
  name: appdb
security:
  encryption_key: "` + validTestEncryptionKey + `"
  api_key_common: "common-key"
  backoffice_admin_api_key: "admin-key"
  outbound_allowed_cidrs:
    - 172.16.0.0/12
    - 127.0.0.1/32
auth:
  providers: "google,github"
  provider: google
  session_encryption_key: "sessionkey"
  dev_login_enabled: true
  access_allowlist:
    domains:
      - example.com
      - corp.io
    emails:
      - alice@example.com
      - bob@example.com
  instance_admins:
    - admin@example.com
    - root@corp.io
  google:
    client_id: g-id
    client_secret: g-secret
    redirect_uri: https://app.example.com/cb/google
  github:
    client_id: gh-id
    client_secret: gh-secret
    redirect_uri: https://app.example.com/cb/github
  oidc:
    issuer_url: https://oidc.example.com
    client_id: o-id
    client_secret: o-secret
    redirect_uri: https://app.example.com/cb/oidc
  oauth_as:
    issuer_url: https://connect.example.com
    access_token_ttl: 30m
    refresh_token_ttl: 1000h
    auth_code_ttl: 5m
    key_rotation_interval: 168h
    cleanup_interval: 2h
  api_oauth:
    issuer: https://api-oauth.example.com
    audiences: "aud1,aud2"
mcp:
  oauth_issuer: https://connect.example.com
  resource_uri: https://connect.example.com/mcp/v1/common
email:
  provider: mailgun
  from_address: noreply@example.com
  contact_recipient_address: support@example.com
  smtp:
    host: smtp.example.com
    port: "2525"
    username: smtpuser
    password: smtppass
  mailgun:
    base_url: https://api.mailgun.net
    domain: mg.example.com
    sending_key: mg-key
  postmark:
    server_token: pm-token
    message_stream: broadcast
  sendgrid:
    api_key: sg-key
frontend:
  base_url: https://app.example.com
  mcp_endpoint: https://connect.example.com/mcp/v1/common
  error_type_base_uri: https://errors.example.com
  gtm_id: GTM-XXXX
  ga4_measurement_id: G-XXXX
search:
  recency_ranking_enabled: true
  rank_weight_relevance: 0.6
  rank_weight_created: 0.25
  rank_weight_updated: 0.15
  rank_half_life_days: 45
  rank_candidate_cap: 300
ai_summary:
  enabled: false
  top_n: 3
  max_top_n: 6
  per_document_chars: 4000
  total_context_chars: 16000
  max_output_tokens: 400
  max_output_tokens_ceiling: 2000
  request_timeout: 30s
  style: concise
storage:
  backend: s3
  attachments_bucket: my-bucket
  s3_endpoint: https://minio.example.com
  s3_region: us-east-1
  s3_access_key: my-access-key
  s3_secret_key: my-secret-key
  s3_path_style: true
  fs_root_dir: /var/lib/vibexp/attachments
gcp:
  project_id: my-project
  pubsub_push_audience: https://app.example.com
  pubsub_push_service_account_suffix: "@my-project.iam.gserviceaccount.com"
rate_limit:
  auth_per_minute: 50
  api_per_minute: 500
retention:
  activity_days: 30
  access_event_days: 60
  content_version_limit: 10
a2a:
  default_timeout: 10s
  stream_timeout: 3h
deployment:
  otel_environment: staging
  environment: stg
  env: s
  deployment_environment: staging-env
  kubernetes_service_host: 10.0.0.1
  google_cloud_project: gcp-proj
  gcp_project: gcp-proj2
  aws_region: us-east-1
  aws_default_region: us-west-2
  k_service: vibexp-svc
  k_revision: rev-1
event_bus:
  worker_count: 10
  buffer_size: 250
  max_retries: 5
  retry_backoff: 500ms
  retry_jitter: false
otel:
  endpoint: otel.example.com:4317
  export_interval: 30s
  trace_sample_ratio: 0.5
  tracing_enabled: true
scheduler:
  enabled: false
  tick_interval: 3m
  job_timeout: 20m
  due_limit: 25
`

// writeConfig writes body to a temp config.yaml and returns its path.
func writeConfig(t *testing.T, body string) string {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "config.yaml")
	require.NoError(t, os.WriteFile(path, []byte(body), 0o600))
	return path
}

// loadYAML writes body to a temp file and loads it.
func loadYAML(t *testing.T, body string) (*Config, error) {
	t.Helper()
	return Load(writeConfig(t, body))
}

func TestLoad_MissingFile_ReturnsError(t *testing.T) {
	cfg, err := Load(filepath.Join(t.TempDir(), "does-not-exist.yaml"))

	require.Error(t, err)
	assert.Nil(t, cfg)
	assert.Contains(t, err.Error(), "does-not-exist.yaml", "error must name the expected path")
	assert.Contains(t, err.Error(), "config.example.yaml", "error must point at config.example.yaml")
}

// TestLoad_EmptyPath_UsesEnvFile verifies the path-resolution precedence: an empty
// path (no --config flag) falls back to VIBEXP_CONFIG_FILE.
func TestLoad_EmptyPath_UsesEnvFile(t *testing.T) {
	path := writeConfig(t, baseValidYAML+"server:\n  port: \"7777\"\n")
	t.Setenv("VIBEXP_CONFIG_FILE", path)

	cfg, err := Load("")
	require.NoError(t, err)
	assert.Equal(t, "7777", cfg.Server.Port, "Load(\"\") must read the file named by VIBEXP_CONFIG_FILE")
}

// TestLoad_EmptyPath_DefaultsToConfigYAML verifies that with no path and no
// VIBEXP_CONFIG_FILE, Load falls back to ./config.yaml (absent here → the
// required-file error naming that default path).
func TestLoad_EmptyPath_DefaultsToConfigYAML(t *testing.T) {
	require.NoError(t, os.Unsetenv("VIBEXP_CONFIG_FILE"))

	cfg, err := Load("")
	require.Error(t, err)
	assert.Nil(t, cfg)
	assert.Contains(t, err.Error(), "config.yaml", "the default path must be ./config.yaml")
}

func TestLoad_Defaults(t *testing.T) {
	cfg, err := loadYAML(t, baseValidYAML)
	require.NoError(t, err)

	// Server / logging / build metadata defaults.
	assert.Equal(t, "8080", cfg.Server.Port)
	assert.Equal(t, "info", cfg.Server.LogLevel)
	assert.Equal(t, "json", cfg.Server.LogFormat)
	assert.Equal(t, int64(10<<20), cfg.Server.MaxBodySizeBytes)
	assert.Equal(t, "about:blank", cfg.Server.ErrorTypeBaseURI)
	// The profiling listener is opt-in and loopback-bound (#1277).
	assert.Equal(t, EnvBool(false), cfg.Server.Pprof.Enabled)
	assert.Equal(t, DefaultPprofListenAddr, cfg.Server.Pprof.ListenAddr)

	// Database defaults.
	assert.Equal(t, "localhost", cfg.Database.Host)
	assert.Equal(t, "5432", cfg.Database.Port)
	assert.Equal(t, "postgres", cfg.Database.User)
	assert.Equal(t, "vibexp_io", cfg.Database.Name)
	assert.Equal(t, "disable", cfg.Database.SSLMode)

	// Email defaults.
	assert.Equal(t, "smtp", cfg.LegacyEmail.Provider)
	assert.Equal(t, "smtp.gmail.com", cfg.LegacyEmail.SMTP.Host)
	assert.Equal(t, "587", cfg.LegacyEmail.SMTP.Port)
	assert.Equal(t, "outbound", cfg.LegacyEmail.Postmark.MessageStream)

	// Search defaults.
	assert.False(t, cfg.Search.RecencyRankingEnabled)
	assert.InDelta(t, 0.5, cfg.Search.RankWeightRelevance, 1e-9)
	assert.InDelta(t, 0.3, cfg.Search.RankWeightCreated, 1e-9)
	assert.InDelta(t, 0.2, cfg.Search.RankWeightUpdated, 1e-9)
	assert.InDelta(t, 90, cfg.Search.RankHalfLifeDays, 1e-9)
	assert.Equal(t, 200, cfg.Search.RankCandidateCap)

	// AI summary defaults.
	assert.Equal(t, EnvBool(true), cfg.AISummary.Enabled)
	assert.Equal(t, EnvInt(5), cfg.AISummary.TopN)
	assert.Equal(t, 10, cfg.AISummary.MaxTopN)
	assert.Equal(t, 8000, cfg.AISummary.PerDocumentChars)
	assert.Equal(t, 32000, cfg.AISummary.TotalContextChars)
	assert.Equal(t, 800, cfg.AISummary.MaxOutputTokens)
	assert.Equal(t, 4096, cfg.AISummary.MaxOutputTokensCeiling)
	assert.Equal(t, 60*time.Second, cfg.AISummary.RequestTimeout)
	assert.Equal(t, models.AISummaryStyleBalanced, cfg.AISummary.Style)

	// Rate limits / retention defaults.
	assert.Equal(t, 100, cfg.RateLimit.AuthPerMinute)
	assert.Equal(t, 1000, cfg.RateLimit.APIPerMinute)
	assert.Equal(t, 90, cfg.Retention.ActivityDays)
	assert.Equal(t, 90, cfg.Retention.AccessEventDays)
	assert.Equal(t, 20, cfg.Retention.ContentVersionLimit)

	// Embedded sub-config defaults.
	assert.Equal(t, 20, cfg.EventBus.WorkerCount)
	assert.Equal(t, 200*time.Millisecond, cfg.EventBus.RetryBackoff)
	assert.True(t, cfg.EventBus.RetryJitter)
	assert.Equal(t, "localhost:4317", cfg.OTel.Endpoint)
	assert.Equal(t, 60*time.Second, cfg.OTel.ExportInterval)

	// A2A duration defaults.
	assert.Equal(t, 5*time.Minute, cfg.A2A.DefaultTimeout)
	assert.Equal(t, 2*time.Hour, cfg.A2A.StreamTimeout)

	// CORS is defaulted to the localhost dev origins when unset.
	assert.Equal(t, []string{"http://localhost:5173", "http://localhost:5174"}, cfg.Server.CORSAllowedOrigins)
}

// TestLoad_ParityFixture is the parity criterion: a fully-populated YAML file
// produces an identically-populated nested *Config (covering every section, both
// slice spellings, and duration/int/float/bool coercion).
func TestLoad_ParityFixture(t *testing.T) {
	cfg, err := loadYAML(t, parityYAML)
	require.NoError(t, err)

	// Server.
	assert.Equal(t, "9090", cfg.Server.Port)
	assert.Equal(t, "debug", cfg.Server.LogLevel)
	assert.Equal(t, "text", cfg.Server.LogFormat)
	assert.Equal(t, "1.2.3", cfg.Server.ServiceVersion)
	assert.Equal(t, int64(2097152), cfg.Server.MaxBodySizeBytes)
	assert.Equal(t, []string{"https://a.example.com", "https://b.example.com"}, cfg.Server.CORSAllowedOrigins)
	assert.Equal(t, "https://errors.example.com", cfg.Server.ErrorTypeBaseURI)

	// Database.
	assert.Equal(t, "db.example.com", cfg.Database.Host)
	assert.Equal(t, "6543", cfg.Database.Port)
	assert.Equal(t, "appuser", cfg.Database.User)
	assert.Equal(t, "s3cret", cfg.Database.Password)
	assert.Equal(t, "appdb", cfg.Database.Name)

	// Security.
	assert.Equal(t, validTestEncryptionKey, cfg.Security.EncryptionKey)
	assert.Equal(t, "common-key", cfg.Security.APIKeyCommon)
	assert.Equal(t, "admin-key", cfg.Security.BackofficeAdminAPIKey)
	assert.Equal(t, EnvStringSlice{"172.16.0.0/12", "127.0.0.1/32"}, cfg.Security.OutboundAllowedCIDRs)

	// Auth + sub-structs. providers is a comma string; allowlist lists are YAML lists.
	assert.Equal(t, []string{"google", "github"}, cfg.Auth.LegacyProviders)
	assert.Equal(t, "google", cfg.Auth.LegacyProvider)
	assert.Equal(t, "sessionkey", cfg.Auth.SessionEncryptionKey)
	assert.True(t, cfg.Auth.DevLoginEnabled)
	assert.Equal(t, []string{"example.com", "corp.io"}, []string(cfg.Auth.LegacyAccessAllowlist.Domains))
	assert.Equal(t, []string{"alice@example.com", "bob@example.com"}, []string(cfg.Auth.LegacyAccessAllowlist.Emails))
	assert.Equal(t, []string{"admin@example.com", "root@corp.io"}, []string(cfg.Auth.InstanceAdmins))
	assert.Equal(t, "g-id", cfg.Auth.LegacyGoogle.ClientID)
	assert.Equal(t, "g-secret", cfg.Auth.LegacyGoogle.ClientSecret)
	assert.Equal(t, "https://app.example.com/cb/google", cfg.Auth.LegacyGoogle.RedirectURI)
	assert.Equal(t, "gh-id", cfg.Auth.LegacyGitHub.ClientID)
	assert.Equal(t, "https://app.example.com/cb/github", cfg.Auth.LegacyGitHub.RedirectURI)
	assert.Equal(t, "https://oidc.example.com", cfg.Auth.LegacyOIDC.IssuerURL)
	assert.Equal(t, "o-secret", cfg.Auth.LegacyOIDC.ClientSecret)
	assert.Equal(t, "https://connect.example.com", cfg.Auth.OAuthAS.IssuerURL)
	assert.Equal(t, 30*time.Minute, cfg.Auth.OAuthAS.AccessTokenTTL)
	assert.Equal(t, 1000*time.Hour, cfg.Auth.OAuthAS.RefreshTokenTTL)
	assert.Equal(t, 5*time.Minute, cfg.Auth.OAuthAS.AuthCodeTTL)
	assert.Equal(t, 168*time.Hour, cfg.Auth.OAuthAS.KeyRotationInterval)
	assert.Equal(t, 2*time.Hour, cfg.Auth.OAuthAS.CleanupInterval)
	assert.Equal(t, "https://api-oauth.example.com", cfg.Auth.APIAuth.Issuer)
	assert.Equal(t, []string{"aud1", "aud2"}, cfg.Auth.APIAuth.Audiences)

	// MCP.
	assert.Equal(t, "https://connect.example.com", cfg.MCP.OAuthIssuer)
	assert.Equal(t, "https://connect.example.com/mcp/v1/common", cfg.MCP.ResourceURI)

	// Email + sub-structs.
	assert.Equal(t, "mailgun", cfg.LegacyEmail.Provider)
	assert.Equal(t, "noreply@example.com", cfg.LegacyEmail.FromAddress)
	assert.Equal(t, "support@example.com", cfg.LegacyEmail.ContactRecipientAddress)
	assert.Equal(t, "smtp.example.com", cfg.LegacyEmail.SMTP.Host)
	assert.Equal(t, "2525", cfg.LegacyEmail.SMTP.Port)
	assert.Equal(t, "smtppass", cfg.LegacyEmail.SMTP.Password)
	assert.Equal(t, "mg.example.com", cfg.LegacyEmail.Mailgun.Domain)
	assert.Equal(t, "mg-key", cfg.LegacyEmail.Mailgun.SendingKey)
	assert.Equal(t, "pm-token", cfg.LegacyEmail.Postmark.ServerToken)
	assert.Equal(t, "broadcast", cfg.LegacyEmail.Postmark.MessageStream)
	assert.Equal(t, "sg-key", cfg.LegacyEmail.SendGrid.APIKey)

	// Frontend.
	assert.Equal(t, "https://app.example.com", cfg.Frontend.BaseURL)
	assert.Equal(t, "https://connect.example.com/mcp/v1/common", cfg.Frontend.MCPEndpoint)
	assert.Equal(t, "https://errors.example.com", cfg.Frontend.ErrorTypeBaseURI)
	assert.Equal(t, "GTM-XXXX", cfg.Frontend.GTMID)
	assert.Equal(t, "G-XXXX", cfg.Frontend.GA4MeasurementID)

	// Search.
	assert.True(t, cfg.Search.RecencyRankingEnabled)
	assert.InDelta(t, 0.6, cfg.Search.RankWeightRelevance, 1e-9)
	assert.InDelta(t, 45, cfg.Search.RankHalfLifeDays, 1e-9)
	assert.Equal(t, 300, cfg.Search.RankCandidateCap)

	// AI summary. These are the LITERAL values an operator's mounted config.yaml
	// would carry — the ${VAR} path for the two typed knobs is covered separately
	// (a retyped field otherwise leaves the literal path at zero coverage, #752).
	assert.Equal(t, EnvBool(false), cfg.AISummary.Enabled)
	assert.Equal(t, EnvInt(3), cfg.AISummary.TopN)
	assert.Equal(t, 6, cfg.AISummary.MaxTopN)
	assert.Equal(t, 4000, cfg.AISummary.PerDocumentChars)
	assert.Equal(t, 16000, cfg.AISummary.TotalContextChars)
	assert.Equal(t, 400, cfg.AISummary.MaxOutputTokens)
	assert.Equal(t, 2000, cfg.AISummary.MaxOutputTokensCeiling)
	assert.Equal(t, 30*time.Second, cfg.AISummary.RequestTimeout)
	assert.Equal(t, models.AISummaryStyleConcise, cfg.AISummary.Style)

	// Storage, gcp.
	assert.Equal(t, "s3", cfg.Storage.Backend)
	assert.Equal(t, "my-bucket", cfg.Storage.AttachmentsBucket)
	assert.Equal(t, "https://minio.example.com", cfg.Storage.S3Endpoint)
	assert.Equal(t, "us-east-1", cfg.Storage.S3Region)
	assert.Equal(t, "my-access-key", cfg.Storage.S3AccessKey)
	assert.Equal(t, "my-secret-key", cfg.Storage.S3SecretKey)
	assert.Equal(t, EnvBool(true), cfg.Storage.S3PathStyle)
	assert.Equal(t, "/var/lib/vibexp/attachments", cfg.Storage.FSRootDir)
	assert.Equal(t, "my-project", cfg.GCP.ProjectID)
	assert.Equal(t, "@my-project.iam.gserviceaccount.com", cfg.GCP.PubSubPushServiceAccountSuffix)

	// Rate limit / retention / a2a.
	assert.Equal(t, 50, cfg.RateLimit.AuthPerMinute)
	assert.Equal(t, 500, cfg.RateLimit.APIPerMinute)
	assert.Equal(t, 30, cfg.Retention.ActivityDays)
	assert.Equal(t, 60, cfg.Retention.AccessEventDays)
	assert.Equal(t, 10, cfg.Retention.ContentVersionLimit)
	assert.Equal(t, 10*time.Second, cfg.A2A.DefaultTimeout)
	assert.Equal(t, 3*time.Hour, cfg.A2A.StreamTimeout)

	// Deployment.
	assert.Equal(t, "staging", cfg.Deployment.OTelEnvironment)
	assert.Equal(t, "us-east-1", cfg.Deployment.AWSRegion)
	assert.Equal(t, "vibexp-svc", cfg.Deployment.KService)

	// Embedded sub-configs.
	assert.Equal(t, 10, cfg.EventBus.WorkerCount)
	assert.Equal(t, 250, cfg.EventBus.BufferSize)
	assert.Equal(t, 5, cfg.EventBus.MaxRetries)
	assert.Equal(t, 500*time.Millisecond, cfg.EventBus.RetryBackoff)
	assert.False(t, cfg.EventBus.RetryJitter)
	assert.Equal(t, "otel.example.com:4317", cfg.OTel.Endpoint)
	assert.Equal(t, 30*time.Second, cfg.OTel.ExportInterval)
	assert.InDelta(t, 0.5, cfg.OTel.TraceSampleRatio, 1e-9)
	assert.True(t, cfg.OTel.TracingEnabled)

	// Scheduler. Enabled/DueLimit are EnvBool/EnvInt (so config.docker.yaml can
	// author them as ${SCHEDULER_*} placeholders); these literal YAML values
	// prove the named types still decode a plain bool/int from an operator's own
	// mounted config.yaml, which is the alternative to the env-driven path.
	assert.Equal(t, EnvBool(false), cfg.Scheduler.Enabled)
	assert.Equal(t, 3*time.Minute, cfg.Scheduler.TickInterval)
	assert.Equal(t, 20*time.Minute, cfg.Scheduler.JobTimeout)
	assert.Equal(t, EnvInt(25), cfg.Scheduler.DueLimit)

	// GetDeploymentEnvironment derives from the otel_environment field.
	assert.Equal(t, "staging", cfg.GetDeploymentEnvironment())
}

// --- Interpolation -------------------------------------------------------

func TestInterpolateString(t *testing.T) {
	t.Setenv("VX_TEST_SET", "resolved")
	t.Setenv("VX_TEST_EMPTY", "")
	require.NoError(t, os.Unsetenv("VX_TEST_UNSET"))

	cases := []struct {
		name string
		in   string
		want string
	}{
		{"plain text", "no vars here", "no vars here"},
		{"simple var", "${VX_TEST_SET}", "resolved"},
		{"var in context", "prefix-${VX_TEST_SET}-suffix", "prefix-resolved-suffix"},
		{"default used when unset", "${VX_TEST_UNSET:-fallback}", "fallback"},
		{"default used when empty", "${VX_TEST_EMPTY:-fallback}", "fallback"},
		{"set value wins over default", "${VX_TEST_SET:-fallback}", "resolved"},
		{"unset no default is empty", "x${VX_TEST_UNSET}y", "xy"},
		{"escaped literal", "$${VX_TEST_SET}", "${VX_TEST_SET}"},
		{"empty default", "${VX_TEST_UNSET:-}", ""},
		{"lone dollar", "cost is $5", "cost is $5"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.want, interpolateString(tc.in))
		})
	}
}

func TestLoad_Interpolation_EndToEnd(t *testing.T) {
	t.Setenv("VX_DB_HOST", "db.from.env")
	t.Setenv("VX_CHUNK", "750")

	cfg, err := loadYAML(t, baseValidYAML+`
database:
  host: ${VX_DB_HOST}
  name: ${VX_DB_NAME:-defaultdb}
search:
  rank_candidate_cap: ${VX_CHUNK}
frontend:
  base_url: $${LITERAL}
`)
	require.NoError(t, err)
	assert.Equal(t, "db.from.env", cfg.Database.Host)
	assert.Equal(t, "defaultdb", cfg.Database.Name, "unset var falls back to :- default")
	assert.Equal(t, 750, cfg.Search.RankCandidateCap, "interpolated string coerces to int")
	assert.Equal(t, "${LITERAL}", cfg.Frontend.BaseURL, "$$ escapes to a literal ${...}")
}

func TestLoad_Interpolation_UnsetNoDefault_WarnsAndEmpties(t *testing.T) {
	require.NoError(t, os.Unsetenv("VX_DEFINITELY_UNSET"))

	// Capture the bootstrap logger so we can assert the warning fires.
	var buf bytes.Buffer
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelWarn})))
	t.Cleanup(func() { slog.SetDefault(prev) })

	cfg, err := loadYAML(t, baseValidYAML+`
email:
  from_address: ${VX_DEFINITELY_UNSET}
`)
	require.NoError(t, err)
	assert.Empty(t, cfg.LegacyEmail.FromAddress, "an unset var with no default resolves to empty")
	assert.Contains(t, buf.String(), "VX_DEFINITELY_UNSET", "a warning must name the unresolved variable")
}

// TestLoad_TypeCoercion locks in decoding of every scalar kind plus both slice
// spellings, including values that arrive as strings via interpolation.
func TestLoad_TypeCoercion(t *testing.T) {
	t.Setenv("VX_JITTER", "false")

	cfg, err := loadYAML(t, baseValidYAML+`
server:
  max_body_size_bytes: 1048576
auth:
  oauth_as:
    issuer_url: https://connect.example.com
    access_token_ttl: 720h
    refresh_token_ttl: 2000h
  providers: "google,oidc"
mcp:
  resource_uri: https://connect.example.com/mcp/v1/common
search:
  rank_weight_relevance: 0.75
  recency_ranking_enabled: true
event_bus:
  retry_jitter: ${VX_JITTER}
  retry_backoff: 1s
`)
	require.NoError(t, err)
	assert.Equal(t, int64(1048576), cfg.Server.MaxBodySizeBytes)          // int64
	assert.Equal(t, 720*time.Hour, cfg.Auth.OAuthAS.AccessTokenTTL)       // duration
	assert.InDelta(t, 0.75, cfg.Search.RankWeightRelevance, 1e-9)         // float
	assert.True(t, cfg.Search.RecencyRankingEnabled)                      // bool (native)
	assert.False(t, cfg.EventBus.RetryJitter)                             // bool via interpolated string
	assert.Equal(t, time.Second, cfg.EventBus.RetryBackoff)               // duration
	assert.Equal(t, []string{"google", "oidc"}, cfg.Auth.LegacyProviders) // comma slice
}

// --- Validators ----------------------------------------------------------

func TestLoad_MissingEncryptionKey_ReturnsError(t *testing.T) {
	cfg, err := loadYAML(t, "server:\n  port: \"8080\"\n")

	require.Error(t, err)
	assert.Nil(t, cfg)
	assert.Contains(t, err.Error(), "security.encryption_key")
}

func TestLoad_MalformedInstanceAdmin_ReturnsError(t *testing.T) {
	cfg, err := loadYAML(t, baseValidYAML+"auth:\n  instance_admins:\n    - notanemail\n")

	require.Error(t, err)
	assert.Nil(t, cfg)
	assert.Contains(t, err.Error(), "auth.instance_admins")
}

func TestLoad_ShortEncryptionKey_ReturnsError(t *testing.T) {
	cfg, err := loadYAML(t, "security:\n  encryption_key: \"tooshort\"\n")

	require.Error(t, err)
	assert.Nil(t, cfg)
	assert.Contains(t, err.Error(), "security.encryption_key")
}

func TestLoad_ActivityRetentionDays(t *testing.T) {
	cases := []struct {
		name    string
		value   string
		wantErr bool
		want    int
	}{
		{"valid", "30", false, 30},
		{"at max boundary", "3650", false, 3650},
		{"zero", "0", true, 0},
		{"negative", "-1", true, 0},
		{"exceeds max", "3651", true, 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cfg, err := loadYAML(t, baseValidYAML+"retention:\n  activity_days: "+tc.value+"\n")
			if tc.wantErr {
				require.Error(t, err)
				assert.Nil(t, cfg)
				assert.Contains(t, err.Error(), "retention.activity_days")
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tc.want, cfg.Retention.ActivityDays)
		})
	}
}

func TestLoad_AccessEventRetentionDays_Invalid_ReturnsError(t *testing.T) {
	cfg, err := loadYAML(t, baseValidYAML+"retention:\n  access_event_days: 0\n")
	require.Error(t, err)
	assert.Nil(t, cfg)
	assert.Contains(t, err.Error(), "retention.access_event_days")
}

func TestLoad_ContentVersionRetentionLimit_ZeroKeepsAll(t *testing.T) {
	// 0 means "disable pruning / keep all versions"; it must NOT error.
	cfg, err := loadYAML(t, baseValidYAML+"retention:\n  content_version_limit: 0\n")
	require.NoError(t, err)
	assert.Equal(t, 0, cfg.Retention.ContentVersionLimit)
}

func TestLoad_MaxBodySize_NonPositive_ReturnsError(t *testing.T) {
	for _, v := range []string{"0", "-1"} {
		t.Run(v, func(t *testing.T) {
			cfg, err := loadYAML(t, baseValidYAML+"server:\n  max_body_size_bytes: "+v+"\n")
			require.Error(t, err)
			assert.Nil(t, cfg)
			assert.Contains(t, err.Error(), "server.max_body_size_bytes")
		})
	}
}

func TestLoad_RateLimits_NonPositive_ReturnsError(t *testing.T) {
	cases := []struct{ name, body, want string }{
		{"auth", "rate_limit:\n  auth_per_minute: 0\n", "rate_limit.auth_per_minute"},
		{"api", "rate_limit:\n  api_per_minute: 0\n", "rate_limit.api_per_minute"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cfg, err := loadYAML(t, baseValidYAML+tc.body)
			require.Error(t, err)
			assert.Nil(t, cfg)
			assert.Contains(t, err.Error(), tc.want)
		})
	}
}

func TestLoad_SearchRankWeightNegative_ReturnsError(t *testing.T) {
	cfg, err := loadYAML(t, baseValidYAML+"search:\n  rank_weight_relevance: -0.5\n")
	require.Error(t, err)
	assert.Nil(t, cfg)
	assert.Contains(t, err.Error(), "search.rank_weight")
}

// Since #1201 config no longer validates ai_summary: the boot-time import does,
// with the shared instance validator, and a block it rejects logs an error
// instead of failing boot. So blocks the removed config check rejected load:
// an unknown style, and a top_n above the ignored max_top_n ceiling.
func TestLoad_AISummaryIsNotValidatedByConfig(t *testing.T) {
	for name, block := range map[string]string{
		"unknown style":                   "ai_summary:\n  style: verbose\n",
		"top_n above the ignored ceiling": "ai_summary:\n  max_top_n: 3\n  top_n: 5\n",
		"ignored output ceiling":          "ai_summary:\n  max_output_tokens_ceiling: 100\n",
	} {
		t.Run(name, func(t *testing.T) {
			cfg, err := loadYAML(t, baseValidYAML+block)
			require.NoError(t, err)
			require.NotNil(t, cfg)
		})
	}

	cfg, err := loadYAML(t, baseValidYAML+"ai_summary:\n  max_top_n: 3\n  top_n: 5\n")
	require.NoError(t, err)
	assert.Equal(t, 5, cfg.AISummary.InstanceValues().TopN)
	assert.True(t, cfg.AISummary.LegacyCeilingsSet())
}

// The search: block is still validated fail-fast by config (#1201 keeps it).
func TestLoad_SearchStillValidated(t *testing.T) {
	_, err := loadYAML(t, baseValidYAML+"search:\n  rank_candidate_cap: 0\n")
	require.ErrorContains(t, err, "search.rank_candidate_cap")
}

// With no search:/ai_summary: block, the projections are exactly the built-in
// defaults the import compares with, and the ignored ceilings are unset.
func TestLegacySectionProjections_DefaultsEqualBuiltIns(t *testing.T) {
	cfg, err := loadYAML(t, baseValidYAML)
	require.NoError(t, err)

	assert.Equal(t, models.DefaultInstanceAISummarySettings(), cfg.AISummary.InstanceValues())
	assert.False(t, cfg.AISummary.LegacyCeilingsSet())
	assert.Equal(t, models.InstanceSearchSettingsValues{
		RankWeightRelevance: 0.5, RankWeightCreated: 0.3, RankWeightUpdated: 0.2,
		RankHalfLifeDays: 90, RankCandidateCap: 200,
	}, cfg.Search.InstanceValues())
}

func TestAISummaryConfig_InstanceValuesAndCeilings(t *testing.T) {
	a := AISummaryConfig{
		Enabled: false, TopN: 3, MaxTopN: models.MaxAISummaryTopN, PerDocumentChars: 100,
		TotalContextChars: 200, MaxOutputTokens: 300,
		MaxOutputTokensCeiling: DefaultLegacyAISummaryOutputTokensCeiling,
		RequestTimeout:         7 * time.Second, Style: models.AISummaryStyleConcise,
	}
	assert.Equal(t, models.InstanceAISummarySettingsValues{
		Enabled: false, TopN: 3, Style: models.AISummaryStyleConcise, MaxOutputTokens: 300,
		PerDocumentChars: 100, TotalContextChars: 200, RequestTimeout: 7 * time.Second,
	}, a.InstanceValues())
	assert.False(t, a.LegacyCeilingsSet())

	topN := a
	topN.MaxTopN = 4
	assert.True(t, topN.LegacyCeilingsSet(), "a non-default max_top_n is set")

	tokens := a
	tokens.MaxOutputTokensCeiling = 1000
	assert.True(t, tokens.LegacyCeilingsSet(), "a non-default max_output_tokens_ceiling is set")
}

func TestSearchConfig_InstanceValues(t *testing.T) {
	assert.Equal(t, models.InstanceSearchSettingsValues{
		RecencyRankingEnabled: true, RankWeightRelevance: 1, RankWeightCreated: 2,
		RankWeightUpdated: 3, RankHalfLifeDays: 4, RankCandidateCap: 5,
	}, SearchConfig{
		RecencyRankingEnabled: true, RankWeightRelevance: 1, RankWeightCreated: 2,
		RankWeightUpdated: 3, RankHalfLifeDays: 4, RankCandidateCap: 5,
	}.InstanceValues())
}

func TestValidateSearchRankingConfig(t *testing.T) {
	base := func() *Config {
		return &Config{Search: SearchConfig{
			RankWeightRelevance: 0.5,
			RankWeightCreated:   0.3,
			RankWeightUpdated:   0.2,
			RankHalfLifeDays:    90,
			RankCandidateCap:    200,
		}}
	}

	tests := []struct {
		name    string
		mutate  func(*Config)
		wantErr bool
	}{
		{"valid defaults", func(*Config) {}, false},
		{"negative relevance weight", func(c *Config) { c.Search.RankWeightRelevance = -0.1 }, true},
		{"all weights zero", func(c *Config) {
			c.Search.RankWeightRelevance = 0
			c.Search.RankWeightCreated = 0
			c.Search.RankWeightUpdated = 0
		}, true},
		{"zero half-life", func(c *Config) { c.Search.RankHalfLifeDays = 0 }, true},
		{"half-life above ceiling", func(c *Config) { c.Search.RankHalfLifeDays = models.MaxSearchRankHalfLifeDays + 1 }, true},
		{"half-life at ceiling", func(c *Config) { c.Search.RankHalfLifeDays = models.MaxSearchRankHalfLifeDays }, false},
		{"zero candidate cap", func(c *Config) { c.Search.RankCandidateCap = 0 }, true},
		{"candidate cap above ceiling", func(c *Config) { c.Search.RankCandidateCap = models.MaxSearchRankCandidateCap + 1 }, true},
		{"candidate cap at ceiling", func(c *Config) { c.Search.RankCandidateCap = models.MaxSearchRankCandidateCap }, false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := base()
			tt.mutate(cfg)
			err := validateSearchRankingConfig(cfg)
			if tt.wantErr {
				assert.Error(t, err)
				return
			}
			assert.NoError(t, err)
		})
	}
}

func TestValidateStorageConfig(t *testing.T) {
	base := func() *Config {
		return &Config{Storage: StorageConfig{}}
	}

	tests := []struct {
		name    string
		mutate  func(*Config)
		wantErr string
	}{
		{"empty backend with no bucket (disabled)", func(*Config) {}, ""},
		{"empty backend with bucket (legacy GCS infer)", func(c *Config) {
			c.Storage.AttachmentsBucket = "b"
		}, ""},
		{"gcs with bucket", func(c *Config) {
			c.Storage.Backend = "gcs"
			c.Storage.AttachmentsBucket = "b"
		}, ""},
		{"gcs without bucket", func(c *Config) { c.Storage.Backend = "gcs" }, "storage.attachments_bucket"},
		{"s3 with bucket and region", func(c *Config) {
			c.Storage.Backend = "s3"
			c.Storage.AttachmentsBucket = "b"
			c.Storage.S3Region = "us-east-1"
		}, ""},
		{"s3 without bucket", func(c *Config) {
			c.Storage.Backend = "s3"
			c.Storage.S3Region = "us-east-1"
		}, "storage.attachments_bucket"},
		{"s3 without region", func(c *Config) {
			c.Storage.Backend = "s3"
			c.Storage.AttachmentsBucket = "b"
		}, "storage.s3_region"},
		{"s3 access key without secret key", func(c *Config) {
			c.Storage.Backend = "s3"
			c.Storage.AttachmentsBucket = "b"
			c.Storage.S3Region = "us-east-1"
			c.Storage.S3AccessKey = "ak"
		}, "s3_access_key"},
		{"s3 secret key without access key", func(c *Config) {
			c.Storage.Backend = "s3"
			c.Storage.AttachmentsBucket = "b"
			c.Storage.S3Region = "us-east-1"
			c.Storage.S3SecretKey = "sk"
		}, "s3_secret_key"},
		{"s3 with both static credentials", func(c *Config) {
			c.Storage.Backend = "s3"
			c.Storage.AttachmentsBucket = "b"
			c.Storage.S3Region = "us-east-1"
			c.Storage.S3AccessKey = "ak"
			c.Storage.S3SecretKey = "sk"
		}, ""},
		{"filesystem with root dir", func(c *Config) {
			c.Storage.Backend = "filesystem"
			c.Storage.FSRootDir = "/data"
		}, ""},
		{"filesystem without root dir", func(c *Config) {
			c.Storage.Backend = "filesystem"
		}, "storage.fs_root_dir"},
		{"unknown backend", func(c *Config) { c.Storage.Backend = "azure" }, "storage.backend"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := base()
			tt.mutate(cfg)
			err := validateStorageConfig(cfg)
			if tt.wantErr != "" {
				require.Error(t, err)
				assert.Contains(t, err.Error(), tt.wantErr)
				return
			}
			assert.NoError(t, err)
		})
	}
}

func TestValidateEncryptionKey(t *testing.T) {
	tests := []struct {
		name    string
		key     string
		wantErr bool
	}{
		{"valid 32 bytes", validTestEncryptionKey, false},
		{"empty", "", true},
		{"too short", "shortkey", true},
		{"too long", "123456789012345678901234567890123", true},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			err := validateEncryptionKey(&Config{Security: SecurityConfig{EncryptionKey: tc.key}})
			if tc.wantErr {
				assert.Error(t, err)
			} else {
				assert.NoError(t, err)
			}
		})
	}
}

func TestValidateDatabaseSSLMode(t *testing.T) {
	tests := []struct {
		name    string
		sslmode string
		wantErr bool
	}{
		{"disable", "disable", false},
		{"require", "require", false},
		{"empty is rejected", "", true},
		{"verify-full is unsupported", "verify-full", true},
		{"typo is rejected", "requre", true},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			err := validateDatabaseSSLMode(&Config{Database: DatabaseConfig{SSLMode: tc.sslmode}})
			if tc.wantErr {
				assert.Error(t, err)
			} else {
				assert.NoError(t, err)
			}
		})
	}
}

func TestValidateSMTPTLSMode(t *testing.T) {
	tests := []struct {
		name    string
		mode    string
		wantErr bool
	}{
		{"opportunistic", "opportunistic", false},
		{"starttls", "starttls", false},
		{"implicit", "implicit", false},
		{"empty means opportunistic", "", false},
		{"ssl is unknown", "ssl", true},
		{"case matters", "STARTTLS", true},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			err := validateSMTPTLSMode(&Config{LegacyEmail: LegacyEmailConfig{SMTP: SMTPConfig{TLSMode: tc.mode}}})
			if tc.wantErr {
				assert.ErrorContains(t, err, "email.smtp.tls_mode")
			} else {
				assert.NoError(t, err)
			}
		})
	}
}

func TestValidateInstanceAdmins(t *testing.T) {
	tests := []struct {
		name    string
		admins  EnvStringSlice
		wantErr bool
	}{
		{"empty list is valid", nil, false},
		{"single valid email", EnvStringSlice{"admin@example.com"}, false},
		{"multiple valid emails", EnvStringSlice{"a@example.com", "b@corp.io"}, false},
		{"surrounding whitespace is tolerated", EnvStringSlice{"  admin@example.com  "}, false},
		{"blank entry (trailing comma) is tolerated", EnvStringSlice{"admin@example.com", ""}, false},
		{"missing @ is rejected", EnvStringSlice{"notanemail"}, true},
		{"missing domain dot is rejected", EnvStringSlice{"admin@localhost"}, true},
		{"empty local part is rejected", EnvStringSlice{"@example.com"}, true},
		{"internal whitespace is rejected", EnvStringSlice{"admin @example.com"}, true},
		{"one bad entry among good fails", EnvStringSlice{"a@example.com", "bad"}, true},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			err := validateInstanceAdmins(&Config{Auth: AuthConfig{InstanceAdmins: tc.admins}})
			if tc.wantErr {
				assert.Error(t, err)
			} else {
				assert.NoError(t, err)
			}
		})
	}
}

func TestValidateSchedulerConfig(t *testing.T) {
	base := func() *Config {
		return &Config{Scheduler: SchedulerConfig{
			Enabled:      true,
			TickInterval: time.Minute,
			JobTimeout:   10 * time.Minute,
			DueLimit:     100,
		}}
	}

	tests := []struct {
		name    string
		mutate  func(*Config)
		wantErr string
	}{
		{"code defaults are valid", func(*Config) {}, ""},
		{"disabled scheduler is still validated", func(c *Config) { c.Scheduler.Enabled = false }, ""},
		// The load-bearing case: time.NewTicker panics on a non-positive
		// interval, so this must fail at load rather than at startup.
		{"zero tick interval", func(c *Config) { c.Scheduler.TickInterval = 0 }, "scheduler.tick_interval"},
		{"negative tick interval", func(c *Config) { c.Scheduler.TickInterval = -time.Second }, "scheduler.tick_interval"},
		{"zero job timeout", func(c *Config) { c.Scheduler.JobTimeout = 0 }, "scheduler.job_timeout"},
		{"negative job timeout", func(c *Config) { c.Scheduler.JobTimeout = -time.Minute }, "scheduler.job_timeout"},
		{"zero due limit claims nothing", func(c *Config) { c.Scheduler.DueLimit = 0 }, "scheduler.due_limit"},
		{"negative due limit", func(c *Config) { c.Scheduler.DueLimit = -1 }, "scheduler.due_limit"},
		{"due limit of one is valid", func(c *Config) { c.Scheduler.DueLimit = 1 }, ""},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := base()
			tt.mutate(cfg)
			err := validateSchedulerConfig(cfg)
			if tt.wantErr == "" {
				assert.NoError(t, err)
				return
			}
			require.Error(t, err)
			assert.Contains(t, err.Error(), tt.wantErr, "error must name the offending config key")
		})
	}
}

// TestLoad_InvalidSchedulerTickInterval proves validateSchedulerConfig is wired
// into validateAll: without the registration the table test above would still
// pass while a real config.yaml with tick_interval: "0s" sailed through to
// panic in time.NewTicker.
func TestLoad_InvalidSchedulerTickInterval(t *testing.T) {
	cfg, err := loadYAML(t, baseValidYAML+`
scheduler:
  tick_interval: "0s"
`)

	require.Error(t, err)
	assert.Nil(t, cfg)
	assert.Contains(t, err.Error(), "scheduler.tick_interval")
}

// --- Session re-check interval (#1647) --------------------------------------

func TestLoad_SessionRecheckIntervalDefault(t *testing.T) {
	cfg, err := loadYAML(t, baseValidYAML)

	require.NoError(t, err)
	assert.Equal(t, 15*time.Minute, cfg.Auth.SessionRecheckInterval)
}

func TestLoad_SessionRecheckInterval(t *testing.T) {
	cfg, err := loadYAML(t, baseValidYAML+`
auth:
  session_recheck_interval: "5m"
`)
	require.NoError(t, err)
	assert.Equal(t, 5*time.Minute, cfg.Auth.SessionRecheckInterval)

	for _, value := range []string{"0s", "-1m"} {
		t.Run(value, func(t *testing.T) {
			cfg, err := loadYAML(t, baseValidYAML+`
auth:
  session_recheck_interval: "`+value+`"
`)
			require.Error(t, err)
			assert.Nil(t, cfg)
			assert.Contains(t, err.Error(), "auth.session_recheck_interval")
		})
	}
}

// --- MCP session timeout ---------------------------------------------------

func TestLoad_MCPSessionTimeoutDefault(t *testing.T) {
	cfg, err := loadYAML(t, baseValidYAML)

	require.NoError(t, err)
	assert.Equal(t, 30*time.Minute, cfg.MCP.SessionTimeout,
		"an omitted mcp.session_timeout must default to 30m, never to the SDK's zero (no eviction)")
}

func TestValidateMCPConfig(t *testing.T) {
	tests := []struct {
		name    string
		timeout time.Duration
		wantErr bool
	}{
		{"default is valid", 30 * time.Minute, false},
		{"short timeout is valid", time.Second, false},
		// The load-bearing case: the SDK reads zero as "never close an idle
		// session", which is the unbounded growth of #1275.
		{"zero disables eviction", 0, true},
		{"negative", -time.Minute, true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := validateMCPConfig(&Config{MCP: MCPConfig{SessionTimeout: tt.timeout}})
			if !tt.wantErr {
				assert.NoError(t, err)
				return
			}
			require.Error(t, err)
			assert.Contains(t, err.Error(), "mcp.session_timeout", "error must name the offending config key")
		})
	}
}

// TestLoad_InvalidMCPSessionTimeout proves validateMCPConfig is wired into
// validateAll: a real config.yaml with session_timeout: "0s" must fail at load.
func TestLoad_InvalidMCPSessionTimeout(t *testing.T) {
	for _, value := range []string{"0s", "-5m"} {
		t.Run(value, func(t *testing.T) {
			cfg, err := loadYAML(t, baseValidYAML+`
mcp:
  session_timeout: "`+value+`"
`)

			require.Error(t, err)
			assert.Nil(t, cfg)
			assert.Contains(t, err.Error(), "mcp.session_timeout")
		})
	}
}

// --- MCP issuer defaulting / OAuth AS agreement --------------------------

// asYAML returns a config.yaml enabling the embedded AS with the given explicit
// mcp.oauth_issuer (omitted when empty), in a production (non-localhost) frontend
// so the dev auto-derivation does not interfere.
func asYAML(issuer string) string {
	body := baseValidYAML + `
frontend:
  base_url: https://app.example.com
auth:
  oauth_as:
    issuer_url: https://connect.vibexp.io
mcp:
  resource_uri: https://connect.vibexp.io/mcp/v1/common
`
	if issuer != "" {
		body += "  oauth_issuer: " + issuer + "\n"
	}
	return body
}

func TestLoad_MCPOAuthIssuer_DefaultsToAS(t *testing.T) {
	cfg, err := loadYAML(t, asYAML(""))
	require.NoError(t, err)
	assert.Equal(t, "https://connect.vibexp.io", cfg.MCP.OAuthIssuer,
		"mcp.oauth_issuer must default to auth.oauth_as.issuer_url when the embedded AS is enabled")
}

func TestLoad_MCPOAuthIssuer_ExplicitMatchAllowed(t *testing.T) {
	cfg, err := loadYAML(t, asYAML("https://connect.vibexp.io"))
	require.NoError(t, err)
	assert.Equal(t, "https://connect.vibexp.io", cfg.MCP.OAuthIssuer)
}

func TestLoad_MCPOAuthIssuer_DivergentRejected(t *testing.T) {
	cfg, err := loadYAML(t, asYAML("https://evil.example"))
	require.Error(t, err)
	assert.Nil(t, cfg)
	assert.Contains(t, err.Error(), "mcp.oauth_issuer")
}

// TestLoad_MCPOAuthIssuer_PreservedWhenASDisabled: with the AS disabled, an
// explicit external mcp.oauth_issuer is left untouched (production frontend so
// the dev derivation never fires).
func TestLoad_MCPOAuthIssuer_PreservedWhenASDisabled(t *testing.T) {
	cfg, err := loadYAML(t, baseValidYAML+`
frontend:
  base_url: https://app.example.com
mcp:
  oauth_issuer: https://external-idp.example
`)
	require.NoError(t, err)
	assert.Equal(t, "https://external-idp.example", cfg.MCP.OAuthIssuer)
}

// --- /api/v1 OAuth auto-wiring to the embedded AS (issue #412) ------------

// TestLoad_APIOAuth_AutoWiredToEmbeddedAS: with the AS enabled and api_oauth
// left empty, /api/v1 JWT acceptance is auto-wired to the AS — issuer = the AS
// issuer, audiences pinned to mcp.resource_uri (the resource the AS binds tokens
// to) — so a native-CLI browser-login token is honored on REST out-of-the-box.
func TestLoad_APIOAuth_AutoWiredToEmbeddedAS(t *testing.T) {
	cfg, err := loadYAML(t, asYAML(""))
	require.NoError(t, err)
	assert.Equal(t, "https://connect.vibexp.io", cfg.Auth.APIAuth.Issuer,
		"api_oauth.issuer must default to the embedded AS issuer")
	assert.Equal(t, []string{"https://connect.vibexp.io/mcp/v1/common"}, cfg.Auth.APIAuth.Audiences,
		"api_oauth.audiences must be pinned to mcp.resource_uri")
}

// TestLoad_APIOAuth_ExplicitConfigPreserved: an explicit api_oauth.issuer /
// audiences (external IdP) always wins and is left untouched, even with the AS
// enabled.
func TestLoad_APIOAuth_ExplicitConfigPreserved(t *testing.T) {
	cfg, err := loadYAML(t, baseValidYAML+`
frontend:
  base_url: https://app.example.com
auth:
  oauth_as:
    issuer_url: https://connect.vibexp.io
  api_oauth:
    issuer: https://external-idp.example
    audiences: "a,b"
mcp:
  resource_uri: https://connect.vibexp.io/mcp/v1/common
`)
	require.NoError(t, err)
	assert.Equal(t, "https://external-idp.example", cfg.Auth.APIAuth.Issuer)
	assert.Equal(t, []string{"a", "b"}, cfg.Auth.APIAuth.Audiences)
}

// TestLoad_APIOAuth_ExplicitIssuerLeavesAudiencesUnpinned: setting only
// api_oauth.issuer skips the whole auto-wire, so audiences stay empty (the API
// audience policy remains AllowAnyAudienceExcept) rather than being pinned.
func TestLoad_APIOAuth_ExplicitIssuerLeavesAudiencesUnpinned(t *testing.T) {
	cfg, err := loadYAML(t, baseValidYAML+`
frontend:
  base_url: https://app.example.com
auth:
  oauth_as:
    issuer_url: https://connect.vibexp.io
  api_oauth:
    issuer: https://external-idp.example
mcp:
  resource_uri: https://connect.vibexp.io/mcp/v1/common
`)
	require.NoError(t, err)
	assert.Equal(t, "https://external-idp.example", cfg.Auth.APIAuth.Issuer)
	assert.Empty(t, cfg.Auth.APIAuth.Audiences)
}

// TestLoad_APIOAuth_NotWiredWhenASDisabled: with the AS disabled (production
// frontend so the dev derivation never fires), api_oauth stays empty and the
// /api/v1 JWT branch stays off — preserving pre-change behavior.
func TestLoad_APIOAuth_NotWiredWhenASDisabled(t *testing.T) {
	cfg, err := loadYAML(t, baseValidYAML+`
frontend:
  base_url: https://app.example.com
`)
	require.NoError(t, err)
	assert.Empty(t, cfg.Auth.APIAuth.Issuer,
		"api_oauth.issuer must stay empty when the embedded AS is disabled")
	assert.Empty(t, cfg.Auth.APIAuth.Audiences)
}

func TestLoad_OAuthAS_RefreshTTLNotAboveAccessTTL_ReturnsError(t *testing.T) {
	cfg, err := loadYAML(t, baseValidYAML+`
frontend:
  base_url: https://app.example.com
auth:
  oauth_as:
    issuer_url: https://connect.vibexp.io
    access_token_ttl: 1h
    refresh_token_ttl: 30m
mcp:
  resource_uri: https://connect.vibexp.io/mcp/v1/common
`)
	require.Error(t, err)
	assert.Nil(t, cfg)
	assert.Contains(t, err.Error(), "auth.oauth_as.refresh_token_ttl")
}

func TestLoad_OAuthAS_MissingResourceURI_ReturnsError(t *testing.T) {
	cfg, err := loadYAML(t, baseValidYAML+`
frontend:
  base_url: https://app.example.com
auth:
  oauth_as:
    issuer_url: https://connect.vibexp.io
`)
	require.Error(t, err)
	assert.Nil(t, cfg)
	assert.Contains(t, err.Error(), "mcp.resource_uri")
}

// TestLoad_TrustedProxies covers the #465 knob: CIDR parsing, the
// comma-separated env form the combined image uses, and fail-fast on a typo.
func TestLoad_TrustedProxies(t *testing.T) {
	t.Run("empty by default", func(t *testing.T) {
		cfg, err := loadYAML(t, baseValidYAML)
		require.NoError(t, err)
		assert.Empty(t, cfg.Server.TrustedProxies)
		assert.Empty(t, cfg.Server.ParsedTrustedProxies(),
			"no trusted proxies means forwarded headers are ignored")
	})

	t.Run("yaml list", func(t *testing.T) {
		cfg, err := loadYAML(t, baseValidYAML+
			"server:\n  trusted_proxies:\n    - 10.0.0.0/8\n    - 192.168.1.5/32\n")
		require.NoError(t, err)
		assert.Equal(t, EnvStringSlice{"10.0.0.0/8", "192.168.1.5/32"}, cfg.Server.TrustedProxies)
		assert.Len(t, cfg.Server.ParsedTrustedProxies(), 2)
	})

	t.Run("comma-separated string", func(t *testing.T) {
		cfg, err := loadYAML(t, baseValidYAML+
			"server:\n  trusted_proxies: \"10.0.0.0/8,172.16.0.0/12\"\n")
		require.NoError(t, err)
		assert.Len(t, cfg.Server.ParsedTrustedProxies(), 2)
	})

	t.Run("invalid CIDR fails fast", func(t *testing.T) {
		cfg, err := loadYAML(t, baseValidYAML+"server:\n  trusted_proxies: \"10.0.0.1\"\n")
		require.Error(t, err, "a bare IP is not a CIDR and must not be silently ignored")
		assert.Nil(t, cfg)
		assert.Contains(t, err.Error(), "trusted_proxies")
	})

	t.Run("parsed CIDRs match the right peers", func(t *testing.T) {
		cfg, err := loadYAML(t, baseValidYAML+"server:\n  trusted_proxies: \"10.0.0.0/8\"\n")
		require.NoError(t, err)
		nets := cfg.Server.ParsedTrustedProxies()
		require.Len(t, nets, 1)
		assert.True(t, nets[0].Contains(net.ParseIP("10.1.2.3")))
		assert.False(t, nets[0].Contains(net.ParseIP("203.0.113.1")))
	})
}

// securityYAML builds a config body whose single security section carries the
// required encryption key plus extra keys. baseValidYAML already opens a
// `security:` block, so appending a second one would be a duplicate YAML key.
func securityYAML(t *testing.T, extra string) (*Config, error) {
	t.Helper()
	return loadYAML(t, "security:\n  encryption_key: \""+validTestEncryptionKey+"\"\n"+extra)
}

// TestLoad_OutboundAllowedCIDRs covers the #745 knob: the operator-declared SSRF
// exception list that makes a self-hosted embedding sidecar on a private subnet
// reachable. It mirrors TestLoad_TrustedProxies and adds the case that knob does
// not have — a declared range that would reopen the cloud-metadata hole must
// abort startup rather than be silently narrowed.
func TestLoad_OutboundAllowedCIDRs(t *testing.T) {
	t.Run("empty by default", func(t *testing.T) {
		cfg, err := loadYAML(t, baseValidYAML)
		require.NoError(t, err)
		assert.Empty(t, cfg.Security.OutboundAllowedCIDRs)
		assert.Empty(t, cfg.Security.ParsedOutboundAllowedCIDRs(),
			"no declared CIDRs means every reserved range stays blocked")
	})

	t.Run("yaml list", func(t *testing.T) {
		cfg, err := securityYAML(t,
			"  outbound_allowed_cidrs:\n    - 172.16.0.0/12\n    - 127.0.0.1/32\n")
		require.NoError(t, err)
		assert.Equal(t, EnvStringSlice{"172.16.0.0/12", "127.0.0.1/32"}, cfg.Security.OutboundAllowedCIDRs)
		assert.Len(t, cfg.Security.ParsedOutboundAllowedCIDRs(), 2)
	})

	t.Run("comma-separated string", func(t *testing.T) {
		cfg, err := securityYAML(t, "  outbound_allowed_cidrs: \"10.42.0.0/24,192.168.0.0/16\"\n")
		require.NoError(t, err)
		assert.Len(t, cfg.Security.ParsedOutboundAllowedCIDRs(), 2,
			"the combined image supplies this as a comma-separated ${OUTBOUND_ALLOWED_CIDRS}")
	})

	t.Run("invalid CIDR fails fast", func(t *testing.T) {
		cfg, err := securityYAML(t, "  outbound_allowed_cidrs: \"10.42.0.1\"\n")
		require.Error(t, err, "a bare IP is not a CIDR and must not be silently ignored")
		assert.Nil(t, cfg)
		assert.Contains(t, err.Error(), "outbound_allowed_cidrs")
	})

	t.Run("parsed CIDRs match the right destinations", func(t *testing.T) {
		cfg, err := securityYAML(t, "  outbound_allowed_cidrs: \"10.42.0.0/24\"\n")
		require.NoError(t, err)
		nets := cfg.Security.ParsedOutboundAllowedCIDRs()
		require.Len(t, nets, 1)
		assert.True(t, nets[0].Contains(net.ParseIP("10.42.0.2")), "the sidecar's address")
		assert.False(t, nets[0].Contains(net.ParseIP("10.99.0.1")), "an undeclared private address")
	})

	// The security-critical half: no operator entry may reopen SSRF-to-metadata.
	for _, tc := range []struct {
		name  string
		entry string
	}{
		{"exact link-local range", "169.254.0.0/16"},
		{"the metadata address itself", "169.254.169.254/32"},
		{"a supernet swallowing link-local", "169.0.0.0/8"},
		{"allow-everything", "0.0.0.0/0"},
		{"ipv4 multicast", "224.0.0.0/4"},
		{"ipv6 link-local", "fe80::/10"},
		{"ipv6 allow-everything", "::/0"},
	} {
		t.Run("rejects "+tc.name, func(t *testing.T) {
			cfg, err := securityYAML(t, "  outbound_allowed_cidrs: \""+tc.entry+"\"\n")
			require.Error(t, err, "%s must never be allowlistable", tc.entry)
			assert.Nil(t, cfg)
			assert.Contains(t, err.Error(), "outbound_allowed_cidrs")
			assert.Contains(t, err.Error(), "can never be allowlisted")
		})
	}

	t.Run("blank entries are skipped, not rejected", func(t *testing.T) {
		cfg, err := securityYAML(t, "  outbound_allowed_cidrs: \"10.42.0.0/24, ,192.168.0.0/16\"\n")
		require.NoError(t, err)
		assert.Len(t, cfg.Security.ParsedOutboundAllowedCIDRs(), 2)
	})
}

// --- durable embedding queue (#820) ---------------------------------------

// TestValidateEmbeddingQueueConfig covers every knob the durable embedding
// queue's drain loop depends on. poll_interval is the load-bearing one for the
// same reason scheduler.tick_interval is (time.NewTicker panics on a
// non-positive duration); the others each have a distinct silent failure mode,
// which is why they are validated rather than clamped.
func TestValidateEmbeddingQueueConfig(t *testing.T) {
	base := func() *Config {
		return &Config{Embedding: EmbeddingConfig{Queue: EmbeddingQueueConfig{
			LeaseDuration: 30 * time.Minute,
			MaxAttempts:   5,
			BatchSize:     20,
			PollInterval:  30 * time.Second,
			RetryBackoff:  2 * time.Minute,
		}}}
	}

	tests := []struct {
		name    string
		mutate  func(*Config)
		wantErr string
	}{
		{"code defaults are valid", func(*Config) {}, ""},
		// A zero lease is instantly expired, so every claim is immediately
		// reclaimable and every job runs over and over.
		{"zero lease", func(c *Config) { c.Embedding.Queue.LeaseDuration = 0 }, "embedding.queue.lease_duration"},
		{"negative lease", func(c *Config) { c.Embedding.Queue.LeaseDuration = -time.Minute }, "embedding.queue.lease_duration"},
		{"zero poll interval", func(c *Config) { c.Embedding.Queue.PollInterval = 0 }, "embedding.queue.poll_interval"},
		{"negative poll interval", func(c *Config) { c.Embedding.Queue.PollInterval = -time.Second }, "embedding.queue.poll_interval"},
		// Zero max attempts retires every job as a poison pill on its first claim.
		{"zero max attempts", func(c *Config) { c.Embedding.Queue.MaxAttempts = 0 }, "embedding.queue.max_attempts"},
		{"one attempt is valid", func(c *Config) { c.Embedding.Queue.MaxAttempts = 1 }, ""},
		// A zero batch claims nothing, so the queue silently stops draining.
		{"zero batch size", func(c *Config) { c.Embedding.Queue.BatchSize = 0 }, "embedding.queue.batch_size"},
		{"negative batch size", func(c *Config) { c.Embedding.Queue.BatchSize = -5 }, "embedding.queue.batch_size"},
		// No backoff is a legitimate choice (retry as soon as claimable again).
		{"zero retry backoff is valid", func(c *Config) { c.Embedding.Queue.RetryBackoff = 0 }, ""},
		{"negative retry backoff", func(c *Config) { c.Embedding.Queue.RetryBackoff = -time.Second }, "embedding.queue.retry_backoff"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := base()
			tt.mutate(cfg)
			err := validateEmbeddingQueueConfig(cfg)
			if tt.wantErr == "" {
				assert.NoError(t, err)
				return
			}
			require.Error(t, err)
			assert.Contains(t, err.Error(), tt.wantErr, "error must name the offending config key")
		})
	}
}

// TestLoad_InvalidEmbeddingQueuePollInterval proves validateEmbeddingQueueConfig
// is REGISTERED in validateAll. Without this the table above passes even when
// the validator is never called, and a mounted config.yaml with
// poll_interval: "0s" would sail through to panic in time.NewTicker -- the
// wiring is the load-bearing half.
func TestLoad_InvalidEmbeddingQueuePollInterval(t *testing.T) {
	cfg, err := loadYAML(t, baseValidYAML+`
embedding:
  queue:
    poll_interval: "0s"
`)

	require.Error(t, err)
	assert.Nil(t, cfg)
	assert.Contains(t, err.Error(), "embedding.queue.poll_interval")
}

// TestLoad_EmbeddingQueueDefaults pins that omitting the section entirely still
// yields a working queue: the whole section is optional, and an operator who
// never heard of it must not end up with a dispatcher that claims nothing.
func TestLoad_EmbeddingQueueDefaults(t *testing.T) {
	cfg, err := loadYAML(t, baseValidYAML)

	require.NoError(t, err)
	assert.Equal(t, 30*time.Minute, cfg.Embedding.Queue.LeaseDuration)
	assert.Equal(t, EnvInt(5), cfg.Embedding.Queue.MaxAttempts)
	assert.Equal(t, EnvInt(20), cfg.Embedding.Queue.BatchSize)
	assert.Equal(t, 30*time.Second, cfg.Embedding.Queue.PollInterval)
	assert.Equal(t, 2*time.Minute, cfg.Embedding.Queue.RetryBackoff)
}

// A mounted config.yaml must be able to override each knob with a LITERAL value,
// not only through a ${VAR} placeholder: that file is the documented alternative
// to env configuration, and retyping a field to EnvInt is exactly the change
// that leaves the literal path untested (#752).
func TestLoad_EmbeddingQueueLiteralOverrides(t *testing.T) {
	cfg, err := loadYAML(t, baseValidYAML+`
embedding:
  queue:
    lease_duration: "10m"
    max_attempts: 2
    batch_size: 7
    poll_interval: "5s"
    retry_backoff: "1m"
`)

	require.NoError(t, err)
	assert.Equal(t, 10*time.Minute, cfg.Embedding.Queue.LeaseDuration)
	assert.Equal(t, EnvInt(2), cfg.Embedding.Queue.MaxAttempts)
	assert.Equal(t, EnvInt(7), cfg.Embedding.Queue.BatchSize)
	assert.Equal(t, 5*time.Second, cfg.Embedding.Queue.PollInterval)
	assert.Equal(t, time.Minute, cfg.Embedding.Queue.RetryBackoff)
}

// TestLegacyEnabledProviderNames pins the AUTH_PROVIDERS → AUTH_PROVIDER
// precedence the boot-time import (#1232) reads. It used to be covered through
// the removed boot-time identity provider registry (#1234).
func TestLegacyEnabledProviderNames(t *testing.T) {
	cases := []struct {
		name string
		auth AuthConfig
		want []string
	}{
		{"none configured", AuthConfig{}, []string{}},
		{"single provider is trimmed and lower-cased", AuthConfig{LegacyProvider: "  OIDC  "}, []string{"oidc"}},
		{"providers list wins over the single shim", AuthConfig{LegacyProviders: []string{"github"}, LegacyProvider: "oidc"}, []string{"github"}},
		{"order kept, duplicates and none dropped", AuthConfig{LegacyProviders: []string{"github", "none", "OIDC", "github", " "}}, []string{"github", "oidc"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.want, tc.auth.LegacyEnabledProviderNames())
		})
	}
}

// TestLoad_PprofConfig covers server.pprof (#1277): the listener is opt-in, and
// a malformed listen_addr fails at load only when it would actually be used.
func TestLoad_PprofConfig(t *testing.T) {
	t.Run("enabled with a custom address", func(t *testing.T) {
		cfg, err := loadYAML(t, baseValidYAML+
			"server:\n  pprof:\n    enabled: true\n    listen_addr: \"0.0.0.0:6061\"\n")
		require.NoError(t, err)
		assert.Equal(t, EnvBool(true), cfg.Server.Pprof.Enabled)
		assert.Equal(t, "0.0.0.0:6061", cfg.Server.Pprof.ListenAddr)
	})

	t.Run("enabled keeps the loopback default address", func(t *testing.T) {
		cfg, err := loadYAML(t, baseValidYAML+"server:\n  pprof:\n    enabled: true\n")
		require.NoError(t, err)
		assert.Equal(t, DefaultPprofListenAddr, cfg.Server.Pprof.ListenAddr)
	})

	t.Run("enabled with a malformed address fails fast", func(t *testing.T) {
		cfg, err := loadYAML(t, baseValidYAML+
			"server:\n  pprof:\n    enabled: true\n    listen_addr: \"localhost\"\n")
		require.Error(t, err, "an address without a port must not be silently accepted")
		assert.Nil(t, cfg)
		assert.Contains(t, err.Error(), "server.pprof.listen_addr")
	})

	t.Run("enabled with a non-numeric or missing port fails fast", func(t *testing.T) {
		for _, addr := range []string{"127.0.0.1:abc", "127.0.0.1:", "127.0.0.1:70000"} {
			cfg, err := loadYAML(t, baseValidYAML+
				"server:\n  pprof:\n    enabled: true\n    listen_addr: \""+addr+"\"\n")
			require.Error(t, err, addr)
			assert.Nil(t, cfg, addr)
			assert.Contains(t, err.Error(), "numeric port", addr)
		}
	})

	t.Run("disabled does not validate the address", func(t *testing.T) {
		cfg, err := loadYAML(t, baseValidYAML+
			"server:\n  pprof:\n    enabled: false\n    listen_addr: \"localhost\"\n")
		require.NoError(t, err)
		assert.Equal(t, EnvBool(false), cfg.Server.Pprof.Enabled)
	})
}

// The runtime frontend env served in /config.js carries exactly the four
// remaining VITE_* values, and never a branding key.
func TestRuntimeFrontendEnv_HasNoBrandingKeys(t *testing.T) {
	cfg := &Config{Frontend: FrontendConfig{
		BaseURL:          "https://app.acme.test",
		MCPEndpoint:      "https://app.acme.test/mcp/v1/common",
		ErrorTypeBaseURI: "https://errors.acme.test",
		GTMID:            "GTM-XYZ",
		GA4MeasurementID: "G-XYZ",
	}}

	assert.Equal(t, map[string]string{
		"VITE_MCP_ENDPOINT":        "https://app.acme.test/mcp/v1/common",
		"VITE_ERROR_TYPE_BASE_URI": "https://errors.acme.test",
		"VITE_GTM_ID":              "GTM-XYZ",
		"VITE_GA4_MEASUREMENT_ID":  "G-XYZ",
	}, cfg.RuntimeFrontendEnv())
}
