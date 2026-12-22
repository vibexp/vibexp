-- First owners of the default organization (#1731, epic #1725).
--
-- Root instance admins are listed in config.yaml, which SQL cannot read, so the
-- server makes the instance admins owners: at boot, and for a root admin
-- without an account yet, when that account appears. The marker is what makes
-- it happen once per member: an owner who is demoted later keeps it and is
-- never promoted again.
ALTER TABLE organization_members ADD COLUMN owner_assigned_at timestamptz;

COMMENT ON COLUMN organization_members.owner_assigned_at IS
    'When the server made this member an owner because they are an instance admin; NULL if it never did. It never does so twice.';
