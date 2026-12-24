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
