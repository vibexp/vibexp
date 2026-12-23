-- Consolidated post-v0.21.0 migration -- down.
--
-- Reverses the blocks in the opposite order from the up migration (031 first,
-- 029 last), each block's own down verbatim.

-- ===========================================================================
-- 031_user_status_deleted
-- ===========================================================================

-- A retired account becomes a suspended one, which the old check allows and
-- which is still refused at every authentication entry point.
UPDATE users SET status = 'suspended' WHERE status = 'deleted';
ALTER TABLE users DROP CONSTRAINT IF EXISTS users_status_check;
ALTER TABLE users
    ADD CONSTRAINT users_status_check CHECK (status IN ('active', 'suspended'));

-- ===========================================================================
-- 030_convert_team_invitations
-- ===========================================================================

-- Moves the converted invitations that are still pending back to
-- team_invitations (#1742). One that was accepted, rejected or revoked as an
-- organization invitation since stays an organization invitation, and its team
-- row stays revoked.
UPDATE team_invitations ti SET status = 'pending', updated_at = now()
FROM organization_invitations oi
WHERE oi.id = ti.id AND oi.status = 'pending' AND ti.status = 'revoked';

DELETE FROM organization_invitations oi
USING team_invitations ti
WHERE oi.id = ti.id AND oi.status = 'pending';

-- ===========================================================================
-- 029_organization_invitations
-- ===========================================================================

DROP TABLE IF EXISTS organization_invitations;
