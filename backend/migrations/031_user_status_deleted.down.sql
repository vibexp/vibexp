-- A retired account becomes a suspended one, which the old check allows and
-- which is still refused at every authentication entry point.
UPDATE users SET status = 'suspended' WHERE status = 'deleted';
ALTER TABLE users DROP CONSTRAINT IF EXISTS users_status_check;
ALTER TABLE users
    ADD CONSTRAINT users_status_check CHECK (status IN ('active', 'suspended'));
