-- Team shares: intra-organization read-only sharing (#1705, epic #1703).
--
-- A team can be shared read-only with all teams in its organization
-- (target_team_id IS NULL) or with selected teams in the same organization
-- (one row per target_team_id). Composite foreign keys referencing
-- teams(id, organization_id) make cross-organization shares impossible at the
-- database level and clean up share rows automatically whenever a source team,
-- target team, or organization is deleted.

CREATE TABLE team_shares (
    id              uuid        PRIMARY KEY DEFAULT gen_random_uuid(),
    organization_id uuid        NOT NULL,
    source_team_id  uuid        NOT NULL,
    target_team_id  uuid,
    created_by      uuid        REFERENCES users (id) ON DELETE SET NULL,
    created_at      timestamptz NOT NULL DEFAULT CURRENT_TIMESTAMP,
    CONSTRAINT fk_team_shares_source_team_org
        FOREIGN KEY (source_team_id, organization_id) REFERENCES teams (id, organization_id) ON DELETE CASCADE,
    CONSTRAINT fk_team_shares_target_team_org
        FOREIGN KEY (target_team_id, organization_id) REFERENCES teams (id, organization_id) ON DELETE CASCADE,
    CONSTRAINT team_shares_no_self_target
        CHECK (target_team_id IS NULL OR target_team_id <> source_team_id)
);

CREATE UNIQUE INDEX idx_team_shares_source_target
    ON team_shares (source_team_id, target_team_id)
    WHERE target_team_id IS NOT NULL;

CREATE UNIQUE INDEX idx_team_shares_source_all
    ON team_shares (source_team_id)
    WHERE target_team_id IS NULL;

CREATE INDEX idx_team_shares_organization_id
    ON team_shares (organization_id);

CREATE INDEX idx_team_shares_target_team_id
    ON team_shares (target_team_id)
    WHERE target_team_id IS NOT NULL;

COMMENT ON TABLE team_shares IS
    'Intra-organization read-only team shares. target_team_id IS NULL means shared with all teams in organization_id.';
COMMENT ON COLUMN team_shares.target_team_id IS
    'Receiving team within organization_id, or NULL when shared with every team in the organization.';
