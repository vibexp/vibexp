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
