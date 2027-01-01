-- Cross-team resource relations to shared teams (#1711, epic #1703).
--
-- A relation always belongs to the linking team (team_id) and project
-- (project_id). When the object (to) endpoint lives in a team actively shared
-- with team_id inside the same organization, target_team_id records that
-- target team; for same-team relations target_team_id is NULL.
--
-- ON DELETE SET NULL lets the relation row remain in the linking team if the
-- target team is deleted, so it renders as unavailable rather than silently
-- disappearing (matching share removal and target resource deletion).

ALTER TABLE resource_relations
    ADD COLUMN target_team_id uuid REFERENCES teams (id) ON DELETE SET NULL,
    ADD CONSTRAINT resource_relations_target_team_differs
        CHECK (target_team_id IS NULL OR target_team_id <> team_id);

CREATE INDEX idx_resource_relations_target_team
    ON resource_relations (target_team_id)
    WHERE target_team_id IS NOT NULL;

COMMENT ON COLUMN resource_relations.target_team_id IS
    'Owning team of the object (to) resource when linking to a shared team in the same organization; NULL for same-team relations.';
