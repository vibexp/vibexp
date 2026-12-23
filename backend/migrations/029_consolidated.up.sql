-- Consolidated post-v0.21.0 migration.
--
-- Squashes the migrations that accumulated after the v0.21.0 release into a
-- single step, applied on top of 028, mirroring the
-- 002/006/011/013/016/019/022/023/024 consolidations (#76, #399, #710, #839,
-- #976, #1368, #1499, #1576, #1687). Merged here for #1827 (in original order):
--   * 029_organization_invitations   (issue #1740, epic #1726)
--   * 030_convert_team_invitations   (issue #1742, epic #1726)
--   * 031_user_status_deleted        (issue #1748, epic #1726)
--
-- Each block below is the original migration verbatim. Nothing needed to be
-- reconciled across the blocks, and none uses CONCURRENTLY, so all of them run
-- in the one transaction golang-migrate gives a file. Where a block's own
-- comments cite one of the names above, read it as the block of that name in
-- this file. No deployed instance has applied any of them (none shipped in a
-- release), so renumbering is safe.

-- ===========================================================================
-- 029_organization_invitations
-- ===========================================================================

-- Organization invitations (#1740, epic #1726): an invitation by email to join
-- an organization with a role and, optionally, a place in some of its teams.
--
-- There is deliberately no unique index on (organization_id, invitee_email) for
-- pending rows: converted team invitations (#1742) keep their own tokens, so one
-- person may have several. The repository prevents duplicates when inviting.
CREATE TABLE organization_invitations (
    id               uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    organization_id  uuid NOT NULL REFERENCES organizations (id) ON DELETE CASCADE,
    inviter_id       uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    invitee_email    varchar(255) NOT NULL,
    role             varchar(20) NOT NULL,
    team_assignments jsonb NOT NULL DEFAULT '[]'::jsonb,
    token            varchar(255) NOT NULL,
    status           varchar(20) NOT NULL DEFAULT 'pending',
    expires_at       timestamptz NOT NULL,
    created_at       timestamptz NOT NULL DEFAULT now(),
    updated_at       timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT organization_invitations_token_key UNIQUE (token),
    CONSTRAINT organization_invitations_invitee_email_lowercase CHECK (invitee_email = lower(invitee_email)),
    CONSTRAINT organization_invitations_role_check CHECK (role IN ('admin', 'member')),
    CONSTRAINT organization_invitations_status_check
        CHECK (status IN ('pending', 'accepted', 'rejected', 'revoked')),
    CONSTRAINT organization_invitations_team_assignments_array CHECK (jsonb_typeof(team_assignments) = 'array')
);

CREATE INDEX idx_organization_invitations_organization_created
    ON organization_invitations (organization_id, created_at DESC);
CREATE INDEX idx_organization_invitations_invitee_email ON organization_invitations (invitee_email);

COMMENT ON COLUMN organization_invitations.team_assignments IS
    'Teams the invitee joins on acceptance: [{"team_id": uuid, "role": "admin"|"member"}].';

-- ===========================================================================
-- 030_convert_team_invitations
-- ===========================================================================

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

-- ===========================================================================
-- 031_user_status_deleted
-- ===========================================================================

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
