-- Rollback of 034 (#1760).
--
-- THIS ROLLBACK IS LOSSY. The earlier schema cannot hold an organization's
-- statuses and types, so they are deleted, and the resources that carry them
-- move to the default of their type, as deleting the status or type would do. A
-- team that has a row of its own for the slug keeps it and its resources.

-- memories has a BEFORE UPDATE trigger that stamps updated_at, and losing a
-- status is not an edit (see 019_consolidated).
ALTER TABLE memories DISABLE TRIGGER update_memories_updated_at;

UPDATE memories r SET status = 'active'
  FROM teams t, team_statuses s
 WHERE t.id = r.team_id AND s.organization_id = t.organization_id
   AND s.resource_type = 'memory' AND s.slug = r.status
   AND NOT EXISTS (SELECT 1 FROM team_statuses own
                    WHERE own.team_id = r.team_id AND own.resource_type = s.resource_type AND own.slug = s.slug);

ALTER TABLE memories ENABLE TRIGGER update_memories_updated_at;

UPDATE blueprints r SET status = 'active'
  FROM teams t, team_statuses s
 WHERE t.id = r.team_id AND s.organization_id = t.organization_id
   AND s.resource_type = 'blueprint' AND s.slug = r.status
   AND NOT EXISTS (SELECT 1 FROM team_statuses own
                    WHERE own.team_id = r.team_id AND own.resource_type = s.resource_type AND own.slug = s.slug);

UPDATE artifacts r SET status = 'active'
  FROM teams t, team_statuses s
 WHERE t.id = r.team_id AND s.organization_id = t.organization_id
   AND s.resource_type = 'artifact' AND s.slug = r.status
   AND NOT EXISTS (SELECT 1 FROM team_statuses own
                    WHERE own.team_id = r.team_id AND own.resource_type = s.resource_type AND own.slug = s.slug);

UPDATE prompts r SET status = 'draft'
  FROM teams t, team_statuses s
 WHERE t.id = r.team_id AND s.organization_id = t.organization_id
   AND s.resource_type = 'prompt' AND s.slug = r.status
   AND NOT EXISTS (SELECT 1 FROM team_statuses own
                    WHERE own.team_id = r.team_id AND own.resource_type = s.resource_type AND own.slug = s.slug);

UPDATE artifacts r SET type = 'general'
  FROM teams t, types y
 WHERE t.id = r.team_id AND y.organization_id = t.organization_id
   AND y.resource_type = 'artifacts' AND y.slug = r.type
   AND NOT EXISTS (SELECT 1 FROM types own
                    WHERE own.team_id = r.team_id AND own.resource_type = y.resource_type AND own.slug = y.slug);

DELETE FROM team_statuses WHERE organization_id IS NOT NULL;
DELETE FROM types WHERE organization_id IS NOT NULL;

-- Dropping the column drops its index and the CHECK that names it.
ALTER TABLE team_statuses
    DROP COLUMN organization_id,
    ALTER COLUMN team_id SET NOT NULL;

DROP INDEX idx_types_global_unique;
ALTER TABLE types DROP COLUMN organization_id;
CREATE UNIQUE INDEX idx_types_global_unique ON types (resource_type, slug) WHERE team_id IS NULL;

COMMENT ON TABLE team_statuses IS
    'A team''s custom resource statuses (epic #1263). System statuses are not stored here: they are defined in Go (internal/models/status.go).';
COMMENT ON COLUMN team_statuses.team_id IS NULL;
COMMENT ON TABLE types IS
    'Resource-type-agnostic, team-customizable category taxonomy keyed by (resource_type, slug); global system rows have team_id NULL';
COMMENT ON COLUMN types.team_id IS
    'Owning team; NULL for global system defaults visible to all teams';
