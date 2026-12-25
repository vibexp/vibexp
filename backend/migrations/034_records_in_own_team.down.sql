-- Puts the records migration 034 moved back into the other team's project or
-- feed. A record stays where it is when it was moved again since, when its old
-- project or feed is gone, or when its slug or path is taken there by now.
--
-- Not undone: projects and feeds created for a team that had none, freshness
-- rules switched off, and the audit events.
DROP TRIGGER clear_feed_items_project ON projects;
DROP FUNCTION clear_feed_items_project();

ALTER TABLE prompts DROP CONSTRAINT fk_prompts_project_team;
ALTER TABLE artifacts DROP CONSTRAINT fk_artifacts_project_team;
ALTER TABLE blueprints DROP CONSTRAINT fk_blueprints_project_team;
ALTER TABLE memories DROP CONSTRAINT fk_memories_project_team;
ALTER TABLE resource_relations DROP CONSTRAINT fk_resource_relations_project_team;
ALTER TABLE resource_freshness DROP CONSTRAINT fk_resource_freshness_project_team;
ALTER TABLE freshness_rules DROP CONSTRAINT fk_freshness_rules_project_team;
ALTER TABLE feed_items DROP CONSTRAINT fk_feed_items_feed_team, DROP CONSTRAINT fk_feed_items_project_team;

DROP INDEX idx_projects_id_team_id;
DROP INDEX idx_feeds_id_team_id;

DO $$
DECLARE
    pair text[];
BEGIN
    IF NOT EXISTS (SELECT 1 FROM misplaced_record_moves) THEN
        RETURN;
    END IF;
    PERFORM set_config('vibexp.preserve_updated_at', 'on', true);

    -- Artifacts and blueprints that go back, with the slug and path they will
    -- have. A renamed path is put back unless someone has changed it since.
    CREATE TEMP TABLE moving_back ON COMMIT DROP AS
    SELECT m.record_type, m.record_id, m.old_project_id, r.slug, r.path, r.path_derived
    FROM misplaced_record_moves m
    JOIN projects p ON p.id = m.old_project_id
    JOIN (
        SELECT 'artifact' AS kind, a.id, a.project_id, a.slug, NULL AS path, NULL::boolean AS path_derived FROM artifacts a
        UNION ALL
        SELECT 'blueprint', b.id, b.project_id, b.slug,
               CASE WHEN w.unchanged THEN o.old_path ELSE b.path END,
               CASE WHEN w.unchanged THEN o.old_path_derived ELSE b.path_derived END
        FROM blueprints b
        JOIN misplaced_record_moves o ON o.record_type = 'blueprint' AND o.record_id = b.id
        CROSS JOIN LATERAL (SELECT COALESCE(b.path = o.new_path AND NOT b.path_derived, false) AS unchanged) w
    ) r ON r.kind = m.record_type AND r.id = m.record_id AND r.project_id = m.new_project_id;

    -- Leave out what would collide. Leaving one out can block another, so
    -- repeat until nothing changes.
    LOOP
        DELETE FROM moving_back b
        WHERE EXISTS (
            SELECT 1 FROM moving_back o
            WHERE o.record_type = b.record_type AND o.old_project_id = b.old_project_id
              AND o.record_id < b.record_id AND (o.slug = b.slug OR o.path = b.path))
        OR EXISTS (
            SELECT 1 FROM (
                SELECT 'artifact' AS kind, id, project_id, slug, NULL AS path FROM artifacts
                UNION ALL SELECT 'blueprint', id, project_id, slug, path FROM blueprints
            ) s
            WHERE s.kind = b.record_type AND s.project_id = b.old_project_id
              AND (s.slug = b.slug OR s.path = b.path)
              AND NOT EXISTS (SELECT 1 FROM moving_back o WHERE o.record_type = s.kind AND o.record_id = s.id));
        EXIT WHEN NOT FOUND;
    END LOOP;

    ALTER TABLE artifacts DROP CONSTRAINT artifacts_project_id_slug_unique;
    ALTER TABLE blueprints
        DROP CONSTRAINT blueprints_project_id_slug_unique,
        DROP CONSTRAINT blueprints_project_id_path_unique;
    UPDATE artifacts r SET project_id = b.old_project_id
    FROM moving_back b WHERE b.record_type = 'artifact' AND b.record_id = r.id;
    UPDATE blueprints r SET project_id = b.old_project_id, path = b.path, path_derived = b.path_derived
    FROM moving_back b WHERE b.record_type = 'blueprint' AND b.record_id = r.id;
    ALTER TABLE artifacts ADD CONSTRAINT artifacts_project_id_slug_unique UNIQUE (project_id, slug);
    ALTER TABLE blueprints
        ADD CONSTRAINT blueprints_project_id_slug_unique UNIQUE (project_id, slug),
        ADD CONSTRAINT blueprints_project_id_path_unique UNIQUE (project_id, path);

    FOREACH pair SLICE 1 IN ARRAY ARRAY[
        ['prompt', 'prompts'], ['memory', 'memories'], ['freshness_rule', 'freshness_rules'],
        ['relation', 'resource_relations'], ['freshness_state', 'resource_freshness']]
    LOOP
        EXECUTE format('UPDATE %I r SET project_id = m.old_project_id
            FROM misplaced_record_moves m JOIN projects p ON p.id = m.old_project_id
            WHERE m.record_type = %L AND m.record_id = r.id AND r.project_id = m.new_project_id', pair[2], pair[1]);
    END LOOP;

    UPDATE feed_items i SET project_id = p.id
    FROM misplaced_record_moves m JOIN projects p ON p.id = m.old_project_id
    WHERE m.record_type = 'feed_item' AND m.record_id = i.id AND i.project_id IS NULL;
    UPDATE feed_items i SET feed_id = f.id
    FROM misplaced_record_moves m JOIN feeds f ON f.id = m.old_feed_id
    WHERE m.record_type = 'feed_item' AND m.record_id = i.id AND i.feed_id = m.new_feed_id;
END $$;

DROP TABLE misplaced_record_moves;
