-- The organization on activities (#1774, epic #1728).
--
-- NULL means the activity belongs to no team: sign-ins, account and API key
-- changes, instance admin actions. A deleted organization leaves the activity
-- in its user's own list, which does not look at this column.
ALTER TABLE activities
    ADD COLUMN organization_id uuid REFERENCES organizations (id) ON DELETE SET NULL;

-- Every team so far belonged to the one organization migration 025 created, so
-- activity on resources and teams that have since been deleted can be attributed
-- as well. Rows posted by hand through the API name no team and stay NULL.
UPDATE activities
SET organization_id = (SELECT id FROM organizations WHERE is_default)
WHERE entity_type IN ('prompt', 'artifact', 'blueprint', 'memory', 'agent', 'project')
  AND NOT COALESCE(metadata, '{}'::jsonb) @> '{"manual_creation": true}'::jsonb;

CREATE INDEX idx_activities_organization_user_created
    ON activities (organization_id, user_id, created_at DESC);

COMMENT ON COLUMN activities.organization_id IS
    'Organization of the team the activity happened in; NULL when it belongs to no team.';
