-- Dropping the column drops its index and foreign key with it.
ALTER TABLE activities DROP COLUMN IF EXISTS organization_id;
