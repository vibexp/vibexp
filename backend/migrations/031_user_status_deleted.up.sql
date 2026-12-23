-- An account can be retired (#1748, epic #1726).
--
-- An account that has had no organization membership for 30 days is anonymised
-- by the account purge rather than deleted, because the content it wrote in
-- shared teams references users(id) ON DELETE CASCADE and must stay. A retired
-- account keeps its row, as "Deleted user", with the status 'deleted': it is
-- refused at every authentication entry point, like a suspended one.
ALTER TABLE users DROP CONSTRAINT IF EXISTS users_status_check;
ALTER TABLE users
    ADD CONSTRAINT users_status_check CHECK (status IN ('active', 'suspended', 'deleted'));
