package config

import (
	"bytes"
	"encoding/json"
	"net"
	"os"
	"testing"
	"time"

	"github.com/santhosh-tekuri/jsonschema/v6"
	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"

	"github.com/vibexp/vibexp/internal/models"
)

// dockerConfigPath points at the production-neutral config baked into the
// combined Docker image (Phase 3, issue #71), relative to this package dir.
const dockerConfigPath = "../../config.docker.yaml"

// setDockerRequiredEnv sets the two secrets config.docker.yaml references without
// a ${VAR:-default} fallback (ENCRYPTION_KEY must be a valid 32-byte key); every
// other reference defaults when its variable is unset.
func setDockerRequiredEnv(t *testing.T) {
	t.Helper()
	t.Setenv("ENCRYPTION_KEY", "change_me_to_a_32_byte_secret_ok")
	t.Setenv("DB_PASSWORD", "local_password")
}

// TestConfigDockerYAML_LoadsWithSecretEnvOnly is the acceptance criterion
// "`docker run` with the documented secret env vars boots using the baked
// config.yaml": with only the required secrets set, the baked config loads,
// interpolates every ${VAR:-default}, and yields the documented defaults.
func TestConfigDockerYAML_LoadsWithSecretEnvOnly(t *testing.T) {
	setDockerRequiredEnv(t)

	cfg, err := Load(dockerConfigPath)
	require.NoError(t, err, "config.docker.yaml must load using secret env vars alone")

	// ${VAR:-default} fell back to the baked defaults.
	require.Equal(t, "8080", cfg.Server.Port)
	require.Equal(t, "localhost", cfg.Database.Host)
	require.Equal(t, "vibexp", cfg.Database.User)
	require.Equal(t, "vibexp", cfg.Database.Name)

	// The required secret resolved from the environment.
	require.Equal(t, "change_me_to_a_32_byte_secret_ok", cfg.Security.EncryptionKey)

	// A2A ${VAR:-default} knobs fall back to the baked defaults.
	require.Equal(t, 5*time.Minute, cfg.A2A.DefaultTimeout)
	require.Equal(t, 2*time.Hour, cfg.A2A.StreamTimeout)

	// FRONTEND_BASE_URL defaults to EMPTY (fail-closed): a bare `docker run` that
	// forgets to set it is NOT treated as local development, so the dev-login
	// bypass is gated off and the embedded OAuth AS does not auto-enable on a
	// possibly-public surface. (docker-compose.yml sets FRONTEND_BASE_URL=localhost
	// explicitly for local evaluation — see the next test.)
	require.False(t, cfg.IsLocalDevelopment())
	require.Empty(t, cfg.Auth.OAuthAS.IssuerURL)
}

// TestConfigDockerYAML_LocalEvalEnablesDevLoginAndAS mirrors how docker-compose
// runs the published image for local evaluation: FRONTEND_BASE_URL points at
// localhost, which flips the deployment into local mode so the dev-login bypass
// is effective and the embedded OAuth AS auto-enables (zero-config local MCP).
func TestConfigDockerYAML_LocalEvalEnablesDevLoginAndAS(t *testing.T) {
	setDockerRequiredEnv(t)
	t.Setenv("FRONTEND_BASE_URL", "http://localhost:8080")

	cfg, err := Load(dockerConfigPath)
	require.NoError(t, err)

	require.True(t, cfg.IsLocalDevelopment())
	require.True(t, cfg.Auth.DevLoginEnabled)
	require.Equal(t, "http://localhost:8080", cfg.Auth.OAuthAS.IssuerURL)
	require.Equal(t, "http://localhost:8080/mcp/v1/common", cfg.MCP.ResourceURI)
}

// TestConfigDockerYAML_EnvOverridesAndProductionGate proves env injection alone
// reconfigures the container, and that a real (non-localhost) FRONTEND_BASE_URL
// flips the deployment out of local mode — the switch that turns dev login off.
func TestConfigDockerYAML_EnvOverridesAndProductionGate(t *testing.T) {
	setDockerRequiredEnv(t)
	t.Setenv("PORT", "9090")
	t.Setenv("DB_HOST", "postgres")
	t.Setenv("DB_NAME", "vibexp_prod")
	t.Setenv("FRONTEND_BASE_URL", "https://vibexp.example.com")
	// Production MCP auth: enabling the AS requires an explicit resource_uri
	// (RFC 8707 audience) — the dev auto-derivation only runs in local mode.
	t.Setenv("OAUTH_AS_ISSUER_URL", "https://vibexp.example.com")
	t.Setenv("MCP_RESOURCE_URI", "https://vibexp.example.com/mcp/v1/common")

	cfg, err := Load(dockerConfigPath)
	require.NoError(t, err)

	require.Equal(t, "9090", cfg.Server.Port)
	require.Equal(t, "postgres", cfg.Database.Host)
	require.Equal(t, "vibexp_prod", cfg.Database.Name)

	// Non-localhost base URL → not local: dev login is gated off regardless of the
	// baked dev_login_enabled:true, and the AS uses the explicit production issuer.
	require.False(t, cfg.IsLocalDevelopment())
	require.Equal(t, "https://vibexp.example.com", cfg.Auth.OAuthAS.IssuerURL)
	require.Equal(t, "https://vibexp.example.com/mcp/v1/common", cfg.MCP.ResourceURI)
}

// TestConfigDockerYAML_SMTPTLSMode pins the SMTP_TLS_MODE knob (#1602): it
// defaults to opportunistic, so internal relays without TLS keep working, an
// operator can require TLS with it, and a typo fails the load.
func TestConfigDockerYAML_SMTPTLSMode(t *testing.T) {
	setDockerRequiredEnv(t)

	t.Setenv("SMTP_TLS_MODE", "")
	cfg, err := Load(dockerConfigPath)
	require.NoError(t, err)
	require.Equal(t, "opportunistic", cfg.LegacyEmail.SMTP.TLSMode)

	t.Setenv("SMTP_TLS_MODE", "starttls")
	cfg, err = Load(dockerConfigPath)
	require.NoError(t, err)
	require.Equal(t, "starttls", cfg.LegacyEmail.SMTP.TLSMode)

	t.Setenv("SMTP_TLS_MODE", "tls")
	_, err = Load(dockerConfigPath)
	require.ErrorContains(t, err, "email.smtp.tls_mode")
}

// TestConfigDockerYAML_AccessAllowlistEnvSplitsToSlices proves the acceptance
// criterion that comma-separated AUTH_ALLOWED_DOMAINS / AUTH_ALLOWED_EMAILS env
// values unmarshal into the []string allowlist fields (koanf's
// StringToSliceHookFunc(",")), while unset vars leave both lists empty (open
// access, the fail-open default).
func TestConfigDockerYAML_AccessAllowlistEnvSplitsToSlices(t *testing.T) {
	setDockerRequiredEnv(t)
	t.Setenv("AUTH_ALLOWED_DOMAINS", "example.com,corp.io")
	t.Setenv("AUTH_ALLOWED_EMAILS", "alice@example.com,bob@other.com")

	cfg, err := Load(dockerConfigPath)
	require.NoError(t, err)

	require.Equal(t, []string{"example.com", "corp.io"}, []string(cfg.Auth.LegacyAccessAllowlist.Domains))
	require.Equal(t, []string{"alice@example.com", "bob@other.com"}, []string(cfg.Auth.LegacyAccessAllowlist.Emails))
}

// TestConfigDockerYAML_AccessAllowlistDefaultsOpen verifies the fail-open
// default: with the allowlist env vars unset, both lists are empty so access is
// open (every user may sign in).
func TestConfigDockerYAML_AccessAllowlistDefaultsOpen(t *testing.T) {
	setDockerRequiredEnv(t)

	cfg, err := Load(dockerConfigPath)
	require.NoError(t, err)

	require.Empty(t, cfg.Auth.LegacyAccessAllowlist.Domains)
	require.Empty(t, cfg.Auth.LegacyAccessAllowlist.Emails)
}

// TestConfigDockerYAML_OutboundAllowedCIDRsEnv proves the #745 acceptance
// criterion for the combined image: a self-hoster reaches an embedding sidecar
// on a private subnet with `docker run -e OUTBOUND_ALLOWED_CIDRS=...` alone —
// no config file to author — and gets the strict default when it is unset.
func TestConfigDockerYAML_OutboundAllowedCIDRsEnv(t *testing.T) {
	t.Run("declared ranges reach the guard", func(t *testing.T) {
		setDockerRequiredEnv(t)
		t.Setenv("OUTBOUND_ALLOWED_CIDRS", "172.16.0.0/12,127.0.0.1/32")

		cfg, err := Load(dockerConfigPath)
		require.NoError(t, err)

		require.Equal(t, []string{"172.16.0.0/12", "127.0.0.1/32"},
			[]string(cfg.Security.OutboundAllowedCIDRs))
		nets := cfg.Security.ParsedOutboundAllowedCIDRs()
		require.Len(t, nets, 2)
		require.True(t, nets[0].Contains(net.ParseIP("172.18.0.5")),
			"a container on a Docker bridge network must be reachable")
	})

	t.Run("unset keeps the strict default", func(t *testing.T) {
		setDockerRequiredEnv(t)

		cfg, err := Load(dockerConfigPath)
		require.NoError(t, err)

		require.Empty(t, cfg.Security.OutboundAllowedCIDRs)
		require.Empty(t, cfg.Security.ParsedOutboundAllowedCIDRs())
	})

	t.Run("a metadata-reaching range aborts startup", func(t *testing.T) {
		setDockerRequiredEnv(t)
		t.Setenv("OUTBOUND_ALLOWED_CIDRS", "169.254.0.0/16")

		cfg, err := Load(dockerConfigPath)
		require.Error(t, err, "the image must not boot with the SSRF hole reopened")
		require.Nil(t, cfg)
	})
}

// TestConfigDockerYAML_InstanceAdminsEnvSplitsToSlice proves the comma-separated
// INSTANCE_ADMIN_EMAILS env value unmarshals into the []string instance-admins
// field (koanf's StringToSliceHookFunc(",")), matching the AccessAllowlist
// pattern.
func TestConfigDockerYAML_InstanceAdminsEnvSplitsToSlice(t *testing.T) {
	setDockerRequiredEnv(t)
	t.Setenv("INSTANCE_ADMIN_EMAILS", "alice@example.com,bob@other.com")

	cfg, err := Load(dockerConfigPath)
	require.NoError(t, err)

	require.Equal(t, []string{"alice@example.com", "bob@other.com"}, []string(cfg.Auth.InstanceAdmins))
}

// TestConfigDockerYAML_InstanceAdminsDefaultDormant verifies the dormant default:
// with INSTANCE_ADMIN_EMAILS unset the list is empty and no one is an admin.
func TestConfigDockerYAML_InstanceAdminsDefaultDormant(t *testing.T) {
	setDockerRequiredEnv(t)

	cfg, err := Load(dockerConfigPath)
	require.NoError(t, err)

	require.Empty(t, cfg.Auth.InstanceAdmins)
}

// TestConfigDockerYAML_MatchesSchema validates the baked config against the
// committed config.schema.json (additionalProperties:false), so a stray or
// misspelled key in config.docker.yaml fails CI just as it would for the example.
func TestConfigDockerYAML_MatchesSchema(t *testing.T) {
	schemaBytes, err := os.ReadFile(configSchemaPath)
	require.NoError(t, err)
	schemaDoc, err := jsonschema.UnmarshalJSON(bytes.NewReader(schemaBytes))
	require.NoError(t, err)

	compiler := jsonschema.NewCompiler()
	require.NoError(t, compiler.AddResource("config.schema.json", schemaDoc))
	schema, err := compiler.Compile("config.schema.json")
	require.NoError(t, err)

	dockerBytes, err := os.ReadFile(dockerConfigPath)
	require.NoError(t, err)
	var parsed any
	require.NoError(t, yaml.Unmarshal(dockerBytes, &parsed))
	normalized, err := json.Marshal(parsed)
	require.NoError(t, err)
	instance, err := jsonschema.UnmarshalJSON(bytes.NewReader(normalized))
	require.NoError(t, err)

	require.NoError(t, schema.Validate(instance),
		"config.docker.yaml must validate against config.schema.json")
}

// TestConfigDockerYAML_SchedulerDefaults is the acceptance criterion "with none
// of the SCHEDULER_* vars set, the baked defaults match defaults()": a bare
// `docker run` keeps the scheduler on with its documented cadence.
func TestConfigDockerYAML_SchedulerDefaults(t *testing.T) {
	setDockerRequiredEnv(t)

	cfg, err := Load(dockerConfigPath)
	require.NoError(t, err)

	require.Equal(t, EnvBool(true), cfg.Scheduler.Enabled)
	require.Equal(t, time.Minute, cfg.Scheduler.TickInterval)
	require.Equal(t, 10*time.Minute, cfg.Scheduler.JobTimeout)
	require.Equal(t, EnvInt(100), cfg.Scheduler.DueLimit)
}

// TestConfigDockerYAML_PprofDefaultsOff pins that a bare `docker run` starts no
// profiling listener (#1277): the baked default is disabled, on loopback.
func TestConfigDockerYAML_PprofDefaultsOff(t *testing.T) {
	setDockerRequiredEnv(t)
	t.Setenv("PPROF_ENABLED", "")
	t.Setenv("PPROF_LISTEN_ADDR", "")

	cfg, err := Load(dockerConfigPath)
	require.NoError(t, err)

	require.Equal(t, EnvBool(false), cfg.Server.Pprof.Enabled)
	require.Equal(t, DefaultPprofListenAddr, cfg.Server.Pprof.ListenAddr)
}

// TestConfigDockerYAML_PprofEnvOverrides pins that the profiling listener is
// configurable with `docker run -e` alone, including the 0.0.0.0 bind a
// container needs before the port can be published to the host's loopback.
func TestConfigDockerYAML_PprofEnvOverrides(t *testing.T) {
	setDockerRequiredEnv(t)
	t.Setenv("PPROF_ENABLED", "true")
	t.Setenv("PPROF_LISTEN_ADDR", "0.0.0.0:6060")

	cfg, err := Load(dockerConfigPath)
	require.NoError(t, err)

	require.Equal(t, EnvBool(true), cfg.Server.Pprof.Enabled)
	require.Equal(t, "0.0.0.0:6060", cfg.Server.Pprof.ListenAddr)
}

// `docker run` evicts idle MCP sessions after 30 minutes with no configuration,
// and MCP_SESSION_TIMEOUT retunes it with env alone (#1275).
func TestConfigDockerYAML_MCPSessionTimeout(t *testing.T) {
	setDockerRequiredEnv(t)

	cfg, err := Load(dockerConfigPath)
	require.NoError(t, err)
	require.Equal(t, 30*time.Minute, cfg.MCP.SessionTimeout)

	t.Setenv("MCP_SESSION_TIMEOUT", "2h")
	cfg, err = Load(dockerConfigPath)
	require.NoError(t, err)
	require.Equal(t, 2*time.Hour, cfg.MCP.SessionTimeout)
}

// The combined image re-checks sessions every 15 minutes by default, and
// AUTH_SESSION_RECHECK_INTERVAL retunes it with env alone (#1647).
func TestConfigDockerYAML_SessionRecheckInterval(t *testing.T) {
	setDockerRequiredEnv(t)

	cfg, err := Load(dockerConfigPath)
	require.NoError(t, err)
	require.Equal(t, 15*time.Minute, cfg.Auth.SessionRecheckInterval)

	t.Setenv("AUTH_SESSION_RECHECK_INTERVAL", "5m")
	cfg, err = Load(dockerConfigPath)
	require.NoError(t, err)
	require.Equal(t, 5*time.Minute, cfg.Auth.SessionRecheckInterval)
}

// TestConfigDockerYAML_SchedulerEnvOverrides is the headline acceptance
// criterion: every scheduler knob is settable with `docker run -e` alone, no
// mounted config file. The bool and int cases are the ones that needed
// EnvBool/EnvInt — they are authored as ${VAR:-default} strings in the raw YAML
// and must still arrive as typed Go values.
func TestConfigDockerYAML_SchedulerEnvOverrides(t *testing.T) {
	setDockerRequiredEnv(t)
	t.Setenv("SCHEDULER_ENABLED", "false")
	t.Setenv("SCHEDULER_TICK_INTERVAL", "5m")
	t.Setenv("SCHEDULER_JOB_TIMEOUT", "30m")
	t.Setenv("SCHEDULER_DUE_LIMIT", "50")

	cfg, err := Load(dockerConfigPath)
	require.NoError(t, err)

	require.Equal(t, EnvBool(false), cfg.Scheduler.Enabled,
		"SCHEDULER_ENABLED=false must turn the loop off with no mounted config file")
	require.Equal(t, 5*time.Minute, cfg.Scheduler.TickInterval)
	require.Equal(t, 30*time.Minute, cfg.Scheduler.JobTimeout)
	require.Equal(t, EnvInt(50), cfg.Scheduler.DueLimit)
}

// TestConfigDockerYAML_SchedulerInvalidEnvFailsFast pins the failure mode of the
// weak decoding EnvBool/EnvInt rely on: a value that is not a recognised bool is
// a load error, not a silently flipped knob.
func TestConfigDockerYAML_SchedulerInvalidEnvFailsFast(t *testing.T) {
	setDockerRequiredEnv(t)
	t.Setenv("SCHEDULER_ENABLED", "yes-please")

	cfg, err := Load(dockerConfigPath)

	require.Error(t, err, "an undecodable SCHEDULER_ENABLED must fail startup")
	require.Nil(t, cfg)
	// Name the field, so this cannot pass because Load failed for some unrelated
	// reason (a broken secret in setDockerRequiredEnv would do it).
	require.ErrorContains(t, err, "scheduler.enabled")
}

// TestConfigDockerYAML_S3PathStyleDefault pins the baked default: an operator
// who never sets S3_PATH_STYLE keeps AWS-style (virtual-host) addressing, so
// opting the field in changes nothing for anyone already running.
func TestConfigDockerYAML_S3PathStyleDefault(t *testing.T) {
	setDockerRequiredEnv(t)

	cfg, err := Load(dockerConfigPath)
	require.NoError(t, err)

	require.Equal(t, EnvBool(false), cfg.Storage.S3PathStyle)
}

// TestConfigDockerYAML_S3PathStyleEnvOverride is the headline acceptance
// criterion (#760): a MinIO self-hoster flips path-style addressing with
// `docker run -e` alone, instead of mounting a whole config.yaml for one bool.
func TestConfigDockerYAML_S3PathStyleEnvOverride(t *testing.T) {
	setDockerRequiredEnv(t)
	t.Setenv("S3_PATH_STYLE", "true")

	cfg, err := Load(dockerConfigPath)
	require.NoError(t, err)

	require.Equal(t, EnvBool(true), cfg.Storage.S3PathStyle,
		"S3_PATH_STYLE=true must reach the config with no mounted config file")
}

// TestConfigDockerYAML_S3PathStyleInvalidEnvFailsFast pins the failure mode of
// the weak decoding EnvBool relies on: an unrecognised value is a load error,
// not a silently unflipped knob (which would strand a MinIO operator with
// virtual-host addressing and no clue why).
func TestConfigDockerYAML_S3PathStyleInvalidEnvFailsFast(t *testing.T) {
	setDockerRequiredEnv(t)
	t.Setenv("S3_PATH_STYLE", "yes-please")

	cfg, err := Load(dockerConfigPath)

	require.Error(t, err, "an undecodable S3_PATH_STYLE must fail startup")
	require.Nil(t, cfg)
	// Name the field, so this cannot pass because Load failed for some unrelated
	// reason (a broken secret in setDockerRequiredEnv would do it).
	require.ErrorContains(t, err, "storage.s3_path_style")
}

// TestConfigDockerYAML_AISummaryDefaults pins the baked defaults an operator
// who sets no AI_SUMMARY_* variable gets, so opting the two knobs in changes
// nothing for anyone already running (#1071).
func TestConfigDockerYAML_AISummaryDefaults(t *testing.T) {
	setDockerRequiredEnv(t)

	cfg, err := Load(dockerConfigPath)
	require.NoError(t, err)

	require.Equal(t, EnvBool(true), cfg.AISummary.Enabled)
	require.Equal(t, EnvInt(5), cfg.AISummary.TopN)
	require.Equal(t, 10, cfg.AISummary.MaxTopN)
	require.Equal(t, 4096, cfg.AISummary.MaxOutputTokensCeiling)
	require.Equal(t, 60*time.Second, cfg.AISummary.RequestTimeout)
	require.Equal(t, models.AISummaryStyleBalanced, cfg.AISummary.Style)
}

// TestConfigDockerYAML_AISummaryEnvOverride is the acceptance criterion for the
// two typed knobs: a self-hoster turns the feature off, or narrows it, with
// `docker run -e` alone rather than mounting a config.yaml for one bool.
func TestConfigDockerYAML_AISummaryEnvOverride(t *testing.T) {
	setDockerRequiredEnv(t)
	t.Setenv("AI_SUMMARY_ENABLED", "false")
	t.Setenv("AI_SUMMARY_TOP_N", "3")

	cfg, err := Load(dockerConfigPath)
	require.NoError(t, err)

	require.Equal(t, EnvBool(false), cfg.AISummary.Enabled)
	require.Equal(t, EnvInt(3), cfg.AISummary.TopN)
}

// TestConfigDockerYAML_AISummaryTopNAboveCapLoads pins that config no longer
// validates ai_summary (#1201): an out-of-range AI_SUMMARY_TOP_N loads, and the
// boot-time import rejects it with a logged error instead of failing startup.
func TestConfigDockerYAML_AISummaryTopNAboveCapLoads(t *testing.T) {
	setDockerRequiredEnv(t)
	t.Setenv("AI_SUMMARY_TOP_N", "99")

	cfg, err := Load(dockerConfigPath)

	require.NoError(t, err)
	require.Equal(t, 99, cfg.AISummary.InstanceValues().TopN)
}

// TestConfigDockerYAML_AISummaryInvalidEnvFailsFast pins the failure mode of the
// weak decoding EnvInt relies on: an undecodable value is a load error, not a
// silently-default top_n.
func TestConfigDockerYAML_AISummaryInvalidEnvFailsFast(t *testing.T) {
	setDockerRequiredEnv(t)
	t.Setenv("AI_SUMMARY_TOP_N", "lots")

	cfg, err := Load(dockerConfigPath)

	require.Error(t, err, "an undecodable AI_SUMMARY_TOP_N must fail startup")
	require.Nil(t, cfg)
	require.ErrorContains(t, err, "ai_summary.top_n")
}

// TestConfigDockerYAML_AuthRecoveryMode is #1237's "one env var + restart"
// recovery path: the flag is off in a bare `docker run`, AUTH_SETTINGS_RECOVERY_MODE
// alone turns it on, and a value that is not a bool fails startup rather than
// silently leaving a locked-out operator without a setup URL.
func TestConfigDockerYAML_AuthRecoveryMode(t *testing.T) {
	t.Run("off by default", func(t *testing.T) {
		setDockerRequiredEnv(t)
		t.Setenv("AUTH_SETTINGS_RECOVERY_MODE", "")
		cfg, err := Load(dockerConfigPath)
		require.NoError(t, err)
		require.Equal(t, EnvBool(false), cfg.Auth.RecoveryMode)
	})

	t.Run("the env var turns it on", func(t *testing.T) {
		setDockerRequiredEnv(t)
		t.Setenv("AUTH_SETTINGS_RECOVERY_MODE", "true")
		cfg, err := Load(dockerConfigPath)
		require.NoError(t, err)
		require.Equal(t, EnvBool(true), cfg.Auth.RecoveryMode)
	})

	t.Run("an undecodable value fails fast", func(t *testing.T) {
		setDockerRequiredEnv(t)
		t.Setenv("AUTH_SETTINGS_RECOVERY_MODE", "yes-please")
		cfg, err := Load(dockerConfigPath)
		require.Error(t, err)
		require.Nil(t, cfg)
		require.ErrorContains(t, err, "auth.recovery_mode")
	})
}

// TestConfigSchema_EnvPlaceholderTypesAreOptIn guards the decision that
// EnvBool/EnvInt loosen the schema for exactly the fields that opt in. A blanket
// mapper over every bool/int would make the schema accept a typo'd "tru" on any
// boolean knob, losing the editor validation config.schema.json exists to give.
func TestConfigSchema_EnvPlaceholderTypesAreOptIn(t *testing.T) {
	raw, err := os.ReadFile(configSchemaPath)
	require.NoError(t, err)

	var doc struct {
		Defs map[string]struct {
			Properties map[string]struct {
				Type  string            `json:"type"`
				OneOf []json.RawMessage `json:"oneOf"`
			} `json:"properties"`
		} `json:"$defs"`
	}
	require.NoError(t, json.Unmarshal(raw, &doc))

	// Opted in: authored as ${SCHEDULER_*} placeholders in config.docker.yaml.
	require.Len(t, doc.Defs["SchedulerConfig"].Properties["enabled"].OneOf, 2,
		"scheduler.enabled is EnvBool, so its schema must also accept a ${VAR} placeholder")
	require.Len(t, doc.Defs["SchedulerConfig"].Properties["due_limit"].OneOf, 2,
		"scheduler.due_limit is EnvInt, so its schema must also accept a ${VAR} placeholder")
	require.Len(t, doc.Defs["StorageConfig"].Properties["s3_path_style"].OneOf, 2,
		"storage.s3_path_style is EnvBool, so its schema must also accept a ${VAR} placeholder")
	require.Len(t, doc.Defs["AISummaryConfig"].Properties["enabled"].OneOf, 2,
		"ai_summary.enabled is EnvBool, so its schema must also accept a ${VAR} placeholder")
	require.Len(t, doc.Defs["AuthConfig"].Properties["recovery_mode"].OneOf, 2,
		"auth.recovery_mode is EnvBool, so its schema must also accept a ${VAR} placeholder")
	require.Len(t, doc.Defs["PprofConfig"].Properties["enabled"].OneOf, 2,
		"server.pprof.enabled is EnvBool, so its schema must also accept a ${VAR} placeholder")
	require.Len(t, doc.Defs["AISummaryConfig"].Properties["top_n"].OneOf, 2,
		"ai_summary.top_n is EnvInt, so its schema must also accept a ${VAR} placeholder")

	// Not opted in: the AI summary CONTEXT BUDGETS stay plain ints, so the raw
	// config.docker.yaml must keep them literal. They are sized to the
	// deployment's model rather than flipped per container, and loosening every
	// int would let a typo'd budget past the schema (#1071).
	for _, field := range []string{"max_top_n", "per_document_chars", "total_context_chars", "max_output_tokens", "max_output_tokens_ceiling"} {
		prop := doc.Defs["AISummaryConfig"].Properties[field]
		require.Equal(t, "integer", prop.Type, "ai_summary.%s must stay a strict integer", field)
		require.Empty(t, prop.OneOf, "ai_summary.%s must not accept a placeholder — it is a literal knob", field)
	}

	// Not opted in: plain bools keep the strict schema. dev_login_enabled stays
	// here deliberately — it gates the dev-login bypass via IsLocalDevelopment(),
	// so making it env-flippable would hand operators a production footgun (#760).
	for _, tc := range []struct{ def, field string }{
		{"AuthConfig", "dev_login_enabled"},
	} {
		prop := doc.Defs[tc.def].Properties[tc.field]
		require.Equal(t, "boolean", prop.Type, "%s.%s must stay a strict boolean", tc.def, tc.field)
		require.Empty(t, prop.OneOf, "%s.%s must not accept a placeholder — it is a literal knob", tc.def, tc.field)
	}
}

// legacyAuthEnvVars are the env vars config.docker.yaml interpolates into the
// deprecated auth provider and allowlist keys (#1232).
var legacyAuthEnvVars = []string{
	"AUTH_PROVIDER", "AUTH_ALLOWED_DOMAINS", "AUTH_ALLOWED_EMAILS",
	"GOOGLE_CLIENT_ID", "GOOGLE_CLIENT_SECRET", "GOOGLE_REDIRECT_URI",
	"GITHUB_CLIENT_ID", "GITHUB_CLIENT_SECRET", "GITHUB_REDIRECT_URI",
	"OIDC_ISSUER_URL", "OIDC_CLIENT_ID", "OIDC_CLIENT_SECRET", "OIDC_REDIRECT_URI",
}

// clearLegacyAuthEnv blanks every legacy auth env var, so a developer's
// exported GOOGLE_CLIENT_ID (or backend/.env) cannot leak into the stock case.
// ${VAR:-default} treats an empty value as unset.
func clearLegacyAuthEnv(t *testing.T) {
	t.Helper()
	for _, name := range legacyAuthEnvVars {
		t.Setenv(name, "")
	}
}

// TestConfigDockerYAML_StockHasNoDeprecationWarnings pins the populated-not-
// present rule (#1232): the baked config.docker.yaml declares every deprecated
// auth key on every install (empty, with a localhost redirect_uri default), and
// that alone must not warn on every boot.
func TestConfigDockerYAML_StockHasNoDeprecationWarnings(t *testing.T) {
	setDockerRequiredEnv(t)
	clearLegacyAuthEnv(t)

	cfg, err := Load(dockerConfigPath)
	require.NoError(t, err)
	require.Empty(t, cfg.DeprecationWarnings)
}

// TestConfigDockerYAML_LegacyAuthEnvWarns is the other half: configuring login
// through the deprecated env vars loads unchanged and warns once per key.
func TestConfigDockerYAML_LegacyAuthEnvWarns(t *testing.T) {
	setDockerRequiredEnv(t)
	clearLegacyAuthEnv(t)
	t.Setenv("AUTH_PROVIDER", "google")
	t.Setenv("GOOGLE_CLIENT_ID", "google-client")
	t.Setenv("GOOGLE_CLIENT_SECRET", "legacy-docker-sentinel")

	cfg, err := Load(dockerConfigPath)
	require.NoError(t, err)
	require.Len(t, cfg.DeprecationWarnings, 2)
	require.Contains(t, cfg.DeprecationWarnings[0], `"auth.google"`)
	require.Contains(t, cfg.DeprecationWarnings[1], `"auth.provider"`)
	for _, w := range cfg.DeprecationWarnings {
		require.NotContains(t, w, "legacy-docker-sentinel", "a warning never carries a value")
	}
	require.Equal(t, "google", cfg.Auth.LegacyProvider)
	require.Equal(t, "google-client", cfg.Auth.LegacyGoogle.ClientID)
}
