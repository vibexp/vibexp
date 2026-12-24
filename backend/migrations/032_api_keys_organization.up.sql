-- API keys are bound to one organization (#1768, epic #1728).
--
-- A key used to reach every team its owner is in. From here on it reaches only
-- teams of its own organization. Existing keys belong to the default
-- organization, the only one there is, so they keep reaching what they did.

ALTER TABLE api_keys ADD COLUMN organization_id uuid;
UPDATE api_keys SET organization_id = (SELECT id FROM organizations WHERE is_default);
ALTER TABLE api_keys
    ALTER COLUMN organization_id SET NOT NULL,
    ADD CONSTRAINT api_keys_organization_id_fkey
        FOREIGN KEY (organization_id) REFERENCES organizations (id) ON DELETE CASCADE;

-- Removing a member deletes their keys for one organization.
CREATE INDEX idx_api_keys_organization_user ON api_keys (organization_id, user_id);
