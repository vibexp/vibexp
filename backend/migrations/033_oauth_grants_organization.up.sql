-- OAuth grants are bound to one organization (#1769, epic #1728).
--
-- Like an API key (032), an MCP connection reaches only teams of the
-- organization it was approved for. Existing grants belong to the default
-- organization, so a connection made before the upgrade keeps working.

ALTER TABLE oauth_authorization_codes ADD COLUMN organization_id uuid;
UPDATE oauth_authorization_codes SET organization_id = (SELECT id FROM organizations WHERE is_default);
ALTER TABLE oauth_authorization_codes
    ALTER COLUMN organization_id SET NOT NULL,
    ADD CONSTRAINT oauth_authorization_codes_organization_id_fkey
        FOREIGN KEY (organization_id) REFERENCES organizations (id) ON DELETE CASCADE;

ALTER TABLE oauth_access_tokens ADD COLUMN organization_id uuid;
UPDATE oauth_access_tokens SET organization_id = (SELECT id FROM organizations WHERE is_default);
ALTER TABLE oauth_access_tokens
    ALTER COLUMN organization_id SET NOT NULL,
    ADD CONSTRAINT oauth_access_tokens_organization_id_fkey
        FOREIGN KEY (organization_id) REFERENCES organizations (id) ON DELETE CASCADE;

ALTER TABLE oauth_refresh_tokens ADD COLUMN organization_id uuid;
UPDATE oauth_refresh_tokens SET organization_id = (SELECT id FROM organizations WHERE is_default);
ALTER TABLE oauth_refresh_tokens
    ALTER COLUMN organization_id SET NOT NULL,
    ADD CONSTRAINT oauth_refresh_tokens_organization_id_fkey
        FOREIGN KEY (organization_id) REFERENCES organizations (id) ON DELETE CASCADE;

ALTER TABLE oauth_pkce_sessions ADD COLUMN organization_id uuid;
UPDATE oauth_pkce_sessions SET organization_id = (SELECT id FROM organizations WHERE is_default);
ALTER TABLE oauth_pkce_sessions
    ALTER COLUMN organization_id SET NOT NULL,
    ADD CONSTRAINT oauth_pkce_sessions_organization_id_fkey
        FOREIGN KEY (organization_id) REFERENCES organizations (id) ON DELETE CASCADE;

-- Removing a member deletes their grants for one organization.
CREATE INDEX idx_oauth_authorization_codes_organization_subject ON oauth_authorization_codes (organization_id, subject);
CREATE INDEX idx_oauth_access_tokens_organization_subject ON oauth_access_tokens (organization_id, subject);
CREATE INDEX idx_oauth_refresh_tokens_organization_subject ON oauth_refresh_tokens (organization_id, subject);
CREATE INDEX idx_oauth_pkce_sessions_organization_subject ON oauth_pkce_sessions (organization_id, subject);
