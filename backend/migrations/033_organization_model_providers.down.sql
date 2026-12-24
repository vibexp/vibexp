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
