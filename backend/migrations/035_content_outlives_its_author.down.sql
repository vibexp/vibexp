-- Restores the cascading foreign keys. No data changes.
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
