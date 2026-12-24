-- Consolidated post-v0.22.0 migration -- down.
--
-- Reverses the blocks in the opposite order from the up migration (040 first,
-- 030 last), each block's own down verbatim.

-- ===========================================================================
-- 040_organization_github_app
-- ===========================================================================

-- An organization's App and installation have no place in the old schema.
DELETE FROM github_installations WHERE team_id IS NULL;
DELETE FROM github_app_configs WHERE team_id IS NULL;

ALTER TABLE github_installations
    DROP COLUMN organization_id,
    ALTER COLUMN team_id SET NOT NULL;

ALTER TABLE github_app_configs
    DROP COLUMN organization_id,
    ALTER COLUMN team_id SET NOT NULL;

COMMENT ON TABLE github_app_configs IS
    'Per-team GitHub App credentials. Replaces the instance-wide config.yaml App (#476).';
COMMENT ON COLUMN github_app_configs.user_id IS NULL;

-- ===========================================================================
-- 039_organization_freshness
-- ===========================================================================

DROP TABLE organization_freshness_rules;
DROP TABLE organization_freshness_settings;

-- ===========================================================================
-- 038_embedding_switches
-- ===========================================================================

DROP TABLE IF EXISTS embedding_switches;

-- ===========================================================================
-- 037_organization_email_providers
-- ===========================================================================

DROP TABLE IF EXISTS organization_email_providers;

-- ===========================================================================
-- 036_organization_search_ai_summary_settings
-- ===========================================================================

DROP TABLE organization_ai_summary_settings;
DROP TABLE organization_search_settings;

-- ===========================================================================
-- 035_organization_embedding_provider
-- ===========================================================================

ALTER TABLE teams DROP COLUMN IF EXISTS organization_embedding_provider_id;

-- Organization providers have no place in the previous schema.
DELETE FROM embedding_providers WHERE organization_id IS NOT NULL;

DROP INDEX IF EXISTS idx_embedding_providers_organization;

ALTER TABLE embedding_providers
    DROP CONSTRAINT IF EXISTS embedding_providers_user_matches_owner,
    DROP CONSTRAINT IF EXISTS embedding_providers_one_owner,
    DROP COLUMN IF EXISTS organization_id,
    ALTER COLUMN user_id SET NOT NULL;

COMMENT ON COLUMN embedding_providers.team_id IS NULL;
COMMENT ON COLUMN embedding_providers.user_id IS NULL;

-- ===========================================================================
-- 034_organization_statuses_types
-- ===========================================================================

-- Rollback of 034 (#1760).
--
-- THIS ROLLBACK IS LOSSY. The earlier schema cannot hold an organization's
-- statuses and types, so they are deleted, and the resources that carry them
-- move to the default of their type, as deleting the status or type would do. A
-- team that has a row of its own for the slug keeps it and its resources.

-- memories has a BEFORE UPDATE trigger that stamps updated_at, and losing a
-- status is not an edit (see 019_consolidated).
ALTER TABLE memories DISABLE TRIGGER update_memories_updated_at;

UPDATE memories r SET status = 'active'
  FROM teams t, team_statuses s
 WHERE t.id = r.team_id AND s.organization_id = t.organization_id
   AND s.resource_type = 'memory' AND s.slug = r.status
   AND NOT EXISTS (SELECT 1 FROM team_statuses own
                    WHERE own.team_id = r.team_id AND own.resource_type = s.resource_type AND own.slug = s.slug);

ALTER TABLE memories ENABLE TRIGGER update_memories_updated_at;

UPDATE blueprints r SET status = 'active'
  FROM teams t, team_statuses s
 WHERE t.id = r.team_id AND s.organization_id = t.organization_id
   AND s.resource_type = 'blueprint' AND s.slug = r.status
   AND NOT EXISTS (SELECT 1 FROM team_statuses own
                    WHERE own.team_id = r.team_id AND own.resource_type = s.resource_type AND own.slug = s.slug);

UPDATE artifacts r SET status = 'active'
  FROM teams t, team_statuses s
 WHERE t.id = r.team_id AND s.organization_id = t.organization_id
   AND s.resource_type = 'artifact' AND s.slug = r.status
   AND NOT EXISTS (SELECT 1 FROM team_statuses own
                    WHERE own.team_id = r.team_id AND own.resource_type = s.resource_type AND own.slug = s.slug);

UPDATE prompts r SET status = 'draft'
  FROM teams t, team_statuses s
 WHERE t.id = r.team_id AND s.organization_id = t.organization_id
   AND s.resource_type = 'prompt' AND s.slug = r.status
   AND NOT EXISTS (SELECT 1 FROM team_statuses own
                    WHERE own.team_id = r.team_id AND own.resource_type = s.resource_type AND own.slug = s.slug);

UPDATE artifacts r SET type = 'general'
  FROM teams t, types y
 WHERE t.id = r.team_id AND y.organization_id = t.organization_id
   AND y.resource_type = 'artifacts' AND y.slug = r.type
   AND NOT EXISTS (SELECT 1 FROM types own
                    WHERE own.team_id = r.team_id AND own.resource_type = y.resource_type AND own.slug = y.slug);

DELETE FROM team_statuses WHERE organization_id IS NOT NULL;
DELETE FROM types WHERE organization_id IS NOT NULL;

-- Dropping the column drops its index and the CHECK that names it.
ALTER TABLE team_statuses
    DROP COLUMN organization_id,
    ALTER COLUMN team_id SET NOT NULL;

DROP INDEX idx_types_global_unique;
ALTER TABLE types DROP COLUMN organization_id;
CREATE UNIQUE INDEX idx_types_global_unique ON types (resource_type, slug) WHERE team_id IS NULL;

COMMENT ON TABLE team_statuses IS
    'A team''s custom resource statuses (epic #1263). System statuses are not stored here: they are defined in Go (internal/models/status.go).';
COMMENT ON COLUMN team_statuses.team_id IS NULL;
COMMENT ON TABLE types IS
    'Resource-type-agnostic, team-customizable category taxonomy keyed by (resource_type, slug); global system rows have team_id NULL';
COMMENT ON COLUMN types.team_id IS
    'Owning team; NULL for global system defaults visible to all teams';

-- ===========================================================================
-- 033_organization_model_providers
-- ===========================================================================

DROP INDEX IF EXISTS idx_model_providers_organization_default;

-- A provider of an organization has no place in the older schema. AI summary
-- settings that name one fall back to the team's default (ON DELETE SET NULL).
DELETE FROM model_providers WHERE team_id IS NULL;

ALTER TABLE model_providers
    DROP CONSTRAINT IF EXISTS unique_organization_model_provider_name,
    DROP CONSTRAINT IF EXISTS model_providers_one_owner,
    DROP COLUMN IF EXISTS organization_id,
    ALTER COLUMN team_id SET NOT NULL;

COMMENT ON COLUMN model_providers.team_id IS NULL;

-- ===========================================================================
-- 030_organization_team_overrides
-- ===========================================================================

ALTER TABLE organizations
    DROP CONSTRAINT IF EXISTS organizations_allow_team_overrides_object;

-- Back to what migration 025 left: nothing recorded.
UPDATE organizations SET allow_team_overrides = '{}'::jsonb WHERE is_default;

COMMENT ON COLUMN organizations.allow_team_overrides IS
    'Which organization-owned settings a team may override, by setting name. Empty: nothing recorded.';
