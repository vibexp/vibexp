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
