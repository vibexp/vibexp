-- Deleting a user row no longer deletes what the user made (#1912).
--
-- An account that ends keeps its row, without personal data, as "Deleted user"
-- (status 'deleted'), so shared content keeps a valid author. These foreign keys
-- used to delete the content, and the teams the user owned, with the row; now
-- Postgres refuses to delete a user row that any of it still points to. Keys to
-- personal records (sessions, API keys, preferences, ...) still cascade.
--
-- The row used to be gone afterwards, so a request that was still running could
-- not write to it. The triggers at the end keep it that way.
--
-- No data changes, and accounts that are already retired are left as they are.

-- Replacing a foreign key blocks reads of both tables for a moment. A server
-- that is still running takes its locks in another order, so this takes all of
-- them at once and gives way, as migration 034 does. When migrations are
-- consolidated, one lock step has to come first and cover every existing table
-- that any part changes, in the strongest mode any part needs: ACCESS EXCLUSIVE
-- for the tables whose keys change, SHARE ROW EXCLUSIVE for those that only get a
-- trigger.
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
                account_tokens, sessions, organization_members, organization_invitations IN SHARE ROW EXCLUSIVE MODE;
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

-- An account that has ended takes no more changes. An update of its row matches
-- nothing, as if the row were gone. That includes later migrations: one that has
-- to change these rows must disable the trigger.
CREATE FUNCTION skip_update_of_deleted_user() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    RETURN NULL;
END $$;
CREATE TRIGGER skip_update_of_deleted_user BEFORE UPDATE ON users
    FOR EACH ROW WHEN (OLD.status = 'deleted') EXECUTE FUNCTION skip_update_of_deleted_user();

-- And no personal record, sign-in method, session, key, grant or membership can
-- be added to it. The argument is the column that names the account. The lock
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
CREATE TRIGGER refuse_deleted_user BEFORE INSERT OR UPDATE OF user_id ON activities
    FOR EACH ROW EXECUTE FUNCTION refuse_deleted_user('user_id');
CREATE TRIGGER refuse_deleted_user BEFORE INSERT OR UPDATE OF user_id ON agent_executions
    FOR EACH ROW EXECUTE FUNCTION refuse_deleted_user('user_id');
CREATE TRIGGER refuse_deleted_user BEFORE INSERT OR UPDATE OF user_id ON api_keys
    FOR EACH ROW EXECUTE FUNCTION refuse_deleted_user('user_id');
CREATE TRIGGER refuse_deleted_user BEFORE INSERT OR UPDATE OF recipient_user_id ON notifications
    FOR EACH ROW EXECUTE FUNCTION refuse_deleted_user('recipient_user_id');
CREATE TRIGGER refuse_deleted_user BEFORE INSERT OR UPDATE OF created_by ON prompt_shares
    FOR EACH ROW EXECUTE FUNCTION refuse_deleted_user('created_by');
CREATE TRIGGER refuse_deleted_user BEFORE INSERT OR UPDATE OF inviter_id ON team_invitations
    FOR EACH ROW EXECUTE FUNCTION refuse_deleted_user('inviter_id');
CREATE TRIGGER refuse_deleted_user BEFORE INSERT OR UPDATE OF user_id ON team_members
    FOR EACH ROW EXECUTE FUNCTION refuse_deleted_user('user_id');
CREATE TRIGGER refuse_deleted_user BEFORE INSERT OR UPDATE OF user_id ON user_preferences
    FOR EACH ROW EXECUTE FUNCTION refuse_deleted_user('user_id');
CREATE TRIGGER refuse_deleted_user BEFORE INSERT OR UPDATE OF user_id ON oauth_login_sessions
    FOR EACH ROW EXECUTE FUNCTION refuse_deleted_user('user_id');
CREATE TRIGGER refuse_deleted_user BEFORE INSERT OR UPDATE OF user_id ON instance_admins
    FOR EACH ROW EXECUTE FUNCTION refuse_deleted_user('user_id');
CREATE TRIGGER refuse_deleted_user BEFORE INSERT OR UPDATE OF user_id ON instance_provider_admins
    FOR EACH ROW EXECUTE FUNCTION refuse_deleted_user('user_id');
CREATE TRIGGER refuse_deleted_user BEFORE INSERT OR UPDATE OF user_id ON user_identities
    FOR EACH ROW EXECUTE FUNCTION refuse_deleted_user('user_id');
CREATE TRIGGER refuse_deleted_user BEFORE INSERT OR UPDATE OF user_id ON user_disconnected_identities
    FOR EACH ROW EXECUTE FUNCTION refuse_deleted_user('user_id');
CREATE TRIGGER refuse_deleted_user BEFORE INSERT OR UPDATE OF user_id ON user_credentials
    FOR EACH ROW EXECUTE FUNCTION refuse_deleted_user('user_id');
CREATE TRIGGER refuse_deleted_user BEFORE INSERT OR UPDATE OF user_id ON account_tokens
    FOR EACH ROW EXECUTE FUNCTION refuse_deleted_user('user_id');
CREATE TRIGGER refuse_deleted_user BEFORE INSERT OR UPDATE OF user_id ON sessions
    FOR EACH ROW EXECUTE FUNCTION refuse_deleted_user('user_id');
CREATE TRIGGER refuse_deleted_user BEFORE INSERT OR UPDATE OF user_id ON organization_members
    FOR EACH ROW EXECUTE FUNCTION refuse_deleted_user('user_id');
CREATE TRIGGER refuse_deleted_user BEFORE INSERT OR UPDATE OF inviter_id ON organization_invitations
    FOR EACH ROW EXECUTE FUNCTION refuse_deleted_user('inviter_id');
