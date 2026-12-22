DROP INDEX IF EXISTS idx_audit_events_organization_created;
ALTER TABLE audit_events DROP COLUMN IF EXISTS organization_id;
