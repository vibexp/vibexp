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
