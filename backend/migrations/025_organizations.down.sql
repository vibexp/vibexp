-- Reverts 025_organizations. Teams, team members and users keep every row and
-- column they had before; the organization rows, memberships and roles are lost.

ALTER TABLE team_members
    DROP CONSTRAINT IF EXISTS team_members_organization_member_fkey,
    DROP CONSTRAINT IF EXISTS team_members_team_organization_fkey,
    DROP COLUMN IF EXISTS organization_id;

ALTER TABLE teams
    DROP CONSTRAINT IF EXISTS teams_id_organization_unique,
    DROP CONSTRAINT IF EXISTS teams_organization_id_fkey,
    DROP COLUMN IF EXISTS organization_id;

DROP TABLE IF EXISTS organization_members;
DROP TABLE IF EXISTS organizations;
