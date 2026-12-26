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
