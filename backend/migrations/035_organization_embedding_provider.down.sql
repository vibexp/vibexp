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
