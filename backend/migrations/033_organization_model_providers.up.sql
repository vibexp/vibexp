-- Organization model providers (#1754, epic #1727): a model provider belongs
-- to a team or to an organization, exactly one of the two.
--
-- A foreign key to model_providers proves that a provider exists, not that the
-- caller may use it. Whoever stores a provider id has to check that it belongs
-- to the team or to the team's own organization (#1071).
ALTER TABLE model_providers
    ADD COLUMN organization_id uuid REFERENCES organizations (id) ON DELETE CASCADE,
    ALTER COLUMN team_id DROP NOT NULL,
    ADD CONSTRAINT model_providers_one_owner CHECK (num_nonnulls(team_id, organization_id) = 1),
    ADD CONSTRAINT unique_organization_model_provider_name UNIQUE (organization_id, name);

-- One default per owner: idx_model_providers_team_default keeps covering the
-- teams, and this index the organizations. The unique constraint above already
-- serves lookups by organization.
CREATE UNIQUE INDEX idx_model_providers_organization_default
    ON model_providers (organization_id)
    WHERE is_default;

COMMENT ON COLUMN model_providers.team_id IS
    'Team that owns the provider; NULL when an organization owns it.';
COMMENT ON COLUMN model_providers.organization_id IS
    'Organization that owns the provider; NULL when a team owns it.';
