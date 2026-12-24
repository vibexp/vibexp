-- Team override policy (#1753, epic #1727): per setting group, whether the
-- teams of an organization may override the organization's settings.
--
-- The policy lives in organizations.allow_team_overrides (migration 025) as a
-- JSON object of group -> boolean. A group that is missing is not overridable.

-- The default organization starts with every group overridable, so nothing
-- changes at upgrade: its teams keep the settings they configured themselves.
-- An organization created later keeps the column default '{}', which leaves
-- every group off.
UPDATE organizations
SET allow_team_overrides = jsonb_build_object(
        'model_providers', true,
        'search', true,
        'ai_summary', true,
        'email', true,
        'github', true,
        'freshness', true
    ),
    updated_at = CURRENT_TIMESTAMP
WHERE is_default;

ALTER TABLE organizations
    ADD CONSTRAINT organizations_allow_team_overrides_object
    CHECK (jsonb_typeof(allow_team_overrides) = 'object');

COMMENT ON COLUMN organizations.allow_team_overrides IS
    'Which setting groups a team may override, as an object of group -> boolean. A missing group is not overridable.';
