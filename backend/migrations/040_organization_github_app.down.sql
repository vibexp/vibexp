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
