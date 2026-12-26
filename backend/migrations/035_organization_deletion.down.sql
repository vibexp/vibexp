-- Forgets scheduled deletions. The organizations stay suspended.
ALTER TABLE organizations
    DROP CONSTRAINT organizations_default_is_active,
    DROP CONSTRAINT organizations_purge_requires_suspension,
    DROP COLUMN purge_after;
