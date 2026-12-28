-- Undoes 032_consolidated: every down migration verbatim, newest first, after one
-- lock step like the one of the up migration. teams gets a foreign key back.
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
            LOCK TABLE teams IN SHARE ROW EXCLUSIVE MODE;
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

-- ===== 035_organization_deletion =====

-- Forgets scheduled deletions. The organizations stay suspended.
ALTER TABLE organizations
    DROP CONSTRAINT organizations_default_is_active,
    DROP CONSTRAINT organizations_purge_requires_suspension,
    DROP COLUMN purge_after;

-- ===== 034_organization_owner_invitations =====

-- The narrower check cannot hold owner invitations, in any state, so they are
-- deleted. Memberships that came from accepted ones stay.
DELETE FROM organization_invitations WHERE role = 'owner';

ALTER TABLE organization_invitations
    DROP CONSTRAINT organization_invitations_role_check,
    ADD CONSTRAINT organization_invitations_role_check CHECK (role IN ('admin', 'member'));

-- ===== 033_last_organization =====

-- Reverts 033_last_organization. A user gets the default team of the membership
-- in their last organization, else that of another one.

ALTER TABLE users ADD COLUMN default_team_id uuid;

UPDATE users u SET default_team_id = (
    SELECT om.default_team_id
    FROM organization_members om
    JOIN organizations o ON o.id = om.organization_id
    WHERE om.user_id = u.id AND om.default_team_id IS NOT NULL
    ORDER BY (om.organization_id = u.last_organization_id) IS TRUE DESC,
             om.removed_at IS NULL DESC, o.is_default DESC, o.name, o.id
    LIMIT 1);

ALTER TABLE users ADD CONSTRAINT users_default_team_id_fkey
    FOREIGN KEY (default_team_id) REFERENCES teams (id) ON DELETE SET NULL;
CREATE INDEX idx_users_default_team_id ON users USING btree (default_team_id);

ALTER TABLE users DROP COLUMN last_organization_id;

-- ===== 032_blueprint_source_repo_id =====

ALTER TABLE blueprints DROP COLUMN source_repo_id;
