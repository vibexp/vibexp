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
