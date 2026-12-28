import { execFileSync } from 'node:child_process'
import { createCipheriv, randomBytes } from 'node:crypto'

/**
 * Direct SQL access to the e2e stack's Postgres, for the one thing the API
 * cannot express: making a resource OLD.
 *
 * Freshness rules have a one-day floor on `threshold_days` (the server rejects
 * anything smaller), and the staleness test is
 * `GREATEST(updated_at, <last_accessed_* columns>) < now() - threshold`. A
 * resource a test just created is therefore never a stale candidate, no matter
 * how the rule is written — so a freshness journey has exactly two ways to make
 * an evaluation run mark something: wait a day, or backdate the row. This is the
 * second one, and it is what keeps the journey deterministic (issue #739).
 *
 * It talks to the container `docker-compose.e2e.yml` started, found by its
 * compose labels rather than by a container name or a path back to the compose
 * file — so it works from any cwd and survives compose's naming changing.
 * `make e2e` (local) and `ci-e2e.yml` both run that stack, so the two agree.
 *
 * When no such container is running — someone pointed Playwright at a plain
 * `npm run dev` — `e2eStackAvailable()` returns false and the caller is
 * expected to `test.skip` with a reason rather than assert nothing.
 */

const COMPOSE_PROJECT = process.env.E2E_COMPOSE_PROJECT ?? 'vibexp-e2e'
const POSTGRES_SERVICE = 'postgres'
const POSTGRES_USER = 'vibexp'
const POSTGRES_DB = 'vibexp'

/** The four tables freshness can flag. A closed allowlist — never caller input. */
const BACKDATABLE_TABLES = [
  'artifacts',
  'prompts',
  'blueprints',
  'memories',
] as const

export type BackdatableTable = (typeof BACKDATABLE_TABLES)[number]

const UUID_PATTERN =
  /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i

/**
 * `execFileSync`'s thrown error says only "Command failed: docker exec …" and
 * keeps the process's stderr on a separate property, so a rejected statement
 * would surface as a bare exit code with the Postgres message nowhere in the
 * test output. Re-throwing with stderr attached is what makes a failure here
 * readable at all.
 */
function run(command: string, args: string[]): string {
  try {
    return execFileSync(command, args, {
      encoding: 'utf8',
      stdio: ['ignore', 'pipe', 'pipe'],
    }).trim()
  } catch (error) {
    const stderr = (error as { stderr?: string }).stderr?.trim()
    const message = error instanceof Error ? error.message : String(error)
    throw new Error(stderr ? `${message}\n${stderr}` : message)
  }
}

/**
 * The id of the running Postgres container, or null when the stack is not up.
 *
 * Any failure of `docker ps` (docker missing, daemon down) reads as "no stack"
 * rather than throwing: the caller's decision is the same either way.
 */
function postgresContainerId(): string | null {
  try {
    const id = run('docker', [
      'ps',
      '--quiet',
      '--filter',
      `label=com.docker.compose.project=${COMPOSE_PROJECT}`,
      '--filter',
      `label=com.docker.compose.service=${POSTGRES_SERVICE}`,
    ])
    // Several ids would mean several stacks; the first is as good a guess as
    // any and a wrong one fails loudly on the next query.
    return id.split('\n')[0] || null
  } catch {
    return null
  }
}

/** True when the docker e2e stack (`make e2e`) is running and reachable. */
export function e2eStackAvailable(): boolean {
  return postgresContainerId() !== null
}

/**
 * Runs one statement against the e2e database and returns its rows, unaligned
 * and untitled (`-A -t`), one per line.
 *
 * `ON_ERROR_STOP=1` is what makes a bad statement a non-zero exit instead of a
 * message on stdout that a caller would read as an empty result set. The SQL is
 * passed as an argv element, so there is no shell to quote for.
 *
 * `--quiet` is load-bearing rather than cosmetic: `--tuples-only` drops the
 * header and the row-count footer but NOT the command tag, so an
 * `UPDATE … RETURNING` otherwise emits a trailing `UPDATE 1` line that a caller
 * counting rows reads as a second row.
 *
 * Deliberately not exported: the module's public surface is the two functions a
 * spec should reach for, and arbitrary SQL from a spec is how an e2e suite grows
 * assertions about state no user can see. Export it when a second caller with a
 * good reason turns up.
 */
function runSql(sql: string): string[] {
  const containerId = postgresContainerId()
  if (containerId === null) {
    throw new Error(
      `no running ${COMPOSE_PROJECT}/${POSTGRES_SERVICE} container — is the e2e stack up (make e2e)?`
    )
  }

  const output = run('docker', [
    'exec',
    containerId,
    'psql',
    '--username',
    POSTGRES_USER,
    '--dbname',
    POSTGRES_DB,
    '--quiet',
    '--variable',
    'ON_ERROR_STOP=1',
    '--no-align',
    '--tuples-only',
    '--command',
    sql,
  ])

  return output === '' ? [] : output.split('\n')
}

/**
 * Ages one resource so a freshness rule considers it stale: pushes `updated_at`
 * back by `days` and drops every per-medium last-accessed stamp.
 *
 * Clearing the last-accessed columns matters as much as the backdate. They take
 * part in the same `GREATEST`, so a single recorded view — the detail read that
 * a UI-driven seed would perform — would hold the resource fresh however far
 * back `updated_at` went.
 *
 * `RETURNING id` is the assertion: an UPDATE that matched nothing is silent,
 * and the test that follows would then fail much later, looking like a broken
 * evaluator rather than a broken seed.
 */
export function backdateResource(
  table: BackdatableTable,
  resourceId: string,
  days: number
): void {
  if (!BACKDATABLE_TABLES.includes(table)) {
    throw new Error(`refusing to backdate unknown table ${table}`)
  }
  if (!UUID_PATTERN.test(resourceId)) {
    throw new Error(`refusing to backdate non-uuid resource id ${resourceId}`)
  }
  if (!Number.isInteger(days) || days <= 0) {
    throw new Error(`backdate days must be a positive integer, got ${days}`)
  }

  // `table` comes from the allowlist above and `resourceId`/`days` are pattern
  // checked, so this interpolation carries nothing a caller controls freely.
  const rows = runSql(
    `UPDATE ${table}
        SET updated_at = now() - make_interval(days => ${days}),
            last_accessed_web_at = NULL,
            last_accessed_cli_at = NULL,
            last_accessed_mcp_at = NULL,
            last_accessed_api_at = NULL
      WHERE id = '${resourceId}'
      RETURNING id`
  )

  if (rows.length !== 1) {
    throw new Error(
      `backdating ${table} ${resourceId} matched ${rows.length} rows, expected 1`
    )
  }
}

/**
 * Pulls a team's already-created `freshness_evaluate` schedule to `now()` so
 * the e2e stack's scheduler picks it up on the next tick rather than waiting
 * behind the 10-second-per-team stagger applied across all teams in the
 * organization when an organization freshness rule is created.
 *
 * `RETURNING id` still proves the backend created the schedule row for the
 * team when the rule was written.
 */
export function makeFreshnessScheduleDueNow(teamId: string): void {
  if (!UUID_PATTERN.test(teamId)) {
    throw new Error(`refusing to schedule non-uuid team id ${teamId}`)
  }
  const rows = runSql(
    `UPDATE schedules
        SET next_run_at = now()
      WHERE team_id = '${teamId}'
        AND job_type = 'freshness_evaluate'
      RETURNING id`
  )
  if (rows.length !== 1) {
    throw new Error(
      `freshness_evaluate schedule for team ${teamId} matched ${rows.length} rows, expected 1`
    )
  }
}

/**
 * Removes a non-default test organization created by an e2e journey (#1788) so
 * subsequent specs (such as `password-journeys`) see a single-organization
 * instance again. Refuses to touch the default organization.
 */
export function deleteTestOrganization(organizationId: string): void {
  if (!UUID_PATTERN.test(organizationId)) {
    throw new Error(
      `refusing to delete non-uuid organization id ${organizationId}`
    )
  }
  const check = runSql(
    `SELECT is_default FROM organizations WHERE id = '${organizationId}';`
  )
  if (check.length === 0) return
  if (check[0] === 't') {
    throw new Error(
      `refusing to delete the default organization ${organizationId}`
    )
  }
  runSql(`
    DELETE FROM audit_events WHERE organization_id = '${organizationId}';
    DELETE FROM teams WHERE organization_id = '${organizationId}';
    DELETE FROM organizations WHERE id = '${organizationId}' AND NOT is_default;
  `)
}

const OVERRIDE_GROUPS = new Set([
  'model_providers',
  'search',
  'ai_summary',
  'email',
  'github',
  'freshness',
])

/**
 * Restores `organizations.allow_team_overrides` after a journey that switched a
 * group off (#1994 made the API switch one-way, so cleanup cannot turn a group
 * back on over HTTP).
 */
export function restoreOrganizationOverridePolicy(
  organizationId: string,
  policy: Record<string, boolean>
): void {
  if (!UUID_PATTERN.test(organizationId)) {
    throw new Error(
      `refusing to restore override policy for non-uuid organization ${organizationId}`
    )
  }
  const normalized: Record<string, boolean> = {}
  for (const [key, value] of Object.entries(policy)) {
    if (!OVERRIDE_GROUPS.has(key) || typeof value !== 'boolean') {
      throw new Error(`invalid override policy entry: ${key}=${String(value)}`)
    }
    normalized[key] = value
  }
  const json = JSON.stringify(normalized)
  runSql(
    `UPDATE organizations SET allow_team_overrides = '${json}'::jsonb WHERE id = '${organizationId}';`
  )
}

function sqlLiteral(value: string): string {
  return `'${value.replaceAll("'", "''")}'`
}

// Matches `ENCRYPTION_KEY` in docker-compose.e2e.yml (32-byte AES-256 test key)
// and EncryptionService.Encrypt (base64(nonce || ciphertext || authTag)).
const E2E_ENCRYPTION_KEY = 'e2eencryptionkeye2eencryptionkey'

function encryptForE2EStack(plaintext: string): string {
  const nonce = randomBytes(12)
  const cipher = createCipheriv(
    'aes-256-gcm',
    Buffer.from(E2E_ENCRYPTION_KEY, 'utf8'),
    nonce
  )
  const encrypted = Buffer.concat([
    cipher.update(plaintext, 'utf8'),
    cipher.final(),
  ])
  const tag = cipher.getAuthTag()
  return Buffer.concat([nonce, encrypted, tag]).toString('base64')
}

export interface LegacyTeamSettingsSeed {
  modelProviderName: string
  secret: string
  customTypeSlug: string
  customTypeName: string
}

/**
 * Seeds pre-upgrade team-level settings directly in Postgres so read-only
 * legacy views can be verified after team writes were locked (#1994).
 */
export function seedLegacyTeamSettings(
  teamId: string,
  seed: LegacyTeamSettingsSeed
): void {
  if (!UUID_PATTERN.test(teamId)) {
    throw new Error(
      `refusing to seed legacy settings for non-uuid team ${teamId}`
    )
  }
  const encryptedSecret = encryptForE2EStack(seed.secret)
  const ownerRows = runSql(`
    SELECT user_id FROM team_members WHERE team_id = '${teamId}' LIMIT 1;
  `)
  const ownerUserId = ownerRows[0]
  if (!ownerUserId || !UUID_PATTERN.test(ownerUserId)) {
    throw new Error(
      `seeding legacy settings found no member user_id for team ${teamId}`
    )
  }
  const providerRows = runSql(`
    INSERT INTO model_providers (
      user_id, team_id, name, provider_type, model, base_url, api_key_encrypted, configuration, is_default
    ) VALUES (
      '${ownerUserId}',
      '${teamId}',
      ${sqlLiteral(seed.modelProviderName)},
      'openai_compatible',
      'gpt-4o-mini',
      'https://api.openai.com/v1',
      ${sqlLiteral(encryptedSecret)},
      '{}',
      true
    ) RETURNING id;
  `)
  const providerId = providerRows[0]
  if (!providerId || !UUID_PATTERN.test(providerId)) {
    throw new Error(
      `seeding legacy model provider returned unexpected id: ${String(providerId)}`
    )
  }
  runSql(`
    INSERT INTO team_email_providers (
      team_id, user_id, provider_type, settings, secret_encrypted, from_address
    ) VALUES (
      '${teamId}', '${ownerUserId}', 'sendgrid', '{}'::jsonb, ${sqlLiteral(encryptedSecret)}, 'noreply@example.com'
    );
    INSERT INTO team_search_settings (
      team_id, recency_ranking_enabled, rank_weight_relevance,
      rank_weight_created, rank_weight_updated, rank_half_life_days
    ) VALUES (
      '${teamId}', true, 1, 0.5, 0.25, 30
    );
    INSERT INTO team_ai_summary_settings (
      team_id, enabled, model_provider_id, top_n, style, max_output_tokens
    ) VALUES (
      '${teamId}', true, '${providerId}', 5, 'concise', 512
    );
    INSERT INTO team_freshness_settings (
      team_id, interval_seconds, reversibility_enabled
    ) VALUES (
      '${teamId}', 7200, true
    );
    INSERT INTO types (
      team_id, resource_type, slug, name, is_system
    ) VALUES (
      '${teamId}', 'artifacts', ${sqlLiteral(seed.customTypeSlug)}, ${sqlLiteral(seed.customTypeName)}, false
    );
  `)
}

export interface LegacyMigrationTeamSeed {
  modelProviderName: string
  providerBaseUrl: string
  providerModel: string
  apiKey: string
  searchHalfLifeDays: number
  freshnessThresholdDays: number
  statusSlug: string
  statusName: string
}

/**
 * Seeds a shared team with pre-upgrade model provider, search settings,
 * freshness rule, and custom artifact status directly in Postgres for the
 * team-to-organization migration journey (#2004).
 */
export function seedLegacyMigrationTeam(
  teamId: string,
  seed: LegacyMigrationTeamSeed
): void {
  if (!UUID_PATTERN.test(teamId)) {
    throw new Error(
      `refusing to seed legacy migration team for non-uuid team ${teamId}`
    )
  }
  if (
    !Number.isInteger(seed.searchHalfLifeDays) ||
    seed.searchHalfLifeDays <= 0
  ) {
    throw new Error(
      `searchHalfLifeDays must be a positive integer, got ${String(seed.searchHalfLifeDays)}`
    )
  }
  if (
    !Number.isInteger(seed.freshnessThresholdDays) ||
    seed.freshnessThresholdDays <= 0
  ) {
    throw new Error(
      `freshnessThresholdDays must be a positive integer, got ${String(seed.freshnessThresholdDays)}`
    )
  }
  const encryptedKey = encryptForE2EStack(seed.apiKey)
  const ownerRows = runSql(`
    SELECT user_id FROM team_members WHERE team_id = '${teamId}' LIMIT 1;
  `)
  const ownerUserId = ownerRows[0]
  if (!ownerUserId || !UUID_PATTERN.test(ownerUserId)) {
    throw new Error(
      `seeding legacy migration team found no member user_id for team ${teamId}`
    )
  }

  runSql(`
    INSERT INTO model_providers (
      user_id, team_id, name, provider_type, model, base_url, api_key_encrypted, configuration, is_default
    ) VALUES (
      '${ownerUserId}',
      '${teamId}',
      ${sqlLiteral(seed.modelProviderName)},
      'openai_compatible',
      ${sqlLiteral(seed.providerModel)},
      ${sqlLiteral(seed.providerBaseUrl)},
      ${sqlLiteral(encryptedKey)},
      '{}',
      true
    );
    INSERT INTO team_search_settings (
      team_id, recency_ranking_enabled, rank_weight_relevance,
      rank_weight_created, rank_weight_updated, rank_half_life_days
    ) VALUES (
      '${teamId}', true, 0.6, 0.2, 0.2, ${String(seed.searchHalfLifeDays)}
    );
    INSERT INTO freshness_rules (
      team_id, project_id, resource_types, mediums, threshold_days, enabled
    ) VALUES (
      '${teamId}', NULL, ARRAY['artifact'], ARRAY['web'], ${String(seed.freshnessThresholdDays)}, true
    );
    INSERT INTO team_statuses (
      team_id, resource_type, slug, name, created_by
    ) VALUES (
      '${teamId}', 'artifact', ${sqlLiteral(seed.statusSlug)}, ${sqlLiteral(seed.statusName)}, '${ownerUserId}'
    );
  `)
}
