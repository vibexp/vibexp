-- Every grant reaches all of its user's teams again.
ALTER TABLE oauth_authorization_codes DROP COLUMN organization_id;
ALTER TABLE oauth_access_tokens DROP COLUMN organization_id;
ALTER TABLE oauth_refresh_tokens DROP COLUMN organization_id;
ALTER TABLE oauth_pkce_sessions DROP COLUMN organization_id;
