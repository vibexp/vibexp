-- Consolidated post-v0.18.0 migration.
--
-- Squashes the migrations that accumulated after the v0.18.0 release into a
-- single step, applied on top of 023, mirroring the
-- 002/006/011/013/016/019/022/023 consolidations (#76, #399, #710, #839, #976,
-- #1368, #1499, #1576). Merged here (in original order):
--   * 024_oidc_provider_role_mapping       (issue #1643, epic #1640)
--   * 025_instance_provider_admins         (issue #1644, epic #1640)
--   * 026_sessions                         (issue #1646, epic #1640)
--   * 027_provider_batch_size_and_timeout  (issue #1665)
--
-- Each block below is the original migration verbatim. Nothing needed to be
-- reconciled across the blocks, and none uses CONCURRENTLY, so all of them run
-- in the one transaction golang-migrate gives a file. Where a block's own
-- comments cite one of the names above, read it as the block of that name in
-- this file. No deployed instance has applied any of them (none shipped in a
-- release), so renumbering is safe.

-- ===========================================================================
-- 024_oidc_provider_role_mapping
-- ===========================================================================

-- OIDC provider role mapping settings (#1643, epic #1640).
--
-- Two optional settings on a sign-in provider: roles_claim names the ID token
-- claim that carries the user's roles or groups (a dotted path such as
-- realm_access.roles), and admin_values lists the claim values that make a
-- user an instance admin. A NULL roles_claim (and no values) means the mapping
-- is off, which is what every existing provider reads back as.
--
-- Storage only: nothing evaluates the mapping yet (#1644), so sign-in
-- behaviour is unchanged. The checks mirror services.validateInstanceAuthRoleMapping
-- (internal/services/instance_auth_settings_validation.go);
-- change both together.

ALTER TABLE instance_auth_providers
    ADD COLUMN roles_claim  text,
    ADD COLUMN admin_values text[] NOT NULL DEFAULT '{}';

-- google and github have fixed claims, so only an oidc provider may map roles.
ALTER TABLE instance_auth_providers
    ADD CONSTRAINT instance_auth_providers_role_mapping_oidc_only CHECK (
        type = 'oidc' OR (roles_claim IS NULL AND cardinality(admin_values) = 0));

-- A claim without admin values (or values without a claim) maps nobody, so
-- the two are set together or not at all.
ALTER TABLE instance_auth_providers
    ADD CONSTRAINT instance_auth_providers_role_mapping_complete CHECK (
        (roles_claim IS NULL) = (cardinality(admin_values) = 0));

COMMENT ON COLUMN instance_auth_providers.roles_claim IS
    'ID token claim carrying the user''s roles or groups, as a dotted path (groups, realm_access.roles). NULL turns the role mapping off. oidc only.';
COMMENT ON COLUMN instance_auth_providers.admin_values IS
    'Claim values that make a user an instance admin, compared exactly (case-sensitive). Empty exactly when roles_claim is NULL. oidc only.';

-- ===========================================================================
-- 025_instance_provider_admins
-- ===========================================================================

-- Provider-sourced instance admins (#1644, epic #1640).
--
-- A third source of instance admin, beside the root admins in config.yaml's
-- auth.instance_admins and the grants in instance_admins: a row here says the
-- user's last sign-in through the provider carried a claim value listed in the
-- provider's admin_values (024_oidc_provider_role_mapping). Only the role
-- mapping writes and deletes these rows: the sign-in that evaluates it, and a
-- settings save that clears the mapping or deletes the provider. A row of a
-- disabled provider is kept but grants nothing.

CREATE TABLE instance_provider_admins (
    user_id       uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    provider_id   uuid NOT NULL REFERENCES instance_auth_providers (id) ON DELETE CASCADE,
    -- The admin_values entry the claim matched at the last evaluation.
    matched_value text NOT NULL,
    evaluated_at  timestamptz NOT NULL DEFAULT CURRENT_TIMESTAMP,
    PRIMARY KEY (user_id, provider_id)
);

CREATE INDEX idx_instance_provider_admins_provider_id ON instance_provider_admins (provider_id);

COMMENT ON TABLE instance_provider_admins IS
    'Instance admins sourced from a sign-in provider''s role mapping. Written and deleted only by the mapping (sign-in, clearing the mapping, deleting the provider); never by a manual grant or revoke. Deleting the user or the provider removes the row.';

-- ===========================================================================
-- 026_sessions
-- ===========================================================================

-- Server-side cookie sessions (#1646, epic #1640).
--
-- Every vx_session cookie now names a row here, and the identity-provider
-- access and refresh tokens live in the row (encrypted with
-- security.encryption_key) instead of in the cookie. The cookie carries an
-- opaque random session id; the table stores only its SHA-256, so reading the
-- table yields no usable session id. Signing out deletes the row, which ends
-- that one session for every copy of its cookie.
--
-- expires_at is the session's lifetime, the same one the cookie's Max-Age
-- gives it: a sliding session's expiry, or a day from the last write for a
-- session kept alive by a refresh token. Rows past it no longer authenticate
-- and are deleted by an hourly sweep (internal/server/session_sweep.go).

CREATE TABLE sessions (
    id_hash           bytea       PRIMARY KEY,
    user_id           uuid        NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    provider          text,
    auth_method       text        NOT NULL,
    authenticated_at  timestamptz,
    access_token_enc  text,
    refresh_token_enc text,
    access_expires_at timestamptz NOT NULL,
    last_refreshed_at timestamptz,
    created_at        timestamptz NOT NULL DEFAULT now(),
    expires_at        timestamptz NOT NULL,
    CONSTRAINT sessions_id_hash_sha256 CHECK (octet_length(id_hash) = 32)
);

CREATE INDEX sessions_expires_at_idx ON sessions (expires_at);
CREATE INDEX sessions_user_id_idx ON sessions (user_id);

COMMENT ON TABLE sessions IS
    'Server-side state of vx_session cookie sessions: the encrypted identity-provider tokens. Keyed by the SHA-256 of the id the cookie carries.';
COMMENT ON COLUMN sessions.access_token_enc IS
    'Identity-provider access token, encrypted with security.encryption_key. NULL when the session has none.';
COMMENT ON COLUMN sessions.refresh_token_enc IS
    'Identity-provider refresh token, encrypted with security.encryption_key. NULL for a sliding session.';
COMMENT ON COLUMN sessions.access_expires_at IS
    'Expiry of the access token, or of the session itself for a sliding session.';
COMMENT ON COLUMN sessions.expires_at IS
    'When the session stops authenticating; the sweep deletes rows past it.';

-- ===========================================================================
-- 027_provider_batch_size_and_timeout
-- ===========================================================================

-- Issue #1665: per-provider embedding request batch size and timeout.
--
-- Both were hardcoded (32 chunks per /embeddings request, 30 s per request),
-- which a CPU-only self-hosted backend can exceed on a full batch. The defaults
-- are those hardcoded values, so every existing provider behaves exactly as it
-- did. The batch size cap of 32 matches text-embeddings-inference's default
-- --max-client-batch-size (#756): the setting only lowers the batch.
ALTER TABLE public.embedding_providers
    ADD COLUMN batch_size integer NOT NULL DEFAULT 32
        CONSTRAINT embedding_providers_batch_size_range CHECK (batch_size BETWEEN 1 AND 32),
    ADD COLUMN request_timeout_seconds integer NOT NULL DEFAULT 30
        CONSTRAINT embedding_providers_request_timeout_seconds_range
            CHECK (request_timeout_seconds BETWEEN 5 AND 300);
