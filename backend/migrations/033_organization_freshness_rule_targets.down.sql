DROP INDEX IF EXISTS idx_organization_freshness_rules_project;
DROP INDEX IF EXISTS idx_organization_freshness_rules_team;

ALTER TABLE organization_freshness_rules
    DROP CONSTRAINT IF EXISTS fk_organization_freshness_rules_project_team,
    DROP CONSTRAINT IF EXISTS fk_organization_freshness_rules_team_org,
    DROP CONSTRAINT IF EXISTS organization_freshness_rules_project_requires_team,
    DROP COLUMN IF EXISTS project_id,
    DROP COLUMN IF EXISTS team_id;
