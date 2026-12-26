-- Suspending and deleting an organization (#1780, epic #1729).
--
-- purge_after is set while a deletion is scheduled: from that time on, the
-- organization is deleted with everything in it. Only a suspended organization
-- can be scheduled. The default organization is always active: accounts are
-- created in it, and the instance's root admins live there.

ALTER TABLE organizations
    ADD COLUMN purge_after timestamptz,
    ADD CONSTRAINT organizations_purge_requires_suspension
        CHECK (purge_after IS NULL OR status = 'suspended'),
    ADD CONSTRAINT organizations_default_is_active
        CHECK (NOT is_default OR status = 'active');

COMMENT ON COLUMN organizations.purge_after IS
    'When the organization is deleted for good; NULL when no deletion is scheduled.';
