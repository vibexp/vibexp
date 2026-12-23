-- Pending team invitations become organization invitations (#1742, epic #1726).
--
-- Each pending invitation to a shared team is copied into
-- organization_invitations with the same id, token, inviter and expiry, the
-- organization role 'member' and the team (with the invited team role) as its
-- single assignment, so a link sent before the upgrade keeps working: the
-- invitation endpoints look the token up among organization invitations first.
-- The team row is then marked 'revoked', which keeps the old token unusable on
-- the team path and lets the down migration put back exactly what it moved.
--
-- Accepted, rejected and revoked team invitations stay where they are, and so
-- do invitations to private workspaces, which could never be accepted.
INSERT INTO organization_invitations
    (id, organization_id, inviter_id, invitee_email, role, team_assignments, token, status,
     expires_at, created_at, updated_at)
SELECT ti.id, t.organization_id, ti.inviter_id, lower(ti.invitee_email), 'member',
       jsonb_build_array(jsonb_build_object('team_id', ti.team_id, 'role', ti.role)),
       ti.token, 'pending', ti.expires_at, ti.created_at, now()
FROM team_invitations ti
JOIN teams t ON t.id = ti.team_id
WHERE ti.status = 'pending' AND NOT t.is_personal;

UPDATE team_invitations ti SET status = 'revoked', updated_at = now()
FROM organization_invitations oi
WHERE oi.id = ti.id AND ti.status = 'pending';
