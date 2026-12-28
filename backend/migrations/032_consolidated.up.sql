-- Consolidates the migrations added since v0.24.0 (032 to 035, epic #1729).
-- Every statement below is verbatim; only this lock step is new.
--
-- The whole file is one transaction. A server that is still running takes its
-- locks in another order, so this takes every table that any part changes at
-- once. An attempt gives up before Postgres looks for a deadlock (after a
-- second), releases what it has and tries again; every fifth waits longer,
-- because only then does Postgres cancel an autovacuum that is in the way.
DO $$
DECLARE
    old_timeout text := current_setting('lock_timeout');
    give_up_at timestamptz := clock_timestamp() + interval '5 minutes';
    attempt integer := 0;
BEGIN
    LOOP
        attempt := attempt + 1;
        PERFORM set_config('lock_timeout', CASE WHEN attempt % 5 = 0 THEN '1500ms' ELSE '300ms' END, true);
        BEGIN
            LOCK TABLE users, organizations, organization_members, organization_invitations, blueprints
                IN ACCESS EXCLUSIVE MODE;
            EXIT;
        EXCEPTION WHEN lock_not_available OR deadlock_detected THEN
            IF clock_timestamp() > give_up_at THEN
                RAISE EXCEPTION 'migration 032 could not lock its tables within 5 minutes: another transaction keeps using them'
                    USING ERRCODE = 'lock_not_available';
            END IF;
            PERFORM pg_sleep(0.1);
        END;
    END LOOP;
    PERFORM set_config('lock_timeout', old_timeout, true);
END $$;

-- ===== 032_blueprint_source_repo_id =====

-- GitHub's id of the repository a blueprint was imported from (#1962). The
-- address in source_repo can be taken over by another repository, the id cannot.
-- NULL until the next import of the blueprint, which then sets it.
ALTER TABLE blueprints ADD COLUMN source_repo_id bigint;

COMMENT ON COLUMN blueprints.source_repo_id IS
    'GitHub repository id of source_repo. NULL when not imported, or last imported before #1962.';

-- ===== 033_last_organization =====

-- The default team belongs to the membership, one per organization, and a user
-- only remembers the organization they were last in (#1781). Replaces
-- users.default_team_id with users.last_organization_id.

-- Both columns were written together, but only the user's was read, so it wins.
-- A removed membership keeps its frozen private workspace.
UPDATE organization_members om SET default_team_id = t.id
FROM users u
JOIN teams t ON t.id = u.default_team_id
WHERE om.user_id = u.id AND om.organization_id = t.organization_id AND om.removed_at IS NULL
  AND om.default_team_id IS DISTINCT FROM t.id;

UPDATE organization_members om SET default_team_id = t.id
FROM teams t
WHERE om.default_team_id IS NULL AND om.removed_at IS NULL
  AND t.organization_id = om.organization_id AND t.owner_id = om.user_id AND t.is_personal;

ALTER TABLE users ADD COLUMN last_organization_id uuid REFERENCES organizations (id) ON DELETE SET NULL;

UPDATE users u SET last_organization_id = COALESCE(
    (SELECT om.organization_id
     FROM teams t
     JOIN organization_members om ON om.organization_id = t.organization_id AND om.user_id = u.id
     WHERE t.id = u.default_team_id AND om.removed_at IS NULL),
    (SELECT om.organization_id
     FROM organization_members om
     JOIN organizations o ON o.id = om.organization_id
     WHERE om.user_id = u.id AND om.removed_at IS NULL
     ORDER BY o.is_default DESC, o.name, o.id
     LIMIT 1));

CREATE INDEX idx_users_last_organization_id ON users (last_organization_id);

COMMENT ON COLUMN users.last_organization_id IS
    'The organization the user was last in, where signing in takes them. May name one they have left since: readers check the membership.';

ALTER TABLE users DROP COLUMN default_team_id;

-- ===== 034_organization_owner_invitations =====

-- An instance admin names the first owner of a new organization by email (#1779),
-- so an invitation can now give the owner role. Only that path creates one; the
-- organization's own invitations still offer admin and member.
ALTER TABLE organization_invitations
    DROP CONSTRAINT organization_invitations_role_check,
    ADD CONSTRAINT organization_invitations_role_check CHECK (role IN ('owner', 'admin', 'member'));

-- ===== 035_organization_deletion =====

-- Suspending and deleting an organization (#1780, epic #1729).
--
-- purge_after is set while a deletion is scheduled: from that time on, the
-- organization is deleted with everything in it. Only a suspended organization
-- can be scheduled. The default organization is always active: accounts are
-- created in it, and the instance's root admins live there.

ALTER TABLE organizations
    ADD COLUMN purge_after timestamptz,
    ADD CONSTRAINT organizations_purge_requires_suspension
        CHECK (purge_after IS NULL OR status = 'suspended'),
    ADD CONSTRAINT organizations_default_is_active
        CHECK (NOT is_default OR status = 'active');

COMMENT ON COLUMN organizations.purge_after IS
    'When the organization is deleted for good; NULL when no deletion is scheduled.';
