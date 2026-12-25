-- Consolidates the migrations added since v0.23.0 (031 to 035, epic #1728).
-- Every statement below is verbatim, except that this one lock step replaces
-- theirs and the comment on misplaced_record_moves names this migration.
--
-- The whole file is one transaction. A server that is still running takes its
-- locks in another order, so this takes every existing table that any part
-- changes at once, in the strongest mode any part needs. An attempt gives up
-- before Postgres looks for a deadlock (after a second), releases what it has
-- and tries again; every fifth waits longer, because only then does Postgres
-- cancel an autovacuum that is in the way.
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
                feed_item_replies, comments, agents, embeddings, embedding_providers, activities, api_keys,
                oauth_authorization_codes, oauth_access_tokens, oauth_refresh_tokens, oauth_pkce_sessions
                IN ACCESS EXCLUSIVE MODE;
            LOCK TABLE organizations, resource_relations, resource_freshness, freshness_rules,
                agent_executions, notifications, prompt_shares, team_invitations, team_members,
                user_preferences, oauth_login_sessions, instance_admins, instance_provider_admins,
                user_identities, user_disconnected_identities, user_credentials, account_tokens, sessions,
                organization_members, organization_invitations IN SHARE ROW EXCLUSIVE MODE;
            -- The table locks do not hold off SELECT ... FOR UPDATE on the owners
            -- whose teams get a project or feed below, so lock those rows here.
            PERFORM 1 FROM users u JOIN teams t ON t.owner_id = u.id
            WHERE NOT EXISTS (SELECT 1 FROM projects p WHERE p.team_id = t.id)
               OR NOT EXISTS (SELECT 1 FROM feeds f WHERE f.team_id = t.id)
            FOR KEY SHARE OF u;
            EXIT;
        EXCEPTION WHEN lock_not_available OR deadlock_detected THEN
            IF clock_timestamp() > give_up_at THEN
                RAISE EXCEPTION 'migration 031 could not lock its tables within 5 minutes: another transaction keeps using them'
                    USING ERRCODE = 'lock_not_available';
            END IF;
            PERFORM pg_sleep(0.1);
        END;
    END LOOP;
    PERFORM set_config('lock_timeout', old_timeout, true);
END $$;

-- ===== 031_activities_organization =====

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

-- ===== 032_api_keys_organization =====

-- API keys are bound to one organization (#1768, epic #1728).
--
-- A key used to reach every team its owner is in. From here on it reaches only
-- teams of its own organization. Existing keys belong to the default
-- organization, the only one there is, so they keep reaching what they did.

ALTER TABLE api_keys ADD COLUMN organization_id uuid;
UPDATE api_keys SET organization_id = (SELECT id FROM organizations WHERE is_default);
ALTER TABLE api_keys
    ALTER COLUMN organization_id SET NOT NULL,
    ADD CONSTRAINT api_keys_organization_id_fkey
        FOREIGN KEY (organization_id) REFERENCES organizations (id) ON DELETE CASCADE;

-- Removing a member deletes their keys for one organization.
CREATE INDEX idx_api_keys_organization_user ON api_keys (organization_id, user_id);

-- ===== 033_oauth_grants_organization =====

-- OAuth grants are bound to one organization (#1769, epic #1728).
--
-- Like an API key (above), an MCP connection reaches only teams of the
-- organization it was approved for. Existing grants belong to the default
-- organization, so a connection made before the upgrade keeps working.

ALTER TABLE oauth_authorization_codes ADD COLUMN organization_id uuid;
UPDATE oauth_authorization_codes SET organization_id = (SELECT id FROM organizations WHERE is_default);
ALTER TABLE oauth_authorization_codes
    ALTER COLUMN organization_id SET NOT NULL,
    ADD CONSTRAINT oauth_authorization_codes_organization_id_fkey
        FOREIGN KEY (organization_id) REFERENCES organizations (id) ON DELETE CASCADE;

ALTER TABLE oauth_access_tokens ADD COLUMN organization_id uuid;
UPDATE oauth_access_tokens SET organization_id = (SELECT id FROM organizations WHERE is_default);
ALTER TABLE oauth_access_tokens
    ALTER COLUMN organization_id SET NOT NULL,
    ADD CONSTRAINT oauth_access_tokens_organization_id_fkey
        FOREIGN KEY (organization_id) REFERENCES organizations (id) ON DELETE CASCADE;

ALTER TABLE oauth_refresh_tokens ADD COLUMN organization_id uuid;
UPDATE oauth_refresh_tokens SET organization_id = (SELECT id FROM organizations WHERE is_default);
ALTER TABLE oauth_refresh_tokens
    ALTER COLUMN organization_id SET NOT NULL,
    ADD CONSTRAINT oauth_refresh_tokens_organization_id_fkey
        FOREIGN KEY (organization_id) REFERENCES organizations (id) ON DELETE CASCADE;

ALTER TABLE oauth_pkce_sessions ADD COLUMN organization_id uuid;
UPDATE oauth_pkce_sessions SET organization_id = (SELECT id FROM organizations WHERE is_default);
ALTER TABLE oauth_pkce_sessions
    ALTER COLUMN organization_id SET NOT NULL,
    ADD CONSTRAINT oauth_pkce_sessions_organization_id_fkey
        FOREIGN KEY (organization_id) REFERENCES organizations (id) ON DELETE CASCADE;

-- Removing a member deletes their grants for one organization.
CREATE INDEX idx_oauth_authorization_codes_organization_subject ON oauth_authorization_codes (organization_id, subject);
CREATE INDEX idx_oauth_access_tokens_organization_subject ON oauth_access_tokens (organization_id, subject);
CREATE INDEX idx_oauth_refresh_tokens_organization_subject ON oauth_refresh_tokens (organization_id, subject);
CREATE INDEX idx_oauth_pkce_sessions_organization_subject ON oauth_pkce_sessions (organization_id, subject);

-- ===== 034_records_in_own_team =====

-- Records stay inside their own team (#1884, epic #1728).
--
-- Before #1881 a record could be stored with a project or feed of another team.
-- Such a record moves to the oldest project (or feed) of its own team, and from
-- here on the foreign keys refuse new ones. Nothing is deleted, and no record
-- goes to the other team, because that would hand over its content.
--
-- The whole file is one transaction and blocks writes to these tables, but never
-- reads: it drops no constraint, because that would lock readers out and could
-- deadlock with a server that is still running. The older foreign keys on
-- project_id and feed_id alone therefore stay.

-- No write may slip in between the move and the foreign keys. A server that is
-- still running takes these locks in another order, for example to delete a team,
-- so waiting for them could end in a deadlock. Each attempt therefore gives up
-- before Postgres looks for one (after a second), releases what it has and tries
-- again. Every fifth attempt waits longer than that second, because only then
-- does Postgres cancel an autovacuum that is in the way.
-- (Locks: see the top of this file.)

-- What was moved, so that an operator can find a record again and the down
-- migration can put it back. IDs, paths and times only. It has no foreign keys
-- and is never purged: it outlives the audit events and the records themselves.
CREATE TABLE misplaced_record_moves (
    id               uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    record_type      text NOT NULL,
    record_id        uuid NOT NULL,
    team_id          uuid NOT NULL,
    old_project_id   uuid,
    new_project_id   uuid,
    old_feed_id      uuid,
    new_feed_id      uuid,
    old_path         text,
    new_path         text,
    old_path_derived boolean,
    moved_at         timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT misplaced_record_moves_record_unique UNIQUE (record_type, record_id)
);

COMMENT ON TABLE misplaced_record_moves IS
    'Records migration 031 moved out of another team''s project or feed (#1884). A row of type project or feed is one the migration created for a team that had none.';

-- A foreign key can refer to a unique index, without a constraint.
CREATE UNIQUE INDEX idx_projects_id_team_id ON projects (id, team_id);
CREATE UNIQUE INDEX idx_feeds_id_team_id ON feeds (id, team_id);

DO $$
DECLARE
    tbl text;
    bp record;
    candidate text;
    n integer;
BEGIN
    -- 1. Find them.
    INSERT INTO misplaced_record_moves (record_type, record_id, team_id, old_project_id, old_path, old_path_derived)
    SELECT r.kind, r.id, r.team_id, r.project_id, r.path, r.path_derived
    FROM (
        SELECT 'prompt' AS kind, id, team_id, project_id, NULL AS path, NULL::boolean AS path_derived FROM prompts
        UNION ALL SELECT 'artifact', id, team_id, project_id, NULL, NULL FROM artifacts
        UNION ALL SELECT 'blueprint', id, team_id, project_id, path, path_derived FROM blueprints
        UNION ALL SELECT 'memory', id, team_id, project_id, NULL, NULL FROM memories
        UNION ALL SELECT 'relation', id, team_id, project_id, NULL, NULL FROM resource_relations
        UNION ALL SELECT 'freshness_state', id, team_id, project_id, NULL, NULL FROM resource_freshness
        UNION ALL SELECT 'freshness_rule', id, team_id, project_id, NULL, NULL FROM freshness_rules
    ) r
    JOIN projects p ON p.id = r.project_id
    WHERE p.team_id <> r.team_id;

    INSERT INTO misplaced_record_moves (record_type, record_id, team_id, old_project_id, old_feed_id)
    SELECT 'feed_item', i.id, i.team_id,
           CASE WHEN p.team_id <> i.team_id THEN p.id END,
           CASE WHEN f.team_id <> i.team_id THEN f.id END
    FROM feed_items i
    JOIN feeds f ON f.id = i.feed_id
    LEFT JOIN projects p ON p.id = i.project_id
    WHERE p.team_id <> i.team_id OR f.team_id <> i.team_id;

    IF NOT EXISTS (SELECT 1 FROM misplaced_record_moves) THEN
        RETURN;
    END IF;

    -- A move is not an edit: updated_at and version stay as they are. Only
    -- memories has a trigger that would touch updated_at.
    PERFORM set_config('vibexp.preserve_updated_at', 'on', true);

    -- 2. A team that needs a project or feed and has none gets one. A feed item
    --    needs no project: its field is optional and is cleared.
    WITH created AS (
        INSERT INTO projects (user_id, name, slug, description, team_id)
        SELECT t.owner_id, 'Project 1', 'project-1', 'Your first project - rename or customize as needed', t.id
        FROM teams t
        WHERE t.id IN (SELECT team_id FROM misplaced_record_moves WHERE record_type <> 'feed_item')
          AND NOT EXISTS (SELECT 1 FROM projects p WHERE p.team_id = t.id)
        RETURNING id, team_id
    )
    INSERT INTO misplaced_record_moves (record_type, record_id, team_id) SELECT 'project', id, team_id FROM created;

    WITH created AS (
        INSERT INTO feeds (team_id, name, created_by_user_id)
        SELECT t.id, 'General', t.owner_id
        FROM teams t
        WHERE t.id IN (SELECT team_id FROM misplaced_record_moves WHERE old_feed_id IS NOT NULL)
          AND NOT EXISTS (SELECT 1 FROM feeds f WHERE f.team_id = t.id)
        RETURNING id, team_id
    )
    INSERT INTO misplaced_record_moves (record_type, record_id, team_id) SELECT 'feed', id, team_id FROM created;

    -- 3. Where they go.
    UPDATE misplaced_record_moves m
    SET new_project_id = (SELECT p.id FROM projects p WHERE p.team_id = m.team_id ORDER BY p.created_at, p.id LIMIT 1)
    WHERE m.record_type IN ('prompt', 'artifact', 'blueprint', 'memory', 'freshness_rule');

    UPDATE misplaced_record_moves m
    SET new_feed_id = (SELECT f.id FROM feeds f WHERE f.team_id = m.team_id ORDER BY f.created_at, f.id LIMIT 1)
    WHERE m.old_feed_id IS NOT NULL;

    -- 4. Move them. Slugs and paths are unique per project, and two teams can hold
    --    the same one in each other's projects. So every moving record first gives
    --    up its slug and path for its ID, and takes them back in the new project.
    --    Its slug is free there: slugs are also unique per team.
    CREATE TEMP TABLE parked ON COMMIT DROP AS
    SELECT m.record_type, r.id, r.team_id, r.slug, r.path, r.created_at, m.new_project_id
    FROM misplaced_record_moves m
    JOIN (
        SELECT 'artifact' AS kind, id, team_id, slug, NULL AS path, created_at FROM artifacts
        UNION ALL SELECT 'blueprint', id, team_id, slug, path, created_at FROM blueprints
    ) r ON r.kind = m.record_type AND r.id = m.record_id;

    UPDATE artifacts r SET slug = r.id::text
    FROM parked k WHERE k.record_type = 'artifact' AND k.id = r.id;
    UPDATE artifacts r SET project_id = k.new_project_id, slug = k.slug
    FROM parked k WHERE k.record_type = 'artifact' AND k.id = r.id;

    -- A path is unique per project only, so it can be taken in the new one: the
    -- moved blueprint gets the first free suffix (CLAUDE-2.md; for a skill the
    -- folder, .claude/skills/name-2/SKILL.md). The suffixed path is no longer
    -- derived, or the next edit would derive the taken one again.
    UPDATE blueprints r SET slug = r.id::text, path = r.id::text
    FROM parked k WHERE k.record_type = 'blueprint' AND k.id = r.id;
    FOR bp IN SELECT * FROM parked WHERE record_type = 'blueprint' ORDER BY created_at, id LOOP
        candidate := bp.path;
        n := 1;
        WHILE EXISTS (SELECT 1 FROM blueprints o WHERE o.project_id = bp.new_project_id AND o.path = candidate)
            -- A suffix must not take the path of one that moves later.
            OR (n > 1 AND EXISTS (SELECT 1 FROM parked o WHERE o.new_project_id = bp.new_project_id AND o.path = candidate))
        LOOP
            n := n + 1;
            candidate := CASE
                WHEN bp.path ~ '[^/]/SKILL\.md$' THEN regexp_replace(bp.path, '/SKILL\.md$', '-' || n || '/SKILL.md')
                WHEN bp.path ~ '[^/]\.[^./]+$' THEN regexp_replace(bp.path, '(\.[^./]+)$', '-' || n || '\1')
                ELSE bp.path || '-' || n
            END;
        END LOOP;
        UPDATE blueprints
        SET project_id = bp.new_project_id, slug = bp.slug, path = candidate, path_derived = path_derived AND n = 1
        WHERE id = bp.id;
        -- Only a renamed blueprint needs its old path to be put back.
        UPDATE misplaced_record_moves
        SET new_path = CASE WHEN n > 1 THEN candidate END,
            old_path = CASE WHEN n > 1 THEN old_path END,
            old_path_derived = CASE WHEN n > 1 THEN old_path_derived END
        WHERE record_type = 'blueprint' AND record_id = bp.id;
    END LOOP;

    FOREACH tbl IN ARRAY ARRAY['prompts', 'memories'] LOOP
        EXECUTE format('UPDATE %I r SET project_id = m.new_project_id FROM misplaced_record_moves m
            WHERE m.record_type = %L AND m.record_id = r.id', tbl, CASE tbl WHEN 'prompts' THEN 'prompt' ELSE 'memory' END);
    END LOOP;

    UPDATE feed_items i
    SET project_id = CASE WHEN m.old_project_id IS NULL THEN i.project_id END,
        feed_id = COALESCE(m.new_feed_id, i.feed_id)
    FROM misplaced_record_moves m WHERE m.record_type = 'feed_item' AND m.record_id = i.id;

    -- In its new project an active rule could mark unrelated records as stale.
    UPDATE freshness_rules r SET project_id = m.new_project_id, enabled = false
    FROM misplaced_record_moves m WHERE m.record_type = 'freshness_rule' AND m.record_id = r.id;

    -- Relations and freshness states carry the project of their record.
    UPDATE misplaced_record_moves m
    SET new_project_id = COALESCE(
        (SELECT r.project_id
         FROM (SELECT 'relation' AS kind, id, from_type AS type, from_id AS record_id FROM resource_relations
               UNION ALL SELECT 'freshness_state', id, resource_type, resource_id FROM resource_freshness) d
         JOIN (SELECT 'prompt' AS type, id, team_id, project_id FROM prompts
               UNION ALL SELECT 'artifact', id, team_id, project_id FROM artifacts
               UNION ALL SELECT 'blueprint', id, team_id, project_id FROM blueprints
               UNION ALL SELECT 'memory', id, team_id, project_id FROM memories) r
             ON r.type = d.type AND r.id = d.record_id AND r.team_id = m.team_id
         WHERE d.kind = m.record_type AND d.id = m.record_id),
        (SELECT p.id FROM projects p WHERE p.team_id = m.team_id ORDER BY p.created_at, p.id LIMIT 1))
    WHERE m.record_type IN ('relation', 'freshness_state');

    UPDATE resource_relations r SET project_id = m.new_project_id
    FROM misplaced_record_moves m WHERE m.record_type = 'relation' AND m.record_id = r.id;
    UPDATE resource_freshness r SET project_id = m.new_project_id
    FROM misplaced_record_moves m WHERE m.record_type = 'freshness_state' AND m.record_id = r.id;

    -- 5. One audit event per moved record. Feed items have no move operation.
    INSERT INTO audit_events (actor_type, source, operation, outcome, organization_id, team_id, team_name,
                              project_id, resource_type, resource_id, metadata)
    SELECT 'system', 'system', m.record_type || '.move', 'success', t.organization_id::text, t.id::text, t.name,
           m.new_project_id::text, m.record_type, m.record_id::text,
           jsonb_strip_nulls(jsonb_build_object(
               'from_project_id', m.old_project_id, 'to_project_id', m.new_project_id,
               'path', CASE WHEN m.new_path IS NOT NULL THEN jsonb_build_object('old', m.old_path, 'new', m.new_path) END,
               'reason', 'project_of_another_team'))
    FROM misplaced_record_moves m JOIN teams t ON t.id = m.team_id
    WHERE m.record_type IN ('prompt', 'artifact', 'blueprint', 'memory');
END $$;

-- The project or feed must belong to the record's team.
ALTER TABLE prompts ADD CONSTRAINT fk_prompts_project_team
    FOREIGN KEY (project_id, team_id) REFERENCES projects (id, team_id) ON DELETE CASCADE;
ALTER TABLE artifacts ADD CONSTRAINT fk_artifacts_project_team
    FOREIGN KEY (project_id, team_id) REFERENCES projects (id, team_id) ON DELETE CASCADE;
ALTER TABLE blueprints ADD CONSTRAINT fk_blueprints_project_team
    FOREIGN KEY (project_id, team_id) REFERENCES projects (id, team_id) ON DELETE CASCADE;
ALTER TABLE memories ADD CONSTRAINT fk_memories_project_team
    FOREIGN KEY (project_id, team_id) REFERENCES projects (id, team_id) ON DELETE CASCADE;
ALTER TABLE resource_relations ADD CONSTRAINT fk_resource_relations_project_team
    FOREIGN KEY (project_id, team_id) REFERENCES projects (id, team_id) ON DELETE CASCADE;
ALTER TABLE resource_freshness ADD CONSTRAINT fk_resource_freshness_project_team
    FOREIGN KEY (project_id, team_id) REFERENCES projects (id, team_id) ON DELETE CASCADE;
ALTER TABLE freshness_rules ADD CONSTRAINT fk_freshness_rules_project_team
    FOREIGN KEY (project_id, team_id) REFERENCES projects (id, team_id) ON DELETE CASCADE;
ALTER TABLE feed_items ADD CONSTRAINT fk_feed_items_feed_team
    FOREIGN KEY (feed_id, team_id) REFERENCES feeds (id, team_id) ON DELETE CASCADE;

-- Deleting a project keeps its feed items and only clears their project. ON
-- DELETE SET NULL on both columns would clear the team too, and naming one
-- column needs Postgres 15. The older key clears it, but Postgres does not
-- promise to do so before it checks this one, so a trigger clears it first.
ALTER TABLE feed_items ADD CONSTRAINT fk_feed_items_project_team
    FOREIGN KEY (project_id, team_id) REFERENCES projects (id, team_id);

CREATE FUNCTION clear_feed_items_project() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    UPDATE feed_items SET project_id = NULL WHERE project_id = OLD.id;
    RETURN OLD;
END $$;

CREATE TRIGGER clear_feed_items_project BEFORE DELETE ON projects
    FOR EACH ROW EXECUTE FUNCTION clear_feed_items_project();

-- ===== 035_content_outlives_its_author =====

-- Deleting a user row no longer deletes what the user made (#1912).
--
-- An account that ends keeps its row, without personal data, as "Deleted user"
-- (status 'deleted'), so shared content keeps a valid author. These foreign keys
-- used to delete the content, and the teams the user owned, with the row; now
-- Postgres refuses to delete a user row that any of it still points to. Keys to
-- personal records (sessions, API keys, preferences, ...) still cascade.
--
-- The row used to be gone afterwards, so a request that was still running could
-- not add anything to it. The triggers at the end keep it that way.
--
-- No data changes, and accounts that are already retired are left as they are.

-- Replacing a foreign key blocks reads of both tables for a moment. A server
-- that is still running takes its locks in another order, so this takes all of
-- them at once and gives way.
-- (Locks: see the top of this file.)

ALTER TABLE teams DROP CONSTRAINT teams_owner_id_fkey,
    ADD CONSTRAINT teams_owner_id_fkey FOREIGN KEY (owner_id) REFERENCES users (id);
ALTER TABLE projects DROP CONSTRAINT projects_user_id_fkey,
    ADD CONSTRAINT projects_user_id_fkey FOREIGN KEY (user_id) REFERENCES users (id);
ALTER TABLE prompts DROP CONSTRAINT prompts_user_id_fkey,
    ADD CONSTRAINT prompts_user_id_fkey FOREIGN KEY (user_id) REFERENCES users (id);
ALTER TABLE artifacts DROP CONSTRAINT artifacts_user_id_fkey,
    ADD CONSTRAINT artifacts_user_id_fkey FOREIGN KEY (user_id) REFERENCES users (id);
ALTER TABLE blueprints DROP CONSTRAINT spec_library_user_id_fkey,
    ADD CONSTRAINT spec_library_user_id_fkey FOREIGN KEY (user_id) REFERENCES users (id);
ALTER TABLE memories DROP CONSTRAINT memories_user_id_fkey,
    ADD CONSTRAINT memories_user_id_fkey FOREIGN KEY (user_id) REFERENCES users (id);
ALTER TABLE feeds DROP CONSTRAINT fk_feeds_user,
    ADD CONSTRAINT fk_feeds_user FOREIGN KEY (created_by_user_id) REFERENCES users (id);
ALTER TABLE feed_items DROP CONSTRAINT fk_feed_items_user,
    ADD CONSTRAINT fk_feed_items_user FOREIGN KEY (posted_by_user_id) REFERENCES users (id);
ALTER TABLE feed_item_replies DROP CONSTRAINT fk_replies_user,
    ADD CONSTRAINT fk_replies_user FOREIGN KEY (posted_by_user_id) REFERENCES users (id);
ALTER TABLE comments DROP CONSTRAINT comments_user_id_fkey,
    ADD CONSTRAINT comments_user_id_fkey FOREIGN KEY (user_id) REFERENCES users (id);
ALTER TABLE agents DROP CONSTRAINT agents_user_id_fkey,
    ADD CONSTRAINT agents_user_id_fkey FOREIGN KEY (user_id) REFERENCES users (id);
ALTER TABLE embeddings DROP CONSTRAINT embeddings_user_id_fkey,
    ADD CONSTRAINT embeddings_user_id_fkey FOREIGN KEY (user_id) REFERENCES users (id);
ALTER TABLE embedding_providers DROP CONSTRAINT embedding_providers_user_id_fkey,
    ADD CONSTRAINT embedding_providers_user_id_fkey FOREIGN KEY (user_id) REFERENCES users (id);

-- No personal record, sign-in method, session, key, grant or membership can be
-- added to an account that has ended. The argument is the column that names the account. The lock
-- waits for a delete that is still running; the error is the one the foreign key
-- raises for a missing row.
CREATE FUNCTION refuse_deleted_user() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
    account uuid := (to_jsonb(NEW) ->> TG_ARGV[0])::uuid;
    account_status text;
BEGIN
    IF account IS NULL THEN
        RETURN NEW;
    END IF;
    SELECT status INTO account_status FROM users WHERE id = account FOR KEY SHARE;
    IF account_status = 'deleted' THEN
        RAISE EXCEPTION 'the account % was deleted', account
            USING ERRCODE = 'foreign_key_violation', TABLE = TG_TABLE_NAME,
                CONSTRAINT = TG_TABLE_NAME || '_' || TG_ARGV[0] || '_fkey';
    END IF;
    RETURN NEW;
END $$;
CREATE TRIGGER refuse_deleted_user BEFORE INSERT ON activities
    FOR EACH ROW EXECUTE FUNCTION refuse_deleted_user('user_id');
CREATE TRIGGER refuse_deleted_user BEFORE INSERT ON agent_executions
    FOR EACH ROW EXECUTE FUNCTION refuse_deleted_user('user_id');
CREATE TRIGGER refuse_deleted_user BEFORE INSERT ON api_keys
    FOR EACH ROW EXECUTE FUNCTION refuse_deleted_user('user_id');
CREATE TRIGGER refuse_deleted_user BEFORE INSERT ON notifications
    FOR EACH ROW EXECUTE FUNCTION refuse_deleted_user('recipient_user_id');
CREATE TRIGGER refuse_deleted_user BEFORE INSERT ON prompt_shares
    FOR EACH ROW EXECUTE FUNCTION refuse_deleted_user('created_by');
CREATE TRIGGER refuse_deleted_user BEFORE INSERT ON team_invitations
    FOR EACH ROW EXECUTE FUNCTION refuse_deleted_user('inviter_id');
CREATE TRIGGER refuse_deleted_user BEFORE INSERT ON team_members
    FOR EACH ROW EXECUTE FUNCTION refuse_deleted_user('user_id');
CREATE TRIGGER refuse_deleted_user BEFORE INSERT ON user_preferences
    FOR EACH ROW EXECUTE FUNCTION refuse_deleted_user('user_id');
CREATE TRIGGER refuse_deleted_user BEFORE INSERT OR UPDATE OF user_id ON oauth_login_sessions
    FOR EACH ROW EXECUTE FUNCTION refuse_deleted_user('user_id');
CREATE TRIGGER refuse_deleted_user BEFORE INSERT ON instance_admins
    FOR EACH ROW EXECUTE FUNCTION refuse_deleted_user('user_id');
CREATE TRIGGER refuse_deleted_user BEFORE INSERT ON instance_provider_admins
    FOR EACH ROW EXECUTE FUNCTION refuse_deleted_user('user_id');
CREATE TRIGGER refuse_deleted_user BEFORE INSERT ON user_identities
    FOR EACH ROW EXECUTE FUNCTION refuse_deleted_user('user_id');
CREATE TRIGGER refuse_deleted_user BEFORE INSERT ON user_disconnected_identities
    FOR EACH ROW EXECUTE FUNCTION refuse_deleted_user('user_id');
CREATE TRIGGER refuse_deleted_user BEFORE INSERT ON user_credentials
    FOR EACH ROW EXECUTE FUNCTION refuse_deleted_user('user_id');
CREATE TRIGGER refuse_deleted_user BEFORE INSERT ON account_tokens
    FOR EACH ROW EXECUTE FUNCTION refuse_deleted_user('user_id');
CREATE TRIGGER refuse_deleted_user BEFORE INSERT ON sessions
    FOR EACH ROW EXECUTE FUNCTION refuse_deleted_user('user_id');
CREATE TRIGGER refuse_deleted_user BEFORE INSERT ON organization_members
    FOR EACH ROW EXECUTE FUNCTION refuse_deleted_user('user_id');
CREATE TRIGGER refuse_deleted_user BEFORE INSERT ON organization_invitations
    FOR EACH ROW EXECUTE FUNCTION refuse_deleted_user('inviter_id');
