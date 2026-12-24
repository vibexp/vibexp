-- Consolidated post-v0.22.0 migration.
--
-- Squashes the migrations that accumulated after the v0.22.0 release into a
-- single step, applied on top of 029, mirroring the
-- 002/006/011/013/016/019/022/023/024/029 consolidations (#76, #399, #710,
-- #839, #976, #1368, #1499, #1576, #1687, #1827). Merged here for #1866 (in
-- original order; 031 and 032 were never used):
--   * 030_organization_team_overrides             (issue #1753, epic #1727)
--   * 033_organization_model_providers            (issue #1754, epic #1727)
--   * 034_organization_statuses_types             (issue #1760, epic #1727)
--   * 035_organization_embedding_provider         (issue #1755, epic #1727)
--   * 036_organization_search_ai_summary_settings (issue #1757, epic #1727)
--   * 037_organization_email_providers            (issue #1758, epic #1727)
--   * 038_embedding_switches                      (issue #1756, epic #1727)
--   * 039_organization_freshness                  (issue #1761, epic #1727)
--   * 040_organization_github_app                 (issue #1759, epic #1727)
--
-- Each block below is the original migration verbatim. Nothing needed to be
-- reconciled across the blocks, and none uses CONCURRENTLY, so all of them run
-- in the one transaction golang-migrate gives a file. Where a block's own
-- comments cite one of the names above, read it as the block of that name in
-- this file. No deployed instance has applied any of them (none shipped in a
-- release), so renumbering is safe.

-- ===========================================================================
-- 030_organization_team_overrides
-- ===========================================================================

-- Team override policy (#1753, epic #1727): per setting group, whether the
-- teams of an organization may override the organization's settings.
--
-- The policy lives in organizations.allow_team_overrides (migration 025) as a
-- JSON object of group -> boolean. A group that is missing is not overridable.

-- The default organization starts with every group overridable, so nothing
-- changes at upgrade: its teams keep the settings they configured themselves.
-- An organization created later keeps the column default '{}', which leaves
-- every group off.
UPDATE organizations
SET allow_team_overrides = jsonb_build_object(
        'model_providers', true,
        'search', true,
        'ai_summary', true,
        'email', true,
        'github', true,
        'freshness', true
    ),
    updated_at = CURRENT_TIMESTAMP
WHERE is_default;

ALTER TABLE organizations
    ADD CONSTRAINT organizations_allow_team_overrides_object
    CHECK (jsonb_typeof(allow_team_overrides) = 'object');

COMMENT ON COLUMN organizations.allow_team_overrides IS
    'Which setting groups a team may override, as an object of group -> boolean. A missing group is not overridable.';

-- ===========================================================================
-- 033_organization_model_providers
-- ===========================================================================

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

-- ===========================================================================
-- 034_organization_statuses_types
-- ===========================================================================

-- Organization statuses and artifact types (#1760, epic #1727).
--
-- A custom status or a custom type belongs to a team or to an organization. An
-- organization's rows are inherited by every one of its teams, which add their
-- own on top. The application refuses a slug that already exists at the other
-- level, under a lock on the organization row, because no unique index can span a
-- team and its organization. The exception is a slug a private workspace already
-- had when the organization took it: both rows stay, and in that workspace its own
-- one applies.

-- ---------------------------------------------------------------------------
-- team_statuses
-- ---------------------------------------------------------------------------

ALTER TABLE team_statuses
    ALTER COLUMN team_id DROP NOT NULL,
    ADD COLUMN organization_id uuid REFERENCES organizations (id) ON DELETE CASCADE,
    ADD CONSTRAINT team_statuses_one_owner CHECK (num_nonnulls(team_id, organization_id) = 1);

-- Also serves the per-organization, per-type list.
CREATE UNIQUE INDEX team_statuses_organization_resource_slug_key
    ON team_statuses (organization_id, resource_type, slug)
    WHERE organization_id IS NOT NULL;

COMMENT ON TABLE team_statuses IS
    'Custom resource statuses of a team (epic #1263) or of an organization, inherited by its teams (#1760). System statuses are not stored here: they are defined in Go (internal/models/status.go).';
COMMENT ON COLUMN team_statuses.team_id IS
    'Owning team; NULL for a status an organization owns. Exactly one of team_id and organization_id is set.';
COMMENT ON COLUMN team_statuses.organization_id IS
    'Owning organization; NULL for a status a team owns.';

-- ---------------------------------------------------------------------------
-- types
-- ---------------------------------------------------------------------------

ALTER TABLE types
    ADD COLUMN organization_id uuid REFERENCES organizations (id) ON DELETE CASCADE,
    ADD CONSTRAINT types_one_owner CHECK (
        num_nonnulls(team_id, organization_id) = CASE WHEN is_system THEN 0 ELSE 1 END
    );

-- The global index covered every row without a team. An organization's row has
-- no team either, so it must be left out, or two organizations could not use
-- the same slug.
DROP INDEX idx_types_global_unique;
CREATE UNIQUE INDEX idx_types_global_unique
    ON types (resource_type, slug)
    WHERE team_id IS NULL AND organization_id IS NULL;

CREATE UNIQUE INDEX idx_types_organization_unique
    ON types (organization_id, resource_type, slug)
    WHERE organization_id IS NOT NULL;

COMMENT ON TABLE types IS
    'Resource-type-agnostic category taxonomy keyed by (resource_type, slug): global system rows, rows an organization owns and rows a team owns.';
COMMENT ON COLUMN types.team_id IS
    'Owning team; NULL for a global system default and for a type an organization owns.';
COMMENT ON COLUMN types.organization_id IS
    'Owning organization, whose teams all inherit the type; NULL for a global system default and for a type a team owns.';

-- ===========================================================================
-- 035_organization_embedding_provider
-- ===========================================================================

-- Organization embedding provider (#1755, epic #1727): a provider belongs to a
-- team or to an organization, and an organization has at most one.
--
-- Team rows are legacy and read-only from here on. A team that has one keeps
-- using it. Any other team uses its organization's provider once it has been
-- switched to it; until then it searches by keyword.

-- Rows without a team are the ones migration 003 could not attribute. Nothing
-- has been able to read or use them since, and they have no owner to keep them for.
DELETE FROM embedding_providers WHERE team_id IS NULL;

ALTER TABLE embedding_providers
    ADD COLUMN organization_id uuid REFERENCES organizations (id) ON DELETE CASCADE,
    ALTER COLUMN user_id DROP NOT NULL,
    ADD CONSTRAINT embedding_providers_one_owner
        CHECK (num_nonnulls(team_id, organization_id) = 1),
    -- user_id cascades when the user is deleted. An organization's provider must
    -- outlive the admin who saved it, so it names no user; the audit log does.
    ADD CONSTRAINT embedding_providers_user_matches_owner
        CHECK ((user_id IS NULL) = (organization_id IS NOT NULL));

CREATE UNIQUE INDEX idx_embedding_providers_organization
    ON embedding_providers (organization_id)
    WHERE organization_id IS NOT NULL;

-- Which provider a team has been switched to. A team that already has content is
-- not switched by a save: nothing of it is embedded with that model yet, so a
-- semantic search would find nothing where the keyword search still does.
ALTER TABLE teams
    ADD COLUMN organization_embedding_provider_id uuid
        REFERENCES embedding_providers (id) ON DELETE SET NULL;

COMMENT ON COLUMN teams.organization_embedding_provider_id IS
    'The organization embedding provider this team has been switched to. NULL: its own legacy provider, or keyword search.';
COMMENT ON COLUMN embedding_providers.organization_id IS
    'Owning organization, at most one provider each. Exactly one of team_id and organization_id is set.';
COMMENT ON COLUMN embedding_providers.team_id IS
    'Owning team of a legacy, read-only provider. While a team has one it is used instead of the organization''s.';
COMMENT ON COLUMN embedding_providers.user_id IS
    'The user who created a team provider. NULL for an organization provider, which must outlive its author.';

-- ===========================================================================
-- 036_organization_search_ai_summary_settings
-- ===========================================================================

-- Organization tier for search tuning and AI summary (#1757, epic #1727).
--
-- Each table holds at most one row per organization, a complete profile that
-- its teams inherit. Columns and CHECKs are those of team_search_settings and
-- team_ai_summary_settings: change the bounds of a pair together. The
-- instance-only fields have no column here either.

CREATE TABLE organization_search_settings (
    organization_id         uuid PRIMARY KEY REFERENCES organizations(id) ON DELETE CASCADE,

    recency_ranking_enabled boolean          NOT NULL,
    rank_weight_relevance   double precision NOT NULL,
    rank_weight_created     double precision NOT NULL,
    rank_weight_updated     double precision NOT NULL,
    rank_half_life_days     double precision NOT NULL,

    created_at              timestamptz NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at              timestamptz NOT NULL DEFAULT CURRENT_TIMESTAMP,
    version                 bigint      NOT NULL DEFAULT 1,

    CONSTRAINT organization_search_settings_weights_nonneg CHECK (
        rank_weight_relevance >= 0 AND rank_weight_created >= 0 AND rank_weight_updated >= 0),
    CONSTRAINT organization_search_settings_weights_nonzero CHECK (
        rank_weight_relevance + rank_weight_created + rank_weight_updated > 0),
    CONSTRAINT organization_search_settings_half_life CHECK (
        rank_half_life_days > 0 AND rank_half_life_days <= 36500)
);

CREATE TABLE organization_ai_summary_settings (
    organization_id   uuid PRIMARY KEY REFERENCES organizations(id) ON DELETE CASCADE,

    enabled           boolean NOT NULL,

    -- A provider of the organization itself; the service checks that, the
    -- foreign key only proves that the provider exists. Deleting the provider
    -- keeps the profile: NULL means "use the default provider".
    model_provider_id uuid REFERENCES model_providers(id) ON DELETE SET NULL,

    top_n             integer NOT NULL CHECK (top_n >= 1 AND top_n <= 10),
    style             character varying(20) NOT NULL
                          CHECK (style IN ('concise', 'balanced', 'detailed')),
    max_output_tokens integer NOT NULL CHECK (max_output_tokens > 0),

    created_at        timestamptz NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at        timestamptz NOT NULL DEFAULT CURRENT_TIMESTAMP,
    version           bigint      NOT NULL DEFAULT 1
);

-- ===========================================================================
-- 037_organization_email_providers
-- ===========================================================================

-- Organization email provider (#1758, epic #1727): the outbound email provider
-- an organization's teams inherit, and the one its own mail goes through.
--
-- No row means that the instance provider applies, as for team_email_providers.
-- Who changed the row is in the audit log. It is not a column here, because a
-- foreign key to users would make a user deletion and a save lock each other's
-- rows.
CREATE TABLE organization_email_providers (
    organization_id uuid PRIMARY KEY REFERENCES organizations (id) ON DELETE CASCADE,
    provider_type character varying(50) NOT NULL,
    settings jsonb DEFAULT '{}'::jsonb NOT NULL,
    secret_encrypted text NOT NULL,
    from_address character varying(320) NOT NULL,
    from_name character varying(255),
    reply_to character varying(320),
    last_success_at timestamp with time zone,
    last_error text,
    last_error_at timestamp with time zone,
    created_at timestamp with time zone DEFAULT CURRENT_TIMESTAMP NOT NULL,
    updated_at timestamp with time zone DEFAULT CURRENT_TIMESTAMP NOT NULL,
    version bigint DEFAULT 1 NOT NULL
);

COMMENT ON TABLE organization_email_providers IS
    'Optional outbound email provider of an organization. Row absent = the instance provider applies.';
COMMENT ON COLUMN organization_email_providers.secret_encrypted IS
    'Base64 AES-256-GCM ciphertext of the provider''s single credential. Never logged, never serialized.';
COMMENT ON COLUMN organization_email_providers.settings IS
    'Non-secret per-type fields, shaped by provider_type like team_email_providers.settings.';

-- ===========================================================================
-- 038_embedding_switches
-- ===========================================================================

-- Moving an organization's teams onto its embedding provider (#1756, epic #1727).
--
-- One row per team that is being, or has been, switched. The team keeps its
-- previous search until the row is done.
CREATE TABLE embedding_switches (
    team_id          uuid PRIMARY KEY REFERENCES teams (id) ON DELETE CASCADE,
    organization_id  uuid NOT NULL REFERENCES organizations (id) ON DELETE CASCADE,
    -- The switches of a deleted provider have nothing left to switch to.
    provider_id      uuid NOT NULL REFERENCES embedding_providers (id) ON DELETE CASCADE,
    model_id         varchar(255) NOT NULL,
    status           text NOT NULL DEFAULT 'pending'
                     CHECK (status IN ('pending', 'running', 'done', 'failed')),
    failure_reason   text,
    embedded_count   integer NOT NULL DEFAULT 0,
    skipped_count    integer NOT NULL DEFAULT 0,
    requested_by     uuid REFERENCES users (id) ON DELETE SET NULL,
    requested_at     timestamptz NOT NULL DEFAULT now(),
    claimed_by       text,
    lease_expires_at timestamptz,
    finished_at      timestamptz,
    CONSTRAINT embedding_switches_reason_when_failed
        CHECK ((failure_reason IS NOT NULL) = (status = 'failed')),
    CONSTRAINT embedding_switches_lease_when_running
        CHECK ((claimed_by IS NOT NULL AND lease_expires_at IS NOT NULL) = (status = 'running'))
);

-- At most one team of an organization is embedded at a time.
CREATE UNIQUE INDEX idx_embedding_switches_one_running
    ON embedding_switches (organization_id) WHERE status = 'running';

CREATE INDEX idx_embedding_switches_outstanding
    ON embedding_switches (requested_at) WHERE status IN ('pending', 'running');

COMMENT ON TABLE embedding_switches IS
    'Progress of moving a team onto its organization''s embedding provider. Claimed under a lease, so a restart resumes it.';
COMMENT ON COLUMN embedding_switches.model_id IS
    'The provider''s model when the switch was requested. A changed model drops the switch.';
COMMENT ON COLUMN embedding_switches.skipped_count IS
    'Items the provider rejected for their content. They are missing from semantic search.';

-- ===========================================================================
-- 039_organization_freshness
-- ===========================================================================

-- Organization tier for freshness (#1761, epic #1727).
--
-- The columns and CHECKs are those of team_freshness_settings and
-- freshness_rules: change the bounds of a pair together. An organization's rule
-- names no project, because projects belong to teams.

CREATE TABLE organization_freshness_settings (
    organization_id       uuid PRIMARY KEY REFERENCES organizations (id) ON DELETE CASCADE,
    interval_seconds      integer     NOT NULL,
    reversibility_enabled boolean     NOT NULL,
    created_at            timestamptz NOT NULL DEFAULT now(),
    updated_at            timestamptz NOT NULL DEFAULT now(),
    version               bigint      NOT NULL DEFAULT 1,

    CONSTRAINT organization_freshness_settings_interval_floor
        CHECK (interval_seconds >= 3600)
);

CREATE TABLE organization_freshness_rules (
    id              uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    organization_id uuid        NOT NULL REFERENCES organizations (id) ON DELETE CASCADE,
    resource_types  text[]      NOT NULL,
    mediums         text[]      NOT NULL DEFAULT '{}',
    threshold_days  integer     NOT NULL,
    enabled         boolean     NOT NULL DEFAULT true,
    created_at      timestamptz NOT NULL DEFAULT now(),
    updated_at      timestamptz NOT NULL DEFAULT now(),

    CONSTRAINT organization_freshness_rules_threshold_positive
        CHECK (threshold_days > 0),
    CONSTRAINT organization_freshness_rules_resource_types_nonempty
        CHECK (cardinality(resource_types) > 0)
);

COMMENT ON TABLE organization_freshness_rules IS
    'Freshness rules a team inherits when it has none of its own, or may not have any.';
COMMENT ON COLUMN organization_freshness_rules.mediums IS
    'Access mediums that count as "accessed" for this rule; an EMPTY array means ANY medium.';

CREATE INDEX idx_organization_freshness_rules_organization
    ON organization_freshness_rules (organization_id);

-- ===========================================================================
-- 040_organization_github_app
-- ===========================================================================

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
