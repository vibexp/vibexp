-- Organization GitHub App (#1759, epic #1727): an organization can own one
-- GitHub App and one installation of it, which its teams use when they have no
-- App of their own.
--
-- Both tables get a second kind of owner instead of a copy per owner kind, so
-- that unique_github_app_id and the webhook token index keep covering the whole
-- instance: a GitHub App has exactly one webhook URL, whoever owns it here.

ALTER TABLE github_app_configs
    ALTER COLUMN team_id DROP NOT NULL,
    ADD COLUMN organization_id uuid REFERENCES organizations (id) ON DELETE CASCADE,
    ADD CONSTRAINT unique_organization_github_app UNIQUE (organization_id),
    ADD CONSTRAINT github_app_configs_one_owner CHECK (num_nonnulls(team_id, organization_id) = 1);

ALTER TABLE github_installations
    ALTER COLUMN team_id DROP NOT NULL,
    ADD COLUMN organization_id uuid REFERENCES organizations (id) ON DELETE CASCADE,
    ADD CONSTRAINT unique_organization_installation UNIQUE (organization_id),
    ADD CONSTRAINT github_installations_one_owner CHECK (num_nonnulls(team_id, organization_id) = 1);

COMMENT ON TABLE github_app_configs IS
    'GitHub App credentials of a team or of an organization: exactly one of team_id and organization_id is set.';
COMMENT ON COLUMN github_app_configs.user_id IS
    'Who registered a team''s App. NULL for an organization''s App; the audit log has the actor.';
COMMENT ON COLUMN github_installations.organization_id IS
    'Set for the installation of an organization''s App. It has the same owner as the App in app_config_id.';
