-- Undoes 031_consolidated: every down migration verbatim, newest first.

-- ===== 035_content_outlives_its_author =====

-- Restores the cascading foreign keys and drops the triggers. No data changes.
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
            LOCK TABLE users, teams, projects, feeds, prompts, artifacts, blueprints, memories, feed_items,
                feed_item_replies, comments, agents, embeddings, embedding_providers IN ACCESS EXCLUSIVE MODE;
            LOCK TABLE activities, agent_executions, api_keys, notifications, prompt_shares, team_invitations,
                team_members, user_preferences, oauth_login_sessions, instance_admins,
                instance_provider_admins, user_identities, user_disconnected_identities, user_credentials,
                account_tokens, sessions, organization_members, organization_invitations IN ACCESS EXCLUSIVE MODE;
            EXIT;
        EXCEPTION WHEN lock_not_available OR deadlock_detected THEN
            IF clock_timestamp() > give_up_at THEN
                RAISE EXCEPTION 'migration 035 could not lock its tables within 5 minutes: another transaction keeps using them'
                    USING ERRCODE = 'lock_not_available';
            END IF;
            PERFORM pg_sleep(0.1);
        END;
    END LOOP;
    PERFORM set_config('lock_timeout', old_timeout, true);
END $$;

ALTER TABLE teams DROP CONSTRAINT teams_owner_id_fkey,
    ADD CONSTRAINT teams_owner_id_fkey FOREIGN KEY (owner_id) REFERENCES users (id) ON DELETE CASCADE;
ALTER TABLE projects DROP CONSTRAINT projects_user_id_fkey,
    ADD CONSTRAINT projects_user_id_fkey FOREIGN KEY (user_id) REFERENCES users (id) ON DELETE CASCADE;
ALTER TABLE prompts DROP CONSTRAINT prompts_user_id_fkey,
    ADD CONSTRAINT prompts_user_id_fkey FOREIGN KEY (user_id) REFERENCES users (id) ON DELETE CASCADE;
ALTER TABLE artifacts DROP CONSTRAINT artifacts_user_id_fkey,
    ADD CONSTRAINT artifacts_user_id_fkey FOREIGN KEY (user_id) REFERENCES users (id) ON DELETE CASCADE;
ALTER TABLE blueprints DROP CONSTRAINT spec_library_user_id_fkey,
    ADD CONSTRAINT spec_library_user_id_fkey FOREIGN KEY (user_id) REFERENCES users (id) ON DELETE CASCADE;
ALTER TABLE memories DROP CONSTRAINT memories_user_id_fkey,
    ADD CONSTRAINT memories_user_id_fkey FOREIGN KEY (user_id) REFERENCES users (id) ON DELETE CASCADE;
ALTER TABLE feeds DROP CONSTRAINT fk_feeds_user,
    ADD CONSTRAINT fk_feeds_user FOREIGN KEY (created_by_user_id) REFERENCES users (id) ON DELETE CASCADE;
ALTER TABLE feed_items DROP CONSTRAINT fk_feed_items_user,
    ADD CONSTRAINT fk_feed_items_user FOREIGN KEY (posted_by_user_id) REFERENCES users (id) ON DELETE CASCADE;
ALTER TABLE feed_item_replies DROP CONSTRAINT fk_replies_user,
    ADD CONSTRAINT fk_replies_user FOREIGN KEY (posted_by_user_id) REFERENCES users (id) ON DELETE CASCADE;
ALTER TABLE comments DROP CONSTRAINT comments_user_id_fkey,
    ADD CONSTRAINT comments_user_id_fkey FOREIGN KEY (user_id) REFERENCES users (id) ON DELETE CASCADE;
ALTER TABLE agents DROP CONSTRAINT agents_user_id_fkey,
    ADD CONSTRAINT agents_user_id_fkey FOREIGN KEY (user_id) REFERENCES users (id) ON DELETE CASCADE;
ALTER TABLE embeddings DROP CONSTRAINT embeddings_user_id_fkey,
    ADD CONSTRAINT embeddings_user_id_fkey FOREIGN KEY (user_id) REFERENCES users (id) ON DELETE CASCADE;
ALTER TABLE embedding_providers DROP CONSTRAINT embedding_providers_user_id_fkey,
    ADD CONSTRAINT embedding_providers_user_id_fkey FOREIGN KEY (user_id) REFERENCES users (id) ON DELETE CASCADE;

DROP TRIGGER refuse_deleted_user ON activities;
DROP TRIGGER refuse_deleted_user ON agent_executions;
DROP TRIGGER refuse_deleted_user ON api_keys;
DROP TRIGGER refuse_deleted_user ON notifications;
DROP TRIGGER refuse_deleted_user ON prompt_shares;
DROP TRIGGER refuse_deleted_user ON team_invitations;
DROP TRIGGER refuse_deleted_user ON team_members;
DROP TRIGGER refuse_deleted_user ON user_preferences;
DROP TRIGGER refuse_deleted_user ON oauth_login_sessions;
DROP TRIGGER refuse_deleted_user ON instance_admins;
DROP TRIGGER refuse_deleted_user ON instance_provider_admins;
DROP TRIGGER refuse_deleted_user ON user_identities;
DROP TRIGGER refuse_deleted_user ON user_disconnected_identities;
DROP TRIGGER refuse_deleted_user ON user_credentials;
DROP TRIGGER refuse_deleted_user ON account_tokens;
DROP TRIGGER refuse_deleted_user ON sessions;
DROP TRIGGER refuse_deleted_user ON organization_members;
DROP TRIGGER refuse_deleted_user ON organization_invitations;
DROP FUNCTION refuse_deleted_user();

-- ===== 034_records_in_own_team =====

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

-- ===== 033_oauth_grants_organization =====

-- Every grant reaches all of its user's teams again.
ALTER TABLE oauth_authorization_codes DROP COLUMN organization_id;
ALTER TABLE oauth_access_tokens DROP COLUMN organization_id;
ALTER TABLE oauth_refresh_tokens DROP COLUMN organization_id;
ALTER TABLE oauth_pkce_sessions DROP COLUMN organization_id;

-- ===== 032_api_keys_organization =====

-- Every key reaches all of its owner's teams again.
ALTER TABLE api_keys DROP COLUMN organization_id;

-- ===== 031_activities_organization =====

-- Dropping the column drops its index and foreign key with it.
ALTER TABLE activities DROP COLUMN IF EXISTS organization_id;
