ALTER TABLE organizations
    DROP CONSTRAINT IF EXISTS organizations_allow_team_overrides_object;

-- Back to what migration 025 left: nothing recorded.
UPDATE organizations SET allow_team_overrides = '{}'::jsonb WHERE is_default;

COMMENT ON COLUMN organizations.allow_team_overrides IS
    'Which organization-owned settings a team may override, by setting name. Empty: nothing recorded.';
