-- Consolidated post-v0.18.0 migration -- down.
--
-- Reverses the blocks in the opposite order from the up migration (027 first,
-- 024 last), each block's own down verbatim.

-- ===========================================================================
-- 027_provider_batch_size_and_timeout
-- ===========================================================================

-- Revert issue #1665 per-provider embedding request batch size and timeout.
ALTER TABLE public.embedding_providers
    DROP COLUMN IF EXISTS request_timeout_seconds,
    DROP COLUMN IF EXISTS batch_size;

-- ===========================================================================
-- 026_sessions
-- ===========================================================================

-- Reverts 026_sessions.up.sql. Every session minted after the upgrade carries
-- only a session id, so after this every such session signs in again.
DROP TABLE IF EXISTS sessions;

-- ===========================================================================
-- 025_instance_provider_admins
-- ===========================================================================

-- Reverts 025_instance_provider_admins: provider-sourced admins lose their
-- admin status; root admins and manual grants are untouched.
DROP TABLE IF EXISTS instance_provider_admins;

-- ===========================================================================
-- 024_oidc_provider_role_mapping
-- ===========================================================================

-- Reverts 024_oidc_provider_role_mapping: drops the role mapping settings.
-- Any stored mapping is lost.
ALTER TABLE instance_auth_providers
    DROP CONSTRAINT IF EXISTS instance_auth_providers_role_mapping_complete,
    DROP CONSTRAINT IF EXISTS instance_auth_providers_role_mapping_oidc_only,
    DROP COLUMN IF EXISTS admin_values,
    DROP COLUMN IF EXISTS roles_claim;
