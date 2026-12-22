-- The organization on audit events (#1737, epic #1725).
--
-- NULL means an instance-level event: sign-ins, instance settings and admin
-- actions that concern no team. Plain text with no foreign key, like every
-- other id in this table: a row must outlive what it names.
ALTER TABLE audit_events ADD COLUMN organization_id text;

-- Every team so far belonged to the one organization migration 025 created, so
-- events of teams that have since been deleted can be attributed as well.
UPDATE audit_events
SET organization_id = (SELECT id::text FROM organizations WHERE is_default)
WHERE team_id IS NOT NULL;

CREATE INDEX idx_audit_events_organization_created ON audit_events (organization_id, created_at DESC);
