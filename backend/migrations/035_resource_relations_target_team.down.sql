DROP INDEX IF EXISTS idx_resource_relations_target_team;

ALTER TABLE resource_relations
    DROP CONSTRAINT IF EXISTS resource_relations_target_team_differs,
    DROP COLUMN IF EXISTS target_team_id;
